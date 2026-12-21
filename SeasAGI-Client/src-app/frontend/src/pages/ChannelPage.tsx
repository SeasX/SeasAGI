import { useState, useEffect } from "react";
import { useNavigate } from "react-router-dom";
import { PROVIDER_PRESETS, detectProviderPreset, FORM_PROVIDER_BASE_URLS } from "../utils/providerPresets";
import { useAppStore } from "../stores/appStore";
import * as cmd from "../utils/commands";
import type { ChannelSubscriptionStatus } from "../utils/commands";
import type { Channel } from "../utils/types";
import { useTranslation } from "../i18n";
import { getErrorMessage } from "../utils/errors";
import { validateForm, channelFormSchema } from "../utils/validation";

// formatTokenTTL formats remaining seconds into a readable countdown (P2-6 subscription account status display).
const formatTokenTTL = (sec: number) => {
  if (sec <= 0) return "0s";
  if (sec >= 3600) return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`;
  if (sec >= 60) return `${Math.floor(sec / 60)}m`;
  return `${Math.floor(sec)}s`;
};

const modalityIcon = (m: string) => {
  switch (m) {
    case "chat": return "Chat";
    case "embeddings": return "Embedding";
    case "image": return "Image";
    case "tts": return "TTS";
    case "stt": return "STT";
    default: return "API";
  }
};

export function ChannelPage() {
  const auth = useAppStore((s) => s.auth);
  const channels = useAppStore((s) => s.channels);
  const setChannels = useAppStore((s) => s.setChannels);
  const { t } = useTranslation();

  const [editing, setEditing] = useState<Channel | null>(null);
  const [isNew, setIsNew] = useState(false);
  // UX-4 quick add (用户旅程.12.20): paste one key, the provider is
  // detected or picked from chips, base URL and models come from the
  // preset table — the full form stays one tap away.
  const [quickMode, setQuickMode] = useState(true);
  const [quickKey, setQuickKey] = useState("");
  const [quickPresetId, setQuickPresetId] = useState<string | null>(null);
  const [quickBusy, setQuickBusy] = useState(false);
  const [quickError, setQuickError] = useState("");
  const [validationError, setValidationError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [expandedError, setExpandedError] = useState<string | null>(null);
  const [testing, setTesting] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<{ channelId: string; success: boolean; message: string } | null>(null);
  const [saving, setSaving] = useState(false);
  const navigate = useNavigate();
  const [syncing, setSyncing] = useState(false);
  const [syncingCustom, setSyncingCustom] = useState(false);

  const [showAPIKey, setShowAPIKey] = useState(false);
  const [modelCatalog, setModelCatalog] = useState<Record<string, any>[]>([]);
  // P2-6: subscription (OAuth) token status containing only timestamps and an error summary, never plaintext tokens.
  const [subStatus, setSubStatus] = useState<Record<string, ChannelSubscriptionStatus>>({});
  const [refreshingSub, setRefreshingSub] = useState<string | null>(null);
  const [claudeLoginBusy, setClaudeLoginBusy] = useState(false);
  const [codexLoginBusy, setCodexLoginBusy] = useState(false);
  const [geminiLoginBusy, setGeminiLoginBusy] = useState(false);
  const [antigravityLoginBusy, setAntigravityLoginBusy] = useState(false);
  const [grokLoginBusy, setGrokLoginBusy] = useState(false);
  const [usageBusy, setUsageBusy] = useState(false);
  const [usageResult, setUsageResult] = useState<{ ok: boolean; lines: string[] } | null>(null);
  const [grokLoginMessage, setGrokLoginMessage] = useState<{ ok: boolean; message: string } | null>(null);
  const [antigravityLoginMessage, setAntigravityLoginMessage] = useState<{ ok: boolean; message: string } | null>(null);
  const [geminiLoginMessage, setGeminiLoginMessage] = useState<{ ok: boolean; message: string } | null>(null);
  const [codexLoginMessage, setCodexLoginMessage] = useState<{ ok: boolean; message: string } | null>(null);
  const [claudeLoginMessage, setClaudeLoginMessage] = useState<{ ok: boolean; message: string } | null>(null);
  const [subMessage, setSubMessage] = useState<{ channelId: string; ok: boolean; message: string } | null>(null);

  // Load OAuth token status for subscription channels so the card can show refresh state.
  useEffect(() => {
    const oauthChannels = channels.filter((ch) => ch.auth_type === "oauth" && ch.channel_type !== "platform");
    if (oauthChannels.length === 0) return;
    let cancelled = false;
    (async () => {
      const entries = await Promise.all(
        oauthChannels.map(async (ch) => {
          try {
            return [ch.channel_id, await cmd.getChannelSubscriptionStatus(ch.channel_id)] as const;
          } catch {
            return null;
          }
        })
      );
      if (cancelled) return;
      setSubStatus((prev) => {
        const next = { ...prev };
        for (const entry of entries) {
          if (entry) next[entry[0]] = entry[1];
        }
        return next;
      });
    })();
    return () => { cancelled = true; };
  }, [channels]);

  const handleRefreshSubscription = async (ch: Channel) => {
    setRefreshingSub(ch.channel_id);
    setSubMessage(null);
    try {
      const status = await cmd.refreshChannelSubscriptionToken(ch.channel_id);
      setSubStatus((prev) => ({ ...prev, [ch.channel_id]: status }));
      setSubMessage({ channelId: ch.channel_id, ok: true, message: t("channel.tokenRefreshed") });
    } catch (e: any) {
      setSubMessage({ channelId: ch.channel_id, ok: false, message: e?.message || String(e) });
      try {
        const status = await cmd.getChannelSubscriptionStatus(ch.channel_id);
        setSubStatus((prev) => ({ ...prev, [ch.channel_id]: status }));
      } catch {
        // status refresh is best-effort; the error message above is already shown
      }
    }
    setRefreshingSub(null);
  };

  // Claude subscription login: browser OAuth flow against the saved
  // channel; credentials land in the keychain server-side, the form only
  // ever sees the subscription status.
  const handleClaudeLogin = async () => {
    if (!editing || isNew || !editing.channel_id) {
      setClaudeLoginMessage({ ok: false, message: t("channel.claudeLoginSaveFirst") });
      return;
    }
    setClaudeLoginBusy(true);
    setClaudeLoginMessage(null);
    try {
      const status = await cmd.startClaudeSubscriptionLogin(editing.channel_id);
      setSubStatus((prev) => ({ ...prev, [editing.channel_id]: status }));
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
      const saved = refreshed.find((ch) => ch.channel_id === editing.channel_id);
      if (saved) {
        setEditing({ ...editing, auth_type: "oauth", oauth_token_url: saved.oauth_token_url, oauth_client_id: saved.oauth_client_id });
      }
      setClaudeLoginMessage({ ok: true, message: t("channel.claudeLoginDone") });
    } catch (e: any) {
      setClaudeLoginMessage({ ok: false, message: e?.message || String(e) });
    }
    setClaudeLoginBusy(false);
  };

  // Codex subscription login: same shape as the Claude flow (browser
  // OAuth against the saved channel, credentials land in the keychain).
  const handleCodexLogin = async () => {
    if (!editing || isNew || !editing.channel_id) {
      setCodexLoginMessage({ ok: false, message: t("channel.codexLoginSaveFirst") });
      return;
    }
    setCodexLoginBusy(true);
    setCodexLoginMessage(null);
    try {
      const status = await cmd.startCodexSubscriptionLogin(editing.channel_id);
      setSubStatus((prev) => ({ ...prev, [editing.channel_id]: status }));
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
      const saved = refreshed.find((ch) => ch.channel_id === editing.channel_id);
      if (saved) {
        setEditing({ ...editing, auth_type: "oauth", oauth_token_url: saved.oauth_token_url, oauth_client_id: saved.oauth_client_id });
      }
      setCodexLoginMessage({ ok: true, message: t("channel.codexLoginDone") });
    } catch (e: any) {
      setCodexLoginMessage({ ok: false, message: e?.message || String(e) });
    }
    setCodexLoginBusy(false);
  };

  // Gemini subscription login: same shape; the backend additionally
  // discovers the Code Assist project for enterprise subscriptions.
  const handleGeminiLogin = async (mode: string) => {
    if (!editing || isNew || !editing.channel_id) {
      setGeminiLoginMessage({ ok: false, message: t("channel.geminiLoginSaveFirst") });
      return;
    }
    setGeminiLoginBusy(true);
    setGeminiLoginMessage(null);
    try {
      const status = await cmd.startGeminiSubscriptionLogin(editing.channel_id, mode);
      setSubStatus((prev) => ({ ...prev, [editing.channel_id]: status }));
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
      const saved = refreshed.find((ch) => ch.channel_id === editing.channel_id);
      if (saved) {
        setEditing({ ...editing, auth_type: "oauth", oauth_token_url: saved.oauth_token_url, oauth_client_id: saved.oauth_client_id });
      }
      setGeminiLoginMessage({ ok: true, message: t("channel.geminiLoginDone") });
    } catch (e: any) {
      setGeminiLoginMessage({ ok: false, message: e?.message || String(e) });
    }
    setGeminiLoginBusy(false);
  };

  // Antigravity subscription login: same shape; the backend also
  // discovers the Code Assist project the Antigravity API is scoped to.
  const handleAntigravityLogin = async () => {
    if (!editing || isNew || !editing.channel_id) {
      setAntigravityLoginMessage({ ok: false, message: t("channel.antigravityLoginSaveFirst") });
      return;
    }
    setAntigravityLoginBusy(true);
    setAntigravityLoginMessage(null);
    try {
      const status = await cmd.startAntigravitySubscriptionLogin(editing.channel_id);
      setSubStatus((prev) => ({ ...prev, [editing.channel_id]: status }));
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
      const saved = refreshed.find((ch) => ch.channel_id === editing.channel_id);
      if (saved) {
        setEditing({ ...editing, auth_type: "oauth", oauth_token_url: saved.oauth_token_url, oauth_client_id: saved.oauth_client_id });
      }
      setAntigravityLoginMessage({ ok: true, message: t("channel.antigravityLoginDone") });
    } catch (e: any) {
      setAntigravityLoginMessage({ ok: false, message: e?.message || String(e) });
    }
    setAntigravityLoginBusy(false);
  };

  // Grok subscription login: same shape; xAI rotates the refresh
  // token on every refresh, so the stored token is single-use and
  // the refresher persists each rotated value as it arrives.
  const handleGrokLogin = async () => {
    if (!editing || isNew || !editing.channel_id) {
      setGrokLoginMessage({ ok: false, message: t("channel.grokLoginSaveFirst") });
      return;
    }
    setGrokLoginBusy(true);
    setGrokLoginMessage(null);
    try {
      const status = await cmd.startGrokSubscriptionLogin(editing.channel_id);
      setSubStatus((prev) => ({ ...prev, [editing.channel_id]: status }));
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
      const saved = refreshed.find((ch) => ch.channel_id === editing.channel_id);
      if (saved) {
        setEditing({ ...editing, auth_type: "oauth", oauth_token_url: saved.oauth_token_url, oauth_client_id: saved.oauth_client_id });
      }
      setGrokLoginMessage({ ok: true, message: t("channel.grokLoginDone") });
    } catch (e: any) {
      setGrokLoginMessage({ ok: false, message: e?.message || String(e) });
    }
    setGrokLoginBusy(false);
  };

  // Subscription usage probe: plan windows for the channel being
  // edited (Claude channels only today; the backend explains
  // itself for other vendors).
  const handleCheckUsage = async () => {
    if (!editing || isNew || !editing.channel_id) {
      setUsageResult({ ok: false, lines: [t("channel.usageSaveFirst")] });
      return;
    }
    setUsageBusy(true);
    setUsageResult(null);
    try {
      const usage = await cmd.getSubscriptionUsage(editing.channel_id);
      const lines: string[] = [];
      const render = (label: string, w?: { utilization: number; resets_at?: string }) => {
        if (!w) return;
        const reset = w.resets_at ? ` · ${t("channel.usageResetsAt")} ${new Date(w.resets_at).toLocaleString()}` : "";
        lines.push(`${label}: ${Math.round(w.utilization)}%${reset}`);
      };
      render(t("channel.usageFiveHour"), usage.five_hour);
      render(t("channel.usageSevenDay"), usage.seven_day);
      render(t("channel.usageSevenDaySonnet"), usage.seven_day_sonnet);
      render(t("channel.usageSevenDayFable"), usage.seven_day_fable);
      if (lines.length === 0) {
        lines.push(t("channel.usageEmpty"));
      }
      setUsageResult({ ok: true, lines });
    } catch (e: any) {
      setUsageResult({ ok: false, lines: [e?.message || String(e)] });
    }
    setUsageBusy(false);
  };

  // AI Studio form of Google access: not an OAuth login at all — the
  // form switches to API-key mode with the official Gemini endpoint,
  // and the user pastes their AI Studio key (AIza…) into the key field.
  const handleGeminiAIStudio = () => {
    if (!editing) return;
    setEditing({
      ...editing,
      auth_type: "api_key",
      provider_type: "gemini",
      base_url: "https://generativelanguage.googleapis.com/v1beta",
    });
    setGeminiLoginMessage({ ok: true, message: t("channel.geminiAIStudioHint") });
  };

  // Fetch model catalog from enterprise server for auto-complete (7.2.4)
  useEffect(() => {
    if (!auth.is_logged_in) return;
    let cancelled = false;
    (async () => {
      try {
        const catalog = await cmd.fetchModelCatalog();
        if (!cancelled && catalog && !catalog.some((m) => m.error)) {
          setModelCatalog(catalog);
        }
      } catch {
        // silent fail - catalog not available
      }
    })();
    return () => { cancelled = true; };
  }, [auth.is_logged_in]);

  // Auto-sync platform channels from cloud on mount when logged in
  useEffect(() => {
    if (!auth.is_logged_in) return;
    let cancelled = false;
    (async () => {
      try {
        await cmd.syncPlatformChannels();
        if (!cancelled) {
          const refreshed = await cmd.listChannels();
          setChannels(refreshed);
        }
      } catch {
        // silent fail - channels already loaded from local config
      }
    })();
    return () => { cancelled = true; };
  }, [auth.is_logged_in]);

  const platformChannels = channels.filter((ch) => ch.channel_type === "platform");
  const customChannels = channels.filter((ch) => ch.channel_type !== "platform");
  // Subscription account mode: explicit auth_type wins; legacy data is inferred from the token endpoint (P2-6).
  const editingAuthType: "api_key" | "oauth" =
    editing && (editing.auth_type === "oauth" || (!editing.auth_type && !!editing.oauth_token_url)) ? "oauth" : "api_key";

  const handleTest = async (ch: Channel) => {
    setTesting(ch.channel_id);
    setTestResult(null);
    try {
      const result = await cmd.testChannelDirect(ch.channel_id);
      if (result && result.success) {
        setTestResult({ channelId: ch.channel_id, success: true, message: result.message || "connected" });
      } else {
        setTestResult({ channelId: ch.channel_id, success: false, message: result?.error || "test failed" });
      }
    } catch (e) {
      setTestResult({ channelId: ch.channel_id, success: false, message: String(e) });
    }
    setTesting(null);
  };

  const handleSync = async () => {
    if (!auth.is_logged_in) return;
    setSyncing(true);
    setActionError(null);
    try {
      await cmd.syncPlatformChannels();
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
    } catch (e) {
      setActionError(getErrorMessage(e, t("channel.error")));
    }
    setSyncing(false);
  };

  const handleSyncCustomToCloud = async () => {
    if (!auth.is_logged_in) return;
    setSyncingCustom(true);
    setActionError(null);
    try {
      const customChs = channels.filter((ch: Channel) => ch.channel_type !== "platform");
      const result = await cmd.syncCustomChannelsToCloud(customChs.map((ch: Channel) => ({
        channel_id: ch.channel_id,
        provider_type: ch.provider_type,
        display_name: ch.display_name,
        base_url: ch.base_url,
        models: JSON.stringify(ch.models || []),
        enabled: ch.enabled !== false,
      })));
      console.log("Custom channels synced to cloud:", result);
    } catch (e) {
      setActionError(getErrorMessage(e, t("channel.error")));
    }
    setSyncingCustom(false);
  };

  const openCreate = () => {
    setQuickMode(true);
    setQuickKey("");
    setQuickPresetId(null);
    setQuickError("");
    setValidationError(null);
    setEditing({ channel_id: "", channel_type: "custom", provider_type: "openai", display_name: "", base_url: "", api_key: "", enabled: true, models: [], health_status: "unknown", provider_specific_config: {}, auth_type: "api_key" });
    setIsNew(true);
  };

  const handleQuickSave = async () => {
    const preset = quickPresetId
      ? PROVIDER_PRESETS.find((p) => p.id === quickPresetId) || null
      : detectProviderPreset(quickKey);
    if (!quickKey.trim()) {
      setQuickError(t("channel.quickKeyRequired"));
      return;
    }
    if (!preset) {
      setQuickError(t("channel.quickPickProvider"));
      return;
    }
    setQuickBusy(true);
    setQuickError("");
    try {
      const draft: Channel = {
        channel_id: "",
        channel_type: "custom",
        provider_type: preset.provider_type,
        display_name: preset.label,
        base_url: preset.base_url,
        api_key: quickKey.trim(),
        enabled: true,
        models: [...preset.models],
        health_status: "unknown",
        provider_specific_config: {},
        auth_type: "api_key",
      };
      const newId = await cmd.saveCustomChannel(draft);
      // Best effort: widen the starter list with the models the
      // provider actually serves; failure keeps the preset list.
      try {
        const found = await cmd.discoverModels(newId);
        const ids = (found || []).map((m) => m.model_id).filter(Boolean);
        if (ids.length > 0) {
          const merged = Array.from(new Set([...preset.models, ...ids]));
          await cmd.saveCustomChannel({ ...draft, channel_id: newId, models: merged });
        }
      } catch {
        // keep preset models
      }
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
      setEditing(null);
      setQuickKey("");
      // Immediate health check so the user sees whether the key works.
      try {
        const result = await cmd.testChannelDirect(newId);
        if (result && result.success) {
          setTestResult({ channelId: newId, success: true, message: result.message || "connected" });
        } else {
          setTestResult({ channelId: newId, success: false, message: result?.error || "test failed" });
        }
      } catch {
        // the channel is saved either way; the test is best effort
      }
    } catch (e) {
      setQuickError(getErrorMessage(e, t("channel.error")));
    }
    setQuickBusy(false);
  };

  const handleDelete = async (ch: Channel) => {
    setActionError(null);
    try {
      await cmd.deleteCustomChannel(ch.channel_id);
      setChannels(channels.filter((c) => c.channel_id !== ch.channel_id));
    } catch (e) {
      setActionError(getErrorMessage(e, t("channel.error")));
    }
  };

  const handleSaveEdit = async () => {
    if (!editing) return;
    const v = validateForm(channelFormSchema, editing);
    if (!v.success) {
      setValidationError(Object.values(v.errors).join("; "));
      return;
    }
    setSaving(true);
    setValidationError(null);
    try {
      if (isNew) {
        await cmd.saveCustomChannel(editing);
      } else {
        await cmd.saveCustomChannel(editing);
      }
      setEditing(null);
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
    } catch (e: any) {
      setValidationError(e?.message || String(e));
    }
    setSaving(false);
  };

  const handleTogglePlatformEnabled = async (ch: Channel) => {
    try {
      await cmd.setPlatformChannelEnabled(ch.channel_id, !ch.enabled);
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
    } catch (e: any) {
      setValidationError(e?.message || String(e));
    }
  };

  const handleToggleEnabled = async (ch: Channel) => {
    try {
      await cmd.saveCustomChannel({ ...ch, enabled: !ch.enabled });
      const refreshed = await cmd.listChannels();
      setChannels(refreshed);
    } catch (e: any) {
      setValidationError(e?.message || String(e));
    }
  };

  const handleCopyErrorText = (_ch: Channel, err: string) => {
    navigator.clipboard.writeText(err);
  };

  const handleCopyErrorJSON = (_ch: Channel, err: string) => {
    navigator.clipboard.writeText(JSON.stringify({ error: err, timestamp: new Date().toISOString() }, null, 2));
  };

  const handleCopyErrorMarkdown = (_ch: Channel, err: string) => {
    const md = `### ${t("channel.validationFailedMarkdown")}\n\n\`\`\`json\n${JSON.stringify({ error: err, timestamp: new Date().toISOString() }, null, 2)}\n\`\`\``;
    navigator.clipboard.writeText(md);
  };

  const renderChannelItem = (ch: Channel) => (
    <div key={ch.channel_id} className="channel-item channel-card">
      <div className="channel-card-main">
        <div className="channel-card-content">
          <div className="channel-header">
            <div className="channel-title-row">
              <span className="channel-name">{ch.display_name}</span>
              <span className={`channel-status ${ch.enabled ? "ok" : "off"}`}>
                {ch.enabled ? t("channel.enabled") : t("channel.disabled")}
              </span>
              {ch.enabled && ch.health_status !== "healthy" && (
                <span className="channel-health-warn" title={ch.last_error || t("channel.unavailable")}>
                  {t("channel.unavailable")}
                </span>
              )}
            </div>
            <div className="channel-id-chip">{ch.channel_id}</div>
          </div>
          <div className="channel-meta">
            <span className="channel-provider">{ch.provider_type}</span>
            <span className="channel-models">{t("home.modelCount", { count: ch.models?.length || 0 })}</span>
            {ch.supported_modalities && ch.supported_modalities.length > 0 && (
              <span className="channel-modalities">
                {ch.supported_modalities.map((m) => modalityIcon(m)).join(" ")}
              </span>
            )}
          </div>
          {ch.auth_type === "oauth" && (() => {
            const status = subStatus[ch.channel_id];
            const healthy = !!status && status.cached && !status.needs_refresh && !status.last_error;
            const label = !status
              ? t("channel.tokenUnknown")
              : status.last_error
              ? t("channel.tokenInvalid")
              : !status.cached
              ? t("channel.tokenMissing")
              : status.needs_refresh
              ? t("channel.tokenNeedsRefresh")
              : t("channel.tokenValid");
            return (
              <div className="channel-meta">
                <span className={`channel-status ${healthy ? "ok" : "off"}`}>
                  {t("channel.subscriptionAccount")} · {label}
                </span>
                {status?.cached && status.expires_in_sec > 0 && (
                  <span className="channel-models">{t("channel.tokenExpiresIn", { time: formatTokenTTL(status.expires_in_sec) })}</span>
                )}
                <button
                  className="btn-link"
                  onClick={() => handleRefreshSubscription(ch)}
                  disabled={refreshingSub === ch.channel_id}
                >
                  {refreshingSub === ch.channel_id ? t("channel.refreshing") : t("channel.refreshNow")}
                </button>
                {status?.last_error && <span className="channel-health-warn" title={status.last_error}>{t("channel.tokenInvalid")}</span>}
                {subMessage?.channelId === ch.channel_id && (
                  <span className={`test-result ${subMessage.ok ? "test-ok" : "test-fail"}`}>
                    {subMessage.ok ? "✓" : "✗"} {subMessage.message}
                  </span>
                )}
              </div>
            );
          })()}
          {ch.health_status !== "healthy" && (
            <div className="error-bar">
              <span>{t("channel.unavailable")}</span>
              <button onClick={() => setExpandedError(expandedError === ch.channel_id ? null : ch.channel_id)} className="btn-link">
                {expandedError === ch.channel_id ? t("channel.collapse") : t("channel.detail")}
              </button>
            </div>
          )}
          {expandedError === ch.channel_id && ch.last_error && (
            <div className="error-detail">
              <pre>{ch.last_error}</pre>
              <div className="error-actions">
                <button onClick={() => handleCopyErrorText(ch, ch.last_error!)} className="btn-link">{t("channel.copy")}</button>
                <button onClick={() => handleCopyErrorJSON(ch, ch.last_error!)} className="btn-link">JSON</button>
                <button onClick={() => handleCopyErrorMarkdown(ch, ch.last_error!)} className="btn-link">Markdown</button>
              </div>
            </div>
          )}
        </div>
        <div className="channel-card-side">
          <div className="channel-actions">
            <button onClick={() => handleTest(ch)} disabled={testing === ch.channel_id} className="btn-secondary">
              {testing === ch.channel_id ? t("channel.testing") : t("channel.testConnection")}
            </button>
            {ch.channel_type === "platform" && (
              <button onClick={() => handleTogglePlatformEnabled(ch)} className="btn-secondary">
                {ch.enabled ? t("channel.disable") : t("channel.enable")}
              </button>
            )}
            {ch.channel_type !== "platform" && (
              <>
                <button onClick={() => handleToggleEnabled(ch)} className="btn-secondary">
                  {ch.enabled ? t("channel.disable") : t("channel.enable")}
                </button>
                <button onClick={() => { setEditing(ch); setIsNew(false); }} className="btn-secondary">{t("channel.edit")}</button>
                {ch.provider_specific_config?.free_source !== "token_market" && (
                  <button
                    onClick={() => navigate(`/token-market/create?provider=${encodeURIComponent(ch.provider_type || "")}&base=${encodeURIComponent(ch.base_url || "")}`)}
                    className="btn-secondary"
                  >
                    {t("tokenMarket.sellerShareAction")}
                  </button>
                )}
                <button onClick={() => handleDelete(ch)} className="btn-danger">{t("channel.delete")}</button>
              </>
            )}
          </div>
          {testResult && testResult.channelId === ch.channel_id && (
            <span className={`test-result ${testResult.success ? "test-ok" : "test-fail"}`}>
              {testResult.success ? "✓" : "✗"} {testResult.message}
            </span>
          )}
        </div>
      </div>
    </div>
  );

  return (
    <div className="page channel-page">
      <div className="page-hero">
        <div className="page-hero-head">
          <div className="page-hero-copy">
            <h1>{t("channel.title")}</h1>
            <div className="page-hero-content-row">
              <p className="page-subtitle">{t("channel.pageSubtitle")}</p>
              <div className="hero-metrics">
                <div className="hero-metric-card">
                  <span className="hero-metric-label">{t("channel.platformChannels")}</span>
                  <strong className="hero-metric-value">{platformChannels.length}</strong>
                </div>
                <div className="hero-metric-card">
                  <span className="hero-metric-label">{t("channel.customChannels")}</span>
                  <strong className="hero-metric-value">{customChannels.length}</strong>
                </div>
              </div>
            </div>
          </div>
          <div className="page-hero-actions">
            {auth.is_logged_in && (
              <button onClick={handleSync} disabled={syncing} className="btn-secondary">
                {syncing ? t("channel.syncing") : t("channel.syncPlatform")}
              </button>
            )}
            {auth.is_logged_in && (
              <button onClick={handleSyncCustomToCloud} disabled={syncingCustom} className="btn-secondary">
                {syncingCustom ? t("channel.syncing") : t("channel.syncCustomToCloud")}
              </button>
            )}
            <button
              onClick={openCreate}
              className="btn-primary"
            >
              {t("channel.addChannel")}
            </button>
          </div>
        </div>
      </div>

      {actionError && <div className="error-msg" role="alert">{actionError}</div>}

      {platformChannels.length === 0 && customChannels.length === 0 && (
        <div className="section-card">
          <div className="section-heading">
            <h2>{t("channel.emptyTitle")}</h2>
            <p className="hint">{t("channel.emptyHint")}</p>
          </div>
          <div className="action-bar" style={{ marginTop: 12 }}>
            <button className="btn btn-primary" onClick={() => navigate("/token-market")}>
              {t("channel.emptyFree")}
            </button>
            <button
              className="btn btn-secondary"
              onClick={openCreate}
            >
              {t("channel.emptyOwnKey")}
            </button>
            <button className="btn btn-secondary" onClick={() => navigate("/coding-tools")}>
              {t("channel.emptyTools")}
            </button>
          </div>
        </div>
      )}

      {platformChannels.length > 0 && (
        <div className="channel-group section-card">
          <div className="section-heading">
            <h2>{t("channel.platformChannels")}</h2>
            <p className="hint">{t("channel.platformHint")}</p>
          </div>
          {platformChannels.map(renderChannelItem)}
        </div>
      )}

      <div className="channel-group section-card">
        <div className="section-heading">
          <h2>{t("channel.customChannels")}</h2>
          <p className="hint">{t("channel.customHint")}</p>
        </div>
        {customChannels.length === 0 && <p className="empty-hint">{t("channel.noCustom")}</p>}
        {customChannels.map(renderChannelItem)}
      </div>

      {editing && (
        <div className="modal-overlay" onClick={() => setEditing(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <h2>{isNew ? t("channel.addCustomChannel") : t("channel.editChannel")}</h2>
            {isNew && (
              <div style={{ display: "flex", gap: 8, marginBottom: 12 }}>
                <button type="button" className={quickMode ? "btn-primary btn-sm" : "btn-secondary btn-sm"} onClick={() => setQuickMode(true)}>{t("channel.quickAdd")}</button>
                <button type="button" className={!quickMode ? "btn-primary btn-sm" : "btn-secondary btn-sm"} onClick={() => setQuickMode(false)}>{t("channel.fullForm")}</button>
              </div>
            )}
            {isNew && quickMode ? (
              <div>
                <div className="form-group">
                  <label>{t("channel.quickKeyLabel")}</label>
                  <input
                    type="password"
                    value={quickKey}
                    onChange={(e) => { setQuickKey(e.target.value); setQuickPresetId(null); }}
                    placeholder={t("channel.quickKeyPlaceholder")}
                    autoFocus
                  />
                </div>
                {(() => {
                  const detected = detectProviderPreset(quickKey);
                  const selectedId = quickPresetId || detected?.id || "";
                  return (
                    <>
                      <p className="hint">
                        {detected && !quickPresetId
                          ? t("channel.quickDetected", { provider: detected.label }) + " · " + detected.base_url
                          : t("channel.quickPickProvider")}
                      </p>
                      <div style={{ display: "flex", flexWrap: "wrap", gap: 6, marginBottom: 12 }}>
                        {PROVIDER_PRESETS.filter((p) => p.id !== "cliproxyapi" && p.id !== "ccswitch").map((p) => (
                          <button
                            key={p.id}
                            type="button"
                            className={selectedId === p.id ? "btn-primary btn-sm" : "btn-secondary btn-sm"}
                            onClick={() => setQuickPresetId(p.id)}
                          >
                            {p.label}
                          </button>
                        ))}
                      </div>
                    </>
                  );
                })()}
                {quickError && <div className="error-msg" role="alert">{quickError}</div>}
                <div className="modal-actions">
                  <button onClick={() => setEditing(null)} className="btn-secondary">{t("channel.cancel")}</button>
                  <button onClick={handleQuickSave} disabled={quickBusy || !quickKey.trim()} className="btn-primary">
                    {quickBusy ? t("channel.quickSaving") : t("channel.quickSave")}
                  </button>
                </div>
              </div>
            ) : (
              <>
            
            <div className="form-group">
              <label>{t("channel.channelName")}</label>
              <input value={editing.display_name} onChange={(e) => setEditing({ ...editing, display_name: e.target.value })} placeholder={t("channel.channelNamePlaceholder")} />
            </div>

            <div className="form-group">
              <label>{t("channel.providerType")}</label>
              <select value={editing.provider_type} onChange={(e) => {
                const nextType = e.target.value;
                const presetUrl = FORM_PROVIDER_BASE_URLS[nextType];
                const knownUrls = Object.values(FORM_PROVIDER_BASE_URLS);
                const base_url = presetUrl && (!editing.base_url || knownUrls.includes(editing.base_url)) ? presetUrl : editing.base_url;
                setEditing({ ...editing, provider_type: nextType, base_url });
              }}>
                <option value="openai">OpenAI</option>
                <option value="azure_openai">Azure OpenAI</option>
                <option value="anthropic">Anthropic</option>
                <option value="gemini">Google Gemini</option>
                <option value="openrouter">OpenRouter</option>
                <option value="deepseek">DeepSeek</option>
                <option value="mistral">Mistral AI</option>
                <option value="qwen">Qwen (Alibaba Cloud)</option>
                <option value="bailian">{t("channel.providerBailian")}</option>
                <option value="minimax">MiniMax</option>
                <option value="moonshot">Moonshot AI (Kimi)</option>
                <option value="zhipu">Zhipu AI (GLM)</option>
                <option value="xiaomi">Xiaomi MiMo</option>
                <option value="custom">Custom</option>
              </select>
            </div>

            <div className="form-group">
              <label>{t("channel.credentialMode")}</label>
              <select
                value={editingAuthType}
                onChange={(e) => {
                  const mode = e.target.value;
                  if (mode === "oauth") {
                    setEditing({ ...editing, auth_type: "oauth" });
                  } else {
                    // Clear OAuth fields when switching back to API Key: explicit mode prevents the backend from restoring old subscription credentials from the keychain.
                    setEditing({
                      ...editing,
                      auth_type: "api_key",
                      oauth_token_url: "",
                      oauth_client_id: "",
                      oauth_refresh_token: "",
                      oauth_client_secret: "",
                    });
                  }
                }}
              >
                <option value="api_key">{t("channel.credentialApiKey")}</option>
                <option value="oauth">{t("channel.credentialOAuth")}</option>
              </select>
            </div>

            {editingAuthType === "oauth" && (
              <>
                <div className="form-group">
                  <button type="button" className="btn-secondary" disabled={claudeLoginBusy} onClick={handleClaudeLogin}>
                    {claudeLoginBusy ? t("channel.claudeLoginBusy") : t("channel.claudeLogin")}
                  </button>
                  {isNew && <p className="hint" style={{ fontSize: 12 }}>{t("channel.claudeLoginSaveFirst")}</p>}
                  {claudeLoginMessage && (
                    <p className="hint" style={{ fontSize: 12, color: claudeLoginMessage.ok ? undefined : "var(--danger, #c0392b)" }}>{claudeLoginMessage.message}</p>
                  )}
                </div>
                <div className="form-group">
                  <button type="button" className="btn-secondary" disabled={codexLoginBusy} onClick={handleCodexLogin}>
                    {codexLoginBusy ? t("channel.codexLoginBusy") : t("channel.codexLogin")}
                  </button>
                  {isNew && <p className="hint" style={{ fontSize: 12 }}>{t("channel.codexLoginSaveFirst")}</p>}
                  {codexLoginMessage && (
                    <p className="hint" style={{ fontSize: 12, color: codexLoginMessage.ok ? undefined : "var(--danger, #c0392b)" }}>{codexLoginMessage.message}</p>
                  )}
                </div>
                <div className="form-group">
                  <label>{t("channel.geminiModeLabel")}</label>
                  <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                    <button type="button" className="btn-secondary" disabled={geminiLoginBusy} onClick={() => handleGeminiLogin("google_one")}>
                      {geminiLoginBusy ? t("channel.geminiLoginBusy") : t("channel.geminiModeOne")}
                    </button>
                    <button type="button" className="btn-secondary" disabled={geminiLoginBusy} onClick={() => handleGeminiLogin("code_assist")}>
                      {t("channel.geminiModeCodeAssist")}
                    </button>
                    <button type="button" className="btn-secondary" onClick={handleGeminiAIStudio}>
                      {t("channel.geminiModeAIStudio")}
                    </button>
                  </div>
                  {isNew && <p className="hint" style={{ fontSize: 12 }}>{t("channel.geminiLoginSaveFirst")}</p>}
                  {geminiLoginMessage && (
                    <p className="hint" style={{ fontSize: 12, color: geminiLoginMessage.ok ? undefined : "var(--danger, #c0392b)" }}>{geminiLoginMessage.message}</p>
                  )}
                </div>
                <div className="form-group">
                  <button type="button" className="btn-secondary" disabled={antigravityLoginBusy} onClick={handleAntigravityLogin}>
                    {antigravityLoginBusy ? t("channel.antigravityLoginBusy") : t("channel.antigravityLogin")}
                  </button>
                  {isNew && <p className="hint" style={{ fontSize: 12 }}>{t("channel.antigravityLoginSaveFirst")}</p>}
                  {antigravityLoginMessage && (
                    <p className="hint" style={{ fontSize: 12, color: antigravityLoginMessage.ok ? undefined : "var(--danger, #c0392b)" }}>{antigravityLoginMessage.message}</p>
                  )}
                </div>
                <div className="form-group">
                  <button type="button" className="btn-secondary" disabled={grokLoginBusy} onClick={handleGrokLogin}>
                    {grokLoginBusy ? t("channel.grokLoginBusy") : t("channel.grokLogin")}
                  </button>
                  {isNew && <p className="hint" style={{ fontSize: 12 }}>{t("channel.grokLoginSaveFirst")}</p>}
                  {grokLoginMessage && (
                    <p className="hint" style={{ fontSize: 12, color: grokLoginMessage.ok ? undefined : "var(--danger, #c0392b)" }}>{grokLoginMessage.message}</p>
                  )}
                </div>
                <div className="form-group">
                  <button type="button" className="btn-secondary" disabled={usageBusy} onClick={handleCheckUsage}>
                    {usageBusy ? t("channel.usageBusy") : t("channel.usageBtn")}
                  </button>
                  {usageResult && usageResult.lines.map((line, i) => (
                    <p key={i} className="hint" style={{ fontSize: 12, color: usageResult.ok ? undefined : "var(--danger, #c0392b)" }}>{line}</p>
                  ))}
                </div>
                <div className="form-row">
                  <div className="form-group">
                    <label>{t("channel.oauthTokenUrl")}</label>
                    <input
                      value={editing.oauth_token_url || ""}
                      onChange={(e) => setEditing({ ...editing, oauth_token_url: e.target.value })}
                      placeholder="https://provider.example.com/oauth/token"
                    />
                  </div>
                  <div className="form-group">
                    <label>{t("channel.oauthClientId")}</label>
                    <input
                      value={editing.oauth_client_id || ""}
                      onChange={(e) => setEditing({ ...editing, oauth_client_id: e.target.value })}
                    />
                  </div>
                </div>
                <div className="form-group">
                  <label>{t("channel.oauthRefreshToken")}</label>
                  <input
                    type="password"
                    value={editing.oauth_refresh_token || ""}
                    onChange={(e) => setEditing({ ...editing, oauth_refresh_token: e.target.value })}
                    placeholder={t("channel.oauthKeepPlaceholder")}
                  />
                </div>
                <div className="form-group">
                  <label>{t("channel.oauthClientSecret")}</label>
                  <input
                    type="password"
                    value={editing.oauth_client_secret || ""}
                    onChange={(e) => setEditing({ ...editing, oauth_client_secret: e.target.value })}
                    placeholder={t("channel.oauthKeepPlaceholder")}
                  />
                </div>
                <p className="hint" style={{ marginTop: -4, fontSize: 12 }}>{t("channel.oauthHint")}</p>
              </>
            )}

            <div className="form-group">
              <label>{t("channel.baseUrl")}</label>
              <input value={editing.base_url} onChange={(e) => setEditing({ ...editing, base_url: e.target.value })} />
            </div>

            <div className="form-group">
              <label>{t("channel.apiKey")}</label>
              <div className="api-key-row">
                <input type={showAPIKey ? "text" : "password"} value={editing.api_key || ""} onChange={(e) => setEditing({ ...editing, api_key: e.target.value })} placeholder={t("channel.apiKeyPlaceholder")} />
                <button type="button" className="btn-text" onClick={() => setShowAPIKey(!showAPIKey)} style={{ fontSize: 13, padding: "6px 10px", whiteSpace: "nowrap" }}>{showAPIKey ? t("channel.hide") : t("channel.show")}</button>
              </div>
            </div>

            <div className="form-group">
              <label>{t("channel.apiKeys")}</label>
              <textarea
                value={(editing.api_keys || []).join("\n")}
                onChange={(e) => setEditing({ ...editing, api_keys: e.target.value.split("\n") })}
                placeholder={t("channel.apiKeysPlaceholder")}
                rows={4}
              />
            </div>

            <div className="form-group">
              <label>{t("channel.models")}</label>
              <textarea
                value={(editing.models || []).join("\n")}
                onChange={(e) => setEditing({ ...editing, models: e.target.value.split("\n").map(s => s.trim()).filter(Boolean) })}
                placeholder={t("channel.modelsPlaceholder")}
                rows={5}
              />
              <p className="hint" style={{ marginTop: 4, fontSize: 12 }}>
                {t("channel.modelsHint")}
              </p>
              {modelCatalog.length > 0 && editing.provider_type && editing.provider_type !== "custom" && (() => {
                const providerModels = modelCatalog.filter((m) => {
                  const mp = (m.provider || m.category || "").toLowerCase();
                  const pt = editing.provider_type.toLowerCase();
                  return mp === pt || (pt === "qwen" && (mp === "alibaba" || mp === "qwen")) ||
                         (pt === "bailian" && (mp === "alibaba" || mp === "bailian")) ||
                         (pt === "gemini" && mp === "google") ||
                         (pt === "azure_openai" && mp === "openai");
                });
                if (providerModels.length === 0) return null;
                const currentModels = new Set(editing.models || []);
                const unselected = providerModels.filter((m) => !currentModels.has(m.model_id));
                return (
                  <div style={{ marginTop: 6, padding: "8px 10px", background: "var(--bg-surface, #f5f5f5)", borderRadius: 6, fontSize: 12 }}>
                    <div style={{ fontWeight: 600, marginBottom: 4 }}>
                      {t("channel.catalogSuggestion") || "Catalog models for this provider:"} ({providerModels.length})
                    </div>
                    <div style={{ display: "flex", flexWrap: "wrap", gap: 4 }}>
                      {providerModels.slice(0, 12).map((m) => {
                        const selected = currentModels.has(m.model_id);
                        return (
                          <button
                            key={m.model_id}
                            type="button"
                            onClick={() => {
                              const models = editing.models || [];
                              if (selected) {
                                setEditing({ ...editing, models: models.filter((id) => id !== m.model_id) });
                              } else {
                                setEditing({ ...editing, models: [...models, m.model_id] });
                              }
                            }}
                            style={{
                              padding: "2px 8px", borderRadius: 4, fontSize: 11, cursor: "pointer",
                              border: selected ? "1px solid var(--accent, #22C55E)" : "1px solid var(--border-subtle, #ccc)",
                              background: selected ? "rgba(34,197,94,0.1)" : "transparent",
                              color: selected ? "var(--accent, #22C55E)" : "inherit",
                            }}
                          >
                            {m.display_name || m.model_id}
                          </button>
                        );
                      })}
                    </div>
                    {unselected.length > 0 && (
                      <button
                        type="button"
                        onClick={() => {
                          const models = editing.models || [];
                          const newModels = [...new Set([...models, ...unselected.map((m) => m.model_id)])];
                          setEditing({ ...editing, models: newModels });
                        }}
                        style={{ marginTop: 6, fontSize: 11, padding: "3px 10px", cursor: "pointer" }}
                        className="btn-text"
                      >
                        + {t("channel.addAllCatalog") || "Add all catalog models"} ({unselected.length})
                      </button>
                    )}
                  </div>
                );
              })()}
            </div>

            <div className="form-group">
              <label>{t("channel.modelsApi")}</label>
              <div className="api-key-row">
                <input
                  value={editing.provider_specific_config?.models_api_url || ""}
                  onChange={(e) => setEditing({ ...editing, provider_specific_config: { ...editing.provider_specific_config, models_api_url: e.target.value } })}
                  placeholder={"https://api.openai.com/v1/models"}
                />
                <button
                  type="button"
                  className="btn-secondary btn-sm"
                  onClick={async () => {
                    const modelsUrl = editing.provider_specific_config?.models_api_url || "";
                    const baseURL = editing.base_url || "";
                    const apiKey = editing.api_key || (editing.api_keys && editing.api_keys[0]) || "";
                    if (!modelsUrl && !baseURL) return;
                    try {
                      const result = await cmd.discoverModelsFromURL(
                        modelsUrl || baseURL + "/models",
                        apiKey
                      );
                      if (result.models && result.models.length > 0) {
                        setEditing({ ...editing, models: result.models });
                      }
                    } catch (e) {
                      setValidationError(getErrorMessage(e, t("channel.error")));
                    }
                  }}
                  style={{ whiteSpace: "nowrap" }}
                >
                  {t("channel.fetchModels")}
                </button>
              </div>
            </div>

            <div className="form-group">
              <label>{t("channel.maxRetries")}</label>
              <input type="number" min={0} max={10} value={editing.retry_config?.max_retries ?? 3} onChange={(e) => setEditing({ ...editing, retry_config: { ...editing.retry_config, max_retries: parseInt(e.target.value) || 3, initial_backoff_ms: editing.retry_config?.initial_backoff_ms ?? 1000, max_backoff_ms: editing.retry_config?.max_backoff_ms ?? 30000, jitter: editing.retry_config?.jitter ?? true } })} />
            </div>

            {editing.provider_type === "azure_openai" && (
              <div className="form-row">
                <div className="form-group">
                  <label>deployment_name</label>
                  <input value={editing.provider_specific_config?.deployment_name || ""} onChange={(e) => setEditing({ ...editing, provider_specific_config: { ...editing.provider_specific_config, deployment_name: e.target.value } })} />
                </div>
                <div className="form-group">
                  <label>api_version</label>
                  <input value={editing.provider_specific_config?.api_version || ""} onChange={(e) => setEditing({ ...editing, provider_specific_config: { ...editing.provider_specific_config, api_version: e.target.value } })} />
                </div>
              </div>
            )}

            {editing.provider_type === "anthropic" && (
              <div className="form-group">
                <label>anthropic_version</label>
                <input value={editing.provider_specific_config?.anthropic_version || ""} onChange={(e) => setEditing({ ...editing, provider_specific_config: { ...editing.provider_specific_config, anthropic_version: e.target.value } })} />
              </div>
            )}

            <div className="modal-actions">
              <button onClick={() => setEditing(null)} className="btn-secondary">{t("channel.cancel")}</button>
              <button onClick={handleSaveEdit} disabled={saving} className="btn-primary">
                {saving ? (isNew ? t("channel.addingValidating") : t("channel.savingValidating")) : (isNew ? t("channel.addAndValidate") : t("channel.saveAndValidate"))}
              </button>
            </div>
            {validationError && (
              <div className="error-detail">
                <pre>{validationError}</pre>
                <div className="error-actions">
                  <button onClick={() => handleCopyErrorText(editing, validationError)} className="btn-link">{t("channel.copy")}</button>
                  <button onClick={() => handleCopyErrorJSON(editing, validationError)} className="btn-link">JSON</button>
                  <button onClick={() => handleCopyErrorMarkdown(editing, validationError)} className="btn-link">Markdown</button>
                </div>
              </div>
            )}
              </>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
