import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";

export function PerfAuditPanel() {
  const { t } = useTranslation();
  const [report, setReport] = useState<Record<string, any> | null>(null);
  const [loading, setLoading] = useState(false);

  const loadReport = async () => {
    setLoading(true);
    try {
      const r = await cmd.getPerfAuditReport();
      setReport(r);
    } catch {
      // ignore
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => { loadReport(); }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('settings.performance')}</h2>
        <p className="hint">{t('perf.subtitle')}</p>
        <button className="btn btn-primary btn-sm" onClick={loadReport} disabled={loading} style={{ marginTop: 8 }}>
          {loading ? t('diagnostics.running') : t('perf.refresh')}
        </button>
      </div>
      {report && (
        <div className="diag-grid">
          <div className="diag-card">
            <span className="diag-label">{t('perf.totalFindings')}</span>
            <span className="diag-value">{report.total_findings || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.slowRequests')}</span>
            <span className="badge-red">{report.slow_requests || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.totalRequests')}</span>
            <span className="diag-value">{report.total_requests || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.goroutines')}</span>
            <span className="diag-value">{report.goroutine_count || 0}</span>
          </div>
          <div className="diag-card">
            <span className="diag-label">{t('perf.heapAlloc')}</span>
            <span className="diag-value">{Number(report.heap_alloc_mb || 0).toFixed(1)} MB</span>
          </div>
        </div>
      )}
      {report?.findings && Array.isArray(report.findings) && report.findings.length > 0 && (
        <table className="diag-table" style={{ marginTop: 16 }}>
          <thead>
            <tr>
              <th>{t('perf.category')}</th>
              <th>{t('perf.title')}</th>
              <th>{t('perf.effort')}</th>
              <th>{t('perf.impact')}</th>
              <th>{t('perf.score')}</th>
            </tr>
          </thead>
          <tbody>
            {(report.findings as any[]).map((f, i) => (
              <tr key={i}>
                <td>{f.category}</td>
                <td>{f.title}</td>
                <td>{f.effort}</td>
                <td>{f.impact}</td>
                <td><span className="badge-blue">{f.score?.toFixed(1)}</span></td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
