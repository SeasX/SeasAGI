import { useEffect, useState } from "react";
import { platformRequest, asPlatformRecord, getPayoutItemDetail, type PayoutItemDetail } from "../utils/commands";
import { useTranslation } from "../i18n";
import { ConfirmDialog } from "../components/ConfirmDialog";

type Batch = {
  batch_id: string;
  period_start: string;
  period_end: string;
  status: string;
  total_gross: number;
  total_relay_fee: number;
  total_net: number;
  item_count: number;
};

type Item = {
  item_id: string;
  batch_id: string;
  subscription_id: string;
  gross: number;
  relay_fee: number;
  net: number;
  created_at: string;
};

type Subscriber = {
  subscription_id: string;
  grant_id?: string;
  buyer_user_id: string;
  token_label?: string;
  price: number;
  currency?: string;
  quota_usd: number;
  used_usd: number;
  status: string;
  current_period_end: string;
};

const STATUS_KEY: Record<string, string> = {
  pending: "tokenMarket.pendingApproval",
  active: "tokenMarket.statusActiveSub",
  past_due: "tokenMarket.statusPastDue",
  expired: "tokenMarket.statusExpired",
  cancelled: "tokenMarket.statusCancelledSub",
};

export function TokenProviderEarningsPage() {
  const { t } = useTranslation();
  const [batches, setBatches] = useState<Batch[]>([]);
  const [items, setItems] = useState<Item[]>([]);
  const [subs, setSubs] = useState<Subscriber[]>([]);
  const [settled, setSettled] = useState(0);
  const [pending, setPending] = useState(0);
  const [outstanding, setOutstanding] = useState(0);
  const [rate, setRate] = useState(0.05);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [confirmSubId, setConfirmSubId] = useState<string | null>(null);
  const [usageGrantId, setUsageGrantId] = useState<string | null>(null);
  const [usage, setUsage] = useState<{ requests: number; input_tokens: number; output_tokens: number; cost_usd: number; by_model: { key: string; requests: number; input_tokens: number; output_tokens: number; cost_usd: number }[] } | null>(null);
  const [usageLoading, setUsageLoading] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [detailItemId, setDetailItemId] = useState<string | null>(null);
  const [itemDetail, setItemDetail] = useState<PayoutItemDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);

  const load = async () => {
    setLoading(true);
    setError(null);
    try {
      const [earn, subsResp] = await Promise.all([
        platformRequest("GET", "/token-market/provider/earnings"),
        platformRequest("GET", "/token-market/provider/subscriptions"),
      ]);
      const earnBody = asPlatformRecord(earn.body);
      const subsBody = asPlatformRecord(subsResp.body);
      if (earn.status >= 400) throw new Error(String(earnBody.error || `HTTP ${earn.status}`));
      if (subsResp.status >= 400) throw new Error(String(subsBody.error || `HTTP ${subsResp.status}`));

      const data = earnBody.data || {};
      setBatches((data.batches || []) as Batch[]);
      setItems((data.items || []) as Item[]);
      setSettled(data.settled_net_total || 0);
      setPending(data.pending_net || 0);
      setOutstanding(data.outstanding_clawback || 0);
      setRate(data.relay_fee_rate || 0.05);
      setSubs((subsBody.data || []) as Subscriber[]);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const toggleUsage = async (grantId: string) => {
    if (usageGrantId === grantId) {
      setUsageGrantId(null);
      setUsage(null);
      return;
    }
    setUsageGrantId(grantId);
    setUsage(null);
    setUsageLoading(true);
    try {
      const resp = await platformRequest("GET", `/token-market/provider/grants/${grantId}/usage?window=30d`);
      const body = asPlatformRecord(resp.body);
      if (resp.status >= 400) throw new Error(String(body.error || `HTTP ${resp.status}`));
      setUsage((body.data || null) as typeof usage);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setUsageLoading(false);
    }
  };

  const toggleItemDetail = async (itemId: string) => {
    if (detailItemId === itemId) {
      setDetailItemId(null);
      setItemDetail(null);
      return;
    }
    setDetailItemId(itemId);
    setItemDetail(null);
    setDetailLoading(true);
    try {
      setItemDetail(await getPayoutItemDetail(itemId));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setDetailLoading(false);
    }
  };

  const confirm = async (id: string) => {
    setConfirming(true);
    try {
      const resp = await platformRequest("POST", `/token-market/subscriptions/${id}/confirm`);
      if (resp.status >= 400) throw new Error(String(asPlatformRecord(resp.body).error || `HTTP ${resp.status}`));
      await load();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setConfirming(false);
    }
  };

  return (
    <div className="page-container">
      <div className="page-header">
        <h1>{t("tokenMarket.providerEarnings")}</h1>
      </div>

      {/* TM-5: settlement lands in the platform balance (spendable on
          other tokens today); cash withdrawal is a future feature and
          is marked as such instead of pretending to exist. */}
      <div style={{ display: "flex", alignItems: "center", gap: 12, marginBottom: 16 }}>
        <button className="btn btn-ghost" disabled title={t("tokenMarket.withdrawFutureNote")}>
          {t("tokenMarket.withdraw")}
        </button>
        <span className="form-hint" style={{ margin: 0 }}>{t("tokenMarket.withdrawFutureNote")}</span>
      </div>

      {error && <div className="form-error">{error}</div>}
      {loading && <p className="form-hint">{t("common.loading")}</p>}

      <div className="stats-grid" style={{ display: "flex", gap: 24, marginBottom: 24 }}>
        <div>
          <div className="stat-label">{t("tokenMarket.settledNetTotal")}</div>
          <div className="stat-value">{settled.toFixed(2)} USD</div>
        </div>
        <div>
          <div className="stat-label">{t("tokenMarket.pendingNet")}</div>
          <div className="stat-value">{pending.toFixed(2)} USD</div>
        </div>
        <div>
          <div className="stat-label">{t("tokenMarket.relayFee")}</div>
          <div className="stat-value">{(rate * 100).toFixed(0)}%</div>
        </div>
        <div>
          <div className="stat-label">{t("tokenMarket.outstandingClawback")}</div>
          <div className="stat-value">{outstanding.toFixed(2)} USD</div>
        </div>
      </div>

      <p className="form-hint" style={{ marginBottom: 16 }}>{t("tokenMarket.earningsSettlementNote")}</p>

      <h2>{t("tokenMarket.providerSubscriptions")}</h2>
      {subs.length === 0 ? (
        <p className="form-hint">{t("tokenMarket.noData")}</p>
      ) : (
        <table className="data-table">
          <thead>
            <tr>
              <th>{t("tokenMarket.tokenLabel")}</th>
              <th>{t("tokenMarket.seller")}</th>
              <th>{t("tokenMarket.price")}</th>
              <th>{t("tokenMarket.usedQuota")}</th>
              <th>{t("tokenMarket.status")}</th>
              <th>{t("tokenMarket.nextCharge")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {subs.map((s) => (
              <tr key={s.subscription_id}>
                <td>{s.token_label || "-"}</td>
                <td>{s.buyer_user_id}</td>
                <td>{s.price.toFixed(2)} {s.currency || "USD"}</td>
                <td>
                  {s.used_usd.toFixed(2)} / {s.quota_usd.toFixed(2)}
                </td>
                <td>{t(STATUS_KEY[s.status] || "tokenMarket.status")}</td>
                <td>{s.current_period_end || "-"}</td>
                <td>
                  {s.grant_id && (
                    <button className="btn btn-ghost" onClick={() => void toggleUsage(s.grant_id!)} disabled={usageLoading}>
                      {t("tokenMarket.usageDetail")}
                    </button>
                  )}
                  {s.status === "pending" && (
                    <button
                      className="btn btn-primary"
                      onClick={() => setConfirmSubId(s.subscription_id)}
                      disabled={confirming}
                    >
                      {confirming ? t("common.processing") : t("tokenMarket.statusActiveSub")}
                    </button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {usageGrantId && (
        <div style={{ marginTop: 16 }}>
          <h3>{t("tokenMarket.usageDetail")} · 30d</h3>
          {usageLoading && <p className="form-hint">{t("common.loading")}</p>}
          {usage && (
            <>
              <p className="form-hint">
                {t("tokenMarket.requests")}: {usage.requests} · {t("tokenMarket.inputTokens")}: {usage.input_tokens} · {t("tokenMarket.outputTokens")}: {usage.output_tokens} · {t("tokenMarket.usageCost")}: {usage.cost_usd.toFixed(4)}
              </p>
              {usage.by_model.length > 0 && (
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>{t("tokenMarket.tokenLabel")}</th>
                      <th>{t("tokenMarket.requests")}</th>
                      <th>{t("tokenMarket.inputTokens")}</th>
                      <th>{t("tokenMarket.outputTokens")}</th>
                      <th>{t("tokenMarket.usageCost")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {usage.by_model.map((m) => (
                      <tr key={m.key}>
                        <td>{m.key || "-"}</td>
                        <td>{m.requests}</td>
                        <td>{m.input_tokens}</td>
                        <td>{m.output_tokens}</td>
                        <td>{m.cost_usd.toFixed(4)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
            </>
          )}
        </div>
      )}

      <h2 style={{ marginTop: 32 }}>{t("tokenMarket.payoutBatches")}</h2>
      {batches.length === 0 ? (
        <p className="form-hint">{t("tokenMarket.noData")}</p>
      ) : (
        <table className="data-table">
          <thead>
            <tr>
              <th>{t("tokenMarket.batch")}</th>
              <th>{t("tokenMarket.createdAt")}</th>
              <th>{t("tokenMarket.gross")}</th>
              <th>{t("tokenMarket.relayFee")}</th>
              <th>{t("tokenMarket.net")}</th>
            </tr>
          </thead>
          <tbody>
            {batches.map((b) => (
              <tr key={b.batch_id}>
                <td>{b.batch_id}</td>
                <td>{b.period_start} ~ {b.period_end}</td>
                <td>{b.total_gross.toFixed(2)}</td>
                <td>{b.total_relay_fee.toFixed(2)}</td>
                <td>{b.total_net.toFixed(2)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {items.length > 0 && (
        <>
          <h3 style={{ marginTop: 24 }}>{t("tokenMarket.mySettlements")}</h3>
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("tokenMarket.batch")}</th>
                <th>{t("tokenMarket.gross")}</th>
                <th>{t("tokenMarket.relayFee")}</th>
                <th>{t("tokenMarket.net")}</th>
                <th>{t("tokenMarket.createdAt")}</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {items.map((i) => (
                <tr key={i.item_id}>
                  <td>{i.batch_id}</td>
                  <td>{i.gross.toFixed(2)}</td>
                  <td>{i.relay_fee.toFixed(2)}</td>
                  <td>{i.net.toFixed(2)}</td>
                  <td>{i.created_at}</td>
                  <td>
                    <button className="btn btn-ghost" onClick={() => void toggleItemDetail(i.item_id)} disabled={detailLoading}>
                      {detailItemId === i.item_id ? t("tokenMarket.payoutHideDetail") : t("tokenMarket.payoutItemDetail")}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {detailItemId && (
            <div style={{ marginTop: 16 }}>
              <h3>{t("tokenMarket.payoutItemDetail")} · {detailItemId}</h3>
              {detailLoading && <p className="form-hint">{t("common.loading")}</p>}
              {itemDetail && (
                <>
                  <p className="form-hint">
                    {t("tokenMarket.gross")}: {itemDetail.gross.toFixed(4)} · {t("tokenMarket.relayFee")}: {(itemDetail.relay_fee ?? itemDetail.fees ?? 0).toFixed(4)} ·{" "}
                    {t("tokenMarket.net")}: {itemDetail.net.toFixed(4)} · {t("tokenMarket.payoutTotalAdjustments")}: {(itemDetail.total_adjustments_usd ?? 0).toFixed(4)} ·{" "}
                    {t("tokenMarket.payoutNetCredited")}: {(itemDetail.net_credited_usd ?? 0).toFixed(4)}
                  </p>
                  <h4 style={{ marginTop: 12 }}>{t("tokenMarket.payoutAdjustments")}</h4>
                  {!itemDetail.adjustments || itemDetail.adjustments.length === 0 ? (
                    <p className="form-hint">{t("tokenMarket.payoutNoAdjustments")}</p>
                  ) : (
                    <table className="data-table">
                      <thead>
                        <tr>
                          <th>{t("tokenMarket.createdAt")}</th>
                          <th>{t("tokenMarket.payoutAdjReason")}</th>
                          <th>{t("tokenMarket.amount")}</th>
                        </tr>
                      </thead>
                      <tbody>
                        {itemDetail.adjustments.map((adj) => (
                          <tr key={adj.id}>
                            <td>{adj.created_at || "-"}</td>
                            <td>{adj.reason || "-"}</td>
                            <td>{adj.amount_usd.toFixed(4)}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  )}
                </>
              )}
            </div>
          )}
        </>
      )}
      <ConfirmDialog
        open={confirmSubId !== null}
        title={t("tokenMarket.statusActiveSub")}
        message={t("tokenMarket.confirmConfirmSubscription")}
        pending={confirming}
        onCancel={() => setConfirmSubId(null)}
        onConfirm={() => {
          const id = confirmSubId;
          setConfirmSubId(null);
          if (id) void confirm(id);
        }}
      />
    </div>
  );
}
