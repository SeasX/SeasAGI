import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { LogPage } from "./LogPage";
import { PlaygroundPage } from "./PlaygroundPage";
import { DiagnosticsPage } from "./DiagnosticsPage";
import { PerfAuditPanel } from "./settings/PerfAuditPanel";
import { MITMInterceptLog } from "./settings/MITMInterceptLog";
import { useTranslation } from "../i18n";

// LogsPage is the single home for everything that answers "what happened":
// request logs, diagnostics, performance audit, and the MITM interception
// log used to live in four different places (two sidebar entries and two
// Settings tabs). They are tabs here now; the old /diagnostics route
// redirects to the diagnostics tab. The playground joined as a tab in
// the 2026-12-18 sidebar slim-down; /playground redirects here too.
type LogsTab = "requests" | "diagnostics" | "performance" | "mitm" | "playground";

const TABS: LogsTab[] = ["requests", "diagnostics", "performance", "mitm", "playground"];

const TAB_LABEL_KEYS: Record<LogsTab, string> = {
  requests: "logs.tab.requests",
  diagnostics: "nav.diagnostics",
  performance: "settings.performance",
  mitm: "settings.mitmInterceptLogTitle",
  playground: "nav.playground",
};

export function LogsPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const { t } = useTranslation();
  const initialTab = searchParams.get("tab") as LogsTab;
  const [activeTab, setActiveTab] = useState<LogsTab>(
    TABS.includes(initialTab) ? initialTab : "requests"
  );

  useEffect(() => {
    const tab = searchParams.get("tab") as LogsTab;
    if (tab && TABS.includes(tab) && tab !== activeTab) {
      setActiveTab(tab);
    }
  }, [searchParams]);

  const switchTab = (tab: LogsTab) => {
    setActiveTab(tab);
    setSearchParams({ tab }, { replace: true });
  };

  return (
    <div className="page logs-page">
      <div className="tab-bar">
        {TABS.map((tab) => (
          <button
            key={tab}
            className={activeTab === tab ? "active" : ""}
            onClick={() => switchTab(tab)}
          >
            {t(TAB_LABEL_KEYS[tab])}
          </button>
        ))}
      </div>

      {activeTab === "requests" && <LogPage />}
      {activeTab === "diagnostics" && <DiagnosticsPage />}
      {activeTab === "performance" && <PerfAuditPanel />}
      {activeTab === "mitm" && <MITMInterceptLog />}
      {activeTab === "playground" && <PlaygroundPage />}
    </div>
  );
}
