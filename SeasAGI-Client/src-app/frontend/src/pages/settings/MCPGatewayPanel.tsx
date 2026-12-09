import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";

export function MCPGatewayPanel() {
  const { t } = useTranslation();
  const [tools, setTools] = useState<Record<string, any>[]>([]);
  const [auditLog, setAuditLog] = useState<Record<string, any>[]>([]);

  useEffect(() => {
    (async () => {
      try {
        const tl = await cmd.getMCPGatewayTools();
        setTools(tl || []);
        const al = await cmd.getMCPAuditLog();
        setAuditLog(al || []);
      } catch {
        // ignore
      }
    })();
  }, []);

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t('settings.mcpGateway')}</h2>
        <p className="hint">{t('mcp.subtitle')}</p>
      </div>
      <h4>{t('mcp.tools')} ({tools.length})</h4>
      <table className="diag-table" style={{ marginTop: 8 }}>
        <thead>
          <tr><th>{t('mcp.toolName')}</th><th>{t('mcp.description')}</th></tr>
        </thead>
        <tbody>
          {tools.map((tool, i) => (
            <tr key={i}>
              <td><span className="badge-blue">{tool.name}</span></td>
              <td>{tool.description}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {auditLog.length > 0 && (
        <>
          <h4 style={{ marginTop: 16 }}>{t('mcp.auditLog')}</h4>
          <table className="diag-table" style={{ marginTop: 8 }}>
            <thead>
              <tr><th>{t('mcp.toolName')}</th><th>{t('mcp.success')}</th><th>{t('mcp.timestamp')}</th></tr>
            </thead>
            <tbody>
              {auditLog.map((log, i) => (
                <tr key={i}>
                  <td>{log.tool_name}</td>
                  <td><span className={log.success ? "badge-green" : "badge-red"}>{log.success ? "OK" : "FAIL"}</span></td>
                  <td>{log.timestamp}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </>
      )}
    </div>
  );
}
