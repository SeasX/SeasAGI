package cmd

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channel"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/channelsync"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/health"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/middleware"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/ops"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/policy"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/policyguard"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/ratelimit"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/relay"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/secpolicy"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/trace"
	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/usage"
)

var (
	routerSyncer  *policy.Syncer
	routerStore   *channel.Store
	routerLimiter *ratelimit.Limiter
	routerRateRPM float64
)

func Execute() error {
	secpolicy.ValidateStartup()

	r, err := BuildRouter()
	if err != nil {
		return err
	}
	store := routerStore
	defer store.Close()

	if err := store.LoadModelCatalog(); err != nil {
		logging.Warningf("model catalog load failed: %v", err)
	} else {
		logging.Info("Model catalog loaded")
	}

	trace.InitStore(store.DBPath())

	// P2-4: usage is written to the local outbox first and reported to the platform asynchronously, so usage is not lost when the platform is briefly unavailable or the process restarts.
	usage.InitOutbox(filepath.Join(filepath.Dir(store.DBPath()), "usage-outbox.jsonl"))
	defer usage.CloseOutbox()

	// Graceful shutdown context: shared by trace retention cleanup, control-plane sync and the HTTP server so all stop on process exit.
	appCtx, stopApp := context.WithCancel(context.Background())
	defer stopApp()

	// 控制面 → 数据面配置同步：首次同步立即执行，失败时保留本地最后已知配置并退避重试。
	go routerSyncer.Run(appCtx)
	trace.StartRetention(appCtx, trace.GetStore(), trace.RetentionConfigFromEnv())

	// Legacy channel snapshot cache: feeds the channelsync merge below.
	policy.InitCache()

	// Control-plane → data-plane channel wiring: periodically merge channel snapshots issued by the platform into the local store
	// (only adds channels missing locally; never overwrites local operational state or credentials).
	defer channelsync.Start(appCtx, store)()

	go routerLimiter.CleanupLoop(time.Minute)

	checkInterval, _ := strconv.Atoi(os.Getenv("HEALTH_CHECK_INTERVAL_SEC"))
	if checkInterval <= 0 {
		checkInterval = 60
	}
	checker := health.NewChecker(store, time.Duration(checkInterval)*time.Second)
	checker.Start()
	defer checker.Stop()

	port := os.Getenv("RELAY_PORT")
	if port == "" {
		port = "8318"
	}

	server := &http.Server{
		Addr:    ":" + port,
		Handler: r,
	}

	stopCh := make(chan os.Signal, 1)
	signal.Notify(stopCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stopCh
		stopApp()
		_ = server.Shutdown(context.Background())
	}()

	logging.Infof("Relay gateway starting on :%s (rate limit: %.0f rpm, health check: %ds)", port, routerRateRPM, checkInterval)
	err = server.ListenAndServe()
	if err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// BuildRouter builds the relay data-plane router (it does not listen on a port or start
// health checks/background loops); reused by process startup and route security/attack tests.
func BuildRouter() (*gin.Engine, error) {
	store, err := channel.NewStore()
	if err != nil {
		return nil, fmt.Errorf("init relay channel store: %w", err)
	}
	routerStore = store
	routerSyncer = policy.NewSyncer(policy.ConfigFromEnv(), store)
	relay.SetChannelStore(store)
	middleware.SetChannelStatsProvider(func() []middleware.ChannelStat {
		stats := make([]middleware.ChannelStat, 0)
		for _, ch := range store.ListChannels() {
			stats = append(stats, middleware.ChannelStat{
				ChannelID:    ch.ChannelID,
				ProviderType: ch.ProviderType,
				Enabled:      ch.Enabled,
				Healthy:      ch.Health.Healthy,
			})
		}
		return stats
	})

	ratePerMin, _ := strconv.ParseFloat(os.Getenv("RATE_LIMIT_RPM"), 64)
	if ratePerMin <= 0 {
		ratePerMin = 60
	}
	routerRateRPM = ratePerMin
	limiter := ratelimit.NewLimiter(ratePerMin)
	routerLimiter = limiter

	r := gin.New()
	r.Use(bodyLimitMiddleware(requestBodyLimit()), corsMiddleware(), middleware.Logger(), middleware.Recovery(), middleware.Metrics())

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/metrics", middleware.MetricsHandler)
	// Unified auth for the ops surface: every /ops endpoint must carry ADMIN_SECRET and responses must not include upstream credentials.
	opsGroup := r.Group("/ops", middleware.AdminAuth())
	{
		opsGroup.GET("/channels", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"data":  channel.PublicList(store.ListChannels()),
				"stats": store.GetStats(),
			})
		})
		// 控制面同步状态（不含凭证）。
		opsGroup.GET("/sync", func(c *gin.Context) {
			c.JSON(http.StatusOK, routerSyncer.Status())
		})
		opsGroup.GET("/overview", ops.GetOverview)
		opsGroup.GET("/channels/health", ops.ListChannelHealth)
		opsGroup.GET("/traces/:trace_id", ops.GetTraceByID)
		opsGroup.GET("/traces", ops.QueryTraces)
		opsGroup.POST("/channels/:channel_id/drain", ops.DrainChannel)
		opsGroup.POST("/channels/:channel_id/restore", ops.RestoreChannel)
		opsGroup.PUT("/channels/:channel_id/read-only", ops.SetChannelReadOnly)
		opsGroup.PUT("/channels/:channel_id/weight", ops.SetChannelWeight)
		opsGroup.PUT("/channels/:channel_id/gray", ops.SetChannelGray)
		// Fill in an upstream credential that platform snapshots intentionally omit (S7).
		opsGroup.PUT("/channels/:channel_id/credential", ops.SetChannelCredential)
		opsGroup.GET("/alerts", ops.GetAlertPanel)
		// Apply runtime RPM policies by key (user:/device:/ip:); rpm<=0 removes the policy and falls back to the global rate.
		opsGroup.PUT("/rate-limit/policies", func(c *gin.Context) {
			var req struct {
				Key string `json:"key"`
				RPM int    `json:"rpm"`
			}
			if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Key) == "" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "key is required"})
				return
			}
			limiter.SetPolicy(req.Key, req.RPM)
			c.JSON(http.StatusOK, gin.H{"status": "ok", "key": req.Key, "rpm": req.RPM})
		})
	}

	// OpenAI-compatible data plane. The same handlers are exposed under both /relay/* (historical)
	// and /v1/* (drop-in base URL for coding tools such as Claude Code / Cursor / Cline) (S3).
	registerRelayRoutes := func(g *gin.RouterGroup) {
		g.POST("/chat/completions", relay.ChatCompletions)
		g.POST("/embeddings", relay.Embeddings)
		g.POST("/rerank", relay.Rerank)
		g.POST("/images/generations", relay.CreateImage)
		g.POST("/audio/speech", relay.CreateSpeech)
		g.POST("/audio/transcriptions", relay.CreateTranscription)
		g.GET("/models", relay.ListModels)
		// Anthropic-compatible entry; /v1/messages is what Claude Code calls directly.
		g.POST("/messages", relay.Messages)
	}

	relayGroup := r.Group("/relay")
	relayGroup.Use(middleware.AuthRequired())
	relayGroup.Use(limiter.Middleware())
	relayGroup.Use(policyguard.Middleware(policyguard.FromEnv()))
	registerRelayRoutes(relayGroup)

	v1Group := r.Group("/v1")
	v1Group.Use(middleware.AuthRequired())
	v1Group.Use(limiter.Middleware())
	v1Group.Use(policyguard.Middleware(policyguard.FromEnv()))
	registerRelayRoutes(v1Group)

	return r, nil
}

// corsPolicy holds CORS allowlist matching rules: an explicit origin list plus a loopback fallback when none is configured.
type corsPolicy struct {
	origins       map[string]bool
	allowLoopback bool
}

// buildCORSPolicy parses CORS_ALLOWED_ORIGINS (comma-separated, also accepts the legacy CORS_ALLOW_ORIGIN).
// Kept consistent with platform-api: exact matching only; "*" is rejected in production;
// when unset, only loopback origins are allowed by default (localhost / 127.0.0.1 / [::1]).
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

// allows reports whether the given origin matches the allowlist.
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

// isLoopbackOrigin reports whether the origin points to the local machine (any port).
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

// isProductionMode stays consistent with secpolicy: anything but an explicit dev mode counts as production.
func isProductionMode() bool {
	if os.Getenv("SEASAGI_ALLOW_DEV_SECRETS") == "1" {
		return false
	}
	return os.Getenv("GIN_MODE") != "debug"
}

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
			c.Writer.Header().Set("Access-Control-Allow-Origin", strings.TrimSuffix(strings.TrimSpace(origin), "/"))
			c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
			c.Writer.Header().Set("Vary", "Origin")
			c.Writer.Header().Set("Access-Control-Allow-Headers", "Authorization, x-api-key, anthropic-version, Content-Type, X-Trace-Id, X-Device-Id, X-Tenant-Id")
			c.Writer.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// defaultMaxRequestBodyBytes is the fallback per-request body limit for relay-gateway (64MB, covers multipart).
const defaultMaxRequestBodyBytes int64 = 64 << 20

// requestBodyLimit reads RELAY_MAX_REQUEST_BODY_BYTES and uses the default when unset.
// It is named separately from platform-api's MAX_REQUEST_BODY_BYTES so a shared .env does not cap the gateway at 8MB.
func requestBodyLimit() int64 {
	if v := strings.TrimSpace(os.Getenv("RELAY_MAX_REQUEST_BODY_BYTES")); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			return n
		}
	}
	return defaultMaxRequestBodyBytes
}

// bodyLimitMiddleware limits the per-request body size so oversized bodies cannot exhaust memory.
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
