import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";
import { getErrorMessage } from "../../utils/errors";

// MarketNodePanel is the A-side node (Inbound Relay) settings panel (P2-1).
// Credentials stay on this machine; the enterprise relay only forwards traffic to this node via signed requests.
export function MarketNodePanel() {
  const { t } = useTranslation();
  const [status, setStatus] = useState<Record<string, any> | null>(null);
  const [nodeURL, setNodeURL] = useState("");
  const [transport, setTransport] = useState<"url" | "tunnel">("url");
  const [e2eRequired, setE2eRequired] = useState(false);
  const [models, setModels] = useState("");
  const [protocols, setProtocols] = useState("openai-chat");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  const splitList = (value: string) =>
    value
      .split(",")
      .map((v) => v.trim())
      .filter(Boolean);

  const load = async () => {
    try {
      const s = await cmd.getMarketNodeStatus();
      setStatus(s);
      setNodeURL(String(s.node_url || ""));
      setTransport(s.transport === "tunnel" ? "tunnel" : "url");
      setE2eRequired(Boolean(s.e2e_required));
      setModels(Array.isArray(s.models) ? s.models.join(", ") : "");
      const proto = Array.isArray(s.wire_protocols) && s.wire_protocols.length > 0 ? s.wire_protocols : ["openai-chat"];
      setProtocols(proto.join(", "));
    } catch (e) {
      setStatus(null);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleEnable = async () => {
    setBusy(true);
    setMessage(null);
    try {
      const next = transport === "tunnel"
        ? await cmd.registerTunnelMarketNode(splitList(models), splitList(protocols))
        : await cmd.registerMarketNode(
            nodeURL.trim(),
            splitList(models),
            splitList(protocols),
          );
      setStatus(next);
      setNodeURL(String(next.node_url || nodeURL));
      setMessage({ ok: true, text: t("settings.marketNodeSaved") });
    } catch (e) {
      setMessage({ ok: false, text: getErrorMessage(e, t("settings.marketNodeSaveFailed")) });
    } finally {
      setBusy(false);
    }
  };

  const handleEnableViaTunnel = async () => {
    setBusy(true);
    setMessage(null);
    try {
      const next = await cmd.registerMarketNodeViaTunnel(
        "cloudflare",
        splitList(models),
        splitList(protocols),
      );
      setStatus(next);
      setNodeURL(String(next.node_url || ""));
      setMessage({ ok: true, text: t("settings.marketNodeSaved") });
    } catch (e) {
      setMessage({ ok: false, text: getErrorMessage(e, t("settings.marketNodeSaveFailed")) });
    } finally {
      setBusy(false);
    }
  };

  const handleE2EChange = async (required: boolean) => {
    setBusy(true);
    setMessage(null);
    try {
      const next = await cmd.setMarketNodeE2ERequired(required);
      setStatus(next);
      setE2eRequired(Boolean(next.e2e_required));
      setMessage({ ok: true, text: t("settings.marketNodeSaved") });
    } catch (e) {
      setMessage({ ok: false, text: getErrorMessage(e, t("settings.marketNodeSaveFailed")) });
    } finally {
      setBusy(false);
    }
  };

  const handleDisable = async () => {
    setBusy(true);
    setMessage(null);
    try {
      await cmd.disableMarketNode();
      await load();
      setMessage({ ok: true, text: t("settings.marketNodeDisabled") });
    } catch (e) {
      setMessage({ ok: false, text: getErrorMessage(e, t("settings.marketNodeSaveFailed")) });
    } finally {
      setBusy(false);
    }
  };

  const enabled = Boolean(status?.enabled);
  const remote = (status?.remote || {}) as Record<string, any>;
  const remoteStatus = String(remote.status || "");
  const remoteStatusLabel = remoteStatus === "online"
    ? t("settings.marketNodeOnline")
    : remoteStatus === "degraded"
      ? t("settings.marketNodeDegraded")
      : remoteStatus === "offline"
        ? t("settings.marketNodeOffline")
        : "";

  return (
    <>
      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.marketNode")}</h2>
          <p className="hint">{t("settings.marketNodeHint")}</p>
        </div>
        <div className="settings-inline-actions" style={{ marginBottom: 12 }}>
          <span className={`badge ${enabled ? "badge-green" : "badge-gray"}`}>
            {enabled ? t("settings.marketNodeStatusEnabled") : t("settings.marketNodeStatusDisabled")}
          </span>
          {remoteStatusLabel && (
            <span className={`badge ${remoteStatus === "online" ? "badge-green" : remoteStatus === "degraded" ? "badge-yellow" : "badge-red"}`}>
              {remoteStatusLabel}
            </span>
          )}
          <span className="hint" style={{ marginBottom: 0 }}>
            {t("settings.marketNodeListenPort", { port: String(status?.listen_port ?? "-") })}
            {" · "}
            {status?.gateway_running ? t("settings.marketNodeGatewayRunning") : t("settings.marketNodeGatewayStopped")}
          </span>
        </div>
        {enabled && (
          <div className="hint" style={{ marginBottom: 12 }}>
            <div>{t("settings.marketNodeId")}: <code>{String(status?.node_id || remote.node_id || "-")}</code></div>
            <div>{t("settings.marketNodeUrl")}: <code>{String(status?.node_url || remote.node_url || "-")}</code></div>
            {remote.last_seen_at && (
              <div>{t("settings.marketNodeLastSeen")}: {String(remote.last_seen_at)}</div>
            )}
          </div>
        )}
        <div className="form-group">
          <label>{t("settings.marketNodeTransport")}</label>
          <div className="settings-inline-actions">
            <button
              className={transport === "url" ? "btn-primary btn-sm" : "btn-ghost btn-sm"}
              onClick={() => setTransport("url")}
              type="button"
            >
              {t("settings.marketNodeTransportUrl")}
            </button>
            <button
              className={transport === "tunnel" ? "btn-primary btn-sm" : "btn-ghost btn-sm"}
              onClick={() => setTransport("tunnel")}
              type="button"
            >
              {t("settings.marketNodeTransportTunnel")}
            </button>
          </div>
          {transport === "tunnel" && <p className="hint">{t("settings.marketNodeTunnelHint")}</p>}
        </div>
        <div className="form-group">
          <label>{t("settings.marketNodeE2E")}</label>
          <div className="settings-inline-actions">
            <button
              className={!e2eRequired ? "btn-primary btn-sm" : "btn-ghost btn-sm"}
              onClick={() => void handleE2EChange(false)}
              disabled={busy}
              type="button"
            >
              {t("settings.marketNodeE2EOptional")}
            </button>
            <button
              className={e2eRequired ? "btn-primary btn-sm" : "btn-ghost btn-sm"}
              onClick={() => void handleE2EChange(true)}
              disabled={busy}
              type="button"
            >
              {t("settings.marketNodeE2ERequired")}
            </button>
          </div>
          <p className="hint">{t("settings.marketNodeE2EHint")}</p>
          {status?.e2e_pubkey ? (
            <p className="hint">
              {t("settings.marketNodeE2EPubkey")}:{" "}
              <span className="mono">
                {status.e2e_pubkey.slice(0, 12)}…{status.e2e_pubkey.slice(-6)}
              </span>
            </p>
          ) : null}
        </div>
        {transport === "url" && (
          <div className="form-group">
            <label>{t("settings.marketNodeUrlLabel")}</label>
            <input
              className="form-input"
              value={nodeURL}
              onChange={(e) => setNodeURL(e.target.value)}
              placeholder="https://your-node.example.com"
            />
            <p className="hint">{t("settings.marketNodeUrlHint")}</p>
          </div>
        )}
        <div className="form-group">
          <label>{t("settings.marketNodeModels")}</label>
          <input
            className="form-input"
            value={models}
            onChange={(e) => setModels(e.target.value)}
            placeholder="claude-sonnet-4-5, gpt-5"
          />
          <p className="hint">{t("settings.marketNodeModelsHint")}</p>
        </div>
        <div className="form-group">
          <label>{t("settings.marketNodeProtocols")}</label>
          <input
            className="form-input"
            value={protocols}
            onChange={(e) => setProtocols(e.target.value)}
            placeholder="openai-chat, anthropic, openai-responses, gemini"
          />
          <p className="hint">{t("settings.marketNodeProtocolsHint")}</p>
        </div>
        {message && (
          <div className={message.ok ? "form-success" : "form-error"} style={{ marginBottom: 12 }}>
            {message.text}
          </div>
        )}
        <div className="settings-inline-actions">
          <button className="btn-primary btn-sm" onClick={handleEnable} disabled={busy || (transport === "url" && !nodeURL.trim())}>
            {busy ? t("common.loading") : t("settings.marketNodeEnable")}
          </button>
          <button className="btn-secondary btn-sm" onClick={handleEnableViaTunnel} disabled={busy}>
            {busy ? t("common.loading") : t("settings.marketNodeEnableViaTunnel")}
          </button>
          {enabled && (
            <button className="btn-danger btn-sm" onClick={handleDisable} disabled={busy}>
              {t("settings.marketNodeDisable")}
            </button>
          )}
        </div>
      </div>

      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.marketNodeGatewayTitle")}</h2>
          <p className="hint">{t("settings.marketNodeGatewayHint")}</p>
        </div>
        <ul className="hint" style={{ margin: 0, paddingLeft: 20, lineHeight: 1.9 }}>
          <li>{t("settings.marketNodeTip1")}</li>
          <li>{t("settings.marketNodeTip2")}</li>
          <li>{t("settings.marketNodeTip3")}</li>
        </ul>
      </div>
    </>
  );
}
