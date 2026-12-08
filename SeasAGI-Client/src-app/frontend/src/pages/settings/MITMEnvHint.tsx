import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";

export function MITMEnvHint({ running }: { running: boolean }) {
  const { t } = useTranslation();
  const [hint, setHint] = useState<Record<string, string> | null>(null);

  useEffect(() => {
    if (!running) return;
    void (async () => {
      try {
        const result = await cmd.getMITMEnvHint();
        setHint(result);
      } catch (e) {
        console.error(e);
      }
    })();
  }, [running]);

  if (!running || !hint) {
    return <p className="hint">{t("settings.mitmEnvHint")}</p>;
  }

  return (
    <div>
      <p className="hint">Shell: <strong>{hint.shell}</strong></p>
      <div className="form-row" style={{ marginTop: 8 }}>
        <code style={{ flex: 1, padding: 8, background: "var(--bg-code, #1e1e1e)", borderRadius: 4, fontSize: 13, overflowX: "auto", whiteSpace: "nowrap" }}>
          {hint.export_cmds}
        </code>
        <button
          onClick={() => navigator.clipboard?.writeText(hint.export_cmds)}
          className="btn-secondary btn-sm"
          style={{ height: 40 }}
          aria-label={t("settings.mitmCopy")}
        >
          {t("settings.mitmCopy")}
        </button>
      </div>
      <p className="hint" style={{ marginTop: 8 }}>{t("settings.mitmUnsetHint")}</p>
      <div className="form-row" style={{ marginTop: 4 }}>
        <code style={{ flex: 1, padding: 8, background: "var(--bg-code, #1e1e1e)", borderRadius: 4, fontSize: 13, overflowX: "auto", whiteSpace: "nowrap" }}>
          {hint.unset_cmds}
        </code>
        <button
          onClick={() => navigator.clipboard?.writeText(hint.unset_cmds)}
          className="btn-secondary btn-sm"
          style={{ height: 40 }}
          aria-label={t("settings.mitmCopy")}
        >
          {t("settings.mitmCopy")}
        </button>
      </div>
    </div>
  );
}
