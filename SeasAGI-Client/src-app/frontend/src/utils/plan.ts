import type { CloudBilling, PlanTier } from "./types";

// Plan tiers only accept exact matches. The old implementation used includes for substring matching,
// so any plan_id containing "enterprise"/"pro" was misclassified as a paid tier (P2-4).
// Note: the frontend check is display-only; actual authorization and quota decisions live on the server.
const KNOWN_TIERS: PlanTier[] = ["free", "pro", "teams", "enterprise"];

function exactTier(value: string | undefined | null): PlanTier | null {
  const normalized = (value || "").trim().toLowerCase();
  return KNOWN_TIERS.find((tier) => tier === normalized) ?? null;
}

export function normalizePlanTier(billing: CloudBilling | null | undefined): PlanTier | null {
  if (!billing) return null;
  // plan_id is the authoritative field; plan_name is only a fallback for legacy data missing plan_id, and is matched exactly too.
  return exactTier(billing.plan_id) ?? exactTier(billing.plan_name);
}

export function formatPlanTier(billing: CloudBilling | null | undefined): string {
  const tier = normalizePlanTier(billing);
  if (tier === "enterprise") return "ENTERPRISE";
  if (tier === "teams") return "TEAMS";
  if (tier === "pro") return "PRO";
  return "FREE";
}
