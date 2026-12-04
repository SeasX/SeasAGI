package gateway

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/cache"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/keychain"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/responses"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
	"github.com/SeasAGI/SeasAGI-Client/internal/rtk"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// Request body limits to prevent clients from exhausting memory with oversized requests (CL-13).
const (
	// maxJSONRequestBody is the JSON/text request body limit (32MB).
	maxJSONRequestBody int64 = 32 << 20
	// maxMultipartRequestBody is the multipart request body limit; audio/file uploads are separately relaxed to 64MB.
	maxMultipartRequestBody int64 = 64 << 20
)

type Service struct {
	mu              sync.RWMutex
	running         bool
	listenPort      int
	accessToken     string
	server          *http.Server
	configSvc       *config.Service
	authSvc         *auth.Service
	logSvc          *logs.Service
	usageSvc        *usage.Service
	security        *securityGuard
	resolver        *routing.Resolver
	rtkPipeline     *rtk.Pipeline
	circuitBreakers map[string]*providers.CircuitBreaker
	keyRotators     map[string]*providers.KeyRotator
	cbMu            sync.RWMutex
	penaltyMgr      *providers.PenaltyManager
	cooldownMgr     *providers.CooldownManager
	healthChecker   *providers.HealthChecker
	healthCtx       context.Context
	healthCancel    context.CancelFunc
	// Combo metrics tracking
	comboMetrics map[string]*ComboRouteMetrics
	metricsMu    sync.RWMutex
	// WebSocket bridge
	wsBridge *WSBridge
	// Native passthrough is disabled by default (MAG-7); clients must opt in.
	nativePassthrough bool
	// State persistence
	stateStore   *providers.StateStore
	stopAutoSave func()
	// OAuth token refresh (P2-21)
	oauthRefresher *providers.OAuthTokenRefresher
	// Per-channel concurrency limiter (P2-23)
	concurrencyLimiter *providers.ConcurrencyLimiter
	// Request-level rate limiter (RPM/TPM/min-interval/global concurrency)
	rateLimiter *rateLimiter
	// Per-key monthly USD quota, persisted to disk so restarts keep accrual (P2-7).
	keyQuota *config.KeyQuota
	// HTTP client for grant relay routing
	grantHTTPClient     *http.Client
	grantHTTPClientOnce sync.Once
	// ENH-6 response cache (non-streaming text chat only)
	cacheMu          sync.Mutex
	responseCacheMgr *cache.Manager
	responseCacheCfg config.ResponseCacheConfig
	cacheHits        int64
	cacheMisses      int64
	cacheSavedMicro  int64
	cacheSavedTokens int64
	// Three-dimension cache-hit accounting (MAG-8): request +1, quota/cost 0,
	// tokens retained for audit only.
	cacheHitAccount CacheHitAccount
	// P1-5 Responses 本地续接绑定与后台任务
	responseBindings *responses.BindingStore
	responseJobs     *responses.JobStore
	responseJobOnce  sync.Once
	// ENH-8 local batch jobs (concurrency wrapper + in-memory job state + result download)
	batchMgr *batchManager
	// ENH-9 T1: upstream MCP tool injection (returns OpenAI tool definitions).
	mcpToolProvider func() []map[string]any
	mcpMu           sync.RWMutex
	// 进程级插件注册表：onRequest Hook 在转发前执行，可改写请求体或直接阻断。
	pluginRegistry *plugin.Registry
}

// SetPluginRegistry 注册插件表（由 App 注入，与插件管理页共用同一实例）。
func (s *Service) SetPluginRegistry(registry *plugin.Registry) {
	s.mcpMu.Lock()
	s.pluginRegistry = registry
	s.mcpMu.Unlock()
}

// SetMCPToolProvider registers an upstream MCP tool provider.
func (s *Service) SetMCPToolProvider(fn func() []map[string]any) {
	s.mcpMu.Lock()
	s.mcpToolProvider = fn
	s.mcpMu.Unlock()
}

func (s *Service) mcpTools() []map[string]any {
	s.mcpMu.RLock()
	fn := s.mcpToolProvider
	s.mcpMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func NewService(
	listenPort int,
	accessToken string,
	configSvc *config.Service,
	authSvc *auth.Service,
	logSvc *logs.Service,
) *Service {
	cfg := configSvc.GetConfig()
	optCfg := configSvc.GetOptimizationConfig()

	cooldownDur := 120 * time.Second
	if optCfg.CooldownSec > 0 {
		cooldownDur = time.Duration(optCfg.CooldownSec) * time.Second
	}

	healthInterval := 5 * time.Minute
	if optCfg.HealthCheckSec > 0 {
		healthInterval = time.Duration(optCfg.HealthCheckSec) * time.Second
	}
	maxFailures := optCfg.HealthMaxFailures
	if maxFailures <= 0 {
		maxFailures = 3
	}

	penaltyMgr := providers.NewPenaltyManager()
	if optCfg.PenaltyDecaySec > 0 {
		penaltyMgr.SetDecayInterval(time.Duration(optCfg.PenaltyDecaySec) * time.Second)
	}

	healthChecker := providers.NewHealthChecker(
		func() []providers.HealthChannelInfo {
			// Health checks must use real credentials: ListChannelsWithCredentials resolves Keys from memory/keychain,
			// avoiding masking to an empty Key that makes healthy channels be misjudged as unhealthy (CL-05).
			channels, err := configSvc.ListChannelsWithCredentials()
			if err != nil {
				logging.Warningf("health check: load channel credentials failed: %v", err)
				return nil
			}
			return healthChannelInfos(channels)
		},
		configSvc.UpdateChannelHealth,
	)
	healthChecker.SetCheckInterval(healthInterval)
	healthChecker.SetMaxFailures(maxFailures)

	cooldownMgr := providers.NewCooldownManager(cooldownDur)

	// Initialize state persistence (PenaltyManager + CooldownManager)
	stateStore, err := providers.NewStateStore("")
	if err != nil {
		// Non-fatal: continue without persistence
		logging.Warningf("state store init failed: %v", err)
	} else {
		if err := stateStore.LoadAll(penaltyMgr, cooldownMgr); err != nil {
			logging.Warningf("state restore failed: %v", err)
		}
	}

	svc := &Service{
		listenPort:      listenPort,
		accessToken:     accessToken,
		configSvc:       configSvc,
		authSvc:         authSvc,
		logSvc:          logSvc,
		resolver:        routing.NewResolver(configSvc),
		rtkPipeline:     rtk.NewPipeline(cfg.RTKEnabled, cfg.RTKMaxOutputChars),
		circuitBreakers: make(map[string]*providers.CircuitBreaker),
		keyRotators:     make(map[string]*providers.KeyRotator),
		penaltyMgr:      penaltyMgr,
		cooldownMgr:     cooldownMgr,
		healthChecker:   healthChecker,
		healthCtx:       nil,
		healthCancel:    nil,
		comboMetrics:    make(map[string]*ComboRouteMetrics),
		stateStore:      stateStore,
		security:        newSecurityGuard(),
		rateLimiter:     newRateLimiter(),
		keyQuota:        config.NewPersistentKeyQuota(config.DefaultQuotaPath()),
		// The Grant relay HTTP client is initialized during construction to avoid data races from lazy init on the first concurrent requests (CL-09).
		grantHTTPClient: &http.Client{Timeout: 300 * time.Second},
		batchMgr:        newBatchManager(),
	}

	// Start auto-save if state store is available
	if stateStore != nil {
		svc.stopAutoSave = stateStore.StartAutoSave(penaltyMgr, cooldownMgr, 30*time.Second)
	}

	// P1-5：本地续接绑定与后台任务存储（0600），并启动后台 worker。
	homeDir, _ := os.UserHomeDir()
	baseDir := filepath.Join(homeDir, ".seasagi")
	svc.responseBindings = responses.NewBindingStore(filepath.Join(baseDir, "response_bindings.json"))
	svc.responseJobs = responses.NewJobStore(filepath.Join(baseDir, "response_jobs.json"))
	svc.startResponseJobWorker()

	// Initialize OAuth token refresher (P2-21)
	svc.oauthRefresher = providers.NewOAuthTokenRefresher(60 * time.Second)
	// After the provider rotates the refresh token, write it back to keychain so the latest token is used after restart (CL-11).
	svc.oauthRefresher.SetRefreshTokenPersist(func(channelID, refreshToken string) error {
		return keychain.SaveSecret("oauth_refresh_"+channelID, refreshToken)
	})

	// Initialize per-channel concurrency limiter (P2-23)
	svc.concurrencyLimiter = providers.NewConcurrencyLimiter()
	// Populate limits from existing channels
	if channels, err := configSvc.ListChannels(); err == nil {
		for _, ch := range channels {
			if ch.MaxConcurrent > 0 {
				svc.concurrencyLimiter.SetLimit(ch.ChannelID, ch.MaxConcurrent)
			}
		}
	}

	// Normalize channel weights (P2-22)
	_ = configSvc.NormalizeChannelWeights()

	return svc
}

// healthChannelInfos converts channels into health check inputs. Channels without verifiable credentials
// (OAuth-only, platform-managed, and those whose keychain read failed) are skipped directly: health checks
// can only probe API Key type channels, so skipping avoids writing healthy channels as unhealthy every 5 minutes.
func healthChannelInfos(channels []config.Channel) []providers.HealthChannelInfo {
	infos := make([]providers.HealthChannelInfo, 0, len(channels))
	for _, ch := range channels {
		if ch.ChannelType == "platform" {
			continue
		}
		apiKey := strings.TrimSpace(ch.APIKey)
		if apiKey == "" {
			for _, key := range ch.APIKeys {
				if strings.TrimSpace(key) != "" {
					apiKey = strings.TrimSpace(key)
					break
				}
			}
		}
		// 需要 API Key/OAuth/Cookie 的通道无法用 listModels 探活；noauth 免费通道可以无认证探测，
		// 因此只跳过"声明了凭证但当前无密钥"的通道。
		if apiKey == "" && channelNeedsCredential(ch) {
			continue
		}
		infos = append(infos, providers.HealthChannelInfo{
			ChannelID:    ch.ChannelID,
			ChannelType:  ch.ChannelType,
			ProviderType: ch.ProviderType,
			BaseURL:      ch.BaseURL,
			APIKey:       apiKey,
			Enabled:      ch.Enabled,
			HealthStatus: ch.HealthStatus,
		})
	}
	return infos
}

func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", s.handleListModels)
	mux.HandleFunc("/v1/chat/completions", s.handleChatCompletions)
	mux.HandleFunc("/v1/messages", s.handleAnthropicMessages)
	mux.HandleFunc("/v1/responses", s.handleResponses)
	mux.HandleFunc("/v1/responses/", s.handleResponseByID)
	mux.HandleFunc("/v1beta/", s.handleGemini)
	mux.HandleFunc("/v1/embeddings", s.handleEmbeddings)
	mux.HandleFunc("/v1/images/generations", s.handleImageGenerations)
	mux.HandleFunc("/v1/audio/speech", s.handleTTS)
	mux.HandleFunc("/v1/audio/transcriptions", s.handleSTT)
	mux.HandleFunc("/v1/rerank", s.handleRerank)
	mux.HandleFunc("/v1/batches", s.handleBatchRoot)
	mux.HandleFunc("/v1/batches/", s.handleBatchSub)

	// WebSocket bridge (shares governance logic with the HTTP main chain)
	if s.wsBridge == nil {
		s.wsBridge = NewWSBridge(s)
	}
	mux.HandleFunc("/v1/ws", s.wsBridge.HandleWS)

	// A-side node entry (P2-1): accepts only signed requests from the enterprise relay; does not expose local /v1/* anonymous access.
	mux.HandleFunc("/node/", s.NodeProxy)
	mux.HandleFunc("/node", s.NodeProxy)

	server := &http.Server{
		Addr:              fmt.Sprintf("127.0.0.1:%d", s.listenPort),
		Handler:           s.nativePassthroughGate(endpointCapabilityGate(mux)),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	s.mu.Lock()
	s.server = server
	s.running = true
	s.healthCtx, s.healthCancel = context.WithCancel(ctx)
	s.mu.Unlock()

	go s.healthChecker.Start(s.healthCtx)

	go func() {
		<-ctx.Done()
		server.Close()
	}()

	if err := server.ListenAndServe(); err != http.ErrServerClosed {
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		return err
	}

	return nil
}

func (s *Service) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server != nil {
		s.server.Close()
	}
	if s.healthCancel != nil {
		s.healthCancel()
	}
	// Stop auto-save and persist final state
	if s.stopAutoSave != nil {
		s.stopAutoSave()
	}
	if s.stateStore != nil {
		_ = s.stateStore.SaveAll(s.penaltyMgr, s.cooldownMgr)
		_ = s.stateStore.Close()
	}
	if s.cooldownMgr != nil {
		s.cooldownMgr.Stop()
	}
	// Clean up OAuth token cache (P2-21)
	if s.oauthRefresher != nil {
		// Nothing to persist — tokens are runtime-only
	}
	s.running = false
}

func (s *Service) IsRunning() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

func (s *Service) GetListenPort() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listenPort
}

// CircuitBreakerSnapshot 是本地网关某个通道熔断器的快照。
type CircuitBreakerSnapshot struct {
	ChannelID   string `json:"channel_id"`
	State       string `json:"state"`
	CooldownSec int64  `json:"cooldown_sec"`
}

// GetCircuitBreakerSnapshot 返回本地网关所有非 closed 状态的通道熔断器，
// 供诊断页展示真实的本地熔断状态（此前只展示服务端下发的 provider 健康指标）。
func (s *Service) GetCircuitBreakerSnapshot() []CircuitBreakerSnapshot {
	s.cbMu.RLock()
	defer s.cbMu.RUnlock()

	out := make([]CircuitBreakerSnapshot, 0, len(s.circuitBreakers))
	for channelID, cb := range s.circuitBreakers {
		if cb == nil {
			continue
		}
		state, cooldown := cb.Snapshot()
		if state == "closed" {
			continue
		}
		out = append(out, CircuitBreakerSnapshot{ChannelID: channelID, State: state, CooldownSec: cooldown})
	}
	return out
}

// GetHealthSnapshot 返回自动健康检查器持有的通道状态（供诊断页展示最近一次探测结果）。
func (s *Service) GetHealthSnapshot() []providers.HealthStateSnapshot {
	if s.healthChecker == nil {
		return nil
	}
	return s.healthChecker.Snapshot()
}

// SetAccessToken sets the local access token.
func (s *Service) SetAccessToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accessToken = token
}

// SetUsageService injects the usage accounting service; when not injected the gateway skips usage recording.
func (s *Service) SetUsageService(svc *usage.Service) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usageSvc = svc
}

// currentUsageService returns a snapshot of the usage accounting service to avoid data races during hot reload.
func (s *Service) currentUsageService() *usage.Service {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.usageSvc
}

// SetRTKConfig hot-reloads the RTK compression pipeline (takes effect immediately after saving in settings, without restarting the gateway).
func (s *Service) SetRTKConfig(enabled bool, maxOutputChars int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rtkPipeline = rtk.NewPipeline(enabled, maxOutputChars)
}

// currentRTKPipeline returns a snapshot of the RTK pipeline to avoid data races during hot reload.
func (s *Service) currentRTKPipeline() *rtk.Pipeline {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rtkPipeline
}

// KeyQuotaStatus returns the monthly quota status of the local access token (limit, used, configured).
func (s *Service) KeyQuotaStatus() (float64, float64, bool) {
	limit, used, ok := s.keyQuota.GetQuota(keyQuotaSubject)
	return limit, used, ok
}

// SetKeyQuota sets the monthly USD quota for the local access token; limitUSD<=0 means unlimited but is still persisted.
func (s *Service) SetKeyQuota(limitUSD float64) {
	s.keyQuota.SetQuota(keyQuotaSubject, limitUSD)
}

// RemoveKeyQuota removes the quota limit for the local access token.
func (s *Service) RemoveKeyQuota() {
	s.keyQuota.RemoveQuota(keyQuotaSubject)
}
