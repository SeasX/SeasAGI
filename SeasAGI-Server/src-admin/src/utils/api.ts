export const API_BASE = "/api/v1/admin";

/** Broadcast on 401/403 so AdminGate can return to the login state. */
export const ADMIN_UNAUTHORIZED_EVENT = "seasagi:admin-unauthorized";

// A non-sensitive flag recording whether this tab has logged in before,
// used to reduce the login-page flash on mount.
// The real credential is the server-issued HttpOnly Cookie, which browser JS cannot read,
// so ADMIN_SECRET or session tokens are never stored here.
const SESSION_FLAG_KEY = "seasagi.admin.session";

export function isAuthenticated(): boolean {
  try {
    return sessionStorage.getItem(SESSION_FLAG_KEY) === "1";
  } catch {
    return false;
  }
}

function setAuthenticated(): void {
  try {
    sessionStorage.setItem(SESSION_FLAG_KEY, "1");
  } catch {
    // sessionStorage may be unwritable in private mode; the Cookie remains the only credential, so auth is unaffected.
  }
}

function clearAuthenticated(broadcast = true): void {
  try {
    sessionStorage.removeItem(SESSION_FLAG_KEY);
  } catch {
    // ignore
  }
  if (broadcast) {
    window.dispatchEvent(new Event(ADMIN_UNAUTHORIZED_EVENT));
  }
}

/**
 * Unified request entry for the admin console. The session travels with the Cookie and is
 * automatically sent by the browser (credentials: same-origin); the frontend no longer injects
 * Authorization and no longer holds a long-lived admin secret.
 */
export async function apiFetch<T = unknown>(path: string, init?: RequestInit): Promise<T> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    ...(init?.headers as Record<string, string> | undefined),
  };
  const res = await fetch(`${API_BASE}${path}`, {
    ...init,
    credentials: "same-origin",
    headers,
  });
  if (res.status === 401 || res.status === 403) {
    clearAuthenticated();
    throw new Error(`API ${res.status}: admin session rejected`);
  }
  if (!res.ok) {
    const text = await res.text();
    throw new Error(`API ${res.status}: ${text}`);
  }
  return res.json();
}

/** Confirm with the server on mount whether the session is still valid; returns false when the Cookie is invalid or expired. */
export async function verifySession(): Promise<boolean> {
  try {
    const res = await fetch(`${API_BASE}/session`, { credentials: "same-origin" });
    if (!res.ok) {
      clearAuthenticated(false);
      return false;
    }
    setAuthenticated();
    return true;
  } catch {
    return false;
  }
}

/** Exchange ADMIN_SECRET for a short-lived HttpOnly session; the secret is submitted only in this request body. */
export async function loginAdmin(secret: string): Promise<boolean> {
  const trimmed = secret.trim();
  if (!trimmed) return false;
  try {
    const res = await fetch(`${API_BASE}/session`, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ secret: trimmed }),
    });
    if (!res.ok) return false;
    setAuthenticated();
    return true;
  } catch {
    return false;
  }
}

/** Log out and clear local markers. */
export async function logoutAdmin(): Promise<void> {
  try {
    await fetch(`${API_BASE}/session`, {
      method: "DELETE",
      credentials: "same-origin",
    });
  } catch {
    // On network failure the server session still exists, but local state must still be cleared to return to the login page.
  }
  // An explicit logout does not broadcast the 401 event, to avoid the login gate falsely showing "session expired".
  clearAuthenticated(false);
}
