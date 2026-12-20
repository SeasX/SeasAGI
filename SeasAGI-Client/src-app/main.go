package main

import (
	"context"
	"embed"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	gsync "sync"
	"sync/atomic"
	"syscall"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/configio"
	"github.com/SeasAGI/SeasAGI-Client/internal/deeplink"
	"github.com/SeasAGI/SeasAGI-Client/internal/discovery"
	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
	"github.com/SeasAGI/SeasAGI-Client/internal/localtoken"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/mcp"
	"github.com/SeasAGI/SeasAGI-Client/internal/mitm"
	"github.com/SeasAGI/SeasAGI-Client/internal/network"
	"github.com/SeasAGI/SeasAGI-Client/internal/optimizer"
	"github.com/SeasAGI/SeasAGI-Client/internal/presets"
	"github.com/SeasAGI/SeasAGI-Client/internal/prompts"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/sessions"
	"github.com/SeasAGI/SeasAGI-Client/internal/skills"
	"github.com/SeasAGI/SeasAGI-Client/internal/sync"
	"github.com/SeasAGI/SeasAGI-Client/internal/tray"
	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
	"github.com/SeasAGI/SeasAGI-Client/internal/webui"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed assets/tray_icon.png
var trayIcon []byte

var quitting int32

func main() {
	if os.Getenv("SEASAGI_HEADLESS") == "1" || len(os.Args) > 1 && os.Args[1] == "--headless" {
		runHeadless()
		return
	}
	if os.Getenv("SEASAGI_WEB") == "1" || len(os.Args) > 1 && os.Args[1] == "--web" {
		runWebUI()
		return
	}
	runDesktop()
}

// runHeadless starts the headless local gateway: it only wires up config/auth/logging/gateway and does not start the Wails window, tray, or MITM.
// Intended for automation and E2E. The access token must be injected explicitly via SEASAGI_HEADLESS_TOKEN: it never reads or writes the system keychain,
// avoiding automation polluting the user's real credentials; when no token is provided it exits immediately (fail-closed),
// so the 127.0.0.1 gateway is never exposed to other local processes without authentication.
func runHeadless() {
	token := strings.TrimSpace(os.Getenv("SEASAGI_HEADLESS_TOKEN"))
	if token == "" {
		logging.Error("SEASAGI_HEADLESS_TOKEN is required in headless mode")
		os.Exit(2)
	}

	cfg, _ := config.LoadOrDefault()
	// The headless process uses only in-memory credentials and never reads or writes the system keychain; the platform URL is specified by the isolated config.
	auth.UseEphemeralCredentials()
	authSvc := auth.NewService()
	configSvc := config.NewService(cfg)
	auth.SetPlatformAPIBaseURL(configSvc.GetPlatformAPIBaseURL())
	logSvc := logs.NewService()
	gatewaySvc := gateway.NewService(cfg.ListenPort, token, configSvc, authSvc, logSvc)
	gatewaySvc.SetFreeChannelUsageHook(func(providerID string) {
		_ = authSvc.ReportFreeChannelUsage(context.Background(), providerID)
	})
	gatewaySvc.SetFreeChannelQuotaHook(authSvc.FreeChannelBlocked)

	if port := strings.TrimSpace(os.Getenv("SEASAGI_HEADLESS_CONTROL_PORT")); port != "" {
		ctrl, err := startHeadlessControl(port, token, authSvc)
		if err != nil {
			logging.Errorf("headless control server start failed: %v", err)
			os.Exit(1)
		}
		defer ctrl.Close()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		if err := gatewaySvc.Start(ctx); err != nil {
			logging.Errorf("headless gateway stopped: %v", err)
			os.Exit(1)
		}
	}()
	logging.Infof("SeasAGI headless gateway listening on 127.0.0.1:%d", cfg.ListenPort)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	gatewaySvc.Stop()
}

func runWebUI() {
	cfg, _ := config.LoadOrDefault()
	port := cfg.ListenPort + 1000
	if v := os.Getenv("SEASAGI_WEB_PORT"); v != "" {
		fmt.Sscanf(v, "%d", &port)
	}

	srv := webui.NewServer(assets, port)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := srv.Start(ctx); err != nil {
		logging.Errorf("Failed to start Web UI: %v", err)
		os.Exit(1)
	}

	logging.Infof("SeasAGI Web UI: %s", srv.URL())
	logging.Info("Press Ctrl+C to stop")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	srv.Stop()
}

func runDesktop() {
	cfg, _ := config.LoadOrDefault()
	localTokenStore, err := localtoken.NewStore()
	if err != nil {
		logging.Warningf("local token store init failed: %v — continuing without persistence", err)
	} else {
		defer localTokenStore.Close()
	}

	var accessToken string
	if localTokenStore != nil {
		accessToken, _ = localTokenStore.GetOrCreate()
	}
	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())
	var shutdownOnce gsync.Once

	authSvc := auth.NewService()
	configSvc := config.NewService(cfg)
	logSvc := logs.NewService()
	discoverySvc := discovery.NewService(configSvc)
	gatewaySvc := gateway.NewService(cfg.ListenPort, accessToken, configSvc, authSvc, logSvc)
	gatewaySvc.SetFreeChannelUsageHook(func(providerID string) {
		_ = authSvc.ReportFreeChannelUsage(context.Background(), providerID)
	})
	gatewaySvc.SetFreeChannelQuotaHook(authSvc.FreeChannelBlocked)
	mitmCADir := filepath.Join(mustHomeDir(), ".seasagi", "mitm")
	mitmCA, mitmCAErr := mitm.NewCA(mitmCADir)
	if mitmCAErr != nil {
		logging.Warningf("MITM CA init failed: %v", mitmCAErr)
	}
	mitmRules := mitm.NewDefaultRules()
	// Additions and removals of intercepted domains by the user are persisted locally and stay in effect after a restart.
	mitmRules.SetStorePath(filepath.Join(mustHomeDir(), ".seasagi", "mitm_rules.json"))
	mitmGatewayURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.ListenPort)
	mitmMgr := mitm.NewManager(mitmCA, mitmRules, mitmGatewayURL)
	if mitmCA != nil {
		mitmMgr.SetTrustInstaller(mitm.NewTrustInstaller())
		mitmMgr.SetSystemProxySetter(network.NewSystemProxySetter())
	}
	// Log retention policy: SeasLog rolls files daily; this handles cleanup by size/days/file count.
	logRotator := logging.NewLogRotator(logging.LogDir(), logging.DefaultRotationConfig())
	if logRotator.LogPath() != "" {
		logRotator.Start()
	}
	mcpSvc := mcp.NewService()
	promptsSvc := prompts.NewService()
	skillsSvc := skills.NewService()
	usageSvc := usage.NewService()
	// Every model call on the gateway main path writes usage accounting (token/cost/TTFT/rate-limit snapshot).
	gatewaySvc.SetUsageService(usageSvc)
	deeplinkMgr := deeplink.NewManager()
	presetsSvc := presets.NewService()
	syncMgr := sync.NewManager(sync.SyncConfig{})
	sessionsSvc := sessions.NewService()
	configioSvc := configio.NewService(configSvc)
	optimizerSvc := optimizer.NewService(configSvc, usageSvc)
	// Runtime model price sync: the cached snapshot is loaded synchronously (no
	// network); the scheduler then syncs asynchronously when enabled.
	pricingSyncer := usage.NewPricingSyncer(usage.DefaultCatalog, usage.DefaultPricingCachePath(), providers.NewOutboundHTTPClient(0))
	pricingSyncer.OnUpdate(optimizerSvc.RefreshPricing)
	optimizerSvc.RefreshPricing()
	pricingSyncer.Start(lifecycleCtx, pricingSyncSettings(configSvc.GetPricingSyncConfig()))
	app := NewApp(authSvc, configSvc, gatewaySvc, logSvc, discoverySvc, mcpSvc, promptsSvc, skillsSvc, usageSvc, optimizerSvc, deeplinkMgr, presetsSvc, syncMgr, sessionsSvc, configioSvc, localTokenStore)
	// MCP tools read real runtime/usage/routing data rather than placeholder values.
	app.BindMCPDataSource()
	app.SetMITMManager(mitmMgr)
	// Inject the local access token when intercepting and forwarding, so intercepted SDK requests pass gateway auth.
	mitmMgr.SetAccessToken(accessToken)
	app.SetLogRotator(logRotator)
	app.setPricingSyncer(pricingSyncer)
	// P4-24: Periodically sync the MITM routing rules delivered by the enterprise in the background (skipped automatically when no enterprise server is configured).
	mitm.StartEnterpriseRulesRefresher(lifecycleCtx, func() string {
		if authSvc.IsLoggedIn() {
			return authSvc.GetPlatformToken()
		}
		return ""
	})

	trayMgr := tray.NewManager(
		func(channelID string) {
			configSvc.SetDefaultModel("", channelID)
		},
		func() {
			runtime.WindowShow(app.ctx)
		},
		func() {
			atomic.StoreInt32(&quitting, 1)
			runtime.Quit(app.ctx)
		},
	)
	// P3-23: Show a tray balloon notification the first time an interception occurs for a given source tool.
	mitmMgr.SetInterceptNotifier(func(target, host string) {
		name := target
		if name == "" {
			name = host
		}
		trayMgr.Notify("SeasAGI 已接管 "+name, host)
	})
	// R1-2: Remind the user to renew in time via the tray when the subscription expires or is exhausted.
	app.SetGrantStatusNotifier(trayMgr.Notify)

	shutdownDeps := func() {
		shutdownOnce.Do(func() {
			// Stop pushing live request traces to the closing window first. Only on app exit: the
			// gateway itself restarts on network changes and must keep its hub.
			gatewaySvc.LiveTraces().Close()
			lifecycleCancel()
			trayMgr.Stop()
			_ = app.StopMITM()
			gatewaySvc.Stop()
			logRotator.Stop()
		})
	}
	defer shutdownDeps()

	// Fallback handling of desktop process exit signals, ensuring MITM interception rolls back to the non-intercepted state when the process exits.
	desktopSigCh := make(chan os.Signal, 1)
	signal.Notify(desktopSigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(desktopSigCh)
	go func() {
		<-desktopSigCh
		atomic.StoreInt32(&quitting, 1)
		if app.ctx != nil {
			// Go through the normal Wails exit path (OnBeforeClose → OnShutdown → shutdownDeps).
			// Calling shutdownDeps()+os.Exit directly would tear down native resources such as the
			// tray while the ObjC main loop (cgo) is running and hard-exit the process, causing a SIGBUS crash on exit.
			runtime.Quit(app.ctx)
			return
		}
		// Very early signal before the window has started: just exit directly.
		shutdownDeps()
		os.Exit(0)
	}()

	appMenu := buildAppMenu(app, gatewaySvc)

	go func() {
		chs, _ := configSvc.ListChannels()
		infos := make([]tray.ChannelInfo, 0, len(chs))
		for _, ch := range chs {
			infos = append(infos, tray.ChannelInfo{
				ID:          ch.ChannelID,
				DisplayName: ch.DisplayName,
				Enabled:     ch.Enabled,
			})
		}
		trayMgr.UpdateChannels(infos)
	}()

	err = wails.Run(&options.App{
		Title:  "SeasAGI",
		Width:  1230,
		Height: 720,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 26, G: 26, B: 46, A: 1},
		// Right-click in the webview offers the browser's default context
		// menu (Copy/Paste) in production builds too.
		EnableDefaultContextMenu: true,
		OnStartup: func(ctx context.Context) {
			app.startup(ctx)
			go trayMgr.Run(trayIcon)
			network.OnWake(func() {
				if !gatewaySvc.IsRunning() {
					go gatewaySvc.Start(lifecycleCtx)
				}
			})
			network.OnNetworkChange(func() {
				if gatewaySvc.IsRunning() {
					gatewaySvc.Stop()
					go gatewaySvc.Start(lifecycleCtx)
				}
			})
			if authSvc.IsLoggedIn() {
				go gatewaySvc.Start(lifecycleCtx)
			}
			// R1-2: Periodically refresh the subscription status (routing health + expiry/exhaustion reminders).
			go app.StartMarketGrantWatcher(lifecycleCtx)
			go app.startMarketReporter(lifecycleCtx)
			go app.startHeartbeat(lifecycleCtx)
			go network.WatchSystemEvents(lifecycleCtx)
		},
		OnShutdown: func(_ context.Context) {
			shutdownDeps()
		},
		// Closing the window only hides it: the app stays resident in the background with the tray (standard macOS tray app behavior).
		// Actual quitting is gated uniformly by the quitting flag (tray quit / app menu Cmd+Q / signal).
		OnBeforeClose: func(ctx context.Context) bool {
			if atomic.LoadInt32(&quitting) == 1 {
				return false
			}
			runtime.WindowHide(ctx)
			return true
		},
		// Single-instance lock: bring up the window of the resident instance when launched again.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: "com.seasagi.desktop",
			OnSecondInstanceLaunch: func(_ options.SecondInstanceData) {
				runtime.WindowUnminimise(app.ctx)
				runtime.WindowShow(app.ctx)
			},
		},
		// The rendering layer may only access the main.App facade (CL-S5): internal services such as auth/config/gateway are no longer bound,
		// preventing the rendering layer (including injected pages) from reading platform tokens or plaintext channel keys directly.
		Bind: []interface{}{
			app,
		},
		Menu: appMenu,
		Mac: &mac.Options{
			TitleBar: &mac.TitleBar{
				HideTitleBar: false,
			},
			About: &mac.AboutInfo{
				Title:   "SeasAGI",
				Message: "本地大模型通道切换客户端\nVersion " + buildinfo.Version,
			},
			WebviewIsTransparent: false,
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
		},
	})

	if err != nil {
		println("Error:", err.Error())
	}
}

func buildAppMenu(app *App, gw *gateway.Service) *menu.Menu {
	appMenu := menu.NewMenu()

	port := gw.GetListenPort()
	if port <= 0 {
		port = 4318
	}
	gatewayURL := fmt.Sprintf("http://127.0.0.1:%d/v1", port)

	fileMenu := appMenu.AddSubmenu("SeasAGI")
	fileMenu.AddText("关于 SeasAGI", keys.CmdOrCtrl(""), func(_ *menu.CallbackData) {
		runtime.MessageDialog(app.ctx, runtime.MessageDialogOptions{
			Type:    runtime.InfoDialog,
			Title:   "关于 SeasAGI",
			Message: "SeasAGI v" + buildinfo.Version + "\n本地大模型通道切换客户端\n\n本地网关: " + gatewayURL,
		})
	})
	fileMenu.AddSeparator()
	// Must not occupy Cmd/Ctrl+C: that combination is the system-level copy and must be left to "Edit -> Copy" below.
	fileMenu.AddText("复制网关地址", keys.CmdOrCtrl("shift+c"), func(_ *menu.CallbackData) {
		// Plaintext tokens are assembled in the backend and written straight to the clipboard, bypassing the rendering layer (CL-S5).
		_ = app.CopyGatewaySnippet()
	})
	fileMenu.AddSeparator()
	fileMenu.AddText("隐藏窗口", keys.CmdOrCtrl("h"), func(_ *menu.CallbackData) {
		runtime.WindowHide(app.ctx)
	})
	fileMenu.AddText("显示窗口", keys.CmdOrCtrl("j"), func(_ *menu.CallbackData) {
		runtime.WindowShow(app.ctx)
	})
	fileMenu.AddSeparator()
	fileMenu.AddText("退出", keys.CmdOrCtrl("q"), func(_ *menu.CallbackData) {
		atomic.StoreInt32(&quitting, 1)
		runtime.Quit(app.ctx)
	})

	// Use the native Edit menu (role-based): its Cut/Copy/Paste/Select All
	// items perform the webview's own edit actions. Hand-rolled items with
	// empty callbacks swallow Cmd+C/V entirely — the UI had no working
	// copy path at all.
	appMenu.Append(menu.EditMenu())

	viewMenu := appMenu.AddSubmenu("视图")
	viewMenu.AddText("重新加载", keys.CmdOrCtrl("r"), func(_ *menu.CallbackData) {
		runtime.WindowReload(app.ctx)
	})

	return appMenu
}
