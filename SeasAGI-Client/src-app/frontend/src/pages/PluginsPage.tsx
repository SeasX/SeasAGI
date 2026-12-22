import { useState, useEffect } from 'react';
import { useTranslation } from '../i18n';
import {
  listPlugins, togglePlugin, getPluginHooks, getPluginAuditLog,
  getAppConfig, getRateLimitConfig, setRateLimitConfig, setRTKSettings,
  setContextCompactSettings,
  updateRoutingSettings, setBudgetGuardBlock, setWebhookNotifyURL,
} from '../utils/commands';
import type { AppConfig } from '../utils/types';
import { RateLimitPanel } from './settings/RateLimitPanel';
import { MCPGatewayPanel } from './settings/MCPGatewayPanel';

interface Plugin {
  name: string;
  priority: number;
  enabled: boolean;
  builtin?: boolean;
  config_kind?: string;
  hooks?: string[];
  default_enabled?: boolean;
}

interface PluginHook {
  event: string;
  hook_count: number;
  plugins?: string[];
}

// PluginConfigEditor renders the config editor that belongs to a plugin,
// inside its card. Plugin Management is the only place plugins are
// configured — these editors write the same underlying config the
// gateway already reads (rate-limit config, RTK settings, routing
// settings), so there is exactly one source of truth.
function PluginConfigEditor({ plugin, appConfig, rateLimit, onSaved }: {
  plugin: Plugin;
  appConfig: AppConfig | null;
  rateLimit: Record<string, any> | null;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const [value, setValue] = useState('');
  const [compact, setCompact] = useState({ max: '', user: '', tool: '' });
  const [block, setBlock] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    if (!appConfig) return;
    if (plugin.config_kind === 'rtk') {
      setValue(String(appConfig.rtk_max_output_chars || 8000));
      setCompact({
        max: String(appConfig.context_compact_max_tokens || 120000),
        user: String(appConfig.context_compact_user_tokens || 50000),
        tool: String(appConfig.context_compact_tool_tokens || 20000),
      });
    }
    if (plugin.config_kind === 'caveman') setValue(appConfig.caveman_style || 'concise');
    if (plugin.config_kind === 'sticky') setValue(String(appConfig.sticky_channel_use || 2));
    if (plugin.config_kind === 'webhook') setValue(appConfig.webhook_notify_url || '');
    if (plugin.config_kind === 'budget') {
      setValue(String(rateLimit?.monthly_cost_limit_usd ?? 0));
      setBlock(!!appConfig.budget_guard_block);
    }
  }, [plugin.config_kind, appConfig, rateLimit]);

  if (!plugin.config_kind) return null;
  if (plugin.config_kind === 'rate-limit') return <RateLimitPanel />;
  if (!appConfig) return null;

  const save = async () => {
    setSaving(true);
    setSaved(false);
    try {
      if (plugin.config_kind === 'rtk') {
        await setRTKSettings(appConfig.rtk_enabled, Number(value) || 8000, appConfig.caveman_enabled, appConfig.caveman_style);
        await setContextCompactSettings(plugin.enabled, Number(compact.max) || 120000, Number(compact.user) || 50000, Number(compact.tool) || 20000);
      } else if (plugin.config_kind === 'caveman') {
        await setRTKSettings(appConfig.rtk_enabled, appConfig.rtk_max_output_chars, appConfig.caveman_enabled, value);
      } else if (plugin.config_kind === 'sticky') {
        await updateRoutingSettings(appConfig.routing_strategy, Number(value) || 2);
      } else if (plugin.config_kind === 'webhook') {
        await setWebhookNotifyURL(value.trim());
      } else if (plugin.config_kind === 'budget') {
        if (rateLimit) {
          await setRateLimitConfig({ ...rateLimit, monthly_cost_limit_usd: Number(value) || 0 });
        }
        await setBudgetGuardBlock(block);
      }
      setSaved(true);
      onSaved();
    } finally {
      setSaving(false);
    }
  };

  const label = {
    'rtk': t('plugin.cfgRtkMax'),
    'caveman': t('plugin.cfgCavemanStyle'),
    'sticky': t('plugin.cfgStickyUses'),
    'webhook': t('plugin.cfgWebhookURL'),
    'budget': t('plugin.cfgBudgetMonthly'),
  }[plugin.config_kind] || '';

  return (
    <div className="plugin-config">
      <label>{label}</label>
      {plugin.config_kind === 'caveman' ? (
        <select value={value} onChange={(e) => setValue(e.target.value)}>
          <option value="concise">concise</option>
          <option value="brief">brief</option>
          <option value="minimal">minimal</option>
          <option value="terse">terse</option>
        </select>
      ) : (
        <input
          type={plugin.config_kind === 'webhook' ? 'text' : 'number'}
          value={value}
          onChange={(e) => setValue(e.target.value)}
          style={plugin.config_kind === 'webhook' ? { minWidth: 320 } : undefined}
        />
      )}
      {plugin.config_kind === 'budget' && (
        <>
          <label className="plugin-config-check">
            <input type="checkbox" checked={block} onChange={(e) => setBlock(e.target.checked)} />
            {t('plugin.cfgBudgetBlock')}
          </label>
          <span className="hint">{t('plugin.cfgBudgetSharedNote')}</span>
        </>
      )}
      {plugin.config_kind === 'rtk' && (
        <>
          <label>{t('plugin.cfgCompactMax')}</label>
          <input type="number" value={compact.max} onChange={(e) => setCompact({ ...compact, max: e.target.value })} />
          <label>{t('plugin.cfgCompactUser')}</label>
          <input type="number" value={compact.user} onChange={(e) => setCompact({ ...compact, user: e.target.value })} />
          <label>{t('plugin.cfgCompactTool')}</label>
          <input type="number" value={compact.tool} onChange={(e) => setCompact({ ...compact, tool: e.target.value })} />
        </>
      )}
      <button className="btn btn-sm" onClick={save} disabled={saving}>
        {saving ? t('plugin.toggling') : t('plugin.configSave')}
      </button>
      {saved && <span className="badge-green">{t('plugin.configSaved')}</span>}
    </div>
  );
}

export function PluginsPage() {
  const { t } = useTranslation();
  const [plugins, setPlugins] = useState<Plugin[]>([]);
  const [hooks, setHooks] = useState<PluginHook[]>([]);
  const [auditLog, setAuditLog] = useState<Record<string, any>[]>([]);
  const [appConfig, setAppConfig] = useState<AppConfig | null>(null);
  const [rateLimit, setRateLimit] = useState<Record<string, any> | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [toggling, setToggling] = useState<string | null>(null);

  const loadData = async () => {
    setLoading(true);
    setError('');
    try {
      const [pluginRes, hookRes, auditRes, cfgRes, rlRes] = await Promise.all([
        listPlugins(),
        getPluginHooks(),
        getPluginAuditLog(),
        getAppConfig(),
        getRateLimitConfig(),
      ]);
      setPlugins(pluginRes as Plugin[]);
      setHooks(hookRes as PluginHook[]);
      setAuditLog(auditRes || []);
      setAppConfig(cfgRes);
      setRateLimit(rlRes || {});
    } catch (e: any) {
      setError(e?.message || String(e));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadData();
  }, []);

  const reloadConfig = async () => {
    try {
      const [cfgRes, rlRes] = await Promise.all([getAppConfig(), getRateLimitConfig()]);
      setAppConfig(cfgRes);
      setRateLimit(rlRes || {});
    } catch {
      // keep the stale config on screen rather than failing the page
    }
  };

  const handleToggle = async (plugin: Plugin) => {
    setToggling(plugin.name);
    try {
      await togglePlugin(plugin.name, !plugin.enabled);
      setPlugins(plugins.map((p) =>
        p.name === plugin.name ? { ...p, enabled: !p.enabled } : p
      ));
      // Toggling context-compact / output-trim also rewrites the RTK /
      // Caveman execution config on the backend; refresh both.
      await reloadConfig();
      const hookRes = await getPluginHooks();
      setHooks(hookRes as PluginHook[]);
    } catch (e: any) {
      setError(e?.message || String(e));
    } finally {
      setToggling(null);
    }
  };

  return (
    <div className="page-container">
      <div className="page-header">
        <h1>{t('plugin.title')}</h1>
        <p className="page-subtitle">{t('plugin.subtitle')}</p>
      </div>

      {error && <div className="alert alert-error">{error}</div>}

      {loading && <p className="diag-empty">{t('plugin.loading')}</p>}

      {!loading && (
        <>
          {/* Zone 1: plugin list — switch and config live on each card */}
          <section className="diag-section">
            <h2>{t('plugin.list')}</h2>
            {plugins.length > 0 ? (
              <div className="plugin-cards">
                {plugins.map((p) => (
                  <div key={p.name} className="diag-card plugin-card">
                    <div className="plugin-card-head">
                      <span className="diag-label">{p.name}</span>
                      {p.builtin && <span className="badge-blue">{t('plugin.builtin')}</span>}
                      <span className={p.enabled ? 'badge-green' : 'badge-red'}>
                        {p.enabled ? t('plugin.enabled') : t('plugin.disabled')}
                      </span>
                      <button
                        className="btn btn-sm"
                        onClick={() => handleToggle(p)}
                        disabled={toggling === p.name}
                      >
                        {toggling === p.name
                          ? t('plugin.toggling')
                          : p.enabled
                          ? t('plugin.disable')
                          : t('plugin.enable')}
                      </button>
                    </div>
                    <p className="plugin-desc">{t(`plugin.desc.${p.name}`)}</p>
                    {p.hooks && p.hooks.length > 0 && (
                      <div className="plugin-hooks">
                        {p.hooks.map((h) => (
                          <span key={h} className="badge-blue">{h}</span>
                        ))}
                      </div>
                    )}
                    <PluginConfigEditor plugin={p} appConfig={appConfig} rateLimit={rateLimit} onSaved={reloadConfig} />
                  </div>
                ))}
              </div>
            ) : (
              <p className="diag-empty">{t('plugin.noPlugins')}</p>
            )}
          </section>

          {/* Zone 2: hook events (full 14-event surface) */}
          <section className="diag-section">
            <h2>{t('plugin.hooks')}</h2>
            {hooks.length > 0 ? (
              <table className="diag-table">
                <thead>
                  <tr>
                    <th>{t('plugin.hookEvent')}</th>
                    <th>{t('plugin.hookCount')}</th>
                    <th>{t('plugin.hookPlugins')}</th>
                  </tr>
                </thead>
                <tbody>
                  {hooks.map((h) => (
                    <tr key={h.event}>
                      <td><span className="badge-blue">{h.event}</span></td>
                      <td>{h.hook_count}</td>
                      <td>{(h.plugins || []).join(', ')}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              <p className="diag-empty">{t('plugin.noHooks')}</p>
            )}
          </section>

          {/* Zone 3: MCP gateway (moved here from Settings) */}
          <section className="diag-section">
            <h2>{t('plugin.mcpGateway')}</h2>
            <MCPGatewayPanel />
          </section>

          {/* Zone 4: audit log */}
          <section className="diag-section">
            <h2>{t('plugin.auditLog')}</h2>
            {auditLog.length > 0 ? (
              <div className="diag-grid">
                {auditLog.map((entry, idx) => (
                  <div key={idx} className="diag-card">
                    <span className="diag-label">{entry.plugin || entry.name || '-'}</span>
                    <span className="diag-value">{entry.action || entry.event || '-'}</span>
                    {entry.timestamp && (
                      <span className="diag-timestamp">{entry.timestamp}</span>
                    )}
                  </div>
                ))}
              </div>
            ) : (
              <p className="diag-empty">{t('plugin.noAuditLog')}</p>
            )}
          </section>
        </>
      )}
    </div>
  );
}
