import { useEffect, useState } from "react";
import { useParams, useNavigate } from "react-router-dom";
import { platformRequest, asPlatformRecord } from "../utils/commands";
import { useTranslation } from "../i18n";
import type { MarketListing } from "../stores/marketStore";

interface SellerReview {
  review_id: string;
  order_id: string;
  reviewer_name: string;
  rating: number;
  comment: string;
  created_at: string;
}

interface SellerReviewData {
  reviews: SellerReview[];
  total: number;
  avg_rating: number;
}

export function TokenListingDetailPage({ listingId, onClose }: { listingId?: string; onClose?: () => void }) {
  const { id: paramId } = useParams<{ id: string }>();
  const id = listingId ?? paramId;
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [listing, setListing] = useState<MarketListing | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [purchasing, setPurchasing] = useState(false);
  // Purchase action error (separate from page-level error so the whole page is not replaced by the error message)
  const [purchaseError, setPurchaseError] = useState<string | null>(null);
  // Subscription params: listing price is weekly; monthly bills 4 weeks (matches server-side CreateSubscription)
  const [period, setPeriod] = useState<"weekly" | "monthly">("weekly");
  const [autoRenew, setAutoRenew] = useState(true);
  const [subscribeNotice, setSubscribeNotice] = useState<string | null>(null);
  const [sellerReviews, setSellerReviews] = useState<SellerReviewData | null>(null);
  const [reviewLoading, setReviewLoading] = useState(false);
  // My market balance: used to hint whether the balance is sufficient before ordering
  const [myBalance, setMyBalance] = useState<number | null>(null);

  useEffect(() => {
    const fetchListing = async () => {
      setLoading(true);
      setError(null);
      try {
        const resp = await platformRequest("GET", `/token-market/listings/${id}`);
        if (resp.status >= 400) throw new Error(`HTTP ${resp.status}`);
        const data = asPlatformRecord(resp.body);
        setListing(data.data as MarketListing);
        // Fetch my market balance (pre-order hint)
        platformRequest("GET", "/token-market/account")
          .then((r) => (r.status < 400 ? asPlatformRecord(r.body) : null))
          .then((d) => {
            if (typeof d?.data?.balance === "number") setMyBalance(d.data.balance);
          })
          .catch(() => {});
        // P11: fetch seller reviews
        if (data.data?.seller_user_id) {
          fetchSellerReviews(data.data.seller_user_id);
        }
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        setLoading(false);
      }
    };
    fetchListing();
  }, [id]);

  // P11: fetch seller reviews
  const fetchSellerReviews = async (sellerID: string) => {
    setReviewLoading(true);
    try {
      const resp = await platformRequest("GET", `/token-market/sellers/${sellerID}/reviews`);
      if (resp.status >= 400) throw new Error(`HTTP ${resp.status}`);
      const data = asPlatformRecord(resp.body);
      setSellerReviews(data.data as SellerReviewData);
    } catch {
      setSellerReviews(null);
    } finally {
      setReviewLoading(false);
    }
  };

  const handlePurchase = async () => {
    if (!listing) return;
    setPurchasing(true);
    setPurchaseError(null);
    try {
      const resp = await platformRequest("POST", "/token-market/orders", { listing_id: listing.listing_id });
      if (resp.status >= 400) {
        const errData = asPlatformRecord(resp.body);
        throw new Error(String(errData.error || `HTTP ${resp.status}`));
      }
      const data = asPlatformRecord(resp.body);
      // Navigate to the scan-trade page
      navigate(`/token-market/scan-trade?order=${data.data.order_id}`);
    } catch (err) {
      setPurchaseError(err instanceof Error ? err.message : String(err));
    } finally {
      setPurchasing(false);
    }
  };

  // Subscription listings must go through /subscriptions: the buyout endpoint grants the whole quota at the weekly price and locks the listing.
  const handleSubscribe = async () => {
    if (!listing) return;
    setPurchasing(true);
    setPurchaseError(null);
    setSubscribeNotice(null);
    try {
      const resp = await platformRequest("POST", "/token-market/subscriptions", {
        listing_id: listing.listing_id,
        period,
        auto_renew: autoRenew,
      });
      if (resp.status >= 400) {
        const errData = asPlatformRecord(resp.body);
        throw new Error(String(errData.error || `HTTP ${resp.status}`));
      }
      setSubscribeNotice(t("tokenMarket.subscriptionCreatedHint"));
    } catch (err) {
      setPurchaseError(err instanceof Error ? err.message : String(err));
    } finally {
      setPurchasing(false);
    }
  };

  if (loading) return <div className="page-container"><div className="loading-state">{t("common.loading")}</div></div>;
  if (error) return <div className="page-container"><div className="form-error">{error}</div></div>;
  if (!listing) return <div className="page-container"><div className="empty-state"><p>{t("tokenMarket.listingNotFound")}</p></div></div>;

  const isSubscription = listing.sale_type === "subscription";
  // Deal price: fixed_price is the original price; discount is the discounted actual price; subscription is the fee for the selected period
  // (listing.price is the weekly price; monthly = weekly × 4, both with a 28-day delivery period, consistent with the server).
  const weeklyPrice = listing.price;
  const dealAmount = isSubscription
    ? (period === "monthly" ? weeklyPrice * 4 : weeklyPrice)
    : listing.sale_type === "fixed_price"
      ? listing.price
      : listing.price * (1 - listing.discount_rate);
  const periodLabel = period === "monthly" ? t("tokenMarket.monthly") : t("tokenMarket.weekly");
  const displayPrice = isSubscription
    ? `${dealAmount.toFixed(2)} ${listing.currency} / ${periodLabel}`
    : listing.sale_type === "fixed_price"
      ? `${listing.price} ${listing.currency}`
      : `${dealAmount.toFixed(2)} ${listing.currency}（${(listing.discount_rate * 100).toFixed(0)}% ${t("tokenMarket.off")}）`;
  const insufficient = myBalance !== null && myBalance < dealAmount;
  const remainingSlots = Math.max((listing.capacity ?? 1) - (listing.active_subscriptions ?? 0), 0);

  return (
    <div className="page-container">
      <div className="page-header">
        <h1>{listing.token_label}</h1>
        <button className="btn btn-secondary" onClick={() => (onClose ? onClose() : navigate("/token-market"))}>
          ← {t("tokenMarket.backToMarket")}
        </button>
      </div>

      <div className="detail-card">
        <div className="detail-row">
          <span className="detail-key">{t("tokenMarket.seller")}</span>
          <span className="detail-value">{listing.seller_username}</span>
        </div>
        <div className="detail-row">
          <span className="detail-key">{t("tokenMarket.saleType")}</span>
          <span className="detail-value">
            {isSubscription
              ? t("tokenMarket.subscribe")
              : listing.sale_type === "fixed_price"
                ? t("tokenMarket.fixedPrice")
                : t("tokenMarket.discount")}
          </span>
        </div>
        <div className="detail-row">
          <span className="detail-key">{t("tokenMarket.price")}</span>
          <span className="detail-value price-value">{displayPrice}</span>
        </div>
        {isSubscription && (
          <>
            <div className="detail-row">
              <span className="detail-key">{t("tokenMarket.billingCycle")}</span>
              <span className="detail-value">
                {period === "monthly" ? t("tokenMarket.monthlyCycleNote") : t("tokenMarket.weeklyCycleNote")}
              </span>
            </div>
            <div className="detail-row">
              <span className="detail-key">{t("tokenMarket.quotaUsageNote")}</span>
              <span className="detail-value">{t("tokenMarket.quotaUsageNoteText")}</span>
            </div>
            <div className="detail-row">
              <span className="detail-key">{t("tokenMarket.quotaPerSlot")}</span>
              <span className="detail-value">${(listing.quota_per_slot_usd ?? 0).toFixed(2)}</span>
            </div>
            <div className="detail-row">
              <span className="detail-key">{t("tokenMarket.capacity")}</span>
              <span className="detail-value">
                {t("tokenMarket.remainingSlots", { left: String(remainingSlots), total: String(listing.capacity ?? 1) })}
              </span>
            </div>
            <div className="detail-row">
              <span className="detail-key">{t("tokenMarket.period")}</span>
              <span className="detail-value">
                <select
                  className="input"
                  value={period}
                  onChange={(e) => setPeriod(e.target.value as "weekly" | "monthly")}
                  disabled={purchasing}
                >
                  <option value="weekly">{t("tokenMarket.weekly")}</option>
                  <option value="monthly">{t("tokenMarket.monthly")}</option>
                </select>
              </span>
            </div>
            <div className="detail-row">
              <span className="detail-key">{t("tokenMarket.autoRenew")}</span>
              <span className="detail-value">
                <input
                  type="checkbox"
                  checked={autoRenew}
                  onChange={(e) => setAutoRenew(e.target.checked)}
                  disabled={purchasing}
                />
              </span>
            </div>
          </>
        )}
        {/* Subscriptions grant only "quota per unit"; the available quota pool is the seller's total pool and must not be shown as buyer-available quota. */}
        {!isSubscription && listing.available_quota > 0 && (
          <div className="detail-row">
            <span className="detail-key">{t("tokenMarket.quotaYouReceive")}</span>
            <span className="detail-value">${listing.available_quota.toFixed(2)}</span>
          </div>
        )}
        <div className="detail-row">
          <span className="detail-key">{t("tokenMarket.status")}</span>
          <span className={`status-badge status-${listing.status}`}>{listing.status}</span>
        </div>
        <div className="detail-row">
          <span className="detail-key">{t("tokenMarket.createdAt")}</span>
          <span className="detail-value">{listing.created_at}</span>
        </div>

        {listing.status === "active" && (
          <div className="detail-actions">
            {insufficient && (
              <div className="form-error" style={{ marginBottom: "8px" }}>
                {t("tokenMarket.insufficientBalance")}
              </div>
            )}
            {myBalance !== null && (
              <div className="detail-row" style={{ marginBottom: "8px" }}>
                <span className="detail-key">{t("tokenMarket.myBalance")}</span>
                <span className="detail-value">${myBalance.toFixed(2)}</span>
              </div>
            )}
            {isSubscription && remainingSlots <= 0 && (
              <div className="form-error" style={{ marginBottom: "8px" }}>
                {t("tokenMarket.remainingSlots", { left: "0", total: String(listing.capacity ?? 1) })}
              </div>
            )}
            <button
              className="btn btn-primary"
              onClick={isSubscription ? handleSubscribe : handlePurchase}
              disabled={purchasing || insufficient || (isSubscription && remainingSlots <= 0)}
            >
              {purchasing
                ? t("common.processing")
                : isSubscription
                  ? t("tokenMarket.subscribeNow")
                  : t("tokenMarket.purchase")}
            </button>
            {isSubscription && (
              <p style={{ fontSize: "12px", color: "var(--text-secondary)", marginTop: "8px" }}>
                {t("tokenMarket.subscriptionNote")}
              </p>
            )}
          </div>
        )}
        {subscribeNotice && <div className="form-success">{subscribeNotice}</div>}
        {purchaseError && <div className="form-error">{purchaseError}</div>}
      </div>

      {/* P11: seller reviews */}
      <div className="detail-card" style={{ marginTop: "16px" }}>
        <h3 style={{ marginBottom: "12px" }}>{t("tokenMarket.sellerReviews") || "Seller Reviews"}</h3>
        {reviewLoading && <div className="loading-state">{t("common.loading")}</div>}
        {!reviewLoading && sellerReviews && sellerReviews.total > 0 && (
          <>
            <div className="detail-row" style={{ marginBottom: "12px" }}>
              <span className="detail-key">{t("tokenMarket.avgRating") || "Avg Rating"}</span>
              <span className="detail-value">
                {"★".repeat(Math.round(sellerReviews.avg_rating))}{"☆".repeat(5 - Math.round(sellerReviews.avg_rating))}
                {" "}
                <strong>{sellerReviews.avg_rating.toFixed(1)}</strong>
                {" "}({sellerReviews.total} {t("tokenMarket.reviews") || "reviews"})
              </span>
            </div>
            <div className="review-list">
              {sellerReviews.reviews.map((r) => (
                <div key={r.review_id} className="review-item" style={{ padding: "8px 0", borderBottom: "1px solid var(--border-color)" }}>
                  <div style={{ display: "flex", justifyContent: "space-between", marginBottom: "4px" }}>
                    <span style={{ fontWeight: 600 }}>{r.reviewer_name || "Anonymous"}</span>
                    <span>{"★".repeat(r.rating)}{"☆".repeat(5 - r.rating)}</span>
                  </div>
                  {r.comment && <p style={{ fontSize: "13px", color: "var(--text-secondary)" }}>{r.comment}</p>}
                  <span style={{ fontSize: "11px", color: "var(--text-tertiary)" }}>{r.created_at}</span>
                </div>
              ))}
            </div>
          </>
        )}
        {!reviewLoading && (!sellerReviews || sellerReviews.total === 0) && (
          <p style={{ color: "var(--text-secondary)" }}>{t("tokenMarket.noReviews") || "No reviews yet"}</p>
        )}
      </div>
    </div>
  );
}
