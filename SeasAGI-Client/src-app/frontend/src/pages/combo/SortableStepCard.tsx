import { useState } from "react";
import { useSortable } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import type { Channel, ModelComboStep, ProviderHealthSummary } from "../../utils/types";
import type { ActiveGrant } from "../../utils/commands";

/* ── P1-9: Token market asset (Grant) reference helpers ── */

// Matches backend config.MarketGrantChannelPrefix: `grant://{grant_id}` virtual channel.
export const GRANT_CHANNEL_PREFIX = "grant://";

export function grantIdFromChannel(channelId?: string): string {
  return channelId && channelId.startsWith(GRANT_CHANNEL_PREFIX)
    ? channelId.slice(GRANT_CHANNEL_PREFIX.length)
    : "";
}

type GrantState = "expired" | "depleted" | "active";

export function grantStateOf(grant?: Record<string, any>): GrantState {
  if (!grant) return "active";
  const status = String(grant.status || "").toLowerCase();
  const expiresAt = grant.expires_at ? new Date(grant.expires_at) : null;
  if (status === "expired" || (expiresAt && !Number.isNaN(expiresAt.getTime()) && expiresAt.getTime() < Date.now())) {
    return "expired";
  }
  const quotaLeft = Number(grant.remaining_quota ?? 0);
  const tokensLeft = Number(grant.remaining_tokens ?? 0);
  if (status === "exhausted" || status === "depleted" || (quotaLeft <= 0 && tokensLeft <= 0)) return "depleted";
  return "active";
}

export function grantStateBadge(state: GrantState): { cls: string; key: string } {
  if (state === "expired") return { cls: "badge-red", key: "combo.marketAssetExpired" };
  if (state === "depleted") return { cls: "badge-red", key: "combo.marketAssetDepleted" };
  return { cls: "badge-green", key: "combo.marketAssetActive" };
}

export function costScoreOf(model: string): number {
  const m = (model || "").toLowerCase();
  if (/mini|flash|haiku|nano|lite|small|deepseek|qwen/.test(m)) return 0.9;
  if (/opus|ultra|o1|gpt-4(?!\w)|-pro\b|\/max|gemini-2\.5-pro/.test(m)) return 0.3;
  return 0.6;
}

function costTierOf(model: string): { score: number; cls: string; key: string } {
  const score = costScoreOf(model);
  if (score >= 0.75) return { score, cls: "cost-tier-low", key: "combo.costLow" };
  if (score >= 0.45) return { score, cls: "cost-tier-mid", key: "combo.costMid" };
  return { score, cls: "cost-tier-high", key: "combo.costHigh" };
}

export function SortableStepCard({ id, step, index, channels, grants, health, onUpdate, onRemove, onUpdateMeta, onAddProvider, onRemoveProvider, onToggleChannel, t }: {
  id: string;
  step: ModelComboStep;
  index: number;
  channels: Channel[];
  grants: ActiveGrant[];
  health: ProviderHealthSummary[];
  onUpdate: (index: number, key: "channel_id" | "model", value: string) => void;
  onRemove: (index: number) => void;
  onUpdateMeta: (index: number, key: string, value: any) => void;
  onAddProvider: (stepIndex: number, provider: { channel_id: string; model: string; priority: number }) => void;
  onRemoveProvider: (stepIndex: number, providerIndex: number) => void;
  onToggleChannel: (stepIndex: number, channelId: string) => void;
  t: (key: string, vars?: any) => string;
}) {
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id });

  const style = {
    transform: CSS.Transform.toString(transform),
    transition,
    opacity: isDragging ? 0.5 : 1,
  };

  const roleLabels = [t("combo.stepRolePrimary"), t("combo.stepRoleBackup"), t("combo.stepRoleLastResort")];
  const roleHints = [t("combo.stepHintPrimary"), t("combo.stepHintBackup"), t("combo.stepHintLastResort")];
  const roleColors = ["role-primary", "role-backup", "role-last-resort"];
  const roleLabel = index < roleLabels.length ? roleLabels[index] : t("combo.stepRoleStep", { n: index + 1 });
  const roleHint = index < roleHints.length ? roleHints[index] : "";
  const roleColor = index < roleColors.length ? roleColors[index] : "";

  const [showProviders, setShowProviders] = useState(false);
  const [showChannels, setShowChannels] = useState(false);
  const [newProviderChannel, setNewProviderChannel] = useState("");
  const [newProviderModel, setNewProviderModel] = useState("");
  const [newProviderPriority, setNewProviderPriority] = useState(0);
  const [newProviderError, setNewProviderError] = useState("");

  const handleAddProvider = () => {
    if (!newProviderChannel) {
      setNewProviderError(t("combo.selectChannelFirst"));
      return;
    }
    onAddProvider(index, {
      channel_id: newProviderChannel,
      model: newProviderModel || step.model,
      priority: newProviderPriority,
    });
    setNewProviderChannel("");
    setNewProviderModel("");
    setNewProviderPriority(0);
    setNewProviderError("");
  };

  const providers = step.providers || [];
  const stepChannels = step.channels || [];

  // M4.3: real-time cost estimate badge + channel health dot
  const costTier = costTierOf(step.model);
  const stepHealth = step.channel_id ? health.find((h) => h.provider_id === step.channel_id) : undefined;
  const healthDotCls = !stepHealth
    ? ""
    : stepHealth.avg_success_rate >= 0.95
      ? "step-health-dot ok"
      : stepHealth.avg_success_rate >= 0.85
        ? "step-health-dot warn"
        : "step-health-dot bad";

  // P1-9: detect grant:// market asset steps and warn about status (expired/depleted/missing)
  const grantId = grantIdFromChannel(step.channel_id);
  const stepGrant = grantId ? grants.find((g) => String(g.grant_id) === grantId) : undefined;
  const grantMissing = !!grantId && !stepGrant;
  const grantWarn = grantMissing || (stepGrant ? grantStateOf(stepGrant) !== "active" : false);
  // R2-1: when a subscription declares its model list, the editor switches model from free text to a dropdown to avoid typos.
  const grantModels = (stepGrant?.models || []).map((m) => String(m.model_id || "")).filter(Boolean);
  // R2-4: warn about the intersection when the selected model isn't in the subscription list.
  const grantModelMissing = grantModels.length > 0 && !!step.model && !grantModels.includes(step.model);

  return (
    <div ref={setNodeRef} style={style} className={`combo-step-card ${isDragging ? "is-dragging" : ""}`}>
      <div className="combo-step-drag-handle" {...attributes} {...listeners}>
        ⠿
      </div>
      <div className="combo-step-index">
        <span className={`step-role-badge ${roleColor}`}>{roleLabel}</span>
        {roleHint && <span className="step-role-hint">{roleHint}</span>}
        <select
          value={step.step_role || ""}
          onChange={(e) => onUpdateMeta(index, "step_role", e.target.value)}
          title={t("combo.stepRole")}
          style={{ fontSize: 11, marginLeft: 6 }}
        >
          <option value="">{t("combo.stepRoleAuto")}</option>
          <option value="primary">primary</option>
          <option value="backup">backup</option>
          <option value="last_resort">last_resort</option>
        </select>
      </div>
      <div className="combo-step-fields">
        <div className="form-group">
          <label>{t("combo.autoMatchChannel")}</label>
          <select value={step.channel_id || ""} onChange={(e) => onUpdate(index, "channel_id", e.target.value)}>
            <option value="">{t("combo.autoMatch")}</option>
            {channels.map((channel) => (
              <option key={channel.channel_id} value={channel.channel_id} disabled={channel.enabled === false}>
                {channel.display_name || channel.channel_id}
                {channel.enabled === false ? ` (${t("channel.disabled")})` : ""}
              </option>
            ))}
            {grants.length > 0 && (
              <optgroup label={t("combo.marketAssetSelectGroup")}>
                {grants.map((g) => {
                  const gid = String(g.grant_id || "");
                  return (
                    <option key={gid} value={GRANT_CHANNEL_PREFIX + gid}>
                      Grant {gid.slice(0, 12)} · {t(grantStateBadge(grantStateOf(g)).key)}
                    </option>
                  );
                })}
              </optgroup>
            )}
          </select>
        </div>
        <div className="form-group">
          <label>{t("combo.modelName")}</label>
          <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
            {grantModels.length > 0 ? (
              <select value={step.model} onChange={(e) => onUpdate(index, "model", e.target.value)} style={{ flex: 1 }}>
                <option value="">{t("combo.marketAssetModelSelect")}</option>
                {grantModels.map((m) => (
                  <option key={m} value={m}>{m}</option>
                ))}
                {step.model && !grantModels.includes(step.model) && (
                  <option value={step.model}>{t("combo.marketAssetModelCustom", { model: step.model })}</option>
                )}
              </select>
            ) : (
              <>
                <input value={step.model} onChange={(e) => onUpdate(index, "model", e.target.value)} placeholder={t("combo.modelPlaceholder")} style={{ flex: 1 }} list={`${id}-models`} />
                <datalist id={`${id}-models`}>
                  {(channels.find((c) => c.channel_id === step.channel_id)?.models || []).map((m) => (
                    <option key={m} value={m} />
                  ))}
                </datalist>
              </>
            )}
            {step.model && <span className={`cost-tier-badge ${costTier.cls}`} title={t("combo.costEstimator")}>{t(costTier.key)}</span>}
            {grantWarn && (
              <span className="badge badge-red" title={t("combo.marketAssetStepWarn")}>
                ⚠ {t("combo.marketAssetStepWarn")}
              </span>
            )}
            {grantModelMissing && (
              <span className="badge badge-red" title={t("combo.marketAssetModelNotInGrant")}>
                ⚠ {t("combo.marketAssetModelNotInGrant")}
              </span>
            )}
            {healthDotCls && (
              <span
                className={healthDotCls}
                title={`${t("combo.stepHealth")}: ${((stepHealth!.avg_success_rate || 0) * 100).toFixed(1)}% · ${Math.round(stepHealth!.avg_latency_ms || 0)}ms`}
              />
            )}
          </div>
        </div>
      </div>

      <div className="combo-step-advanced" style={{ marginTop: 8 }}>
        <div className="form-row" style={{ gap: 8, alignItems: "center", marginBottom: 8 }}>
          <label className="checkbox-label" style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12 }}>
            <input
              type="checkbox"
              checked={!!step.allow_provider_fallback}
              onChange={(e) => onUpdateMeta(index, "allow_provider_fallback", e.target.checked)}
            />
            <span>{t("combo.allowProviderFallback")}</span>
          </label>
          <label className="checkbox-label" style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12 }}>
            <input
              type="checkbox"
              checked={!!step.allow_cross_provider_fallback}
              onChange={(e) => onUpdateMeta(index, "allow_cross_provider_fallback", e.target.checked)}
            />
            <span>{t("combo.allowCrossProviderFallback")}</span>
          </label>
          <select
            value={step.selection_policy || ""}
            onChange={(e) => onUpdateMeta(index, "selection_policy", e.target.value)}
            style={{ width: "auto", marginLeft: 8, fontSize: 12, padding: "2px 4px" }}
          >
            <option value="">{t("combo.selectionDefault")}</option>
            <option value="stability">{t("combo.selectionStability")}</option>
            <option value="cost">{t("combo.selectionCost")}</option>
            <option value="latency">{t("combo.selectionLatency")}</option>
            <option value="free_first">{t("combo.policyFreeFirst")}</option>
            <option value="throughput">{t("combo.selectionThroughput")}</option>
          </select>
        </div>

        <div className="form-row" style={{ gap: 4, marginBottom: 4 }}>
          <button
            className="btn-outline btn-xs"
            onClick={() => { setShowProviders(!showProviders); setShowChannels(false); }}
          >
            {showProviders ? t("combo.providersCollapse") : t("combo.providersExpand", { count: providers.length })}
          </button>
          <button
            className="btn-outline btn-xs"
            onClick={() => { setShowChannels(!showChannels); setShowProviders(false); }}
          >
            {showChannels ? t("combo.channelsCollapse") : t("combo.channelsExpand", { count: stepChannels.length })}
          </button>
        </div>

        {showProviders && (
          <div className="candidate-provider-list" style={{ marginTop: 4 }}>
            {newProviderError && <div className="error-msg" style={{ fontSize: 11, margin: "2px 0" }}>{newProviderError}</div>}
            <div className="form-row" style={{ gap: 4, flexWrap: "wrap" }}>
              <select
                value={newProviderChannel}
                onChange={(e) => setNewProviderChannel(e.target.value)}
                style={{ flex: 1, minWidth: 120, fontSize: 12 }}
              >
                <option value="">{t("combo.selectChannel")}</option>
                {channels
                  .filter((ch) => !(providers as Array<{channel_id: string; model: string; priority: number}>).some((p) => p.channel_id === ch.channel_id))
                  .map((ch) => (
                    <option key={ch.channel_id} value={ch.channel_id}>
                      {ch.display_name || ch.channel_id}
                    </option>
                  ))}
              </select>
              <input
                type="text"
                value={newProviderModel}
                onChange={(e) => setNewProviderModel(e.target.value)}
                placeholder={t("combo.providerModelOptional")}
                style={{ flex: 1, minWidth: 100, fontSize: 12 }}
              />
              <input
                type="number"
                value={newProviderPriority}
                onChange={(e) => setNewProviderPriority(Number(e.target.value))}
                placeholder={t("combo.providerPriority")}
                style={{ width: 72, fontSize: 12 }}
              />
              <button className="btn-primary btn-xs" onClick={handleAddProvider}>+</button>
            </div>
            {providers.length > 0 && (
              <div className="provider-list" style={{ marginTop: 4 }}>
                {(providers as Array<{channel_id: string; model: string; priority: number}>).map((p, pIdx) => {
                  const ch = channels.find((c) => c.channel_id === p.channel_id);
                  return (
                    <div key={pIdx} className="provider-item" style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12, padding: "2px 0" }}>
                      <span className="badge" style={{ fontSize: 10, background: "#e9ecef", padding: "1px 4px", borderRadius: 3 }}>P{p.priority}</span>
                      <span>{ch?.display_name || p.channel_id}</span>
                      {p.model && <span className="text-muted" style={{ color: "#888", fontSize: 11 }}>→ {p.model}</span>}
                      <button className="btn-danger btn-xs" onClick={() => onRemoveProvider(index, pIdx)} style={{ marginLeft: "auto" }}>×</button>
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        )}

        {showChannels && (
          <div className="channel-toggle-list" style={{ marginTop: 4 }}>
            <div className="form-row" style={{ gap: 4, flexWrap: "wrap" }}>
              {channels.map((ch) => {
                const selected = stepChannels.includes(ch.channel_id);
                return (
                  <button
                    key={ch.channel_id}
                    className={`btn-xs ${selected ? "btn-primary" : "btn-outline"}`}
                    onClick={() => onToggleChannel(index, ch.channel_id)}
                    disabled={ch.enabled === false}
                    title={ch.enabled === false ? t("channel.disabled") : undefined}
                    style={{ fontSize: 11, opacity: ch.enabled === false ? 0.5 : 1 }}
                  >
                    {ch.display_name || ch.channel_id}
                  </button>
                );
              })}
            </div>
          </div>
        )}
      </div>

      <button onClick={() => onRemove(index)} className="btn-danger btn-sm">
        {t("channel.delete")}
      </button>
    </div>
  );
}

