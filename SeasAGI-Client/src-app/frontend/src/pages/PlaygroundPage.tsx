import { useState, useRef, useEffect } from "react";
import { Link } from "react-router-dom";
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

// 与后端 config.MarketGrantChannelPrefix 一致：grant://{grant_id}
const GRANT_CHANNEL_PREFIX = "grant://";

// 文本会话持久化：只保留最近若干条，避免 localStorage 无限增长
const SESSION_KEY = "seasagi-playground-session";
const MAX_PERSISTED = 60;

interface ChatMessage {
  role: "user" | "assistant";
  content: string;
  id?: string;
  ts?: string;
  // failed 标记请求失败的占位消息：只用于展示，不进入下一次请求的上下文
  failed?: boolean;
  // streaming 标记仍在接收增量内容
  streaming?: boolean;
  // requestId 用于匹配后端 playground:stream 事件
  requestId?: string;
  model?: string;
  channel?: string;
  // code 为网关结构化错误码（如 grant_exhausted），用于展示续费引导入口
  code?: string;
  // curl 为 done 事件下发的复现命令（凭证为环境变量占位符）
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

  const [mode, setMode] = useState<PlaygroundMode>("text");

  // Shared state
  const [channels, setChannels] = useState<Channel[]>([]);
  const [combos, setCombos] = useState<ModelCombo[]>([]);
  // R2-3：Playground 直选 Token 市场订阅（grant:// 虚拟通道）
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
  const [temperature, setTemperature] = useState("");
  const [maxTokens, setMaxTokens] = useState("");
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  // sessionRef 递增用于识别「清空会话」：清空后返回的旧请求结果不再写回，避免消息复活
  const sessionRef = useRef(0);
  // requestIdRef 保存当前流式请求 id，供停止按钮使用
  const requestIdRef = useRef<string | null>(null);

  // Image mode state
  const [imagePrompt, setImagePrompt] = useState("");
  const [imageSize, setImageSize] = useState("1024x1024");
  const [imageCount, setImageCount] = useState(1);
  const [imageResults, setImageResults] = useState<ImageResult[]>([]);
  const [imageLoading, setImageLoading] = useState(false);
  const [imageError, setImageError] = useState("");
  const imagePromptRef = useRef<HTMLTextAreaElement>(null);

  // 图片模式优先只列出声明的 image 模态通道模型；若没有任何通道声明，则回退到全部模型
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
        // 用运行时状态判断网关是否真的在监听；GetLocalAccessTokenStatus 在 token 缺失时会自动创建，
        // 导致“已运行”几乎恒为 true，警告条形同虚设。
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
      // 未登录或网络失败时静默失败：订阅下拉仅在有数据时展示。
      try {
        const grantList = await fetchActiveGrants();
        setGrants(grantList || []);
      } catch {}
    })();
  }, []);

  // 订阅类错误码映射为可读文案；未知 code 回退到后端原文（R1-1）。
  const localizeStreamError = (code: string | undefined, fallback?: string) => {
    if (code) {
      const key = `playground.error.${code}`;
      const msg = t(key);
      if (msg && msg !== key) return msg;
    }
    return fallback || t("playground.requestFailed");
  };

  // 订阅后端流式事件：按 requestId 增量写回对应消息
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
      // 非 Wails 环境（例如浏览器预览）没有事件通道，忽略即可
    }
    return () => { if (off) off(); };
  }, []);

  // 持久化文本会话（流式中的消息等结束后再写）
  useEffect(() => {
    try {
      const persistable = messages.filter((m) => !m.streaming).slice(-MAX_PERSISTED)
        .map(({ streaming: _s, requestId: _r, ...rest }) => rest);
      window.localStorage.setItem(SESSION_KEY, JSON.stringify(persistable));
    } catch {}
  }, [messages]);

  useEffect(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [messages]);

  // R2-3：选中的是否为 Token 市场订阅虚拟通道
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
          // 复制后再排序：sort() 会原地修改 channels 里的模型数组
          return ch?.models ? [...ch.models].sort() : [];
        })();

  const nowLabel = () => new Date().toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  const newId = () => `m_${Date.now()}_${Math.random().toString(36).slice(2, 8)}`;

  // ── Text mode handlers ──
  const handleSend = async () => {
    const text = input.trim();
    if (!text || loading) return;

    const session = sessionRef.current;
    const userMsg: ChatMessage = { role: "user", content: text, ts: nowLabel(), id: newId() };
    const assistantId = newId();
    setMessages(prev => [...prev, userMsg, { role: "assistant", content: "", ts: nowLabel(), id: assistantId, streaming: true }]);
    setInput("");
    setLoading(true);

    try {
      // 失败占位消息只用于展示，不参与下一次请求的上下文
      const payload = [...messages, userMsg].filter((m) => !m.failed).map((m) => ({ role: m.role, content: m.content }));
      const useCombo = selectedCombo !== "" ? combos.find(c => c.name === selectedCombo) : null;
      const model = useCombo ? (useCombo.steps?.[0]?.model || "gpt-4o") : (selectedModel === "auto" ? (grantChannelModels[0] || "gpt-4o") : selectedModel);
      // Combo 名直接作为 model 交给本地网关解析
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

      // 请求返回前会话已被清空：直接取消，避免结果写回旧会话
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
      // 订阅通道仅支持对话，图片生成回退到网关默认路由。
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

  // 视频生成在本地网关没有端点，页签显式禁用（如需测试请直连支持视频的通道）
  const modeTabs: { key: PlaygroundMode | "video"; label: string; icon: string; disabled?: boolean }[] = [
    { key: "text", label: t("playground.mode.text"), icon: "💬" },
    { key: "image", label: t("playground.mode.image"), icon: "🖼" },
    { key: "video", label: t("playground.mode.video"), icon: "🎬", disabled: true },
  ];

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

      {/* Mode tabs */}
      <div className="playground-mode-tabs">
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

      {/* Shared toolbar */}
      <div className="playground-toolbar section-card">
        <div className="playground-toolbar-copy">
          <h2 style={{ fontSize: "16px", marginBottom: "4px" }}>{t("playground.testConfigTitle")}</h2>
          <p className="hint" style={{ fontSize: "12px" }}>{t("playground.testConfigHint")}</p>
        </div>
        <div className="playground-toolbar-actions">
          {mode === "text" && (
            <select
              value={selectedCombo}
              onChange={(e) => {
                setSelectedCombo(e.target.value);
                if (e.target.value) { setSelectedChannel("auto"); setSelectedModel("auto"); }
              }}
              className="select-input"
              style={{ minWidth: 160, height: "32px", fontSize: "13px" }}
            >
              <option value="">{t("playground.noCombo")}</option>
              {combos.map((c) => (
                <option key={c.name} value={c.name}>{t("playground.comboWithSteps", { name: c.name, count: c.steps?.length || 0 })}</option>
              ))}
            </select>
          )}
          <select
            value={selectedChannel}
            onChange={(e) => {
              const next = e.target.value;
              setSelectedChannel(next);
              setSelectedCombo("");
              // 直选订阅时自动选中该订阅的第一个模型，减少一次手动操作。
              if (next.startsWith(GRANT_CHANNEL_PREFIX)) {
                const g = grants.find((x) => GRANT_CHANNEL_PREFIX + x.grant_id === next);
                const first = (g?.models || []).map((m) => m.model_id).filter(Boolean)[0];
                setSelectedModel(first || "auto");
              } else {
                setSelectedModel("auto");
              }
            }}
            className="select-input"
            style={{ minWidth: 160, height: "32px", fontSize: "13px" }}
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
          <select
            value={selectedModel}
            onChange={(e) => setSelectedModel(e.target.value)}
            className="select-input"
            style={{ height: "32px", fontSize: "13px" }}
            disabled={!!(mode === "text" && selectedCombo)}
          >
            <option value="auto">{t("playground.autoDefaultModel")}</option>
            {availableModels.map((m) => (
              <option key={m} value={m}>{m}</option>
            ))}
          </select>
          {mode === "text" && messages.length > 0 && (
            <button className="btn-outline btn-sm" onClick={handleClear}>{t("playground.clear")}</button>
          )}
        </div>
      </div>

      {/* ── Text mode ── */}
      {mode === "text" && (
        <div className="playground-chat-container">
          <details className="playground-params section-card">
            <summary>{t("playground.paramsTitle")}</summary>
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
          </details>

          <div className="playground-messages">
            {messages.length === 0 ? (
              <div className="empty-state playground-empty-state">
                <p className="playground-empty-title">{t("playground.emptyTitle")}</p>
                <p className="text-dim">{t("playground.emptyHint", { model: selectedModel === "auto" ? t("playground.defaultModel") : selectedModel })}</p>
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
                      </div>
                      <div className={`message-bubble ${msg.role === "user" ? "bubble-user" : msg.failed ? "bubble-error" : "bubble-assistant"}`}>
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
          <div className="playground-input-bar">
            <div className="input-wrapper" style={{ flex: 1, position: "relative", display: "flex", alignItems: "center", gap: 8 }}>
              <textarea
                ref={inputRef}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                onKeyDown={handleKeyDown}
                placeholder={t("playground.inputPlaceholder")}
                rows={1}
                className="playground-textarea"
                style={{ flex: 1, borderRadius: "8px", background: "#383a40", border: "none" }}
                disabled={loading}
                onInput={(e) => { const el = e.target as HTMLTextAreaElement; el.style.height = "auto"; el.style.height = Math.min(el.scrollHeight, 160) + "px"; }}
              />
              {loading ? (
                <button className="btn-outline btn-sm playground-send-btn" onClick={handleStop}>
                  {t("playground.stop")}
                </button>
              ) : (
                <button
                  className="btn-primary btn-sm playground-send-btn"
                  onClick={handleSend}
                  disabled={!input.trim()}
                >
                  {t("playground.send")}
                </button>
              )}
            </div>
          </div>
        </div>
      )}

      {/* ── Image mode ── */}
      {mode === "image" && (
        <div className="playground-gen-container section-card">
          <div className="playground-gen-input-area">
            <textarea
              ref={imagePromptRef}
              value={imagePrompt}
              onChange={(e) => setImagePrompt(e.target.value)}
              placeholder={t("playground.image.promptPlaceholder")}
              rows={3}
              className="playground-textarea"
              disabled={imageLoading}
              onKeyDown={(e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); handleImageGenerate(); } }}
              onInput={(e) => { const el = e.target as HTMLTextAreaElement; el.style.height = "auto"; el.style.height = Math.min(el.scrollHeight, 200) + "px"; }}
            />
            <div className="playground-gen-controls">
              <div className="playground-gen-param">
                <label className="playground-param-label">{t("playground.image.size")}</label>
                <select value={imageSize} onChange={(e) => setImageSize(e.target.value)} className="select-input" disabled={imageLoading}>
                  <option value="1024x1024">1024×1024</option>
                  <option value="1024x1792">1024×1792</option>
                  <option value="1792x1024">1792×1024</option>
                  <option value="512x512">512×512</option>
                  <option value="256x256">256×256</option>
                </select>
              </div>
              <div className="playground-gen-param">
                <label className="playground-param-label">{t("playground.image.count")}</label>
                <select value={imageCount} onChange={(e) => setImageCount(Number(e.target.value))} className="select-input" disabled={imageLoading}>
                  <option value={1}>1</option>
                  <option value={2}>2</option>
                  <option value={3}>3</option>
                  <option value={4}>4</option>
                </select>
              </div>
              <button className="btn-primary" onClick={handleImageGenerate} disabled={imageLoading || !imagePrompt.trim()}>
                {imageLoading ? t("playground.image.generating") : t("playground.image.generate")}
              </button>
              {imageResults.length > 0 && (
                <button className="btn-outline btn-sm" onClick={() => setImageResults([])} disabled={imageLoading}>
                  {t("playground.clear")}
                </button>
              )}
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
