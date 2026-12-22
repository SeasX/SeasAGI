import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { platformRequest, asPlatformRecord } from "../utils/commands";
import { useTranslation } from "../i18n";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { useMarketStore } from "../stores/marketStore";

export function TokenMyListingsPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const myListings = useMarketStore((s) => s.myListings);
  const setMyListings = useMarketStore((s) => s.setMyListings);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [cancellingId, setCancellingId] = useState<string | null>(null);
  const [confirmCancelId, setConfirmCancelId] = useState<string | null>(null);
  const [earningsMap, setEarningsMap] = useState<Record<string, { payout: number; commission: number }>>({});

  const fetchListings = async () => {
    setLoading(true);
    setError(null);
    try {
      const resp = await platformRequest("GET", "/token-market/my-listings");
      if (resp.status >= 400) throw new Error(`HTTP ${resp.status}`);
      const data = asPlatformRecord(resp.body);
      setMyListings((data.data || []) as typeof myListings);

      // Fetch settlement info for sold listings
      const soldListings = ((data.data || []) as any[]).filter((l: any) => l.status === "sold");
      if (soldListings.length > 0) {
        const settlementsResp = await platformRequest("GET", "/token-market/settlements");
        if (settlementsResp.status < 400) {
          const settlementsData = asPlatformRecord(settlementsResp.body);
          const map: Record<string, { payout: number; commission: number }> = {};
          for (const s of ((settlementsData.data || []) as any[])) {
            map[s.listing_id] = { payout: s.seller_payout, commission: s.platform_commission };
          }
          setEarningsMap(map);
        }
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    fetchListings();
  }, []);

  const handleCancel = async (listingId: string) => {
    setCancellingId(listingId);
    try {
      const resp = await platformRequest("POST", `/token-market/listings/${listingId}/cancel`);
      if (resp.status >= 400) {
        const errData = asPlatformRecord(resp.body);
        throw new Error(String(errData.error || `HTTP ${resp.status}`));
      }
      // Update local state
      setMyListings(myListings.map((l) => l.listing_id === listingId ? { ...l, status: "cancelled" } : l));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setCancellingId(null);
    }
  };

  const statusLabel = (status: string) => {
    const map: Record<string, string> = {
      active: t("tokenMarket.statusActive"),
      locked: t("tokenMarket.statusLocked"),
      sold: t("tokenMarket.statusSold"),
      cancelled: t("tokenMarket.statusCancelled"),
    };
    return map[status] || status;
  };

  return (
    <div className="page-container">
      <div className="page-header">
        <h1>{t("tokenMarket.myListings")}</h1>
        <div className="page-header-actions">
          <button className="btn btn-primary" onClick={() => navigate("/token-market/create")}>
            {t("tokenMarket.createListing")}
          </button>
        </div>
      </div>

      {loading && <div className="loading-state">{t("common.loading")}</div>}
      {error && <div className="form-error">{error}</div>}

      {!loading && myListings.length === 0 && (
        <div className="empty-state">
          <div className="empty-icon">📦</div>
          <p>{t("tokenMarket.noListings")}</p>
          <button className="btn btn-primary" onClick={() => navigate("/token-market/create")}>
            {t("tokenMarket.createListing")}
          </button>
        </div>
      )}

      {!loading && myListings.length > 0 && (
        <table className="data-table">
          <thead>
            <tr>
              <th>{t("tokenMarket.tokenLabel")}</th>
              <th>{t("tokenMarket.saleType")}</th>
              <th>{t("tokenMarket.price")}</th>
              <th>{t("tokenMarket.availableQuota")}</th>
              <th>{t("tokenMarket.earnings")}</th>
              <th>{t("tokenMarket.status")}</th>
              <th>{t("tokenMarket.createdAt")}</th>
              <th>{t("common.actions")}</th>
            </tr>
          </thead>
          <tbody>
            {myListings.map((listing) => {
              const earnings = earningsMap[listing.listing_id];
              return (
                <tr key={listing.listing_id}>
                  <td>{listing.token_label}</td>
                  <td>{listing.sale_type === "fixed_price" ? t("tokenMarket.fixedPrice") : t("tokenMarket.discount")}</td>
                  <td>
                    {listing.sale_type === "fixed_price"
                      ? `${listing.price} ${listing.currency}`
                      : `${(listing.discount_rate * 100).toFixed(0)}% off`}
                  </td>
                  <td>{listing.available_quota || "-"}</td>
                  <td>
                    {listing.status === "sold" && earnings ? (
                      <span className="earnings-info">
                        {earnings.payout} {listing.currency}
                        <span className="text-muted"> ({t("tokenMarket.commission")}: {earnings.commission})</span>
                      </span>
                    ) : "-"}
                  </td>
                  <td>
                    <span className={`status-badge status-${listing.status}`}>{statusLabel(listing.status)}</span>
                    {listing.verification_status === "recheck_failed" && (
                      <div className="form-error" style={{ fontSize: 12, marginTop: 4 }}>{t("tokenMarket.sellerRecheckFailedNote")}</div>
                    )}
                    {listing.last_verified_at && listing.verification_status !== "recheck_failed" && (
                      <div className="text-muted" style={{ fontSize: 12, marginTop: 4 }}>
                        {t("tokenMarket.sellerLastVerified")}: {String(listing.last_verified_at).slice(0, 10)}
                      </div>
                    )}
                    {typeof listing.owner_reserve_bps === "number" && listing.owner_reserve_bps > 0 && (
                      <div className="text-muted" style={{ fontSize: 12, marginTop: 4 }}>
                        {t("tokenMarket.sellerReserveNote")}: {(listing.owner_reserve_bps / 100).toFixed(0)}%
                      </div>
                    )}
                  </td>
                  <td>{listing.created_at}</td>
                  <td>
                    {listing.status === "active" && (
                      <button
                        className="btn btn-sm btn-danger"
                        onClick={() => setConfirmCancelId(listing.listing_id)}
                        disabled={cancellingId === listing.listing_id}
                      >
                        {cancellingId === listing.listing_id ? t("common.processing") : t("tokenMarket.cancelListing")}
                      </button>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
      <ConfirmDialog
        open={confirmCancelId !== null}
        title={t("tokenMarket.cancelListing")}
        message={t("tokenMarket.confirmCancelListing")}
        danger
        pending={cancellingId !== null}
        onCancel={() => setConfirmCancelId(null)}
        onConfirm={() => {
          const id = confirmCancelId;
          setConfirmCancelId(null);
          if (id) void handleCancel(id);
        }}
      />
    </div>
  );
}
