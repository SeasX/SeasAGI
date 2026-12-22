import { useEffect, useState } from "react";
import * as cmd from "../../utils/commands";
import { useTranslation } from "../../i18n";

export function MITMInterceptLog() {
  const { t } = useTranslation();
  const [intercepts, setIntercepts] = useState<Record<string, any>[]>([]);

  useEffect(() => {
    const timer = window.setInterval(async () => {
      try {
        const data = await cmd.getMITMRecentIntercepts(20);
        setIntercepts(data || []);
      } catch {
        // ignore
      }
    }, 3000);
    return () => window.clearInterval(timer);
  }, []);

  if (intercepts.length === 0) {
    return (
      <div className="tab-content section-card">
        <div className="section-heading">
          <h2>{t("settings.mitmInterceptLogTitle")}</h2>
          <p className="hint">{t("logs.mitmEmpty")}</p>
        </div>
      </div>
    );
  }

  return (
    <div className="tab-content section-card">
      <div className="section-heading">
        <h2>{t("settings.mitmInterceptLogTitle")}</h2>
        <p className="hint">{t("settings.mitmInterceptLogHint")}</p>
      </div>
      <div style={{ overflowX: "auto" }}>
        <table style={{ width: "100%", fontSize: 13, borderCollapse: "collapse" }}>
          <thead>
            <tr style={{ textAlign: "left", borderBottom: "1px solid var(--border, #333)" }}>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColTime")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColMethod")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColDomain")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColPath")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColStatus")}</th>
              <th style={{ padding: "4px 8px" }}>{t("settings.mitmColLatency")}</th>
            </tr>
          </thead>
          <tbody>
            {intercepts.slice().reverse().map((entry, i) => (
              <tr key={i} style={{ borderBottom: "1px solid var(--border-light, #222)" }}>
                <td style={{ padding: "4px 8px", color: "var(--text-secondary, #888)" }}>
                  {entry.time ? new Date(entry.time).toLocaleTimeString() : "-"}
                </td>
                <td style={{ padding: "4px 8px" }}>{entry.method || "-"}</td>
                <td style={{ padding: "4px 8px", fontFamily: "monospace" }}>{entry.host || "-"}</td>
                <td style={{ padding: "4px 8px", fontFamily: "monospace", maxWidth: 200, overflow: "hidden", textOverflow: "ellipsis" }}>{entry.path || "-"}</td>
                <td style={{ padding: "4px 8px" }}>
                  <span className={`badge ${entry.status >= 200 && entry.status < 400 ? "badge-green" : "badge-red"}`}>
                    {entry.status || "-"}
                  </span>
                </td>
                <td style={{ padding: "4px 8px" }}>{entry.duration_ms ? `${entry.duration_ms.toFixed(1)}ms` : "-"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
