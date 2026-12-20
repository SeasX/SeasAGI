package cmd

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/admin"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/auth"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/backup"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/combo"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/combotemplate"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/device"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/logging"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/modelcatalog"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/providerresource"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/relay"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/secpolicy"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/usage"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/user"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/version"
)

//go:embed all:admin_dist
var adminAssets embed.FS

func Execute() error {
	// Check secrets before anything else and return the problem as an error:
	// the file logger is not initialized yet, so ValidateStartup's fatal log
	// alone would leave the process exiting silently with no visible reason.
	if err := secpolicy.CheckStartupSecrets(); err != nil {
		return err
	}
	secpolicy.ValidateStartup()

	dbPath := os.Getenv("DB_PATH")
	if err := database.Init(dbPath); err != nil {
		return fmt.Errorf("database init failed: %w", err)
	}
	defer database.Close()
	logging.Info("Database initialized")

	// Graceful-shutdown context: shared by trace retention cleanup and the HTTP server; both stop on process exit.
	appCtx, stopApp := context.WithCancel(context.Background())
	defer stopApp()
	database.StartTraceRetention(appCtx, database.TraceRetentionConfigFromEnv())

	if err := modelcatalog.LoadAndSyncCatalog(); err != nil {
		logging.Warningf("model catalog sync failed: %v", err)
	} else {
		logging.Info("Model catalog synced")
	}

	r, err := BuildRouter()
	if err != nil {
		return err
	}

	port := os.Getenv("API_PORT")
	if port == "" {
		port = "9318"
	}

	server := &http.Server{
		Addr:    ":" + port,
		Handler: r,
		// Avoid slowloris and long-held connections; do not set an overall timeout that would override streaming responses.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	// Shutdown grace period, 20s by default, adjustable via SHUTDOWN_TIMEOUT_SEC.
	shutdownTimeout := 20 * time.Second
	if v := os.Getenv("SHUTDOWN_TIMEOUT_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			shutdownTimeout = time.Duration(n) * time.Second
		}
	}

	stopCh := make(chan os.Signal, 1)
	signal.Notify(stopCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stopCh
		stopApp()
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			logging.Warningf("graceful shutdown failed, forcing close: %v", err)
			_ = server.Close()
		}
	}()

	logging.Infof("Platform API starting on :%s", port)
	err = server.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// BuildRouter builds the HTTP router (without listening on a port or starting
// background tasks), reused by process startup and route security/attack tests.
func BuildRouter() (*gin.Engine, error) {
	r := gin.New()
	r.Use(bodyLimitMiddleware(requestBodyLimit()), corsMiddleware(), traceMiddleware(), gin.Recovery(), gin.Logger())

	// Log request/response bodies only when SEASAGI_DEBUG_BODY=1 is explicitly enabled; sensitive fields are masked.
	if os.Getenv("SEASAGI_DEBUG_BODY") == "1" {
		logging.Warningf("SEASAGI_DEBUG_BODY is enabled — request/response bodies are logged with sensitive fields masked")
		r.Use(debugLogMiddleware())
	}

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	registerAdminUI(r)

	// 渠道仓储显式注入；传入 database.Writer 以便备份还原替换连接后仍然有效。
	channels := channel.NewHandler(channel.NewRepository(database.Writer))
	relayGateways := relay.NewHandler(relay.NewRepository(database.Writer))

	api := r.Group("/api/v1")
	{
		authGroup := api.Group("/auth")
		{
			authGroup.POST("/login", auth.Login)
			authGroup.POST("/register", auth.Register)
			authGroup.POST("/refresh", auth.RefreshToken)
			authGroup.GET("/oauth/providers", auth.GetOAuthProviders)
			authGroup.POST("/oauth/authorize", auth.AuthorizeOAuth)
			authGroup.GET("/oauth/start", auth.StartOAuth)
			authGroup.GET("/oauth/callback", auth.OAuthCallback)
			authGroup.POST("/oauth/poll", auth.PollOAuth)
		}

		api.GET("/version/check", version.Check)
		api.GET("/version/migrations", version.Migrations)

		// Internal usage-reporting entry: requires INTERNAL_API_TOKEN (or ADMIN_SECRET);
		// returns 503 when no token is configured, so usage_records always has a write source.
		internalGroup := api.Group("/internal", usage.InternalAuth())
		{
			internalGroup.POST("/usage", usage.IngestUsage)
			// Lets relay-gateway sync the channel strategy snapshot, replacing the anonymous /api/v1/channels that always returned 401.
			internalGroup.GET("/channels/snapshot", channels.InternalChannelSnapshot)
			// Relay-gateway config sync (includes decrypted credentials; inter-service token only).
			internalGroup.GET("/relay/config", channels.InternalRelayConfig)
		}

		authenticated := api.Group("")
		authenticated.Use(auth.Middleware())
		{
			// Logout: increment token_version to immediately invalidate issued access/refresh tokens (P1-9).
			authenticated.POST("/auth/logout", auth.Logout)

			authenticated.GET("/user/profile", user.GetProfile)
			authenticated.GET("/user/optimization", user.GetOptimizationConfig)
			authenticated.PUT("/user/optimization", user.SetOptimizationConfig)

			authenticated.GET("/channels", channels.ListChannels)
			authenticated.GET("/channels/:id", channels.GetChannel)
			authenticated.GET("/free-channels", channel.ListFreeChannels)

			authenticated.GET("/models", modelcatalog.ListModels)
			authenticated.GET("/models/:name", modelcatalog.GetModel)

			authenticated.POST("/devices/bind", device.BindDevice)
			authenticated.GET("/devices", device.ListDevices)
			authenticated.DELETE("/devices/:id", device.RemoveDevice)

			authenticated.GET("/combo-templates", combotemplate.ListOfficialTemplates)

			authenticated.GET("/combos", combo.ListUserCombos)
			authenticated.GET("/combos/:id", combo.GetUserCombo)
			authenticated.POST("/combos", combo.CreateUserCombo)
			authenticated.PUT("/combos/:id", combo.UpdateUserCombo)
			authenticated.DELETE("/combos/:id", combo.DeleteUserCombo)

			authenticated.GET("/relay-gateways", relayGateways.ListRelayGateways)

			authenticated.GET("/usage", usage.GetUserUsage)
			authenticated.GET("/usage/models", usage.GetUserModelUsage)
			authenticated.GET("/usage/error-distribution", usage.GetErrorDistribution)
			authenticated.GET("/usage/timeline", usage.GetUsageTimeline)
		}

		// Admin session: exchange ADMIN_SECRET for a short-lived HttpOnly cookie.
		// Login/logout are outside the auth group; the handler itself validates the
		// secret and session token. Subsequent admin requests rely only on the cookie,
		// so long-lived secrets are no longer kept in browser-readable storage.
		api.POST("/admin/session", admin.CreateSession)
		api.DELETE("/admin/session", admin.DeleteSession)

		// Admin routes (community edition: user/channel/combo/relay basic management)
		// All admin endpoints require a valid session or ADMIN_SECRET; anonymous access is forbidden.
		adminGroup := api.Group("/admin", admin.Middleware())
		{
			adminGroup.GET("/session", admin.GetSession)
			adminGroup.GET("/users", admin.ListUsers)
			adminGroup.GET("/users/:id", admin.GetUser)
			adminGroup.DELETE("/users/:id", admin.DeleteUser)

			adminGroup.POST("/channels/seed", admin.SeedChannel)
			adminGroup.POST("/channels/:id/models", admin.SeedChannelModels)
			adminGroup.POST("/models/sync", modelcatalog.SyncCatalog)
			adminGroup.PUT("/models/:name", modelcatalog.UpdateModel)
			adminGroup.GET("/channels", channels.ListChannels)
			adminGroup.POST("/channels", channels.CreateChannel)
			adminGroup.PUT("/channels/:id", channels.UpdateChannel)
			adminGroup.DELETE("/channels/:id", channels.DeleteChannel)

			// Channel resources (including the plaintext-decryption endpoint) are restricted to admins.
			adminGroup.GET("/channels/:id/resources", providerresource.ListResources)
			adminGroup.GET("/channels/:id/resources/:resource_id", providerresource.GetResource)
			adminGroup.POST("/channels/:id/resources", providerresource.CreateResource)
			adminGroup.PUT("/channels/:id/resources/:resource_id", providerresource.UpdateResource)
			adminGroup.DELETE("/channels/:id/resources/:resource_id", providerresource.DeleteResource)
			adminGroup.GET("/channels/:id/resources/resolve", providerresource.ResolveResource)

			adminGroup.GET("/users/:id/custom-channels", admin.ListUserCustomChannels)

			adminGroup.GET("/combos", combo.ListTenantCombos)
			adminGroup.GET("/combos/platform", combo.ListOfficialTemplates)
			adminGroup.POST("/combos", combo.AdminCreateCombo)
			adminGroup.PUT("/combos/:id", combo.UpdateUserCombo)
			adminGroup.DELETE("/combos/:id", combo.DeleteUserCombo)
			adminGroup.GET("/users/:id/custom-combos", combo.ListUserCombosByAdmin)
			adminGroup.GET("/combos/all", combo.ListAllCombosAdmin)
			adminGroup.POST("/combos/:combo_id/releases", combo.PublishComboRelease)
			adminGroup.GET("/combos/:combo_id/releases", combo.ListComboReleases)
			adminGroup.POST("/combos/:combo_id/releases/:release_id/rollback", combo.RollbackComboRelease)
			adminGroup.POST("/combos/:combo_id/deploy", combo.DeployComboToTenant)

			adminGroup.GET("/usage/stats", admin.GetUsageStats)
			adminGroup.GET("/usage/records", admin.ListAllUsage)

			adminGroup.GET("/relay-gateways", relayGateways.AdminListRelayGateways)
			adminGroup.POST("/relay-gateways", relayGateways.AdminCreateRelayGateway)
			adminGroup.PUT("/relay-gateways/:id", relayGateways.AdminUpdateRelayGateway)
			adminGroup.DELETE("/relay-gateways/:id", relayGateways.AdminDeleteRelayGateway)

			adminGroup.GET("/sqlite/backups", backup.ListBackups)
			adminGroup.POST("/sqlite/backups", backup.CreateBackup)
			adminGroup.GET("/sqlite/backups/:id", backup.GetBackup)
			adminGroup.DELETE("/sqlite/backups/:id", backup.DeleteBackup)
			adminGroup.POST("/sqlite/backups/:id/restore", backup.RestoreBackup)
			adminGroup.GET("/sqlite/backups/:id/verify", backup.VerifyBackup)
		}
	}

	return r, nil
}

func registerAdminUI(r *gin.Engine) {
	sub, err := fs.Sub(adminAssets, "admin_dist")
	if err != nil {
		logging.Warningf("admin UI assets not found: %v", err)
		return
	}

	r.GET("/admin/*filepath", func(c *gin.Context) {
		filepath := c.Param("filepath")
		if filepath == "" {
			c.Redirect(http.StatusMovedPermanently, "/admin/")
			return
		}
		serveAdminFile(c, sub)
	})
}

func serveAdminFile(c *gin.Context, sub fs.FS) {
	filepath := c.Param("filepath")
	if filepath == "/" || filepath == "" {
		filepath = "/index.html"
	}

	relPath := strings.TrimPrefix(filepath, "/")

	f, err := sub.Open(relPath)
	if err != nil {
		serveAdminIndexHTML(c, sub)
		return
	}
	defer f.Close()

	stat, err := f.Stat()
	if err != nil {
		serveAdminIndexHTML(c, sub)
		return
	}

	if stat.IsDir() {
		f.Close()
		serveAdminIndexHTML(c, sub)
		return
	}

	data, err := io.ReadAll(f)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}

	ext := path.Ext(filepath)
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if ext == ".html" {
		contentType = "text/html; charset=utf-8"
	}
	if ext == ".js" {
		contentType = "application/javascript; charset=utf-8"
	}
	if ext == ".css" {
		contentType = "text/css; charset=utf-8"
	}
	if ext == ".json" {
		contentType = "application/json; charset=utf-8"
	}
	if ext == ".svg" {
		contentType = "image/svg+xml"
	}

	c.Data(http.StatusOK, contentType, data)
}

func serveAdminIndexHTML(c *gin.Context, sub fs.FS) {
	f, err := sub.Open("index.html")
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}

	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
}

func traceMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		traceID := c.GetHeader("X-Trace-Id")
		if traceID == "" {
			traceID = fmt.Sprintf("trace-%d", time.Now().UnixNano())
		}
		c.Set("trace_id", traceID)
		c.Writer.Header().Set("X-Trace-Id", traceID)
		c.Next()
	}
}

func debugLogMiddleware() gin.HandlerFunc {
	// This middleware is enabled only when SEASAGI_DEBUG_BODY=1 is explicitly set;
	// all request/response bodies are masked for sensitive fields first, and non-JSON bodies are not logged.
	return func(c *gin.Context) {
		bodyBytes, _ := io.ReadAll(c.Request.Body)
		c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

		logging.Debugf(">>> %s %s", c.Request.Method, c.Request.URL.String())
		if len(bodyBytes) > 0 {
			logging.Debugf(">>> Request Body: %s", maskSensitiveBody(bodyBytes))
		}

		blw := &bodyLogWriter{body: bytes.NewBufferString(""), ResponseWriter: c.Writer}
		c.Writer = blw
		c.Next()

		logging.Debugf("<<< %d %s", c.Writer.Status(), maskSensitiveBody(blw.body.Bytes()))
	}
}

// debugBodyLimit caps the body length in debug logs.
const debugBodyLimit = 2048

// sensitiveBodyKeys lists field names that must be masked.
var sensitiveBodyKeys = map[string]struct{}{
	"password":           {},
	"passwd":             {},
	"api_key":            {},
	"apikey":             {},
	"authorization":      {},
	"token":              {},
	"access_token":       {},
	"refresh_token":      {},
	"id_token":           {},
	"secret":             {},
	"client_secret":      {},
	"encrypted_api_key":  {},
	"admin_secret":       {},
	"internal_api_token": {},
}

// isSensitiveKey reports whether a field needs masking (also matches *_token / *_secret / *_password / *_api_key).
func isSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	if _, ok := sensitiveBodyKeys[k]; ok {
		return true
	}
	for _, suffix := range []string{"_token", "_secret", "_password", "_api_key"} {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}

// maskSensitiveBody recursively masks a JSON body; non-JSON bodies are omitted to avoid logging plaintext secrets.
func maskSensitiveBody(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return "[non-JSON body omitted]"
	}
	masked, err := json.Marshal(maskSensitiveValue(v))
	if err != nil {
		return "[unparsable body omitted]"
	}
	if len(masked) > debugBodyLimit {
		return string(masked[:debugBodyLimit]) + "... (truncated)"
	}
	return string(masked)
}

func maskSensitiveValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		for k, val := range t {
			if isSensitiveKey(k) {
				t[k] = "***"
				continue
			}
			t[k] = maskSensitiveValue(val)
		}
	case []interface{}:
		for i := range t {
			t[i] = maskSensitiveValue(t[i])
		}
	}
	return v
}

type bodyLogWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

func (w *bodyLogWriter) Write(b []byte) (int, error) {
	w.body.Write(b)
	return w.ResponseWriter.Write(b)
}

// corsPolicy holds the CORS whitelist matching rules.
// origins is the explicit origin whitelist; when unset, allowLoopback is true and only loopback origins are allowed.
type corsPolicy struct {
	origins       map[string]bool
	allowLoopback bool
}

// buildCORSPolicy parses CORS_ALLOWED_ORIGINS (comma-separated; also accepts the
// legacy CORS_ALLOW_ORIGIN variable). Rules:
//   - exact matching only; the wildcard "*" never becomes a whitelist entry;
//   - "*" in production returns an error (refuse startup) to avoid echoing any origin;
//   - when no origins are configured, only loopback origins are allowed (localhost / 127.0.0.1 / [::1]).
func buildCORSPolicy(raw string, production bool) (corsPolicy, error) {
	policy := corsPolicy{origins: make(map[string]bool)}
	wildcard := false
	for _, part := range strings.Split(raw, ",") {
		origin := strings.TrimSuffix(strings.TrimSpace(part), "/")
		if origin == "" {
			continue
		}
		if origin == "*" {
			wildcard = true
			continue
		}
		policy.origins[origin] = true
	}
	if wildcard {
		if production {
			return policy, fmt.Errorf("CORS_ALLOWED_ORIGINS must not contain '*': list explicit origins instead")
		}
		logging.Warningf("CORS wildcard '*' is ignored; configure explicit origins via CORS_ALLOWED_ORIGINS")
	}
	if len(policy.origins) == 0 {
		policy.allowLoopback = true
	}
	return policy, nil
}

// allows reports whether the given Origin matches the whitelist.
func (p corsPolicy) allows(origin string) bool {
	origin = strings.TrimSuffix(strings.TrimSpace(origin), "/")
	if origin == "" {
		return false
	}
	if p.origins[origin] {
		return true
	}
	return p.allowLoopback && isLoopbackOrigin(origin)
}

// isLoopbackOrigin reports whether Origin points to the local machine (any port).
func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// isProductionMode stays consistent with secpolicy: anything other than explicitly enabling dev mode is production.
func isProductionMode() bool {
	if os.Getenv("SEASAGI_ALLOW_DEV_SECRETS") == "1" {
		return false
	}
	return os.Getenv("GIN_MODE") != "debug"
}

// corsMiddleware sets cross-origin response headers based on the CORS whitelist.
// Origin is echoed and credentials allowed only on a whitelist hit, so "*" + Credentials never co-occur.
func corsMiddleware() gin.HandlerFunc {
	raw := os.Getenv("CORS_ALLOWED_ORIGINS")
	if strings.TrimSpace(raw) == "" {
		raw = os.Getenv("CORS_ALLOW_ORIGIN")
	}
	policy, err := buildCORSPolicy(raw, isProductionMode())
	if err != nil {
		logging.Fatalf("invalid CORS configuration: %v", err)
	}
	if len(policy.origins) == 0 {
		logging.Warningf("CORS_ALLOWED_ORIGINS not set: only loopback origins (localhost/127.0.0.1/[::1]) are allowed")
	}
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if policy.allows(origin) {
			c.Header("Access-Control-Allow-Origin", strings.TrimSuffix(strings.TrimSpace(origin), "/"))
			c.Header("Access-Control-Allow-Credentials", "true")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Trace-Id")
			c.Header("Vary", "Origin")
		}

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// defaultMaxRequestBodyBytes is the platform-api per-request body limit (8MB).
const defaultMaxRequestBodyBytes int64 = 8 << 20

// requestBodyLimit reads MAX_REQUEST_BODY_BYTES and falls back to the default when unset.
func requestBodyLimit() int64 {
	if v := strings.TrimSpace(os.Getenv("MAX_REQUEST_BODY_BYTES")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return defaultMaxRequestBodyBytes
}

// bodyLimitMiddleware limits the per-request body size to avoid oversized bodies exhausting memory.
func bodyLimitMiddleware(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.ContentLength > limit {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": "request body too large"})
			return
		}
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}
