package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// stubKeychain overrides the keychain-backed token accessors for the duration of the test so that
// unit tests never touch the real system keychain. It returns accessors for the last saved token and
// whether ClearPlatformToken was called.
func stubKeychain(t *testing.T, initialToken string) (saved *string, cleared *bool) {
	t.Helper()
	origGet, origSave, origClear := getPlatformToken, savePlatformToken, clearPlatformToken
	t.Cleanup(func() {
		getPlatformToken, savePlatformToken, clearPlatformToken = origGet, origSave, origClear
	})

	saveVal, clearVal := "", false
	getPlatformToken = func() (string, error) { return initialToken, nil }
	savePlatformToken = func(token string) error { saveVal = token; return nil }
	clearPlatformToken = func() error { clearVal = true; return nil }
	return &saveVal, &clearVal
}

// newLoggedInService builds a Service that reports itself as logged in with a fixed token.
func newLoggedInService(token string) *Service {
	return &Service{
		info:  AuthInfo{IsLoggedIn: true, UserID: strPtr("user123"), Email: strPtr("user@example.com")},
		token: token,
	}
}

// withPlatformServer starts an httptest server and points PLATFORM_API_BASE_URL at it, clearing
// ENTERPRISE_API_BASE_URL so tests are deterministic.
func withPlatformServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	resetConfiguredBaseURL(t)
	return ts
}

// withEnterpriseServer starts an httptest server and points both base URL env vars at it.
func withEnterpriseServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)
	return ts
}

func resetConfiguredBaseURL(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { SetPlatformAPIBaseURL("") })
}

func mustErr(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
}

func TestNewService_LoadsStoredToken(t *testing.T) {
	stubKeychain(t, "stored-token-123456")
	svc := NewService()
	if !svc.IsLoggedIn() {
		t.Fatal("expected logged in when a stored token exists")
	}
	if svc.GetPlatformToken() != "stored-token-123456" {
		t.Fatalf("unexpected token %q", svc.GetPlatformToken())
	}
	if state := svc.GetAuthState(); state.UserID == nil || *state.UserID != "stored-t" {
		t.Fatalf("unexpected user id %v", state.UserID)
	}
}

func TestNewService_NoStoredToken(t *testing.T) {
	stubKeychain(t, "")
	svc := NewService()
	if svc.IsLoggedIn() {
		t.Fatal("expected not logged in when no stored token exists")
	}
}

func TestNewService_TokenReadError(t *testing.T) {
	orig := getPlatformToken
	t.Cleanup(func() { getPlatformToken = orig })
	getPlatformToken = func() (string, error) { return "", errors.New("keychain locked") }

	svc := NewService()
	if svc.IsLoggedIn() {
		t.Fatal("expected not logged in when reading the token fails")
	}
}

func TestLogin_Success(t *testing.T) {
	saved, _ := stubKeychain(t, "")
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/auth/login" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("unexpected content type %q", got)
		}
		_, _ = w.Write([]byte(`{"access_token":"login-token-abcdef","refresh_token":"r"}`))
	}))

	svc := &Service{}
	if err := svc.Login("alice@example.com", "pw"); err != nil {
		t.Fatalf("Login() error: %v", err)
	}
	if svc.GetPlatformToken() != "login-token-abcdef" {
		t.Fatalf("unexpected token %q", svc.GetPlatformToken())
	}
	state := svc.GetAuthState()
	if !state.IsLoggedIn || state.Email == nil || *state.Email != "alice@example.com" {
		t.Fatalf("unexpected state %+v", state)
	}
	if *saved != "login-token-abcdef" {
		t.Fatalf("expected token persisted, got %q", *saved)
	}
}

func TestLogin_ServerErrorWithMessage(t *testing.T) {
	stubKeychain(t, "")
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid credentials"}`))
	}))
	svc := &Service{}
	err := svc.Login("a", "b")
	if err == nil || err.Error() != "invalid credentials" {
		t.Fatalf("expected server error passthrough, got %v", err)
	}
}

func TestLogin_ServerErrorDefaultMessage(t *testing.T) {
	stubKeychain(t, "")
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{}`))
	}))
	svc := &Service{}
	err := svc.Login("a", "b")
	if err == nil || err.Error() != "platform login failed" {
		t.Fatalf("expected default server error, got %v", err)
	}
}

func TestLogin_EmptyAccessToken(t *testing.T) {
	stubKeychain(t, "")
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"access_token":""}`))
	}))
	svc := &Service{}
	err := svc.Login("a", "b")
	if err == nil || err.Error() != "platform returned empty access token" {
		t.Fatalf("expected empty token error, got %v", err)
	}
}

func TestLogin_InvalidJSON(t *testing.T) {
	stubKeychain(t, "")
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	}))
	svc := &Service{}
	mustErr(t, svc.Login("a", "b"))
}

func TestLogin_NetworkError(t *testing.T) {
	stubKeychain(t, "")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	ts.Close()
	t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
	resetConfiguredBaseURL(t)

	svc := &Service{}
	mustErr(t, svc.Login("a", "b"))
}

func TestLogin_RequestBuildError(t *testing.T) {
	stubKeychain(t, "")
	t.Setenv("PLATFORM_API_BASE_URL", "://bad-url")
	resetConfiguredBaseURL(t)

	svc := &Service{}
	mustErr(t, svc.Login("a", "b"))
}

func TestLogout_ClearsKeychain(t *testing.T) {
	_, cleared := stubKeychain(t, "")
	svc := newLoggedInService("tok")
	if err := svc.Logout(); err != nil {
		t.Fatalf("Logout() error: %v", err)
	}
	if !*cleared {
		t.Fatal("expected ClearPlatformToken to be called")
	}
	if svc.IsLoggedIn() || svc.GetPlatformToken() != "" {
		t.Fatal("expected logged out state")
	}
}

func TestPlatformAPIBaseURL_Precedence(t *testing.T) {
	t.Run("env overrides configured", func(t *testing.T) {
		t.Setenv("PLATFORM_API_BASE_URL", "http://env.example")
		resetConfiguredBaseURL(t)
		SetPlatformAPIBaseURL("http://configured.example")
		if got := platformAPIBaseURL(); got != "http://env.example" {
			t.Fatalf("got %q", got)
		}
		if got := (&Service{}).PlatformAPIBaseURL(); got != "http://env.example" {
			t.Fatalf("PlatformAPIBaseURL() = %q", got)
		}
	})

	t.Run("configured used when env empty", func(t *testing.T) {
		t.Setenv("PLATFORM_API_BASE_URL", "")
		resetConfiguredBaseURL(t)
		SetPlatformAPIBaseURL("http://configured.example")
		if got := platformAPIBaseURL(); got != "http://configured.example" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("default when nothing configured", func(t *testing.T) {
		t.Setenv("PLATFORM_API_BASE_URL", "")
		resetConfiguredBaseURL(t)
		if got := platformAPIBaseURL(); got != "https://SeasAGI.ai/api/v1" {
			t.Fatalf("got %q", got)
		}
	})
}

func TestEnterpriseAPIBaseURL_Trims(t *testing.T) {
	t.Setenv("ENTERPRISE_API_BASE_URL", "  http://ent.example/  ")
	if got := enterpriseAPIBaseURL(); got != "http://ent.example" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("ENTERPRISE_API_BASE_URL", "")
	if got := enterpriseAPIBaseURL(); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestFetchPlatformChannels(t *testing.T) {
	if data, err := (&Service{}).FetchPlatformChannels(context.Background()); data != nil || err != nil {
		t.Fatalf("expected nil,nil when not logged in, got %v,%v", data, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/channels" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer tok" {
				t.Errorf("unexpected auth header %q", got)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"c1"}]}`))
		}))
		data, err := newLoggedInService("tok").FetchPlatformChannels(nil)
		if err != nil || len(data) != 1 {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("server error message", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"nope"}`))
		}))
		_, err := newLoggedInService("tok").FetchPlatformChannels(context.Background())
		if err == nil || err.Error() != "nope" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("server error default message", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchPlatformChannels(context.Background())
		if err == nil || err.Error() != "fetch platform channels failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchPlatformChannels(context.Background())
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchPlatformChannels(context.Background())
		mustErr(t, err)
	})
}

func TestFetchFreeChannels(t *testing.T) {
	// Not signed in and no enterprise server: returns an empty list, never an error.
	if data, err := (&Service{}).FetchFreeChannels(context.Background()); err != nil || data == nil || len(data) != 0 {
		t.Fatalf("expected empty list,nil when not logged in, got %v,%v", data, err)
	}

	t.Run("anonymous guest can browse enterprise public list", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/public/free-channels" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			if got := r.Header.Get("Authorization"); got != "" {
				t.Errorf("anonymous request must not send Authorization, got %q", got)
			}
			_, _ = w.Write([]byte(`{"data":[{"provider_id":"g1","locked":true,"base_url":""}]}`))
		}))
		data, err := (&Service{}).FetchFreeChannels(context.Background())
		if err != nil || len(data) != 1 || data[0]["provider_id"] != "g1" {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("enterprise success", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/public/free-channels" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"e1"}]}`))
		}))
		data, err := newLoggedInService("tok").FetchFreeChannels(nil)
		if err != nil || len(data) != 1 || data[0]["id"] != "e1" {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("enterprise empty list does not fall back", func(t *testing.T) {
		enterprise := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":null}`))
		}))
		t.Cleanup(enterprise.Close)
		platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("platform API must not be queried when enterprise returns an empty list")
		}))
		t.Cleanup(platform.Close)
		t.Setenv("ENTERPRISE_API_BASE_URL", enterprise.URL)
		t.Setenv("PLATFORM_API_BASE_URL", platform.URL)
		resetConfiguredBaseURL(t)

		data, err := newLoggedInService("tok").FetchFreeChannels(context.Background())
		if err != nil {
			t.Fatalf("error: %v", err)
		}
		if data == nil || len(data) != 0 {
			t.Fatalf("expected non-nil empty list, got %#v", data)
		}
	})

	t.Run("enterprise failure falls back to platform", func(t *testing.T) {
		enterprise := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"down"}`))
		}))
		t.Cleanup(enterprise.Close)
		platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"p1"}]}`))
		}))
		t.Cleanup(platform.Close)
		t.Setenv("ENTERPRISE_API_BASE_URL", enterprise.URL)
		t.Setenv("PLATFORM_API_BASE_URL", platform.URL)
		resetConfiguredBaseURL(t)

		data, err := newLoggedInService("tok").FetchFreeChannels(context.Background())
		if err != nil || len(data) != 1 || data[0]["id"] != "p1" {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("enterprise invalid json falls back to platform", func(t *testing.T) {
		enterprise := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		t.Cleanup(enterprise.Close)
		platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"p2"}]}`))
		}))
		t.Cleanup(platform.Close)
		t.Setenv("ENTERPRISE_API_BASE_URL", enterprise.URL)
		t.Setenv("PLATFORM_API_BASE_URL", platform.URL)
		resetConfiguredBaseURL(t)

		data, err := newLoggedInService("tok").FetchFreeChannels(context.Background())
		if err != nil || len(data) != 1 || data[0]["id"] != "p2" {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("no enterprise uses platform", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"id":"p3"}]}`))
		}))
		data, err := newLoggedInService("tok").FetchFreeChannels(context.Background())
		if err != nil || len(data) != 1 || data[0]["id"] != "p3" {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("platform error propagates", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"bad gateway"}`))
		}))
		_, err := newLoggedInService("tok").FetchFreeChannels(context.Background())
		if err == nil || err.Error() != "bad gateway" {
			t.Fatalf("got %v", err)
		}
	})
}

func TestFetchEnterpriseChannels(t *testing.T) {
	if data, err := (&Service{}).FetchEnterpriseChannels(context.Background()); data != nil || err != nil {
		t.Fatalf("expected nil,nil when not logged in, got %v,%v", data, err)
	}

	t.Run("not configured", func(t *testing.T) {
		t.Setenv("ENTERPRISE_API_BASE_URL", "")
		data, err := newLoggedInService("tok").FetchEnterpriseChannels(context.Background())
		if data != nil || err != nil {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("success", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/channels" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"e1"}]}`))
		}))
		data, err := newLoggedInService("tok").FetchEnterpriseChannels(nil)
		if err != nil || len(data) != 1 {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("server error message", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
		}))
		_, err := newLoggedInService("tok").FetchEnterpriseChannels(context.Background())
		if err == nil || err.Error() != "forbidden" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("server error default", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchEnterpriseChannels(context.Background())
		if err == nil || err.Error() != "fetch enterprise channels failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchEnterpriseChannels(context.Background())
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)
		_, err := newLoggedInService("tok").FetchEnterpriseChannels(context.Background())
		mustErr(t, err)
	})
}

func TestFetchModelCatalog(t *testing.T) {
	if data, err := (&Service{}).FetchModelCatalog(context.Background()); data != nil || err != nil {
		t.Fatalf("expected nil,nil when not logged in, got %v,%v", data, err)
	}

	t.Run("not configured", func(t *testing.T) {
		t.Setenv("ENTERPRISE_API_BASE_URL", "")
		data, err := newLoggedInService("tok").FetchModelCatalog(context.Background())
		if data != nil || err != nil {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("success", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/models" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"gpt"}]}`))
		}))
		data, err := newLoggedInService("tok").FetchModelCatalog(nil)
		if err != nil || len(data) != 1 {
			t.Fatalf("got %v,%v", data, err)
		}
	})

	t.Run("server error message", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no catalog"}`))
		}))
		_, err := newLoggedInService("tok").FetchModelCatalog(context.Background())
		if err == nil || err.Error() != "no catalog" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("server error default", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchModelCatalog(context.Background())
		if err == nil || err.Error() != "fetch model catalog failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchModelCatalog(context.Background())
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)
		_, err := newLoggedInService("tok").FetchModelCatalog(context.Background())
		mustErr(t, err)
	})
}

func TestFetchFreeChannelsFrom_ErrorPaths(t *testing.T) {
	svc := newLoggedInService("tok")

	t.Run("default server error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		t.Cleanup(ts.Close)
		_, err := svc.fetchFreeChannelsFrom(context.Background(), ts.URL)
		if err == nil || err.Error() != "fetch free channels failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		_, err := svc.fetchFreeChannelsFrom(context.Background(), ts.URL)
		mustErr(t, err)
	})

	t.Run("request build error", func(t *testing.T) {
		_, err := svc.fetchFreeChannelsFrom(context.Background(), "://bad")
		mustErr(t, err)
	})
}

func TestFetchModelIndex_NoEnterpriseUsesPlatform(t *testing.T) {
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/model-index" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("unexpected auth header %q", got)
		}
		_, _ = w.Write([]byte(`{"data":{"category":"overall"}}`))
	}))
	data, err := newLoggedInService("tok").FetchModelIndex(nil, "")
	if err != nil || data["category"] != "overall" {
		t.Fatalf("got %v,%v", data, err)
	}
}

func TestFetchModelIndex_InvalidJSON(t *testing.T) {
	withEnterpriseServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`bad`))
	}))
	_, err := (&Service{}).FetchModelIndex(context.Background(), "coding")
	mustErr(t, err)
}
