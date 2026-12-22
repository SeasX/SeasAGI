import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useAppStore } from "../stores/appStore";
import * as cmd from "../utils/commands";
import { useTranslation } from "../i18n";
import { validateForm, loginFormSchema, registerFormSchema } from "../utils/validation";
import type { OAuthProvider } from "../utils/types";

type AuthMode = "login" | "register";

// GoogleIcon renders the Google brand icon.
function GoogleIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 18 18" aria-hidden="true">
      <path fill="#4285F4" d="M17.64 9.2c0-.64-.06-1.25-.16-1.84H9v3.48h4.84a4.14 4.14 0 0 1-1.8 2.72v2.26h2.92c1.7-1.57 2.68-3.88 2.68-6.62z" />
      <path fill="#34A853" d="M9 18c2.43 0 4.47-.8 5.96-2.18l-2.92-2.26c-.8.54-1.84.86-3.04.86-2.34 0-4.32-1.58-5.03-3.7H.96v2.33A9 9 0 0 0 9 18z" />
      <path fill="#FBBC05" d="M3.97 10.72a5.4 5.4 0 0 1 0-3.44V4.95H.96a9 9 0 0 0 0 8.1l3.01-2.33z" />
      <path fill="#EA4335" d="M9 3.58c1.32 0 2.5.45 3.44 1.35l2.58-2.58C13.46.89 11.43 0 9 0A9 9 0 0 0 .96 4.95l3.01 2.33C4.68 5.16 6.66 3.58 9 3.58z" />
    </svg>
  );
}

// GitHubIcon renders the GitHub brand icon.
function GitHubIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
      <path fill="currentColor" d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8z" />
    </svg>
  );
}

// HuggingFaceIcon renders the Hugging Face brand icon (simple-icons path).
function HuggingFaceIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" aria-hidden="true">
      <path fill="#FFD21E" d="M12.025 1.13c-5.77 0-10.449 4.647-10.449 10.378 0 1.112.178 2.181.503 3.185.064-.222.203-.444.416-.577a.96.96 0 0 1 .524-.15c.293 0 .584.124.84.284.278.173.48.408.71.694.226.282.458.611.684.951v-.014c.017-.324.106-.622.264-.874s.403-.487.762-.543c.3-.047.596.06.787.203s.31.313.4.467c.15.257.212.468.233.542.01.026.653 1.552 1.657 2.54.616.605 1.01 1.223 1.082 1.912.055.537-.096 1.059-.38 1.572.637.121 1.294.187 1.967.187.657 0 1.298-.063 1.921-.178-.287-.517-.44-1.041-.384-1.581.07-.69.465-1.307 1.081-1.913 1.004-.987 1.647-2.513 1.657-2.539.021-.074.083-.285.233-.542.09-.154.208-.323.4-.467a1.08 1.08 0 0 1 .787-.203c.359.056.604.29.762.543s.247.55.265.874v.015c.225-.34.457-.67.683-.952.23-.286.432-.52.71-.694.257-.16.547-.284.84-.285a.97.97 0 0 1 .524.151c.228.143.373.388.43.625l.006.04a10.3 10.3 0 0 0 .534-3.273c0-5.731-4.678-10.378-10.449-10.378M8.327 6.583a1.5 1.5 0 0 1 .713.174 1.487 1.487 0 0 1 .617 2.013c-.183.343-.762-.214-1.102-.094-.38.134-.532.914-.917.71a1.487 1.487 0 0 1 .69-2.803m7.486 0a1.487 1.487 0 0 1 .689 2.803c-.385.204-.536-.576-.916-.71-.34-.12-.92.437-1.103.094a1.487 1.487 0 0 1 .617-2.013 1.5 1.5 0 0 1 .713-.174m-10.68 1.55a.96.96 0 1 1 0 1.921.96.96 0 0 1 0-1.92m13.838 0a.96.96 0 1 1 0 1.92.96.96 0 0 1 0-1.92M8.489 11.458c.588.01 1.965 1.157 3.572 1.164 1.607-.007 2.984-1.155 3.572-1.164.196-.003.305.12.305.454 0 .886-.424 2.328-1.563 3.202-.22-.756-1.396-1.366-1.63-1.32q-.011.001-.02.006l-.044.026-.01.008-.03.024q-.018.017-.035.036l-.032.04a1 1 0 0 0-.058.09l-.014.025q-.049.088-.11.19a1 1 0 0 1-.083.116 1.2 1.2 0 0 1-.173.18q-.035.029-.075.058a1.3 1.3 0 0 1-.251-.243 1 1 0 0 1-.076-.107c-.124-.193-.177-.363-.337-.444-.034-.016-.104-.008-.2.022q-.094.03-.216.087-.06.028-.125.063l-.13.074q-.067.04-.136.086a3 3 0 0 0-.135.096 3 3 0 0 0-.26.219 2 2 0 0 0-.12.121 2 2 0 0 0-.106.128l-.002.002a2 2 0 0 0-.09.132l-.001.001a1.2 1.2 0 0 0-.105.212q-.013.036-.024.073c-1.139-.875-1.563-2.317-1.563-3.203 0-.334.109-.457.305-.454m.836 10.354c.824-1.19.766-2.082-.365-3.194-1.13-1.112-1.789-2.738-1.789-2.738s-.246-.945-.806-.858-.97 1.499.202 2.362c1.173.864-.233 1.45-.685.64-.45-.812-1.683-2.896-2.322-3.295s-1.089-.175-.938.647 2.822 2.813 2.562 3.244-1.176-.506-1.176-.506-2.866-2.567-3.49-1.898.473 1.23 2.037 2.16c1.564.932 1.686 1.178 1.464 1.53s-3.675-2.511-4-1.297c-.323 1.214 3.524 1.567 3.287 2.405-.238.839-2.71-1.587-3.216-.642-.506.946 3.49 2.056 3.522 2.064 1.29.33 4.568 1.028 5.713-.624m5.349 0c-.824-1.19-.766-2.082.365-3.194 1.13-1.112 1.789-2.738 1.789-2.738s.246-.945.806-.858.97 1.499-.202 2.362c-1.173.864.233 1.45.685.64.451-.812 1.683-2.896 2.322-3.295s1.089-.175.938.647-2.822 2.813-2.562 3.244 1.176-.506 1.176-.506 2.866-2.567 3.49-1.898-.473 1.23-2.037 2.16c-1.564.932-1.686 1.178-1.464 1.53s3.675-2.511 4-1.297c.323 1.214-3.524 1.567-3.287 2.405.238.839 2.71-1.587 3.216-.642.506.946-3.49 2.056-3.522 2.064-1.29.33-4.568 1.028-5.713-.624" />
    </svg>
  );
}

// oauthProviderIcon returns the matching brand icon by provider name; returns null for unknown providers.
function oauthProviderIcon(name: string) {
  if (name === "google") return <GoogleIcon />;
  if (name === "github") return <GitHubIcon />;
  if (name === "huggingface") return <HuggingFaceIcon />;
  return null;
}

// oauthProviderLabel is the display name for a provider; the raw name
// capitalizes to "Huggingface", which is not how the brand is written.
function oauthProviderLabel(name: string) {
  if (name === "huggingface") return "Hugging Face";
  return name.charAt(0).toUpperCase() + name.slice(1);
}

function extractErrorMessage(err: unknown, fallback: string): string {
  return err instanceof Error ? err.message :
    typeof err === "string" ? err :
    err && typeof err === "object" && "message" in err ? String((err as {message: string}).message) :
    err && typeof err === "object" && "error" in err ? String((err as {error: string}).error) :
    fallback;
}

export function RegisterPage() {
  const navigate = useNavigate();
  const setAuth = useAppStore((s) => s.setAuth);
  const { t } = useTranslation();
  const [mode, setMode] = useState<AuthMode>("register");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [oauthProviders, setOauthProviders] = useState<OAuthProvider[]>([]);
  const [oauthLoading, setOauthLoading] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    cmd.getOAuthProviders()
      .then((providers) => {
        // Go nil slices serialize to null via Wails (when the server has no OAuth configured); normalize it
        if (!cancelled) setOauthProviders(Array.isArray(providers) ? providers : []);
      })
      .catch(() => {
        // Silently hide third-party login entries when the server has no OAuth configured
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const planBenefits = [
    {
      tier: t("auth.planFreeTier"),
      price: t("auth.planFreePrice"),
      audience: t("auth.planFreeAudience"),
      features: [
        t("auth.planFreeFeature1"),
        t("auth.planFreeFeature2"),
        t("auth.planFreeFeature3"),
        t("auth.planFreeFeature4"),
      ],
    },
    {
      tier: t("auth.planProTier"),
      price: t("auth.planProPrice"),
      audience: t("auth.planProAudience"),
      features: [
        t("auth.planProFeature1"),
        t("auth.planProFeature2"),
        t("auth.planProFeature3"),
        t("auth.planProFeature4"),
      ],
      accent: true,
    },
    {
      tier: t("auth.planTeamsTier"),
      price: t("auth.planTeamsPrice"),
      audience: t("auth.planTeamsAudience"),
      features: [
        t("auth.planTeamsFeature1"),
        t("auth.planTeamsFeature2"),
        t("auth.planTeamsFeature3"),
        t("auth.planTeamsFeature4"),
      ],
    },
    {
      tier: t("auth.planEnterpriseTier"),
      price: t("auth.planEnterprisePrice"),
      audience: t("auth.planEnterpriseAudience"),
      features: [
        t("auth.planEnterpriseFeature1"),
        t("auth.planEnterpriseFeature2"),
        t("auth.planEnterpriseFeature3"),
        t("auth.planEnterpriseFeature4"),
      ],
    },
  ];

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setLoading(true);

    // Zod validation
    const schema = mode === "register" ? registerFormSchema : loginFormSchema;
    const data = mode === "register"
      ? { email, password, displayName }
      : { email, password };
    const result = validateForm(schema, data);
    if (!result.success) {
      const firstError = Object.values(result.errors)[0];
      setError(firstError || t("auth.validationFailed"));
      setLoading(false);
      return;
    }

    try {
      if (mode === "register") {
        await cmd.register(email, password, displayName || email.split("@")[0]);
      } else {
        await cmd.login(email, password);
      }
      const authState = await cmd.getAuthState();
      setAuth(authState);
      navigate("/");
    } catch (err: unknown) {
      setError(extractErrorMessage(err, t("auth.operationFailed")));
    } finally {
      setLoading(false);
    }
  };

  const handleOAuthLogin = async (provider: string) => {
    setError("");
    setOauthLoading(provider);
    try {
      await cmd.startOAuthLogin(provider);
      const authState = await cmd.getAuthState();
      setAuth(authState);
      navigate("/");
    } catch (err: unknown) {
      setError(extractErrorMessage(err, t("auth.operationFailed")));
    } finally {
      setOauthLoading(null);
    }
  };

  const switchMode = () => {
    setMode(mode === "login" ? "register" : "login");
    setError("");
  };

  return (
    <div className="auth-page-wide">
      <div className="auth-layout">
        <div className="auth-form-panel">
          <div className="auth-card">
            <div className="auth-brand">
              <div className="auth-brand-mark">S</div>
              <div>
                <div className="auth-brand-title">SeasAGI</div>
                <div className="auth-brand-subtitle">{t("auth.brandSubtitle")}</div>
              </div>
            </div>

            <div className="auth-tabs">
              <button
                className={`auth-tab ${mode === "register" ? "active" : ""}`}
                onClick={() => mode !== "register" && switchMode()}
              >
                {t("auth.register")}
              </button>
              <button
                className={`auth-tab ${mode === "login" ? "active" : ""}`}
                onClick={() => mode !== "login" && switchMode()}
              >
                {t("auth.login")}
              </button>
            </div>

            {mode === "register" ? (
              <p className="auth-desc">{t("auth.registerDesc")}</p>
            ) : (
              <p className="auth-desc">{t("auth.loginDesc")}</p>
            )}

            {error && <div className="error-msg">{error}</div>}

            <form onSubmit={handleSubmit}>
              {mode === "register" && (
                <div className="form-group">
                  <input
                    type="text"
                    placeholder={t("auth.displayNamePlaceholder")}
                    value={displayName}
                    onChange={(e) => setDisplayName(e.target.value)}
                  />
                </div>
              )}
              <div className="form-group">
                <input
                  type="email"
                  placeholder={t("settings.emailPlaceholder")}
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  required
                />
              </div>
              <div className="form-group">
                <input
                  type="password"
                  placeholder={t("auth.passwordPlaceholder")}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  minLength={6}
                  required
                />
              </div>
              <button type="submit" className="btn-primary btn-full" disabled={loading}>
                {loading
                  ? (mode === "register" ? t("auth.registering") : t("auth.loggingIn"))
                  : (mode === "register" ? t("auth.register") : t("auth.login"))}
              </button>
            </form>

            {oauthProviders.length > 0 && (
              <>
                <div className="auth-divider"><span>{t("auth.oauthDivider")}</span></div>
                <div className="auth-oauth-buttons">
                  {oauthProviders.map((provider) => {
                    const label = oauthProviderLabel(provider.name);
                    return (
                      <button
                        key={provider.name}
                        type="button"
                        className="auth-oauth-btn"
                        disabled={loading || oauthLoading !== null}
                        onClick={() => handleOAuthLogin(provider.name)}
                      >
                        {oauthProviderIcon(provider.name)}
                        <span>
                          {oauthLoading === provider.name
                            ? t("auth.oauthInProgress")
                            : t("auth.oauthContinueWith", { provider: label })}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </>
            )}

            <div className="auth-switch">
              {mode === "register" ? (
                <>{t("auth.hasAccount")}<button type="button" className="link-btn" onClick={switchMode}>{t("auth.goLogin")}</button></>
              ) : (
                <>{t("auth.noAccount")}<button type="button" className="link-btn" onClick={switchMode}>{t("auth.goRegister")}</button></>
              )}
            </div>

            <div className="auth-skip">
              <div className="auth-divider"><span>{t("auth.enterLocalMode")}</span></div>
              <p className="auth-local-desc">{t("auth.localModeDesc")}</p>
              <button type="button" className="btn btn-primary" onClick={() => navigate("/")}>
                {t("auth.enterLocalMode")}
              </button>
            </div>
          </div>
        </div>

        <div className="auth-benefits-panel">
          <div className="auth-benefits-header">
            <h2>{t("auth.cloudBenefitsTitle")}</h2>
            <p>{t("auth.cloudBenefitsDesc")}</p>
          </div>
          <div className="auth-benefits-grid">
            {planBenefits.map((plan) => (
              <div key={plan.tier} className={`auth-benefit-card ${plan.accent ? "auth-benefit-accent" : ""}`}>
                <div className="auth-benefit-head">
                  <span className="auth-benefit-tier">{plan.tier}</span>
                  <span className="auth-benefit-price">{plan.price}</span>
                </div>
                <div className="auth-benefit-audience">{plan.audience}</div>
                <ul className="auth-benefit-features">
                  {plan.features.map((f) => (
                    <li key={f}>{f}</li>
                  ))}
                </ul>
              </div>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
}
