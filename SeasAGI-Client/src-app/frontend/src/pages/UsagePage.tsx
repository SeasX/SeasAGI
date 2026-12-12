import { useState, useEffect, useMemo } from "react";
import { useNavigate } from "react-router-dom";
import { useAppStore } from "../stores/appStore";
import { getCloudUsage, getCloudBilling, getUsageSummary, getOverageUsage, getInvoices, getResponseCacheStats, getRecentUsageRecords, getShadowPricing, setShadowPricing, getPricingSyncStatus, syncModelPricesNow, getPricingSyncConfig, setPricingSyncConfig, getProjectUsage, getAttribution, setAttribution, reconcileProviderBill } from "../utils/commands";
import type { CloudUsage, CloudBilling, UsageSummary, OverageRecord, Invoice, ResponseCacheStats, UsageRecord, PricingSyncStatus, PricingSyncConfig, ProjectUsage, AttributionConfig, BillReconciliationReport } from "../utils/types";
import { useTranslation } from "../i18n";

export function UsagePage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const setCloudBilling = useAppStore((s) => s.setCloudBilling);
  const setCloudUsageStore = useAppStore((s) => s.setCloudUsage);
  const [cloudUsage, setCloudUsage] = useState<CloudUsage | null>(null);
  const [billing, setBilling] = useState<CloudBilling | null>(null);
  const [localSummary, setLocalSummary] = useState<UsageSummary | null>(null);
  const [cacheStats, setCacheStats] = useState<ResponseCacheStats | null>(null);
  const [overage, setOverage] = useState<OverageRecord | null>(null);
  const [invoices, setInvoices] = useState<Invoice[]>([]);
  const [loading, setLoading] = useState(true);
  const [showOverageInfo, setShowOverageInfo] = useState(false);
  const [dismissedSuggestions, setDismissedSuggestions] = useState<string[]>([]);
  const [usageRecords, setUsageRecords] = useState<UsageRecord[]>([]);
  const [showEvidence, setShowEvidence] = useState(false);
  const [shadowText, setShadowText] = useState("[]");
  const [shadowError, setShadowError] = useState("");
  const [shadowNotice, setShadowNotice] = useState("");
  const [shadowSaving, setShadowSaving] = useState(false);
  const [projectUsage, setProjectUsage] = useState<ProjectUsage[]>([]);
  const [attribution, setAttributionState] = useState<AttributionConfig>({});
  const [attributionSaving, setAttributionSaving] = useState(false);
  const [attributionError, setAttributionError] = useState("");
  const [attributionNotice, setAttributionNotice] = useState("");
  const [billCsv, setBillCsv] = useState("");
  const [reconToleranceUSD, setReconToleranceUSD] = useState("0.01");
  const [reconRatioPct, setReconRatioPct] = useState("0");
  const [reconFrom, setReconFrom] = useState("");
  const [reconTo, setReconTo] = useState("");
  const [reconReport, setReconReport] = useState<BillReconciliationReport | null>(null);
  const [reconError, setReconError] = useState("");
  const [reconRunning, setReconRunning] = useState(false);
  const [priceSync, setPriceSync] = useState<PricingSyncStatus | null>(null);
  const [priceSyncConfig, setPriceSyncConfigState] = useState<PricingSyncConfig | null>(null);
  const [priceSyncBusy, setPriceSyncBusy] = useState(false);
  const [priceSyncError, setPriceSyncError] = useState("");
  const [priceSyncNotice, setPriceSyncNotice] = useState("");

  useEffect(() => {
    (async () => {
      try {
        const [cu, cb, ls] = await Promise.all([
          getCloudUsage().catch(() => null),
          getCloudBilling().catch(() => null),
          getUsageSummary().catch(() => null),
        ]);
        setCloudUsage(cu);
        setBilling(cb);
        setCloudUsageStore(cu);
        if (cb) setCloudBilling(cb);
        setLocalSummary(ls);
        getResponseCacheStats().then(setCacheStats).catch(() => undefined);
        getRecentUsageRecords(50).then(setUsageRecords).catch(() => undefined);
        getShadowPricing().then((p) => setShadowText(JSON.stringify(p || [], null, 2))).catch(() => undefined);
        getProjectUsage().then(setProjectUsage).catch(() => undefined);
        getPricingSyncStatus().then(setPriceSync).catch(() => undefined);
        getPricingSyncConfig().then(setPriceSyncConfigState).catch(() => undefined);
        getAttribution().then((a) => setAttributionState(a || {})).catch(() => undefined);

        // Overage usage is proxied to the platform by the Go backend; the frontend never holds or sends platform tokens directly
        const ov = await getOverageUsage().catch(() => null);
        if (ov) setOverage(ov);

        // The invoice list is likewise proxied through the Go backend
        const inv = await getInvoices().catch(() => []);
        setInvoices(inv);
      } catch {
      } finally {
        setLoading(false);
      }
    })();
  }, []);

  // Keep usage fresh while the page stays open: refresh cloud usage and billing when the window becomes visible again.
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState !== "visible") return;
      getCloudUsage().then((cu) => { setCloudUsage(cu); setCloudUsageStore(cu); }).catch(() => {});
      getCloudBilling().then((cb) => { if (cb) { setBilling(cb); setCloudBilling(cb); } }).catch(() => {});
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [setCloudBilling, setCloudUsageStore]);

  const quotaUsed = billing ? billing.used_quota : 0;
  const quotaTotal = billing ? billing.quota : 0;
  const quotaPercent = quotaTotal > 0 ? Math.min(100, (quotaUsed / quotaTotal) * 100) : 0;
  const localOverage = billing && billing.price > 0 ? Math.max(0, quotaUsed - quotaTotal) : 0;
  const hasOverage = localOverage > 0 || (overage && overage.overage_requests > 0);
  const overageCost = overage ? overage.overage_cost : 0;

  const handleSaveShadow = async () => {
    setShadowError("");
    setShadowNotice("");
    let parsed: unknown;
    try {
      parsed = JSON.parse(shadowText || "[]");
    } catch {
      setShadowError(t("usage.shadowInvalid"));
      return;
    }
    if (!Array.isArray(parsed)) {
      setShadowError(t("usage.shadowInvalid"));
      return;
    }
    setShadowSaving(true);
    try {
      await setShadowPricing(parsed);
      setShadowNotice(t("usage.shadowSaved"));
      setUsageRecords(await getRecentUsageRecords(50).catch(() => []));
    } catch (e: any) {
      setShadowError(e?.message || String(e));
    } finally {
      setShadowSaving(false);
    }
  };

  const handleSyncPricesNow = async () => {
    setPriceSyncError("");
    setPriceSyncNotice("");
    setPriceSyncBusy(true);
    try {
      const st = await syncModelPricesNow();
      setPriceSync(st);
      setPriceSyncNotice(t("usage.priceSyncDone", { count: st.online_model_count }));
    } catch (e: any) {
      setPriceSyncError(e?.message || String(e));
      getPricingSyncStatus().then(setPriceSync).catch(() => undefined);
    } finally {
      setPriceSyncBusy(false);
    }
  };

  const handleToggleAutoPriceSync = async (enabled: boolean) => {
    if (!priceSyncConfig) return;
    setPriceSyncError("");
    setPriceSyncNotice("");
    const next = { ...priceSyncConfig, enabled };
    setPriceSyncConfigState(next);
    try {
      setPriceSync(await setPricingSyncConfig(next));
    } catch (e: any) {
      setPriceSyncConfigState(priceSyncConfig);
      setPriceSyncError(e?.message || String(e));
    }
  };

  const formatSyncTime = (iso?: string) => (iso ? new Date(iso).toLocaleString() : t("usage.priceSyncNever"));

  const handleSaveAttribution = async () => {
    setAttributionError("");
    setAttributionNotice("");
    setAttributionSaving(true);
    try {
      await setAttribution(attribution);
      setAttributionNotice(t("usage.projectSaved"));
      setProjectUsage(await getProjectUsage().catch(() => []));
      setUsageRecords(await getRecentUsageRecords(50).catch(() => []));
    } catch (e: any) {
      setAttributionError(e?.message || String(e));
    } finally {
      setAttributionSaving(false);
    }
  };

  const handleBillFile = async (file: File | null) => {
    setReconError("");
    if (!file) return;
    try {
      setBillCsv(await file.text());
    } catch (e: any) {
      setReconError(e?.message || String(e));
    }
  };

  const handleReconcile = async () => {
    setReconError("");
    setReconReport(null);
    if (!billCsv.trim()) {
      setReconError(t("usage.reconEmpty"));
      return;
    }
    setReconRunning(true);
    try {
      const report = await reconcileProviderBill({
        csv: billCsv,
        amount_tolerance_usd: Number(reconToleranceUSD) || 0,
        ratio_tolerance: (Number(reconRatioPct) || 0) / 100,
        date_from: reconFrom || undefined,
        date_to: reconTo || undefined,
      });
      setReconReport(report);
    } catch (e: any) {
      setReconError(e?.message || String(e));
    } finally {
      setReconRunning(false);
    }
  };

  const handleExportRecon = () => {
    if (!reconReport) return;
    const esc = (v: string | number) => `"${String(v).replace(/"/g, '""')}"`;
    const header = ["date", "model", "status", "bill_input_tokens", "bill_output_tokens", "local_input_tokens", "local_output_tokens", "bill_cost_micro", "local_cost_micro", "diff_micro", "note"];
    const lines = [header.join(",")];
    for (const row of reconReport.entries) {
      lines.push([
        row.date, row.model, row.status,
        row.bill_input_tokens, row.bill_output_tokens,
        row.local_input_tokens, row.local_output_tokens,
        row.bill_cost_micro, row.local_cost_micro, row.diff_micro, row.note || "",
      ].map(esc).join(","));
    }
    const blob = new Blob([lines.join("\n")], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "reconciliation.csv";
    a.click();
    URL.revokeObjectURL(url);
  };

  const reconStatusLabel = (status: string) => {
    switch (status) {
      case "matched":
        return t("usage.reconStatusMatched");
      case "provider_only":
        return t("usage.reconStatusProviderOnly");
      case "local_only":
        return t("usage.reconStatusLocalOnly");
      case "amount_mismatch":
        return t("usage.reconStatusAmountMismatch");
      default:
        return status;
    }
  };

  const reconNoteLabel = (note?: string) => {
    if (!note) return "-";
    if (note === "local_cost_unpriced") return t("usage.reconNoteUnpriced");
    if (note === "token_mismatch") return t("usage.reconNoteTokenMismatch");
    return note;
  };

  const sourceLabel = (source?: string) => {
    switch (source) {
      case "priced":
        return t("usage.priceSourcePriced");
      case "fallback":
        return t("usage.priceSourceFallback");
      case "skipped":
        return t("usage.priceSourceSkipped");
      default:
        return source || "-";
    }
  };

  const layerLabel = (layer?: string) => {
    switch (layer) {
      case "override":
        return t("usage.priceLayerOverride");
      case "online":
        return t("usage.priceLayerOnline");
      case "static":
        return t("usage.priceLayerStatic");
      default:
        return "";
    }
  };

  const cellStyle = { padding: "6px 8px", borderBottom: "1px solid var(--border)", textAlign: "left" as const };

  const suggestions = useMemo(() => {
    const list: { id: string; type: "quota" | "collab" | "govern"; title: string; desc: string; action: string; severity: "info" | "warning" | "danger" }[] = [];
    const planId = billing?.plan_id || "free";
    const pct = quotaPercent;
    const hasHighOverage = hasOverage && (localOverage > 100 || (overage?.overage_requests || 0) > 100);

    if (planId === "free") {
      if (pct > 60 || hasHighOverage) {
        list.push({
          id: "free-pro-quota",
          type: "quota",
          title: t("usage.suggestion.freeProQuota.title"),
          desc: t("usage.suggestion.freeProQuota.desc", { pct: pct.toFixed(0) }),
          action: t("usage.suggestion.freeProQuota.action"),
          severity: pct > 85 ? "danger" : "warning",
        });
      }
      if (pct > 30) {
        list.push({
          id: "free-collab",
          type: "collab",
          title: t("usage.suggestion.freeCollab.title"),
          desc: t("usage.suggestion.freeCollab.desc"),
          action: t("usage.suggestion.freeCollab.action"),
          severity: "info",
        });
      }
    } else if (planId === "pro") {
      if (pct > 70 || hasHighOverage) {
        list.push({
          id: "pro-teams-quota",
          type: "quota",
          title: t("usage.suggestion.proTeamsQuota.title"),
          desc: t("usage.suggestion.proTeamsQuota.desc", { pct: pct.toFixed(0) }),
          action: t("usage.suggestion.proTeamsQuota.action"),
          severity: pct > 85 ? "danger" : "warning",
        });
      }
      if (pct > 40) {
        list.push({
          id: "pro-teams-collab",
          type: "collab",
          title: t("usage.suggestion.proTeamsCollab.title"),
          desc: t("usage.suggestion.proTeamsCollab.desc"),
          action: t("usage.suggestion.proTeamsCollab.action"),
          severity: "info",
        });
      }
    } else if (planId === "teams") {
      if (pct > 80) {
        list.push({
          id: "teams-enterprise-govern",
          type: "govern",
          title: t("usage.suggestion.teamsEnterprise.title"),
          desc: t("usage.suggestion.teamsEnterprise.desc", { pct: pct.toFixed(0) }),
          action: t("usage.suggestion.teamsEnterprise.action"),
          severity: pct > 90 ? "danger" : "warning",
        });
      }
    }

    return list.filter((s) => !dismissedSuggestions.includes(s.id));
  }, [billing, quotaPercent, hasOverage, localOverage, overage, dismissedSuggestions]);

  const dismissSuggestion = (id: string) => {
    setDismissedSuggestions((prev) => [...prev, id]);
  };

  if (loading) return <div className="loading">{t("usage.loading")}</div>;

  return (
    <div className="page usage-page">
      <div className="page-hero">
        <div className="page-hero-head">
          <div className="page-hero-copy">
            <h1>{t("usage.title")}</h1>
            <div className="page-hero-content-row">
              <p className="page-subtitle">{t("usage.subtitle")}</p>
              <div className="hero-metrics">
                <div className="hero-metric-card">
                  <span className="hero-metric-label">{t("usage.localRequests")}</span>
                  <strong className="hero-metric-value">{(localSummary?.month_requests ?? 0).toLocaleString()}</strong>
                </div>
                <div className="hero-metric-card">
                  <span className="hero-metric-label">{t("usage.cloudCost")}</span>
                  <strong className="hero-metric-value">{cloudUsage ? `$${cloudUsage.total_cost_usd.toFixed(2)}` : "--"}</strong>
                </div>
                {billing && (
                  <div className="hero-metric-card">
                    <span className="hero-metric-label">{billing.plan_name}</span>
                    <strong className="hero-metric-value">{billing.price > 0 ? `$${billing.price}/mo` : t("subscription.free")}</strong>
                  </div>
                )}
              </div>
            </div>
          </div>
        </div>
      </div>

      {billing && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("usage.subscriptionQuota")}</h2>
            <p className="hint">{t("usage.subscriptionQuotaHint", { plan: billing.plan_name })}</p>
          </div>
          <div className="usage-quota-card">
            <div className="usage-quota-header">
              <span className="usage-quota-label">
                {t("usage.quotaUsed", { used: quotaUsed.toLocaleString(), total: quotaTotal.toLocaleString() })}
                {billing.relay_enabled && <span className="badge badge-blue" style={{ marginLeft: 8 }}>{t("usage.relayAvailable")}</span>}
              </span>
              <span className="usage-quota-pct">{quotaPercent.toFixed(0)}%</span>
            </div>
            <div className="progress-bar">
              <div
                className={`progress-fill ${quotaPercent > 85 ? "fill-danger" : quotaPercent > 60 ? "fill-warning" : ""}`}
                style={{ width: `${quotaPercent}%` }}
              />
              {hasOverage && (
                <div
                  className="progress-fill fill-overage"
                  style={{
                    width: `${Math.min(100, ((localOverage || overage?.overage_requests || 0) / quotaTotal) * 100)}%`,
                    left: `${Math.min(100, quotaPercent)}%`,
                  }}
                />
              )}
            </div>
            {hasOverage && (
              <div className="usage-overage-hint">
                {t("usage.overageRequests")}: <strong>{(localOverage || overage?.overage_requests || 0).toLocaleString()}</strong>
                {overageCost > 0 && (
                  <span style={{ marginLeft: 12 }}>
                    {t("usage.estimatedOverageCost")}: <strong>${overageCost.toFixed(4)}</strong>
                  </span>
                )}
                <button className="link-btn" onClick={() => setShowOverageInfo(!showOverageInfo)} style={{ marginLeft: 8 }}>
                  {showOverageInfo ? t("usage.collapse") : t("usage.learnOverage")}
                </button>
                {showOverageInfo && (
                  <div className="usage-overage-detail" style={{ marginTop: 8, fontSize: "0.85rem", color: "var(--text-secondary)" }}>
                    {t("usage.overageDetail")}
                  </div>
                )}
              </div>
            )}
          </div>
        </div>
      )}

      {billing && billing.relay_enabled && billing.relay_gateways && billing.relay_gateways.length > 0 && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("usage.relayChannels")}</h2>
            <p className="hint">{t("usage.relayChannelsHint")}</p>
          </div>
          <div className="relay-gw-list">
            {billing.relay_gateways.map((gw) => (
              <div key={gw.gateway_id} className="relay-gw-item">
                <span className="relay-gw-name">{gw.name}</span>
                <span className="relay-gw-region">{gw.region}</span>
                <span className="relay-gw-host">{gw.host}:{gw.port}</span>
              </div>
            ))}
          </div>
        </div>
      )}

      {localSummary && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("usage.localUsage")}</h2>
            <p className="hint">{t("usage.localUsageHint")}</p>
          </div>
          <div className="stats-grid">
            <div className="stat-card">
              <div className="stat-label">{t("usage.monthlyRequests")}</div>
              <div className="stat-value blue">{localSummary.month_requests.toLocaleString()}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.inputTokens")}</div>
              <div className="stat-value">{localSummary.month_input_tokens.toLocaleString()}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.outputTokens")}</div>
              <div className="stat-value">{localSummary.month_output_tokens.toLocaleString()}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.monthlyCost")}</div>
              <div className="stat-value green">${localSummary.month_cost_usd.toFixed(2)}</div>
            </div>
          </div>
          <div className="usage-cost-hint">
            {t("usage.localCostHint")}
          </div>
          <div className="attribution-hint">
            <strong>{t("usage.requestAttribution")}:</strong>
            <span style={{ color: "var(--green)" }}>■ {t("usage.localByok")}</span> — {t("usage.localByokDesc")} &nbsp;
            <span style={{ color: "var(--accent)" }}>■ {t("usage.platform")}</span> — {t("usage.platformDesc")} &nbsp;
            <span style={{ color: "var(--orange)" }}>■ {t("usage.relay")}</span> — {t("usage.relayDesc")}
          </div>
        </div>
      )}

      <div className="section section-card">
        <div className="section-heading">
          <h2>{t("usage.projectTitle")}</h2>
          <p className="hint">{t("usage.projectHint")}</p>
        </div>
        <div className="routing-form-grid">
          <div className="form-group">
            <label>{t("usage.projectDefaultProject")}</label>
            <input
              value={attribution.default_project_id || ""}
              placeholder="proj-a"
              onChange={(e) => setAttributionState({ ...attribution, default_project_id: e.target.value })}
            />
          </div>
          <div className="form-group">
            <label>{t("usage.projectDefaultCostCenter")}</label>
            <input
              value={attribution.default_cost_center || ""}
              placeholder="cc-1"
              onChange={(e) => setAttributionState({ ...attribution, default_cost_center: e.target.value })}
            />
          </div>
        </div>
        <p className="hint">{t("usage.projectHeadersHint")}</p>
        {attributionError && <p className="hint" style={{ color: "var(--red)" }}>{attributionError}</p>}
        {attributionNotice && <p className="hint" style={{ color: "var(--green)" }}>{attributionNotice}</p>}
        <div className="settings-inline-actions">
          <button className="btn-primary" onClick={handleSaveAttribution} disabled={attributionSaving}>
            {attributionSaving ? t("usage.projectSaving") : t("usage.projectSave")}
          </button>
        </div>
        {projectUsage.length === 0 ? (
          <p className="hint">{t("usage.projectEmpty")}</p>
        ) : (
          <div style={{ overflowX: "auto", marginTop: 12 }}>
            <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 13 }}>
              <thead>
                <tr>
                  <th style={cellStyle}>{t("usage.projectColumnProject")}</th>
                  <th style={cellStyle}>{t("usage.projectColumnCostCenter")}</th>
                  <th style={cellStyle}>{t("usage.projectColumnRequests")}</th>
                  <th style={cellStyle}>{t("usage.projectColumnTokens")}</th>
                  <th style={cellStyle}>{t("usage.projectColumnCost")}</th>
                </tr>
              </thead>
              <tbody>
                {projectUsage.map((row, idx) => (
                  <tr key={`${row.project_id}-${row.cost_center}-${idx}`}>
                    <td style={cellStyle}>{row.project_id || t("usage.projectUnattributed")}</td>
                    <td style={cellStyle}>{row.cost_center || "-"}</td>
                    <td style={cellStyle}>{row.requests.toLocaleString()}</td>
                    <td style={cellStyle}>{(row.input_tokens + row.output_tokens).toLocaleString()}</td>
                    <td style={cellStyle}>${row.cost_usd.toFixed(4)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="section section-card">
        <div className="section-heading">
          <h2>{t("usage.priceSyncTitle")}</h2>
          <p className="hint">{t("usage.priceSyncHint")}</p>
        </div>
        {priceSync && (
          <div className="routing-form-grid">
            <div className="form-group">
              <label>{t("usage.priceSyncLastUpdated")}</label>
              <div>{formatSyncTime(priceSync.last_updated_at)}</div>
            </div>
            <div className="form-group">
              <label>{t("usage.priceSyncModels")}</label>
              <div>
                {t("usage.priceSyncCounts", {
                  online: priceSync.online_model_count,
                  static: priceSync.static_model_count,
                  override: priceSync.override_model_count,
                })}
              </div>
            </div>
            <div className="form-group">
              <label>{t("usage.priceSyncSource")}</label>
              <div style={{ fontFamily: "monospace", wordBreak: "break-all" }}>
                {priceSync.online_model_count > 0 ? priceSync.source_url : t("usage.priceSyncBuiltinOnly")}
              </div>
            </div>
            {priceSync.auto_sync_enabled && priceSync.next_sync_at && (
              <div className="form-group">
                <label>{t("usage.priceSyncNext")}</label>
                <div>{formatSyncTime(priceSync.next_sync_at)}</div>
              </div>
            )}
          </div>
        )}
        {priceSync?.last_error && (
          <p className="hint" style={{ color: "var(--red)" }}>
            {t("usage.priceSyncLastError", { error: priceSync.last_error })}
          </p>
        )}
        {priceSyncError && <p className="hint" style={{ color: "var(--red)" }}>{priceSyncError}</p>}
        {priceSyncNotice && <p className="hint" style={{ color: "var(--green)" }}>{priceSyncNotice}</p>}
        <div className="settings-inline-actions" style={{ alignItems: "center", gap: 16 }}>
          <button className="btn-primary" onClick={handleSyncPricesNow} disabled={priceSyncBusy || priceSync?.syncing}>
            {priceSyncBusy || priceSync?.syncing ? t("usage.priceSyncRunning") : t("usage.priceSyncNow")}
          </button>
          <label className="checkbox-label" style={{ display: "flex", alignItems: "center", gap: 6 }}>
            <input
              type="checkbox"
              checked={!!priceSyncConfig?.enabled}
              disabled={!priceSyncConfig}
              onChange={(e) => void handleToggleAutoPriceSync(e.target.checked)}
            />
            <span>{t("usage.priceSyncAuto", { hours: priceSyncConfig?.interval_hours ?? 24 })}</span>
          </label>
        </div>
      </div>

      <div className="section section-card">
        <div className="section-heading">
          <h2>{t("usage.priceEvidenceTitle")}</h2>
          <p className="hint">{t("usage.priceEvidenceHint")}</p>
        </div>
        <div className="settings-inline-actions">
          <button className="btn-secondary" onClick={() => setShowEvidence((v) => !v)}>
            {showEvidence ? t("usage.priceEvidenceHide") : t("usage.priceEvidenceShow")}
          </button>
        </div>
        {showEvidence && (
          usageRecords.length === 0 ? (
            <p className="hint">{t("usage.noEvidence")}</p>
          ) : (
            <div style={{ overflowX: "auto", marginTop: 12 }}>
              <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 13 }}>
                <thead>
                  <tr>
                    <th style={cellStyle}>{t("usage.priceEvidenceTime")}</th>
                    <th style={cellStyle}>{t("usage.priceEvidenceModel")}</th>
                    <th style={cellStyle}>{t("usage.priceEvidenceTokens")}</th>
                    <th style={cellStyle}>{t("usage.priceEvidenceCost")}</th>
                    <th style={cellStyle}>{t("usage.priceEvidenceSource")}</th>
                    <th style={cellStyle}>{t("usage.priceEvidenceVersion")}</th>
                    <th style={cellStyle}>{t("usage.priceEvidenceShadow")}</th>
                  </tr>
                </thead>
                <tbody>
                  {usageRecords.map((rec, idx) => {
                    const ev = rec.price_evidence;
                    const delta = ev?.shadow_delta_micro;
                    return (
                      <tr key={`${rec.timestamp}-${idx}`}>
                        <td style={cellStyle}>{new Date(rec.timestamp).toLocaleString()}</td>
                        <td style={cellStyle}>{rec.model}</td>
                        <td style={cellStyle}>{(rec.input_tokens + rec.output_tokens).toLocaleString()}</td>
                        <td style={cellStyle}>${(rec.cost_micro / 1_000_000).toFixed(4)}</td>
                        <td style={cellStyle}>
                          {sourceLabel(ev?.source || rec.pricing_status)}
                          {ev?.layer ? ` · ${layerLabel(ev.layer)}` : ""}
                        </td>
                        <td style={{ ...cellStyle, fontFamily: "monospace" }} title={ev?.catalog_version || undefined}>
                          {ev?.version || "-"}
                        </td>
                        <td style={cellStyle}>
                          {delta != null
                            ? `${delta >= 0 ? "+" : ""}$${(delta / 1_000_000).toFixed(4)}`
                            : "-"}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )
        )}
      </div>

      <div className="section section-card">
        <div className="section-heading">
          <h2>{t("usage.shadowTitle")}</h2>
          <p className="hint">{t("usage.shadowHint")}</p>
        </div>
        <textarea
          rows={6}
          value={shadowText}
          onChange={(e) => setShadowText(e.target.value)}
          style={{ width: "100%", fontFamily: "monospace" }}
          placeholder='[{"model":"gpt-4o","input_micro_per_1m":2000000,"output_micro_per_1m":8000000}]'
        />
        {shadowError && <p className="hint" style={{ color: "var(--red)" }}>{shadowError}</p>}
        {shadowNotice && <p className="hint" style={{ color: "var(--green)" }}>{shadowNotice}</p>}
        <div className="settings-inline-actions">
          <button className="btn-primary" onClick={handleSaveShadow} disabled={shadowSaving}>
            {shadowSaving ? t("usage.shadowSaving") : t("usage.shadowSave")}
          </button>
        </div>
      </div>

      <div className="section section-card">
        <div className="section-heading">
          <h2>{t("usage.reconTitle")}</h2>
          <p className="hint">{t("usage.reconHint")}</p>
        </div>
        <div className="routing-form-grid">
          <div className="form-group">
            <label>{t("usage.reconAmountTolerance")}</label>
            <input
              type="number"
              min="0"
              step="0.001"
              value={reconToleranceUSD}
              onChange={(e) => setReconToleranceUSD(e.target.value)}
            />
          </div>
          <div className="form-group">
            <label>{t("usage.reconRatioTolerance")}</label>
            <input
              type="number"
              min="0"
              step="0.1"
              value={reconRatioPct}
              onChange={(e) => setReconRatioPct(e.target.value)}
            />
          </div>
          <div className="form-group">
            <label>{t("usage.reconFrom")}</label>
            <input type="date" value={reconFrom} onChange={(e) => setReconFrom(e.target.value)} />
          </div>
          <div className="form-group">
            <label>{t("usage.reconTo")}</label>
            <input type="date" value={reconTo} onChange={(e) => setReconTo(e.target.value)} />
          </div>
        </div>
        <div className="form-group">
          <label>{t("usage.reconCsvLabel")}</label>
          <input type="file" accept=".csv,text/csv" onChange={(e) => handleBillFile(e.target.files?.[0] || null)} />
        </div>
        <textarea
          rows={7}
          value={billCsv}
          onChange={(e) => setBillCsv(e.target.value)}
          style={{ width: "100%", fontFamily: "monospace" }}
          placeholder={t("usage.reconCsvPlaceholder")}
        />
        {reconError && <p className="hint" style={{ color: "var(--red)" }}>{reconError}</p>}
        <div className="settings-inline-actions">
          <button className="btn-primary" onClick={handleReconcile} disabled={reconRunning}>
            {reconRunning ? t("usage.reconRunning") : t("usage.reconRun")}
          </button>
          {reconReport && (
            <button className="btn-secondary" onClick={handleExportRecon}>
              {t("usage.reconExport")}
            </button>
          )}
        </div>
        {reconReport && (
          <>
            <div className="stats-grid" style={{ marginTop: 12 }}>
              <div className="stat-card">
                <div className="stat-label">{t("usage.reconStatusMatched")}</div>
                <div className="stat-value blue">{reconReport.summary.matched}</div>
              </div>
              <div className="stat-card">
                <div className="stat-label">{t("usage.reconStatusProviderOnly")}</div>
                <div className="stat-value">{reconReport.summary.provider_only}</div>
              </div>
              <div className="stat-card">
                <div className="stat-label">{t("usage.reconStatusLocalOnly")}</div>
                <div className="stat-value">{reconReport.summary.local_only}</div>
              </div>
              <div className="stat-card">
                <div className="stat-label">{t("usage.reconStatusAmountMismatch")}</div>
                <div className="stat-value">{reconReport.summary.amount_mismatch}</div>
              </div>
            </div>
            <p className="hint" style={{ marginTop: 8 }}>
              {t("usage.reconTotals", {
                bill: (reconReport.bill_cost_micro / 1_000_000).toFixed(4),
                local: (reconReport.local_cost_micro / 1_000_000).toFixed(4),
                diff: (reconReport.diff_micro / 1_000_000).toFixed(4),
              })}
            </p>
            {reconReport.entries.length === 0 ? (
              <p className="hint">{t("usage.reconEmpty")}</p>
            ) : (
              <div style={{ overflowX: "auto", marginTop: 12 }}>
                <table style={{ width: "100%", borderCollapse: "collapse", fontSize: 13 }}>
                  <thead>
                    <tr>
                      <th style={cellStyle}>{t("usage.reconColumnDate")}</th>
                      <th style={cellStyle}>{t("usage.reconColumnModel")}</th>
                      <th style={cellStyle}>{t("usage.reconColumnStatus")}</th>
                      <th style={cellStyle}>{t("usage.reconColumnTokens")}</th>
                      <th style={cellStyle}>{t("usage.reconColumnBill")}</th>
                      <th style={cellStyle}>{t("usage.reconColumnLocal")}</th>
                      <th style={cellStyle}>{t("usage.reconColumnDiff")}</th>
                      <th style={cellStyle}>{t("usage.reconColumnNote")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {reconReport.entries.map((row, idx) => (
                      <tr key={`${row.date}-${row.model}-${idx}`}>
                        <td style={cellStyle}>{row.date}</td>
                        <td style={cellStyle}>{row.model}</td>
                        <td style={cellStyle}>{reconStatusLabel(row.status)}</td>
                        <td style={cellStyle}>
                          {t("usage.reconTokenPair", {
                            bill: (row.bill_input_tokens + row.bill_output_tokens).toLocaleString(),
                            local: (row.local_input_tokens + row.local_output_tokens).toLocaleString(),
                          })}
                        </td>
                        <td style={cellStyle}>${(row.bill_cost_micro / 1_000_000).toFixed(4)}</td>
                        <td style={cellStyle}>${(row.local_cost_micro / 1_000_000).toFixed(4)}</td>
                        <td style={{ ...cellStyle, color: row.diff_micro === 0 ? undefined : "var(--orange)" }}>
                          ${(row.diff_micro / 1_000_000).toFixed(4)}
                        </td>
                        <td style={cellStyle}>{reconNoteLabel(row.note)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </div>

      {cacheStats && cacheStats.enabled && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("usage.cacheTitle")}</h2>
            <p className="hint">{t("usage.cacheHint")}</p>
          </div>
          <div className="stats-grid">
            <div className="stat-card">
              <div className="stat-label">{t("usage.cacheHitRate")}</div>
              <div className="stat-value blue">{cacheStats.hit_rate.toFixed(1)}%</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.cacheHits")}</div>
              <div className="stat-value">{cacheStats.hit_count.toLocaleString()}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.cacheSavedTokens")}</div>
              <div className="stat-value">{cacheStats.saved_tokens.toLocaleString()}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.cacheSavedCost")}</div>
              <div className="stat-value green">${(cacheStats.saved_cost_micro / 1_000_000).toFixed(4)}</div>
            </div>
          </div>
        </div>
      )}

      {cloudUsage && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("usage.cloudUsage")}</h2>
            <p className="hint">{t("usage.cloudUsageHint")}</p>
          </div>
          <div className="stats-grid">
            <div className="stat-card">
              <div className="stat-label">{t("usage.monthlyRequests")}</div>
              <div className="stat-value blue">{cloudUsage.month_requests.toLocaleString()}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.inputTokens")}</div>
              <div className="stat-value">{cloudUsage.month_input_tokens?.toLocaleString() || t("usage.na")}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.outputTokens")}</div>
              <div className="stat-value">{cloudUsage.month_output_tokens?.toLocaleString() || t("usage.na")}</div>
            </div>
            <div className="stat-card">
              <div className="stat-label">{t("usage.totalCost")}</div>
              <div className="stat-value green">${cloudUsage.total_cost_usd.toFixed(2)}</div>
            </div>
          </div>
          {overage && overage.overage_requests > 0 && (
            <div className="usage-cost-hint" style={{ marginTop: 12, borderTop: "1px solid var(--border)", paddingTop: 12 }}>
              {t("usage.overageSummary", { requests: overage.overage_requests.toLocaleString(), cost: overage.overage_cost.toFixed(4) })}
            </div>
          )}
        </div>
      )}

      {invoices.length > 0 && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("usage.invoices")}</h2>
            <p className="hint">{t("usage.invoicesHint")}</p>
          </div>
          <div className="invoice-list">
            {invoices.map((inv) => (
              <div key={inv.invoice_id} className="invoice-item">
                <div className="invoice-item-head">
                  <span className="invoice-id">{inv.invoice_id}</span>
                  <span className={`badge ${inv.status === "paid" ? "badge-blue" : ""}`}>{inv.status}</span>
                </div>
                <div className="invoice-item-body">
                  <span>{t("usage.invoicePeriod", { start: inv.period_start, end: inv.period_end })}</span>
                  <span>{t("usage.invoiceRequests", { count: inv.total_requests.toLocaleString() })}</span>
                  <span>{t("usage.invoiceTokens", { input: inv.total_input_tokens.toLocaleString(), output: inv.total_output_tokens.toLocaleString() })}</span>
                  <span className="invoice-cost">${inv.total_cost.toFixed(2)}</span>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {suggestions.length > 0 && (
        <div className="section">
          <div className="section-heading">
            <h2>{t("usage.upgradeSuggestions")}</h2>
            <p className="hint">{t("usage.upgradeSuggestionsHint")}</p>
          </div>
          <div className="upgrade-suggestions">
            {suggestions.map((s) => (
              <div key={s.id} className={`upgrade-card upgrade-${s.severity}`}>
                <div className="upgrade-card-body">
                  <div className="upgrade-card-header">
                    <span className={`upgrade-icon ${s.type}`}>
                      {s.type === "quota" ? "📊" : s.type === "collab" ? "👥" : "🏢"}
                    </span>
                    <div>
                      <div className="upgrade-card-title">{s.title}</div>
                      <div className="upgrade-card-desc">{s.desc}</div>
                    </div>
                  </div>
                  <div className="upgrade-card-actions">
                    <button className="btn-primary btn-sm" onClick={() => navigate("/subscription")}>
                      {s.action}
                    </button>
                    <button className="btn-ghost btn-sm" onClick={() => dismissSuggestion(s.id)}>
                      {t("usage.dismiss")}
                    </button>
                  </div>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {billing && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("usage.routingStrategy")}</h2>
            <p className="hint">{t("usage.routingStrategyHint")}</p>
          </div>
          <div className="billing-card">
            <div className="billing-row">
              <span className="billing-label">{t("usage.recommendedStrategy")}</span>
              <span className="billing-value">{billing.price > 0 ? t("usage.balancedMode") : t("usage.byokPriority")}</span>
            </div>
            <div className="billing-row">
              <span className="billing-label">{t("usage.highCostModel")}</span>
              <span className="billing-value">
                {billing.plan_id === "free" || billing.plan_id === "pro"
                  ? t("usage.overageSuggestion")
                  : t("usage.includedInPlan")}
              </span>
            </div>
            <div className="billing-row">
              <span className="billing-label">{t("usage.upgradeSuggestion")}</span>
              <span className="billing-value">
                {billing.plan_id === "free"
                  ? t("usage.freeUpgradeSuggestion")
                  : billing.plan_id === "pro"
                  ? t("usage.proUpgradeSuggestion")
                  : t("usage.enterpriseUpgradeSuggestion")}
              </span>
            </div>
          </div>
        </div>
      )}

      {!cloudUsage && !localSummary && (
        <div className="empty-state">{t("usage.noData")}</div>
      )}
    </div>
  );
}
