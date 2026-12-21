import { useCallback, useEffect, useState } from "react";
import { useAppStore } from "../stores/appStore";
import * as cmd from "../utils/commands";
import { useTranslation } from "../i18n";
import { getErrorMessage } from "../utils/errors";

const TOOL_LABEL_KEY: Record<string, string> = {
  "claude-code": "codingTools.claudeCode",
  codex: "codingTools.codex",
  opencode: "codingTools.openCode",
  copilot: "codingTools.copilot",
  cursor: "codingTools.cursor",
  trae: "codingTools.trae",
  cline: "codingTools.cline",
  qoder: "codingTools.qoder",
  hermes: "codingTools.hermes",
  openclaw: "codingTools.openClaw",
  workbuddy: "codingTools.workBuddy",
  freebuff: "codingTools.freebuff",
};

const TOOL_PATH_KEY: Record<string, string> = {
  cursor: "codingTools.path.cursor",
  trae: "codingTools.path.trae",
  cline: "codingTools.path.cline",
  qoder: "codingTools.path.qoder",
};

export function CodingToolsPage() {
  const { t } = useTranslation();
  const runtime = useAppStore((s) => s.runtime);
  const setRuntime = useAppStore((s) => s.setRuntime);
  const [items, setItems] = useState<cmd.CodingToolStatus[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState("");
  const [copied, setCopied] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [gatewayBusy, setGatewayBusy] = useState(false);

  const gatewayRunning = runtime?.gateway_running ?? false;
  const port = runtime?.listen_port || 4318;

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      setItems(await cmd.getCodingToolSetups());
    } catch (err) {
      setError(getErrorMessage(err, t("codingTools.loadFailed")));
    } finally {
      setLoading(false);
    }
  }, [t]);

  useEffect(() => {
    void load();
  }, [load]);

  const replaceItem = (next: cmd.CodingToolStatus) => {
    setItems((prev) => prev.map((item) => (item.tool === next.tool ? next : item)));
  };

  const handleGateway = async () => {
    if (gatewayBusy) return;
    setGatewayBusy(true);
    setError("");
    try {
      if (gatewayRunning) {
        await cmd.stopLocalGateway();
      } else {
        await cmd.startLocalGateway();
      }
      setRuntime(await cmd.getRuntimeStatus());
    } catch (err) {
      const raw = getErrorMessage(err, t("codingTools.gatewayFailed"));
      const conflict = /already in use:\s*(\d+)/i.exec(raw);
      if (conflict) {
        setError(t("codingTools.portInUse", { port: conflict[1] }));
      } else {
        setError(raw);
      }
    } finally {
      setGatewayBusy(false);
    }
  };

  const handleCopy = async (tool: string) => {
    setError("");
    try {
      await cmd.copyCodingToolSnippet(tool);
      setCopied(tool);
      window.setTimeout(() => setCopied(""), 1500);
    } catch (err) {
      setError(getErrorMessage(err, t("codingTools.actionFailed")));
    }
  };

  const handleApply = async (tool: string) => {
    if (busy) return;
    // PX-15: with a local proxy channel (CC Switch / CLIProxyAPI)
    // enabled, taking over this tool's config can loop requests if
    // that proxy's active provider points back at the SeasAGI
    // gateway — warn before writing anything. The check is advisory:
    // if it cannot run, the apply proceeds as before.
    try {
      const channels = await cmd.listChannels();
      // Parse instead of pattern-matching: 0.0.0.0, [::1],
      // uppercase hosts, trailing dots and query strings are all
      // spellings of the same loopback proxy endpoints.
      const isLocalProxyURL = (raw: string): boolean => {
        try {
          const u = new URL(/^https?:\/\//i.test(raw) ? raw : `http://${raw}`);
          const host = u.hostname.toLowerCase().replace(/\.$/, "").replace(/^\[|\]$/g, "");
          return (host === "127.0.0.1" || host === "localhost" || host === "0.0.0.0" || host === "::1") && (u.port === "15721" || u.port === "8317");
        } catch {
          return false;
        }
      };
      const hasLocalProxy = channels.some((ch) => ch.enabled && isLocalProxyURL(ch.base_url || ""));
      if (hasLocalProxy && !window.confirm(t("codingTools.loopWarning"))) return;
    } catch {
      // advisory only
    }
    setBusy(tool);
    setError("");
    setNotice("");
    try {
      replaceItem(await cmd.applyCodingToolSetup(tool));
      setNotice(t("codingTools.applySuccess"));
    } catch (err) {
      setError(getErrorMessage(err, t("codingTools.actionFailed")));
    } finally {
      setBusy("");
    }
  };

  const handleRevert = async (tool: string) => {
    if (busy) return;
    setBusy(tool);
    setError("");
    setNotice("");
    try {
      await cmd.revertCodingToolSetup(tool);
      await load();
      setNotice(t("codingTools.revertSuccess"));
    } catch (err) {
      setError(getErrorMessage(err, t("codingTools.actionFailed")));
    } finally {
      setBusy("");
    }
  };

  const connectedCount = items.filter((item) => item.connected).length;
  const writableItems = items.filter((item) => item.writable);
  const guidedItems = items.filter((item) => !item.writable);

  const renderCard = (item: cmd.CodingToolStatus) => {
    const active = busy === item.tool;
    return (
      <div key={item.tool} className="section-card coding-tool-card">
        <div className="coding-tool-head">
          <h3>{t(TOOL_LABEL_KEY[item.tool] || "codingTools.unknownTool")}</h3>
          <div className="coding-tool-badges">
            <span className={item.writable ? "badge-green" : "badge-blue"}>
              {item.writable ? t("codingTools.writableBadge") : t("codingTools.guidedBadge")}
            </span>
            <span className={item.exists ? "badge-blue" : "badge-red"}>
              {item.exists ? t("codingTools.installed") : t("codingTools.notInstalled")}
            </span>
            {item.connected && (
              <span className={item.drifted ? "badge-red" : "badge-green"}>
                {item.drifted ? t("codingTools.drifted") : t("codingTools.connected")}
              </span>
            )}
          </div>
        </div>

        {item.writable ? (
          <div className="coding-tool-path">
            <span>{t("codingTools.configPath")}</span>
            <code>{item.configPath || "-"}</code>
          </div>
        ) : (
          <div className="coding-tool-path">
            <span>{t("codingTools.settingsPath")}</span>
            <span>{t(TOOL_PATH_KEY[item.tool] || "codingTools.guidedHint")}</span>
          </div>
        )}

        <pre className="curl-command-block">
          <code>{item.configSnippet || ""}</code>
        </pre>

        {item.envSnippet && (
          <>
            <div className="coding-tool-path">
              <span>{t("codingTools.envHint")}</span>
            </div>
            <pre className="curl-command-block">
              <code>{item.envSnippet}</code>
            </pre>
          </>
        )}

        {!item.writable && <p className="hint">{t("codingTools.guidedHint")}</p>}
        {item.tool === "claude-code" && <p className="hint">{t("codingTools.claudeHint")}</p>}
        {item.tool === "codex" && <p className="hint">{t("codingTools.codexHint")}</p>}
        {item.tool === "opencode" && <p className="hint">{t("codingTools.openCodeHint")}</p>}
        {item.tool === "copilot" && <p className="hint">{t("codingTools.copilotHint")}</p>}
        {item.tool === "hermes" && <p className="hint">{t("codingTools.hermesHint")}</p>}
        {item.tool === "openclaw" && <p className="hint">{t("codingTools.openClawHint")}</p>}
        {item.tool === "workbuddy" && <p className="hint">{t("codingTools.workBuddyHint")}</p>}
        {item.tool === "freebuff" && <p className="hint">{t("codingTools.freebuffHint")}</p>}

        <div className="coding-tool-actions">
          <button className="btn-secondary" onClick={() => handleCopy(item.tool)}>
            {copied === item.tool ? t("codingTools.copied") : t("codingTools.copySnippet")}
          </button>
          {item.writable && (
            <button className="btn-primary" onClick={() => handleApply(item.tool)} disabled={!!busy}>
              {active ? t("codingTools.applying") : t("codingTools.apply")}
            </button>
          )}
          {item.writable && item.connected && (
            <button className="btn-danger" onClick={() => handleRevert(item.tool)} disabled={!!busy}>
              {active ? t("codingTools.reverting") : t("codingTools.revert")}
            </button>
          )}
        </div>
      </div>
    );
  };

  if (loading) {
    return <div className="loading">{t("codingTools.loading")}</div>;
  }

  return (
    <div className="page coding-tools-page">
      <div className="page-header page-hero">
        <div>
          <h1>{t("codingTools.title")}</h1>
          <p className="page-subtitle">{t("codingTools.subtitle")}</p>
        </div>
        <div className="hero-metrics">
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("codingTools.gatewayStatus")}</span>
            <strong className="hero-metric-value">
              {gatewayRunning ? t("codingTools.running") : t("codingTools.stopped")}
            </strong>
          </div>
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("codingTools.gatewayAddress")}</span>
            <strong className="hero-metric-value token-metric-value">{port}</strong>
          </div>
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("codingTools.connectedTools")}</span>
            <strong className="hero-metric-value">{connectedCount}/{items.length || 11}</strong>
          </div>
        </div>
      </div>

      {error && <div className="error-msg">{error}</div>}
      {notice && <div className="form-success">{notice}</div>}

      <div className="section-card">
        <div className="section-heading">
          <h2>{t("codingTools.stepsTitle")}</h2>
          <p className="hint">{t("codingTools.stepsHint")}</p>
        </div>
        <ol className="coding-tools-steps">
          <li>{t("codingTools.step1")}</li>
          <li>{t("codingTools.step2")}</li>
          <li>{t("codingTools.step3")}</li>
        </ol>
        <div className="coding-tools-gateway">
          <span>{gatewayRunning ? t("codingTools.gatewayReady") : t("codingTools.gatewayNotReady")}</span>
          <button className="btn-secondary" onClick={handleGateway} disabled={gatewayBusy}>
            {gatewayRunning ? t("codingTools.stopGateway") : t("codingTools.startGateway")}
          </button>
        </div>
      </div>

      <div className="section-heading">
        <h2>{t("codingTools.groupWritable")}</h2>
        <p className="hint">{t("codingTools.groupWritableHint")}</p>
      </div>
      <div className="coding-tools-grid">{writableItems.map(renderCard)}</div>

      <div className="section-heading" style={{ marginTop: 24 }}>
        <h2>{t("codingTools.groupGuided")}</h2>
        <p className="hint">{t("codingTools.groupGuidedHint")}</p>
      </div>
      <div className="coding-tools-grid">{guidedItems.map(renderCard)}</div>

      <p className="hint coding-tools-security">{t("codingTools.securityHint")}</p>
    </div>
  );
}
