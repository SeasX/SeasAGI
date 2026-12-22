import { useCallback, useEffect, useState } from "react";
import {
  platformRequest,
  asPlatformRecord,
  getRecentUsageRecords,
  getGrantUsageRequests,
  getGrantActivity,
  reconcileGrant,
  createGrantDispute,
  listGrantDisputes,
  respondGrantDispute,
  listEvidencePacks,
  downloadEvidencePack,
  type GrantUsageRequestsPage,
  type GrantActivityMatch,
  type GrantReconcileResult,
  type MarketDispute,
  type EvidencePack,
} from "../utils/commands";
import type { UsageRecord } from "../utils/types";
import { useTranslation } from "../i18n";

// TokenBillPage (P0 reconciliation): one bill per grant. It joins the
// platform ledger (usage summary by day + per-request rows), this
// device's own local records for today, the three-way activity
// comparison, and an on-demand reconcile run — so buyer and seller
// can check the same numbers without seeing each other's content.

type GrantOption = {
  grantId: string;
  providerView: boolean;
  label: string;
  counterparty: string;
};

type UsageItem = {
  key: string;
  requests: number;
  input_tokens: number;
  output_tokens: number;
  cost_usd: number;
  errors?: number;
  waived_usd?: number;
};

type UsageSummary = {
  requests: number;
  input_tokens: number;
  output_tokens: number;
  cost_usd: number;
  estimated_count?: number;
  error_count?: number;
  waived_usd?: number;
  by_model: UsageItem[];
  by_day: UsageItem[];
};

const PAGE_SIZE = 50;

// toLocalInputValue formats a date for a datetime-local input.
function toLocalInputValue(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function grantKey(g: GrantOption): string {
  return `${g.providerView ? "seller" : "buyer"}:${g.grantId}`;
}

export function TokenBillPage() {
  const { t } = useTranslation();
  const [grants, setGrants] = useState<GrantOption[]>([]);
  const [selectedKey, setSelectedKey] = useState("");
  const [summary, setSummary] = useState<UsageSummary | null>(null);
  const [localToday, setLocalToday] = useState<UsageRecord[]>([]);
  const [requestsPage, setRequestsPage] = useState<GrantUsageRequestsPage | null>(null);
  const [activity, setActivity] = useState<GrantActivityMatch | null>(null);
  const [recon, setRecon] = useState<GrantReconcileResult | null>(null);
  const [disputes, setDisputes] = useState<MarketDispute[]>([]);
  const [packs, setPacks] = useState<EvidencePack[]>([]);
  const [selectedRequestIds, setSelectedRequestIds] = useState<string[]>([]);
  const [dAmount, setDAmount] = useState("");
  const [dStart, setDStart] = useState("");
  const [dEnd, setDEnd] = useState("");
  const [dReason, setDReason] = useState("");
  const [dDetail, setDDetail] = useState("");
  const [disputeSubmitting, setDisputeSubmitting] = useState(false);
  const [respondDrafts, setRespondDrafts] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [detailLoading, setDetailLoading] = useState(false);
  const [reconciling, setReconciling] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const selected = grants.find((g) => grantKey(g) === selectedKey) || null;

  // Grant picker sources: my subscriptions (buyer view) and the
  // subscriptions I provide (seller view). Either side may be empty.
  useEffect(() => {
    void (async () => {
      setLoading(true);
      try {
        const options: GrantOption[] = [];
        try {
          const resp = await platformRequest("GET", "/token-market/subscriptions/my");
          const body = asPlatformRecord(resp.body);
          if (resp.status < 400) {
            for (const s of (body.data || []) as any[]) {
              if (s.grant_id) {
                options.push({
                  grantId: s.grant_id,
                  providerView: false,
                  label: s.token_label || s.listing_id || s.grant_id,
                  counterparty: s.seller_user_id || "",
                });
              }
            }
          }
        } catch {
          // Buyer side unavailable; the seller side may still load.
        }
        try {
          const resp = await platformRequest("GET", "/token-market/provider/subscriptions");
          const body = asPlatformRecord(resp.body);
          if (resp.status < 400) {
            for (const s of (body.data || []) as any[]) {
              if (s.grant_id) {
                options.push({
                  grantId: s.grant_id,
                  providerView: true,
                  label: s.token_label || s.listing_id || s.grant_id,
                  counterparty: s.buyer_user_id || "",
                });
              }
            }
          }
        } catch {
          // Seller side unavailable; the buyer side may still load.
        }
        setGrants(options);
        if (options.length > 0) {
          setSelectedKey(grantKey(options[0]));
        }
      } finally {
        setLoading(false);
      }
    })();
  }, []);

  const loadRequests = useCallback(
    async (g: GrantOption, offset: number) => {
      const page = await getGrantUsageRequests(g.grantId, g.providerView, "30d", PAGE_SIZE, offset);
      setRequestsPage(page);
    },
    [],
  );

  // Load everything grant-scoped when the selection changes.
  useEffect(() => {
    if (!selected) {
      setSummary(null);
      setLocalToday([]);
      setRequestsPage(null);
      setActivity(null);
      setRecon(null);
      setDisputes([]);
      setPacks([]);
      setSelectedRequestIds([]);
      return;
    }
    let cancelled = false;
    void (async () => {
      setDetailLoading(true);
      setError(null);
      setRecon(null);
      setSelectedRequestIds([]);
      const periodEnd = new Date();
      setDEnd(toLocalInputValue(periodEnd));
      setDStart(toLocalInputValue(new Date(periodEnd.getTime() - 30 * 24 * 3600 * 1000)));
      try {
        const usagePath = selected.providerView
          ? `/token-market/provider/grants/${selected.grantId}/usage?window=30d`
          : `/token-market/grants/${selected.grantId}/usage?window=30d`;
        const resp = await platformRequest("GET", usagePath);
        const body = asPlatformRecord(resp.body);
        if (resp.status >= 400) throw new Error(String(body.error || `HTTP ${resp.status}`));
        if (!cancelled) setSummary((body.data || null) as UsageSummary | null);

        const records = await getRecentUsageRecords(500);
        if (!cancelled) {
          const today = new Date();
          const isToday = (ts: string) => {
            const d = new Date(ts);
            return (
              d.getFullYear() === today.getFullYear() &&
              d.getMonth() === today.getMonth() &&
              d.getDate() === today.getDate()
            );
          };
          setLocalToday(records.filter((r) => r.grant_id === selected.grantId && isToday(r.timestamp)));
        }

        try {
          const act = await getGrantActivity(selected.grantId, selected.providerView);
          if (!cancelled) setActivity(act);
        } catch {
          if (!cancelled) setActivity(null);
        }

        // Disputes and evidence packs (P1): sections degrade to
        // empty states while the platform endpoints are not live.
        try {
          const list = await listGrantDisputes(selected.grantId, selected.providerView);
          if (!cancelled) setDisputes(list);
        } catch {
          if (!cancelled) setDisputes([]);
        }
        try {
          const list = await listEvidencePacks(selected.grantId, selected.providerView);
          if (!cancelled) setPacks(list);
        } catch {
          if (!cancelled) setPacks([]);
        }

        await loadRequests(selected, 0);
      } catch (e) {
        if (!cancelled) setError(e instanceof Error ? e.message : String(e));
      } finally {
        if (!cancelled) setDetailLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [selectedKey, grants, loadRequests]); // eslint-disable-line react-hooks/exhaustive-deps

  const runReconcile = async () => {
    if (!selected) return;
    setReconciling(true);
    setError(null);
    try {
      setRecon(await reconcileGrant(selected.grantId, selected.providerView));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setReconciling(false);
    }
  };

  const toggleRequestId = (id: string) => {
    setSelectedRequestIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const submitDispute = async () => {
    if (!selected || selected.providerView) return;
    setDisputeSubmitting(true);
    setError(null);
    try {
      const created = await createGrantDispute(
        selected.grantId,
        Number(dAmount) || 0,
        dStart ? new Date(dStart).toISOString() : "",
        dEnd ? new Date(dEnd).toISOString() : "",
        selectedRequestIds,
        dReason,
        dDetail,
      );
      setDisputes((prev) => [created, ...prev.filter((d) => d.id !== created.id)]);
      setDReason("");
      setDDetail("");
      setSelectedRequestIds([]);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setDisputeSubmitting(false);
    }
  };

  const submitResponse = async (disputeId: string) => {
    if (!selected) return;
    const text = (respondDrafts[disputeId] || "").trim();
    if (!text) return;
    setError(null);
    try {
      const updated = await respondGrantDispute(selected.grantId, disputeId, text);
      setDisputes((prev) => prev.map((d) => (d.id === disputeId ? updated : d)));
      setRespondDrafts((prev) => ({ ...prev, [disputeId]: "" }));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const savePack = async (pack: EvidencePack, format: "json" | "csv") => {
    if (!selected) return;
    setError(null);
    try {
      const dl = await downloadEvidencePack(selected.grantId, selected.providerView, pack.id, format);
      const blob = new Blob([dl.content], { type: dl.mime || "application/octet-stream" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = dl.filename || `evidence-pack-${pack.id}.${format}`;
      a.click();
      URL.revokeObjectURL(url);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  const pageOffset = requestsPage?.offset || 0;

  return (
    <div className="page-container">
      <div className="page-header">
        <h1>{t("tokenMarket.bill")}</h1>
      </div>
      <p className="form-hint" style={{ marginBottom: 16 }}>{t("tokenMarket.billSubtitle")}</p>

      {error && <div className="form-error">{error}</div>}
      {loading && <p className="form-hint">{t("common.loading")}</p>}
      {!loading && grants.length === 0 && <p className="form-hint">{t("tokenMarket.billNoGrants")}</p>}

      {grants.length > 0 && (
        <div className="section section-card">
          <label className="form-label" htmlFor="bill-grant-picker">{t("tokenMarket.billSelectGrant")}</label>
          <select
            id="bill-grant-picker"
            value={selectedKey}
            onChange={(e) => setSelectedKey(e.target.value)}
          >
            {grants.map((g) => (
              <option key={grantKey(g)} value={grantKey(g)}>
                {g.label} · {g.providerView ? t("tokenMarket.billAsSeller") : t("tokenMarket.billAsBuyer")}
                {g.counterparty ? ` · ${g.counterparty}` : ""}
              </option>
            ))}
          </select>
          {selected && (
            <div style={{ marginTop: 12 }}>
              <button className="btn btn-primary" onClick={() => void runReconcile()} disabled={reconciling}>
                {reconciling ? t("tokenMarket.billReconciling") : t("tokenMarket.billReconcile")}
              </button>
            </div>
          )}
        </div>
      )}

      {selected && detailLoading && <p className="form-hint">{t("common.loading")}</p>}

      {selected && recon && (
        <div className="section section-card" style={{ marginTop: 16 }}>
          <h2>{recon.status === "matched" ? t("tokenMarket.billMatched") : t("tokenMarket.billDiverged")}</h2>
          <p className="form-hint">
            {recon.window_start} ~ {recon.window_end}
            {recon.ledger_errors ? ` · ${t("tokenMarket.billLedgerErrors")}: ${recon.ledger_errors.total}` : ""}
          </p>
          {recon.by_model && recon.by_model.length > 0 && (
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t("tokenMarket.billModel")}</th>
                  <th>{t("tokenMarket.billSide")}</th>
                  <th>{t("tokenMarket.requests")}</th>
                  <th>{t("tokenMarket.inputTokens")}</th>
                  <th>{t("tokenMarket.outputTokens")}</th>
                  <th>{t("tokenMarket.usageCost")}</th>
                </tr>
              </thead>
              <tbody>
                {recon.by_model.flatMap((m) => [
                  { model: m.model, side: t("tokenMarket.billLedger"), totals: m.ledger },
                  { model: m.model, side: t("tokenMarket.billBuyerSide"), totals: m.buyer },
                  { model: m.model, side: t("tokenMarket.billSellerSide"), totals: m.seller },
                ]).map((row, i) => (
                  <tr key={`${row.model}-${row.side}-${i}`}>
                    <td>{row.model || "-"}</td>
                    <td>{row.side}</td>
                    <td>{row.totals?.requests ?? 0}</td>
                    <td>{row.totals?.input_tokens ?? 0}</td>
                    <td>{row.totals?.output_tokens ?? 0}</td>
                    <td>{(row.totals?.cost_usd ?? 0).toFixed(4)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          {recon.by_model?.some((m) => m.diffs && Object.keys(m.diffs).length > 0) && (
            <ul className="form-hint" style={{ marginTop: 8 }}>
              {recon.by_model
                .filter((m) => m.diffs && Object.keys(m.diffs).length > 0)
                .flatMap((m) =>
                  Object.entries(m.diffs || {}).map(([field, diff]) => (
                    <li key={`${m.model}-${field}`}>
                      {m.model || "-"} · {field}: {diff}
                    </li>
                  )),
                )}
            </ul>
          )}
        </div>
      )}

      {selected && summary && (
        <div className="section section-card" style={{ marginTop: 16 }}>
          <h2>{t("tokenMarket.billByDay")}</h2>
          <p className="form-hint">
            {t("tokenMarket.requests")}: {summary.requests} · {t("tokenMarket.inputTokens")}: {summary.input_tokens} ·{" "}
            {t("tokenMarket.outputTokens")}: {summary.output_tokens} · {t("tokenMarket.usageCost")}: {summary.cost_usd.toFixed(4)} ·{" "}
            {t("tokenMarket.billErrors")}: {summary.error_count ?? 0} · {t("tokenMarket.billWaived")}: {(summary.waived_usd ?? 0).toFixed(4)}
          </p>
          {summary.by_day && summary.by_day.length > 0 && (
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t("tokenMarket.billDay")}</th>
                  <th>{t("tokenMarket.requests")}</th>
                  <th>{t("tokenMarket.inputTokens")}</th>
                  <th>{t("tokenMarket.outputTokens")}</th>
                  <th>{t("tokenMarket.usageCost")}</th>
                  <th>{t("tokenMarket.billErrors")}</th>
                  <th>{t("tokenMarket.billWaived")}</th>
                </tr>
              </thead>
              <tbody>
                {summary.by_day.map((d) => (
                  <tr key={d.key}>
                    <td>{d.key}</td>
                    <td>{d.requests}</td>
                    <td>{d.input_tokens}</td>
                    <td>{d.output_tokens}</td>
                    <td>{d.cost_usd.toFixed(4)}</td>
                    <td>{d.errors ?? 0}</td>
                    <td>{(d.waived_usd ?? 0).toFixed(4)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      )}

      {selected && activity && (
        <div className="section section-card" style={{ marginTop: 16 }}>
          <h2>{t("tokenMarket.billActivityTitle")}</h2>
          <p className="form-hint">
            {t("tokenMarket.billMatchStatus")}: {activity.match_status}
            {activity.last_report_at ? ` · ${activity.last_report_at}` : ""}
          </p>
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("tokenMarket.billSide")}</th>
                <th>{t("tokenMarket.requests")}</th>
                <th>{t("tokenMarket.inputTokens")}</th>
                <th>{t("tokenMarket.outputTokens")}</th>
                <th>{t("tokenMarket.usageCost")}</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td>{t("tokenMarket.billLedger")}</td>
                <td>{activity.ledger_requests}</td>
                <td>{activity.ledger_input_tokens}</td>
                <td>{activity.ledger_output_tokens}</td>
                <td>{activity.ledger_cost_usd.toFixed(4)}</td>
              </tr>
              <tr>
                <td>{t("tokenMarket.billBuyerSide")}</td>
                <td>{activity.buyer_requests}</td>
                <td>{activity.buyer_input_tokens}</td>
                <td>{activity.buyer_output_tokens}</td>
                <td>{activity.buyer_cost_usd.toFixed(4)}</td>
              </tr>
              <tr>
                <td>{t("tokenMarket.billSellerSide")}</td>
                <td>{activity.seller_requests}</td>
                <td>{activity.seller_input_tokens}</td>
                <td>{activity.seller_output_tokens}</td>
                <td>{activity.seller_cost_usd.toFixed(4)}</td>
              </tr>
            </tbody>
          </table>
        </div>
      )}

      {selected && (
        <div className="section section-card" style={{ marginTop: 16 }}>
          <h2>{t("tokenMarket.billRealtime")}</h2>
          <p className="form-hint">{t("tokenMarket.billRealtimeHint")}</p>
          {localToday.length === 0 ? (
            <p className="form-hint">{t("tokenMarket.noData")}</p>
          ) : (
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t("tokenMarket.billTime")}</th>
                  <th>{t("tokenMarket.billModel")}</th>
                  <th>{t("tokenMarket.inputTokens")}</th>
                  <th>{t("tokenMarket.outputTokens")}</th>
                  <th>{t("tokenMarket.usageCost")}</th>
                  <th>{t("tokenMarket.billRequestId")}</th>
                </tr>
              </thead>
              <tbody>
                {localToday.map((r, i) => (
                  <tr key={`${r.timestamp}-${i}`}>
                    <td>{r.timestamp}</td>
                    <td>{r.model}</td>
                    <td>{r.input_tokens}</td>
                    <td>{r.output_tokens}</td>
                    <td>{r.cost_usd.toFixed(4)}</td>
                    <td>{r.relay_request_id || "-"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      )}

      {selected && requestsPage && (
        <div className="section section-card" style={{ marginTop: 16 }}>
          <h2>{t("tokenMarket.billRequestsTitle")}</h2>
          <p className="form-hint">
            {t("tokenMarket.billTotal")}: {requestsPage.total}
          </p>
          {requestsPage.items && requestsPage.items.length > 0 && (
            <table className="data-table">
              <thead>
                <tr>
                  {!selected.providerView && <th></th>}
                  <th>{t("tokenMarket.billTime")}</th>
                  <th>{t("tokenMarket.billRequestId")}</th>
                  <th>{t("tokenMarket.billModel")}</th>
                  <th>{t("tokenMarket.inputTokens")}</th>
                  <th>{t("tokenMarket.outputTokens")}</th>
                  <th>{t("tokenMarket.billCostCharged")}</th>
                  <th>{t("tokenMarket.billWaived")}</th>
                  <th>{t("tokenMarket.billUpstreamStatus")}</th>
                  <th>{t("tokenMarket.billErrorClass")}</th>
                  <th>{t("tokenMarket.billFault")}</th>
                  <th>{t("tokenMarket.billAttested")}</th>
                </tr>
              </thead>
              <tbody>
                {requestsPage.items.map((row) => (
                  <tr key={row.request_id}>
                    {!selected.providerView && (
                      <td>
                        <input
                          type="checkbox"
                          checked={selectedRequestIds.includes(row.request_id)}
                          onChange={() => toggleRequestId(row.request_id)}
                        />
                      </td>
                    )}
                    <td>{row.recorded_at}</td>
                    <td>{row.request_id}</td>
                    <td>{row.model}</td>
                    <td>{row.input_tokens}</td>
                    <td>{row.output_tokens}</td>
                    <td>{row.cost_usd.toFixed(4)}</td>
                    <td>{row.waived_usd.toFixed(4)}</td>
                    <td>{row.upstream_status || "-"}</td>
                    <td>{row.error_class}</td>
                    <td>{row.fault}</td>
                    <td>{row.attested}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <div style={{ display: "flex", gap: 8, marginTop: 12 }}>
            <button
              className="btn btn-secondary"
              disabled={pageOffset <= 0}
              onClick={() => selected && void loadRequests(selected, Math.max(0, pageOffset - PAGE_SIZE))}
            >
              {t("tokenMarket.billPrev")}
            </button>
            <button
              className="btn btn-secondary"
              disabled={pageOffset + PAGE_SIZE >= requestsPage.total}
              onClick={() => selected && void loadRequests(selected, pageOffset + PAGE_SIZE)}
            >
              {t("tokenMarket.billNext")}
            </button>
          </div>
        </div>
      )}

      {selected && (
        <div className="section section-card" style={{ marginTop: 16 }}>
          <h2>{t("tokenMarket.billDisputesTitle")}</h2>
          {!selected.providerView && (
            <div style={{ marginBottom: 16 }}>
              <h3>{t("tokenMarket.billDisputeNew")}</h3>
              <div style={{ display: "flex", gap: 12, flexWrap: "wrap" }}>
                <div>
                  <label className="form-label" htmlFor="dispute-amount">{t("tokenMarket.billDisputeClaimedAmount")}</label>
                  <input
                    id="dispute-amount"
                    className="form-input"
                    type="number"
                    min="0"
                    step="0.01"
                    value={dAmount}
                    onChange={(e) => setDAmount(e.target.value)}
                  />
                </div>
                <div>
                  <label className="form-label" htmlFor="dispute-start">{t("tokenMarket.billDisputePeriodStart")}</label>
                  <input
                    id="dispute-start"
                    className="form-input"
                    type="datetime-local"
                    value={dStart}
                    onChange={(e) => setDStart(e.target.value)}
                  />
                </div>
                <div>
                  <label className="form-label" htmlFor="dispute-end">{t("tokenMarket.billDisputePeriodEnd")}</label>
                  <input
                    id="dispute-end"
                    className="form-input"
                    type="datetime-local"
                    value={dEnd}
                    onChange={(e) => setDEnd(e.target.value)}
                  />
                </div>
              </div>
              <div style={{ marginTop: 8 }}>
                <label className="form-label" htmlFor="dispute-reason">{t("tokenMarket.billDisputeReason")}</label>
                <input
                  id="dispute-reason"
                  className="form-input"
                  type="text"
                  value={dReason}
                  onChange={(e) => setDReason(e.target.value)}
                />
              </div>
              <div style={{ marginTop: 8 }}>
                <label className="form-label" htmlFor="dispute-detail">{t("tokenMarket.billDisputeDetail")}</label>
                <textarea
                  id="dispute-detail"
                  className="form-input"
                  rows={3}
                  value={dDetail}
                  onChange={(e) => setDDetail(e.target.value)}
                />
              </div>
              {selectedRequestIds.length > 0 && (
                <p className="form-hint">
                  {t("tokenMarket.billDisputeSelectedRequests")}: {selectedRequestIds.length}
                </p>
              )}
              <div style={{ marginTop: 8 }}>
                <button className="btn btn-primary" onClick={() => void submitDispute()} disabled={disputeSubmitting}>
                  {disputeSubmitting ? t("tokenMarket.billDisputeSubmitting") : t("tokenMarket.billDisputeSubmit")}
                </button>
              </div>
            </div>
          )}
          {disputes.length === 0 ? (
            <p className="form-hint">{t("tokenMarket.billDisputesEmpty")}</p>
          ) : (
            disputes.map((d) => (
              <div key={d.id} style={{ borderTop: "1px solid var(--border, #ddd)", paddingTop: 12, marginTop: 12 }}>
                <p className="form-hint">
                  {t("tokenMarket.status")}: {d.status} · {t("tokenMarket.billDisputeClaimedAmount")}: {(d.claimed_amount_usd ?? 0).toFixed(4)}
                  {d.period_start || d.period_end ? ` · ${d.period_start || ""} ~ ${d.period_end || ""}` : ""}
                  {d.created_at ? ` · ${d.created_at}` : ""}
                </p>
                {(d.late_window || d.status === "pending_acceptance") && (
                  <p className="form-hint">{t("tokenMarket.billDisputePendingAcceptance")}</p>
                )}
                {d.reason && <p>{d.reason}</p>}
                {d.detail && <p className="form-hint">{d.detail}</p>}
                {d.request_ids && d.request_ids.length > 0 && (
                  <p className="form-hint">{t("tokenMarket.billRequestId")}: {d.request_ids.join(", ")}</p>
                )}
                {d.seller_response ? (
                  <p className="form-hint">
                    {t("tokenMarket.billDisputeSellerResponse")}: {d.seller_response}
                    {d.seller_responded_at ? ` · ${d.seller_responded_at}` : ""}
                  </p>
                ) : (
                  <p className="form-hint">{t("tokenMarket.billDisputeNoResponse")}</p>
                )}
                {d.resolution && (
                  <p className="form-hint">
                    {d.resolution}
                    {d.resolved_at ? ` · ${d.resolved_at}` : ""}
                  </p>
                )}
                {selected.providerView && (d.status === "open" || d.status === "pending_acceptance") && (
                  <div style={{ marginTop: 8 }}>
                    <textarea
                      className="form-input"
                      rows={2}
                      placeholder={t("tokenMarket.billDisputeRespondPlaceholder")}
                      value={respondDrafts[d.id] || ""}
                      onChange={(e) => setRespondDrafts((prev) => ({ ...prev, [d.id]: e.target.value }))}
                    />
                    <div style={{ marginTop: 4 }}>
                      <button
                        className="btn btn-secondary"
                        onClick={() => void submitResponse(d.id)}
                        disabled={!(respondDrafts[d.id] || "").trim()}
                      >
                        {t("tokenMarket.billDisputeRespondSubmit")}
                      </button>
                    </div>
                  </div>
                )}
              </div>
            ))
          )}
        </div>
      )}

      {selected && (
        <div className="section section-card" style={{ marginTop: 16 }}>
          <h2>{t("tokenMarket.billPacksTitle")}</h2>
          {packs.length === 0 ? (
            <p className="form-hint">{t("tokenMarket.billPacksEmpty")}</p>
          ) : (
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t("tokenMarket.billPackPeriod")}</th>
                  <th>{t("tokenMarket.billPackRows")}</th>
                  <th>{t("tokenMarket.usageCost")}</th>
                  <th>{t("tokenMarket.billWaived")}</th>
                  <th>{t("tokenMarket.billPackReconStatus")}</th>
                  <th></th>
                </tr>
              </thead>
              <tbody>
                {packs.map((pack) => (
                  <tr key={pack.id}>
                    <td>{pack.period_start} ~ {pack.period_end}</td>
                    <td>{pack.row_count}</td>
                    <td>{(pack.total_cost_usd ?? 0).toFixed(4)}</td>
                    <td>{(pack.total_waived_usd ?? 0).toFixed(4)}</td>
                    <td>{pack.recon_status || "-"}</td>
                    <td>
                      <button className="btn btn-secondary" onClick={() => void savePack(pack, "json")}>
                        {t("tokenMarket.billPackDownloadJSON")}
                      </button>{" "}
                      <button className="btn btn-secondary" onClick={() => void savePack(pack, "csv")}>
                        {t("tokenMarket.billPackDownloadCSV")}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      )}
    </div>
  );
}
