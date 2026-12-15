import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import type { CodingToolRevertResult, CodingToolStatus } from "../../utils/commands";
import { useTranslation } from "../../i18n";
import { getErrorMessage } from "../../utils/errors";

const TOOL_LABEL_KEY: Record<string, string> = {
  "claude-code": "codingTools.claudeCode",
  codex: "codingTools.codex",
  opencode: "codingTools.openCode",
  copilot: "codingTools.copilot",
  hermes: "codingTools.hermes",
  openclaw: "codingTools.openClaw",
  workbuddy: "codingTools.workBuddy",
};

// TakeoverPanel lists every tool configuration SeasAGI has written (the
// one-click setup registry) and offers a single restore-all action. Each
// entry maps to a backup kept next to the config file, so a restore puts
// back the exact bytes from before the takeover.
export function TakeoverPanel() {
  const { t } = useTranslation();
  const [changed, setChanged] = useState<CodingToolStatus[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [results, setResults] = useState<CodingToolRevertResult[] | null>(null);

  const load = async () => {
    try {
      const all = await cmd.getCodingToolSetups();
      setChanged((all || []).filter((s) => s.writable && s.connected));
      setError("");
    } catch (e) {
      setError(getErrorMessage(e, t("settings.takeover.loadFailed")));
    } finally {
      setLoaded(true);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const restoreAll = async () => {
    setBusy(true);
    setError("");
    try {
      const out = await cmd.revertAllCodingToolSetups();
      setResults((out || []).filter((r) => !r.skipped));
      setConfirming(false);
      await load();
    } catch (e) {
      setError(getErrorMessage(e, t("settings.takeover.restoreFailed")));
    } finally {
      setBusy(false);
    }
  };

  const label = (tool: string) => {
    const key = TOOL_LABEL_KEY[tool];
    return key ? t(key) : tool;
  };

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t("settings.takeover.title")}</h2>
        <p className="hint">{t("settings.takeover.subtitle")}</p>
      </div>

      {error && <div className="form-error" style={{ marginTop: 8 }}>{error}</div>}

      {loaded && changed.length === 0 && !results && (
        <p className="hint">{t("settings.takeover.empty")}</p>
      )}

      {changed.length > 0 && (
        <>
          <ul className="takeover-list">
            {changed.map((s) => (
              <li key={s.tool} className="takeover-row">
                <span className="takeover-tool">{label(s.tool)}</span>
                <span className="takeover-path">{s.configPath}</span>
                {s.drifted && <span className="badge badge-yellow">{t("codingTools.drifted")}</span>}
              </li>
            ))}
          </ul>

          {!confirming ? (
            <button className="btn-danger" onClick={() => setConfirming(true)} disabled={busy}>
              {t("settings.takeover.restoreAll")}
            </button>
          ) : (
            <div className="takeover-confirm">
              <p className="hint">{t("settings.takeover.confirmHint")}</p>
              <button className="btn-danger" onClick={() => void restoreAll()} disabled={busy}>
                {busy ? t("settings.takeover.restoring") : t("settings.takeover.confirmRestore")}
              </button>
              <button className="btn-secondary" onClick={() => setConfirming(false)} disabled={busy}>
                {t("settings.takeover.cancel")}
              </button>
            </div>
          )}
        </>
      )}

      {results && results.length > 0 && (
        <div className="takeover-results">
          <h3>{t("settings.takeover.resultsTitle")}</h3>
          <ul className="takeover-list">
            {results.map((r) => (
              <li key={r.tool} className="takeover-row">
                <span className="takeover-tool">{label(r.tool)}</span>
                {r.reverted ? (
                  <span className="badge badge-green">{t("settings.takeover.restored")}</span>
                ) : (
                  <span className="form-error">{r.error || t("settings.takeover.notRestored")}</span>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
