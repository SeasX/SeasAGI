import { useEffect, useState } from "react";
import { Navigate, useParams, useSearchParams } from "react-router-dom";
import { TokenMarketPage } from "./TokenMarketPage";
import { TokenMyListingsPage } from "./TokenMyListingsPage";
import { TokenMyOrdersPage } from "./TokenMyOrdersPage";
import { TokenMySubscriptionsPage } from "./TokenMySubscriptionsPage";
import { TokenMySettlementsPage } from "./TokenMySettlementsPage";
import { TokenProviderEarningsPage } from "./TokenProviderEarningsPage";
import { TokenListingCreatePage } from "./TokenListingCreatePage";
import { TokenListingDetailPage } from "./TokenListingDetailPage";
import { TokenScanTradePage } from "./TokenScanTradePage";
import { useTranslation } from "../i18n";

// TokenMarketHubPage is the single Token Market page. The market used to
// occupy nine routes; here the six list views are tabs, creating a listing
// and viewing one are drawers, and scan & trade is an in-page overlay. The
// old routes redirect into this page (see App.tsx), so links the tab pages
// still make to those routes land back here on the right tab or overlay.
type MarketTab = "market" | "listings" | "orders" | "subscriptions" | "settlements" | "earnings";

const TABS: MarketTab[] = ["market", "listings", "orders", "subscriptions", "settlements", "earnings"];

const TAB_LABEL_KEYS: Record<MarketTab, string> = {
  market: "nav.tokenMarket",
  listings: "tokenMarket.myListings",
  orders: "tokenMarket.myOrders",
  subscriptions: "tokenMarket.mySubscriptions",
  settlements: "tokenMarket.mySettlements",
  earnings: "tokenMarket.providerEarnings",
};

export function TokenMarketHubPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const { t } = useTranslation();
  const initialTab = searchParams.get("tab") as MarketTab;
  const [activeTab, setActiveTab] = useState<MarketTab>(
    TABS.includes(initialTab) ? initialTab : "market"
  );

  useEffect(() => {
    const tab = searchParams.get("tab") as MarketTab;
    if (tab && TABS.includes(tab) && tab !== activeTab) {
      setActiveTab(tab);
    }
  }, [searchParams]);

  const listingId = searchParams.get("listing");
  const showCreate = searchParams.get("create") === "1";
  const scanOrderId = searchParams.get("order");

  const writeParams = (mutate: (p: URLSearchParams) => void) => {
    const next = new URLSearchParams(searchParams);
    mutate(next);
    setSearchParams(next, { replace: true });
  };

  const switchTab = (tab: MarketTab) => {
    setActiveTab(tab);
    writeParams((p) => {
      p.set("tab", tab);
      p.delete("listing");
      p.delete("create");
      p.delete("order");
    });
  };

  const closeOverlay = () =>
    writeParams((p) => {
      p.delete("listing");
      p.delete("create");
      p.delete("order");
    });

  return (
    <div className="page token-market-hub-page">
      <div className="tab-bar">
        {TABS.map((tab) => (
          <button
            key={tab}
            className={activeTab === tab ? "active" : ""}
            onClick={() => switchTab(tab)}
          >
            {t(TAB_LABEL_KEYS[tab])}
          </button>
        ))}
      </div>

      {activeTab === "market" && <TokenMarketPage />}
      {activeTab === "listings" && <TokenMyListingsPage />}
      {activeTab === "orders" && <TokenMyOrdersPage />}
      {activeTab === "subscriptions" && <TokenMySubscriptionsPage />}
      {activeTab === "settlements" && <TokenMySettlementsPage />}
      {activeTab === "earnings" && <TokenProviderEarningsPage />}

      {listingId && (
        <div className="drawer-overlay" onClick={closeOverlay}>
          <div className="drawer" onClick={(e) => e.stopPropagation()}>
            <TokenListingDetailPage listingId={listingId} onClose={closeOverlay} />
          </div>
        </div>
      )}

      {showCreate && (
        <div className="drawer-overlay" onClick={closeOverlay}>
          <div className="drawer" onClick={(e) => e.stopPropagation()}>
            <TokenListingCreatePage onDone={() => switchTab("listings")} onCancel={closeOverlay} />
          </div>
        </div>
      )}

      {scanOrderId && (
        <div className="drawer-overlay" onClick={closeOverlay}>
          <div className="drawer" onClick={(e) => e.stopPropagation()}>
            <TokenScanTradePage orderId={scanOrderId} onDone={() => switchTab("orders")} onClose={closeOverlay} />
          </div>
        </div>
      )}
    </div>
  );
}

// TokenListingRedirect carries the old /token-market/listing/:id route into
// the hub's detail drawer.
export function TokenListingRedirect() {
  const { id } = useParams<{ id: string }>();
  return <Navigate to={`/token-market?tab=market&listing=${id ?? ""}`} replace />;
}

// TokenScanTradeRedirect carries the old /token-market/scan-trade?order=
// route into the hub's scan overlay, keeping the order id it was linked with.
export function TokenScanTradeRedirect() {
  const [searchParams] = useSearchParams();
  const order = searchParams.get("order");
  const suffix = order ? `&order=${encodeURIComponent(order)}` : "";
  return <Navigate to={`/token-market?tab=market${suffix}`} replace />;
}
