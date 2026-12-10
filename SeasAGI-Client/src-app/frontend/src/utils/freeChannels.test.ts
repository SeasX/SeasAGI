import { describe, expect, it } from "vitest";
import { normalizeFreeChannels, quotaNumber, summarizeFreeQuota, type FreeChannel } from "./freeChannels";

const raw = (over: Record<string, unknown>): Record<string, unknown> => ({
  provider_id: "p1",
  display_name: "Provider 1",
  base_url: "https://api.example.com/",
  free_type: "keyless",
  ...over,
});

describe("normalizeFreeChannels", () => {
  it("drops entries without a provider_id and unlocked entries without a base_url", () => {
    const out = normalizeFreeChannels([
      raw({ provider_id: "" }),
      raw({ base_url: "" }),
      raw({ provider_id: "ok" }),
    ]);
    expect(out).toHaveLength(1);
    expect(out[0].provider_id).toBe("ok");
  });

  it("keeps locked entries even when base_url is withheld", () => {
    const out = normalizeFreeChannels([raw({ provider_id: "locked", base_url: "", locked: true })]);
    expect(out).toHaveLength(1);
    expect(out[0].access_state).toBe("login_required");
    expect(out[0].base_url).toBe("");
  });

  it("dedupes by provider_id and normalized base_url", () => {
    const out = normalizeFreeChannels([
      raw({ base_url: "https://a.example.com/" }),
      raw({ base_url: "https://A.example.com" }),
    ]);
    expect(out).toHaveLength(1);
  });

  it("trims trailing slashes and fills quota defaults", () => {
    const out = normalizeFreeChannels([
      raw({ base_url: "https://api.example.com///", quota_limit: "10", quota_remaining: "3" }),
    ]);
    expect(out[0].base_url).toBe("https://api.example.com");
    expect(out[0].quota_limit).toBe(10);
    expect(out[0].quota_remaining).toBe(3);
    expect(out[0].quota_used).toBe(0);
    expect(out[0].quota_reset_at).toBe("");
  });

  it("returns an empty array for non-array input", () => {
    expect(normalizeFreeChannels(null)).toEqual([]);
    expect(normalizeFreeChannels({})).toEqual([]);
  });
});

describe("quotaNumber", () => {
  it("clamps invalid, negative and fractional values to 0 or floor", () => {
    expect(quotaNumber("12")).toBe(12);
    expect(quotaNumber(4.9)).toBe(4);
    expect(quotaNumber(-3)).toBe(0);
    expect(quotaNumber("abc")).toBe(0);
    expect(quotaNumber(undefined)).toBe(0);
  });
});

describe("summarizeFreeQuota", () => {
  const ch = (over: Partial<FreeChannel> = {}): FreeChannel =>
    ({ provider_id: "p", quota_limit: 0, quota_remaining: 0, ...over } as FreeChannel);

  it("aggregates channel quotas and picks the earliest reset", () => {
    const summary = summarizeFreeQuota([
      ch({ quota_limit: 10, quota_remaining: 4, quota_reset_at: "2026-12-10T16:00:00Z" }),
      ch({ quota_limit: 20, quota_remaining: 20, quota_reset_at: "2026-12-09T16:00:00Z" }),
    ]);
    expect(summary).toEqual({
      limit: 30,
      remaining: 24,
      used: 6,
      resetAt: "2026-12-09T16:00:00Z",
      channels: 2,
    });
  });

  it("ignores unlimited channels (limit 0)", () => {
    const summary = summarizeFreeQuota([
      ch({ quota_limit: 0, quota_remaining: 0 }),
      ch({ quota_limit: 5, quota_remaining: 5 }),
    ]);
    expect(summary.channels).toBe(1);
    expect(summary.limit).toBe(5);
  });

  it("caps remaining at the limit to tolerate bad server data", () => {
    const summary = summarizeFreeQuota([ch({ quota_limit: 5, quota_remaining: 99 })]);
    expect(summary.remaining).toBe(5);
    expect(summary.used).toBe(0);
  });

  it("returns an empty summary when there is no quota channel", () => {
    expect(summarizeFreeQuota([])).toEqual({ limit: 0, remaining: 0, used: 0, resetAt: "", channels: 0 });
  });
});
