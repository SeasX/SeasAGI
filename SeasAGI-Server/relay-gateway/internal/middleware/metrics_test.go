package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// withCollector temporarily replaces the global collector and restores it after the test so other cases are unaffected.
func withCollector(t *testing.T, c *MetricsCollector) {
	t.Helper()
	orig := globalCollector
	globalCollector = c
	t.Cleanup(func() { globalCollector = orig })
}

func TestMetricsMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("records success and error requests", func(t *testing.T) {
		withCollector(t, newMetricsCollector())

		r := gin.New()
		r.Use(Metrics())
		r.GET("/ok", func(c *gin.Context) {
			c.Set("channel_id", "ch-1")
			c.Set("request_model", "m-1")
			c.Status(http.StatusOK)
		})
		r.GET("/fail", func(c *gin.Context) { c.Status(http.StatusInternalServerError) })

		for _, path := range []string{"/ok", "/fail"} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != http.StatusOK && w.Code != http.StatusInternalServerError {
				t.Fatalf("unexpected status %d for %s", w.Code, path)
			}
		}

		families, err := globalCollector.registry.Gather()
		if err != nil {
			t.Fatalf("gather: %v", err)
		}
		if len(families) == 0 {
			t.Fatal("expected metrics to be gathered")
		}
	})

	t.Run("nil collector is a no-op", func(t *testing.T) {
		withCollector(t, nil)
		r := gin.New()
		r.Use(Metrics())
		r.GET("/ok", func(c *gin.Context) { c.Status(http.StatusOK) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/ok", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
	})
}

func TestMetricsHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	scrape := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
		if token != "" {
			req.Header.Set("Authorization", token)
		}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = req
		MetricsHandler(c)
		return w
	}

	t.Run("nil collector returns 404", func(t *testing.T) {
		withCollector(t, nil)
		if got := scrape("").Code; got != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", got)
		}
	})

	t.Run("no token configured fails closed", func(t *testing.T) {
		withCollector(t, newMetricsCollector())
		t.Setenv("METRICS_TOKEN", "")
		t.Setenv("ADMIN_SECRET", "")
		if got := scrape("").Code; got != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", got)
		}
	})

	t.Run("wrong token returns 401", func(t *testing.T) {
		withCollector(t, newMetricsCollector())
		t.Setenv("METRICS_TOKEN", "metrics-secret")
		if got := scrape("Bearer wrong").Code; got != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", got)
		}
	})

	t.Run("valid metrics token exposes metrics", func(t *testing.T) {
		withCollector(t, newMetricsCollector())
		t.Setenv("METRICS_TOKEN", "metrics-secret")
		w := scrape("Bearer metrics-secret")
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		if !strings.Contains(w.Body.String(), "seasagi_relay_requests_in_flight") {
			t.Fatalf("metrics body missing expected metric: %s", w.Body.String())
		}
	})

	t.Run("admin secret fallback and stats provider", func(t *testing.T) {
		withCollector(t, newMetricsCollector())
		t.Setenv("METRICS_TOKEN", "")
		t.Setenv("ADMIN_SECRET", "admin-secret")

		origProvider := statsProvider
		SetChannelStatsProvider(func() []ChannelStat {
			return []ChannelStat{
				{ChannelID: "ch-1", ProviderType: "openai", Enabled: true, Healthy: true},
				{ChannelID: "", ProviderType: "", Enabled: false, Healthy: false},
			}
		})
		t.Cleanup(func() { statsProvider = origProvider })

		w := scrape("Bearer admin-secret")
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", w.Code)
		}
		body := w.Body.String()
		if !strings.Contains(body, `seasagi_relay_channel_health{channel_id="ch-1",provider_type="openai"} 1`) {
			t.Fatalf("expected healthy channel metric, got: %s", body)
		}
		if !strings.Contains(body, `seasagi_relay_channels_total 2`) {
			t.Fatalf("expected channels_total=2, got: %s", body)
		}
	})
}

func TestMetricsTokenMatches(t *testing.T) {
	cases := []struct {
		name          string
		expected      string
		authorization string
		want          bool
	}{
		{"exact match", "tok", "Bearer tok", true},
		{"case-insensitive scheme", "tok", "bearer tok", true},
		{"wrong token", "tok", "Bearer nope", false},
		{"missing header", "tok", "", false},
		{"scheme only", "tok", "Bearer ", false},
		{"no scheme", "tok", "tok", false},
		{"empty expected", "", "Bearer tok", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := metricsTokenMatches(tc.expected, tc.authorization); got != tc.want {
				t.Fatalf("metricsTokenMatches(%q, %q) = %v, want %v", tc.expected, tc.authorization, got, tc.want)
			}
		})
	}
}

func TestMetricsLabelAndOutcome(t *testing.T) {
	if got := metricsLabel(""); got != metricsLabelUnset {
		t.Fatalf("metricsLabel(\"\") = %q, want %q", got, metricsLabelUnset)
	}
	if got := metricsLabel("ch-1"); got != "ch-1" {
		t.Fatalf("metricsLabel(ch-1) = %q", got)
	}

	for _, code := range []int{200, 204, 302, 399} {
		if got := metricsOutcome(code); got != "success" {
			t.Fatalf("metricsOutcome(%d) = %q, want success", code, got)
		}
	}
	for _, code := range []int{199, 400, 500} {
		if got := metricsOutcome(code); got != "error" {
			t.Fatalf("metricsOutcome(%d) = %q, want error", code, got)
		}
	}
}
