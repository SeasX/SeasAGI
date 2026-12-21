import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { parseComboSteps, serializeComboSteps } from "../utils/comboSteps";
import { DndContext, closestCenter, PointerSensor, useSensor, useSensors, type DragEndEvent } from "@dnd-kit/core";
import { SortableContext, verticalListSortingStrategy } from "@dnd-kit/sortable";
import { useAppStore } from "../stores/appStore";
import * as cmd from "../utils/commands";
import { getErrorMessage } from "../utils/errors";
import type { Channel, MITMRoutingRule, ModelCombo, ModelComboStep, ProviderHealthSummary, QuickStrategy, QuickStrategyAlias } from "../utils/types";
import type { ActiveGrant } from "../utils/commands";
import { useTranslation } from "../i18n";
import { validateForm, comboFormSchema } from "../utils/validation";
import { SortableStepCard, grantStateOf, grantStateBadge, GRANT_CHANNEL_PREFIX, costScoreOf, grantIdFromChannel } from "./combo/SortableStepCard";

type ComboTab = "combos" | "templates";

function formatGrantExpiry(expiresAt?: string): string {
  if (!expiresAt) return "-";
  const d = new Date(expiresAt);
  return Number.isNaN(d.getTime()) ? "-" : d.toLocaleDateString();
}

// Step display text: Token market asset steps render as "market asset:{id} / model"
function formatStepLabel(step: ModelComboStep, t: (key: string) => string): string {
  if (step.channel_id && step.channel_id.startsWith(GRANT_CHANNEL_PREFIX)) {
    return `${t("combo.marketAssetSelectGroup")}:${grantIdFromChannel(step.channel_id).slice(0, 8)} / ${step.model}`;
  }
  return step.channel_id ? `${step.channel_id} / ${step.model}` : step.model;
}

const emptyDraft = (): ModelCombo => ({
  name: "",
  description: "",
  tags: [],
  steps: [{ channel_id: "", model: "" }],
  models: [],
  strategy: "fallback",
  sticky_uses: 1,
});

/* ── M4.3 strategy profile helpers ── */

// Cost estimation (heuristic): lightweight model names → low cost, flagship → high cost; no pricing API, so tier by model name
const clamp01 = (v: number) => Math.max(0.05, Math.min(1, v));

// Derive the four-dimension profile in real time from current steps + Provider health data (use conservative defaults when no data)
function radarScores(steps: ModelComboStep[], health: ProviderHealthSummary[]) {
  const valid = steps.filter((s) => s.model);
  const known = valid
    .map((s) => health.find((h) => h.provider_id === s.channel_id))
    .filter((h): h is ProviderHealthSummary => !!h);
  const avg = (arr: number[]) => (arr.length ? arr.reduce((a, b) => a + b, 0) / arr.length : 0);
  const quality = known.length ? clamp01(avg(known.map((h) => h.avg_success_rate))) : 0.8;
  const latency = known.length ? avg(known.map((h) => h.avg_latency_ms)) : 1200;
  const speed = clamp01(1 - latency / 4000);
  const penalty = known.length ? avg(known.map((h) => h.avg_penalty_score)) : 0.1;
  const circuits = known.reduce((s, h) => s + h.circuit_open_count, 0);
  const stability = clamp01(quality - penalty * 0.5 - circuits * 0.15);
  const cost = valid.length ? clamp01(avg(valid.map((s) => costScoreOf(s.model)))) : 0.5;
  return { quality, cost, speed, stability };
}

// Pure SVG four-dimension radar chart (zero dependency), rescales in real time as you edit
function StrategyRadar({ steps, health, t }: {
  steps: ModelComboStep[];
  health: ProviderHealthSummary[];
  t: (key: string, vars?: any) => string;
}) {
  const s = radarScores(steps, health);
  const axes = [
    { key: "combo.radarQuality", value: s.quality },
    { key: "combo.radarCost", value: s.cost },
    { key: "combo.radarSpeed", value: s.speed },
    { key: "combo.radarStability", value: s.stability },
  ];
  const cx = 100, cy = 100, R = 72;
  const pt = (i: number, r: number) => {
    const angle = -Math.PI / 2 + (i * Math.PI) / 2;
    return [cx + Math.cos(angle) * r, cy + Math.sin(angle) * r] as const;
  };
  const ring = (r: number) => axes.map((_, i) => pt(i, r).join(",")).join(" ");
  const data = axes.map((a, i) => pt(i, R * a.value).join(",")).join(" ");
  const fmt = (v: number) => (v * 100).toFixed(0);
  return (
    <div className="radar-box">
      <svg className="radar-svg" width={200} height={200} viewBox="0 0 200 200">
        {[0.33, 0.66, 1].map((f) => (
          <polygon key={f} points={ring(R * f)} fill="none" stroke="var(--border-strong)" strokeWidth={1} />
        ))}
        {axes.map((_, i) => {
          const [x, y] = pt(i, R);
          return <line key={i} x1={cx} y1={cy} x2={x} y2={y} stroke="var(--border-strong)" strokeWidth={1} />;
        })}
        <polygon points={data} fill="rgba(88,101,242,0.25)" stroke="var(--primary)" strokeWidth={2} />
        {axes.map((a, i) => {
          const [x, y] = pt(i, R * a.value);
          return <circle key={i} cx={x} cy={y} r={3} fill="var(--primary)" />;
        })}
      </svg>
      <div className="radar-legend">
        {axes.map((a) => (
          <div key={a.key} className="radar-legend-row">
            <span>{t(a.key)}</span>
            <span className="radar-legend-value">{fmt(a.value)}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

export function ComboPage({ embedded, showTemplatesTab }: { embedded?: boolean; showTemplatesTab?: boolean }) {
  const { t } = useTranslation();
  const auth = useAppStore((s) => s.auth);
  const combos = useAppStore((s) => s.combos);
  const templates = useAppStore((s) => s.templates);
  const quickStrategies = useAppStore((s) => s.quickStrategies);
  const setCombos = useAppStore((s) => s.setCombos);
  const setTemplates = useAppStore((s) => s.setTemplates);
  const setQuickStrategies = useAppStore((s) => s.setQuickStrategies);

  const [channels, setChannels] = useState<Channel[]>([]);
  const [activeTab, setActiveTab] = useState<ComboTab>(showTemplatesTab ? "templates" : "combos");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [templateError, setTemplateError] = useState("");
  const [templateSearch, setTemplateSearch] = useState("");
  const [editing, setEditing] = useState<ModelCombo | null>(null);
  const [editingSource, setEditingSource] = useState<"create" | "edit" | "template">("create");
  const [originalName, setOriginalName] = useState("");
  const [tagsInput, setTagsInput] = useState("");
  const [cloudCombos, setCloudCombos] = useState<ModelCombo[]>([]);
  const [syncing, setSyncing] = useState(false);
  const [syncMsg, setSyncMsg] = useState("");
  // M4.3: fetch Provider health when the editor opens, used by the radar chart and step health dots
  const [providerHealth, setProviderHealth] = useState<ProviderHealthSummary[]>([]);
  // P1-9: Token market purchased grants (Grant), referenced by Combo steps via grant://
  const [grants, setGrants] = useState<ActiveGrant[]>([]);
  // P3-17: reverse references — which MITM routing rules point to the current Combo
  const [mitmRules, setMitmRules] = useState<MITMRoutingRule[]>([]);
  const [searchParams] = useSearchParams();
  const deepLinkDone = useRef(false);

  const loadPageData = async () => {
    setLoading(true);
    setError("");
    setTemplateError("");
    try {
      const [comboItems, channelItems, quickStrategyItems] = await Promise.all([
        cmd.listModelCombos(),
        cmd.listChannels(),
        cmd.getQuickStrategies().catch(() => [] as QuickStrategy[]),
      ]);
      setCombos(comboItems || []);
      setChannels(channelItems || []);
      setQuickStrategies(quickStrategyItems || []);
      if (auth.is_logged_in) {
        try {
          const [templateItems, cloudItems] = await Promise.all([
            cmd.getOfficialComboTemplates(),
            cmd.fetchCloudCombos().catch(() => [] as Record<string, any>[]),
          ]);
          setTemplates((templateItems || []) as ModelCombo[]);
          // Map cloud combos to local ModelCombo format
          setCloudCombos((cloudItems || []).map((cc: Record<string, any>) => ({
            combo_id: cc.combo_id,
            name: cc.logical_name || cc.display_name || cc.combo_id,
            logical_name: cc.logical_name,
            display_name: cc.display_name,
            description: cc.description,
            tags: cc.tags ? (typeof cc.tags === 'string' ? JSON.parse(cc.tags) : cc.tags) : [],
            quick_strategy: cc.quick_strategy,
            task_profile: cc.task_profile,
            steps: parseComboSteps(cc.steps),
            tiers: cc.tiers && typeof cc.tiers === "object"
              ? Object.fromEntries(Object.entries(cc.tiers as Record<string, any>).map(([k, v]) => [k, { steps: parseComboSteps((v as any)?.steps) }]))
              : undefined,
            strategy: cc.strategy || "fallback",
            sticky_uses: cc.sticky_uses || 1,
            status: cc.status,
            source: "cloud",
            version: cc.version,
          })));
        } catch (err) {
          setTemplates([]);
          setTemplateError(getErrorMessage(err, t("template.loadFailed")));
        }
      } else {
        setTemplates([]);
        setCloudCombos([]);
      }
    } catch (err) {
      setError(getErrorMessage(err, t("combo.loadFailed")));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadPageData();
  }, [auth.is_logged_in]);

  useEffect(() => {
    if (!editing) return;
    void cmd.getProviderHealthSummary().then((h) => setProviderHealth(h || [])).catch(() => setProviderHealth([]));
  }, [editing !== null]);

  // P1-9: load Token market assets after login, for editor references and remaining/expiry display
  useEffect(() => {
    if (!auth.is_logged_in) {
      setGrants([]);
      return;
    }
    void cmd.fetchActiveGrants().then((g) => setGrants(g || [])).catch(() => setGrants([]));
  }, [auth.is_logged_in]);

  // P3-17: load MITM routing rules to show "which rules point to this Combo".
  useEffect(() => {
    void cmd.getMITMRoutingConfig().then((cfg) => setMitmRules(cfg.rules || [])).catch(() => setMitmRules([]));
  }, []);

  // Merge local and cloud combos for display, dedup by logical_name
  const allCombos = useMemo(() => {
    const localSet = new Set(combos.map((c) => c.name));
    const merged = [...combos];
    for (const cc of cloudCombos) {
      if (!localSet.has(cc.name)) {
        merged.push(cc);
      }
    }
    return merged;
  }, [combos, cloudCombos]);

  const templateResults = useMemo(() => {
    const keyword = templateSearch.trim().toLowerCase();
    if (!keyword) return templates;
    return templates.filter((item) => {
      return (
        item.name.toLowerCase().includes(keyword) ||
        item.description?.toLowerCase().includes(keyword) ||
        item.tags?.some((tag) => tag.toLowerCase().includes(keyword))
      );
    });
  }, [templateSearch, templates]);

  const openCreate = () => {
    setOriginalName("");
    setTagsInput("");
    setEditingSource("create");
    setEditing(emptyDraft());
  };

  const openEdit = (combo: ModelCombo) => {
    setOriginalName(combo.name);
    setTagsInput((combo.tags || []).join(", "));
    setEditingSource("edit");
    setEditing({
      ...combo,
      steps: combo.steps?.length ? combo.steps : [{ channel_id: "", model: "" }],
    });
  };

  const openFromTemplate = (template: ModelCombo) => {
    setOriginalName("");
    setTagsInput((template.tags || []).join(", "));
    setEditingSource("template");
    setEditing({
      ...template,
      name: "",
      steps: template.steps?.length ? template.steps : [{ channel_id: "", model: "" }],
    });
  };

  const closeEditor = () => {
    setEditing(null);
    setOriginalName("");
    setTagsInput("");
  };

  // P3-17: deep link ?combo=NAME — open the editor directly from the MITM rule card's "view this Combo config".
  useEffect(() => {
    if (deepLinkDone.current) return;
    const cname = searchParams.get("combo");
    if (!cname || !allCombos.length) return;
    const target = allCombos.find((c) => c.name === cname);
    if (!target) return;
    deepLinkDone.current = true;
    setActiveTab("combos");
    openEdit(target);
  }, [searchParams, allCombos]);

  // P3-17: MITM rules that point to the currently edited Combo (reverse reference).
  const referencingRules = useMemo(
    () =>
      editing
        ? mitmRules.filter((r) => r.enabled && r.action === "combo" && r.combo_name === editing.name)
        : [],
    [editing, mitmRules],
  );

  const updateStep = (index: number, key: "channel_id" | "model", value: string) => {
    if (!editing) return;
    const nextSteps = editing.steps.map((step, stepIndex) => (stepIndex === index ? { ...step, [key]: value } : step));
    setEditing({ ...editing, steps: nextSteps });
  };

  const updateStepMeta = (index: number, key: string, value: any) => {
    if (!editing) return;
    const nextSteps = editing.steps.map((step, stepIndex) =>
      stepIndex === index ? { ...step, [key]: value } : step
    );
    setEditing({ ...editing, steps: nextSteps });
  };

  const addStepProvider = (stepIndex: number, provider: { channel_id: string; model: string; priority: number }) => {
    if (!editing) return;
    const nextSteps = editing.steps.map((step, index) => {
      if (index !== stepIndex) return step;
      const providers = [...(step.providers || []), provider];
      return { ...step, providers };
    });
    setEditing({ ...editing, steps: nextSteps });
  };

  const removeStepProvider = (stepIndex: number, providerIndex: number) => {
    if (!editing) return;
    const nextSteps = editing.steps.map((step, index) => {
      if (index !== stepIndex) return step;
      const providers = (step.providers || []).filter((_, pIdx) => pIdx !== providerIndex);
      return { ...step, providers };
    });
    setEditing({ ...editing, steps: nextSteps });
  };

  const toggleStepChannel = (stepIndex: number, channelId: string) => {
    if (!editing) return;
    const nextSteps = editing.steps.map((step, index) => {
      if (index !== stepIndex) return step;
      const channels = step.channels || [];
      if (channels.includes(channelId)) {
        return { ...step, channels: channels.filter((c) => c !== channelId) };
      }
      return { ...step, channels: [...channels, channelId] };
    });
    setEditing({ ...editing, steps: nextSteps });
  };

  const addStep = () => {
    if (!editing) return;
    setEditing({
      ...editing,
      steps: [...(editing.steps || []), { channel_id: "", model: "" }],
    });
  };

  // P1-9: add a Token market asset as one step of the combo (channel_id = grant://{id})
  const addGrantStep = (grantId: string) => {
    if (!editing) return;
    if (editing.steps.some((s) => s.channel_id === GRANT_CHANNEL_PREFIX + grantId)) return;
    setEditing({
      ...editing,
      // Enable market priority by default when adding a market asset step (P3-21).
      market_priority: editing.market_priority !== false,
      steps: [...(editing.steps || []), { channel_id: GRANT_CHANNEL_PREFIX + grantId, model: "" }],
    });
  };

  const removeStep = (index: number) => {
    if (!editing) return;
    const nextSteps = editing.steps.filter((_, stepIndex) => stepIndex !== index);
    setEditing({
      ...editing,
      steps: nextSteps.length ? nextSteps : [{ channel_id: "", model: "" }],
    });
  };

  const applyQuickStrategy = (alias: QuickStrategyAlias) => {
    const strategies: Record<QuickStrategyAlias, { name: string; description: string; strategy: string; steps: { channel_id: string; model: string }[] }> = {
      quality_first: {
        name: t("combo.qualityFirst"),
        description: t("combo.qualityFirstDesc"),
        strategy: "fallback",
        steps: [
          { channel_id: "anthropic", model: "claude-opus-4-8" },
          { channel_id: "openai", model: "gpt-4o" },
          { channel_id: "anthropic", model: "claude-sonnet-5" },
        ],
      },
      cost_first: {
        name: t("combo.costFirst"),
        description: t("combo.costFirstDesc"),
        strategy: "fallback",
        steps: [
          { channel_id: "openrouter", model: "minimax/minimax-m3" },
          { channel_id: "google", model: "gemini-2.5-flash" },
          { channel_id: "openai", model: "gpt-4o-mini" },
        ],
      },
      balanced: {
        name: t("combo.balanced"),
        description: t("combo.balancedDesc"),
        strategy: "fallback",
        steps: [
          { channel_id: "openai", model: "gpt-4o" },
          { channel_id: "google", model: "gemini-2.5-flash" },
          { channel_id: "openai", model: "gpt-4o-mini" },
        ],
      },
      stable_first: {
        name: t("combo.stableFirst"),
        description: t("combo.stableFirstDesc"),
        strategy: "fallback",
        steps: [
          { channel_id: "openai", model: "gpt-4o" },
          { channel_id: "anthropic", model: "claude-sonnet-5" },
          { channel_id: "google", model: "gemini-2.5-flash" },
        ],
      },
      speed_first: {
        name: t("combo.speedFirst"),
        description: t("combo.speedFirstDesc"),
        strategy: "fallback",
        steps: [
          { channel_id: "google", model: "gemini-2.5-flash" },
          { channel_id: "openai", model: "gpt-4o-mini" },
          { channel_id: "anthropic", model: "claude-haiku-4-5" },
        ],
      },
      tools_first: {
        name: t("combo.toolsFirst"),
        description: t("combo.toolsFirstDesc"),
        strategy: "fallback",
        steps: [
          { channel_id: "openai", model: "gpt-4o" },
          { channel_id: "anthropic", model: "claude-sonnet-5" },
          { channel_id: "google", model: "gemini-2.5-flash" },
        ],
      },
    };

    const strategy = strategies[alias];
    const matchedQuickStrategy = quickStrategies.find((item) => item.alias === alias);
    setEditing({
      name: strategy.name,
      description: strategy.description,
      tags: ["quick-strategy", alias],
      steps: strategy.steps,
      strategy: strategy.strategy,
      sticky_uses: 1,
      models: strategy.steps.map((s) => s.model),
      quick_strategy: alias,
      task_profile: matchedQuickStrategy?.task_profile,
    });
    setOriginalName("");
    setTagsInput(["quick-strategy", alias].join(", "));
    setEditingSource("create");
  };

  const handleSave = async () => {
    if (!editing) return;
    const payload: ModelCombo = {
      ...editing,
      name: editing.name.trim(),
      description: editing.description?.trim() || "",
      tags: tagsInput.split(",").map((tag) => tag.trim()).filter(Boolean),
      steps: editing.steps.map((step) => ({
        ...step,
        channel_id: step.channel_id?.trim() || "",
        model: step.model.trim(),
      })).filter((step) => step.model),
    };
    if (!payload.name) {
      setError(t("combo.nameRequired"));
      return;
    }
    // Mirror the Go-side rule (internal/config/combos.go): a tiered combo
    // may keep all of its steps inside tiers and legitimately have an
    // empty flat step list.
    const tierStepCount =
      payload.strategy === "tiered"
        ? Object.values(payload.tiers || {}).reduce((n, tier) => n + (tier?.steps?.length || 0), 0)
        : 0;
    if (!payload.steps.length && tierStepCount === 0) {
      setError(t("combo.stepsSuccessRequired"));
      return;
    }
    const v = validateForm(comboFormSchema, payload);
    if (!v.success) {
      setError(Object.values(v.errors).join("; "));
      return;
    }

    try {
      setSaving(true);
      setError("");
      if (editingSource === "edit" && originalName && originalName !== payload.name) {
        await cmd.deleteModelCombo(originalName);
      }
      await cmd.saveModelCombo(payload);

      // If logged in, also sync to cloud
      if (auth.is_logged_in) {
        try {
          const stepsJSON = serializeComboSteps(payload.steps);
          const logicalName = payload.logical_name || payload.name.toLowerCase().replace(/\s+/g, "-");
          // If this combo already exists in the cloud, update it in place;
          // pushing again would fork local and cloud copies (CB-7).
          const existingCloud = cloudCombos.find(
            (cc) => (cc.logical_name || cc.name) === logicalName && cc.combo_id,
          );
          if (existingCloud?.combo_id) {
            await cmd.updateCloudCombo(
              existingCloud.combo_id,
              payload.display_name || payload.name,
              payload.description || "",
              payload.strategy,
              payload.sticky_uses,
              (payload as any).status || existingCloud.status || "draft",
              payload.quick_strategy || "",
              payload.task_profile || {},
              stepsJSON
            );
          } else {
            await cmd.pushCloudCombo(
              logicalName,
              payload.display_name || payload.name,
              payload.description || "",
              payload.strategy,
              payload.sticky_uses,
              payload.quick_strategy || "",
              payload.task_profile || {},
              stepsJSON
            );
          }
        } catch {
          // Cloud sync is best-effort
        }
      }

      const latest = await cmd.listModelCombos();
      setCombos(latest || []);
      closeEditor();
      setActiveTab("combos");
    } catch (err) {
      setError(getErrorMessage(err, t("combo.saveFailed")));
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (name: string) => {
    if (!window.confirm(t("combo.confirmDelete", { name }))) return;
    try {
      // Find combo to get combo_id for cloud delete
      const combo = combos.find((c) => c.name === name) || cloudCombos.find((c) => c.name === name);
      await cmd.deleteModelCombo(name);
      // If it has a combo_id and user is logged in, also delete from cloud
      if (combo?.combo_id && auth.is_logged_in) {
        try {
          await cmd.deleteCloudCombo(combo.combo_id);
        } catch {
          // Cloud delete is best-effort
        }
      }
      const [localCombos, cloudItems] = await Promise.all([
        cmd.listModelCombos(),
        auth.is_logged_in ? cmd.fetchCloudCombos().catch(() => [] as Record<string, any>[]) : Promise.resolve([] as Record<string, any>[]),
      ]);
      setCombos(localCombos || []);
      if (auth.is_logged_in) {
        setCloudCombos((cloudItems || []).map((cc: Record<string, any>) => ({
          combo_id: cc.combo_id,
          name: cc.logical_name || cc.display_name || cc.combo_id,
          logical_name: cc.logical_name,
          display_name: cc.display_name,
          description: cc.description,
          tags: cc.tags ? (typeof cc.tags === 'string' ? JSON.parse(cc.tags) : cc.tags) : [],
          quick_strategy: cc.quick_strategy,
          task_profile: cc.task_profile,
          steps: (cc.steps || []).map((s: Record<string, any>) => ({
            channel_id: s.channel_id,
            model: s.model,
            step_role: s.step_role,
          })),
          strategy: cc.strategy || "fallback",
          sticky_uses: cc.sticky_uses || 1,
          status: cc.status,
          source: "cloud",
          version: cc.version,
        })));
      }
    } catch (err) {
      setError(getErrorMessage(err, t("combo.deleteFailed")));
    }
  };

  const handleSortPreset = async (comboName: string, preset: string) => {
    try {
      await cmd.applyComboSortPreset(comboName, preset);
      setCombos(await cmd.listModelCombos());
    } catch (err) {
      setError(getErrorMessage(err, t("combo.sortPresetFailed")));
    }
  };

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 8 } })
  );

  const handleDragEnd = (event: DragEndEvent) => {
    if (!editing) return;
    const { active, over } = event;
    if (!over || active.id === over.id) return;
    const oldIndex = editing.steps.findIndex((_, i) => `step-${i}` === active.id);
    const newIndex = editing.steps.findIndex((_, i) => `step-${i}` === over.id);
    if (oldIndex === -1 || newIndex === -1) return;
    const steps = [...editing.steps];
    const [moved] = steps.splice(oldIndex, 1);
    steps.splice(newIndex, 0, moved);
    setEditing({ ...editing, steps });
  };

  // --- Tiered combo editing (CB-1): each tier is its own step chain, edited
  // with the same step cards as the default chain. ---
  const TIER_KEYS = ["simple", "medium", "complex"] as const;
  const tierStepsOf = (tier: string) => editing?.tiers?.[tier]?.steps || [];
  const setTierSteps = (tier: string, steps: ModelComboStep[]) => {
    if (!editing) return;
    setEditing({ ...editing, tiers: { ...(editing.tiers || {}), [tier]: { steps } } });
  };
  const updateTierStep = (tier: string) => (index: number, key: "channel_id" | "model", value: string) => {
    setTierSteps(tier, tierStepsOf(tier).map((s, i) => (i === index ? { ...s, [key]: value } : s)));
  };
  const updateTierStepMeta = (tier: string) => (index: number, key: string, value: any) => {
    setTierSteps(tier, tierStepsOf(tier).map((s, i) => (i === index ? { ...s, [key]: value } : s)));
  };
  const removeTierStep = (tier: string) => (index: number) => {
    const next = tierStepsOf(tier).filter((_, i) => i !== index);
    setTierSteps(tier, next.length ? next : [{ channel_id: "", model: "" }]);
  };
  const addTierStepProvider = (tier: string) => (stepIndex: number, provider: { channel_id: string; model: string; priority: number }) => {
    setTierSteps(tier, tierStepsOf(tier).map((s, i) => (i === stepIndex ? { ...s, providers: [...(s.providers || []), provider] } : s)));
  };
  const removeTierStepProvider = (tier: string) => (stepIndex: number, providerIndex: number) => {
    setTierSteps(tier, tierStepsOf(tier).map((s, i) => (i === stepIndex ? { ...s, providers: (s.providers || []).filter((_, pi) => pi !== providerIndex) } : s)));
  };
  const toggleTierStepChannel = (tier: string) => (stepIndex: number, channelId: string) => {
    setTierSteps(
      tier,
      tierStepsOf(tier).map((s, i) => {
        if (i !== stepIndex) return s;
        const chans = s.channels || [];
        return { ...s, channels: chans.includes(channelId) ? chans.filter((c) => c !== channelId) : [...chans, channelId] };
      }),
    );
  };
  const handleTierDragEnd = (tier: string) => (event: DragEndEvent) => {
    const { active, over } = event;
    if (!over || active.id === over.id) return;
    const steps = tierStepsOf(tier);
    const oldIndex = steps.findIndex((_, i) => `tier-${tier}-step-${i}` === active.id);
    const newIndex = steps.findIndex((_, i) => `tier-${tier}-step-${i}` === over.id);
    if (oldIndex === -1 || newIndex === -1) return;
    const next = [...steps];
    const [moved] = next.splice(oldIndex, 1);
    next.splice(newIndex, 0, moved);
    setTierSteps(tier, next);
  };

  if (loading) {
    return <div className="loading">{t("combo.loading")}</div>;
  }

  return (
    <div className={embedded ? "combo-page-embedded" : "page combo-page"}>
      {!embedded && (
        <div className="page-header page-hero">
          <div className="page-hero-head">
            <div className="page-hero-copy">
              <h1>{t("combo.title")}</h1>
              <p className="page-subtitle">{t("combo.subtitle")}</p>
            </div>
            <div className="page-hero-actions">
              <button onClick={() => setActiveTab("templates")} className="btn-secondary">
                {t("settings.templates")}
              </button>
              <button onClick={openCreate} className="btn-primary">
                {t("combo.createCombo")}
              </button>
            </div>
          </div>
          <div className="hero-metrics">
            <div className="hero-metric-card">
              <span className="hero-metric-label">{t("settings.combos")}</span>
              <strong className="hero-metric-value">{allCombos.length}</strong>
            </div>
            <div className="hero-metric-card">
              <span className="hero-metric-label">{t("settings.templates")}</span>
              <strong className="hero-metric-value">{templates.length}</strong>
            </div>
          </div>
        </div>
      )}

      {/* Quick Strategy Toolbar */}
      {!embedded && (
        <div className="quick-strategy-toolbar">
          <div className="quick-strategy-label">{t("combo.quickStrategy")}:</div>
          <div className="quick-strategy-buttons">
            <button 
              className="quick-strategy-btn quality-first" 
              onClick={() => applyQuickStrategy("quality_first")}
              title={t("combo.qualityFirstDesc")}
            >
              {t("combo.qualityFirst")}
            </button>
            <button 
              className="quick-strategy-btn cost-first" 
              onClick={() => applyQuickStrategy("cost_first")}
              title={t("combo.costFirstDesc")}
            >
              {t("combo.costFirst")}
            </button>
            <button 
              className="quick-strategy-btn balanced" 
              onClick={() => applyQuickStrategy("balanced")}
              title={t("combo.balancedDesc")}
            >
              {t("combo.balanced")}
            </button>
            <button 
              className="quick-strategy-btn stable-first" 
              onClick={() => applyQuickStrategy("stable_first")}
              title={t("combo.stableFirstDesc")}
            >
              {t("combo.stableFirst")}
            </button>
            <button 
              className="quick-strategy-btn speed-first" 
              onClick={() => applyQuickStrategy("speed_first")}
              title={t("combo.speedFirstDesc")}
            >
              {t("combo.speedFirst")}
            </button>
            <button 
              className="quick-strategy-btn tools-first" 
              onClick={() => applyQuickStrategy("tools_first")}
              title={t("combo.toolsFirstDesc")}
            >
              {t("combo.toolsFirst")}
            </button>
          </div>
        </div>
      )}

      {error && <div className="error-msg">{error}</div>}

      {!embedded && (
        <div className="tab-bar">
          <button className={activeTab === "combos" ? "active" : ""} onClick={() => setActiveTab("combos")}>
            {t("settings.combos")}
          </button>
          <button className={activeTab === "templates" ? "active" : ""} onClick={() => setActiveTab("templates")}>
            {t("settings.templates")}
          </button>
        </div>
      )}

      {activeTab === "combos" && (
        <div className="tab-content">
          <div className="section-heading">
            <h2>{t("combo.localCombos")}</h2>
            <p className="hint">{t("combo.hint")}</p>
          </div>

          {syncMsg && <div className="info-msg">{syncMsg}</div>}

          <div className="form-row combo-toolbar">
            <button onClick={openCreate} className="btn-primary btn-sm">
              {t("combo.createCombo")}
            </button>
            {auth.is_logged_in && (
              <div className="combo-sync-actions">
                <button
                  onClick={async () => {
                    setSyncing(true);
                    setSyncMsg(t("combo.syncing"));
                    try {
                      const cloudItems = await cmd.fetchCloudCombos();
                      setCloudCombos((cloudItems || []).map((cc: Record<string, any>) => ({
                        combo_id: cc.combo_id,
                        name: cc.logical_name || cc.display_name || cc.combo_id,
                        logical_name: cc.logical_name,
                        display_name: cc.display_name,
                        description: cc.description,
                        tags: cc.tags ? (typeof cc.tags === 'string' ? JSON.parse(cc.tags) : cc.tags) : [],
                        steps: (cc.steps || []).map((s: Record<string, any>) => ({
                          channel_id: s.channel_id,
                          model: s.model,
                          step_role: s.step_role,
                        })),
                        strategy: cc.strategy || "fallback",
                        sticky_uses: cc.sticky_uses || 1,
                        status: cc.status,
                        source: "cloud",
                        version: cc.version,
                      })));
                      setSyncMsg(t("combo.synced"));
                    } catch {
                      setSyncMsg(t("combo.syncFailed"));
                    }
                    setTimeout(() => { setSyncMsg(""); setSyncing(false); }, 3000);
                  }}
                  disabled={syncing}
                  className="btn-secondary btn-sm"
                >
                  {syncing ? t("combo.syncing") : t("combo.syncFromCloud")}
                </button>
              </div>
            )}
          </div>

          {allCombos.length === 0 && <div className="empty-state">{t("combo.noCombos")}</div>}

          {allCombos.length > 0 && (
            <div className="combo-list">
              {allCombos.map((combo) => (
                <div key={`${combo.source || "local"}-${combo.name}`} className="combo-card">
                  <div className="combo-card-main">
                    <div className="combo-card-content">
                      <div className="combo-header">
                        <h3>{combo.display_name || combo.name}</h3>
                        <span className="combo-strategy badge">{combo.strategy}</span>
                        {combo.source && combo.source !== "local" && (
                          <span className={`badge badge-${combo.source}`}>{combo.source}</span>
                        )}
                      </div>
                      {combo.description && <p className="combo-desc">{combo.description}</p>}
                      <div className="combo-models">
                        {(combo.steps || []).map((step, index) => (
                          <span key={`${combo.name}-${index}`} className="model-tag">
                            {formatStepLabel(step, t)}
                          </span>
                        ))}
                      </div>
                      <div className="combo-meta-row">
                        <span>{t("combo.steps", { count: combo.steps?.length || 0 })}</span>
                        <span>{t("combo.stickyUses")}：{combo.sticky_uses}</span>
                        {combo.version && <span>v{combo.version}</span>}
                      </div>
                    </div>
                    <div className="combo-card-side">
                      <div className="combo-actions-row">
                        {combo.source !== "cloud" && (
                          <button onClick={() => openEdit(combo)} className="btn-secondary btn-sm">
                            {t("channel.edit")}
                          </button>
                        )}
                        <button onClick={() => handleDelete(combo.name)} className="btn-danger btn-sm">
                          {t("channel.delete")}
                        </button>
                      </div>
                      <div className="combo-card-chevron" aria-hidden="true">›</div>
                    </div>
                  </div>
                  {combo.strategy === "fallback" && (combo.steps?.length || 0) > 1 && combo.source !== "cloud" && (
                    <div className="combo-card-footer combo-sort-presets">
                      <span className="sort-preset-label">{t("combo.sortPreset")}：</span>
                      <button onClick={() => handleSortPreset(combo.name, "intelligence")} className="btn-outline btn-xs">
                        <span className="preset-icon preset-icon-intelligence" />
                        {t("combo.sortPresetIntelligence")}
                      </button>
                      <button onClick={() => handleSortPreset(combo.name, "speed")} className="btn-outline btn-xs">
                        <span className="preset-icon preset-icon-speed" />
                        {t("combo.sortPresetSpeed")}
                      </button>
                      <button onClick={() => handleSortPreset(combo.name, "budget")} className="btn-outline btn-xs">
                        <span className="preset-icon preset-icon-budget" />
                        {t("combo.sortPresetBudget")}
                      </button>
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {activeTab === "templates" && (
        <div className="tab-content">
          <div className="section-heading">
            <h2>{t("template.title")}</h2>
            <p className="hint">{t("template.cloudHint")}</p>
          </div>
          {templateError && <div className="error-msg">{templateError}</div>}

          {!auth.is_logged_in ? (
            <div className="empty-state">{t("template.loginRequired")}</div>
          ) : (
            <>
              <div className="form-row">
                <div className="form-group">
                  <label>{t("template.searchPlaceholder")}</label>
                  <input value={templateSearch} onChange={(e) => setTemplateSearch(e.target.value)} placeholder={t("template.searchPlaceholder")} />
                </div>
                <div className="form-group combo-filter-action">
                  <label>&nbsp;</label>
                  <button
                    onClick={() => {
                      setTemplateSearch("");
                      void loadPageData();
                    }}
                    className="btn-secondary"
                  >
                    {t("template.refresh")}
                  </button>
                </div>
              </div>

              {templates.length === 0 && <div className="empty-state">{t("template.noTemplates")}</div>}
              {templates.length > 0 && templateResults.length === 0 && <div className="empty-state">{t("template.noMatch")}</div>}

              {templateResults.length > 0 && (
                <div className="combo-list">
                  {templateResults.map((template) => (
                    <div key={template.name} className="combo-card">
                      <div className="combo-card-main">
                        <div className="combo-card-content">
                          <div className="combo-header">
                            <h3>{template.name}</h3>
                            <span className="combo-strategy badge">{template.strategy}</span>
                          </div>
                          {template.description && <p className="combo-desc">{template.description}</p>}
                          {template.tags?.length ? (
                            <div className="combo-models">
                              {template.tags.map((tag) => (
                                <span key={`${template.name}-${tag}`} className="badge badge-blue">
                                  {tag}
                                </span>
                              ))}
                            </div>
                          ) : null}
                          <div className="combo-models">
                            {(template.steps || []).map((step, index) => (
                              <span key={`${template.name}-step-${index}`} className="model-tag">
                                {step.channel_id ? `${step.channel_id} / ${step.model}` : step.model}
                              </span>
                            ))}
                          </div>
                          <div className="combo-meta-row">
                            <span>{t("combo.steps", { count: template.steps?.length || 0 })}</span>
                            <span>{t("combo.stickyUses")}：{template.sticky_uses || 1}</span>
                          </div>
                        </div>
                        <div className="combo-card-side">
                          <div className="combo-actions-row">
                            <button onClick={() => openFromTemplate(template)} className="btn-primary btn-sm">
                              {t("template.apply")}
                            </button>
                          </div>
                          <div className="combo-card-chevron" aria-hidden="true">›</div>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </>
          )}
        </div>
      )}

      {editing && (
        <div className="modal-overlay">
          <div className="modal combo-editor-modal">
            <h2>{editingSource === "edit" ? t("combo.editCombo") : t("combo.createComboTitle")}</h2>

            <div className="form-group">
              <label>{t("combo.comboName")}</label>
              <input value={editing.name} onChange={(e) => setEditing({ ...editing, name: e.target.value })} placeholder={t("combo.comboNamePlaceholder")} />
            </div>

            <div className="form-group">
              <label>{t("combo.description")}</label>
              <textarea value={editing.description || ""} onChange={(e) => setEditing({ ...editing, description: e.target.value })} placeholder={t("combo.descriptionPlaceholder")} />
            </div>

            <div className="form-group">
              <label>{t("combo.tags")}</label>
              <input value={tagsInput} onChange={(e) => setTagsInput(e.target.value)} placeholder={t("combo.tagsPlaceholder")} />
            </div>

            <div className="form-row">
              <div className="form-group">
                <label>{t("combo.strategy")}</label>
                <select value={editing.strategy} onChange={(e) => setEditing({ ...editing, strategy: e.target.value })}>
                  <option value="fallback">fallback</option>
                  <option value="round_robin">round_robin</option>
                  <option value="weighted_round_robin">weighted_round_robin</option>
                  <option value="fill_first">fill_first</option>
                  <option value="priority">priority</option>
                  <option value="fusion">fusion</option>
                  <option value="tiered">tiered</option>
                </select>
              </div>
              <div className="form-group">
                <label>{t("combo.quickStrategy")}</label>
                <select
                  value={editing.quick_strategy || ""}
                  onChange={(e) => {
                    const alias = (e.target.value || undefined) as QuickStrategyAlias | undefined;
                    // Attach mode (CB-10): choosing a quick strategy in the
                    // editor only sets the preference + its task profile on
                    // the current steps; it no longer replaces the chain.
                    const preset = alias ? quickStrategies.find((q) => q.alias === alias) : undefined;
                    setEditing({
                      ...editing,
                      quick_strategy: alias,
                      task_profile: preset ? (preset as any).task_profile || editing.task_profile : editing.task_profile,
                    });
                  }}
                >
                  <option value="">{t("combo.quickStrategyAuto")}</option>
                  <option value="quality_first">{t("combo.qualityFirst")}</option>
                  <option value="cost_first">{t("combo.costFirst")}</option>
                  <option value="balanced">{t("combo.balanced")}</option>
                  <option value="stable_first">{t("combo.stableFirst")}</option>
                  <option value="speed_first">{t("combo.speedFirst")}</option>
                  <option value="tools_first">{t("combo.toolsFirst")}</option>
                </select>
              </div>
              <div className="form-group">
                <label>{t("combo.stickyUses")}</label>
                <input
                  type="number"
                  min={1}
                  value={editing.sticky_uses}
                  onChange={(e) => setEditing({ ...editing, sticky_uses: Number(e.target.value) || 1 })}
                />
              </div>
              {/* P3-21: market priority strategy */}
              <div className="form-group">
                <label>{t("combo.marketPriority")}</label>
                <label className="checkbox-label" style={{ display: "flex", alignItems: "center", gap: 6, marginTop: 6 }}>
                  <input
                    type="checkbox"
                    checked={editing.market_priority !== false}
                    onChange={(e) => setEditing({ ...editing, market_priority: e.target.checked })}
                  />
                  <span className="hint" style={{ marginBottom: 0, fontSize: 12 }}>
                    {editing.market_priority !== false ? t("combo.marketPriorityOn") : t("combo.marketPriorityOff")}
                  </span>
                </label>
              </div>
            </div>

            {editing.strategy === "fusion" && (
              <>
                <div className="form-row">
                  <div className="form-group">
                    <label>{t("combo.fusionJudgeModel")}</label>
                    <input
                      value={editing.fusion_judge_model || ""}
                      onChange={(e) => setEditing({ ...editing, fusion_judge_model: e.target.value })}
                      placeholder={t("combo.fusionJudgeModelPlaceholder")}
                    />
                  </div>
                  <div className="form-group">
                    <label>{t("combo.fusionMaxParallel")}</label>
                    <input
                      type="number"
                      min={1}
                      value={editing.fusion_max_parallel || 0}
                      onChange={(e) => setEditing({ ...editing, fusion_max_parallel: Number(e.target.value) || 0 })}
                    />
                  </div>
                </div>
                <div className="form-group">
                  <label>{t("combo.fusionPrompt")}</label>
                  <input
                    value={editing.fusion_synthesis_prompt || ""}
                    onChange={(e) => setEditing({ ...editing, fusion_synthesis_prompt: e.target.value })}
                    placeholder={t("combo.fusionPromptPlaceholder")}
                  />
                </div>
                <p className="hint">{t("combo.fusionHint")}</p>
              </>
            )}

            {/* P3-17: reverse references — MITM rules pointing to this Combo */}
            {editingSource === "edit" && referencingRules.length > 0 && (
              <div className="info-msg" style={{ marginBottom: 8 }}>
                {t("combo.mitmRuleRefs", { count: referencingRules.length })}
                {referencingRules.map((_, i) => ` #${i + 1}`).join("、")}
                <Link to="/settings?tab=mitm" style={{ marginLeft: 8 }}>{t("combo.mitmRuleRefsView")}</Link>
              </div>
            )}

            <StrategyRadar steps={editing.steps} health={providerHealth} t={t} />

            {/* P1-9: Token market asset group */}
            <div className="combo-market-assets">
              <div className="section-title">{t("combo.marketAssets")}</div>
              <p className="hint">{t("combo.marketAssetsHint")}</p>
              {!auth.is_logged_in ? (
                <p className="hint">{t("combo.marketAssetsLogin")}</p>
              ) : grants.length === 0 ? (
                <p className="hint">{t("combo.marketAssetsEmpty")}</p>
              ) : (
                <div className="market-asset-list">
                  {grants.map((g) => {
                    const gid = String(g.grant_id || "");
                    const state = grantStateOf(g);
                    const badge = grantStateBadge(state);
                    const already = editing.steps.some((s) => s.channel_id === GRANT_CHANNEL_PREFIX + gid);
                    return (
                      <div key={gid} className="market-asset-item">
                        <span className="market-asset-name">Grant {gid.slice(0, 12)}</span>
                        <span className={`badge ${badge.cls}`}>{t(badge.key)}</span>
                        <span className="hint" style={{ marginBottom: 0 }}>
                          {t("combo.marketAssetRemaining")}：${Number(g.remaining_quota ?? 0).toFixed(2)} ·{" "}
                          {Number(g.remaining_tokens ?? 0).toLocaleString()} tokens
                        </span>
                        <span className="hint" style={{ marginBottom: 0 }}>
                          {t("combo.marketAssetExpires")} {formatGrantExpiry(g.expires_at)}
                        </span>
                        <button
                          type="button"
                          className="btn-outline btn-xs"
                          disabled={already}
                          onClick={() => addGrantStep(gid)}
                        >
                          {already ? "✓" : t("combo.marketAssetAdd")}
                        </button>
                        {/* P3-22: quick renewal — jump to Token market to expand / renew */}
                        <Link to="/token-market" className="btn-outline btn-xs" title={t("combo.marketAssetRechargeTitle")}>
                          {t("combo.marketAssetRecharge")}
                        </Link>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <DndContext sensors={sensors} collisionDetection={closestCenter} onDragEnd={handleDragEnd}>
              <SortableContext items={editing.steps.map((_, i) => `step-${i}`)} strategy={verticalListSortingStrategy}>
                <div className="combo-step-list">
                  <div className="section-title">{t("combo.stepChain")}</div>
                  {editing.steps.map((step, index) => (
                    <div key={`step-wrap-${index}`}>
                      <SortableStepCard id={`step-${index}`} step={step} index={index} channels={channels} grants={grants} health={providerHealth} onUpdate={updateStep} onRemove={removeStep} onUpdateMeta={updateStepMeta} onAddProvider={addStepProvider} onRemoveProvider={removeStepProvider} onToggleChannel={toggleStepChannel} t={t} />
                      {index < editing.steps.length - 1 && (
                        <div className="combo-step-flow" aria-hidden="true">
                          <span className="combo-step-flow-line" />
                          <span className="combo-step-flow-arrow">▼</span>
                          <span className="combo-step-flow-label">{t("combo.flowFallback")}</span>
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              </SortableContext>
            </DndContext>

            <button onClick={addStep} className="btn-secondary">
              {t("combo.addStep")}
            </button>

            {editing.strategy === "tiered" && (
              <div className="combo-tiers" style={{ marginTop: 16 }}>
                <div className="section-title">{t("combo.tieredTitle")}</div>
                <p className="hint" style={{ fontSize: 12 }}>{t("combo.tieredHint")}</p>
                {TIER_KEYS.map((tier) => (
                  <div key={tier} className="combo-tier-block" style={{ marginTop: 12 }}>
                    <div className="section-title">{t(`combo.tier_${tier}`)}</div>
                    <DndContext sensors={sensors} collisionDetection={closestCenter} onDragEnd={handleTierDragEnd(tier)}>
                      <SortableContext items={tierStepsOf(tier).map((_, i) => `tier-${tier}-step-${i}`)} strategy={verticalListSortingStrategy}>
                        <div className="combo-step-list">
                          {tierStepsOf(tier).map((step, index) => (
                            <div key={`tier-${tier}-wrap-${index}`}>
                              <SortableStepCard id={`tier-${tier}-step-${index}`} step={step} index={index} channels={channels} grants={grants} health={providerHealth} onUpdate={updateTierStep(tier)} onRemove={removeTierStep(tier)} onUpdateMeta={updateTierStepMeta(tier)} onAddProvider={addTierStepProvider(tier)} onRemoveProvider={removeTierStepProvider(tier)} onToggleChannel={toggleTierStepChannel(tier)} t={t} />
                              {index < tierStepsOf(tier).length - 1 && (
                                <div className="combo-step-flow" aria-hidden="true">
                                  <span className="combo-step-flow-line" />
                                  <span className="combo-step-flow-arrow">▼</span>
                                  <span className="combo-step-flow-label">{t("combo.flowFallback")}</span>
                                </div>
                              )}
                            </div>
                          ))}
                        </div>
                      </SortableContext>
                    </DndContext>
                    <button
                      onClick={() => setTierSteps(tier, [...tierStepsOf(tier), { channel_id: "", model: "" }])}
                      className="btn-secondary"
                    >
                      {t("combo.addStep")}
                    </button>
                  </div>
                ))}
              </div>
            )}

            {error && <div className="error-msg">{error}</div>}

            <div className="modal-actions">
              <button onClick={closeEditor} className="btn-secondary">
                {t("combo.cancel")}
              </button>
              <button onClick={handleSave} className="btn-primary" disabled={saving}>
                {saving ? t("combo.saving") : t("combo.save")}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
