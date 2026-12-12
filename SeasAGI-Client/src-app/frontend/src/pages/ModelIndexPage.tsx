import { useEffect, useMemo, useState } from "react";
import { fetchModelIndex } from "../utils/commands";
import type { ModelIndexData, ModelIndexEntry } from "../utils/types";
import { useTranslation } from "../i18n";

const CATEGORIES = [
  { value: "overall", key: "modelIndex.tab.overall" },
  { value: "coding", key: "modelIndex.tab.coding" },
  { value: "reasoning", key: "modelIndex.tab.reasoning" },
  { value: "knowledge", key: "modelIndex.tab.knowledge" },
  { value: "professional", key: "modelIndex.tab.professional" },
  { value: "vision", key: "modelIndex.tab.vision" },
  { value: "multilingual", key: "modelIndex.tab.multilingual" },
] as const;

type SortMode = "score" | "input_price" | "output_price";

// Rank badge colors: gold / silver / bronze (TOP 3)
const RANK_COLORS: Record<number, string> = {
  1: "#f5c542",
  2: "#c0c8d4",
  3: "#cd8b5c",
};

const fmtPrice = (v: number) => (v > 0 ? `¥${v}` : "-");
const fmtDate = (v: string) => (v ? v.slice(0, 10) : "-");

// Guard against dirty data: return an empty array when entries is not an array, to avoid a render crash and blank screen.
const normalizeEntries = (data: unknown): ModelIndexEntry[] => {
  if (!data || typeof data !== "object") return [];
  const entries = (data as { entries?: unknown }).entries;
  return Array.isArray(entries) ? (entries as ModelIndexEntry[]) : [];
};

export function ModelIndexPage() {
  const { t } = useTranslation();
  const [category, setCategory] = useState<string>("overall");
  const [sortMode, setSortMode] = useState<SortMode>("score");
  const [data, setData] = useState<ModelIndexData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [refreshKey, setRefreshKey] = useState(0);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      setLoading(true);
      setError(null);
      try {
        const raw = await fetchModelIndex(category);
        if (cancelled) return;
        if (raw && typeof raw.error === "string" && raw.error) {
          throw new Error(raw.error);
        }
        setData({
          category,
          updated_at: typeof raw?.updated_at === "string" ? raw.updated_at : "",
          count: typeof raw?.count === "number" ? raw.count : undefined,
          entries: normalizeEntries(raw),
        });
      } catch (e) {
        if (!cancelled) setError(e instanceof Error ? e.message : String(e));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [category, refreshKey]);

  const entries = useMemo(() => {
    const list = [...(data?.entries ?? [])];
    if (sortMode === "input_price") {
      list.sort((a, b) => (a.input_price || Infinity) - (b.input_price || Infinity));
    } else if (sortMode === "output_price") {
      list.sort((a, b) => (a.output_price || Infinity) - (b.output_price || Infinity));
    } else {
      list.sort((a, b) => (a.rank || 0) - (b.rank || 0));
    }
    return list;
  }, [data, sortMode]);

  const stats = useMemo(() => {
    const list = data?.entries ?? [];
    const providers = new Set(list.map((e) => e.provider).filter(Boolean));
    return {
      models: data?.count ?? list.length,
      providers: providers.size,
      updated: fmtDate(data?.updated_at ?? ""),
    };
  }, [data]);

  // Switching category must drop the previous category's data immediately, otherwise the
  // statistics cards keep showing stale counts while the new request is in flight.
  const switchCategory = (next: string) => {
    if (next === category) return;
    setCategory(next);
    setData(null);
  };

  const evidenceClass = (v: string) =>
    v === "sufficient" ? "status-active" : v === "sensitive" ? "status-error" : "status-pending";

  // Localize known server responses; anything else (DNS/timeout/…) is reported as a network issue.
  const errorText = (message: string) => {
    if (message.includes("invalid category")) return t("modelIndex.error.invalidCategory");
    if (message.includes("failed to query")) return t("modelIndex.error.server");
    return t("modelIndex.error.network");
  };

  const evidenceLabel = (v: string) =>
    v === "sufficient"
      ? t("modelIndex.evidence.sufficient")
      : v === "accumulating"
        ? t("modelIndex.evidence.accumulating")
        : v === "sensitive"
          ? t("modelIndex.evidence.sensitive")
          : v || "-";

  return (
    <div className="page-container model-index-page">
      <div className="page-header">
        <div>
          <h1>{t("nav.modelIndex")}</h1>
          <p className="page-subtitle">{t("modelIndex.subtitle")}</p>
        </div>
        <div className="page-header-actions">
          <button className="btn btn-secondary" onClick={() => setRefreshKey((k) => k + 1)} disabled={loading}>
            {t("modelIndex.refresh")}
          </button>
        </div>
      </div>

      <div className="token-market-hero">
        <div className="token-market-hero-main">
          <span className="token-market-kicker">{t("modelIndex.kicker")}</span>
          <h2>{t("modelIndex.heroTitle")}</h2>
          <p>{t("modelIndex.heroDescription")}</p>
        </div>
        <div className="token-market-stats">
          <div className="token-market-stat-card">
            <span className="token-market-stat-label">{t("modelIndex.metricModels")}</span>
            <strong>{stats.models}</strong>
          </div>
          <div className="token-market-stat-card">
            <span className="token-market-stat-label">{t("modelIndex.metricProviders")}</span>
            <strong>{stats.providers}</strong>
          </div>
          <div className="token-market-stat-card">
            <span className="token-market-stat-label">{t("modelIndex.metricUpdated")}</span>
            <strong>{stats.updated || "-"}</strong>
          </div>
        </div>
      </div>

      <div className="token-market-free-tabs" role="tablist" aria-label={t("nav.modelIndex")}>
        {CATEGORIES.map((c) => (
          <button
            key={c.value}
            className={`free-tab ${category === c.value ? "active" : ""}`}
            onClick={() => switchCategory(c.value)}
          >
            {t(c.key)}
          </button>
        ))}
        {!loading && !error && (
          <span className="token-market-mini-label" style={{ marginLeft: "auto", alignSelf: "center" }}>
            {t("modelIndex.totalCount", { count: stats.models })}
          </span>
        )}
      </div>

      <div className="token-market-filters" style={{ display: "flex", gap: "12px", alignItems: "center", marginBottom: "12px" }}>
        <span className="token-market-mini-label">{t("modelIndex.sortBy")}</span>
        <div className="token-market-view-switch" role="group">
          {([
            { value: "score", label: t("modelIndex.sortScore") },
            { value: "input_price", label: t("modelIndex.sortInput") },
            { value: "output_price", label: t("modelIndex.sortOutput") },
          ] as Array<{ value: SortMode; label: string }>).map((s) => (
            <button
              key={s.value}
              type="button"
              className={`token-market-view-btn${sortMode === s.value ? " is-active" : ""}`}
              onClick={() => setSortMode(s.value)}
            >
              {s.label}
            </button>
          ))}
        </div>
      </div>

      {loading && <div className="loading-state">{t("common.loading")}</div>}
      {error && <div className="form-error">{t("modelIndex.loadFailed")}: {errorText(error)}</div>}

      {!loading && !error && entries.length === 0 && (
        <div className="empty-state">
          <div className="empty-icon">🏆</div>
          <p>{t("modelIndex.empty")}</p>
        </div>
      )}

      {!loading && !error && entries.length > 0 && (
        <div className="token-market-table-wrap">
          <table className="token-market-table">
            <thead>
              <tr>
                <th>{t("modelIndex.col.rank")}</th>
                <th>{t("modelIndex.col.model")}</th>
                <th>{t("modelIndex.col.release")}</th>
                <th>{t("modelIndex.col.evidence")}</th>
                <th>{t("modelIndex.col.dataPolicy")}</th>
                <th>{t("modelIndex.col.input")}</th>
                <th>{t("modelIndex.col.output")}</th>
                <th>{t("modelIndex.col.score")}</th>
              </tr>
            </thead>
            <tbody>
              {entries.map((e) => (
                <tr key={`${e.category}-${e.id}`} style={e.rank <= 3 && sortMode === "score" ? { background: "rgba(245,197,66,0.05)" } : undefined}>
                  <td>
                    {e.rank <= 3 ? (
                      <span
                        className="mi-rank-badge"
                        style={{ background: RANK_COLORS[e.rank] }}
                      >
                        {e.rank}
                      </span>
                    ) : (
                      <span style={{ opacity: 0.7 }}>{e.rank}</span>
                    )}
                  </td>
                  <td>
                    <div style={{ display: "flex", alignItems: "center", gap: "8px" }}>
                      {e.provider_logo ? (
                        <img
                          src={e.provider_logo}
                          alt=""
                          style={{ width: "22px", height: "22px", borderRadius: "6px", objectFit: "cover" }}
                          onError={(ev) => {
                            (ev.target as HTMLImageElement).style.display = "none";
                          }}
                        />
                      ) : null}
                      <div>
                        <div style={{ fontWeight: 600 }}>
                          {e.detail_url ? (
                            <a href={e.detail_url} target="_blank" rel="noreferrer" className="mi-model-link">
                              {e.model_name}
                            </a>
                          ) : (
                            e.model_name
                          )}
                        </div>
                        <div style={{ fontSize: "12px", opacity: 0.65 }}>{e.provider || "-"}</div>
                      </div>
                    </div>
                  </td>
                  <td>{fmtDate(e.release_date)}</td>
                  <td>
                    <span className={`status-badge ${evidenceClass(e.evidence_status)}`}>
                      {evidenceLabel(e.evidence_status)}
                    </span>
                  </td>
                  <td>
                    {e.data_policy ? (
                      <span className="status-badge status-green">{e.data_policy}</span>
                    ) : (
                      <span className="status-badge status-dim">{t("modelIndex.dataPolicyUndisclosed")}</span>
                    )}
                  </td>
                  <td>{fmtPrice(e.input_price)}</td>
                  <td>{fmtPrice(e.output_price)}</td>
                  <td>
                    <strong>{e.consensus_score > 0 ? e.consensus_score.toFixed(1) : "-"}</strong>
                    {e.eval_count > 0 && (
                      <span style={{ fontSize: "12px", opacity: 0.6, marginLeft: "6px" }}>
                        {t("modelIndex.evalCount", { count: e.eval_count })}
                      </span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {!loading && !error && entries.length > 0 && (
        <div style={{ marginTop: "16px", fontSize: "12px", opacity: 0.65, lineHeight: 1.8 }}>
          <p>{t("modelIndex.footer.scoreNote")}</p>
          <p>{t("modelIndex.footer.priceNote")}</p>
        </div>
      )}
    </div>
  );
}
