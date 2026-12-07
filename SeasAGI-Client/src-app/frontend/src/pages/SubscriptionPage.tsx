import { useEffect, useState } from "react";
import { useTranslation } from "../i18n";
import { useAppStore } from "../stores/appStore";
import {
  createCheckoutSession,
  getPlans,
  getCloudBilling,
  openInBrowser,
  getEntitlement,
  refreshEntitlement,
  type EntitlementSnapshot,
} from "../utils/commands";

interface PlanInfo {
  plan_id: string;
  name: string;
  description: string;
  price: number;
  monthly_quota: number;
  max_rpm: number;
  max_tpm: number;
  sort_order: number;
  relay_enabled?: boolean;
  overage_unit_price?: number;
  hard_limit_quota?: number;
  waffo_product_id?: string;
}

const PLAN_AUDIENCES: Record<string, string> = {
  free: "subscription.freeAudience",
  pro: "subscription.proAudience",
  teams: "subscription.teamsAudience",
  enterprise: "subscription.enterpriseAudience",
};

const PLAN_VALUES: Record<string, string> = {
  free: "subscription.freeValue",
  pro: "subscription.proValue",
  teams: "subscription.teamsValue",
  enterprise: "subscription.enterpriseValue",
};

// Mapping from capability identifiers to display text; unknown capabilities show their raw identifier so new ones aren't missed in the UI.
const CAPABILITY_KEYS: Record<string, string> = {
  chat: "subscription.cap.chat",
  combo: "subscription.cap.combo",
  playground: "subscription.cap.playground",
  mitm: "subscription.cap.mitm",
  market_browse: "subscription.cap.marketBrowse",
  semantic_routing: "subscription.cap.semanticRouting",
  guardrail_model: "subscription.cap.guardrailModel",
  price_evidence: "subscription.cap.priceEvidence",
  local_reconciliation: "subscription.cap.localReconciliation",
  response_background: "subscription.cap.responseBackground",
};

export function SubscriptionPage() {
  const { t } = useTranslation();
  const auth = useAppStore((s) => s.auth);
  const cloudBilling = useAppStore((s) => s.cloudBilling);
  const setCloudBilling = useAppStore((s) => s.setCloudBilling);
  const [plans, setPlans] = useState<PlanInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [subscribing, setSubscribing] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [messageType, setMessageType] = useState<"success" | "error">("success");
  const [entitlement, setEntitlement] = useState<EntitlementSnapshot | null>(null);
  const [entitlementLoading, setEntitlementLoading] = useState(false);
  const [entitlementError, setEntitlementError] = useState<string | null>(null);

  useEffect(() => {
    (async () => {
      if (!auth.is_logged_in) {
        setLoading(false);
        return;
      }
      try {
        const items = await getPlans();
        setPlans(items.map((p: any) => ({
          plan_id: p.plan_id,
          name: p.name,
          description: p.description,
          price: p.price,
          monthly_quota: p.monthly_quota,
          max_rpm: p.max_rpm,
          max_tpm: p.max_tpm,
          sort_order: p.sort_order || 0,
          relay_enabled: p.relay_enabled,
          overage_unit_price: p.overage_unit_price,
          hard_limit_quota: p.hard_limit_quota,
          waffo_product_id: p.waffo_product_id,
        })));
      } catch {
        setPlans([]);
      }
      setLoading(false);
    })();
  }, [auth.is_logged_in]);

  // When switching back to the client window after the payment redirect, auto-refresh subscription status (the webhook already activated it server-side)
  useEffect(() => {
    const onVisible = () => {
      if (document.visibilityState === "visible" && auth.is_logged_in) {
        getCloudBilling().then(setCloudBilling).catch(() => {});
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [auth.is_logged_in, setCloudBilling]);

  // Entitlement loading: refresh and verify signature after login; fall back to local/cached snapshots on failure so the page never renders blank.
  const loadEntitlement = async (refresh: boolean) => {
    setEntitlementLoading(true);
    setEntitlementError(null);
    try {
      const snap = refresh && auth.is_logged_in ? await refreshEntitlement() : await getEntitlement();
      setEntitlement(snap);
    } catch (e: any) {
      try {
        setEntitlement(await getEntitlement());
      } catch {
        /* keep previous snapshot */
      }
      if (refresh) setEntitlementError(e?.message || t("subscription.entitlementRefreshFailed"));
    } finally {
      setEntitlementLoading(false);
    }
  };

  useEffect(() => {
    void loadEntitlement(auth.is_logged_in);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [auth.is_logged_in]);

  const handleSubscribe = async (planId: string, quantity?: number) => {
    if (!auth.is_logged_in) {
      setMessageType("error");
      setMessage(t("subscription.pleaseLogin"));
      return;
    }
    setSubscribing(planId);
    setMessage(null);
    try {
      const result = await createCheckoutSession(planId, quantity || 1);
      const url = result?.checkout_url;
      if (url) {
        setMessageType("success");
        setMessage(t("subscription.openingPayment"));
        await openInBrowser(url);
        // Add bounded polling as a fallback beyond visibilitychange: webhooks may be delayed,
        // or payment may complete in the same window so it never loses focus (A-P2-1).
        let attempts = 0;
        const timer = window.setInterval(async () => {
          attempts += 1;
          try {
            const billing = await getCloudBilling();
            if (billing) setCloudBilling(billing);
          } catch {
            /* ignore transient errors */
          }
          if (attempts >= 10) window.clearInterval(timer);
        }, 3000);
      } else {
        setMessageType("success");
        setMessage(t("subscription.switchedTo", { plan: planId }));
        setTimeout(() => window.location.reload(), 1000);
      }
    } catch (e: any) {
      setMessageType("error");
      setMessage(e.message || t("subscription.operationFailed"));
    }
    setSubscribing(null);
  };

  if (loading) return <div className="page"><div className="loading">{t("subscription.loading")}</div></div>;

  if (!auth.is_logged_in) {
    return (
      <div className="page subscription-page">
        <div className="page-header page-hero">
          <div>
            <h1>{t("subscription.title")}</h1>
            <p className="page-subtitle">{t("subscription.pageSubtitle")}</p>
          </div>
        </div>
        <div className="section section-card" style={{ textAlign: "center", padding: 48 }}>
          <p style={{ fontSize: 16, marginBottom: 16 }}>{t("subscription.pleaseLogin")}</p>
        </div>
      </div>
    );
  }

  const currentPlan = cloudBilling?.plan_id || "free";

  const sorted = [...plans].sort((a, b) => a.sort_order - b.sort_order);

  return (
    <div className="page subscription-page">
      <div className="page-header page-hero">
        <div>
          <h1>{t("subscription.title")}</h1>
          <p className="page-subtitle">{t("subscription.pageSubtitle")}</p>
        </div>
        <div className="hero-metrics">
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("subscription.currentPlanLabel")}</span>
            <strong className="hero-metric-value">{currentPlan}</strong>
          </div>
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("subscription.availablePlansLabel")}</span>
            <strong className="hero-metric-value">{plans.length}</strong>
          </div>
        </div>
      </div>

      {message && (
        <div className="status-card" style={{ marginBottom: 16, padding: 12, borderColor: messageType === "error" ? "var(--red)" : "var(--green)" }}>
          {message}
        </div>
      )}

      {entitlement && (
        <div className="section section-card">
          <div className="section-heading">
            <h2>{t("subscription.entitlementTitle")}</h2>
            <p className="hint">{t("subscription.entitlementHint")}</p>
          </div>
          <div style={{ display: "flex", flexWrap: "wrap", gap: 12, alignItems: "center", marginBottom: 12 }}>
            <span className="badge badge-blue">{entitlement.plan_id}</span>
            <span className={`badge ${entitlement.verified ? "badge-green" : ""}`}>
              {entitlement.verified ? t("subscription.entitlementVerified") : t("subscription.entitlementUnverified")}
            </span>
            {entitlement.expires_at && (
              <span className="hint">
                {t("subscription.entitlementExpires", { date: new Date(entitlement.expires_at).toLocaleString() })}
              </span>
            )}
            <button className="btn-outline btn-sm" onClick={() => loadEntitlement(true)} disabled={entitlementLoading}>
              {entitlementLoading ? t("subscription.entitlementRefreshing") : t("subscription.entitlementRefresh")}
            </button>
          </div>
          <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
            {entitlement.capabilities.map((cap) => (
              <span key={cap} className="badge">{t(CAPABILITY_KEYS[cap] || cap)}</span>
            ))}
          </div>
          {entitlementError && (
            <p className="hint" style={{ color: "var(--red)", marginTop: 8 }}>{entitlementError}</p>
          )}
          {entitlement.plan_id === "free" && (
            <p className="hint" style={{ marginTop: 8 }}>{t("subscription.entitlementUpgradeHint")}</p>
          )}
        </div>
      )}

      <div className="section section-card">
        <div className="section-heading">
          <h2>{t("subscription.planListTitle")}</h2>
          <p className="hint">{t("subscription.planListHint")}</p>
        </div>
        <div className="plan-cards">
        {sorted.map((plan) => {
          const isCurrent = currentPlan === plan.plan_id;
          const audienceKey = PLAN_AUDIENCES[plan.plan_id] || "";
          const valueKey = PLAN_VALUES[plan.plan_id] || "";
          const isEnterprise = plan.plan_id === "enterprise";
          const isFree = plan.plan_id === "free";
          const isTeams = plan.plan_id === "teams";
          // Only paid plans with a Waffo product ID configured server-side can self-checkout;
          // unconfigured plans (e.g. Teams without a payment channel) should direct users to sales instead of failing on click.
          const purchasable = !isFree && !isEnterprise && !!plan.waffo_product_id;

          return (
            <div key={plan.plan_id} className={`plan-card ${isCurrent ? "plan-current" : ""} ${isEnterprise ? "plan-enterprise" : ""}`}>
              <div className="plan-card-header">
                <h2 className="plan-name">{plan.name}</h2>
                {isCurrent && <span className="badge badge-green">{t("subscription.currentBadge")}</span>}
              </div>
              {isEnterprise ? (
                <div className="plan-price">
                  <span className="plan-amount">{t("subscription.contactSales")}</span>
                </div>
              ) : isTeams ? (
                <div className="plan-price">
                  <span className="plan-amount">${plan?.price || 0}</span>
                  <span className="plan-period">{t("subscription.perSeatMonth")}</span>
                </div>
              ) : (
                <div className="plan-price">
                  <span className="plan-amount">${plan?.price || 0}</span>
                  <span className="plan-period">{isFree ? "" : t("subscription.perMonth")}</span>
                </div>
              )}
              <div className="plan-audience">{audienceKey ? t(audienceKey) : ""}</div>
              <div className="plan-value-tag">{valueKey ? t(valueKey) : ""}</div>
              <p className="plan-desc">{plan.description}</p>
              <ul className="plan-features">
                <li><strong>{plan?.monthly_quota ? (plan.monthly_quota >= 1000000 ? `${(plan.monthly_quota / 1000000).toFixed(0)}M` : plan.monthly_quota.toLocaleString()) : (isEnterprise ? t("subscription.customQuota") : t("subscription.unlimited"))}</strong> {t("subscription.monthlyRequests")}</li>
                <li>{t("subscription.maxRPM")}: <strong>{plan?.max_rpm || 0}</strong></li>
                <li>{t("subscription.maxTPM")}: <strong>{plan?.max_tpm?.toLocaleString() || 0}</strong></li>
                {plan.relay_enabled && <li className="feature-yes">{t("subscription.cloudRelay")}</li>}
                {!plan.relay_enabled && !isFree && <li className="feature-no">{t("subscription.noCloudRelay")}</li>}
                {!!plan.overage_unit_price && plan.overage_unit_price > 0 && (
                  <li>{t("subscription.overageHint", { price: plan.overage_unit_price })}</li>
                )}
                {!!plan.hard_limit_quota && plan.hard_limit_quota > 0 && (
                  <li>{t("subscription.hardCap", { quota: plan.hard_limit_quota.toLocaleString() })}</li>
                )}
              </ul>
              {isEnterprise ? (
                <button
                  className="btn-outline"
                  onClick={() => openInBrowser("https://github.com/neeke/seasagi/issues")}
                  style={{ width: "100%" }}
                >
                  {t("subscription.contactSalesBtn")}
                </button>
              ) : isFree ? (
                <a
                  href="https://github.com/neeke/seasagi"
                  className="btn-outline"
                  style={{ width: "100%", justifyContent: "center", display: "flex", textDecoration: "none" }}
                >
                  {t("subscription.freeUsage")}
                </a>
              ) : !purchasable ? (
                <button
                  className="btn-outline"
                  onClick={() => openInBrowser("https://github.com/neeke/seasagi/issues")}
                  style={{ width: "100%" }}
                >
                  {t("subscription.contactSalesBtn")}
                </button>
              ) : (
                <div style={{ width: "100%" }}>
                  {isTeams && <div className="seat-total">{t("subscription.seatTotal", { price: plan.price, seats: 1 })}</div>}
                  <button
                    className={isCurrent ? "btn-secondary" : "btn-primary"}
                    onClick={() => handleSubscribe(plan.plan_id)}
                    disabled={subscribing === plan.plan_id || isCurrent}
                    style={{ width: "100%", marginTop: isTeams ? 8 : 0 }}
                  >
                    {subscribing === plan.plan_id ? t("subscription.processing") :
                     isCurrent ? t("subscription.currentBadge") :
                     t("subscription.subscribeWithPrice", { price: plan.price })}
                  </button>
                </div>
              )}
            </div>
          );
        })}
        </div>
      </div>
    </div>
  );
}
