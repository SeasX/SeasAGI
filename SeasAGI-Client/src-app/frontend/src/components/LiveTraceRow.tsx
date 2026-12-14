import { memo } from "react";
import { useTranslation } from "../i18n";
import type { LiveTrace } from "../utils/types";
import { isActiveTrace } from "../hooks/useLiveTraces";

type Translate = ReturnType<typeof useTranslation>["t"];

const formatDuration = (value: number) => (value >= 1000 ? `${(value / 1000).toFixed(2)}s` : `${Math.max(0, Math.round(value))}ms`);

const formatDateTime = (value: string) => {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
};

// livePhase maps a snapshot to the status badge: requesting / retrying-switching / streaming while
// the request runs, then its final verdict.
function livePhase(trace: LiveTrace, t: Translate): { label: string; className: string } {
  switch (trace.status) {
    case "committed":
      return trace.stream
        ? { label: t("log.live.phase.streaming"), className: "badge-green" }
        : { label: t("log.live.phase.responding"), className: "badge-green" };
    case "running": {
      const switching = trace.round > 1 || (!trace.sending && trace.route_steps.length > 0);
      return switching
        ? { label: t("log.live.phase.switching"), className: "badge-yellow" }
        : { label: t("log.live.phase.requesting"), className: "badge-blue" };
    }
    case "success":
      return { label: t("log.success"), className: "badge-green" };
    case "canceled":
      return { label: t("log.live.status.canceled"), className: "badge-yellow" };
    default:
      return { label: t("log.failure"), className: "badge-red" };
  }
}

// stepStatus maps a hop status to a label and a tone class.
function stepStatus(status: string, t: Translate): { label: string; tone: string } {
  switch (status) {
    case "success":
      return { label: t("log.success"), tone: "is-success" };
    case "running":
      return { label: t("log.live.step.running"), tone: "is-running" };
    case "interrupted":
      return { label: t("log.live.step.interrupted"), tone: "is-warn" };
    case "retryable_failure":
      return { label: t("log.live.step.retry"), tone: "is-warn" };
    case "circuit_open":
    case "key_cooldown":
    case "concurrency_limit":
      return { label: t("log.live.step.skipped"), tone: "is-muted" };
    case "hold_wait":
      return { label: t("log.live.step.hold"), tone: "is-muted" };
    case "canceled":
    case "hold_canceled":
      return { label: t("log.live.status.canceled"), tone: "is-warn" };
    default:
      return { label: t("log.failure"), tone: "is-error" };
  }
}

interface LiveTraceRowProps {
  trace: LiveTrace;
  now: number;
  expanded: boolean;
  busy: boolean;
  onToggle: (requestId: string) => void;
  onInterrupt: (trace: LiveTrace) => void;
  onCancel: (trace: LiveTrace) => void;
}

// LiveTraceRow renders one in-flight (or just finished) request with its hops as they happen.
export const LiveTraceRow = memo(function LiveTraceRow({ trace, now, expanded, busy, onToggle, onInterrupt, onCancel }: LiveTraceRowProps) {
  const { t } = useTranslation();
  const active = isActiveTrace(trace);
  const phase = livePhase(trace, t);
  const startedAt = Date.parse(trace.started_at);
  // While running, count from the server start time; the server value is the floor between ticks.
  const elapsed = active && !Number.isNaN(startedAt) ? Math.max(trace.duration_ms, now - startedAt) : trace.duration_ms;
  const canInterrupt = trace.status === "running" && trace.sending && trace.round > 0;
  const tokens = trace.usage ? trace.usage.input_tokens + trace.usage.output_tokens : 0;

  return (
    <div className={`log-list-item log-live-item is-${trace.status}${expanded ? " is-expanded" : ""}`}>
      <div className="log-list-row">
        <div className="log-list-primary">
          <div className="log-list-title-row">
            <span className="log-live-dot" aria-hidden="true" />
            <span className="log-live-tag">{t("log.live.badge")}</span>
            <div className="log-card-title">{trace.logical_model || "-"}</div>
            <span className={`badge ${phase.className}`}>{phase.label}</span>
            {trace.round > 0 && <span className="badge">{t("log.live.round", { round: trace.round })}</span>}
            {trace.mitm_target && <span className="badge badge-blue">[MITM] {trace.mitm_target}</span>}
          </div>
          <div className="log-list-meta">
            <span>{formatDateTime(trace.started_at)}</span>
            <span>
              {t("log.live.protocol")} {trace.source_protocol || "-"}
              {trace.target_protocol ? ` → ${trace.target_protocol}` : ""}
            </span>
            <span>{trace.channel_id || "-"}</span>
            <span>{trace.upstream_model || "-"}</span>
            <span>
              {t("log.ttft")} {trace.ttft_ms > 0 ? formatDuration(trace.ttft_ms) : "-"}
            </span>
            {trace.stream && (
              <span>
                {t("log.live.outputChunks")} {trace.output_chunks}
              </span>
            )}
            {tokens > 0 && (
              <span>
                {t("log.tokens")} {tokens}
              </span>
            )}
            {trace.http_status ? <span>HTTP {trace.http_status}</span> : null}
          </div>
          {trace.error && <div className="log-inline-error">{trace.error}</div>}
        </div>
        <div className="log-list-side">
          <span className="log-duration-pill" title={active ? t("log.live.elapsed") : t("log.duration")}>
            {formatDuration(elapsed)}
          </span>
          <div className="log-card-actions">
            {canInterrupt && (
              <button className="btn-secondary btn-sm" disabled={busy} onClick={() => onInterrupt(trace)}>
                {t("log.live.interruptRound")}
              </button>
            )}
            {active && (
              <button className="btn-danger btn-sm" disabled={busy} onClick={() => onCancel(trace)}>
                {t("log.live.cancelRequest")}
              </button>
            )}
            <button className="btn-secondary btn-sm" onClick={() => onToggle(trace.request_id)}>
              {expanded ? t("log.hideRoute") : t("log.route")}
            </button>
          </div>
        </div>
      </div>

      {expanded && (
        <div className="log-route-panel">
          <div className="log-route-title">{t("log.stepByStepRoute")}</div>
          {trace.route_steps.length ? (
            <div className="log-route-list">
              {trace.route_steps.map((step, i) => {
                const status = stepStatus(step.status, t);
                const stepStart = Date.parse(step.started_at);
                const latency = step.status === "running" && !Number.isNaN(stepStart) ? Math.max(0, now - stepStart) : step.latency_ms;
                return (
                  <div key={`${trace.request_id}-${i}`} className={`log-route-step log-live-step ${status.tone}`}>
                    <div className="log-route-index">#{i + 1}</div>
                    <div className="log-route-content">
                      <div className="log-route-line">
                        {step.round > 0 && <span className="badge">{t("log.live.round", { round: step.round })}</span>}
                        <span>
                          {t("log.stepChannel")}：{step.channel_id}
                        </span>
                        {step.upstream_model && (
                          <span>
                            {t("log.stepModel")}：{step.upstream_model}
                          </span>
                        )}
                        {step.target_protocol && <span className="badge">{step.target_protocol}</span>}
                        {step.step_role && <span className="badge badge-blue">{step.step_role}</span>}
                        {step.within_step && <span className="badge">{t("log.withinStep")}</span>}
                        {latency > 0 && (
                          <span>
                            {t("log.stepLatency")}：{formatDuration(latency)}
                          </span>
                        )}
                        <span className={`log-live-step-status ${status.tone}`} title={step.status}>
                          {status.label}
                        </span>
                      </div>
                      {step.error && (
                        <div className="log-route-error">
                          {t("log.stepError")}：{step.error}
                        </div>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          ) : (
            <div className="empty-hint">{t("log.live.noSteps")}</div>
          )}
        </div>
      )}
    </div>
  );
});
