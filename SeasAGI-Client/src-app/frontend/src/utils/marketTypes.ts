// Token Market data types shared by the commands wrappers and the
// market pages (bill, disputes, evidence packs, provider earnings).
// Split out of commands.ts to keep that file under the source line cap.


// GrantUsageTotals is one side's totals in a reconciliation result.
export interface GrantUsageTotals {
  requests: number;
  input_tokens: number;
  output_tokens: number;
  cost_usd: number;
}

// GrantUsageRequestRow is one per-request ledger row of a grant
// (P0 reconciliation drill-down), as returned by the platform.
export interface GrantUsageRequestRow {
  request_id: string;
  model: string;
  input_tokens: number;
  output_tokens: number;
  cost_usd: number;
  waived_usd: number;
  estimated: boolean;
  upstream_status: number;
  error_class: string;
  fault: string;
  attested: string;
  recorded_at: string;
}

export interface GrantUsageRequestsPage {
  items: GrantUsageRequestRow[];
  total: number;
  limit: number;
  offset: number;
}

// GrantActivityMatch is the user-scoped three-way comparison for one
// grant: platform ledger vs buyer activity reports vs seller reports.
export interface GrantActivityMatch {
  grant_id: string;
  listing_id?: string;
  buyer_requests: number;
  buyer_input_tokens: number;
  buyer_output_tokens: number;
  buyer_cost_usd: number;
  seller_requests: number;
  seller_input_tokens: number;
  seller_output_tokens: number;
  seller_cost_usd: number;
  ledger_requests: number;
  ledger_input_tokens: number;
  ledger_output_tokens: number;
  ledger_cost_usd: number;
  match_status: string;
  last_report_at?: string;
}

export interface GrantReconcileModel {
  model: string;
  ledger: GrantUsageTotals;
  buyer: GrantUsageTotals;
  seller: GrantUsageTotals;
  diffs?: Record<string, number>;
}

export interface GrantReconcileResult {
  grant_id: string;
  window_start: string;
  window_end: string;
  status: "matched" | "diverged" | string;
  by_model: GrantReconcileModel[];
  ledger_errors?: { total: number; by_class?: Record<string, number> };
}

// MarketDispute is one disputes-v2 record (P1): the buyer's claim
// (amount, period, linked request ids), its status — late filings sit
// in pending_acceptance until an admin accepts them — the seller's
// response, and the resolution once decided.
export interface MarketDispute {
  id: string;
  grant_id?: string;
  status: string;
  claimed_amount_usd: number;
  period_start?: string;
  period_end?: string;
  request_ids?: string[];
  reason?: string;
  detail?: string;
  late_window?: number | boolean;
  evidence_pack_id?: string;
  seller_response?: string;
  seller_responded_at?: string;
  resolution?: string;
  resolved_at?: string;
  created_at?: string;
}

// EvidencePack is one frozen evidence pack of a subscription period:
// the ledger rows as they stood at settlement, with totals and the
// three-way reconciliation status recorded at freeze time.
export interface EvidencePack {
  id: string;
  period_start: string;
  period_end: string;
  row_count: number;
  total_cost_usd: number;
  total_waived_usd: number;
  recon_status: string;
  checksum?: string;
  created_at?: string;
}

// EvidencePackDownload is a downloaded pack document: raw content
// plus the filename and mime type to save it under.
export interface EvidencePackDownload {
  content: string;
  filename: string;
  format: string;
  mime: string;
}

export interface PayoutItemAdjustment {
  id: string;
  amount_usd: number;
  reason?: string;
  created_at?: string;
}

// PayoutItemDetail is the seller's itemised payout view (P1): the
// stored gross / relay fee / pre-offset net of one payout item, every
// settlement adjustment booked against it, and the net actually
// credited after offsets.
export interface PayoutItemDetail {
  item_id?: string;
  batch_id?: string;
  subscription_id?: string;
  gross: number;
  relay_fee?: number;
  fees?: number;
  net: number;
  adjustments: PayoutItemAdjustment[];
  total_adjustments_usd: number;
  net_credited_usd: number;
  created_at?: string;
}
