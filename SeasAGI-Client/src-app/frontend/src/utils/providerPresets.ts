// Provider presets for the quick-add channel flow (UX-4, 用户旅程.12.20).
// Base URLs and starter model lists mirror a hand-picked subset of the
// backend preset table (internal/presets/service.go); the backend test
// TestTSPresetMirrorMatchesBackend fails when a shared row drifts.
// key_prefixes lists only prefixes that identify a provider
// unambiguously; a generic "sk-" key matches nothing on purpose — the
// user then picks the provider from the chip list instead of the app
// guessing wrong and sending the key to the wrong endpoint.
export interface ProviderPreset {
  id: string;
  label: string;
  provider_type: string;
  base_url: string;
  models: string[];
  key_prefixes: string[];
}

export const PROVIDER_PRESETS: ProviderPreset[] = [
  { id: "openai", label: "OpenAI", provider_type: "openai", base_url: "https://api.openai.com/v1", models: ["gpt-4o", "gpt-4o-mini", "o3", "o4-mini"], key_prefixes: ["sk-proj-", "sk-svcacct-"] },
  { id: "anthropic", label: "Anthropic", provider_type: "anthropic", base_url: "https://api.anthropic.com/v1", models: ["claude-sonnet-4-20250514", "claude-opus-4-20250514", "claude-haiku-3-5-20241022"], key_prefixes: ["sk-ant-"] },
  { id: "gemini", label: "Google Gemini", provider_type: "gemini", base_url: "https://generativelanguage.googleapis.com/v1beta", models: ["gemini-2.5-pro", "gemini-2.5-flash"], key_prefixes: ["AIza"] },
  { id: "openrouter", label: "OpenRouter", provider_type: "openai", base_url: "https://openrouter.ai/api/v1", models: ["claude-sonnet-4-20250514", "gpt-4o", "gemini-2.5-pro"], key_prefixes: ["sk-or-"] },
  { id: "groq", label: "Groq", provider_type: "openai", base_url: "https://api.groq.com/openai/v1", models: ["llama-3.3-70b", "mixtral-8x7b"], key_prefixes: ["gsk_"] },
  { id: "deepseek", label: "DeepSeek", provider_type: "deepseek", base_url: "https://api.deepseek.com/v1", models: ["deepseek-chat", "deepseek-reasoner"], key_prefixes: [] },
  { id: "moonshot", label: "Moonshot (Kimi)", provider_type: "openai", base_url: "https://api.moonshot.cn/v1", models: ["moonshot-v1-128k"], key_prefixes: [] },
  { id: "zhipu", label: "智谱 AI (GLM)", provider_type: "openai", base_url: "https://open.bigmodel.cn/api/paas/v4", models: ["glm-4", "glm-4-flash"], key_prefixes: [] },
  { id: "qwen", label: "通义千问", provider_type: "openai", base_url: "https://dashscope.aliyuncs.com/compatible-mode/v1", models: ["qwen-max", "qwen-plus", "qwen-turbo"], key_prefixes: [] },
  { id: "minimax", label: "MiniMax", provider_type: "openai", base_url: "https://api.minimax.chat/v1", models: ["minimax-m2.7"], key_prefixes: [] },
  { id: "mistral", label: "Mistral AI", provider_type: "openai", base_url: "https://api.mistral.ai/v1", models: ["mistral-large", "mistral-small", "codestral"], key_prefixes: [] },
  { id: "siliconflow", label: "硅基流动", provider_type: "openai", base_url: "https://api.siliconflow.cn/v1", models: ["deepseek-chat", "qwen2.5-72b"], key_prefixes: [] },
  { id: "cliproxyapi", label: "CLIProxyAPI 本地", provider_type: "openai", base_url: "http://127.0.0.1:8317/v1", models: [], key_prefixes: [] },
  { id: "ccswitch", label: "CC Switch 本地", provider_type: "openai", base_url: "http://127.0.0.1:15721/v1", models: [], key_prefixes: [] },
  { id: "glm-coding-plan", label: "GLM Coding Plan", provider_type: "openai", base_url: "https://open.bigmodel.cn/api/coding/paas/v4", models: ["glm-5.4", "glm-5.3"], key_prefixes: [] },
  { id: "kimi-code", label: "Kimi Code", provider_type: "openai", base_url: "https://api.kimi.com/coding/v1", models: ["kimi-for-coding", "k3"], key_prefixes: [] },
  { id: "minimax-token-plan", label: "MiniMax Token Plan", provider_type: "openai", base_url: "https://api.minimax.io/v1", models: ["MiniMax-M4"], key_prefixes: ["sk-cp-"] },
];

export function detectProviderPreset(apiKey: string): ProviderPreset | null {
  // Tolerate common paste shapes: a leading "Bearer " or wrapping
  // quotes from a config file. Matching stays exact after that —
  // a generic "sk-" still matches nothing on purpose.
  const key = apiKey.trim().replace(/^Bearer\s+/i, "").replace(/^["']|["']$/g, "").trim();
  if (!key) return null;
  for (const preset of PROVIDER_PRESETS) {
    if (preset.key_prefixes.some((p) => key.startsWith(p))) return preset;
  }
  return null;
}

// Base URL autofill for the full channel form, keyed by the form's
// provider_type values. Only applied while the field is empty or still
// holds another preset's URL, so a hand-typed custom URL is never
// overwritten.
export const FORM_PROVIDER_BASE_URLS: Record<string, string> = {
  openai: "https://api.openai.com/v1",
  anthropic: "https://api.anthropic.com/v1",
  gemini: "https://generativelanguage.googleapis.com/v1beta",
  openrouter: "https://openrouter.ai/api/v1",
  deepseek: "https://api.deepseek.com/v1",
  mistral: "https://api.mistral.ai/v1",
  qwen: "https://dashscope.aliyuncs.com/compatible-mode/v1",
  minimax: "https://api.minimax.chat/v1",
  moonshot: "https://api.moonshot.cn/v1",
  zhipu: "https://open.bigmodel.cn/api/paas/v4",
};
