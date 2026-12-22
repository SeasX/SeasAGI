// Token Market command wrappers (bill / reconciliation / disputes /
// evidence packs / provider payout detail), split out of commands.ts
// to keep that file under the source line cap. commands.ts re-exports
// every function here, so existing imports are unaffected.
import { getAppApi } from "./commands";
import type { GrantUsageRequestsPage, GrantActivityMatch, GrantReconcileResult, MarketDispute, EvidencePack, EvidencePackDownload, PayoutItemDetail } from "./marketTypes";

// getGrantUsageRequests fetches one page of per-request ledger rows
// for a grant; providerView reads the seller-scoped view.
export async function getGrantUsageRequests(
  grantId: string,
  providerView: boolean,
  window: string,
  limit: number,
  offset: number,
  model = "",
  errorClass = "",
): Promise<GrantUsageRequestsPage> {
  const data = await getAppApi().GetGrantUsageRequests(grantId, providerView, window, limit, offset, model, errorClass);
  return data as unknown as GrantUsageRequestsPage;
}

// getGrantActivity fetches the three-way activity comparison for a
// grant (ledger vs buyer reports vs seller reports).
export async function getGrantActivity(grantId: string, providerView: boolean): Promise<GrantActivityMatch> {
  const data = await getAppApi().GetGrantActivity(grantId, providerView);
  return data as unknown as GrantActivityMatch;
}

// reconcileGrant runs an on-demand reconciliation for a grant over
// the given RFC3339 window (empty bounds = platform default window).
export async function reconcileGrant(
  grantId: string,
  providerView: boolean,
  windowStart = "",
  windowEnd = "",
): Promise<GrantReconcileResult> {
  const data = await getAppApi().ReconcileGrant(grantId, providerView, windowStart, windowEnd);
  return data as unknown as GrantReconcileResult;
}

// createGrantDispute files a dispute as the grant's buyer; the
// platform answers with the created dispute, whose status shows
// whether it opened directly or waits for admin acceptance.
export async function createGrantDispute(
  grantId: string,
  claimedAmountUSD: number,
  periodStart: string,
  periodEnd: string,
  requestIDs: string[],
  reason: string,
  detail: string,
): Promise<MarketDispute> {
  const data = await getAppApi().CreateGrantDispute(grantId, claimedAmountUSD, periodStart, periodEnd, requestIDs, reason, detail);
  return data as unknown as MarketDispute;
}

// listGrantDisputes returns the disputes of one grant for the
// caller's side (buyer filings, or filings against my grants).
export async function listGrantDisputes(grantId: string, providerView: boolean): Promise<MarketDispute[]> {
  const data = await getAppApi().ListGrantDisputes(grantId, providerView);
  const items = (data as { items?: unknown }).items;
  return (Array.isArray(items) ? items : []) as MarketDispute[];
}

// getGrantDispute fetches one dispute of a grant, seller response
// and resolution included once they exist.
export async function getGrantDispute(grantId: string, providerView: boolean, disputeId: string): Promise<MarketDispute> {
  const data = await getAppApi().GetGrantDispute(grantId, providerView, disputeId);
  return data as unknown as MarketDispute;
}

// respondGrantDispute records (or overwrites) the seller's response
// to a dispute on one of my grants.
export async function respondGrantDispute(grantId: string, disputeId: string, response: string): Promise<MarketDispute> {
  const data = await getAppApi().RespondGrantDispute(grantId, disputeId, response);
  return data as unknown as MarketDispute;
}

// listEvidencePacks returns the frozen evidence packs of the
// subscription behind a grant, newest first.
export async function listEvidencePacks(grantId: string, providerView: boolean): Promise<EvidencePack[]> {
  const data = await getAppApi().ListEvidencePacks(grantId, providerView);
  const items = (data as { items?: unknown }).items;
  return (Array.isArray(items) ? items : []) as EvidencePack[];
}

// downloadEvidencePack fetches one pack as a JSON or CSV document;
// the caller saves data.content under data.filename.
export async function downloadEvidencePack(
  grantId: string,
  providerView: boolean,
  packId: string,
  format: "json" | "csv",
): Promise<EvidencePackDownload> {
  const data = await getAppApi().DownloadEvidencePack(grantId, providerView, packId, format);
  return data as unknown as EvidencePackDownload;
}

// getPayoutItemDetail returns the itemised view of one of my payout
// items: stored amounts, adjustments, and the net credited.
export async function getPayoutItemDetail(itemId: string): Promise<PayoutItemDetail> {
  const data = await getAppApi().GetPayoutItemDetail(itemId);
  return data as unknown as PayoutItemDetail;
}
