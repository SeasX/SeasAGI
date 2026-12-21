import { create } from "zustand";
import type { FreeChannel } from "../utils/freeChannels";

// Free-channel session shared by Token Market / Playground / Home.
// items === null means "never loaded"; guest marks a response fetched without a signed-in session,
// and viewTracked dedupes the free_channel_view funnel event across page switches.
export interface FreeChannelSession {
  items: FreeChannel[] | null;
  fetchedAt: number | null;
  guest: boolean;
  viewTracked: boolean;
}

// Token Market listing info
export interface MarketListing {
  listing_id: string;
  seller_user_id: string;
  seller_username: string;
  token_label: string;
  token_fingerprint: string;
  sale_type: "discount" | "fixed_price" | "subscription";
  price: number;
  discount_rate: number;
  available_quota: number;
  capacity?: number;
  active_subscriptions?: number;
  quota_per_slot_usd?: number;
  currency: string;
  status: "active" | "locked" | "sold" | "cancelled";
  // PX-7 recheck state and PX-14 owner reserve, as returned by
  // the platform API; absent on listings created before them.
  verification_status?: string;
  last_verified_at?: string;
  owner_reserve_bps?: number;
  created_at: string;
  updated_at: string;
}

// Token Market order
export interface MarketOrder {
  order_id: string;
  listing_id: string;
  buyer_user_id: string;
  seller_user_id: string;
  amount: number;
  commission_amount: number;
  settlement_amount: number;
  commission_rate: number;
  currency: string;
  status: "pending" | "confirmed" | "cancelled" | "settled";
  scan_code: string;
  trade_confirmed_at: string;
  created_at: string;
  updated_at: string;
  role: "buyer" | "seller";
}

// Settlement record
export interface MarketSettlement {
  settlement_id: string;
  order_id: string;
  listing_id: string;
  token_label: string;
  trade_amount: number;
  seller_payout: number;
  platform_commission: number;
  settlement_status: "pending" | "settled" | "failed";
  settled_at: string;
  created_at: string;
}

interface MarketStore {
  marketVisible: boolean;
  marketListings: MarketListing[];
  myListings: MarketListing[];
  myOrders: MarketOrder[];
  mySettlements: MarketSettlement[];
  tradeSession: MarketOrder | null;
  commissionPreview: { amount: number; commission: number; payout: number } | null;
  loading: boolean;
  error: string | null;
  freeChannelSession: FreeChannelSession;
  setMarketVisible: (visible: boolean) => void;
  setMarketListings: (listings: MarketListing[] | ((prev: MarketListing[]) => MarketListing[])) => void;
  setMyListings: (listings: MarketListing[]) => void;
  setMyOrders: (orders: MarketOrder[]) => void;
  setMySettlements: (settlements: MarketSettlement[]) => void;
  setTradeSession: (session: MarketOrder | null) => void;
  setCommissionPreview: (preview: { amount: number; commission: number; payout: number } | null) => void;
  setLoading: (loading: boolean) => void;
  setError: (error: string | null) => void;
  setFreeChannelSession: (patch: Partial<FreeChannelSession>) => void;
  resetFreeChannelSession: () => void;
  reset: () => void;
}

const emptyFreeChannelSession: FreeChannelSession = {
  items: null,
  fetchedAt: null,
  guest: false,
  viewTracked: false,
};

export const useMarketStore = create<MarketStore>((set) => ({
  marketVisible: false,
  marketListings: [],
  myListings: [],
  myOrders: [],
  mySettlements: [],
  tradeSession: null,
  commissionPreview: null,
  loading: false,
  error: null,
  freeChannelSession: emptyFreeChannelSession,
  setMarketVisible: (marketVisible) => set({ marketVisible }),
  setMarketListings: (listings) =>
    set((state) => ({
      marketListings: typeof listings === "function" ? listings(state.marketListings) : listings,
    })),
  setMyListings: (myListings) => set({ myListings }),
  setMyOrders: (myOrders) => set({ myOrders }),
  setMySettlements: (mySettlements) => set({ mySettlements }),
  setTradeSession: (tradeSession) => set({ tradeSession }),
  setCommissionPreview: (commissionPreview) => set({ commissionPreview }),
  setLoading: (loading) => set({ loading }),
  setError: (error) => set({ error }),
  setFreeChannelSession: (patch) =>
    set((state) => ({ freeChannelSession: { ...state.freeChannelSession, ...patch } })),
  resetFreeChannelSession: () => set({ freeChannelSession: emptyFreeChannelSession }),
  reset: () => set({
    marketVisible: false,
    marketListings: [],
    myListings: [],
    myOrders: [],
    mySettlements: [],
    tradeSession: null,
    commissionPreview: null,
    loading: false,
    error: null,
    freeChannelSession: emptyFreeChannelSession,
  }),
}));
