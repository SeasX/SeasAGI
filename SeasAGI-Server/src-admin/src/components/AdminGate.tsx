import React, { useEffect, useState } from "react";
import { useTranslation } from "../i18n";
import {
  ADMIN_UNAUTHORIZED_EVENT,
  isAuthenticated,
  loginAdmin,
  logoutAdmin,
  verifySession,
} from "../utils/api";

/**
 * Login gate for the embedded admin console of the community edition. ADMIN_SECRET is submitted
 * only once in the login request body, and the server issues an HttpOnly session Cookie from it;
 * frontend JS no longer holds any long-lived credential. When the server returns 401/403,
 * apiFetch broadcasts an event and this component returns to the login state.
 */
export function AdminGate({ children }: { children: React.ReactNode }) {
  const { t } = useTranslation();
  // null = confirming an existing session with the server; true = logged in; false = login required.
  const [authed, setAuthed] = useState<boolean | null>(
    isAuthenticated() ? null : false,
  );
  const [input, setInput] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  useEffect(() => {
    // Confirm an existing session only once on mount; the deps must not include authed,
    // otherwise a state change would trigger cleanup, set active to false, and lose the
    // verification result, leaving the page stuck in the checking state.
    if (!isAuthenticated()) return;
    let active = true;
    verifySession().then((ok) => {
      if (active) setAuthed(ok);
    });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    const onUnauthorized = () => {
      setAuthed(false);
      setError(t("admin.loginExpired"));
    };
    window.addEventListener(ADMIN_UNAUTHORIZED_EVENT, onUnauthorized);
    return () => window.removeEventListener(ADMIN_UNAUTHORIZED_EVENT, onUnauthorized);
  }, [t]);

  const logout = async () => {
    await logoutAdmin();
    setAuthed(false);
    setError("");
    setInput("");
  };

  if (authed === true) {
    return (
      <>
        {children}
        <button
          type="button"
          onClick={logout}
          style={{
            position: "fixed",
            right: 14,
            bottom: 14,
            zIndex: 1000,
            padding: "5px 10px",
            fontSize: 12,
            borderRadius: "var(--radius)",
            border: "1px solid var(--border)",
            background: "var(--bg-card)",
            color: "var(--text-dim)",
            cursor: "pointer",
            opacity: 0.75,
          }}
        >
          {t("admin.logout")}
        </button>
      </>
    );
  }

  if (authed === null) {
    return (
      <div style={{ minHeight: "100vh", display: "flex", alignItems: "center", justifyContent: "center" }}>
        <div style={{ fontSize: 13, color: "var(--text-dim)" }}>{t("admin.loginVerifying")}</div>
      </div>
    );
  }

  const submit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setError("");
    if (!input.trim()) {
      setError(t("admin.loginMissing"));
      return;
    }
    setPending(true);
    try {
      if (!(await loginAdmin(input))) {
        setError(t("admin.loginInvalid"));
        return;
      }
      setInput("");
      setAuthed(true);
    } catch {
      setError(t("admin.loginInvalid"));
    } finally {
      setPending(false);
    }
  };

  return (
    <div
      style={{
        minHeight: "100vh",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        padding: 24,
      }}
    >
      <form
        onSubmit={submit}
        style={{
          width: 360,
          display: "flex",
          flexDirection: "column",
          gap: 12,
          padding: 28,
          borderRadius: "var(--radius)",
          border: "1px solid var(--border)",
          background: "var(--bg-card)",
        }}
      >
        <div style={{ fontSize: 20, fontWeight: 600 }}>⚡ SeasAGI Admin</div>
        <div style={{ fontSize: 13, color: "var(--text-dim)" }}>{t("admin.loginHint")}</div>

        <label htmlFor="admin-secret" style={{ fontSize: 13 }}>
          {t("admin.loginSecretLabel")}
        </label>
        <input
          id="admin-secret"
          type="password"
          autoComplete="off"
          autoFocus
          value={input}
          placeholder={t("admin.loginPlaceholder")}
          onChange={(e) => setInput(e.target.value)}
          style={{
            padding: "8px 10px",
            fontSize: 14,
            borderRadius: "var(--radius)",
            border: "1px solid var(--border)",
            background: "var(--bg)",
            color: "var(--text)",
          }}
        />

        {error && <div style={{ fontSize: 13, color: "var(--red)" }}>{error}</div>}

        <button
          type="submit"
          disabled={pending}
          style={{
            padding: "8px 12px",
            fontSize: 14,
            borderRadius: "var(--radius)",
            border: "none",
            background: "var(--accent)",
            color: "#fff",
            cursor: pending ? "not-allowed" : "pointer",
            opacity: pending ? 0.7 : 1,
          }}
        >
          {pending ? t("admin.loginVerifying") : t("admin.loginSubmit")}
        </button>
      </form>
    </div>
  );
}
