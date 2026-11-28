import { NavLink, Outlet } from "react-router-dom";
import { useEffect, useState } from "react";
import { useTranslation } from "../i18n";

const LANG_LABELS: Record<string, string> = {
  "zh-CN": "中文",
  en: "EN",
  ja: "日本語",
  ko: "한국어",
};

const navConfig = [
  { to: "/", key: "admin.navDashboard" },
  { to: "/users", key: "admin.navUsers" },
  { to: "/channels", key: "admin.navChannels" },
  { to: "/combos", key: "admin.navCombos" },
  { to: "/relay-gateways", key: "admin.navGateways" },
  { to: "/usage", key: "admin.navUsage" },
];

export function Layout() {
  const { t, locale, setLocale } = useTranslation();
  const [commandOpen, setCommandOpen] = useState(false);
  const [theme, setTheme] = useState<"light" | "dark">(() => {
    const saved = window.localStorage.getItem("seasagi-admin-theme");
    return saved === "light" ? "light" : "dark";
  });

  useEffect(() => {
    document.documentElement.setAttribute("data-theme", theme);
    document.body.setAttribute("data-theme", theme);
    window.localStorage.setItem("seasagi-admin-theme", theme);
  }, [theme]);

  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setCommandOpen(true);
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, []);

  return (
    <div className="layout">
      <aside className="sidebar">
        <div className="sidebar-logo">
          <span style={{ fontSize: 20 }}>⚡</span>
          <div className="sidebar-logo-text">
            <span>SeasAGI</span> Admin
          </div>
        </div>
        <ul className="sidebar-nav">
          {navConfig.map((item) => (
            <li key={item.to}>
              <NavLink
                to={item.to}
                end={item.to === "/"}
                className={({ isActive }) => (isActive ? "active" : "")}
              >
                {t(item.key)}
              </NavLink>
            </li>
          ))}
        </ul>
        <div className="sidebar-footer">
          <select
            value={locale}
            onChange={(e) => setLocale(e.target.value as any)}
            style={{
              width: "100%",
              padding: "6px 8px",
              fontSize: 13,
              borderRadius: 6,
              border: "1px solid var(--border)",
              backgroundColor: "transparent",
              color: "var(--text)",
              cursor: "pointer",
            }}
          >
            {Object.entries(LANG_LABELS).map(([lang, label]) => (
              <option key={lang} value={lang}>
                {label}
              </option>
            ))}
          </select>
        </div>
      </aside>
      <main className="main">
        <div className="admin-topbar"><button type="button" onClick={() => setCommandOpen(true)}>⌘ K <span>Search & Commands</span></button><span>Community control plane</span><button className="theme-toggle" type="button" onClick={() => setTheme((value) => value === "dark" ? "light" : "dark")} aria-label="Toggle theme">{theme === "dark" ? "☼" : "☾"}</button></div>
        <Outlet />
      </main>
      {commandOpen && <div className="admin-command-overlay" onClick={() => setCommandOpen(false)}><div className="admin-command" onClick={(event) => event.stopPropagation()}><input autoFocus placeholder="Search pages and actions" onKeyDown={(event) => event.key === "Escape" && setCommandOpen(false)} /><NavLink to="/" onClick={() => setCommandOpen(false)}>Go to Dashboard</NavLink><NavLink to="/channels" onClick={() => setCommandOpen(false)}>Manage Channels</NavLink><NavLink to="/usage" onClick={() => setCommandOpen(false)}>Usage and analytics</NavLink></div></div>}
    </div>
  );
}
