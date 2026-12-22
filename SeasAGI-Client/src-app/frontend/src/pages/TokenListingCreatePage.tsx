import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import {
  exportLocalAssets,
  getShadowPricing,
  listChannels,
  listMyAssets,
  platformRequest,
  syncAssetsToCloud,
  testChannelDirect,
  asPlatformRecord,
} from "../utils/commands";
import type { ModelPricing } from "../utils/types";
import { freeChannelImportKey } from "../utils/freeChannels";
import { MoneyInput, parseMoneyInput } from "../components/MoneyInput";
import { useTranslation } from "../i18n";

type Asset = {
  asset_id: string;
  token_fingerprint: string;
  label: string;
  provider_type: string;
  wire_protocol: string;
  base_url: string;
  models: string[];
  has_credential: boolean;
  auth_type?: string;
};

// Coding-plan assets (iteration 20) arrive as API keys, so the
// subscription kinds also match them on plan signals. These
// detectors drive both the kind filters and the guide triggers.
function assetHay(a: Asset): string {
  return `${a.provider_type || ""} ${a.label || ""}`.toLowerCase();
}

function assetTokens(a: Asset): Set<string> {
  return new Set(assetHay(a).split(/[^a-z0-9]+/).filter(Boolean));
}

function isGLMCodingPlanAsset(a: Asset): boolean {
  if (a.auth_type === "oauth") return false;
  const url = (a.base_url || "").toLowerCase();
  const tokens = assetTokens(a);
  return url.includes("/api/coding/paas") || (url.includes("/api/coding") && url.includes("z.ai")) || (tokens.has("glm") && tokens.has("coding"));
}

function isKimiCodeAsset(a: Asset): boolean {
  if (a.auth_type === "oauth") return false;
  const url = (a.base_url || "").toLowerCase();
  const tokens = assetTokens(a);
  return url.includes("api.kimi.com/coding") || url.includes("api.kimi.ai/coding") || (tokens.has("kimi") && tokens.has("code"));
}

function isMiniMaxTokenPlanAsset(a: Asset): boolean {
  if (a.auth_type === "oauth") return false;
  const tokens = assetTokens(a);
  return assetHay(a).includes("token plan") || (tokens.has("minimax") && tokens.has("plan"));
}

type ModelRow = {
  row_key: string;
  model_id: string;
  wire_protocol: string;
  input_price_per_1m: string;
  output_price_per_1m: string;
  weekly_quota_usd: string;
};

type SaleType = "subscription" | "fixed_price" | "discount";

type ImportStatus =
  | { kind: "idle" }
  | { kind: "success"; text: string }
  | { kind: "error"; text: string };

const PROTOCOLS = ["openai-chat", "openai-responses", "anthropic", "gemini"];

let modelRowSeq = 0;
const nextModelRowKey = () => `model-row-${++modelRowSeq}`;

export function TokenListingCreatePage({ onDone, onCancel }: { onDone?: () => void; onCancel?: () => void }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [searchParams] = useSearchParams();
  // PX-4 (用户旅程.12.20): arriving from a channel's share action carries
  // that channel's provider + base_url; the matching asset is preselected
  // here, or right after the import brings it in.
  const fromChannelKey = (() => {
    const provider = searchParams.get("provider") || "";
    const base = searchParams.get("base") || "";
    return provider && base ? freeChannelImportKey(provider, base) : "";
  })();

  const [assets, setAssets] = useState<Asset[]>([]);
  const [assetID, setAssetID] = useState("");
  const [saleType, setSaleType] = useState<SaleType>("subscription");
  const [tokenLabel, setTokenLabel] = useState("");
  const [price, setPrice] = useState("");
  const [discountRate, setDiscountRate] = useState("");
  const [capacity, setCapacity] = useState("1");
  const [quotaPerSlot, setQuotaPerSlot] = useState("");
  const [sellablePct, setSellablePct] = useState("100");
  // Total sellable quota pool for the subscription: each renewal deducts "units × quota per unit" from this pool,
  // so it must cover the expected number of renewal cycles; otherwise buyers are suspended for arrears once the pool is exhausted.
  const [totalQuota, setTotalQuota] = useState("");
  const [autoApprove, setAutoApprove] = useState(true);
  const [models, setModels] = useState<ModelRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [importing, setImporting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [importStatus, setImportStatus] = useState<ImportStatus>({ kind: "idle" });
  const [pricingMap, setPricingMap] = useState<Map<string, ModelPricing> | null>(null);
  // PX-6 (用户旅程.12.20): standalone asset check result, reset whenever
  // the selected asset changes so a stale pass never sticks to another asset.
  const [verifying, setVerifying] = useState(false);
  const [verifyResult, setVerifyResult] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => {
    setVerifyResult(null);
  }, [assetID]);
  // PX-9 (用户旅程.12.20): step 1 of the two-step check — the local
  // self-check. Runs entirely on this machine against the local
  // channel twin of the selected asset.
  const [localChecking, setLocalChecking] = useState(false);
  const [localResult, setLocalResult] = useState<{ state: "ok" | "fail" | "skipped"; text: string } | null>(null);
  useEffect(() => {
    setLocalResult(null);
  }, [assetID]);
  // Review 2026-12-21: an in-flight check resolves against the
  // asset it was started for; if the seller switched assets
  // meanwhile, the late result is discarded instead of landing
  // on (and unlocking) the wrong asset.
  const assetIDRef = useRef(assetID);
  useEffect(() => {
    assetIDRef.current = assetID;
  }, [assetID]);
  // PX-7: seller opt-in to automatic server re-verification.
  const [recheckOptIn, setRecheckOptIn] = useState(false);
  const currency = "USD";

  // PX-8 (用户旅程.12.20): sellers think in kinds of supply, not in a
  // flat asset list — a channel API key, a Claude Code / Codex /
  // enterprise subscription, or a local node connection. The kinds map
  // onto the existing asset taxonomy: API-key assets are delivered from
  // the server-side encrypted credential, subscription kinds are OAuth
  // assets delivered through the seller's own node (the credential
  // never leaves the seller's machine).
  const [supplyKind, setSupplyKind] = useState<
    "all" | "apikey" | "custom" | "claude" | "codex" | "gemini" | "copilot" | "antigravity" | "grok" |
    "kimi" | "qwen" | "iflow" | "glm" | "minimax" | "enterprise" | "node"
  >("all");

  const selected = useMemo(() => assets.find((a) => a.asset_id === assetID), [assets, assetID]);

  const assetMatchesKind = (a: Asset, kind: string): boolean => {
    const isOAuth = a.auth_type === "oauth";
    const hay = assetHay(a);
    const tokens = assetTokens(a);
    // Short keywords match whole tokens only ("team" must not hit
    // "steam"); longer names may also match as substrings.
    const hasWord = (w: string) => tokens.has(w) || (w.length >= 5 && hay.includes(w));
    switch (kind) {
      case "apikey":
        return !isOAuth;
      case "custom": {
        // Third-party custom endpoint + its key (iteration 8 /
        // PX-13). The official OpenAI/Anthropic channels share
        // these provider types, so exclude them by endpoint host.
        if (isOAuth) return false;
        if (a.provider_type !== "openai" && a.provider_type !== "anthropic" && a.provider_type !== "custom") return false;
        let host = "";
        try {
          host = new URL(a.base_url || "").hostname;
        } catch {
          host = "";
        }
        return host !== "api.openai.com" && host !== "api.anthropic.com";
      }
      case "node":
        return isOAuth;
      case "claude":
        return isOAuth && (hasWord("claude") || hasWord("anthropic"));
      case "codex":
        return isOAuth && (hasWord("codex") || hasWord("chatgpt"));
      case "gemini":
        return isOAuth && hasWord("gemini");
      case "copilot":
        return isOAuth && hasWord("copilot");
      case "antigravity":
        return isOAuth && hasWord("antigravity");
      case "grok":
        return isOAuth && (hasWord("grok") || hasWord("xai"));
      case "kimi":
        return (isOAuth && (hasWord("kimi") || hasWord("moonshot"))) || isKimiCodeAsset(a);
      case "qwen":
        return isOAuth && (hasWord("qwen") || hasWord("tongyi") || hasWord("alibaba"));
      case "iflow":
        return isOAuth && hasWord("iflow");
      case "glm":
        return (isOAuth && (hasWord("glm") || hasWord("zhipu") || hasWord("bigmodel"))) || isGLMCodingPlanAsset(a);
      case "minimax":
        return (isOAuth && hasWord("minimax")) || isMiniMaxTokenPlanAsset(a);
      case "enterprise":
        return isOAuth && (hasWord("enterprise") || hasWord("team") || hasWord("business"));
      default:
        return true;
    }
  };
  const visibleAssets = useMemo(
    () => assets.filter((a) => assetMatchesKind(a, supplyKind)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [assets, supplyKind],
  );
  // Keep the selection inside the visible set when the kind changes.
  useEffect(() => {
    if (supplyKind === "all") return;
    if (assetID && !visibleAssets.some((a) => a.asset_id === assetID)) {
      setAssetID(visibleAssets[0]?.asset_id || "");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [supplyKind, visibleAssets]);
  // OAuth/session assets carry no credential, so the platform instead verifies listing by "market node registered and online".
  const oauthRequiresNode = !!selected && (!selected.has_credential || selected.auth_type === "oauth");

  // PX-15 (review 2026-12-21): the loop warning and the local-proxy
  // guides apply to every subscription kind, not a subset — and
  // not to coding-plan key assets, which involve no local proxy.
  // The coding-plan guide in turn also triggers off a selected
  // plan asset, whatever kind chip is active.
  const SUBSCRIPTION_KINDS = ["claude", "codex", "gemini", "copilot", "antigravity", "grok", "kimi", "qwen", "iflow", "glm", "minimax", "enterprise", "node"];
  const planAssetSelected = !!selected && (isGLMCodingPlanAsset(selected) || isKimiCodeAsset(selected) || isMiniMaxTokenPlanAsset(selected));
  const showProxyInfo = !planAssetSelected && (SUBSCRIPTION_KINDS.includes(supplyKind) || selected?.auth_type === "oauth");
  const showCodingGuide = !showProxyInfo && (["apikey", "glm", "kimi", "minimax", "custom"].includes(supplyKind) || planAssetSelected);

  const refreshAssets = async () => {
    try {
      const list = await listMyAssets();
      const normalized = (list || []).map((a: any) => ({
        ...a,
        // Records that omit auth_type used to fall into the
        // channel-key bucket by default; infer it the same way
        // oauthRequiresNode does (no stored credential = OAuth).
        auth_type: a.auth_type || (a.has_credential ? "api_key" : "oauth"),
        models: Array.isArray(a.models) ? a.models : [],
      })) as Asset[];
      setAssets(normalized);
      if (normalized.length > 0 && !assetID) {
        const preferred = fromChannelKey
          ? normalized.find((a) => freeChannelImportKey(a.provider_type, a.base_url) === fromChannelKey)
          : undefined;
        setAssetID((preferred || normalized[0]).asset_id);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  useEffect(() => {
    void refreshAssets();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Load the official pricing table once so model rows can be prefilled.
  useEffect(() => {
    (async () => {
      try {
        const list = await getShadowPricing();
        const map = new Map<string, ModelPricing>();
        for (const p of list || []) {
          if (!p?.model) continue;
          map.set(p.model, p);
          map.set(p.model.toLowerCase(), p);
        }
        setPricingMap(map);
      } catch {
        // Prefill is a convenience; manual price entry still works.
      }
    })();
  }, []);

  // Sync the label and default model row after selecting an asset to reduce manual input.
  useEffect(() => {
    if (!selected) return;
    if (!tokenLabel.trim()) setTokenLabel(selected.label);
    if (models.length === 0 && selected.models.length > 0) {
      setModels(
        selected.models.map((m) => ({
          row_key: nextModelRowKey(),
          model_id: m,
          wire_protocol: selected.wire_protocol || "openai-chat",
          input_price_per_1m: "",
          output_price_per_1m: "",
          weekly_quota_usd: "",
        })),
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected]);

  // PX-2 (用户旅程.12.20, seller iteration 1): the server refuses a
  // listing whose models carry no price (R2-D6), but asset model rows
  // start blank, so sellers had to hand-type per-1M prices for every
  // model before the form would go through. Prefill blanks from the
  // official pricing table; anything the seller typed stays untouched.
  const prefilledRowsRef = useRef<Set<string>>(new Set());
  useEffect(() => {
    if (!pricingMap || models.length === 0) return;
    setModels((prev) => {
      let changed = false;
      const next = prev.map((m) => {
        // Once per row: a price the seller deliberately cleared
        // afterwards is an edit, not a blank to refill.
        if (prefilledRowsRef.current.has(m.row_key)) return m;
        const id = m.model_id.trim();
        const p = pricingMap.get(id) || pricingMap.get(id.toLowerCase());
        if (!p) return m;
        // Per-field: a half-filled row gets its missing side
        // completed instead of being skipped wholesale.
        const input = !m.input_price_per_1m && p.input_micro_per_1m && p.input_micro_per_1m > 0 ? String(p.input_micro_per_1m / 1_000_000) : m.input_price_per_1m;
        const output = !m.output_price_per_1m && p.output_micro_per_1m && p.output_micro_per_1m > 0 ? String(p.output_micro_per_1m / 1_000_000) : m.output_price_per_1m;
        if (input === m.input_price_per_1m && output === m.output_price_per_1m) return m;
        prefilledRowsRef.current.add(m.row_key);
        changed = true;
        return { ...m, input_price_per_1m: input, output_price_per_1m: output };
      });
      return changed ? next : prev;
    });
  }, [pricingMap, models]);

  const handleImport = async () => {
    setImporting(true);
    setImportStatus({ kind: "idle" });
    try {
      const localAssets = await exportLocalAssets();
      if (!localAssets || localAssets.length === 0) {
        throw new Error(t("tokenMarket.noAssets"));
      }
      const resp = await syncAssetsToCloud(localAssets);
      const synced = resp?.data?.synced ?? localAssets.length;
      await refreshAssets();
      setImportStatus({
        kind: "success",
        text: t("tokenMarket.assetImported", { count: synced }),
      });
    } catch (e) {
      setImportStatus({
        kind: "error",
        text: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setImporting(false);
    }
  };

  // PX-9 step 1: local self-check. The asset was imported from a
  // local channel; find that twin and test it directly, so a dead
  // key or a stopped local tool is caught on this machine before
  // anything is sent to the server. Assets without a local twin are
  // server-custodied — there is nothing local to test, and the
  // server check (step 2) is the one that applies.
  const handleLocalCheck = async () => {
    const a = selected;
    if (!a || localChecking) return;
    const forAsset = a.asset_id;
    const applyLocal = (r: { state: "ok" | "fail" | "skipped"; text: string }) => {
      if (assetIDRef.current === forAsset) setLocalResult(r);
    };
    setLocalChecking(true);
    setLocalResult(null);
    try {
      const chans = await listChannels();
      const key = freeChannelImportKey(a.provider_type, a.base_url);
      // Prefer an enabled twin, then the most recently listed
      // match: several local channels can share provider + URL
      // (an old disabled one and its replacement), and testing a
      // stale twin reports on the wrong channel.
      const twins = chans.filter(
        (ch) => ch.channel_type !== "platform" && freeChannelImportKey(ch.provider_type, ch.base_url) === key,
      );
      const twin = twins.filter((ch) => ch.enabled).pop() || twins.pop();
      if (!twin) {
        applyLocal({ state: "skipped", text: t("tokenMarket.sellerLocalCheckSkipped") });
        return;
      }
      const result = await testChannelDirect(twin.channel_id);
      if (result && result.success) {
        applyLocal({ state: "ok", text: t("tokenMarket.sellerLocalCheckOk") });
      } else {
        const detail = String((result && (result.error || result.message)) || "");
        applyLocal({ state: "fail", text: detail ? `${t("tokenMarket.sellerLocalCheckFailed")}: ${detail}` : t("tokenMarket.sellerLocalCheckFailed") });
      }
    } catch (e) {
      applyLocal({ state: "fail", text: `${t("tokenMarket.sellerLocalCheckFailed")}: ${e instanceof Error ? e.message : String(e)}` });
    } finally {
      setLocalChecking(false);
    }
  };

  // PX-6: run the same capability probe the server runs at listing
  // time, but now — before the seller fills in the whole form.
  const handleVerifyAsset = async () => {
    if (!assetID || verifying) return;
    const forAsset = assetID;
    const applyVerify = (r: { ok: boolean; text: string }) => {
      if (assetIDRef.current === forAsset) setVerifyResult(r);
    };
    setVerifying(true);
    setVerifyResult(null);
    try {
      const resp = await platformRequest("POST", `/user-assets/${forAsset}/verify`, {});
      const body = asPlatformRecord(resp.body);
      if (resp.status >= 200 && resp.status < 300) {
        applyVerify({ ok: true, text: t("tokenMarket.sellerVerifyOk") });
      } else {
        const detail = String(body.error || `HTTP ${resp.status}`);
        applyVerify({ ok: false, text: `${t("tokenMarket.sellerVerifyFailed")}: ${detail}` });
      }
    } catch (e) {
      applyVerify({ ok: false, text: `${t("tokenMarket.sellerVerifyFailed")}: ${e instanceof Error ? e.message : String(e)}` });
    } finally {
      setVerifying(false);
    }
  };

  const updateModel = (index: number, patch: Partial<ModelRow>) => {
    setModels((prev) => prev.map((m, i) => (i === index ? { ...m, ...patch } : m)));
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setLoading(true);
    setError(null);

    try {
      if (!selected) {
        throw new Error(t("tokenMarket.assetSelect"));
      }
      const body: Record<string, any> = {
        asset_id: selected.asset_id,
        token_label: tokenLabel || selected.label,
        token_fingerprint: selected.token_fingerprint,
        sale_type: saleType,
        currency,
        allow_server_recheck: recheckOptIn,
      };

      const quota = parseMoneyInput(quotaPerSlot, { min: 0.01, precision: 2 });
      const slots = parseMoneyInput(capacity, { min: 1, max: 100000, integer: true });
      const priceNum = parseMoneyInput(price, { min: 0.01, precision: 2 });
      if (saleType === "subscription") {
        if (priceNum === null) throw new Error(t("money.invalid"));
        if (slots === null) throw new Error(t("tokenMarket.capacity"));
        if (quota === null) throw new Error(t("tokenMarket.quotaPerSlot"));
        if (models.length === 0) throw new Error(t("tokenMarket.models"));
        body.price = priceNum;
        body.capacity = slots;
        body.quota_per_slot_usd = quota;
        // PX-14: the seller picks the sellable share (default 100%);
        // the server enforces slots x quota <= pool x sellable share.
        const sellable = parseMoneyInput(sellablePct, { min: 1, max: 100, integer: true });
        if (sellable === null) throw new Error(t("money.invalid"));
        body.owner_reserve_bps = Math.round((100 - sellable) * 100);
        // Total sellable quota pool: when left empty, defaults to 4 cycles (~one month) so auto-renewal doesn't drain it after the first period.
        const minPool = slots * quota;
        const poolNum = totalQuota.trim()
          ? parseMoneyInput(totalQuota, { min: 0.01, precision: 2 })
          : minPool * 4;
        if (poolNum === null || poolNum + 1e-9 < minPool) {
          throw new Error(t("tokenMarket.totalQuotaPoolHint"));
        }
        body.available_quota = poolNum;
        body.auto_approve = autoApprove;
        body.models = models.map((m) => ({
          model_id: m.model_id.trim(),
          wire_protocol: m.wire_protocol,
          input_price_per_1m: parseMoneyInput(m.input_price_per_1m, { min: 0, precision: 4 }) ?? 0,
          output_price_per_1m: parseMoneyInput(m.output_price_per_1m, { min: 0, precision: 4 }) ?? 0,
          weekly_quota_usd: parseMoneyInput(m.weekly_quota_usd, { min: 0, precision: 2 }) ?? quota,
          enabled: true,
        }));
      } else {
        if (priceNum === null) throw new Error(t("tokenMarket.price"));
        if (quota === null) throw new Error(t("tokenMarket.availableQuota"));
        body.price = priceNum;
        body.available_quota = quota;
        if (saleType === "discount") {
          const rate = parseMoneyInput(discountRate, { min: 0.01, max: 1, precision: 2 });
          if (rate === null) throw new Error(t("tokenMarket.discountRate"));
          body.discount_rate = rate;
        }
        if (models.length > 0) {
          body.models = models.map((m) => ({
            model_id: m.model_id.trim(),
            wire_protocol: m.wire_protocol,
            input_price_per_1m: parseMoneyInput(m.input_price_per_1m, { min: 0, precision: 4 }) ?? 0,
            output_price_per_1m: parseMoneyInput(m.output_price_per_1m, { min: 0, precision: 4 }) ?? 0,
            weekly_quota_usd: 0,
            enabled: true,
          }));
        }
      }

      const resp = await platformRequest("POST", "/token-market/listings", body);
      if (resp.status >= 400) {
        const respBody = asPlatformRecord(resp.body);
        const code = String(respBody.code || "");
        if (code === "listing_verification_failed") {
          throw new Error(t("tokenMarket.sellerVerifyFailedSubmit"));
        }
        if (code === "listing_node_verification_failed") {
          throw new Error(t("tokenMarket.sellerVerifyNodeFailedSubmit"));
        }
        throw new Error(String(respBody.error || `HTTP ${resp.status}`));
      }
      if (onDone) onDone();
      else navigate("/token-market/my-listings");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="page-container">
      <div className="page-header">
        <h1>{t("tokenMarket.createListing")}</h1>
        <p className="page-subtitle">{t("tokenMarket.createListingSubtitle")}</p>
      </div>

      <p className="form-hint" style={{ marginBottom: 12 }}>{t("tokenMarket.sellerStepsHint")}</p>
      {fromChannelKey && (!selected || freeChannelImportKey(selected.provider_type, selected.base_url) !== fromChannelKey) && (
        <p className="form-hint" style={{ marginBottom: 12 }}>{t("tokenMarket.sellerFromChannelHint")}</p>
      )}

      {assets.length === 0 && (
        <div className="section-card" style={{ marginBottom: 16 }}>
          <h3 style={{ marginTop: 0 }}>{t("tokenMarket.sellerNoAssetTitle")}</h3>
          <p className="form-hint">{t("tokenMarket.sellerNoAssetDesc")}</p>
          <div style={{ display: "flex", gap: 8, marginTop: 8 }}>
            <button type="button" className="btn btn-primary" onClick={handleImport} disabled={importing}>
              {importing ? t("common.submitting") : t("tokenMarket.importAssets")}
            </button>
            <button type="button" className="btn btn-secondary" onClick={() => navigate("/channels")}>
              {t("tokenMarket.sellerAddChannel")}
            </button>
          </div>
        </div>
      )}

      <form onSubmit={handleSubmit} className="form-container">
        <div className="form-group">
          <label className="form-label">{t("tokenMarket.sellerKindLabel")}</label>
          <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
            {(
              [
                ["all", "tokenMarket.sellerKindAll"],
                ["apikey", "tokenMarket.sellerKindAPIKey"],
                ["custom", "tokenMarket.sellerKindCustom"],
                ["claude", "tokenMarket.sellerKindClaude"],
                ["codex", "tokenMarket.sellerKindCodex"],
                ["gemini", "tokenMarket.sellerKindGemini"],
                ["copilot", "tokenMarket.sellerKindCopilot"],
                ["antigravity", "tokenMarket.sellerKindAntigravity"],
                ["grok", "tokenMarket.sellerKindGrok"],
                ["kimi", "tokenMarket.sellerKindKimi"],
                ["qwen", "tokenMarket.sellerKindQwen"],
                ["iflow", "tokenMarket.sellerKindIflow"],
                ["glm", "tokenMarket.sellerKindGLM"],
                ["minimax", "tokenMarket.sellerKindMiniMax"],
                ["enterprise", "tokenMarket.sellerKindEnterprise"],
                ["node", "tokenMarket.sellerKindNode"],
              ] as const
            ).map(([kind, labelKey]) => (
              <button
                key={kind}
                type="button"
                className={supplyKind === kind ? "btn btn-primary btn-sm" : "btn btn-secondary btn-sm"}
                onClick={() => setSupplyKind(kind)}
              >
                {t(labelKey)}
              </button>
            ))}
          </div>
          {supplyKind === "custom" && visibleAssets.length === 0 && (
            <p className="form-hint" style={{ marginTop: 6 }}>{t("tokenMarket.sellerKindEmptyCustom")}</p>
          )}
          {supplyKind !== "all" && supplyKind !== "apikey" && supplyKind !== "custom" && visibleAssets.length === 0 && (
            <p className="form-hint" style={{ marginTop: 6 }}>{t("tokenMarket.sellerKindEmptyOauth")}</p>
          )}
        </div>

        <div className="form-group">
          <label className="form-label">{t("tokenMarket.assetSelect")}</label>
          <div style={{ display: "flex", gap: 8 }}>
            <select
              className="form-input"
              value={assetID}
              onChange={(e) => setAssetID(e.target.value)}
              required
            >
              {visibleAssets.length === 0 && <option value="">{t("tokenMarket.noAssets")}</option>}
              {visibleAssets.map((a) => (
                <option key={a.asset_id} value={a.asset_id}>
                  {a.label} · {a.wire_protocol} · {a.base_url}
                </option>
              ))}
            </select>
            <button type="button" className="btn btn-secondary" onClick={handleImport} disabled={importing}>
              {importing ? t("common.submitting") : t("tokenMarket.importAssets")}
            </button>
          </div>
          {importStatus.kind !== "idle" && (
            <div
              className={importStatus.kind === "success" ? "form-success" : "form-error"}
              role={importStatus.kind === "success" ? "status" : "alert"}
              style={{ marginTop: 8 }}
            >
              {importStatus.text}
            </div>
          )}
          <div style={{ marginTop: 10, border: "1px solid var(--border)", borderRadius: 8, padding: 10 }}>
            <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
              <span>{t("tokenMarket.sellerCheckStep1")}</span>
              <button type="button" className="btn btn-secondary btn-sm" onClick={handleLocalCheck} disabled={!assetID || localChecking}>
                {localChecking ? t("common.submitting") : t("tokenMarket.sellerLocalCheckBtn")}
              </button>
              {localResult && (
                <span className={localResult.state === "fail" ? "form-error" : "form-success"} role="status">
                  {localResult.text}
                </span>
              )}
            </div>
            <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap", marginTop: 8 }}>
              <span>{t("tokenMarket.sellerCheckStep2")}</span>
              <button type="button" className="btn btn-secondary btn-sm" onClick={handleVerifyAsset} disabled={!assetID || verifying}>
                {verifying ? t("common.submitting") : t("tokenMarket.sellerVerifyBtn")}
              </button>
              {verifyResult && (
                <span className={verifyResult.ok ? "form-success" : "form-error"} role="status">
                  {verifyResult.text}
                </span>
              )}
            </div>
            {assetID && !(verifyResult?.ok && localResult && localResult.state !== "fail") && (
              <p className="form-hint" style={{ marginTop: 6 }}>{t("tokenMarket.sellerChecksGateHint")}</p>
            )}
          </div>
          {showProxyInfo && (
            <div style={{ marginTop: 10, padding: "10px 12px", border: "1px solid var(--danger, #c0392b)", borderRadius: 8 }}>
              <strong>{t("tokenMarket.sellerLoopWarnTitle")}</strong>
              <p style={{ margin: "6px 0" }}>{t("tokenMarket.sellerLoopWarnBody")}</p>
              <p style={{ margin: 0 }}>{t("tokenMarket.sellerLoopWarnRecommend")}</p>
            </div>
          )}
          {showProxyInfo && (
            <details style={{ marginTop: 10 }}>
              <summary>{t("tokenMarket.sellerCCGuideTitle")}</summary>
              <ol style={{ margin: "6px 0 6px 18px", padding: 0 }}>
                <li>{t("tokenMarket.sellerCCGuide1")}</li>
                <li>{t("tokenMarket.sellerCCGuide2")}</li>
                <li>{t("tokenMarket.sellerCCGuide3")}</li>
                <li>{t("tokenMarket.sellerCCGuide4")}</li>
              </ol>
              <p className="form-hint">{t("tokenMarket.sellerCCGuideCaution")}</p>
            </details>
          )}
          {showProxyInfo && (
            <details style={{ marginTop: 8 }}>
              <summary>{t("tokenMarket.sellerCPAGuideTitle")}</summary>
              <ol style={{ margin: "6px 0 6px 18px", padding: 0 }}>
                <li>{t("tokenMarket.sellerCPAGuide1")}</li>
                <li>{t("tokenMarket.sellerCPAGuide2")}</li>
                <li>{t("tokenMarket.sellerCPAGuide3")}</li>
                <li>{t("tokenMarket.sellerCPAGuide4")}</li>
              </ol>
              <p className="form-hint">{t("tokenMarket.sellerCCGuideCaution")}</p>
            </details>
          )}
          {showProxyInfo && (
            <details style={{ marginTop: 8 }}>
              <summary>{t("tokenMarket.sellerCRGuideTitle")}</summary>
              <ol style={{ margin: "6px 0 6px 18px", padding: 0 }}>
                <li>{t("tokenMarket.sellerCRGuide1")}</li>
                <li>{t("tokenMarket.sellerCRGuide2")}</li>
                <li>{t("tokenMarket.sellerCRGuide3")}</li>
              </ol>
              <p className="form-hint">{t("tokenMarket.sellerCCGuideCaution")}</p>
            </details>
          )}
          {showCodingGuide && (
            <details style={{ marginTop: 8 }}>
              <summary>{t("tokenMarket.sellerCodingGuideTitle")}</summary>
              <ol style={{ margin: "6px 0 6px 18px", padding: 0 }}>
                <li>{t("tokenMarket.sellerCodingGLM")}</li>
                <li>{t("tokenMarket.sellerCodingKimi")}</li>
                <li>{t("tokenMarket.sellerCodingMiniMax")}</li>
              </ol>
              <p className="form-hint">{t("tokenMarket.sellerCodingNote")}</p>
            </details>
          )}
          {oauthRequiresNode && (
            <div className="hint" role="status" style={{ marginTop: 8 }}>
              <div>{t("tokenMarket.oauthNodeRequired")}</div>
              <button
                type="button"
                className="btn btn-secondary"
                style={{ marginTop: 6 }}
                onClick={() => navigate("/settings")}
              >
                {t("tokenMarket.goToMarketNode")}
              </button>
            </div>
          )}
        </div>

        <div className="form-group">
          <label className="form-label">{t("tokenMarket.tokenLabel")}</label>
          <input
            className="form-input"
            value={tokenLabel}
            onChange={(e) => setTokenLabel(e.target.value)}
            placeholder={t("tokenMarket.tokenLabelPlaceholder")}
            required
          />
        </div>

        <div className="form-group">
          <label className="form-label">{t("tokenMarket.saleType")}</label>
          <select
            className="form-input"
            value={saleType}
            onChange={(e) => setSaleType(e.target.value as SaleType)}
          >
            <option value="subscription">{t("tokenMarket.saleTypeSubscription")}</option>
            <option value="fixed_price">{t("tokenMarket.fixedPrice")}</option>
            <option value="discount">{t("tokenMarket.discount")}</option>
          </select>
        </div>

        {saleType === "subscription" ? (
          <>
            <div className="form-group">
              <label className="form-label">{t("tokenMarket.weeklyPrice")} ({currency})</label>
              <MoneyInput
                value={price}
                onChange={setPrice}
                min={0.01}
                max={1000000}
                precision={2}
                placeholder="0.00"
                required
              />
            </div>
            <div style={{ display: "flex", gap: 12 }}>
              <div className="form-group" style={{ flex: 1 }}>
                <label className="form-label">{t("tokenMarket.capacity")}</label>
                <MoneyInput
                  value={capacity}
                  onChange={setCapacity}
                  min={1}
                  max={100000}
                  integer
                  required
                />
              </div>
              <div className="form-group" style={{ flex: 1 }}>
                <label className="form-label">{t("tokenMarket.quotaPerSlot")} ({currency})</label>
                <MoneyInput
                  value={quotaPerSlot}
                  onChange={setQuotaPerSlot}
                  min={0.01}
                  max={1000000}
                  precision={2}
                  required
                />
                <div style={{ display: "flex", gap: 6, marginTop: 6 }}>
                  {["5", "10", "25"].map((v) => (
                    <button key={v} type="button" className="btn btn-secondary btn-sm" onClick={() => setQuotaPerSlot(v)}>
                      ${v}
                    </button>
                  ))}
                </div>
              </div>
            </div>
            <div className="form-group">
              <label className="form-label">{t("tokenMarket.totalQuotaPool")} ({currency})</label>
              <MoneyInput
                value={totalQuota}
                onChange={setTotalQuota}
                min={0.01}
                max={10000000}
                precision={2}
              />
              <p className="form-hint">{t("tokenMarket.totalQuotaPoolHint")}</p>
            </div>
            <div className="form-group">
              <label className="form-label">{t("tokenMarket.sellerSellableLabel")}</label>
              <MoneyInput
                value={sellablePct}
                onChange={setSellablePct}
                min={1}
                max={100}
                integer
                required
              />
              <p className="form-hint">{t("tokenMarket.sellerSellableHint")}</p>
            </div>
            <div className="form-group">
              <label style={{ display: "flex", alignItems: "center", gap: 8 }}>
                <input
                  type="checkbox"
                  checked={autoApprove}
                  onChange={(e) => setAutoApprove(e.target.checked)}
                />
                {t("tokenMarket.autoApprove")}
              </label>
            </div>
          </>
        ) : (
          <>
            <div className="form-group">
              <label className="form-label">{t("tokenMarket.price")} ({currency})</label>
              <MoneyInput
                value={price}
                onChange={setPrice}
                min={0.01}
                max={1000000}
                precision={2}
                required
              />
            </div>
            {saleType === "discount" && (
              <div className="form-group">
                <label className="form-label">{t("tokenMarket.discountRate")} (0-1)</label>
                <MoneyInput
                  value={discountRate}
                  onChange={setDiscountRate}
                  min={0.01}
                  max={1}
                  precision={2}
                  required
                />
              </div>
            )}
            <div className="form-group">
              <label className="form-label">{t("tokenMarket.availableQuota")}</label>
              <MoneyInput
                value={quotaPerSlot}
                onChange={setQuotaPerSlot}
                min={0.01}
                max={1000000}
                precision={2}
                required
              />
              <div style={{ display: "flex", gap: 6, marginTop: 6 }}>
                {["5", "10", "25"].map((v) => (
                  <button key={v} type="button" className="btn btn-secondary btn-sm" onClick={() => setQuotaPerSlot(v)}>
                    ${v}
                  </button>
                ))}
              </div>
            </div>
          </>
        )}

        <div className="form-group">
          <label style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <input
              type="checkbox"
              checked={recheckOptIn}
              onChange={(e) => setRecheckOptIn(e.target.checked)}
            />
            {t("tokenMarket.sellerRecheckOptIn")}
          </label>
          <p className="form-hint">{t("tokenMarket.sellerRecheckOptInHint")}</p>
        </div>

        <div className="form-group">
          <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
            <label className="form-label">{t("tokenMarket.models")}</label>
            <button
              type="button"
              className="btn btn-secondary"
              onClick={() =>
                setModels((prev) => [
                  ...prev,
                  {
                    row_key: nextModelRowKey(),
                    model_id: "",
                    wire_protocol: selected?.wire_protocol || "openai-chat",
                    input_price_per_1m: "",
                    output_price_per_1m: "",
                    weekly_quota_usd: "",
                  },
                ])
              }
            >
              {t("tokenMarket.addModel")}
            </button>
          </div>
          <p className="form-hint">{t("tokenMarket.sellerModelPriceHint")}</p>
          {models.length === 0 && <p className="form-hint">{t("tokenMarket.noData")}</p>}
          {models.map((m, i) => (
            <div key={m.row_key} style={{ display: "flex", gap: 8, marginTop: 8, alignItems: "center" }}>
              <input
                className="form-input"
                style={{ flex: 2 }}
                value={m.model_id}
                onChange={(e) => updateModel(i, { model_id: e.target.value })}
                placeholder={t("tokenMarket.modelId")}
              />
              <select
                className="form-input"
                style={{ flex: 1 }}
                value={m.wire_protocol}
                onChange={(e) => updateModel(i, { wire_protocol: e.target.value })}
              >
                {PROTOCOLS.map((p) => (
                  <option key={p} value={p}>{p}</option>
                ))}
              </select>
              <div style={{ flex: 1 }}>
                <MoneyInput
                  value={m.input_price_per_1m}
                  onChange={(v) => updateModel(i, { input_price_per_1m: v })}
                  min={0}
                  max={1000000}
                  precision={4}
                  allowEmpty
                  placeholder={t("tokenMarket.inputPrice")}
                />
              </div>
              <div style={{ flex: 1 }}>
                <MoneyInput
                  value={m.output_price_per_1m}
                  onChange={(v) => updateModel(i, { output_price_per_1m: v })}
                  min={0}
                  max={1000000}
                  precision={4}
                  allowEmpty
                  placeholder={t("tokenMarket.outputPrice")}
                />
              </div>
              {saleType === "subscription" && (
                <div style={{ flex: 1 }}>
                  <MoneyInput
                    value={m.weekly_quota_usd}
                    onChange={(v) => updateModel(i, { weekly_quota_usd: v })}
                    min={0}
                    max={1000000}
                    precision={2}
                    allowEmpty
                    placeholder={t("tokenMarket.weeklyQuota")}
                  />
                </div>
              )}
              <button
                type="button"
                className="btn btn-secondary"
                onClick={() => setModels((prev) => prev.filter((_, idx) => idx !== i))}
              >
                {t("tokenMarket.remove")}
              </button>
            </div>
          ))}
        </div>

        {error && <div className="form-error">{error}</div>}

        <div className="form-actions">
          <button type="button" className="btn btn-secondary" onClick={() => (onCancel ? onCancel() : navigate("/token-market"))}>
            {t("common.cancel")}
          </button>
          <button
            type="submit"
            className="btn btn-primary"
            disabled={loading || !assetID || !(verifyResult?.ok && localResult && localResult.state !== "fail")}
          >
            {loading ? t("common.submitting") : t("tokenMarket.submitListing")}
          </button>
        </div>
      </form>
    </div>
  );
}
