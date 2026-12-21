// Shared free-channel domain helpers.
// The free-channel session (list + freshness + funnel view flag) lives in marketStore so Token Market,
// Playground and Home read the same snapshot instead of each fetching and re-normalizing on their own.

import type { Channel } from "./types";

export interface FreeChannel {
  id?: number;
  provider_id: string;
  display_name: string;
  auth_type: string;
  base_url: string;
  free_type: string;
  monthly_tokens: string;
  models: Array<{ model_id: string; model_name: string; capability: string }>;
  description: string;
  region?: string;
  tags?: string;
  // Server-side access gating: locked entries carry no usable base_url.
  locked?: boolean;
  access_state?:
    | "open"
    | "login_required"
    | "upgrade_required"
    | "not_started"
    | "ended"
    | "exhausted"
    | "region_blocked"
    | string;
  access_tier?: string;
  open_from?: string;
  open_until?: string;
  access_note?: string;
  // Per-caller daily allowance (0 = unlimited). The server owns the ledger; the card only displays it.
  daily_quota_requests?: number;
  quota_limit?: number;
  // quota_base is the channel's built-in allowance; quota_bonus is the invite/streak reward on top.
  quota_base?: number;
  quota_bonus?: number;
  quota_used?: number;
  quota_remaining?: number;
  quota_reset_at?: string;
  // Sponsored placement (P2-2): rendered only when sponsor_name is set.
  sponsor_name?: string;
  sponsor_url?: string;
  sponsor_slot?: string;
  // region_notice explains a compliance hit (block or warn); empty means none.
  region_notice?: string;
}

export type FreeFilterTab = "all" | "keyless" | "recurring-monthly" | "one-time-initial";

export const quotaNumber = (v: unknown): number => {
  const n = Number(v);
  return Number.isFinite(n) && n > 0 ? Math.floor(n) : 0;
};

export const normalizeFreeType = (v: unknown): FreeFilterTab | "all" => {
  if (v === "keyless" || v === "recurring-monthly" || v === "one-time-initial") return v;
  return "all";
};

const normalizeBaseURL = (v: unknown): string => String(v || "").trim().replace(/\/+$/, "");

// Normalize free channel data: drop dirty entries, fill in defaults, and dedupe by provider_id + base_url.
// Locked entries are kept on purpose: guests should see what exists, they just cannot import it.
export const normalizeFreeChannels = (data: unknown): FreeChannel[] => {
  if (!Array.isArray(data)) return [];
  const seen = new Set<string>();
  const out: FreeChannel[] = [];
  for (const raw of data) {
    if (!raw || typeof raw !== "object") continue;
    const ch = raw as FreeChannel;
    const providerId = String(ch.provider_id || "").trim();
    const baseUrl = normalizeBaseURL(ch.base_url);
    const locked = !!ch.locked;
    if (!providerId) continue;
    if (!baseUrl && !locked) continue;
    const key = `${providerId}|${baseUrl.toLowerCase()}`;
    if (seen.has(key)) continue;
    seen.add(key);
    const models = Array.isArray(ch.models)
      ? ch.models
          .filter((m) => m && (m.model_id || m.model_name))
          .map((m) => ({
            model_id: String(m.model_id || m.model_name),
            model_name: m.model_name || String(m.model_id || ""),
            capability: m.capability || "chat",
          }))
      : [];
    out.push({
      ...ch,
      provider_id: providerId,
      base_url: baseUrl,
      auth_type: String(ch.auth_type || "noauth"),
      free_type: normalizeFreeType(ch.free_type),
      locked,
      access_state: String(ch.access_state || (locked ? "login_required" : "open")),
      daily_quota_requests: quotaNumber(ch.daily_quota_requests),
      quota_limit: quotaNumber(ch.quota_limit),
      quota_base: quotaNumber(ch.quota_base),
      quota_bonus: quotaNumber(ch.quota_bonus),
      quota_used: quotaNumber(ch.quota_used),
      quota_remaining: quotaNumber(ch.quota_remaining),
      quota_reset_at: String(ch.quota_reset_at || ""),
      sponsor_name: String(ch.sponsor_name || ""),
      sponsor_url: String(ch.sponsor_url || ""),
      sponsor_slot: String(ch.sponsor_slot || ""),
      region_notice: String(ch.region_notice || ""),
      models,
    });
  }
  return out;
};

export interface FreeQuotaSummary {
  limit: number;
  remaining: number;
  used: number;
  // Earliest reset among channels that still have a quota, so Home can say "resets at …".
  resetAt: string;
  channels: number;
}

// Aggregate per-channel quotas for a cross-page summary card. Channels with 0 limit (unlimited) are ignored.
export const summarizeFreeQuota = (list: FreeChannel[]): FreeQuotaSummary => {
  let limit = 0;
  let remaining = 0;
  let channels = 0;
  let resetAt = "";
  for (const ch of list) {
    const lim = quotaNumber(ch.quota_limit);
    if (lim <= 0) continue;
    channels += 1;
    limit += lim;
    remaining += Math.min(lim, quotaNumber(ch.quota_remaining));
    const at = String(ch.quota_reset_at || "");
    if (at && (!resetAt || at < resetAt)) resetAt = at;
  }
  return { limit, remaining, used: Math.max(0, limit - remaining), resetAt, channels };
};

// --- Free channel import, shared by the Token Market manual import and
// the home-page auto-import (UX-1, 用户旅程.12.20). ---

export const freeChannelImportKey = (providerType: unknown, baseUrl: unknown): string =>
  `${String(providerType || "").toLowerCase()}|${normalizeBaseURL(baseUrl).toLowerCase()}`;

// Only keyless channels can be auto-imported: anything that needs the
// user's own provider key still goes through the manual import, which
// lands disabled until a key is added in Channel Management.
export const isAutoImportableFreeChannel = (ch: FreeChannel): boolean =>
  !ch.locked &&
  !!ch.base_url &&
  ch.auth_type === "noauth" &&
  (!ch.access_state || ch.access_state === "open");

export const buildFreeChannelImport = (ch: FreeChannel): Channel => {
  const models = Array.from(
    new Set(
      (ch.models || [])
        .map((m) => String(m.model_id || m.model_name || "").trim())
        .filter(Boolean),
    ),
  );
  return {
    channel_id: "",
    channel_type: "custom",
    provider_type: String(ch.provider_id || "").trim(),
    display_name: ch.display_name || ch.provider_id,
    base_url: normalizeBaseURL(ch.base_url),
    enabled: ch.auth_type === "noauth",
    health_status: "unknown",
    provider_specific_config: {
      auth_type: ch.auth_type,
      free_type: ch.free_type,
      monthly_tokens: ch.monthly_tokens || "",
      free_source: "token_market",
      description: ch.description || "",
      region: ch.region || "",
      tags: ch.tags || "",
    },
    models,
    api_key: "",
  };
};
