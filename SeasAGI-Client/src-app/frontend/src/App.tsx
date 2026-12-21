import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { I18nProvider } from "./i18n/I18nProvider";
import { HomePage } from "./pages/HomePage";
import { ChannelPage } from "./pages/ChannelPage";
import { LogsPage } from "./pages/LogsPage";
import { ModelIndexPage } from "./pages/ModelIndexPage";
import { SettingsPage } from "./pages/SettingsPage";
import { RegisterPage } from "./pages/RegisterPage";
import { UsageHubPage } from "./pages/UsageHubPage";
import { OptimizationWorkbenchPage } from "./pages/OptimizationWorkbenchPage";
import { AccessTokenPage } from "./pages/AccessTokenPage";
import { SubscriptionPage } from "./pages/SubscriptionPage";
import { TeamWorkspacePage } from "./pages/TeamWorkspacePage";
import { EnterprisePortalPage } from "./pages/EnterprisePortalPage";
import { TokenMarketHubPage, TokenListingRedirect, TokenScanTradeRedirect } from "./pages/TokenMarketHubPage";
import { TokenBillPage } from "./pages/TokenBillPage";
import { TranslatorPage } from "./pages/TranslatorPage";
import { PluginsPage } from "./pages/PluginsPage";
import { MessagesPage } from "./pages/MessagesPage";
import { CodingToolsPage } from "./pages/CodingToolsPage";
import { Layout } from "./components/Layout";

export default function App() {
  return (
    <I18nProvider>
      <BrowserRouter>
        <Layout>
          <Routes>
            <Route path="/" element={<HomePage />} />
            <Route path="/auth" element={<RegisterPage />} />
            <Route path="/channels" element={<ChannelPage />} />
            <Route path="/logs" element={<LogsPage />} />
            <Route path="/settings" element={<SettingsPage />} />
            <Route path="/usage" element={<UsageHubPage />} />
            <Route path="/combo-workbench" element={<OptimizationWorkbenchPage />} />
            <Route path="/combo" element={<Navigate to="/combo-workbench?tab=combos" replace />} />
            <Route path="/optimization" element={<Navigate to="/combo-workbench?tab=optimization" replace />} />
            <Route path="/access-token" element={<AccessTokenPage />} />
            <Route path="/subscription" element={<SubscriptionPage />} />
            <Route path="/team" element={<TeamWorkspacePage />} />
            <Route path="/enterprise" element={<EnterprisePortalPage />} />
            <Route path="/playground" element={<Navigate to="/logs?tab=playground" replace />} />
            <Route path="/coding-tools" element={<CodingToolsPage />} />
            <Route path="/token-market" element={<TokenMarketHubPage />} />
            <Route path="/token-market/bill" element={<TokenBillPage />} />
            <Route path="/model-index" element={<ModelIndexPage />} />
            <Route path="/token-market/create" element={<Navigate to="/token-market?tab=listings&create=1" replace />} />
            <Route path="/token-market/my-listings" element={<Navigate to="/token-market?tab=listings" replace />} />
            <Route path="/token-market/listing/:id" element={<TokenListingRedirect />} />
            <Route path="/token-market/scan-trade" element={<TokenScanTradeRedirect />} />
            <Route path="/token-market/my-orders" element={<Navigate to="/token-market?tab=orders" replace />} />
            <Route path="/token-market/my-settlements" element={<Navigate to="/token-market?tab=settlements" replace />} />
            <Route path="/token-market/my-subscriptions" element={<Navigate to="/token-market?tab=subscriptions" replace />} />
            <Route path="/token-market/provider-earnings" element={<Navigate to="/token-market?tab=earnings" replace />} />
            <Route path="/translator" element={<TranslatorPage />} />
            <Route path="/diagnostics" element={<Navigate to="/logs?tab=diagnostics" replace />} />
            <Route path="/messages" element={<MessagesPage />} />
            <Route path="/plugins" element={<PluginsPage />} />
          </Routes>
        </Layout>
      </BrowserRouter>
    </I18nProvider>
  );
}
