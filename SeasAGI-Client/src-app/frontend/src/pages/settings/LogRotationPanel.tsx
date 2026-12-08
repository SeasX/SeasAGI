import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";

export function LogRotationPanel() {
  const { t } = useTranslation();
  const [config, setConfig] = useState<Record<string, any> | null>(null);

  useEffect(() => {
    (async () => {
      try {
        const c = await cmd.getLogRotationConfig();
        setConfig(c);
      } catch {
        // ignore
      }
    })();
  }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('logRotation.title')}</h2>
        <p className="hint">{t('logRotation.subtitle')}</p>
      </div>
      {config && (
        <div className="diag-grid">
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.maxFileSize')}</span>
            <span className="diag-value">{config.max_file_size_mb} MB</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.retentionDays')}</span>
            <span className="diag-value">{config.retention_days} {t('logRotation.days')}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.maxFiles')}</span>
            <span className="diag-value">{config.max_files}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('logRotation.currentSize')}</span>
            <span className="diag-value">{config.current_size_mb} MB</span>
          </div>
        </div>
      )}
    </div>
  );
}
