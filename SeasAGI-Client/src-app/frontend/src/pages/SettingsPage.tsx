import { useEffect, useState } from "react";
import { NavLink, useSearchParams } from "react-router-dom";
import { useAppStore } from "../stores/appStore";
import * as cmd from "../utils/commands";
import { useTranslation } from "../i18n";
import { SUPPORTED_LOCALES, type Locale } from "../i18n/index";
import { getErrorMessage } from "../utils/errors";
import type { MITMStatus } from "../utils/types";
import { MITMRoutingPanel } from "../components/MITMRoutingPanel";
import { SemanticRoutingPanel } from "../components/SemanticRoutingPanel";
import { RateLimitPanel } from "./settings/RateLimitPanel";
import { PerfAuditPanel } from "./settings/PerfAuditPanel";
import { MCPGatewayPanel } from "./settings/MCPGatewayPanel";
import { LogRotationPanel } from "./settings/LogRotationPanel";
import { CloudSyncPanel } from "./settings/CloudSyncPanel";
import { MITMInterceptLog } from "./settings/MITMInterceptLog";
import { MITMEnvHint } from "./settings/MITMEnvHint";
import { MarketNodePanel } from "./settings/MarketNodePanel";
import { SecurityPanel } from "./settings/SecurityPanel";

export function SettingsPage() {
  const auth = useAppStore((s) => s.auth);
  const appConfig = useAppStore((s) => s.appConfig);
  const setAuth = useAppStore((s) => s.setAuth);
  const setAppConfig = useAppStore((s) => s.setAppConfig);
  const { t, locale, setLocale } = useTranslation();

  const [searchParams] = useSearchParams();
  const [activeTab, setActiveTab] = useState<"account" | "routing" | "rtk" | "caveman" | "mitm" | "rate-limit" | "performance" | "mcp-gateway" | "market-node" | "security" | "advanced">("account");
  const [routingStrategy, setRoutingStrategy] = useState(appConfig?.routing_strategy || "fallback");
  const [stickyUses, setStickyUses] = useState(appConfig?.sticky_channel_use || 3);
  const [platformApiURL, setPlatformApiURL] = useState("");
  const [platformApiError, setPlatformApiError] = useState("");
  const [mitmStatus, setMitmStatus] = useState<MITMStatus | null>(null);
  const [mitmRules, setMitmRules] = useState<string[]>([]);
  const [mitmNewRule, setMitmNewRule] = useState("");
  const [mitmError, setMitmError] = useState("");
  const [mitmToggling, setMitmToggling] = useState(false);
  const [mitmDomainTests, setMitmDomainTests] = useState<Record<string, { loading: boolean; result: Record<string, any> | null }>>({});
  const [rtkMaxCharsInput, setRtkMaxCharsInput] = useState("");
  const [compactMaxInput, setCompactMaxInput] = useState("");
  const [compactUserInput, setCompactUserInput] = useState("");
  const [compactToolInput, setCompactToolInput] = useState("");
  const [gatewayPort, setGatewayPort] = useState(String(appConfig?.listen_port ?? 4318));
  const [gatewayPortError, setGatewayPortError] = useState("");
  const [gatewayPortNotice, setGatewayPortNotice] = useState("");

  useEffect(() => {
    setGatewayPort(String(appConfig?.listen_port ?? 4318));
  }, [appConfig?.listen_port]);

  // Sync the persisted per-call tool output limit to the input (refresh after config loads or saves successfully).
  useEffect(() => {
    setRtkMaxCharsInput(String(appConfig?.rtk_max_output_chars || 8000));
  }, [appConfig?.rtk_max_output_chars]);

  // Keep the compaction budgets in sync with persisted config.
  useEffect(() => {
    setCompactMaxInput(String(appConfig?.context_compact_max_tokens || 120000));
    setCompactUserInput(String(appConfig?.context_compact_user_tokens || 50000));
    setCompactToolInput(String(appConfig?.context_compact_tool_tokens || 20000));
  }, [
    appConfig?.context_compact_max_tokens,
    appConfig?.context_compact_user_tokens,
    appConfig?.context_compact_tool_tokens,
  ]);

  const handleLogout = async () => {
    try {
      await cmd.logout();
      setAuth({ is_logged_in: false, user_id: null, email: null });
    } catch (e) {
      console.error(e);
    }
  };

  const commitCompactBudgets = () => {
    const max = Number.parseInt(compactMaxInput, 10);
    const user = Number.parseInt(compactUserInput, 10);
    const tool = Number.parseInt(compactToolInput, 10);
    if (!Number.isFinite(max) || max < 8000) {
      setCompactMaxInput(String(appConfig?.context_compact_max_tokens || 120000));
      return;
    }
    if (!Number.isFinite(user) || user < 1000) {
      setCompactUserInput(String(appConfig?.context_compact_user_tokens || 50000));
      return;
    }
    if (!Number.isFinite(tool) || tool < 1000) {
      setCompactToolInput(String(appConfig?.context_compact_tool_tokens || 20000));
      return;
    }
    void saveContextCompact({ max, user, tool });
  };

  const loadMITMState = async () => {
    try {
      const [status, rules] = await Promise.all([
        cmd.getMITMStatus(),
        cmd.getMITMRules(),
      ]);
      setMitmStatus(status);
      setMitmRules(rules);
    } catch (e) {
      console.error(e);
    }
  };

  useEffect(() => {
    void loadMITMState();
  }, []);

  // P3-16: support the ?tab=mitm deep link (jumped from the log page's "create mapping rule").
  useEffect(() => {
    const tab = searchParams.get("tab");
    const valid = ["account", "routing", "rtk", "caveman", "mitm", "rate-limit", "performance", "mcp-gateway", "market-node", "security", "advanced"];
    if (tab && valid.includes(tab)) {
      setActiveTab(tab as typeof activeTab);
    }
  }, [searchParams]);

  useEffect(() => {
    if (activeTab !== "mitm") return undefined;
    const timer = window.setInterval(() => {
      void loadMITMState();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [activeTab]);

  useEffect(() => {
    void (async () => {
      try {
        const baseUrl = await cmd.getPlatformAPIBaseURL();
        setPlatformApiURL(baseUrl);
      } catch {
        // state unavailable, keep defaults
      }
    })();
  }, []);

  const handleSaveRouting = async () => {
    try {
      await cmd.updateRoutingSettings(routingStrategy, stickyUses);
      if (appConfig) {
        setAppConfig({ ...appConfig, routing_strategy: routingStrategy, sticky_channel_use: stickyUses });
      }
    } catch (e) {
      console.error(e);
    }
  };

  const handleSaveGatewayPort = async () => {
    const parsed = Number.parseInt(gatewayPort, 10);
    if (!Number.isFinite(parsed) || parsed < 1024 || parsed > 65535) {
      setGatewayPortNotice("");
      setGatewayPortError(t("settings.gatewayPortInvalid"));
      return;
    }
    try {
      setGatewayPortError("");
      await cmd.setGatewayPort(parsed);
      if (appConfig) {
        setAppConfig({ ...appConfig, listen_port: parsed });
      }
      setGatewayPortNotice(t("settings.gatewayPortSaved"));
      window.setTimeout(() => setGatewayPortNotice(""), 3000);
    } catch (e) {
      setGatewayPortError(getErrorMessage(e, t("settings.saveFailed")));
    }
  };

  const rtkEnabled = appConfig?.rtk_enabled ?? true;
  const cavemanEnabled = appConfig?.caveman_enabled ?? false;

  // Save RTK/Caveman settings to the backend (persist + hot-reload gateway), then update frontend state on success.
  const saveRTKSettings = async (next: { rtk_enabled?: boolean; caveman_enabled?: boolean; caveman_style?: string; rtk_max_output_chars?: number }) => {
    if (!appConfig) return;
    const merged = {
      rtk_enabled: appConfig.rtk_enabled,
      caveman_enabled: appConfig.caveman_enabled,
      caveman_style: appConfig.caveman_style,
      rtk_max_output_chars: appConfig.rtk_max_output_chars || 8000,
      ...next,
    };
    try {
      await cmd.setRTKSettings(merged.rtk_enabled, merged.rtk_max_output_chars, merged.caveman_enabled, merged.caveman_style);
      setAppConfig({ ...appConfig, ...merged });
    } catch (e) {
      console.error(e);
    }
  };

  // Submit the tool output limit: too small a value loses the compression benefit; values below 200 fall back to the original.
  const commitRtkMaxChars = () => {
    const parsed = Number.parseInt(rtkMaxCharsInput, 10);
    if (!Number.isFinite(parsed) || parsed < 200) {
      setRtkMaxCharsInput(String(appConfig?.rtk_max_output_chars || 8000));
      return;
    }
    void saveRTKSettings({ rtk_max_output_chars: parsed });
  };

  const toggleRtkEnabled = () => {
    void saveRTKSettings({ rtk_enabled: !rtkEnabled });
  };

  const toggleCavemanEnabled = () => {
    void saveRTKSettings({ caveman_enabled: !cavemanEnabled });
  };

  const compactEnabled = appConfig?.context_compact_enabled ?? false;

  // Persist compaction settings: partial updates keep the other budgets intact.
  const saveContextCompact = async (next: { enabled?: boolean; max?: number; user?: number; tool?: number }) => {
    if (!appConfig) return;
    const max = next.max ?? (Number.parseInt(compactMaxInput, 10) || appConfig.context_compact_max_tokens || 120000);
    const user = next.user ?? (Number.parseInt(compactUserInput, 10) || appConfig.context_compact_user_tokens || 50000);
    const tool = next.tool ?? (Number.parseInt(compactToolInput, 10) || appConfig.context_compact_tool_tokens || 20000);
    const enabled = next.enabled ?? compactEnabled;
    try {
      await cmd.setContextCompactSettings(enabled, max, user, tool);
      setAppConfig({
        ...appConfig,
        context_compact_enabled: enabled,
        context_compact_max_tokens: max,
        context_compact_user_tokens: user,
        context_compact_tool_tokens: tool,
      });
    } catch (e) {
      console.error(e);
    }
  };

  const handleQuitApp = async () => {
    try {
      await cmd.quitApp();
    } catch (e) {
      console.error(e);
    }
  };

  const handleToggleCardKeyDown = (event: React.KeyboardEvent<HTMLDivElement>, toggle: () => void) => {
    if (event.key !== "Enter" && event.key !== " ") return;
    event.preventDefault();
    toggle();
  };

  return (
    <div className="page settings-page">
      <div className="page-header page-hero">
        <div>
          <h1>{t("settings.title")}</h1>
          <p className="page-subtitle">{t("settings.subtitle")}</p>
        </div>
        <div className="hero-metrics">
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("settings.metricLoginStatus")}</span>
            <strong className="hero-metric-value">{auth.is_logged_in ? t("settings.loggedIn") : t("settings.notLoggedIn")}</strong>
          </div>
        </div>
      </div>

      <div className="tab-bar settings-tab-bar">
        <button className={activeTab === "account" ? "active" : ""} onClick={() => setActiveTab("account")}>{t("settings.account")}</button>
        <button className={activeTab === "routing" ? "active" : ""} onClick={() => setActiveTab("routing")}>{t("settings.routing")}</button>
        <button className={activeTab === "rtk" ? "active" : ""} onClick={() => setActiveTab("rtk")}>{t("settings.rtkTab")}</button>
        <button className={activeTab === "caveman" ? "active" : ""} onClick={() => setActiveTab("caveman")}>{t("settings.cavemanTab")}</button>
        <button className={activeTab === "mitm" ? "active" : ""} onClick={() => setActiveTab("mitm")}>MITM</button>
        <button className={activeTab === "rate-limit" ? "active" : ""} onClick={() => setActiveTab("rate-limit")}>{t("settings.rateLimit")}</button>
        <button className={activeTab === "performance" ? "active" : ""} onClick={() => setActiveTab("performance")}>{t("settings.performance")}</button>
        <button className={activeTab === "mcp-gateway" ? "active" : ""} onClick={() => setActiveTab("mcp-gateway")}>{t("settings.mcpGateway")}</button>
        <button className={activeTab === "market-node" ? "active" : ""} onClick={() => setActiveTab("market-node")}>{t("settings.marketNode")}</button>
        <button className={activeTab === "security" ? "active" : ""} onClick={() => setActiveTab("security")}>{t("settings.securityTab")}</button>
        <button className={activeTab === "advanced" ? "active" : ""} onClick={() => setActiveTab("advanced")}>{t("settings.advanced")}</button>
      </div>

      {activeTab === "account" && (
        <div className="settings-stack">
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.sectionBasic")}</h2>
              <p className="hint">{t("settings.sectionBasicHint")}</p>
            </div>
            <div className="form-group">
              <label>{t("settings.language")}</label>
              <select value={locale} onChange={(e) => setLocale(e.target.value as Locale)}>
                {SUPPORTED_LOCALES.map((l) => (
                  <option key={l.code} value={l.code}>{l.label}</option>
                ))}
              </select>
            </div>

          </div>

          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.platformApiUrl")}</h2>
              <p className="hint">{t("settings.platformApiUrlHint")}</p>
            </div>
            <div className="form-row">
              <div className="form-group" style={{ marginBottom: 0, flex: 1 }}>
                <input
                  value={platformApiURL}
                  onChange={(e) => setPlatformApiURL(e.target.value)}
                  placeholder="https://SeasAGI.ai/api/v1"
                />
              </div>
              <button
                onClick={async () => {
                  try {
                    setPlatformApiError("");
                    const current = appConfig?.platform_api_base_url || "";
                    if (platformApiURL !== current) {
                      // The platform token is sent to this address with requests; custom addresses require confirmation to avoid credential phishing (A-P1-4).
                      const ok = window.confirm(
                        "Your platform login token will be sent to this address. Only use a server you trust. Continue?"
                      );
                      if (!ok) return;
                    }
                    await cmd.setPlatformAPIBaseURL(platformApiURL);
                    if (appConfig) {
                      setAppConfig({ ...appConfig, platform_api_base_url: platformApiURL });
                    }
                  } catch (e) {
                    setPlatformApiError(getErrorMessage(e, t("settings.saveFailed")));
                  }
                }}
                className="btn-primary"
                style={{ height: 40, alignSelf: "flex-end" }}
              >
                {t("settings.platformApiUrlSave")}
              </button>
            </div>
            {platformApiError && <p className="error-msg" style={{ marginTop: 8 }}>{platformApiError}</p>}
          </div>

          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.gatewayPort")}</h2>
              <p className="hint">{t("settings.gatewayPortHint")}</p>
            </div>
            <div className="form-row">
              <div className="form-group" style={{ marginBottom: 0, flex: 1 }}>
                <input
                  type="number"
                  min={1024}
                  max={65535}
                  value={gatewayPort}
                  onChange={(e) => setGatewayPort(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") {
                      e.preventDefault();
                      void handleSaveGatewayPort();
                    }
                  }}
                />
              </div>
              <button
                onClick={() => void handleSaveGatewayPort()}
                className="btn-primary"
                style={{ height: 40, alignSelf: "flex-end" }}
              >
                {t("settings.gatewayPortSave")}
              </button>
            </div>
            {gatewayPortError && <p className="error-msg" style={{ marginTop: 8 }}>{gatewayPortError}</p>}
            {gatewayPortNotice && <p className="form-success" style={{ marginTop: 8 }}>{gatewayPortNotice}</p>}
          </div>

          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.accountStatus")}</h2>
              <p className="hint">{t("settings.accountStatusHint")}</p>
            </div>
            {auth.is_logged_in ? (
              <div className="settings-inline-actions">
                <span className="auth-email-label" style={{ marginBottom: 0 }}>{t("settings.loggedInAs", { email: auth.email || "" })}</span>
                <button onClick={handleLogout} className="btn-secondary btn-sm">{t("settings.logout")}</button>
              </div>
            ) : (
              <p className="auth-email-label" style={{ marginBottom: 0 }}>
                {t("settings.notLoggedInDash")} <NavLink to="/auth" className="link-btn">{t("settings.goLoginRegister")}</NavLink>
              </p>
            )}
          </div>

          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.quitApp")}</h2>
              <p className="hint">{t("settings.quitAppHint")}</p>
            </div>
            <div className="settings-inline-actions">
              <span className="hint" style={{ marginBottom: 0 }}>{t("settings.quitAppDescription")}</span>
              <button onClick={handleQuitApp} className="btn-danger btn-sm">{t("settings.quitAppButton")}</button>
            </div>
          </div>
        </div>
      )}

      {activeTab === "rtk" && (
        <div className="settings-stack">
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.rtkEnabled")}</h2>
              <p className="hint">{t("settings.rtkSectionHint")}</p>
            </div>
            <div
              className={`settings-toggle-card settings-toggle-card-selectable${rtkEnabled ? " is-active" : ""}`}
              role="checkbox"
              aria-checked={rtkEnabled}
              tabIndex={0}
              onClick={toggleRtkEnabled}
              onKeyDown={(event) => handleToggleCardKeyDown(event, toggleRtkEnabled)}
            >
              <div>
                <div className="settings-toggle-title">{t("settings.rtkEnabled")}</div>
                <div className="hint">{t("settings.rtkHint")}</div>
                <div style={{ marginTop: 8, display: "flex", gap: 6, flexWrap: "wrap" }}>
                  <span className="badge badge-blue">{t("settings.rtkBadgeCompression")}</span>
                  <span className="badge badge-green">{t("settings.rtkBadgeRuntime")}</span>
                </div>
              </div>
              <div className="form-checkbox" style={{ marginBottom: 0 }}>
                <input
                  type="checkbox"
                  id="rtkEnabled"
                  checked={rtkEnabled}
                  onClick={(event) => event.stopPropagation()}
                  onChange={(e) => {
                    void saveRTKSettings({ rtk_enabled: e.target.checked });
                  }}
                />
                <label htmlFor="rtkEnabled" onClick={(event) => event.stopPropagation()}>{t("settings.enable")}</label>
              </div>
            </div>

            <div className="form-row" style={{ marginTop: 16 }}>
              <label htmlFor="rtkMaxChars">{t("settings.rtkMaxChars")}</label>
              <input
                id="rtkMaxChars"
                type="number"
                min={200}
                step={500}
                value={rtkMaxCharsInput}
                onChange={(e) => setRtkMaxCharsInput(e.target.value)}
                onBlur={commitRtkMaxChars}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    commitRtkMaxChars();
                  }
                }}
                style={{ maxWidth: 200 }}
                disabled={!rtkEnabled}
              />
              <p className="hint" style={{ marginTop: 6 }}>{t("settings.rtkMaxCharsHint")}</p>
            </div>
          </div>

          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.contextCompactTitle")}</h2>
              <p className="hint">{t("settings.contextCompactHint")}</p>
            </div>
            <div
              className={`settings-toggle-card settings-toggle-card-selectable${compactEnabled ? " is-active" : ""}`}
              role="checkbox"
              aria-checked={compactEnabled}
              tabIndex={0}
              onClick={() => void saveContextCompact({ enabled: !compactEnabled })}
              onKeyDown={(event) =>
                handleToggleCardKeyDown(event, () => void saveContextCompact({ enabled: !compactEnabled }))
              }
            >
              <div>
                <div className="settings-toggle-title">{t("settings.contextCompactTitle")}</div>
                <div className="hint">{t("settings.contextCompactBadge")}</div>
              </div>
              <div className="form-checkbox" style={{ marginBottom: 0 }}>
                <input
                  type="checkbox"
                  id="compactEnabled"
                  checked={compactEnabled}
                  onClick={(event) => event.stopPropagation()}
                  onChange={(e) => void saveContextCompact({ enabled: e.target.checked })}
                />
                <label htmlFor="compactEnabled" onClick={(event) => event.stopPropagation()}>
                  {t("settings.enable")}
                </label>
              </div>
            </div>

            <div className="form-row" style={{ marginTop: 16 }}>
              <label htmlFor="compactMax">{t("settings.contextCompactMax")}</label>
              <input
                id="compactMax"
                type="number"
                min={8000}
                step={10000}
                value={compactMaxInput}
                onChange={(e) => setCompactMaxInput(e.target.value)}
                onBlur={commitCompactBudgets}
                style={{ maxWidth: 200 }}
                disabled={!compactEnabled}
              />
              <p className="hint" style={{ marginTop: 6 }}>{t("settings.contextCompactMaxHint")}</p>
            </div>
            <div className="form-row">
              <label htmlFor="compactUser">{t("settings.contextCompactUser")}</label>
              <input
                id="compactUser"
                type="number"
                min={1000}
                step={5000}
                value={compactUserInput}
                onChange={(e) => setCompactUserInput(e.target.value)}
                onBlur={commitCompactBudgets}
                style={{ maxWidth: 200 }}
                disabled={!compactEnabled}
              />
            </div>
            <div className="form-row">
              <label htmlFor="compactTool">{t("settings.contextCompactTool")}</label>
              <input
                id="compactTool"
                type="number"
                min={1000}
                step={5000}
                value={compactToolInput}
                onChange={(e) => setCompactToolInput(e.target.value)}
                onBlur={commitCompactBudgets}
                style={{ maxWidth: 200 }}
                disabled={!compactEnabled}
              />
            </div>
          </div>
        </div>
      )}

      {activeTab === "caveman" && (
        <div className="settings-stack">
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.cavemanEnabled")}</h2>
              <p className="hint">{t("settings.cavemanSectionHint")}</p>
            </div>
            <div
              className={`settings-toggle-card settings-toggle-card-selectable${cavemanEnabled ? " is-active" : ""}`}
              role="checkbox"
              aria-checked={cavemanEnabled}
              tabIndex={0}
              onClick={toggleCavemanEnabled}
              onKeyDown={(event) => handleToggleCardKeyDown(event, toggleCavemanEnabled)}
            >
              <div>
                <div className="settings-toggle-title">{t("settings.cavemanEnabled")}</div>
                <div className="hint">{t("settings.cavemanHint")}</div>
                <div style={{ marginTop: 8, display: "flex", gap: 6, flexWrap: "wrap" }}>
                  <span className="badge badge-blue">{t("settings.cavemanBadgeOutput")}</span>
                  <span className="badge badge-yellow">{t("settings.cavemanBadgeStyle")}</span>
                </div>
              </div>
              <div className="form-row">
                <div className="form-checkbox" style={{ marginBottom: 0 }}>
                  <input
                    type="checkbox"
                    id="cavemanEnabled"
                    checked={cavemanEnabled}
                    onClick={(event) => event.stopPropagation()}
                    onChange={(e) => {
                      void saveRTKSettings({ caveman_enabled: e.target.checked });
                    }}
                  />
                  <label htmlFor="cavemanEnabled" onClick={(event) => event.stopPropagation()}>{t("settings.enable")}</label>
                </div>
                {cavemanEnabled && (
                  <div className="form-group settings-inline-select" style={{ marginBottom: 0 }}>
                    <select
                      value={appConfig?.caveman_style ?? "concise"}
                      onClick={(event) => event.stopPropagation()}
                      onChange={(e) => {
                        void saveRTKSettings({ caveman_style: e.target.value });
                      }}
                    >
                      <option value="concise">{t("settings.cavemanStyleConcise")}</option>
                      <option value="brief">{t("settings.cavemanStyleBrief")}</option>
                      <option value="minimal">{t("settings.cavemanStyleMinimal")}</option>
                      <option value="terse">{t("settings.cavemanStyleTerse")}</option>
                    </select>
                  </div>
                )}
              </div>
            </div>
          </div>
        </div>
      )}

      {activeTab === "routing" && (
        <div className="settings-stack">
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.routingStrategy")}</h2>
              <p className="hint">{t("settings.routingHint")}</p>
            </div>
            <div className="routing-form-grid">
              <div className="form-group">
                <label>{t("settings.defaultStrategy")}</label>
                <select value={routingStrategy} onChange={(e) => setRoutingStrategy(e.target.value)}>
                  <option value="fallback">{t("settings.fallback")}</option>
                  <option value="round_robin">{t("settings.roundRobin")}</option>
                  <option value="weighted_round_robin">{t("settings.weightedRoundRobin")}</option>
                  <option value="fill_first">{t("settings.fillFirst")}</option>
                  <option value="priority">{t("settings.priority")}</option>
                </select>
              </div>
              {routingStrategy === "round_robin" && (
                <div className="form-group">
                  <label>{t("settings.stickyCount")}</label>
                  <input type="number" value={stickyUses} onChange={(e) => setStickyUses(Number(e.target.value))} />
                </div>
              )}
            </div>
            <p className="hint">
              {routingStrategy === "fallback" ? t("settings.fallbackHint") :
               routingStrategy === "round_robin" ? t("settings.roundRobinHint") :
               routingStrategy === "weighted_round_robin" ? t("settings.weightedRRHint") :
               routingStrategy === "fill_first" ? t("settings.fillFirstHint") :
               routingStrategy === "priority" ? t("settings.priorityHint") :
               t("settings.routingHint")}
            </p>
          </div>

          <SemanticRoutingPanel />

          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.byokTitle")}</h2>
              <p className="hint">{t("settings.byokHint")}</p>
            </div>
            <div className="byok-status-card">
              <div className="byok-title">{t("settings.byokInfoTitle")}</div>
              <div className="byok-desc">
                <p><strong>{t("settings.byokScenarioLabel")}</strong>{t("settings.byokScenarioText")}</p>
                <p><strong>{t("settings.byokCostLabel")}</strong>{t("settings.byokCostText")}</p>
                <p><strong>{t("settings.byokProtectionLabel")}</strong>{t("settings.byokProtectionText")}</p>
                <p><strong>{t("settings.byokUsageLabel")}</strong>{t("settings.byokUsageText")}</p>
              </div>
            </div>
            <label className="toggle-row settings-toggle-block">
              <span>{t("settings.byokToggle")}</span>
              <input type="checkbox" checked={true} onChange={() => {}} />
            </label>
          </div>

          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.autoLaunch")}</h2>
              <p className="hint">{t("settings.autoLaunchHint")}</p>
            </div>
            <div className="settings-inline-actions">
              <button onClick={() => cmd.setAutoLaunch(true)} className="btn-secondary">{t("settings.turnOn")}</button>
              <button onClick={() => cmd.setAutoLaunch(false)} className="btn-secondary">{t("settings.turnOff")}</button>
            </div>
          </div>
          <div className="settings-save-row">
            <button onClick={handleSaveRouting} className="btn-primary">{t("settings.saveRouting")}</button>
          </div>
        </div>
      )}

      {activeTab === "mitm" && (
        <div className="settings-stack">
          {/* One-click toggle */}
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>MITM Proxy</h2>
              <p className="hint">{t("settings.mitmProxySubtitle")}</p>
            </div>
            {mitmError && <div className="error-msg" style={{ marginTop: 12 }}>{mitmError}</div>}
            <div
              className={`settings-toggle-card settings-toggle-card-selectable${mitmStatus?.state === "running" ? " is-active" : ""}`}
              role="switch"
              aria-checked={mitmStatus?.state === "running"}
              tabIndex={0}
              onClick={async () => {
                if (mitmToggling) return;
                const isRunning = mitmStatus?.state === "running";
                setMitmToggling(true);
                try {
                  setMitmError("");
                  if (isRunning) {
                    await cmd.stopMITM();
                  } else {
                    await cmd.startMITM();
                  }
                  await loadMITMState();
                } catch (e) {
                  setMitmError(getErrorMessage(e, isRunning ? t("settings.mitmStopFailed") : t("settings.mitmStartFailed")));
                } finally {
                  setMitmToggling(false);
                }
              }}
              onKeyDown={(event) => {
                if (event.key !== "Enter" && event.key !== " ") return;
                event.preventDefault();
                (event.currentTarget as HTMLElement).click();
              }}
            >
              <div>
                <div className="settings-toggle-title">
                  {mitmToggling
                    ? t("settings.mitmSwitching")
                    : mitmStatus?.state === "running"
                      ? t("settings.mitmStatusEnabled")
                      : t("settings.mitmStatusDisabled")}
                </div>
                <div className="hint">
                  {mitmStatus?.state === "running"
                    ? t("settings.mitmRunningHint", {
                        port: String(mitmStatus.proxy_port ?? "-"),
                        ca: mitmStatus.ca_installed ? t("settings.mitmCaInstalled") : t("settings.mitmCaNotInstalled"),
                        proxy: mitmStatus.system_proxy ? t("settings.mitmProxySet") : t("settings.mitmProxyNotSet"),
                      })
                    : t("settings.mitmEnableHint")}
                </div>
                <div style={{ marginTop: 8, display: "flex", gap: 6, flexWrap: "wrap" }}>
                  <span className={`badge ${mitmStatus?.system_proxy_active ? "badge-green" : "badge-red"}`}>
                    {mitmStatus?.system_proxy_active ? t("settings.mitmProxyActive") : t("settings.mitmProxyInactive")}
                  </span>
                  {mitmStatus?.residual_system_proxy && (
                    <span className="badge badge-yellow">{t("settings.mitmResidualProxy")}</span>
                  )}
                </div>
                {mitmStatus?.last_error && (
                  <div className="error-msg" style={{ marginTop: 8 }}>{mitmStatus.last_error}</div>
                )}
              </div>
              <div className="form-checkbox" style={{ marginBottom: 0 }}>
                <input
                  type="checkbox"
                  checked={mitmStatus?.state === "running"}
                  readOnly
                  style={{ width: 20, height: 20 }}
                />
              </div>
            </div>
          </div>

          {/* Domain config + connectivity check */}
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.mitmDomainsTitle")}</h2>
              <p className="hint">{t("settings.mitmDomainsHint")}</p>
            </div>
            <div className="form-row">
              <div className="form-group" style={{ marginBottom: 0, flex: 1 }}>
                <input
                  value={mitmNewRule}
                  onChange={(e) => setMitmNewRule(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && mitmNewRule.trim()) {
                      (e.currentTarget as HTMLElement).blur();
                    }
                  }}
                  placeholder="api.example.com"
                />
              </div>
              <button
                onClick={async () => {
                  if (!mitmNewRule.trim()) return;
                  try {
                    setMitmError("");
                    await cmd.addMITMRule(mitmNewRule.trim());
                    setMitmNewRule("");
                    await loadMITMState();
                  } catch (e) {
                    setMitmError(getErrorMessage(e, t("settings.mitmAddDomainFailed")));
                  }
                }}
                className="btn-primary btn-sm"
                style={{ height: 40, alignSelf: "flex-end" }}
              >
                {t("settings.mitmAdd")}
              </button>
            </div>
            <div style={{ marginTop: 12 }}>
              {mitmRules.length === 0 && (
                <p className="hint">{t("settings.mitmNoDomains")}</p>
              )}
              {mitmRules.map((domain) => {
                const testState = mitmDomainTests[domain];
                const testResult = testState?.result;
                return (
                  <div key={domain} style={{ display: "flex", alignItems: "center", gap: 8, marginBottom: 8, flexWrap: "wrap" }}>
                    <span className="hint" style={{ marginBottom: 0, minWidth: 180, fontFamily: "monospace" }}>{domain}</span>
                    {testState?.loading && <span className="badge badge-yellow">{t("settings.mitmTesting")}</span>}
                    {testResult && !testState?.loading && (
                      <>
                        <span className={`badge ${testResult.reachable ? "badge-green" : "badge-red"}`}>
                          {testResult.reachable
                            ? t("settings.mitmReachable", { status: String(testResult.status_code ?? "-") })
                            : t("settings.mitmUnreachable")}
                        </span>
                        {testResult.intercepted && <span className="badge badge-blue">{t("settings.mitmIntercepted")}</span>}
                        {testResult.latency_ms > 0 && <span className="hint" style={{ marginBottom: 0 }}>{testResult.latency_ms}ms</span>}
                        {testResult.error && <span className="hint" style={{ marginBottom: 0, color: "var(--error, #e53e3e)" }}>{String(testResult.error).slice(0, 60)}</span>}
                      </>
                    )}
                    <div style={{ marginLeft: "auto", display: "flex", gap: 4 }}>
                      <button
                        onClick={async () => {
                          setMitmDomainTests((prev) => ({ ...prev, [domain]: { loading: true, result: null } }));
                          try {
                            const result = await cmd.testMITMDomain(domain);
                            setMitmDomainTests((prev) => ({ ...prev, [domain]: { loading: false, result } }));
                          } catch (e) {
                            setMitmDomainTests((prev) => ({ ...prev, [domain]: { loading: false, result: { reachable: false, error: String(e) } } }));
                          }
                        }}
                        className="btn-secondary btn-sm"
                        disabled={mitmStatus?.state !== "running" || testState?.loading}
                      >
                        {t("settings.mitmTest")}
                      </button>
                      <button
                        onClick={async () => {
                          try {
                            setMitmError("");
                            await cmd.removeMITMRule(domain);
                            setMitmDomainTests((prev) => {
                              const next = { ...prev };
                              delete next[domain];
                              return next;
                            });
                            await loadMITMState();
                          } catch (e) {
                            setMitmError(getErrorMessage(e, t("settings.mitmRemoveDomainFailed")));
                          }
                        }}
                        className="btn-danger btn-sm"
                      >
                        {t("settings.mitmRemove")}
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>

          {/* Routing mapping editor + interception overview */}
          <MITMRoutingPanel />

          {/* Interception log */}
          {mitmStatus?.state === "running" && (
            <MITMInterceptLog />
          )}

          {/* CLI compatibility hint */}
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.mitmCliCompatTitle")}</h2>
              <p className="hint">{t("settings.mitmCliCompatHint")}</p>
            </div>
            <MITMEnvHint running={mitmStatus?.state === "running"} />
          </div>

          {/* Known limitations (not intercepted) */}
          <div className="tab-content section-card">
            <div className="section-heading">
              <h2>{t("settings.mitmLimitationsTitle")}</h2>
              <p className="hint">{t("settings.mitmLimitationsHint")}</p>
            </div>
            <ul className="hint" style={{ margin: 0, paddingLeft: 20, lineHeight: 1.9 }}>
              <li><strong>{t("settings.mitmLimitation1Title")}</strong>：{t("settings.mitmLimitation1Desc")}</li>
              <li><strong>{t("settings.mitmLimitation2Title")}</strong>：{t("settings.mitmLimitation2Desc")}</li>
              <li><strong>{t("settings.mitmLimitation3Title")}</strong>：{t("settings.mitmLimitation3Desc")}</li>
              <li><strong>{t("settings.mitmLimitation4Title")}</strong>：{t("settings.mitmLimitation4Desc")}</li>
              <li><strong>{t("settings.mitmLimitation5Title")}</strong>：{t("settings.mitmLimitation5Desc")}</li>
            </ul>
            <p className="hint" style={{ marginTop: 8 }}>{t("settings.mitmWebSocketNote")}</p>
          </div>
        </div>
      )}

      {activeTab === "rate-limit" && (
        <div className="settings-stack">
          <RateLimitPanel />
        </div>
      )}

      {activeTab === "performance" && (
        <div className="settings-stack">
          <PerfAuditPanel />
        </div>
      )}

      {activeTab === "mcp-gateway" && (
        <div className="settings-stack">
          <MCPGatewayPanel />
        </div>
      )}

      {activeTab === "market-node" && (
        <div className="settings-stack">
          <MarketNodePanel />
        </div>
      )}

      {activeTab === "security" && (
        <div className="settings-stack">
          <SecurityPanel />
        </div>
      )}

      {activeTab === "advanced" && (
        <div className="settings-stack">
          <LogRotationPanel />
          <CloudSyncPanel />
        </div>
      )}
    </div>
  );
}
