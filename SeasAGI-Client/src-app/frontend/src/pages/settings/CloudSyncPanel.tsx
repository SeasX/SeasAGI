import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";

export function CloudSyncPanel() {
  const { t } = useTranslation();
  const [status, setStatus] = useState<Record<string, any> | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const s = await cmd.getCloudSyncStatus();
        setStatus(s);
      } catch {
        // ignore
      }
    })();
  }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('cloudSync.title')}</h2>
        <p className="hint">{t('cloudSync.subtitle')}</p>
      </div>
      {status && (
        <>
          <div className="diag-grid">
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.hmacEnabled')}</span>
              <span className={status.hmac_enabled ? "badge-green" : "badge-red"}>{status.hmac_enabled ? 'ON' : 'OFF'}</span>
            </div>
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.versionHash')}</span>
              <span className="diag-value" style={{ fontFamily: 'monospace', fontSize: 11 }}>{(status.version_hash || '').slice(0, 16) || '-'}</span>
            </div>
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.lastSync')}</span>
              <span className="diag-value">{status.last_sync || '-'}</span>
            </div>
            <div className="diag-card">
              <span className="diag-label">{t('cloudSync.conflicts')}</span>
              <span className={status.conflict_count > 0 ? "badge-red" : "badge-green"}>{status.conflict_count || 0}</span>
            </div>
          </div>
          {status.conflicts && Array.isArray(status.conflicts) && status.conflicts.length > 0 && (
            <table className="diag-table" style={{ marginTop: 16 }}>
              <thead>
                <tr><th>{t('cloudSync.conflictType')}</th><th>{t('cloudSync.conflictDetail')}</th></tr>
              </thead>
              <tbody>
                {(status.conflicts as any[]).map((c, i) => (
                  <tr key={i}>
                    <td>{c.type}</td>
                    <td>{c.detail}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </>
      )}
    </div>
  );
}
