import { useEffect, useState } from "react";
import * as cmd from "../utils/commands";
import { useTranslation } from "../i18n";
import type { SemanticRoutingConfig } from "../utils/types";

// SemanticRoutingPanel configures the client's local semantic routing (P1-2).
// Off by default; when enabled, the classifier is called only when the requested model equals the alias, falling back to default candidates on failure.
export function SemanticRoutingPanel() {
  const { t } = useTranslation();
  const [cfg, setCfg] = useState<SemanticRoutingConfig | null>(null);
  const [candidatesText, setCandidatesText] = useState("[]");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");

  useEffect(() => {
    cmd.getSemanticRouting()
      .then((c) => {
        setCfg(c);
        setCandidatesText(JSON.stringify(c.candidates || [], null, 2));
      })
      .catch((e: any) => setError(e?.message || String(e)));
  }, []);

  if (!cfg) {
    return (
      <div className="tab-content section-card">
        <p className="hint">{error || t("settings.semanticLoading")}</p>
      </div>
    );
  }

  const update = (patch: Partial<SemanticRoutingConfig>) => {
    setCfg({ ...cfg, ...patch });
    setNotice("");
  };

  const handleSave = async () => {
    setError("");
    setNotice("");
    let candidates;
    try {
      candidates = JSON.parse(candidatesText || "[]");
    } catch (e: any) {
      setError(t("settings.semanticCandidatesInvalid"));
      return;
    }
    if (!Array.isArray(candidates)) {
      setError(t("settings.semanticCandidatesInvalid"));
      return;
    }
    setSaving(true);
    try {
      await cmd.setSemanticRouting({ ...cfg, candidates });
      setNotice(t("settings.semanticSaved"));
    } catch (e: any) {
      setError(e?.message || String(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t("settings.semanticTitle")}</h2>
        <p className="hint">{t("settings.semanticHint")}</p>
      </div>

      <div className={`settings-toggle-card settings-toggle-card-selectable${cfg.enabled ? " is-active" : ""}`}>
        <div>
          <div className="settings-toggle-title">{t("settings.semanticEnable")}</div>
          <div className="hint">{t("settings.semanticEnableHint")}</div>
        </div>
        <div className="form-checkbox" style={{ marginBottom: 0 }}>
          <input
            type="checkbox"
            id="semanticRoutingEnabled"
            checked={cfg.enabled}
            disabled={saving}
            onChange={(e) => update({ enabled: e.target.checked })}
          />
          <label htmlFor="semanticRoutingEnabled">{t("settings.enable")}</label>
        </div>
      </div>

      {cfg.enabled && (
        <>
          <div className="routing-form-grid">
            <div className="form-group">
              <label>{t("settings.semanticAlias")}</label>
              <input value={cfg.alias} disabled={saving} onChange={(e) => update({ alias: e.target.value })} />
            </div>
            <div className="form-group">
              <label>{t("settings.semanticEndpoint")}</label>
              <input
                value={cfg.endpoint}
                disabled={saving}
                placeholder="https://your-classifier/v1/chat/completions"
                onChange={(e) => update({ endpoint: e.target.value })}
              />
            </div>
            <div className="form-group">
              <label>{t("settings.semanticModel")}</label>
              <input value={cfg.model} disabled={saving} onChange={(e) => update({ model: e.target.value })} />
            </div>
            <div className="form-group">
              <label>{t("settings.semanticThreshold")}</label>
              <input
                type="number"
                min={0}
                max={1}
                step={0.05}
                value={cfg.min_confidence}
                disabled={saving}
                onChange={(e) => update({ min_confidence: Number(e.target.value) })}
              />
            </div>
            <div className="form-group">
              <label>{t("settings.semanticTimeout")}</label>
              <input
                type="number"
                min={100}
                step={100}
                value={cfg.classifier_timeout_ms}
                disabled={saving}
                onChange={(e) => update({ classifier_timeout_ms: Number(e.target.value) })}
              />
            </div>
            <div className="form-group">
              <label>{t("settings.semanticMaxInput")}</label>
              <input
                type="number"
                min={256}
                step={256}
                value={cfg.max_input_bytes}
                disabled={saving}
                onChange={(e) => update({ max_input_bytes: Number(e.target.value) })}
              />
            </div>
            <div className="form-group">
              <label>{t("settings.semanticDefault")}</label>
              <input
                value={cfg.default_candidate}
                disabled={saving}
                onChange={(e) => update({ default_candidate: e.target.value })}
              />
            </div>
          </div>

          <div className="form-group">
            <label>{t("settings.semanticCandidates")}</label>
            <textarea
              rows={8}
              value={candidatesText}
              disabled={saving}
              onChange={(e) => setCandidatesText(e.target.value)}
              placeholder='[{"id":"cheap","model":"gpt-4o-mini","description":"fast"},{"id":"strong","model":"gpt-4o","description":"reasoning"}]'
              style={{ width: "100%", fontFamily: "monospace" }}
            />
            <p className="hint">{t("settings.semanticCandidatesHint")}</p>
          </div>
        </>
      )}

      {error && <p className="hint" style={{ color: "var(--red)" }}>{error}</p>}
      {notice && <p className="hint" style={{ color: "var(--green)" }}>{notice}</p>}

      <div className="settings-inline-actions">
        <button onClick={handleSave} className="btn-primary" disabled={saving}>
          {saving ? t("settings.saving") : t("settings.saveRouting")}
        </button>
      </div>
    </div>
  );
}
