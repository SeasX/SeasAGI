import { useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { UsagePage } from "./UsagePage";
import { ExecAnalysisPage } from "./ExecAnalysisPage";
import { EvalPage } from "./EvalPage";
import { useTranslation } from "../i18n";

// UsageHubPage groups everything that answers "what did it cost and how did
// it run": the usage & billing page, execution analysis, and evals. Analysis
// and Eval used to be tabs of the routing workbench, which mixed deciding
// how requests run with reviewing how they ran.
type UsageTab = "usage" | "analysis" | "eval";

const TABS: UsageTab[] = ["usage", "analysis", "eval"];

const TAB_LABEL_KEYS: Record<UsageTab, string> = {
  usage: "nav.usage",
  analysis: "workbench.tab.analysis",
  eval: "workbench.tab.eval",
};

export function UsageHubPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const { t } = useTranslation();
  const initialTab = searchParams.get("tab") as UsageTab;
  const [activeTab, setActiveTab] = useState<UsageTab>(
    TABS.includes(initialTab) ? initialTab : "usage"
  );

  useEffect(() => {
    const tab = searchParams.get("tab") as UsageTab;
    if (tab && TABS.includes(tab) && tab !== activeTab) {
      setActiveTab(tab);
    }
  }, [searchParams]);

  const switchTab = (tab: UsageTab) => {
    setActiveTab(tab);
    setSearchParams({ tab }, { replace: true });
  };

  return (
    <div className="page usage-hub-page">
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

      {activeTab === "usage" && <UsagePage />}
      {activeTab === "analysis" && <ExecAnalysisPage />}
      {activeTab === "eval" && <EvalPage />}
    </div>
  );
}
