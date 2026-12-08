import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";
import { getErrorMessage } from "../../utils/errors";
import type { GuardrailHit, SecurityConfig, ResponseCacheConfig, ResponseCacheStats } from "../../utils/types";

// SecurityPanel aggregates content governance (ENH-5) and response cache (ENH-6) config and hit visualization.
export function SecurityPanel() {
  const { t } = useTranslation();
  const [security, setSecurity] = useState<SecurityConfig | null>(null);
  const [cache, setCache] = useState<ResponseCacheConfig | null>(null);
  const [hits, setHits] = useState<GuardrailHit[]>([]);
  const [cacheStats, setCacheStats] = useState<ResponseCacheStats | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);

  const load = async () => {
    try {
      const [sec, ccfg, cstats, hitList] = await Promise.all([
        cmd.getSecurityConfig(),
        cmd.getResponseCacheConfig(),
        cmd.getResponseCacheStats(),
        cmd.getGuardrailHits(20),
      ]);
      setSecurity(sec);
      setCache(ccfg);
      setCacheStats(cstats);
      setHits(hitList || []);
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const persistSecurity = async (next: SecurityConfig) => {
    setSaving(true);
    setSuccess(false);
    setError("");
    try {
      await cmd.setSecurityConfig(next);
      setSecurity(next);
      setSuccess(true);
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    } finally {
      setSaving(false);
    }
  };

  const persistCache = async (next: ResponseCacheConfig) => {
    setSaving(true);
    setSuccess(false);
    setError("");
    try {
      await cmd.setResponseCacheConfig(next);
      setCache(next);
      setCacheStats(await cmd.getResponseCacheStats());
      setSuccess(true);
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    } finally {
      setSaving(false);
    }
  };

  const handleResetCache = async () => {
    try {
      await cmd.resetResponseCache();
      setCacheStats(await cmd.getResponseCacheStats());
      setHits([]);
      void load();
    } catch (e) {
      setError(getErrorMessage(e, t("settings.saveFailed")));
    }
  };

  if (!security || !cache) {
    return (
      <div className="tab-content section-card">
        <p className="hint">{t("common.loading")}</p>
      </div>
    );
  }

  const injectionAction = security.prompt_injection_action || "log";
  const hitRate = cacheStats ? cacheStats.hit_rate.toFixed(1) : "0.0";
  const savedUSD = cacheStats ? (cacheStats.saved_cost_micro / 1_000_000).toFixed(4) : "0.0000";

  return (
    <>
      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.guardrailTitle")}</h2>
          <p className="hint">{t("settings.guardrailHint")}</p>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${security.pii_masking_enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailPII")}</div>
            <div className="hint">{t("settings.guardrailPIIHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="piiMasking"
              checked={security.pii_masking_enabled}
              disabled={saving}
              onChange={(e) => void persistSecurity({ ...security, pii_masking_enabled: e.target.checked })}
            />
            <label htmlFor="piiMasking">{t("settings.enable")}</label>
          </div>
        </div>

        <div className="settings-toggle-card">
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailInjection")}</div>
            <div className="hint">{t("settings.guardrailInjectionHint")}</div>
          </div>
          <select
            value={injectionAction}
            disabled={saving}
            onChange={(e) => void persistSecurity({ ...security, prompt_injection_action: e.target.value })}
          >
            <option value="off">{t("settings.guardrailActionOff")}</option>
            <option value="log">{t("settings.guardrailActionLog")}</option>
            <option value="block">{t("settings.guardrailActionBlock")}</option>
          </select>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${security.error_sanitize_enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailSanitize")}</div>
            <div className="hint">{t("settings.guardrailSanitizeHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="errorSanitize"
              checked={security.error_sanitize_enabled}
              disabled={saving}
              onChange={(e) => void persistSecurity({ ...security, error_sanitize_enabled: e.target.checked })}
            />
            <label htmlFor="errorSanitize">{t("settings.enable")}</label>
          </div>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${security.model_guardrail_enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.guardrailModelTitle")}</div>
            <div className="hint">{t("settings.guardrailModelHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="modelGuardrail"
              checked={!!security.model_guardrail_enabled}
              disabled={saving}
              onChange={(e) => void persistSecurity({ ...security, model_guardrail_enabled: e.target.checked })}
            />
            <label htmlFor="modelGuardrail">{t("settings.enable")}</label>
          </div>
        </div>

        {security.model_guardrail_enabled && (
          <div className="settings-toggle-card" style={{ flexDirection: "column", alignItems: "stretch", gap: 12 }}>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelEndpoint")}</label>
              <input
                className="form-input"
                value={security.model_guardrail_endpoint || ""}
                disabled={saving}
                onChange={(e) => setSecurity({ ...security, model_guardrail_endpoint: e.target.value })}
                onBlur={() => void persistSecurity(security)}
              />
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelName")}</label>
              <input
                className="form-input"
                value={security.model_guardrail_model || ""}
                disabled={saving}
                onChange={(e) => setSecurity({ ...security, model_guardrail_model: e.target.value })}
                onBlur={() => void persistSecurity(security)}
              />
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelThreshold")}</label>
              <input
                className="form-input"
                type="number"
                min={0}
                max={1}
                step={0.05}
                value={security.model_guardrail_threshold ?? 0.7}
                disabled={saving}
                onChange={(e) => setSecurity({ ...security, model_guardrail_threshold: Number(e.target.value) })}
                onBlur={() => void persistSecurity(security)}
              />
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelAction")}</label>
              <select
                value={security.model_guardrail_action || "block"}
                disabled={saving}
                onChange={(e) => void persistSecurity({ ...security, model_guardrail_action: e.target.value })}
              >
                <option value="warn">{t("settings.guardrailActionLog")}</option>
                <option value="block">{t("settings.guardrailActionBlock")}</option>
              </select>
            </div>
            <div className="form-group">
              <label className="form-label">{t("settings.guardrailModelOnUnavailable")}</label>
              <select
                value={security.model_guardrail_on_unavailable || "fail_closed"}
                disabled={saving}
                onChange={(e) => void persistSecurity({ ...security, model_guardrail_on_unavailable: e.target.value })}
              >
                <option value="fail_closed">{t("settings.guardrailModelFailClosed")}</option>
                <option value="allow_with_audit">{t("settings.guardrailModelAllowAudit")}</option>
              </select>
            </div>
            <p className="hint">{t("settings.guardrailModelApiKeyHint")}</p>
          </div>
        )}
      </div>

      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.guardrailHitsTitle")}</h2>
          <p className="hint">{t("settings.guardrailHitsHint")}</p>
        </div>
        {hits.length === 0 ? (
          <p className="hint">{t("settings.guardrailHitsEmpty")}</p>
        ) : (
          <ul className="hint" style={{ margin: 0, paddingLeft: 0, listStyle: "none", lineHeight: 1.9 }}>
            {hits.map((h, idx) => (
              <li key={`${h.rule}-${h.at}-${idx}`} style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center" }}>
                <span className="badge badge-blue">{h.stage}</span>
                <strong>{h.rule}</strong>
                <span className="badge badge-green">{h.mode}</span>
                <span style={{ opacity: 0.7 }}>{new Date(h.at).toLocaleString()}</span>
              </li>
            ))}
          </ul>
        )}
      </div>

      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.responseCacheTitle")}</h2>
          <p className="hint">{t("settings.responseCacheHint")}</p>
        </div>

        <div className={`settings-toggle-card settings-toggle-card-selectable${cache.enabled ? " is-active" : ""}`}>
          <div>
            <div className="settings-toggle-title">{t("settings.responseCacheEnable")}</div>
            <div className="hint">{t("settings.responseCacheEnableHint")}</div>
          </div>
          <div className="form-checkbox" style={{ marginBottom: 0 }}>
            <input
              type="checkbox"
              id="responseCache"
              checked={cache.enabled}
              disabled={saving}
              onChange={(e) => void persistCache({ ...cache, enabled: e.target.checked })}
            />
            <label htmlFor="responseCache">{t("settings.enable")}</label>
          </div>
        </div>

        <div className="form-group">
          <label>{t("settings.responseCacheTTL")}</label>
          <input
            type="number"
            className="form-input"
            min={1}
            value={cache.ttl_seconds}
            disabled={saving}
            onChange={(e) => setCache({ ...cache, ttl_seconds: Number(e.target.value) || 0 })}
            onBlur={() => void persistCache(cache)}
          />
        </div>

        <div className="form-group">
          <label>{t("settings.responseCacheMaxEntries")}</label>
          <input
            type="number"
            className="form-input"
            min={1}
            value={cache.max_entries}
            disabled={saving}
            onChange={(e) => setCache({ ...cache, max_entries: Number(e.target.value) || 0 })}
            onBlur={() => void persistCache(cache)}
          />
        </div>

        <div className="settings-inline-actions">
          <button className="btn-danger btn-sm" onClick={handleResetCache} disabled={saving}>
            {t("settings.responseCacheReset")}
          </button>
        </div>
      </div>

      {cacheStats && (
        <div className="tab-content section-card">
          <div className="section-heading">
            <h2>{t("settings.responseCacheStatsTitle")}</h2>
          </div>
          <div style={{ display: "flex", gap: 24, flexWrap: "wrap" }}>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheHitRate")}</div>
              <strong style={{ fontSize: 20 }}>{hitRate}%</strong>
            </div>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheHits")}</div>
              <strong style={{ fontSize: 20 }}>{cacheStats.hit_count}</strong>
            </div>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheSavedTokens")}</div>
              <strong style={{ fontSize: 20 }}>{cacheStats.saved_tokens.toLocaleString()}</strong>
            </div>
            <div>
              <div className="stat-label hint">{t("settings.responseCacheSavedCost")}</div>
              <strong style={{ fontSize: 20 }}>${savedUSD}</strong>
            </div>
          </div>
        </div>
      )}

      {error && <div className="form-error" style={{ marginTop: 8 }}>{error}</div>}
      {success && !error && <div className="form-success" style={{ marginTop: 8 }}>{t("settings.saved")}</div>}
    </>
  );
}
