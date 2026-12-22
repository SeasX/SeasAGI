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
import { LogRotationPanel } from "./settings/LogRotationPanel";
import { CloudSyncPanel } from "./settings/CloudSyncPanel";
import { MITMEnvHint } from "./settings/MITMEnvHint";
import { MarketNodePanel } from "./settings/MarketNodePanel";
import { SecurityPanel } from "./settings/SecurityPanel";
import { TakeoverPanel } from "./settings/TakeoverPanel";

export function SettingsPage() {
  const auth = useAppStore((s) => s.auth);
  const appConfig = useAppStore((s) => s.appConfig);
  const setAuth = useAppStore((s) => s.setAuth);
  const setAppConfig = useAppStore((s) => s.setAppConfig);
  const { t, locale, setLocale } = useTranslation();

  const [searchParams] = useSearchParams();
  const [activeTab, setActiveTab] = useState<"account" | "routing" | "mitm" | "market-node" | "security" | "advanced" | "tools">("account");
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
  const [gatewayPort, setGatewayPort] = useState(String(appConfig?.listen_port ?? 4318));
  const [gatewayPortError, setGatewayPortError] = useState("");
  const [gatewayPortNotice, setGatewayPortNotice] = useState("");

  useEffect(() => {
    setGatewayPort(String(appConfig?.listen_port ?? 4318));
  }, [appConfig?.listen_port]);

  const handleLogout = async () => {
    try {
      await cmd.logout();
      setAuth({ is_logged_in: false, user_id: null, email: null, last_login_at: null });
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
    const valid = ["account", "routing", "mitm", "market-node", "security", "advanced", "tools"];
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

  const handleQuitApp = async () => {
    try {
      await cmd.quitApp();
    } catch (e) {
      console.error(e);
    }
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
          {auth.is_logged_in && (
            <>
              <div className="hero-metric-card">
                <span className="hero-metric-label">{t("settings.metricAccount")}</span>
                <strong className="hero-metric-value" style={{ fontSize: 14 }}>{auth.email || "—"}</strong>
              </div>
              <div className="hero-metric-card">
                <span className="hero-metric-label">{t("settings.metricLastLogin")}</span>
                <strong className="hero-metric-value" style={{ fontSize: 14 }}>
                  {auth.last_login_at ? new Date(auth.last_login_at).toLocaleString() : "—"}
                </strong>
              </div>
            </>
          )}
        </div>
      </div>

      <div className="tab-bar settings-tab-bar">
        <button className={activeTab === "account" ? "active" : ""} onClick={() => setActiveTab("account")}>{t("settings.account")}</button>
        <button className={activeTab === "routing" ? "active" : ""} onClick={() => setActiveTab("routing")}>{t("settings.routing")}</button>
        <button className={activeTab === "mitm" ? "active" : ""} onClick={() => setActiveTab("mitm")}>MITM</button>
        <button className={activeTab === "market-node" ? "active" : ""} onClick={() => setActiveTab("market-node")}>{t("settings.marketNode")}</button>
        <button className={activeTab === "security" ? "active" : ""} onClick={() => setActiveTab("security")}>{t("settings.securityTab")}</button>
        <button className={activeTab === "advanced" ? "active" : ""} onClick={() => setActiveTab("advanced")}>{t("settings.advanced")}</button>
        <button className={activeTab === "tools" ? "active" : ""} onClick={() => setActiveTab("tools")}>{t("settings.tools")}</button>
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

      {activeTab === "market-node" && (
        <div className="settings-stack">
          <MarketNodePanel />
        </div>
      )}

      {activeTab === "security" && (
        <div className="settings-stack">
          <SecurityPanel />
          <TakeoverPanel />
        </div>
      )}

      {activeTab === "advanced" && (
        <div className="settings-stack">
          <LogRotationPanel />
          <CloudSyncPanel />
        </div>
      )}

      {activeTab === "tools" && (
        <div className="settings-stack">
          <div className="section-card">
            <h3>{t("settings.tools")}</h3>
            <p className="hint">{t("settings.toolsHint")}</p>
            <div className="settings-tool-links">
              <NavLink to="/access-token" className="settings-tool-link"><span>{t("nav.accessToken")}</span><span aria-hidden="true">→</span></NavLink>
              <NavLink to="/coding-tools" className="settings-tool-link"><span>{t("nav.codingTools")}</span><span aria-hidden="true">→</span></NavLink>
              <NavLink to="/plugins" className="settings-tool-link"><span>{t("nav.plugins")}</span><span aria-hidden="true">→</span></NavLink>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
