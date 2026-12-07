import { useEffect, useState } from "react";
import { NavLink, useSearchParams } from "react-router-dom";
import { useAppStore } from "../stores/appStore";
import * as cmd from "../utils/commands";
import { useTranslation } from "../i18n";
import { SUPPORTED_LOCALES, type Locale } from "../i18n/index";
import { getErrorMessage } from "../utils/errors";
import type { MITMStatus, GuardrailHit, SecurityConfig, ResponseCacheConfig, ResponseCacheStats } from "../utils/types";
import { MITMRoutingPanel } from "../components/MITMRoutingPanel";
import { SemanticRoutingPanel } from "../components/SemanticRoutingPanel";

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

  const handleLogout = async () => {
    try {
      await cmd.logout();
      setAuth({ is_logged_in: false, user_id: null, email: null });
    } catch (e) {
      console.error(e);
    }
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
                  placeholder="https://seasagi.seasx.ai/api/v1"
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

function RateLimitPanel() {
  const { t } = useTranslation();
  const [config, setConfig] = useState<Record<string, any> | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);

  const loadConfig = async () => {
    setLoading(true);
    try {
      const cfg = await cmd.getRateLimitConfig();
      setConfig(cfg);
    } catch {
      setError("Failed to load rate limit config");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => { loadConfig(); }, []);

  const handleSave = async () => {
    if (!config) return;
    setSaving(true);
    setError("");
    setSuccess(false);
    try {
      await cmd.setRateLimitConfig(config);
      setSuccess(true);
      setTimeout(() => setSuccess(false), 3000);
    } catch (err) {
      setError(getErrorMessage(err, "Failed to save rate limit config"));
    } finally {
      setSaving(false);
    }
  };

  const update = (key: string, value: any) => {
    setConfig(prev => prev ? { ...prev, [key]: value } : prev);
  };

  if (loading) return <div className="loading-state">{t("common.loading")}</div>;

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t("settings.rateLimit")}</h2>
        <p className="hint">{t("rateLimit.subtitle")}</p>
      </div>

      {error && <div className="form-error">{error}</div>}
      {success && <div className="form-success">{t("rateLimit.saved")}</div>}

      <div className="settings-toggle-card" style={{ marginBottom: 16 }}>
        <div>
          <strong>{t("rateLimit.enable")}</strong>
          <p className="hint" style={{ marginTop: 4 }}>{t("rateLimit.enableHint")}</p>
        </div>
        <label className="toggle-switch">
          <input type="checkbox" checked={!!config?.enabled} onChange={(e) => update("enabled", e.target.checked)} />
          <span className="toggle-slider" />
        </label>
      </div>

      <div className="form-grid" style={{ gridTemplateColumns: "1fr 1fr", gap: 16 }}>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.defaultRPM")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.default_rpm ?? 0}
            onChange={(e) => update("default_rpm", parseInt(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.defaultRPMHint")}</p>
        </div>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.defaultTPM")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.default_tpm ?? 0}
            onChange={(e) => update("default_tpm", parseInt(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.defaultTPMHint")}</p>
        </div>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.minInterval")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.min_interval_ms ?? 0}
            onChange={(e) => update("min_interval_ms", parseInt(e.target.value) || 0)}
            placeholder="0 = no minimum"
          />
          <p className="hint">{t("rateLimit.minIntervalHint")}</p>
        </div>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.maxConcurrent")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.max_concurrent ?? 0}
            onChange={(e) => update("max_concurrent", parseInt(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.maxConcurrentHint")}</p>
        </div>
        <div className="form-group" style={{ gridColumn: "span 2" }}>
          <label className="form-label">{t("rateLimit.maxWait")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.max_wait_ms ?? 15000}
            onChange={(e) => update("max_wait_ms", parseInt(e.target.value) || 0)}
            placeholder="15000"
          />
          <p className="hint">{t("rateLimit.maxWaitHint")}</p>
        </div>
        <div className="form-group" style={{ gridColumn: "span 2" }}>
          <label className="form-label">{t("rateLimit.monthlyCostLimit")}</label>
          <input
            type="number"
            step="0.01"
            className="form-input"
            value={config?.monthly_cost_limit_usd ?? 0}
            onChange={(e) => update("monthly_cost_limit_usd", parseFloat(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.monthlyCostLimitHint")}</p>
        </div>
      </div>

      <div style={{ marginTop: 16, display: "flex", gap: 12 }}>
        <button className="btn btn-primary" onClick={handleSave} disabled={saving}>
          {saving ? t("common.submitting") : t("common.save")}
        </button>
        <button className="btn btn-secondary" onClick={loadConfig}>
          {t("common.reset")}
        </button>
      </div>
    </div>
  );
}

function PerfAuditPanel() {
  const { t } = useTranslation();
  const [report, setReport] = useState<Record<string, any> | null>(null);
  const [loading, setLoading] = useState(false);

  const loadReport = async () => {
    setLoading(true);
    try {
      const r = await cmd.getPerfAuditReport();
      setReport(r);
    } catch {
      // ignore
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => { loadReport(); }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('settings.performance')}</h2>
        <p className="hint">{t('perf.subtitle')}</p>
        <button className="btn btn-primary btn-sm" onClick={loadReport} disabled={loading} style={{ marginTop: 8 }}>
          {loading ? t('diagnostics.running') : t('perf.refresh')}
        </button>
      </div>
      {report && (
        <div className="diag-grid">
          <div className="diag-card">
            <span className="diag-label">{t('perf.totalFindings')}</span>
            <span className="diag-value">{report.total_findings || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.slowRequests')}</span>
            <span className="badge-red">{report.slow_requests || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.totalRequests')}</span>
            <span className="diag-value">{report.total_requests || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.goroutines')}</span>
            <span className="diag-value">{report.goroutine_count || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.heapAlloc')}</span>
            <span className="diag-value">{Number(report.heap_alloc_mb || 0).toFixed(1)} MB</span>
          </div>
        </div>
      )}
      {report?.findings && Array.isArray(report.findings) && report.findings.length > 0 && (
        <table className="diag-table" style={{ marginTop: 16 }}>
          <thead>
            <tr>
              <th>{t('perf.category')}</th>
              <th>{t('perf.title')}</th>
              <th>{t('perf.effort')}</th>
              <th>{t('perf.impact')}</th>
              <th>{t('perf.score')}</th>
            </tr>
          </thead>
          <tbody>
            {(report.findings as any[]).map((f, i) => (
              <tr key={i}>
                <td>{f.category}</td>
                <td>{f.title}</td>
                <td>{f.effort}</td>
                <td>{f.impact}</td>
                <td><span className="badge-blue">{f.score?.toFixed(1)}</span></td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}

function MCPGatewayPanel() {
  const { t } = useTranslation();
  const [tools, setTools] = useState<Record<string, any>[]>([]);
  const [auditLog, setAuditLog] = useState<Record<string, any>[]>([]);

  useEffect(() => {
    (async () => {
      try {
        const tl = await cmd.getMCPGatewayTools();
        setTools(tl || []);
        const al = await cmd.getMCPAuditLog();
        setAuditLog(al || []);
      } catch {
        // ignore
      }
    })();
  }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('settings.mcpGateway')}</h2>
        <p className="hint">{t('mcp.subtitle')}</p>
      </div>
      <h4>{t('mcp.tools')} ({tools.length})</h4>
      <table className="diag-table" style={{ marginTop: 8 }}>
        <thead>
          <tr><th>{t('mcp.toolName')}</th><th>{t('mcp.description')}</th></tr>
        </thead>
        <tbody>
          {tools.map((tool, i) => (
            <tr key={i}>
              <td><span className="badge-blue">{tool.name}</span></td>
              <td>{tool.description}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {auditLog.length > 0 && (
        <>
          <h4 style={{ marginTop: 16 }}>{t('mcp.auditLog')}</h4>
          <table className="diag-table" style={{ marginTop: 8 }}>
            <thead>
              <tr><th>{t('mcp.toolName')}</th><th>{t('mcp.success')}</th><th>{t('mcp.timestamp')}</th></tr>
            </thead>
            <tbody>
              {auditLog.map((log, i) => (
                <tr key={i}>
                  <td>{log.tool_name}</td>
                  <td><span className={log.success ? "badge-green" : "badge-red"}>{log.success ? "OK" : "FAIL"}</span></td>
                  <td>{log.timestamp}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </div>
  );
}

function LogRotationPanel() {
  const { t } = useTranslation();
  const [config, setConfig] = useState<Record<string, any> | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const c = await cmd.getLogRotationConfig();
        setConfig(c);
      } catch {
        // ignore
      }
    })();
  }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('logRotation.title')}</h2>
        <p className="hint">{t('logRotation.subtitle')}</p>
      </div>
      {config && (
        <div className="diag-grid">
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.maxFileSize')}</span>
            <span className="diag-value">{config.max_file_size_mb} MB</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.retentionDays')}</span>
            <span className="diag-value">{config.retention_days} {t('logRotation.days')}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.maxFiles')}</span>
            <span className="diag-value">{config.max_files}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.currentSize')}</span>
            <span className="diag-value">{config.current_size_mb} MB</span>
          </div>
        </div>
      )}
    </div>
  );
}

function CloudSyncPanel() {
  const { t } = useTranslation();
  const [status, setStatus] = useState<Record<string, any> | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const s = await cmd.getCloudSyncStatus();
        setStatus(s);
      } catch {
        // ignore
      }
    })();
  }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('cloudSync.title')}</h2>
        <p className="hint">{t('cloudSync.subtitle')}</p>
      </div>
      {status && (
        <>
          <div className="diag-grid">
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.hmacEnabled')}</span>
              <span className={status.hmac_enabled ? "badge-green" : "badge-red"}>{status.hmac_enabled ? 'ON' : 'OFF'}</span>
            </div>
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.versionHash')}</span>
              <span className="diag-value" style={{ fontFamily: 'monospace', fontSize: 11 }}>{(status.version_hash || '').slice(0, 16) || '-'}</span>
            </div>
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.lastSync')}</span>
              <span className="diag-value">{status.last_sync || '-'}</span>
            </div>
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.conflicts')}</span>
              <span className={status.conflict_count > 0 ? "badge-red" : "badge-green"}>{status.conflict_count || 0}</span>
            </div>
          </div>
          {status.conflicts && Array.isArray(status.conflicts) && status.conflicts.length > 0 && (
            <table className="diag-table" style={{ marginTop: 16 }}>
              <thead>
                <tr><th>{t('cloudSync.conflictType')}</th><th>{t('cloudSync.conflictDetail')}</th></tr>
              </thead>
              <tbody>
                {(status.conflicts as any[]).map((c, i) => (
                  <tr key={i}>
                    <td>{c.type}</td>
                    <td>{c.detail}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </>
      )}
    </div>
  );
}

function MITMInterceptLog() {
  const { t } = useTranslation();
  const [intercepts, setIntercepts] = useState<Record<string, any>[]>([]);

  useEffect(() => {
    const timer = window.setInterval(async () => {
      try {
        const data = await cmd.getMITMRecentIntercepts(20);
        setIntercepts(data || []);
      } catch {
        // ignore
      }
    }, 3000);
    return () => window.clearInterval(timer);
  }, []);

  if (intercepts.length === 0) {
    return null;
  }

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t("settings.mitmInterceptLogTitle")}</h2>
        <p className="hint">{t("settings.mitmInterceptLogHint")}</p>
      </div>
      <div style={{ overflowX: "auto" }}>
        <table style={{ width: "100%", fontSize: 13, borderCollapse: "collapse" }}>
          <thead>
            <tr style={{ textAlign: "left", borderBottom: "1px solid var(--border, #333)" }}>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColTime")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColMethod")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColDomain")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColPath")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColStatus")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColLatency")}</th>
            </tr>
          </thead>
          <tbody>
            {intercepts.slice().reverse().map((entry, i) => (
              <tr key={i} style={{ borderBottom: "1px solid var(--border-light, #222)" }}>
                <td style={{ padding: "4px 8px", color: "var(--text-secondary, #888)" }}>
                  {entry.time ? new Date(entry.time).toLocaleTimeString() : "-"}
                </td>
                <td style={{ padding: "4px 8px" }}>{entry.method || "-"}</td>
                <td style={{ padding: "4px 8px", fontFamily: "monospace" }}>{entry.host || "-"}</td>
                <td style={{ padding: "4px 8px", fontFamily: "monospace", maxWidth: 200, overflow: "hidden", textOverflow: "ellipsis" }}>{entry.path || "-"}</td>
                <td style={{ padding: "4px 8px" }}>
                  <span className={`badge ${entry.status >= 200 && entry.status < 400 ? "badge-green" : "badge-red"}`}>
                    {entry.status || "-"}
                  </span>
                </td>
                <td style={{ padding: "4px 8px" }}>{entry.duration_ms ? `${entry.duration_ms.toFixed(1)}ms` : "-"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function MITMEnvHint({ running }: { running: boolean }) {
  const { t } = useTranslation();
  const [hint, setHint] = useState<Record<string, string> | null>(null);

  useEffect(() => {
    if (!running) return;
    void (async () => {
      try {
        const result = await cmd.getMITMEnvHint();
        setHint(result);
      } catch (e) {
        console.error(e);
      }
    })();
  }, [running]);

  if (!running || !hint) {
    return <p className="hint">{t("settings.mitmEnvHint")}</p>;
  }

  return (
    <div>
      <p className="hint">Shell: <strong>{hint.shell}</strong></p>
      <div className="form-row" style={{ marginTop: 8 }}>
        <code style={{ flex: 1, padding: 8, background: "var(--bg-code, #1e1e1e)", borderRadius: 4, fontSize: 13, overflowX: "auto", whiteSpace: "nowrap" }}>
          {hint.export_cmds}
        </code>
        <button
          onClick={() => navigator.clipboard?.writeText(hint.export_cmds)}
          className="btn-secondary btn-sm"
          style={{ height: 40 }}
          aria-label={t("settings.mitmCopy")}
        >
          {t("settings.mitmCopy")}
        </button>
      </div>
      <p className="hint" style={{ marginTop: 8 }}>{t("settings.mitmUnsetHint")}</p>
      <div className="form-row" style={{ marginTop: 4 }}>
        <code style={{ flex: 1, padding: 8, background: "var(--bg-code, #1e1e1e)", borderRadius: 4, fontSize: 13, overflowX: "auto", whiteSpace: "nowrap" }}>
          {hint.unset_cmds}
        </code>
        <button
          onClick={() => navigator.clipboard?.writeText(hint.unset_cmds)}
          className="btn-secondary btn-sm"
          style={{ height: 40 }}
          aria-label={t("settings.mitmCopy")}
        >
          {t("settings.mitmCopy")}
        </button>
      </div>
    </div>
  );
}

// MarketNodePanel is the A-side node (Inbound Relay) settings panel (P2-1).
// Credentials stay on this machine; the enterprise relay only forwards traffic to this node via signed requests.
function MarketNodePanel() {
  const { t } = useTranslation();
  const [status, setStatus] = useState<Record<string, any> | null>(null);
  const [nodeURL, setNodeURL] = useState("");
  const [models, setModels] = useState("");
  const [protocols, setProtocols] = useState("openai-chat");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  const splitList = (value: string) =>
    value
      .split(",")
      .map((v) => v.trim())
      .filter(Boolean);

  const load = async () => {
    try {
      const s = await cmd.getMarketNodeStatus();
      setStatus(s);
      setNodeURL(String(s.node_url || ""));
      setModels(Array.isArray(s.models) ? s.models.join(", ") : "");
      const proto = Array.isArray(s.wire_protocols) && s.wire_protocols.length > 0 ? s.wire_protocols : ["openai-chat"];
      setProtocols(proto.join(", "));
    } catch (e) {
      setStatus(null);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleEnable = async () => {
    setBusy(true);
    setMessage(null);
    try {
      const next = await cmd.registerMarketNode(
        nodeURL.trim(),
        splitList(models),
        splitList(protocols),
      );
      setStatus(next);
      setNodeURL(String(next.node_url || nodeURL));
      setMessage({ ok: true, text: t("settings.marketNodeSaved") });
    } catch (e) {
      setMessage({ ok: false, text: getErrorMessage(e, t("settings.marketNodeSaveFailed")) });
    } finally {
      setBusy(false);
    }
  };

  const handleDisable = async () => {
    setBusy(true);
    setMessage(null);
    try {
      await cmd.disableMarketNode();
      await load();
      setMessage({ ok: true, text: t("settings.marketNodeDisabled") });
    } catch (e) {
      setMessage({ ok: false, text: getErrorMessage(e, t("settings.marketNodeSaveFailed")) });
    } finally {
      setBusy(false);
    }
  };

  const enabled = Boolean(status?.enabled);
  const remote = (status?.remote || {}) as Record<string, any>;
  const remoteStatus = String(remote.status || "");
  const remoteStatusLabel = remoteStatus === "online"
    ? t("settings.marketNodeOnline")
    : remoteStatus === "degraded"
      ? t("settings.marketNodeDegraded")
      : remoteStatus === "offline"
        ? t("settings.marketNodeOffline")
        : "";

  return (
    <>
      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.marketNode")}</h2>
          <p className="hint">{t("settings.marketNodeHint")}</p>
        </div>
        <div className="settings-inline-actions" style={{ marginBottom: 12 }}>
          <span className={`badge ${enabled ? "badge-green" : "badge-gray"}`}>
            {enabled ? t("settings.marketNodeStatusEnabled") : t("settings.marketNodeStatusDisabled")}
          </span>
          {remoteStatusLabel && (
            <span className={`badge ${remoteStatus === "online" ? "badge-green" : remoteStatus === "degraded" ? "badge-yellow" : "badge-red"}`}>
              {remoteStatusLabel}
            </span>
          )}
          <span className="hint" style={{ marginBottom: 0 }}>
            {t("settings.marketNodeListenPort", { port: String(status?.listen_port ?? "-") })}
            {" · "}
            {status?.gateway_running ? t("settings.marketNodeGatewayRunning") : t("settings.marketNodeGatewayStopped")}
          </span>
        </div>
        {enabled && (
          <div className="hint" style={{ marginBottom: 12 }}>
            <div>{t("settings.marketNodeId")}: <code>{String(status?.node_id || remote.node_id || "-")}</code></div>
            <div>{t("settings.marketNodeUrl")}: <code>{String(status?.node_url || remote.node_url || "-")}</code></div>
            {remote.last_seen_at && (
              <div>{t("settings.marketNodeLastSeen")}: {String(remote.last_seen_at)}</div>
            )}
          </div>
        )}
        <div className="form-group">
          <label>{t("settings.marketNodeUrlLabel")}</label>
          <input
            className="form-input"
            value={nodeURL}
            onChange={(e) => setNodeURL(e.target.value)}
            placeholder="https://your-node.example.com"
          />
          <p className="hint">{t("settings.marketNodeUrlHint")}</p>
        </div>
        <div className="form-group">
          <label>{t("settings.marketNodeModels")}</label>
          <input
            className="form-input"
            value={models}
            onChange={(e) => setModels(e.target.value)}
            placeholder="claude-sonnet-4-5, gpt-5"
          />
          <p className="hint">{t("settings.marketNodeModelsHint")}</p>
        </div>
        <div className="form-group">
          <label>{t("settings.marketNodeProtocols")}</label>
          <input
            className="form-input"
            value={protocols}
            onChange={(e) => setProtocols(e.target.value)}
            placeholder="openai-chat, anthropic, openai-responses, gemini"
          />
          <p className="hint">{t("settings.marketNodeProtocolsHint")}</p>
        </div>
        {message && (
          <div className={message.ok ? "form-success" : "form-error"} style={{ marginBottom: 12 }}>
            {message.text}
          </div>
        )}
        <div className="settings-inline-actions">
          <button className="btn-primary btn-sm" onClick={handleEnable} disabled={busy || !nodeURL.trim()}>
            {busy ? t("common.loading") : t("settings.marketNodeEnable")}
          </button>
          {enabled && (
            <button className="btn-danger btn-sm" onClick={handleDisable} disabled={busy}>
              {t("settings.marketNodeDisable")}
            </button>
          )}
        </div>
      </div>

      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.marketNodeGatewayTitle")}</h2>
          <p className="hint">{t("settings.marketNodeGatewayHint")}</p>
        </div>
        <ul className="hint" style={{ margin: 0, paddingLeft: 20, lineHeight: 1.9 }}>
          <li>{t("settings.marketNodeTip1")}</li>
          <li>{t("settings.marketNodeTip2")}</li>
          <li>{t("settings.marketNodeTip3")}</li>
        </ul>
      </div>
    </>
  );
}

// SecurityPanel aggregates content governance (ENH-5) and response cache (ENH-6) config and hit visualization.
function SecurityPanel() {
  const { t } = useTranslation();
  const [security, setSecurity] = useState<SecurityConfig | null>(null);
  const [cache, setCache] = useState<ResponseCacheConfig | null>(null);
  const [hits, setHits] = useState<GuardrailHit[]>([]);
  const [cacheStats, setCacheStats] = useState<ResponseCacheStats | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);

  const load = async () => {
    try {
      const [sec, ccfg, cstats, hitList] = await Promise.all([
        cmd.getSecurityConfig(),
        cmd.getResponseCacheConfig(),
        cmd.getResponseCacheStats(),
        cmd.getGuardrailHits(20),
      ]);
      setSecurity(sec);
      setCache(ccfg);
      setCacheStats(cstats);
      setHits(hitList || []);
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const persistSecurity = async (next: SecurityConfig) => {
    setSaving(true);
    setSuccess(false);
    setError("");
    try {
      await cmd.setSecurityConfig(next);
      setSecurity(next);
      setSuccess(true);
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    } finally {
      setSaving(false);
    }
  };

  const persistCache = async (next: ResponseCacheConfig) => {
    setSaving(true);
    setSuccess(false);
    setError("");
    try {
      await cmd.setResponseCacheConfig(next);
      setCache(next);
      setCacheStats(await cmd.getResponseCacheStats());
      setSuccess(true);
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    } finally {
      setSaving(false);
    }
  };

  const handleResetCache = async () => {
    try {
      await cmd.resetResponseCache();
      setCacheStats(await cmd.getResponseCacheStats());
      setHits([]);
      void load();
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    }
  };

  if (!security || !cache) {
    return (
      <div className="tab-content section-card">
        <p className="hint">{t("common.loading")}</p>
      </div>
    );
  }

  const injectionAction = security.prompt_injection_action || "log";
  const hitRate = cacheStats ? cacheStats.hit_rate.toFixed(1) : "0.0";
  const savedUSD = cacheStats ? (cacheStats.saved_cost_micro / 1_000_000).toFixed(4) : "0.0000";

  return (
    <>
      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.guardrailTitle")}</h2>
          <p className="hint">{t("settings.guardrailHint")}</p>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${security.pii_masking_enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailPII")}</div>
            <div className="hint">{t("settings.guardrailPIIHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="piiMasking"
              checked={security.pii_masking_enabled}
              disabled={saving}
              onChange={(e) => void persistSecurity({ ...security, pii_masking_enabled: e.target.checked })}
            />
            <label htmlFor="piiMasking">{t("settings.enable")}</label>
          </div>
        </div>

        <div className="settings-toggle-card">
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailInjection")}</div>
            <div className="hint">{t("settings.guardrailInjectionHint")}</div>
          </div>
          <select
            value={injectionAction}
            disabled={saving}
            onChange={(e) => void persistSecurity({ ...security, prompt_injection_action: e.target.value })}
          >
            <option value="off">{t("settings.guardrailActionOff")}</option>
            <option value="log">{t("settings.guardrailActionLog")}</option>
            <option value="block">{t("settings.guardrailActionBlock")}</option>
          </select>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${security.error_sanitize_enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailSanitize")}</div>
            <div className="hint">{t("settings.guardrailSanitizeHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="errorSanitize"
              checked={security.error_sanitize_enabled}
              disabled={saving}
              onChange={(e) => void persistSecurity({ ...security, error_sanitize_enabled: e.target.checked })}
            />
            <label htmlFor="errorSanitize">{t("settings.enable")}</label>
          </div>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${security.model_guardrail_enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailModelTitle")}</div>
            <div className="hint">{t("settings.guardrailModelHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="modelGuardrail"
              checked={!!security.model_guardrail_enabled}
              disabled={saving}
              onChange={(e) => void persistSecurity({ ...security, model_guardrail_enabled: e.target.checked })}
            />
            <label htmlFor="modelGuardrail">{t("settings.enable")}</label>
          </div>
        </div>

        {security.model_guardrail_enabled && (
          <div className="settings-toggle-card" style={{ flexDirection: "column", alignItems: "stretch", gap: 12 }}>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelEndpoint")}</label>
              <input
                className="form-input"
                value={security.model_guardrail_endpoint || ""}
                disabled={saving}
                onChange={(e) => setSecurity({ ...security, model_guardrail_endpoint: e.target.value })}
                onBlur={() => void persistSecurity(security)}
              />
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelName")}</label>
              <input
                className="form-input"
                value={security.model_guardrail_model || ""}
                disabled={saving}
                onChange={(e) => setSecurity({ ...security, model_guardrail_model: e.target.value })}
                onBlur={() => void persistSecurity(security)}
              />
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelThreshold")}</label>
              <input
                className="form-input"
                type="number"
                min={0}
                max={1}
                step={0.05}
                value={security.model_guardrail_threshold ?? 0.7}
                disabled={saving}
                onChange={(e) => setSecurity({ ...security, model_guardrail_threshold: Number(e.target.value) })}
                onBlur={() => void persistSecurity(security)}
              />
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelAction")}</label>
              <select
                value={security.model_guardrail_action || "block"}
                disabled={saving}
                onChange={(e) => void persistSecurity({ ...security, model_guardrail_action: e.target.value })}
              >
                <option value="warn">{t("settings.guardrailActionLog")}</option>
                <option value="block">{t("settings.guardrailActionBlock")}</option>
              </select>
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelOnUnavailable")}</label>
              <select
                value={security.model_guardrail_on_unavailable || "fail_closed"}
                disabled={saving}
                onChange={(e) => void persistSecurity({ ...security, model_guardrail_on_unavailable: e.target.value })}
              >
                <option value="fail_closed">{t("settings.guardrailModelFailClosed")}</option>
                <option value="allow_with_audit">{t("settings.guardrailModelAllowAudit")}</option>
              </select>
            </div>
            <p className="hint">{t("settings.guardrailModelApiKeyHint")}</p>
          </div>
        )}
      </div>

      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.guardrailHitsTitle")}</h2>
          <p className="hint">{t("settings.guardrailHitsHint")}</p>
        </div>
        {hits.length === 0 ? (
          <p className="hint">{t("settings.guardrailHitsEmpty")}</p>
        ) : (
          <ul className="hint" style={{ margin: 0, paddingLeft: 0, listStyle: "none", lineHeight: 1.9 }}>
            {hits.map((h, idx) => (
              <li key={`${h.rule}-${h.at}-${idx}`} style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
                <span className="badge badge-blue">{h.stage}</span>
                <strong>{h.rule}</strong>
                <span className="badge badge-green">{h.mode}</span>
                <span style={{ opacity: 0.7 }}>{new Date(h.at).toLocaleString()}</span>
              </li>
            ))}
          </ul>
        )}
      </div>

      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.responseCacheTitle")}</h2>
          <p className="hint">{t("settings.responseCacheHint")}</p>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${cache.enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.responseCacheEnable")}</div>
            <div className="hint">{t("settings.responseCacheEnableHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="responseCache"
              checked={cache.enabled}
              disabled={saving}
              onChange={(e) => void persistCache({ ...cache, enabled: e.target.checked })}
            />
            <label htmlFor="responseCache">{t("settings.enable")}</label>
          </div>
        </div>

        <div className="form-group">
          <label>{t("settings.responseCacheTTL")}</label>
          <input
            type="number"
            className="form-input"
            min={1}
            value={cache.ttl_seconds}
            disabled={saving}
            onChange={(e) => setCache({ ...cache, ttl_seconds: Number(e.target.value) || 0 })}
            onBlur={() => void persistCache(cache)}
          />
        </div>

        <div className="form-group">
          <label>{t("settings.responseCacheMaxEntries")}</label>
          <input
            type="number"
            className="form-input"
            min={1}
            value={cache.max_entries}
            disabled={saving}
            onChange={(e) => setCache({ ...cache, max_entries: Number(e.target.value) || 0 })}
            onBlur={() => void persistCache(cache)}
          />
        </div>

        <div className="settings-inline-actions">
          <button className="btn-danger btn-sm" onClick={handleResetCache} disabled={saving}>
            {t("settings.responseCacheReset")}
          </button>
        </div>
      </div>

      {cacheStats && (
        <div className="tab-content section-card">
          <div className="section-heading">
            <h2>{t("settings.responseCacheStatsTitle")}</h2>
          </div>
          <div style={{ display: "flex", gap: 24, flexWrap: "wrap" }}>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheHitRate")}</div>
              <strong style={{ fontSize: 20 }}>{hitRate}%</strong>
            </div>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheHits")}</div>
              <strong style={{ fontSize: 20 }}>{cacheStats.hit_count}</strong>
            </div>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheSavedTokens")}</div>
              <strong style={{ fontSize: 20 }}>{cacheStats.saved_tokens.toLocaleString()}</strong>
            </div>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheSavedCost")}</div>
              <strong style={{ fontSize: 20 }}>${savedUSD}</strong>
            </div>
          </div>
        </div>
      )}

      {error && <div className="form-error" style={{ marginTop: 8 }}>{error}</div>}
      {success && !error && <div className="form-success" style={{ marginTop: 8 }}>{t("settings.saved")}</div>}
    </>
  );
}
