import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "../i18n";
import {
  ackClientMessage,
  getClientMessages,
  type ClientMessageItem,
} from "../utils/commands";
import { BrowserOpenURL, EventsOn } from "../../wailsjs/runtime/runtime";

// MSG-5 (2026-12-18): the inbox for server→client messages. Private
// messages and ads arrive with the 10-minute heartbeat; this page is
// the full list, kept in sync with the server (the server is the
// authority for recalls and cross-device dismissals). Bodies render
// as plain text on purpose — never as HTML.
export function MessagesPage() {
  const { t } = useTranslation();
  const [messages, setMessages] = useState<ClientMessageItem[]>([]);
  const [loading, setLoading] = useState(true);

  const refresh = useCallback(async () => {
    try {
      const list = await getClientMessages();
      setMessages(Array.isArray(list) ? list : []);
    } catch {
      // Offline or logged out: keep whatever is already shown.
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
    const off = EventsOn("client-messages-received", () => void refresh());
    return () => {
      if (typeof off === "function") off();
    };
  }, [refresh]);

  const markRead = async (m: ClientMessageItem) => {
    if (m.read_at) return;
    setMessages((prev) =>
      prev.map((x) => (x.id === m.id ? { ...x, read_at: new Date().toISOString() } : x)),
    );
    try {
      await ackClientMessage(m.id, "read");
    } catch {
      // The next refresh reconciles with the server.
    }
  };

  const dismiss = async (m: ClientMessageItem) => {
    setMessages((prev) => prev.filter((x) => x.id !== m.id));
    try {
      await ackClientMessage(m.id, "dismiss");
    } catch {
      void refresh();
    }
  };

  const unread = messages.filter((m) => !m.read_at).length;

  return (
    <div className="page messages-page">
      <div className="page-hero">
        <div className="page-hero-head">
          <div className="page-hero-copy">
            <h1>{t("messages.title")}</h1>
            <div className="page-hero-content-row">
              <p className="page-subtitle">{t("messages.subtitle")}</p>
              <div className="hero-metrics">
                <div className="hero-metric-card">
                  <span className="hero-metric-label">{t("messages.unread")}</span>
                  <strong className="hero-metric-value">{loading ? "--" : unread}</strong>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>

      {!loading && messages.length === 0 && (
        <div className="messages-empty">{t("messages.empty")}</div>
      )}

      <div className="messages-list">
        {messages.map((m) => {
          const isAd = m.kind === "ad";
          const isUnread = !m.read_at;
          return (
            <article
              key={m.id}
              className={`message-card ${isAd ? "message-ad" : "message-dm"} ${isUnread ? "message-unread" : ""}`}
              onClick={() => void markRead(m)}
            >
              <header className="message-card-head">
                <span className="message-title">
                  {isUnread && <span className="message-unread-dot" aria-hidden="true" />}
                  {m.title}
                </span>
                <span className="message-head-side">
                  {isAd && <span className="message-ad-tag">{t("messages.adTag")}</span>}
                  <time className="message-time">
                    {new Date(m.delivered_at || m.created_at).toLocaleString()}
                  </time>
                  {isAd && (
                    <button
                      type="button"
                      className="message-dismiss"
                      title={t("messages.dismiss")}
                      onClick={(e) => {
                        e.stopPropagation();
                        void dismiss(m);
                      }}
                    >
                      ×
                    </button>
                  )}
                </span>
              </header>
              <p className="message-body">{m.body}</p>
              {m.link_url && (
                <button
                  type="button"
                  className="message-link-btn"
                  onClick={(e) => {
                    e.stopPropagation();
                    BrowserOpenURL(m.link_url as string);
                  }}
                >
                  {t("messages.viewDetails")}
                </button>
              )}
            </article>
          );
        })}
      </div>
    </div>
  );
}
