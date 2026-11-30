package auth

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegister_Success(t *testing.T) {
	saved, _ := stubKeychain(t, "")
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/auth/register" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var payload map[string]string
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if payload["email"] != "bob@example.com" || payload["display_name"] != "Bob" {
			t.Errorf("unexpected payload %+v", payload)
		}
		_, _ = w.Write([]byte(`{"access_token":"reg-token-123456"}`))
	}))

	svc := &Service{}
	if err := svc.Register("bob@example.com", "pw", "Bob"); err != nil {
		t.Fatalf("Register() error: %v", err)
	}
	if svc.GetPlatformToken() != "reg-token-123456" || !svc.IsLoggedIn() {
		t.Fatalf("unexpected state token=%q loggedIn=%v", svc.GetPlatformToken(), svc.IsLoggedIn())
	}
	if state := svc.GetAuthState(); state.Email == nil || *state.Email != "bob@example.com" {
		t.Fatalf("unexpected email %v", state.Email)
	}
	if *saved != "reg-token-123456" {
		t.Fatalf("expected token persisted, got %q", *saved)
	}
}

func TestRegister_ErrorPaths(t *testing.T) {
	stubKeychain(t, "")

	t.Run("server error message", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"email exists"}`))
		}))
		err := (&Service{}).Register("a", "b", "c")
		if err == nil || err.Error() != "email exists" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("server error default", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		err := (&Service{}).Register("a", "b", "c")
		if err == nil || err.Error() != "platform registration failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("empty token", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		err := (&Service{}).Register("a", "b", "c")
		if err == nil || err.Error() != "platform returned empty access token" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		mustErr(t, (&Service{}).Register("a", "b", "c"))
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		mustErr(t, (&Service{}).Register("a", "b", "c"))
	})

	t.Run("request build error", func(t *testing.T) {
		t.Setenv("PLATFORM_API_BASE_URL", "://bad")
		resetConfiguredBaseURL(t)
		mustErr(t, (&Service{}).Register("a", "b", "c"))
	})
}

func TestFetchCloudUsage(t *testing.T) {
	if usage, err := (&Service{}).FetchCloudUsage(); usage != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", usage, err)
	}

	t.Run("data envelope", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"month_requests":7,"month_input_tokens":11,"month_output_tokens":13,"total_cost_usd":0.5}}`))
		}))
		usage, err := newLoggedInService("tok").FetchCloudUsage()
		if err != nil || usage.MonthRequests != 7 || usage.MonthInputTokens != 11 || usage.TotalCostUSD != 0.5 {
			t.Fatalf("got %+v,%v", usage, err)
		}
	})

	t.Run("top level fallback", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"month_requests":0,"total_requests":9,"month_input_tokens":0,"total_input_tokens":21,"month_output_tokens":0,"total_output_tokens":34,"total_cost_usd":1.25}`))
		}))
		usage, err := newLoggedInService("tok").FetchCloudUsage()
		if err != nil {
			t.Fatalf("error: %v", err)
		}
		if usage.MonthRequests != 9 || usage.MonthInputTokens != 21 || usage.MonthOutputTokens != 34 || usage.TotalCostUSD != 1.25 {
			t.Fatalf("unexpected fallback %+v", usage)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchCloudUsage()
		if err == nil || err.Error() != "fetch cloud usage failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchCloudUsage()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchCloudUsage()
		mustErr(t, err)
	})
}

func TestFetchCloudBilling(t *testing.T) {
	if billing, err := (&Service{}).FetchCloudBilling(); billing != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", billing, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/subscriptions" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":{"plan_id":"pro","price":9.9}}`))
		}))
		billing, err := newLoggedInService("tok").FetchCloudBilling()
		if err != nil || billing == nil || billing.PlanID != "pro" {
			t.Fatalf("got %+v,%v", billing, err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchCloudBilling()
		if err == nil || err.Error() != "fetch cloud billing failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchCloudBilling()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchCloudBilling()
		mustErr(t, err)
	})
}

func TestFetchOverageUsage(t *testing.T) {
	if rec, err := (&Service{}).FetchOverageUsage(); rec != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", rec, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/usage/overage/user" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"overage_id":"o1","overage_requests":3}`))
		}))
		rec, err := newLoggedInService("tok").FetchOverageUsage()
		if err != nil || rec.OverageID != "o1" || rec.OverageRequests != 3 {
			t.Fatalf("got %+v,%v", rec, err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		_, err := newLoggedInService("tok").FetchOverageUsage()
		if err == nil || err.Error() != "fetch overage usage failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchOverageUsage()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchOverageUsage()
		mustErr(t, err)
	})
}

func TestFetchActiveGrants(t *testing.T) {
	if grants, err := (&Service{}).FetchActiveGrants(); grants != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", grants, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"grant_id":"g1"}]}`))
		}))
		grants, err := newLoggedInService("tok").FetchActiveGrants()
		if err != nil || len(grants) != 1 || grants[0].GrantID != "g1" {
			t.Fatalf("got %+v,%v", grants, err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchActiveGrants()
		if err == nil || err.Error() != "fetch active grants failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchActiveGrants()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchActiveGrants()
		mustErr(t, err)
	})
}

func TestFetchCloudOptimizationConfig(t *testing.T) {
	if cfg, err := (&Service{}).FetchCloudOptimizationConfig(); cfg != "" || err == nil {
		t.Fatalf("expected not-logged-in error, got %q,%v", cfg, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"config":{"enabled":true}}`))
		}))
		cfg, err := newLoggedInService("tok").FetchCloudOptimizationConfig()
		if err != nil || !strings.Contains(cfg, `"enabled":true`) {
			t.Fatalf("got %q,%v", cfg, err)
		}
	})

	t.Run("nil config", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		cfg, err := newLoggedInService("tok").FetchCloudOptimizationConfig()
		if err != nil || cfg != "" {
			t.Fatalf("got %q,%v", cfg, err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchCloudOptimizationConfig()
		if err == nil || err.Error() != "fetch optimization config failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchCloudOptimizationConfig()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchCloudOptimizationConfig()
		mustErr(t, err)
	})
}

func TestPushCloudOptimizationConfig(t *testing.T) {
	if err := (&Service{}).PushCloudOptimizationConfig("{}"); err == nil || err.Error() != "not logged in" {
		t.Fatalf("got %v", err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPut {
				t.Errorf("unexpected method %s", r.Method)
			}
			body, _ := io.ReadAll(r.Body)
			if string(body) != `{"a":1}` {
				t.Errorf("unexpected body %q", body)
			}
		}))
		if err := newLoggedInService("tok").PushCloudOptimizationConfig(`{"a":1}`); err != nil {
			t.Fatalf("error: %v", err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		}))
		err := newLoggedInService("tok").PushCloudOptimizationConfig("{}")
		if err == nil || err.Error() != "push optimization config failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		mustErr(t, newLoggedInService("tok").PushCloudOptimizationConfig("{}"))
	})
}

func TestMapToJSONString(t *testing.T) {
	if got := mapToJSONString(map[string]int{"a": 1}); got != `{"a":1}` {
		t.Fatalf("got %q", got)
	}
}

func TestFetchCloudModelStats(t *testing.T) {
	if stats, err := (&Service{}).FetchCloudModelStats(); stats != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", stats, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"model":"gpt","total_requests":2}]}`))
		}))
		stats, err := newLoggedInService("tok").FetchCloudModelStats()
		if err != nil || len(stats) != 1 || stats[0].Model != "gpt" {
			t.Fatalf("got %+v,%v", stats, err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchCloudModelStats()
		if err == nil || err.Error() != "fetch cloud model stats failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchCloudModelStats()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchCloudModelStats()
		mustErr(t, err)
	})
}

func TestFetchPlans(t *testing.T) {
	if plans, err := (&Service{}).FetchPlans(); plans != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", plans, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":[{"plan_id":"free"}]}`))
		}))
		plans, err := newLoggedInService("tok").FetchPlans()
		if err != nil || len(plans) != 1 || plans[0].PlanID != "free" {
			t.Fatalf("got %+v,%v", plans, err)
		}
	})

	t.Run("nil data returns empty slice", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		plans, err := newLoggedInService("tok").FetchPlans()
		if err != nil || plans == nil || len(plans) != 0 {
			t.Fatalf("got %+v,%v", plans, err)
		}
	})

	t.Run("server error message", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"no plans"}`))
		}))
		_, err := newLoggedInService("tok").FetchPlans()
		if err == nil || err.Error() != "no plans" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("server error default", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchPlans()
		if err == nil || err.Error() != "fetch plans failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchPlans()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchPlans()
		mustErr(t, err)
	})
}

func TestFetchProviderHealthMetrics(t *testing.T) {
	if got := (&Service{}).FetchProviderHealthMetrics("p1"); got != nil {
		t.Fatalf("expected nil when not logged in, got %v", got)
	}

	t.Run("success with provider id", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/admin/provider-health" || r.URL.Query().Get("provider_id") != "p1" {
				t.Errorf("unexpected request %s", r.URL.String())
			}
			_, _ = w.Write([]byte(`{"data":[{"healthy":true}]}`))
		}))
		got := newLoggedInService("tok").FetchProviderHealthMetrics("p1")
		if len(got) != 1 {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("success without provider id", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery != "" {
				t.Errorf("unexpected query %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"data":[]}`))
		}))
		if got := newLoggedInService("tok").FetchProviderHealthMetrics(""); len(got) != 0 {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		if got := newLoggedInService("tok").FetchProviderHealthMetrics(""); got != nil {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		if got := newLoggedInService("tok").FetchProviderHealthMetrics(""); got != nil {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("request build error", func(t *testing.T) {
		t.Setenv("PLATFORM_API_BASE_URL", "://bad")
		resetConfiguredBaseURL(t)
		if got := newLoggedInService("tok").FetchProviderHealthMetrics(""); got != nil {
			t.Fatalf("got %v", got)
		}
	})
}

func TestFetchProviderHealthSummary(t *testing.T) {
	if got := (&Service{}).FetchProviderHealthSummary(); got != nil {
		t.Fatalf("expected nil when not logged in, got %v", got)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/admin/provider-health/summary" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[{"total":1}]}`))
		}))
		if got := newLoggedInService("tok").FetchProviderHealthSummary(); len(got) != 1 {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		if got := newLoggedInService("tok").FetchProviderHealthSummary(); got != nil {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		if got := newLoggedInService("tok").FetchProviderHealthSummary(); got != nil {
			t.Fatalf("got %v", got)
		}
	})
}

func TestFetchByokPolicies(t *testing.T) {
	if got := (&Service{}).FetchByokPolicies(); got != nil {
		t.Fatalf("expected nil when not logged in, got %v", got)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/enterprise/byok-policy" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"p"}]}`))
		}))
		if got := newLoggedInService("tok").FetchByokPolicies(); len(got) != 1 {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		if got := newLoggedInService("tok").FetchByokPolicies(); got != nil {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		if got := newLoggedInService("tok").FetchByokPolicies(); got != nil {
			t.Fatalf("got %v", got)
		}
	})
}

func TestCreateByokPolicy(t *testing.T) {
	if _, err := (&Service{}).CreateByokPolicy(map[string]any{}); err == nil || err.Error() != "not logged in" {
		t.Fatalf("got %v", err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				t.Errorf("unexpected method %s", r.Method)
			}
			_, _ = w.Write([]byte(`{"data":{"id":"new"}}`))
		}))
		got, err := newLoggedInService("tok").CreateByokPolicy(map[string]any{"name": "p"})
		if err != nil || got["id"] != "new" {
			t.Fatalf("got %v,%v", got, err)
		}
	})

	t.Run("marshal error", func(t *testing.T) {
		_, err := newLoggedInService("tok").CreateByokPolicy(map[string]any{"bad": make(chan int)})
		mustErr(t, err)
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").CreateByokPolicy(map[string]any{})
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").CreateByokPolicy(map[string]any{})
		mustErr(t, err)
	})
}

func TestFetchRecommendedCombos(t *testing.T) {
	if combos, err := (&Service{}).FetchRecommendedCombos(); combos != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", combos, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"allowed_models":"[\"gpt-4\",\"claude\"]"}}`))
		}))
		combos, err := newLoggedInService("tok").FetchRecommendedCombos()
		if err != nil || len(combos) != 1 || len(combos[0].Models) != 2 {
			t.Fatalf("got %+v,%v", combos, err)
		}
	})

	t.Run("invalid allowed models", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"allowed_models":"not-json"}}`))
		}))
		combos, err := newLoggedInService("tok").FetchRecommendedCombos()
		if err != nil || combos != nil {
			t.Fatalf("got %+v,%v", combos, err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchRecommendedCombos()
		if err == nil || err.Error() != "fetch recommended combos failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchRecommendedCombos()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchRecommendedCombos()
		mustErr(t, err)
	})
}

func TestParseCloudCombos(t *testing.T) {
	if combos := parseCloudCombos("not-json"); combos != nil {
		t.Fatalf("expected nil for invalid json, got %v", combos)
	}
	if combos := parseCloudCombos("[]"); combos != nil {
		t.Fatalf("expected nil for empty list, got %v", combos)
	}
	combos := parseCloudCombos(`["a","b"]`)
	if len(combos) != 1 || combos[0].Strategy != "fallback" || len(combos[0].Models) != 2 {
		t.Fatalf("unexpected combos %+v", combos)
	}
}

func TestFetchOfficialComboTemplates(t *testing.T) {
	if templates, err := (&Service{}).FetchOfficialComboTemplates(nil); templates != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", templates, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/combo-templates" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[{"name":"t1"}]}`))
		}))
		templates, err := newLoggedInService("tok").FetchOfficialComboTemplates(nil)
		if err != nil || len(templates) != 1 || templates[0].Name != "t1" {
			t.Fatalf("got %+v,%v", templates, err)
		}
	})

	t.Run("nil data returns empty slice", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		templates, err := newLoggedInService("tok").FetchOfficialComboTemplates(nil)
		if err != nil || templates == nil || len(templates) != 0 {
			t.Fatalf("got %+v,%v", templates, err)
		}
	})

	t.Run("server error message", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"nope"}`))
		}))
		_, err := newLoggedInService("tok").FetchOfficialComboTemplates(nil)
		if err == nil || err.Error() != "nope" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("server error default", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchOfficialComboTemplates(nil)
		if err == nil || err.Error() != "fetch official combo templates failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchOfficialComboTemplates(nil)
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchOfficialComboTemplates(nil)
		mustErr(t, err)
	})
}

func TestFetchCloudCombos(t *testing.T) {
	if combos, err := (&Service{}).FetchCloudCombos(); combos != nil || err == nil {
		t.Fatalf("expected not-logged-in error, got %v,%v", combos, err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/combos" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[{"combo_id":"c1","display_name":"C1"}]}`))
		}))
		combos, err := newLoggedInService("tok").FetchCloudCombos()
		if err != nil || len(combos) != 1 || combos[0].ComboID != "c1" {
			t.Fatalf("got %+v,%v", combos, err)
		}
	})

	t.Run("nil data returns empty slice", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{}`))
		}))
		combos, err := newLoggedInService("tok").FetchCloudCombos()
		if err != nil || combos == nil || len(combos) != 0 {
			t.Fatalf("got %+v,%v", combos, err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").FetchCloudCombos()
		if err == nil || err.Error() != "fetch cloud combos failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").FetchCloudCombos()
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").FetchCloudCombos()
		mustErr(t, err)
	})
}

func TestPushCloudCombo(t *testing.T) {
	if _, err := (&Service{}).PushCloudCombo("n", "N", "d", "fallback", 1, "", nil, nil); err == nil || err.Error() != "not logged in" {
		t.Fatalf("got %v", err)
	}

	t.Run("success with full payload", func(t *testing.T) {
		var got map[string]any
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/combos" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = w.Write([]byte(`{"data":{"combo_id":"c2"}}`))
		}))
		combo, err := newLoggedInService("tok").PushCloudCombo("logical", "Display", "desc", "fallback", 3, "quick", map[string]any{"k": "v"}, []byte(`[{"model":"m1"}]`))
		if err != nil || combo == nil || combo.ComboID != "c2" {
			t.Fatalf("got %+v,%v", combo, err)
		}
		if got["logical_name"] != "logical" || got["quick_strategy"] != "quick" || got["source"] != "local" {
			t.Fatalf("unexpected payload %+v", got)
		}
		if _, ok := got["steps"].([]any); !ok {
			t.Fatalf("expected steps in payload, got %+v", got["steps"])
		}
	})

	t.Run("invalid steps are omitted", func(t *testing.T) {
		var got map[string]any
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = w.Write([]byte(`{"data":{}}`))
		}))
		if _, err := newLoggedInService("tok").PushCloudCombo("n", "N", "", "fallback", 0, "", nil, []byte(`bad`)); err != nil {
			t.Fatalf("error: %v", err)
		}
		if _, ok := got["steps"]; ok {
			t.Fatalf("expected steps omitted, got %+v", got["steps"])
		}
		if _, ok := got["quick_strategy"]; ok {
			t.Fatal("expected quick_strategy omitted when empty")
		}
		if _, ok := got["task_profile"]; ok {
			t.Fatal("expected task_profile omitted when nil")
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{}`))
		}))
		_, err := newLoggedInService("tok").PushCloudCombo("n", "N", "", "", 0, "", nil, nil)
		if err == nil || err.Error() != "push cloud combo failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("invalid json", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`bad`))
		}))
		_, err := newLoggedInService("tok").PushCloudCombo("n", "N", "", "", 0, "", nil, nil)
		mustErr(t, err)
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		_, err := newLoggedInService("tok").PushCloudCombo("n", "N", "", "", 0, "", nil, nil)
		mustErr(t, err)
	})
}

func TestUpdateCloudCombo(t *testing.T) {
	if err := (&Service{}).UpdateCloudCombo("c1", "n", "d", "s", 1, "active", "q", nil, nil); err == nil || err.Error() != "not logged in" {
		t.Fatalf("got %v", err)
	}

	t.Run("success with all fields", func(t *testing.T) {
		var got map[string]any
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPut || r.URL.Path != "/combos/c1" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			_ = json.NewDecoder(r.Body).Decode(&got)
		}))
		if err := newLoggedInService("tok").UpdateCloudCombo("c1", "Name", "Desc", "priority", 2, "active", "quick", map[string]any{"k": "v"}, []byte(`[{"model":"m"}]`)); err != nil {
			t.Fatalf("error: %v", err)
		}
		for _, key := range []string{"display_name", "description", "strategy", "sticky_uses", "status", "quick_strategy", "task_profile", "steps"} {
			if _, ok := got[key]; !ok {
				t.Errorf("missing %q in payload %+v", key, got)
			}
		}
	})

	t.Run("empty fields omitted and invalid steps ignored", func(t *testing.T) {
		var got map[string]any
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&got)
		}))
		if err := newLoggedInService("tok").UpdateCloudCombo("c1", "", "", "", 0, "", "", nil, []byte(`bad`)); err != nil {
			t.Fatalf("error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("expected empty payload, got %+v", got)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		err := newLoggedInService("tok").UpdateCloudCombo("c1", "n", "", "", 0, "", "", nil, nil)
		if err == nil || err.Error() != "update cloud combo failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		mustErr(t, newLoggedInService("tok").UpdateCloudCombo("c1", "n", "", "", 0, "", "", nil, nil))
	})
}

func TestDeleteCloudCombo(t *testing.T) {
	if err := (&Service{}).DeleteCloudCombo("c1"); err == nil || err.Error() != "not logged in" {
		t.Fatalf("got %v", err)
	}

	t.Run("success", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodDelete || r.URL.Path != "/combos/c1" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
		}))
		if err := newLoggedInService("tok").DeleteCloudCombo("c1"); err != nil {
			t.Fatalf("error: %v", err)
		}
	})

	t.Run("server error", func(t *testing.T) {
		withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		err := newLoggedInService("tok").DeleteCloudCombo("c1")
		if err == nil || err.Error() != "delete cloud combo failed" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("network error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		ts.Close()
		t.Setenv("PLATFORM_API_BASE_URL", ts.URL)
		resetConfiguredBaseURL(t)
		mustErr(t, newLoggedInService("tok").DeleteCloudCombo("c1"))
	})
}

func TestSyncCloudCombosToLocal(t *testing.T) {
	withPlatformServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"combo_id":"c1"}]}`))
	}))
	combos, err := newLoggedInService("tok").SyncCloudCombosToLocal()
	if err != nil || len(combos) != 1 {
		t.Fatalf("got %+v,%v", combos, err)
	}

	if _, err := (&Service{}).SyncCloudCombosToLocal(); err == nil {
		t.Fatal("expected error when not logged in")
	}
}
