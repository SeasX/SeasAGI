import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";
import { getErrorMessage } from "../../utils/errors";

export function RateLimitPanel() {
  const { t } = useTranslation();
  const [config, setConfig] = useState<Record<string, any> | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);

  const loadConfig = async () => {
    setLoading(true);
    try {
      const cfg = await cmd.getRateLimitConfig();
      setConfig(cfg);
    } catch {
      setError("Failed to load rate limit config");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => { loadConfig(); }, []);

  const handleSave = async () => {
    if (!config) return;
    setSaving(true);
    setError("");
    setSuccess(false);
    try {
      await cmd.setRateLimitConfig(config);
      setSuccess(true);
      setTimeout(() => setSuccess(false), 3000);
    } catch (err) {
      setError(getErrorMessage(err, "Failed to save rate limit config"));
    } finally {
      setSaving(false);
    }
  };

  const update = (key: string, value: any) => {
    setConfig(prev => prev ? { ...prev, [key]: value } : prev);
  };

  if (loading) return <div className="loading-state">{t("common.loading")}</div>;

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t("settings.rateLimit")}</h2>
        <p className="hint">{t("rateLimit.subtitle")}</p>
      </div>

      {error && <div className="form-error">{error}</div>}
      {success && <div className="form-success">{t("rateLimit.saved")}</div>}

      <div className="settings-toggle-card" style={{ marginBottom: 16 }}>
        <div>
          <strong>{t("rateLimit.enable")}</strong>
          <p className="hint" style={{ marginTop: 4 }}>{t("rateLimit.enableHint")}</p>
        </div>
        <label className="toggle-switch">
          <input type="checkbox" checked={!!config?.enabled} onChange={(e) => update("enabled", e.target.checked)} />
          <span className="toggle-slider" />
        </label>
      </div>

      <div className="form-grid" style={{ gridTemplateColumns: "1fr 1fr", gap: 16 }}>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.defaultRPM")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.default_rpm ?? 0}
            onChange={(e) => update("default_rpm", parseInt(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.defaultRPMHint")}</p>
        </div>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.defaultTPM")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.default_tpm ?? 0}
            onChange={(e) => update("default_tpm", parseInt(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.defaultTPMHint")}</p>
        </div>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.minInterval")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.min_interval_ms ?? 0}
            onChange={(e) => update("min_interval_ms", parseInt(e.target.value) || 0)}
            placeholder="0 = no minimum"
          />
          <p className="hint">{t("rateLimit.minIntervalHint")}</p>
        </div>
        <div className="form-group">
          <label className="form-label">{t("rateLimit.maxConcurrent")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.max_concurrent ?? 0}
            onChange={(e) => update("max_concurrent", parseInt(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.maxConcurrentHint")}</p>
        </div>
        <div className="form-group" style={{ gridColumn: "span 2" }}>
          <label className="form-label">{t("rateLimit.maxWait")}</label>
          <input
            type="number"
            className="form-input"
            value={config?.max_wait_ms ?? 15000}
            onChange={(e) => update("max_wait_ms", parseInt(e.target.value) || 0)}
            placeholder="15000"
          />
          <p className="hint">{t("rateLimit.maxWaitHint")}</p>
        </div>
        <div className="form-group" style={{ gridColumn: "span 2" }}>
          <label className="form-label">{t("rateLimit.monthlyCostLimit")}</label>
          <input
            type="number"
            step="0.01"
            className="form-input"
            value={config?.monthly_cost_limit_usd ?? 0}
            onChange={(e) => update("monthly_cost_limit_usd", parseFloat(e.target.value) || 0)}
            placeholder="0 = unlimited"
          />
          <p className="hint">{t("rateLimit.monthlyCostLimitHint")}</p>
        </div>
      </div>

      <div style={{ marginTop: 16, display: "flex", gap: 12 }}>
        <button className="btn btn-primary" onClick={handleSave} disabled={saving}>
          {saving ? t("common.submitting") : t("common.save")}
        </button>
        <button className="btn btn-secondary" onClick={loadConfig}>
          {t("common.reset")}
        </button>
      </div>
    </div>
  );
}
