import { useState, useRef, useEffect } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import { useTranslation } from "../i18n";
import {
  chatCompletionStream, cancelChatCompletion,
  imageGeneration, imageGenerationForChannel,
  listChannels, getRuntimeStatus, listModelCombos, fetchActiveGrants,
} from "../utils/commands";
import type { Channel, ModelCombo } from "../utils/types";
import type { ActiveGrant } from "../utils/commands";
import { EventsOn } from "../../wailsjs/runtime/runtime";

type PlaygroundMode = "text" | "image";

// Matches backend config.MarketGrantChannelPrefix: grant://{grant_id}
const GRANT_CHANNEL_PREFIX = "grant://";

// Text session persistence: keep only the most recent messages to avoid unbounded localStorage growth
const SESSION_KEY = "seasagi-playground-session";
const MAX_PERSISTED = 60;

interface ChatMessage {
  role: "user" | "assistant";
  content: string;
  id?: string;
  ts?: string;
  // failed marks placeholder messages for failed requests: display only, excluded from the next request context
  failed?: boolean;
  // streaming indicates incremental content is still being received
  streaming?: boolean;
  // requestId matches backend playground:stream events
  requestId?: string;
  model?: string;
  channel?: string;
  // code is the gateway's structured error code (e.g. grant_exhausted), used to show the renewal entry point
  code?: string;
  // curl is the reproduction command from the done event (credentials replaced with env placeholders)
  curl?: string;
}

interface ImageResult {
  url?: string;
  b64_json?: string;
  revised_prompt?: string;
}

function loadSession(): ChatMessage[] {
  try {
    const raw = window.localStorage.getItem(SESSION_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed
      .filter((m: any) => typeof m?.content === "string" && (m.role === "user" || m.role === "assistant"))
      .slice(-MAX_PERSISTED)
      .map((m: any) => ({ ...m, streaming: false, requestId: undefined }));
  } catch {
    return [];
  }
}

// M4.2 scenario-adaptive rendering: code blocks + images + plain text, zero dependency (no markdown lib)
function MessageContent({ content }: { content: string }) {
  const { t } = useTranslation();
  const parts: React.ReactNode[] = [];
  // Match ```lang ... ``` code blocks and ![alt](url) images; output everything else as-is
  const re = /```(\w*)\n?([\s\S]*?)```|!\[([^\]]*)\]\(([^)]+)\)/g;
  let last = 0;
  let key = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(content))) {
    if (m.index > last) parts.push(<span key={key++}>{content.slice(last, m.index)}</span>);
    if (m[2] !== undefined) {
      parts.push(
        <div key={key++} className="curl-command-block">
          <div style={{ display: "flex", justifyContent: "space-between", marginBottom: 4 }}>
            <span className="text-muted">{m[1] || "code"}</span>
            <button className="btn-link" onClick={() => { navigator.clipboard?.writeText(m![2]).catch(() => {}); }}>
              {t("playground.copyCode")}
            </button>
          </div>
          <pre style={{ margin: 0 }}><code>{m[2]}</code></pre>
        </div>
      );
    } else {
      parts.push(<img key={key++} src={m[4]} alt={m[3]} style={{ maxWidth: "100%", borderRadius: 8, display: "block" }} />);
    }
    last = re.lastIndex;
  }
  if (last < content.length) parts.push(<span key={key++}>{content.slice(last)}</span>);
  return <>{parts}</>;
}

export function PlaygroundPage() {
  const { t } = useTranslation();
  const location = useLocation();
  const navigate = useNavigate();
  // The dismissal persists across visits: this hint is a one-time
  // nudge for users who just got their first reply through.
  const [connectHintDismissed, setConnectHintDismissed] = useState(() => {
    try {
      return localStorage.getItem("seasagi.playground.connectHintDismissed") === "1";
    } catch {
      return false;
    }
  });
  const dismissConnectHint = () => {
    setConnectHintDismissed(true);
    try {
      localStorage.setItem("seasagi.playground.connectHintDismissed", "1");
    } catch {
      // Private-mode storage failures just lose persistence.
    }
  };

  const [mode, setMode] = useState<PlaygroundMode>("text");

  // Shared state
  const [channels, setChannels] = useState<Channel[]>([]);
  const [combos, setCombos] = useState<ModelCombo[]>([]);
  // R2-3: pick a Token Market subscription directly in Playground (grant:// virtual channel)
  const [grants, setGrants] = useState<ActiveGrant[]>([]);
  const [gatewayRunning, setGatewayRunning] = useState(false);
  const [selectedChannel, setSelectedChannel] = useState("auto");
  const [selectedModel, setSelectedModel] = useState("auto");
  const [selectedCombo, setSelectedCombo] = useState("");

  // Text mode state
  const [messages, setMessages] = useState<ChatMessage[]>(loadSession);
  const [input, setInput] = useState("");
  const [loading, setLoading] = useState(false);
  const [systemPrompt, setSystemPrompt] = useState("");
  const [paramsOpen, setParamsOpen] = useState(false);
  const [temperature, setTemperature] = useState("");
  const [maxTokens, setMaxTokens] = useState("");
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const messagesRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  // stickRef: auto-scroll only while the user is already near the bottom,
  // so streaming output never yanks them away from reading history.
  const stickRef = useRef(true);
  const [copiedId, setCopiedId] = useState<string | null>(null);
  // sessionRef is incremented to detect "clear session": stale results are not written back after clearing, preventing messages from reappearing
  const sessionRef = useRef(0);
  // requestIdRef stores the current streaming request id for the stop button
  const requestIdRef = useRef<string | null>(null);

  // Image mode state
  const [imagePrompt, setImagePrompt] = useState("");
  const [imageSize, setImageSize] = useState("1024x1024");
  const [imageCount, setImageCount] = useState(1);
  const [imageResults, setImageResults] = useState<ImageResult[]>([]);
  const [imageLoading, setImageLoading] = useState(false);
  const [imageError, setImageError] = useState("");
  const imagePromptRef = useRef<HTMLTextAreaElement>(null);

  // In image mode prefer channels that declare the image modality; fall back to all models if none declare it
  const modelSet = (() => {
    const need = mode === "image" ? "image" : "";
    const all: string[] = [];
    for (const ch of channels) {
      if (!ch.enabled || !ch.models) continue;
      if (need && ch.supported_modalities?.length && !ch.supported_modalities.includes(need)) continue;
      for (const m of ch.models) all.push(m);
    }
    let unique = Array.from(new Set(all)).sort();
    if (need && unique.length === 0) {
      const fallback: string[] = [];
      for (const ch of channels) {
        if (ch.enabled && ch.models) for (const m of ch.models) fallback.push(m);
      }
      unique = Array.from(new Set(fallback)).sort();
    }
    return unique;
  })();

  useEffect(() => {
    (async () => {
      try {
        // Use runtime state to check whether the gateway is actually listening; GetLocalAccessTokenStatus auto-creates a token when missing,
        // making "running" almost always true and the warning banner meaningless.
        const status = await getRuntimeStatus();
        setGatewayRunning(status.gateway_running);
      } catch {}
    })();
    (async () => {
      try {
        const channelList = await listChannels();
        setChannels(channelList);
      } catch {}
    })();
    (async () => {
      try {
        const comboList = await listModelCombos();
        setCombos(comboList);
      } catch {}
    })();
    (async () => {
      // Fail silently when signed out or the network fails: the subscription dropdown only appears when data is available.
      try {
        const grantList = await fetchActiveGrants();
        setGrants(grantList || []);
      } catch {}
    })();
  }, []);

  // UX-6 (用户旅程.12.20): arriving from the home start card with
  // ?model= preselects that model and the first enabled channel that
  // serves it, so "try one sentence" needs no setup at all.
  const preselectDone = useRef(false);
  useEffect(() => {
    if (preselectDone.current || channels.length === 0) return;
    preselectDone.current = true;
    const wanted = new URLSearchParams(location.search).get("model");
    if (!wanted) return;
    const carrier = channels.find((ch) => ch.enabled && (ch.models || []).includes(wanted));
    if (carrier) {
      setSelectedChannel(carrier.channel_id);
      setSelectedModel(wanted);
    }
  }, [channels, location.search]);

  // UX-6: once a reply has actually come back through a channel, offer
  // the next step — wire this channel into the user's coding tool.
  // Only a success from THIS visit counts: restored history would
  // otherwise re-show the hint on every visit, to exactly the users
  // who already finished the journey.
  const successCount = messages.filter(
    (m) => m.role === "assistant" && !m.failed && !m.streaming && (m.content || "").trim().length > 0
  ).length;
  const successBaseline = useRef<number | null>(null);
  if (successBaseline.current === null) {
    successBaseline.current = successCount;
  }
  const hasSuccessfulReply = successCount > successBaseline.current;

  // Map subscription error codes to readable text; fall back to the backend message for unknown codes (R1-1).
  const localizeStreamError = (code: string | undefined, fallback?: string) => {
    if (code) {
      const key = `playground.error.${code}`;
      const msg = t(key);
      if (msg && msg !== key) return msg;
    }
    return fallback || t("playground.requestFailed");
  };

  // Subscribe to backend streaming events: append incremental content to the matching message by requestId
  useEffect(() => {
    let off: (() => void) | undefined;
    try {
      off = EventsOn("playground:stream", (evt: any) => {
        const { request_id, delta, done, error, code, curl } = evt || {};
        if (!request_id) return;
        setMessages((prev) => prev.map((m) => {
          if (m.requestId !== request_id) return m;
          if (error) return { ...m, content: m.content || localizeStreamError(code, String(error)), failed: true, streaming: false, code, curl: curl || m.curl };
          if (delta) return { ...m, content: m.content + delta };
          if (done) return { ...m, streaming: false, curl: curl || m.curl };
          return m;
        }));
        if (done || error) {
          requestIdRef.current = null;
          setLoading(false);
        }
      });
    } catch {
      // Non-Wails environments (e.g. browser preview) have no event channel; just ignore.
    }
  
  return () => { if (off) off(); };
  }, []);

  // Persist text sessions (streaming messages are written after completion)
  useEffect(() => {
    try {
      const persistable = messages.filter((m) => !m.streaming).slice(-MAX_PERSISTED)
        .map(({ streaming: _s, requestId: _r, ...rest }) => rest);
      window.localStorage.setItem(SESSION_KEY, JSON.stringify(persistable));
    } catch {}
  }, [messages]);

  useEffect(() => {
    if (stickRef.current) {
      messagesEndRef.current?.scrollIntoView({ behavior: "smooth" });
    }
  }, [messages]);

  // Return focus to the composer when a reply finishes, so typing the
  // follow-up needs no extra click.
  const wasLoadingRef = useRef(false);
  useEffect(() => {
    if (wasLoadingRef.current && !loading && mode === "text") {
      inputRef.current?.focus();
    }
    wasLoadingRef.current = loading;
  }, [loading, mode]);

  const handleMessagesScroll = () => {
    const el = messagesRef.current;
    if (!el) return;
    stickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  };

  const handleCopyMessage = (msg: ChatMessage) => {
    try {
      navigator.clipboard?.writeText(msg.content).catch(() => {});
      setCopiedId(msg.id || null);
      window.setTimeout(() => setCopiedId((cur) => (cur === msg.id ? null : cur)), 1500);
    } catch {}
  };

  // R2-3: whether the selected channel is a Token Market subscription virtual channel
  const selectedGrant = selectedChannel.startsWith(GRANT_CHANNEL_PREFIX)
    ? grants.find((g) => GRANT_CHANNEL_PREFIX + g.grant_id === selectedChannel)
    : undefined;
  const grantChannelModels = (selectedGrant?.models || []).map((m) => m.model_id).filter(Boolean);

  const availableModels = selectedGrant
    ? grantChannelModels
    : selectedChannel === "auto"
      ? modelSet
      : (() => {
          const ch = channels.find(c => c.channel_id === selectedChannel);
          // Copy before sorting: sort() mutates the model arrays inside channels in place
          return ch?.models ? [...ch.models].sort() : [];
        })();

  const nowLabel = () => new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  const newId = () => `m_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;

  // ── Text mode handlers ──
  const handleSend = async () => {
    await sendText(input);
  };

  const sendText = async (raw: string) => {
    const text = raw.trim();
    if (!text || loading) return;
    stickRef.current = true;

    const session = sessionRef.current;
    const userMsg: ChatMessage = { role: "user", content: text, ts: nowLabel(), id: newId() };
    const assistantId = newId();
    setMessages(prev => [...prev, userMsg, { role: "assistant", content: "", ts: nowLabel(), id: assistantId, streaming: true }]);
    setInput("");
    setLoading(true);

    try {
      // Failed placeholder messages are display-only and excluded from the next request context
      const payload = [...messages, userMsg].filter((m) => !m.failed).map((m) => ({ role: m.role, content: m.content }));
      const useCombo = selectedCombo !== "" ? combos.find(c => c.name === selectedCombo) : null;
      const model = useCombo ? (useCombo.steps?.[0]?.model || "gpt-4o") : (selectedModel === "auto" ? (grantChannelModels[0] || "gpt-4o") : selectedModel);
      // Pass the Combo name as model directly to the local gateway for resolution
      const requestModel = useCombo ? useCombo.name : model;
      const useChannel = selectedChannel !== "auto" ? selectedChannel : null;
      const channelLabel = useChannel
        ? (selectedGrant
            ? `Grant ${selectedGrant.grant_id.slice(0, 12)}`
            : channels.find(c => c.channel_id === useChannel)?.display_name || useChannel)
        : "";

      const reqId = await chatCompletionStream(payload, requestModel, useChannel || "", {
        system_prompt: systemPrompt.trim() || undefined,
        temperature: temperature.trim() ? Number(temperature) : undefined,
        max_tokens: maxTokens.trim() ? Number(maxTokens) : undefined,
      });

      // Session was cleared before the request returned: cancel to avoid writing results into the old session
      if (sessionRef.current !== session) {
        await cancelChatCompletion(reqId);
        return;
      }
      requestIdRef.current = reqId;
      setMessages(prev => prev.map(m => m.id === assistantId ? { ...m, requestId: reqId, model: requestModel, channel: channelLabel || undefined } : m));
    } catch (err: any) {
      setMessages(prev => prev.map(m => m.id === assistantId
        ? { ...m, content: err?.message || t("playground.requestFailed"), failed: true, streaming: false }
        : m));
      setLoading(false);
    }
  };

  const handleStop = async () => {
    const id = requestIdRef.current;
    if (id) {
      try { await cancelChatCompletion(id); } catch {}
    }
    requestIdRef.current = null;
    setMessages(prev => prev.map(m => (m.streaming ? { ...m, streaming: false } : m)));
    setLoading(false);
  };

  const handleClear = () => {
    sessionRef.current += 1;
    setMessages([]);
    try { window.localStorage.removeItem(SESSION_KEY); } catch {}
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); handleSend(); }
  };

  // ── Image mode handlers ──
  const handleImageGenerate = async () => {
    const prompt = imagePrompt.trim();
    if (!prompt || imageLoading) return;
    setImageLoading(true);
    setImageError("");
    try {
      const params: Record<string, any> = { size: imageSize, n: imageCount };
      // Subscription channels support chat only; image generation falls back to the gateway's default route.
      const useChannel = selectedChannel !== "auto" && !selectedChannel.startsWith(GRANT_CHANNEL_PREFIX) ? selectedChannel : null;
      const model = selectedModel === "auto" ? "dall-e-3" : selectedModel;
      const result = useChannel
        ? await imageGenerationForChannel(useChannel, prompt, model, params)
        : await imageGeneration(prompt, model, params);

      const status = typeof result._gateway_status === "number"
        ? result._gateway_status
        : typeof result._status_code === "number" ? result._status_code : undefined;
      if (status !== undefined && status >= 400) {
        const detail = typeof result.error === "string" ? result.error : result.error?.message;
        setImageError(detail || `HTTP ${status}`);
      } else if (result.data && Array.isArray(result.data)) {
        const imgs: ImageResult[] = result.data.map((d: any) => ({ url: d.url, b64_json: d.b64_json, revised_prompt: d.revised_prompt }));
        setImageResults(prev => [...imgs, ...prev]);
      } else {
        setImageError(t("playground.image.noResults"));
      }
    } catch (err: any) {
      setImageError(err.message);
    } finally {
      setImageLoading(false);
    }
  };

  const removeImage = (index: number) => {
    setImageResults(prev => prev.filter((_, i) => i !== index));
  };

  // Video generation has no endpoint on the local gateway, so the tab is explicitly disabled (connect a video-capable channel directly to test)
  const modeTabs: { key: PlaygroundMode | "video"; label: string; icon: string; disabled?: boolean }[] = [
    { key: "text", label: t("playground.mode.text"), icon: "💬" },
    { key: "image", label: t("playground.mode.image"), icon: "🖼" },
    { key: "video", label: t("playground.mode.video"), icon: "🎬", disabled: true },
  ];

  // Shared composer controls: the mode switch and the channel/model/combo
  // selects live in the control row under the input, in both modes.
  const modeTabsEl = (
    <div className="playground-mode-tabs compact">
      {modeTabs.map(tab => (
        <button
          key={tab.key}
          className={`playground-mode-tab ${mode === tab.key ? "active" : ""}`}
          onClick={() => { if (!tab.disabled && tab.key !== "video") setMode(tab.key as PlaygroundMode); }}
          disabled={tab.disabled}
          title={tab.disabled ? t("playground.video.disabled") : undefined}
        >
          <span className="playground-mode-icon">{tab.icon}</span>
          <span>{tab.label}</span>
        </button>
      ))}
    </div>
  );

  const comboSelectEl = (
    <select
      value={selectedCombo}
      onChange={(e) => {
        setSelectedCombo(e.target.value);
        if (e.target.value) { setSelectedChannel("auto"); setSelectedModel("auto"); }
      }}
      className="playground-select"
    >
      <option value="">{t("playground.noCombo")}</option>
      {combos.map((c) => (
        <option key={c.name} value={c.name}>{t("playground.comboWithSteps", { name: c.name, count: c.steps?.length || 0 })}</option>
      ))}
    </select>
  );

  const channelSelectEl = (
    <select
      value={selectedChannel}
      onChange={(e) => {
        const next = e.target.value;
        setSelectedChannel(next);
        setSelectedCombo("");
        // Auto-select the subscription's first model when picking a subscription directly, saving one manual step.
        if (next.startsWith(GRANT_CHANNEL_PREFIX)) {
          const g = grants.find((x) => GRANT_CHANNEL_PREFIX + x.grant_id === next);
          const first = (g?.models || []).map((m) => m.model_id).filter(Boolean)[0];
          setSelectedModel(first || "auto");
        } else {
          setSelectedModel("auto");
        }
      }}
      className="playground-select"
      disabled={!!(mode === "text" && selectedCombo)}
    >
      <option value="auto">{t("playground.autoGatewayRouting")}</option>
      {channels.filter(c => c.enabled).map((ch) => (
        <option key={ch.channel_id} value={ch.channel_id}>{ch.display_name || ch.channel_id}</option>
      ))}
      {grants.length > 0 && (
        <optgroup label={t("playground.marketGrantGroup")}>
          {grants.map((g) => (
            <option key={g.grant_id} value={GRANT_CHANNEL_PREFIX + g.grant_id}>
              Grant {g.grant_id.slice(0, 12)} · ${Number(g.remaining_quota ?? 0).toFixed(2)}
            </option>
          ))}
        </optgroup>
      )}
    </select>
  );

  const modelSelectEl = (
    <select
      value={selectedModel}
      onChange={(e) => setSelectedModel(e.target.value)}
      className="playground-select"
      disabled={!!(mode === "text" && selectedCombo)}
    >
      <option value="auto">{t("playground.autoDefaultModel")}</option>
      {availableModels.map((m) => (
        <option key={m} value={m}>{m}</option>
      ))}
    </select>
  );

  return (
    <div className="page playground-page">
      {/* Header */}
      <div className="page-header-row page-hero">
        <div>
          <h1>{t("nav.playground")}</h1>
          <p className="page-subtitle">{t("playground.description")}</p>
        </div>
        <div className="hero-metrics">
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("playground.currentModel")}</span>
            <strong className="hero-metric-value">{selectedModel === "auto" ? t("playground.auto") : selectedModel}</strong>
          </div>
          <div className="hero-metric-card">
            <span className="hero-metric-label">{t("playground.channel")}</span>
            <strong className="hero-metric-value">
              {selectedChannel === "auto"
                ? t("playground.auto")
                : (selectedGrant
                    ? `Grant ${selectedGrant.grant_id.slice(0, 12)}`
                    : channels.find(c => c.channel_id === selectedChannel)?.display_name || selectedChannel)}
            </strong>
          </div>
        </div>
      </div>

      {!gatewayRunning && (
        <div className="alert alert-warning playground-warning">{t("playground.gatewayNotRunning")}</div>
      )}

      {/* ── Text mode ── */}
      {mode === "text" && (
        <div className="playground-chat-container">

          <div className="playground-messages" ref={messagesRef} onScroll={handleMessagesScroll}>
            {messages.length === 0 ? (
              <div className="empty-state playground-empty-state">
                <div className="playground-empty-badge">💬</div>
                <p className="playground-empty-title">{t("playground.emptyTitle")}</p>
                <p className="text-dim">{t("playground.emptyHint", { model: selectedModel === "auto" ? t("playground.defaultModel") : selectedModel })}</p>
                <p className="playground-chips-label">{t("playground.tryExample")}</p>
                <div className="playground-chips">
                  {[t("playground.example1"), t("playground.example2"), t("playground.example3")].map((ex) => (
                    <button key={ex} className="playground-chip" onClick={() => sendText(ex)} disabled={loading}>
                      {ex}
                    </button>
                  ))}
                </div>
              </div>
            ) : (
              <>
                {messages.map((msg, i) => (
                  <div key={msg.id || i} className={`playground-message ${msg.role === "user" ? "message-user" : "message-assistant"}`}>
                    <div className="message-avatar">
                      {msg.role === "user" ? "U" : "AI"}
                    </div>
                    <div className="message-content-wrapper">
                      <div className="message-header">
                        <span className="message-author">{msg.role === "user" ? "User" : "SeasAGI"}</span>
                        <span className="message-time">{msg.ts || ""}</span>
                        {msg.content && !msg.streaming && (
                          <button
                            className="message-copy-btn"
                            onClick={() => handleCopyMessage(msg)}
                            title={t("playground.copyCode")}
                          >
                            {copiedId === msg.id ? `✓ ${t("playground.copied")}` : t("playground.copyCode")}
                          </button>
                        )}
                      </div>
                      <div className={`message-bubble ${msg.failed ? "bubble-error" : ""}`}>
                        <div className="message-content">
                          {msg.content ? <MessageContent content={msg.content} /> : null}
                          {msg.streaming && !msg.content && <div className="loading-dots"><span className="dot" /><span className="dot" /><span className="dot" /></div>}
                          {msg.streaming && msg.content && <span className="stream-caret">▌</span>}
                        </div>
                        {msg.role === "assistant" && (msg.model || msg.channel) && (
                          <div className="message-meta">
                            {msg.channel && <span className="meta-item">{msg.channel}</span>}
                            {msg.model && <span className="meta-item">{msg.model}</span>}
                          </div>
                        )}
                        {msg.role === "assistant" && msg.failed && msg.code?.startsWith("grant") && (
                          <div className="message-meta">
                            <Link to="/token-market" className="meta-item">{t("playground.viewSubscription")}</Link>
                          </div>
                        )}
                        {msg.role === "assistant" && msg.curl && (
                          <details className="playground-curl">
                            <summary>{t("playground.showCurl")}</summary>
                            <pre className="curl-command-block"><code>{msg.curl}</code></pre>
                          </details>
                        )}
                      </div>
                    </div>
                  </div>
                ))}
                <div ref={messagesEndRef} />
              </>
            )}
          </div>
          {paramsOpen && (
            <div className="playground-params section-card">
              <div className="playground-params-grid">
                <label className="playground-param-field">
                  <span>{t("playground.systemPrompt")}</span>
                  <textarea
                    value={systemPrompt}
                    onChange={(e) => setSystemPrompt(e.target.value)}
                    rows={2}
                    placeholder={t("playground.systemPromptPlaceholder")}
                    disabled={loading}
                  />
                </label>
                <label className="playground-param-field">
                  <span>{t("playground.temperature")}</span>
                  <input
                    type="number" min="0" max="2" step="0.1"
                    value={temperature}
                    onChange={(e) => setTemperature(e.target.value)}
                    placeholder="0.7"
                    disabled={loading}
                  />
                </label>
                <label className="playground-param-field">
                  <span>{t("playground.maxTokens")}</span>
                  <input
                    type="number" min="1" step="1"
                    value={maxTokens}
                    onChange={(e) => setMaxTokens(e.target.value)}
                    placeholder="2048"
                    disabled={loading}
                  />
                </label>
              </div>
            </div>
          )}

          {hasSuccessfulReply && !connectHintDismissed && (
            <div className="section-card section-card-inline" style={{ marginBottom: 12 }}>
              <div>
                <strong>{t("playground.connectHintTitle")}</strong>
                <div className="text-dim">{t("playground.connectHintDesc")}</div>
              </div>
              <div style={{ display: "flex", gap: 8 }}>
                <button className="btn-primary btn-sm" onClick={() => navigate("/coding-tools")}>{t("playground.connectHintAction")}</button>
                <button className="btn-secondary btn-sm" onClick={dismissConnectHint}>{t("playground.connectHintDismiss")}</button>
              </div>
            </div>
          )}

          <div className="playground-composer-card">
            <textarea
              ref={inputRef}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder={t("playground.inputPlaceholder")}
              rows={1}
              className="playground-textarea playground-composer-input"
              disabled={loading}
              onInput={(e) => { const el = e.target as HTMLTextAreaElement; el.style.height = "auto"; el.style.height = Math.min(el.scrollHeight, 160) + "px"; }}
            />
            <div className="playground-control-row">
              {modeTabsEl}
              {comboSelectEl}
              {channelSelectEl}
              {modelSelectEl}
              <button
                className={`playground-tool-btn ${paramsOpen ? "active" : ""}`}
                onClick={() => setParamsOpen(v => !v)}
                title={t("playground.paramsTitle")}
              >
                ⚙ {t("playground.params")}
              </button>
              <span className="playground-row-spacer" />
              {messages.length > 0 && (
                <button className="playground-tool-btn" onClick={handleClear}>{t("playground.clear")}</button>
              )}
              {loading ? (
                <button className="playground-send-round playground-stop-btn" onClick={handleStop} title={t("playground.stop")} aria-label={t("playground.stop")}>
                  <svg width="13" height="13" viewBox="0 0 12 12" aria-hidden="true"><rect x="1.5" y="1.5" width="9" height="9" rx="2" fill="currentColor" /></svg>
                </button>
              ) : (
                <button
                  className="playground-send-round playground-send-btn"
                  onClick={handleSend}
                  disabled={!input.trim()}
                  title={t("playground.send")}
                  aria-label={t("playground.send")}
                >
                  <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 13.5v-11M3.5 7 8 2.5 12.5 7" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" /></svg>
                </button>
              )}
            </div>
          </div>
        </div>
      )}

      {/* ── Image mode ── */}
      {mode === "image" && (
        <div className="playground-gen-container">
          <div className="playground-composer-card">
            <textarea
              ref={imagePromptRef}
              value={imagePrompt}
              onChange={(e) => setImagePrompt(e.target.value)}
              placeholder={t("playground.image.promptPlaceholder")}
              rows={3}
              className="playground-textarea playground-composer-input"
              disabled={imageLoading}
              onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); handleImageGenerate(); } }}
              onInput={(e) => { const el = e.target as HTMLTextAreaElement; el.style.height = "auto"; el.style.height = Math.min(el.scrollHeight, 200) + "px"; }}
            />
            <div className="playground-control-row">
              {modeTabsEl}
              {channelSelectEl}
              {modelSelectEl}
              <select value={imageSize} onChange={(e) => setImageSize(e.target.value)} className="playground-select" disabled={imageLoading} title={t("playground.image.size")}>
                <option value="1024x1024">1024×1024</option>
                <option value="1024x1792">1024×1792</option>
                <option value="1792x1024">1792×1024</option>
                <option value="512x512">512×512</option>
                <option value="256x256">256×256</option>
              </select>
              <select value={imageCount} onChange={(e) => setImageCount(Number(e.target.value))} className="playground-select" disabled={imageLoading} title={t("playground.image.count")}>
                <option value={1}>1</option>
                <option value={2}>2</option>
                <option value={3}>3</option>
                <option value={4}>4</option>
              </select>
              <span className="playground-row-spacer" />
              {imageResults.length > 0 && (
                <button className="playground-tool-btn" onClick={() => setImageResults([])} disabled={imageLoading}>
                  {t("playground.clear")}
                </button>
              )}
              <button className="btn-primary playground-generate-btn" onClick={handleImageGenerate} disabled={imageLoading || !imagePrompt.trim()}>
                {imageLoading ? t("playground.image.generating") : t("playground.image.generate")}
              </button>
            </div>
          </div>

          {imageError && <div className="error-msg">{imageError}</div>}

          <div className="playground-gen-results">
            {imageResults.length === 0 && !imageLoading ? (
              <div className="empty-state playground-empty-state">
                <p className="playground-empty-title">{t("playground.image.empty")}</p>
              </div>
            ) : (
              <div className="playground-image-grid">
                {imageLoading && (
                  <div className="playground-image-card playground-image-loading">
                    <div className="loading-dots"><span className="dot" /><span className="dot" /><span className="dot" /></div>
                  </div>
                )}
                {imageResults.map((img, i) => (
                  <div key={i} className="playground-image-card">
                    {img.url ? (
                      <img src={img.url} alt={img.revised_prompt || `result-${i}`} />
                    ) : img.b64_json ? (
                      <img src={`data:image/png;base64,${img.b64_json}`} alt={img.revised_prompt || `result-${i}`} />
                    ) : null}
                    {img.revised_prompt && <p className="playground-image-caption">{img.revised_prompt}</p>}
                    <div className="playground-image-actions">
                      <a
                        href={img.url || `data:image/png;base64,${img.b64_json}`}
                        download={img.url ? undefined : `seasagi-${Date.now()}.png`}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="btn-link"
                      >
                        {t("playground.image.download")}
                      </a>
                      <button className="btn-link" onClick={() => removeImage(i)}>{t("playground.image.remove")}</button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
