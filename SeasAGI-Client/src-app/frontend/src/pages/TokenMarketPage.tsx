import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import {
  platformRequest,
  listChannels,
  saveCustomChannel,
  describePlatformError,
  getPlatformArray,
  getPlatformData,
  trackFunnelEvent,
  getFreeChannelRewards,
  redeemInviteCode,
  trackSponsorEvent,
} from "../utils/commands";
import type { FreeChannelRewards } from "../utils/commands";
import { BrowserOpenURL } from "../../wailsjs/runtime/runtime";
import type { Channel } from "../utils/types";
import type { FreeChannel, FreeFilterTab } from "../utils/freeChannels";
import { useTranslation } from "../i18n";
import { useMarketStore } from "../stores/marketStore";
import { useAppStore } from "../stores/appStore";
import { useFreeChannels } from "../hooks/useFreeChannels";

type MarketViewMode = "card" | "list";

const normalizeBaseURL = (v: unknown): string => String(v || "").trim().replace(/\/+$/, "");

export function TokenMarketPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const marketListings = useMarketStore((s) => s.marketListings);
  const setMarketListings = useMarketStore((s) => s.setMarketListings);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [page, setPage] = useState(1);
  const [totalPages, setTotalPages] = useState(1);
  const [total, setTotal] = useState(0);
  const [loadingMore, setLoadingMore] = useState(false);
  // Free channels come from the shared session (marketStore) so Home/Playground reuse the same snapshot.
  const {
    freeChannels,
    freeLoading,
    freeError,
    freeLoggedIn,
    reload: loadFreeChannels,
  } = useFreeChannels({ trackView: true });
  const [freeFilterTab, setFreeFilterTab] = useState<FreeFilterTab>("all");
  // Invite/streak rewards (P2-1): extra free allowance earned without ads.
  const [rewards, setRewards] = useState<FreeChannelRewards | null>(null);
  const [inviteInput, setInviteInput] = useState("");
  const [redeemState, setRedeemState] = useState<{ ok: boolean; text: string } | null>(null);
  const [redeeming, setRedeeming] = useState(false);
  const channels = useAppStore((s) => s.channels);
  const [viewMode, setViewMode] = useState<MarketViewMode>("card");
  const setChannels = useAppStore((s) => s.setChannels);
  const isLoggedIn = useAppStore((s) => s.auth.is_logged_in);
  // Free channel import status
  const [importingId, setImportingId] = useState<string | null>(null);
  const [importMsg, setImportMsg] = useState<{ ok: boolean; text: string } | null>(null);
  // P11: search/filter/sort
  const [search, setSearch] = useState("");
  const [minPrice, setMinPrice] = useState("");
  const [maxPrice, setMaxPrice] = useState("");
  const [saleType, setSaleType] = useState("");
  const [protocolFilter, setProtocolFilter] = useState("");
  const [modelFilter, setModelFilter] = useState("");
  const [onlyCapacity, setOnlyCapacity] = useState(false);
  const [sortBy, setSortBy] = useState("newest");
  const [filterKey, setFilterKey] = useState(0);
  // My market balance (shown after login; null means unavailable/not logged in)
  const [myBalance, setMyBalance] = useState<number | null>(null);
  // Compliance and fee notice (P3-4): delivered by the platform; show the default compliance hint when unset
  const [marketNotice, setMarketNotice] = useState<{ text: string; feeRate: number } | null>(null);

  const fetchNotice = async () => {
    try {
      const resp = await platformRequest("GET", "/token-market/notice");
      if (resp.status >= 400) return;
      const data = getPlatformData<Record<string, any>>(resp.body);
      if (!data) return;
      setMarketNotice({
        text: String(data.compliance_notice || ""),
        feeRate: typeof data.relay_fee_rate === "number" ? data.relay_fee_rate : 0.05,
      });
    } catch {
      // Fail silently: an unavailable notice does not affect market browsing
    }
  };

  const fetchAccount = async () => {
    if (!isLoggedIn) {
      setMyBalance(null);
      return;
    }
    try {
      const resp = await platformRequest("GET", "/token-market/account");
      if (resp.status >= 400) return;
      const data = getPlatformData<{ balance?: number }>(resp.body);
      if (typeof data?.balance === "number") setMyBalance(data.balance);
    } catch {
      // Fail silently: a failed balance display does not affect market browsing
    }
  };

  // Request sequence number: only the last initiated request may write state; stale responses are discarded (race protection).
  const requestSeq = useRef(0);
  // Sponsored cards report one impression per channel per page view, never per re-render.
  const sponsorSeen = useRef<Set<string>>(new Set());

  const fetchListings = async (pageNum: number, append: boolean) => {
    const reqId = ++requestSeq.current;
    if (append) {
      setLoadingMore(true);
    } else {
      setLoading(true);
      setLoadingMore(false);
    }
    setError(null);
    try {
      const params = new URLSearchParams();
      params.set("page", String(pageNum));
      params.set("page_size", "20");
      if (search) params.set("search", search);
      if (minPrice) params.set("min_price", minPrice);
      if (maxPrice) params.set("max_price", maxPrice);
      if (saleType) params.set("sale_type", saleType);
      if (protocolFilter) params.set("wire_protocol", protocolFilter);
      if (modelFilter.trim()) params.set("model", modelFilter.trim());
      if (onlyCapacity) params.set("has_capacity", "1");
      params.set("sort", sortBy);
      const resp = await platformRequest("GET", `/token-market/listings?${params}`);
      // Discard stale responses (filter changed / a newer request was sent) to avoid old data overwriting new results.
      if (reqId !== requestSeq.current) return;
      if (resp.status >= 400) throw new Error(describePlatformError(resp));
      const body = resp.body as Record<string, any>;
      const newItems = getPlatformArray(body);
      setTotal(typeof body.total === "number" ? body.total : 0);
      setTotalPages(typeof body.total_pages === "number" ? body.total_pages : 1);
      // Functional update to avoid losing pages or duplicating when appending to a stale list from a closure.
      setMarketListings((prev) => (append ? [...prev, ...newItems] : newItems));
      // Advance the page number only after a successful request; keep the original page on failure so retry works.
      setPage(pageNum);
    } catch (err) {
      if (reqId !== requestSeq.current) return;
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (reqId === requestSeq.current) {
        setLoading(false);
        setLoadingMore(false);
      }
    }
  };

  useEffect(() => {
    // Guests may browse the free channel section, but market listings and balances require sign-in.
    if (isLoggedIn) {
      fetchListings(1, false);
      fetchAccount();
      fetchNotice();
      // Sync local channels to mark "imported" and allow model updates on re-import.
      listChannels().then((list) => setChannels(list)).catch(() => undefined);
      // Invite/streak bonus summary; a missing enterprise endpoint simply hides the card.
      getFreeChannelRewards()
        .then((data) => setRewards(data.error ? null : data))
        .catch(() => setRewards(null));
    } else {
      setLoading(false);
      setRewards(null);
    }
    // The shared hook loads on mount and on sign-in flips; a new listing filter forces a refresh.
    if (filterKey > 0) void loadFreeChannels(true);
  }, [filterKey, isLoggedIn]);

  // Report one impression per sponsored channel per page view (P2-2).
  useEffect(() => {
    for (const ch of freeChannels) {
      if (!ch.sponsor_name || sponsorSeen.current.has(ch.provider_id)) continue;
      sponsorSeen.current.add(ch.provider_id);
      void trackSponsorEvent(ch.provider_id, "impression");
    }
  }, [freeChannels]);

  const handleSponsorClick = (ch: FreeChannel) => {
    if (!ch.sponsor_url) return;
    void trackSponsorEvent(ch.provider_id, "click");
    BrowserOpenURL(ch.sponsor_url);
  };

  const handleSearch = () => {
    setPage(1);
    setFilterKey((k) => k + 1);
  };

  const handleLoadMore = () => {
    if (loadingMore || loading || page >= totalPages) return;
    // Page number advances after fetchListings succeeds, avoiding a page offset after failures.
    fetchListings(page + 1, true);
  };

  const marketStats = useMemo(() => {
    const activeCount = marketListings.filter((item) => item.status === "active").length;
    const fixedCount = marketListings.filter((item) => item.sale_type === "fixed_price").length;
    const avgPrice =
      marketListings.length > 0
        ? marketListings.reduce((sum, item) => sum + (item.sale_type === "fixed_price" ? item.price : 0), 0) /
          Math.max(fixedCount, 1)
        : 0;
    return { activeCount, fixedCount, avgPrice };
  }, [marketListings]);

  const filteredFreeChannels = useMemo(() => {
    if (freeFilterTab === "all") return freeChannels;
    return freeChannels.filter((ch) => ch.free_type === freeFilterTab);
  }, [freeChannels, freeFilterTab]);

  const freeStats = useMemo(() => {
    const keyless = freeChannels.filter((ch) => ch.free_type === "keyless").length;
    const recurring = freeChannels.filter((ch) => ch.free_type === "recurring-monthly").length;
    const oneTime = freeChannels.filter((ch) => ch.free_type === "one-time-initial").length;
    // The same model may appear in multiple channels; dedupe by model_id before counting "free models".
    const uniqueModels = new Set<string>();
    for (const ch of freeChannels) {
      for (const m of ch.models) uniqueModels.add(m.model_id);
    }
    return { keyless, recurring, oneTime, totalModels: uniqueModels.size };
  }, [freeChannels]);

  // Imported marker: compare against local channels by provider_type + normalized base_url.
  const importedKeys = useMemo(() => {
    const keys = new Set<string>();
    for (const c of channels) {
      if (c.channel_type === "platform") continue;
      keys.add(`${String(c.provider_type || "").toLowerCase()}|${normalizeBaseURL(c.base_url).toLowerCase()}`);
    }
    return keys;
  }, [channels]);

  const isImported = (ch: FreeChannel) =>
    !!ch.base_url && importedKeys.has(`${ch.provider_id.toLowerCase()}|${ch.base_url.toLowerCase()}`);

  // Server-decided access label; locked entries never expose a usable base_url.
  const lockedLabel = (ch: FreeChannel): string => {
    switch (ch.access_state) {
      case "upgrade_required":
        return t("tokenMarket.freeLockUpgrade");
      case "not_started":
        return t("tokenMarket.freeLockNotStarted");
      case "ended":
        return t("tokenMarket.freeLockEnded");
      case "exhausted":
        return t("tokenMarket.freeLockExhausted");
      case "region_blocked":
        return t("tokenMarket.freeLockRegion");
      default:
        return t("tokenMarket.freeLockLogin");
    }
  };

  const handleLockedClick = (ch: FreeChannel) => {
    const upgrade = ch.access_state === "upgrade_required" || ch.access_state === "exhausted";
    void trackFunnelEvent(upgrade ? "upgrade_click" : "register_click", ch.id || 0, "token_market");
    navigate(upgrade ? "/subscription" : "/auth");
  };

  const refreshRewards = () => {
    getFreeChannelRewards()
      .then((data) => setRewards(data.error ? null : data))
      .catch(() => undefined);
  };

  const handleCopyInvite = async () => {
    const code = rewards?.invite_code;
    if (!code) return;
    try {
      await navigator.clipboard.writeText(code);
      setRedeemState({ ok: true, text: t("tokenMarket.inviteCopied") });
    } catch {
      setRedeemState({ ok: false, text: t("tokenMarket.inviteCopyFailed") });
    }
  };

  const handleRedeemInvite = async () => {
    const code = inviteInput.trim();
    if (!code || redeeming) return;
    setRedeeming(true);
    setRedeemState(null);
    try {
      const res = await redeemInviteCode(code);
      if (res?.error) {
        setRedeemState({ ok: false, text: String(res.error) });
        return;
      }
      const amount = Number(res?.invitee_bonus || 0);
      setRedeemState({ ok: true, text: t("tokenMarket.inviteRedeemed", { amount }) });
      setInviteInput("");
      // The extra allowance is part of each channel's quota_limit, so both views must refetch.
      void loadFreeChannels(true);
      refreshRewards();
    } catch (err) {
      setRedeemState({ ok: false, text: err instanceof Error ? err.message : String(err) });
    } finally {
      setRedeeming(false);
    }
  };

  // Free channel import: create a local custom channel; noauth channels are enabled on import,
  // channels requiring credentials stay disabled until the user adds a Key in Channel Management,
  // Duplicate imports don't create a new channel: the backend reuses by provider_type + base_url and merges models.
  const handleImportFreeChannel = async (ch: FreeChannel) => {
    if (importingId) return;
    setImportMsg(null);
    // Never import a locked entry: the server intentionally withholds its base_url.
    if (ch.locked || !ch.base_url) {
      setImportMsg({ ok: false, text: lockedLabel(ch) });
      return;
    }
    setImportingId(ch.provider_id);
    try {
      const current = await listChannels();
      setChannels(current);
      const providerId = String(ch.provider_id || "").trim();
      const baseUrl = normalizeBaseURL(ch.base_url);
      if (!providerId || !baseUrl) {
        setImportMsg({ ok: false, text: t("tokenMarket.importFailed") + ": invalid provider_id or base_url" });
        return;
      }
      const models = Array.from(
        new Set(
          (ch.models || [])
            .map((m) => String(m.model_id || m.model_name || "").trim())
            .filter(Boolean),
        ),
      );
      const already = current.some(
        (c) =>
          c.channel_type !== "platform" &&
          String(c.provider_type || "").toLowerCase() === providerId.toLowerCase() &&
          normalizeBaseURL(c.base_url).toLowerCase() === baseUrl.toLowerCase(),
      );
      const channel: Channel = {
        channel_id: "",
        channel_type: "custom",
        provider_type: providerId,
        display_name: ch.display_name || providerId,
        base_url: baseUrl,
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
      await saveCustomChannel(channel);
      const refreshed = await listChannels();
      setChannels(refreshed);
      setImportMsg({
        ok: true,
        text: already
          ? t("tokenMarket.importUpdated", { name: ch.display_name })
          : ch.auth_type === "noauth"
            ? t("tokenMarket.importSuccess", { name: ch.display_name })
            : t("tokenMarket.importNeedKey", { name: ch.display_name }),
      });
    } catch (e) {
      setImportMsg({
        ok: false,
        text: `${t("tokenMarket.importFailed")}: ${e instanceof Error ? e.message : String(e)}`,
      });
    } finally {
      setImportingId(null);
    }
  };

  return (
    <div className="page-container token-market-page">
      <div className="page-header token-market-header">
        <div>
          <h1>{t("nav.tokenMarket")}</h1>
          <p className="page-subtitle">{t("tokenMarket.subtitle")}</p>
        </div>
        <div className="page-header-actions token-market-header-actions">
          <button className="btn btn-primary" onClick={() => navigate("/token-market/create")}>
            {t("tokenMarket.createListing")}
          </button>
          <button className="btn btn-secondary" onClick={() => navigate("/token-market/my-listings")}>
            {t("tokenMarket.myListings")}
          </button>
          <button className="btn btn-secondary" onClick={() => navigate("/token-market/my-subscriptions")}>
            {t("tokenMarket.mySubscriptions")}
          </button>
          <button className="btn btn-secondary" onClick={() => navigate("/token-market/provider-earnings")}>
            {t("tokenMarket.providerEarnings")}
          </button>
        </div>
      </div>

      {marketNotice && (
        <div className="token-market-section" style={{ padding: "12px 16px", marginBottom: "16px" }}>
          <strong>{t("tokenMarket.noticeTitle")}</strong>
          <p style={{ margin: "6px 0" }}>
            {marketNotice.text || t("tokenMarket.noticeComplianceFallback")}
          </p>
          <p className="hint" style={{ margin: 0 }}>
            {t("tokenMarket.noticeFee", { rate: (marketNotice.feeRate * 100).toFixed(0) })}
          </p>
        </div>
      )}

      <div className="token-market-hero">
        <div className="token-market-hero-main">
          <span className="token-market-kicker">{t("tokenMarket.marketplace")}</span>
          <h2>{t("tokenMarket.marketTitle")}</h2>
          <p>{t("tokenMarket.marketDescription")}</p>
        </div>
        <div className="token-market-stats">
          {myBalance !== null && (
            <div className="token-market-stat-card token-market-balance-card">
              <span className="token-market-stat-label">{t("tokenMarket.myBalance")}</span>
              <strong>${myBalance.toFixed(2)}</strong>
            </div>
          )}
          <div className="token-market-stat-card">
            <span className="token-market-stat-label">{t("tokenMarket.marketActive")}</span>
            <strong>{marketStats.activeCount}</strong>
          </div>
          <div className="token-market-stat-card">
            <span className="token-market-stat-label">{t("tokenMarket.marketFixedPrice")}</span>
            <strong>{marketStats.fixedCount}</strong>
          </div>
          <div className="token-market-stat-card">
            <span className="token-market-stat-label">{t("tokenMarket.marketAvgPrice")}</span>
            <strong>{marketStats.avgPrice > 0 ? marketStats.avgPrice.toFixed(2) : "-"}</strong>
          </div>
        </div>
      </div>

      <div className="token-market-section token-market-free-section">
        <div className="token-market-section-header">
          <div>
            <h2>{t("tokenMarket.freeChannels")}</h2>
            <p>{t("tokenMarket.freeChannelsHint")}</p>
          </div>
          {freeChannels.length > 0 && (
            <div className="token-market-free-stats">
              <span className="free-stat-badge free-stat-keyless">{t("tokenMarket.keyless")}: {freeStats.keyless}</span>
              <span className="free-stat-badge free-stat-recurring">{t("tokenMarket.recurringMonthly")}: {freeStats.recurring}</span>
              <span className="free-stat-badge free-stat-onetime">{t("tokenMarket.oneTimeInitial")}: {freeStats.oneTime}</span>
              <span className="free-stat-badge free-stat-models">{t("tokenMarket.freeModels")}: {freeStats.totalModels}</span>
            </div>
          )}
        </div>
        {freeChannels.length > 0 && (
          <div className="token-market-free-tabs">
            {(["all", "keyless", "recurring-monthly", "one-time-initial"] as FreeFilterTab[]).map((tab) => (
              <button
                key={tab}
                className={`free-tab ${freeFilterTab === tab ? "active" : ""}`}
                onClick={() => setFreeFilterTab(tab)}
              >
                {tab === "all" ? t("tokenMarket.all") : tab === "keyless" ? t("tokenMarket.keyless") : tab === "recurring-monthly" ? t("tokenMarket.recurringMonthly") : t("tokenMarket.oneTimeInitial")}
              </button>
            ))}
          </div>
        )}
        {importMsg && (
          <div className={importMsg.ok ? "form-success" : "form-error"}>{importMsg.text}</div>
        )}
        {freeLoading ? (
          <div className="loading-state">{t("common.loading")}</div>
        ) : freeError ? (
          <div className="form-error">
            {t("tokenMarket.importFailed")}: {freeError}{" "}
            <button className="btn btn-sm btn-outline" onClick={() => loadFreeChannels(true)}>
              {t("tokenMarket.freeRetry")}
            </button>
          </div>
        ) : freeChannels.length === 0 ? (
          <div className="empty-state">{freeLoggedIn ? t("tokenMarket.freeEmpty") : t("tokenMarket.freeLoginRequired")}</div>
        ) : filteredFreeChannels.length === 0 ? (
          <div className="empty-state">{t("tokenMarket.freeEmpty")}</div>
        ) : (
          <>
            {!freeLoggedIn && (
              <div className="token-market-free-guest">{t("tokenMarket.freeGuestBanner")}</div>
            )}
            {freeLoggedIn && rewards && (
              <div className="token-market-rewards">
                <div className="token-market-rewards-head">
                  <strong>{t("tokenMarket.inviteTitle")}</strong>
                  <span className="token-market-rewards-code">
                    <code>{rewards.invite_code}</code>
                    <button className="btn btn-sm btn-outline" onClick={handleCopyInvite}>
                      {t("common.copy")}
                    </button>
                  </span>
                </div>
                <div className="token-market-rewards-meta">
                  <span>{t("tokenMarket.inviteInvited", { count: rewards.invited ?? 0 })}</span>
                  <span>{t("tokenMarket.inviteBonus", { amount: rewards.bonus ?? 0 })}</span>
                  <span>{t("tokenMarket.inviteStreak", { days: rewards.streak_days ?? 0 })}</span>
                </div>
                <div className="token-market-rewards-redeem">
                  <input
                    value={inviteInput}
                    onChange={(e) => setInviteInput(e.target.value)}
                    placeholder={t("tokenMarket.invitePlaceholder")}
                    maxLength={32}
                  />
                  <button
                    className="btn btn-sm"
                    onClick={handleRedeemInvite}
                    disabled={redeeming || !inviteInput.trim()}
                  >
                    {redeeming ? t("common.loading") : t("tokenMarket.inviteRedeem")}
                  </button>
                </div>
                {redeemState && (
                  <div className={redeemState.ok ? "token-market-rewards-ok" : "form-error"}>
                    {redeemState.text}
                  </div>
                )}
              </div>
            )}
            <div className="token-market-free-grid">
            {filteredFreeChannels.map((ch) => {
              const imported = isImported(ch);
              const locked = !!ch.locked;
              return (
                <div
                  key={`${ch.provider_id}|${ch.base_url}`}
                  className={`token-market-free-card${locked ? " free-card-locked" : ""}`}
                >
                  <div className="token-market-free-card-top">
                    <div>
                      <div className="token-market-free-title">
                        {ch.display_name}
                        {locked && (
                          <span className="status-badge badge-yellow" style={{ marginLeft: 8 }}>
                            {lockedLabel(ch)}
                          </span>
                        )}
                        {imported && <span className="status-badge badge-green" style={{ marginLeft: 8 }}>{t("tokenMarket.freeChannelImported")}</span>}
                      </div>
                      <div className="token-market-free-url">
                        {locked ? (ch.access_note || t("tokenMarket.freeLockedHint")) : ch.base_url}
                      </div>
                    </div>
                    <span className={`status-badge auth-${ch.auth_type === "api_key" ? "apikey" : ch.auth_type === "none" ? "noauth" : ch.auth_type === "web-cookie" ? "webcookie" : ch.auth_type}`}>
                      {ch.auth_type === "noauth" || ch.auth_type === "none"
                        ? t("tokenMarket.authNoauth")
                        : ch.auth_type === "oauth"
                          ? t("tokenMarket.authOauth")
                          : ch.auth_type === "apikey" || ch.auth_type === "api_key"
                            ? t("tokenMarket.authApikey")
                            : t("tokenMarket.authWebCookie")}
                    </span>
                  </div>
                  <div className="token-market-free-meta">
                    <span>{t("tokenMarket.freeType")}: {ch.free_type === "keyless" ? t("tokenMarket.keyless") : ch.free_type === "recurring-monthly" ? t("tokenMarket.recurringMonthly") : ch.free_type === "one-time-initial" ? t("tokenMarket.oneTimeInitial") : ch.free_type}</span>
                    {ch.region && <span>{ch.region === "china" ? t("tokenMarket.regionChina") : t("tokenMarket.regionOverseas")}</span>}
                    {ch.monthly_tokens && <span>{t("tokenMarket.monthlyTokens")}: {ch.monthly_tokens}</span>}
                  </div>
                  {ch.sponsor_name && (
                    <div className="token-market-sponsor">
                      <span className="token-market-sponsor-label">{t("tokenMarket.sponsorLabel")}</span>
                      {ch.sponsor_url ? (
                        <button type="button" className="token-market-sponsor-link" onClick={() => handleSponsorClick(ch)}>
                          {ch.sponsor_name}
                        </button>
                      ) : (
                        <span>{ch.sponsor_name}</span>
                      )}
                    </div>
                  )}
                  {ch.models.length > 0 && (
                    <div className="token-market-tags">
                      {ch.models.map((model) => (
                        <span key={model.model_id} className="token-market-tag" title={model.model_id}>{model.model_name || model.model_id}</span>
                      ))}
                    </div>
                  )}
                  {ch.description && <p className="token-market-free-desc">{ch.description}</p>}
                  {ch.region_notice && (
                    <div className="token-market-free-window">{ch.region_notice}</div>
                  )}
                  {ch.open_until && (
                    <div className="token-market-free-window">
                      {t("tokenMarket.freeOpenUntil")}: {ch.open_until.slice(0, 10)}
                    </div>
                  )}
                  {(ch.quota_limit || 0) > 0 && (
                    <div className="token-market-free-quota">
                      <div className="free-quota-bar" aria-hidden="true">
                        <span
                          style={{
                            width: `${Math.max(
                              0,
                              Math.min(
                                100,
                                ((ch.quota_remaining ?? ch.quota_limit ?? 0) / (ch.quota_limit || 1)) * 100,
                              ),
                            )}%`,
                          }}
                        />
                      </div>
                      <div className="free-quota-text">
                        <span>
                          {t("tokenMarket.freeQuotaRemaining", {
                            remaining: ch.quota_remaining ?? ch.quota_limit ?? 0,
                            limit: ch.quota_limit ?? 0,
                          })}
                        </span>
                        {!!ch.quota_bonus && (
                          <span>{t("tokenMarket.freeQuotaBonus", { bonus: ch.quota_bonus })}</span>
                        )}
                        {ch.quota_reset_at && (
                          <span>
                            {t("tokenMarket.freeQuotaReset", {
                              time: ch.quota_reset_at.slice(0, 16).replace("T", " "),
                            })}
                          </span>
                        )}
                      </div>
                    </div>
                  )}
                  <div className="action-bar" style={{ gap: 8 }}>
                    {locked ? (
                      <button className="btn btn-sm btn-outline free-import-btn" onClick={() => handleLockedClick(ch)}>
                        {lockedLabel(ch)}
                      </button>
                    ) : (
                      <>
                        <button
                          className="btn btn-sm btn-outline free-import-btn"
                          onClick={() => handleImportFreeChannel(ch)}
                          disabled={importingId === ch.provider_id}
                        >
                          {importingId === ch.provider_id
                            ? t("tokenMarket.importing")
                            : imported
                              ? t("tokenMarket.importUpdated", { name: ch.display_name })
                              : t("tokenMarket.importAsChannel")}
                        </button>
                        {imported && (
                          <button className="btn btn-sm btn-ghost" onClick={() => navigate("/channels")}>
                            {t("tokenMarket.freeGoToChannels")}
                          </button>
                        )}
                      </>
                    )}
                  </div>
                </div>
              );
            })}
            </div>
          </>
        )}
      </div>

      {loading && <div className="loading-state">{t("common.loading")}</div>}
      {error && <div className="form-error">{error}</div>}

      {!loading && !error && (
        <div className="token-market-filters" style={{ display: "flex", gap: "12px", flexWrap: "wrap", alignItems: "flex-end", marginBottom: "16px" }}>
          <div className="filter-field">
            <label className="filter-label" style={{ fontSize: "12px", display: "block", marginBottom: "4px" }}>{t("tokenMarket.search") || "Search"}</label>
            <input
              type="text"
              className="form-input"
              placeholder={t("tokenMarket.searchPlaceholder") || "Token name or seller"}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && handleSearch()}
              style={{ minWidth: "200px" }}
            />
          </div>
          <div className="filter-field">
            <label className="filter-label" style={{ fontSize: "12px", display: "block", marginBottom: "4px" }}>{t("tokenMarket.minPrice") || "Min Price"}</label>
            <input
              type="number"
              className="form-input"
              placeholder="0"
              value={minPrice}
              onChange={(e) => setMinPrice(e.target.value)}
              style={{ width: "100px" }}
            />
          </div>
          <div className="filter-field">
            <label className="filter-label" style={{ fontSize: "12px", display: "block", marginBottom: "4px" }}>{t("tokenMarket.maxPrice") || "Max Price"}</label>
            <input
              type="number"
              className="form-input"
              placeholder="9999"
              value={maxPrice}
              onChange={(e) => setMaxPrice(e.target.value)}
              style={{ width: "100px" }}
            />
          </div>
          <div className="filter-field">
            <label className="filter-label" style={{ fontSize: "12px", display: "block", marginBottom: "4px" }}>{t("tokenMarket.saleType") || "Type"}</label>
            <select className="form-input" value={saleType} onChange={(e) => setSaleType(e.target.value)} style={{ width: "130px" }}>
              <option value="">{t("tokenMarket.all") || "All"}</option>
              <option value="subscription">{t("tokenMarket.saleTypeSubscription")}</option>
              <option value="fixed_price">{t("tokenMarket.fixedPrice")}</option>
              <option value="discount">{t("tokenMarket.discount")}</option>
            </select>
          </div>
          <div className="filter-field">
            <label className="filter-label" style={{ fontSize: "12px", display: "block", marginBottom: "4px" }}>{t("tokenMarket.filterProtocol")}</label>
            <select className="form-input" value={protocolFilter} onChange={(e) => setProtocolFilter(e.target.value)} style={{ width: "150px" }}>
              <option value="">{t("tokenMarket.any")}</option>
              <option value="openai-chat">openai-chat</option>
              <option value="anthropic">anthropic</option>
              <option value="openai-responses">openai-responses</option>
              <option value="gemini">gemini</option>
            </select>
          </div>
          <div className="filter-field">
            <label className="filter-label" style={{ fontSize: "12px", display: "block", marginBottom: "4px" }}>{t("tokenMarket.filterModel")}</label>
            <input
              type="text"
              className="form-input"
              placeholder="claude-sonnet-4-5"
              value={modelFilter}
              onChange={(e) => setModelFilter(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && handleSearch()}
              style={{ width: "180px" }}
            />
          </div>
          <label className="filter-field" style={{ display: "flex", alignItems: "center", gap: 6, fontSize: 13 }}>
            <input type="checkbox" checked={onlyCapacity} onChange={(e) => setOnlyCapacity(e.target.checked)} />
            {t("tokenMarket.filterCapacity")}
          </label>
          <div className="filter-field">
            <label className="filter-label" style={{ fontSize: "12px", display: "block", marginBottom: "4px" }}>{t("tokenMarket.sortBy") || "Sort"}</label>
            <select className="form-input" value={sortBy} onChange={(e) => { setSortBy(e.target.value); handleSearch(); }} style={{ width: "140px" }}>
              <option value="newest">{t("tokenMarket.sortNewest") || "Newest"}</option>
              <option value="price_asc">{t("tokenMarket.sortPriceAsc") || "Price: Low to High"}</option>
              <option value="price_desc">{t("tokenMarket.sortPriceDesc") || "Price: High to Low"}</option>
              <option value="quota_desc">{t("tokenMarket.sortQuotaDesc") || "Quota: High to Low"}</option>
            </select>
          </div>
          <button className="btn btn-primary" onClick={handleSearch}>{t("tokenMarket.applyFilters") || "Apply"}</button>
        </div>
      )}

      {!loading && !error && marketListings.length === 0 && (
        <div className="empty-state">
          <div className="empty-icon">🛒</div>
          <p>{t("tokenMarket.emptyMarket")}</p>
        </div>
      )}

      {!loading && !error && marketListings.length > 0 && (
        <div className="token-market-section">
          <div className="token-market-section-header">
            <div>
              <h2>{t("tokenMarket.listingsTitle")}</h2>
              <p>{t("tokenMarket.listingsSubtitle", { count: total || marketListings.length })}</p>
            </div>
            <div className="token-market-view-switch" role="tablist" aria-label={t("tokenMarket.viewMode")}>
              <button
                type="button"
                className={`token-market-view-btn${viewMode === "card" ? " is-active" : ""}`}
                onClick={() => setViewMode("card")}
              >
                {t("tokenMarket.cardView")}
              </button>
              <button
                type="button"
                className={`token-market-view-btn${viewMode === "list" ? " is-active" : ""}`}
                onClick={() => setViewMode("list")}
              >
                {t("tokenMarket.listView")}
              </button>
            </div>
          </div>

          {viewMode === "card" ? (
            <div className="token-market-card-grid">
              {marketListings.map((listing) => (
                <div
                  key={listing.listing_id}
                  className="token-market-listing-card"
                  role="button"
                  tabIndex={0}
                  aria-label={`${listing.token_label} · ${t("tokenMarket.viewListing")}`}
                  onClick={() => navigate(`/token-market/listing/${listing.listing_id}`)}
                  onKeyDown={(e) => {
                    // Keyboard users can open the details with Enter/Space
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      navigate(`/token-market/listing/${listing.listing_id}`);
                    }
                  }}
                >
                  <div className="token-market-listing-top">
                    <div>
                      <div className="token-market-listing-title">{listing.token_label}</div>
                      <div className="token-market-listing-subtitle">{listing.seller_username}</div>
                    </div>
                    <span className={`status-badge status-${listing.status}`}>
                      {listing.status === "active" ? t("tokenMarket.statusActive") : listing.status}
                    </span>
                  </div>

                  <div className="token-market-price-row">
                    <div>
                      <span className="token-market-mini-label">{t("tokenMarket.price")}</span>
                      <div className="token-market-price-value">
                        {listing.sale_type === "fixed_price"
                          ? `${listing.price} ${listing.currency}`
                          : listing.sale_type === "subscription"
                            ? `${listing.price} ${listing.currency} / ${t("tokenMarket.weekly")}`
                            : `${(listing.discount_rate * 100).toFixed(0)}% ${t("tokenMarket.off")}`}
                      </div>
                    </div>
                    <div className="token-market-price-side">
                      <span className="token-market-mini-label">{t("tokenMarket.availableQuota")}</span>
                      <div className="token-market-side-value">{listing.available_quota || "-"}</div>
                    </div>
                  </div>

                  <div className="token-market-card-footer">
                    <span>{t("tokenMarket.saleType")}: {listing.sale_type === "subscription" ? t("tokenMarket.saleTypeSubscription") : listing.sale_type === "fixed_price" ? t("tokenMarket.fixedPrice") : t("tokenMarket.discount")}</span>
                    {listing.sale_type === "subscription" && (
                      <span>
                        {t("tokenMarket.remainingSlots", {
                          left: Math.max((listing.capacity ?? 0) - (listing.active_subscriptions ?? 0), 0),
                          total: listing.capacity ?? 0,
                        })}
                      </span>
                    )}
                    <span>{t("tokenMarket.createdAt")}: {listing.created_at}</span>
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div className="token-market-table-wrap">
              <table className="diag-table token-market-table">
                <thead>
                  <tr>
                    <th>{t("tokenMarket.tokenLabel")}</th>
                    <th>{t("tokenMarket.seller")}</th>
                    <th>{t("tokenMarket.saleType")}</th>
                    <th>{t("tokenMarket.price")}</th>
                    <th>{t("tokenMarket.availableQuota")}</th>
                    <th>{t("tokenMarket.status")}</th>
                    <th>{t("tokenMarket.createdAt")}</th>
                  </tr>
                </thead>
                <tbody>
                  {marketListings.map((listing) => (
                    <tr
                      key={listing.listing_id}
                      role="button"
                      tabIndex={0}
                      aria-label={`${listing.token_label} · ${t("tokenMarket.viewListing")}`}
                      style={{ cursor: "pointer" }}
                      onClick={() => navigate(`/token-market/listing/${listing.listing_id}`)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === " ") {
                          e.preventDefault();
                          navigate(`/token-market/listing/${listing.listing_id}`);
                        }
                      }}
                    >
                      <td>
                        <div className="token-market-table-title">{listing.token_label}</div>
                      </td>
                      <td>{listing.seller_username}</td>
                      <td>{listing.sale_type === "fixed_price" ? t("tokenMarket.fixedPrice") : listing.sale_type === "subscription" ? t("tokenMarket.saleTypeSubscription") : t("tokenMarket.discount")}</td>
                      <td className="token-market-table-price">
                        {listing.sale_type === "fixed_price"
                          ? `${listing.price} ${listing.currency}`
                          : listing.sale_type === "subscription"
                            ? `${listing.price} ${listing.currency} / ${t("tokenMarket.weekly")}`
                            : `${(listing.discount_rate * 100).toFixed(0)}% ${t("tokenMarket.off")}`}
                      </td>
                      <td>{listing.available_quota || "-"}</td>
                      <td>
                        <span className={`status-badge status-${listing.status}`}>
                          {listing.status === "active" ? t("tokenMarket.statusActive") : listing.status}
                        </span>
                      </td>
                      <td>{listing.created_at}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}

          {page < totalPages && (
            <div className="token-market-load-more">
              <button className="btn btn-secondary" onClick={handleLoadMore} disabled={loadingMore}>
                {loadingMore ? t("common.loading") : `${t("tokenMarket.loadMore")} (${marketListings.length}/${total})`}
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
