import type { ModelComboStep } from "./types";

// serializeComboSteps serializes combo steps for cloud sync with the FULL
// step shape. The previous implementation wrote only channel_id + model,
// silently dropping providers/channels/selection_policy/fallback flags on
// every save, so the cloud copy diverged from the local one (CB-7).
export function serializeComboSteps(steps: ModelComboStep[]): string {
  return JSON.stringify(
    (steps || []).map((s) => ({
      channel_id: s.channel_id || "",
      model: s.model || "",
      step_role: s.step_role || "",
      providers: s.providers || [],
      channels: s.channels || [],
      selection_policy: s.selection_policy || "",
      allow_provider_fallback: !!s.allow_provider_fallback,
      allow_cross_provider_fallback: !!s.allow_cross_provider_fallback,
    })),
  );
}

// parseComboSteps restores steps fetched from the cloud, keeping every
// field serializeComboSteps wrote. Unknown/absent fields fall back to the
// same defaults the local editor uses.
export function parseComboSteps(raw: unknown): ModelComboStep[] {
  if (!Array.isArray(raw)) return [];
  return raw.map((item) => {
    const s = (item || {}) as Record<string, any>;
    return {
      channel_id: typeof s.channel_id === "string" ? s.channel_id : "",
      model: typeof s.model === "string" ? s.model : "",
      step_role: s.step_role || undefined,
      providers: Array.isArray(s.providers) ? s.providers : undefined,
      channels: Array.isArray(s.channels) ? s.channels : undefined,
      selection_policy: s.selection_policy || undefined,
      allow_provider_fallback: !!s.allow_provider_fallback,
      allow_cross_provider_fallback: !!s.allow_cross_provider_fallback,
    } as ModelComboStep;
  });
}
