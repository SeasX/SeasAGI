package usage

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func initTestDB(t *testing.T) {
	t.Helper()
	if err := database.Init(filepath.Join(t.TempDir(), "usage-test.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

// The usage reporting endpoint must actually write to usage_records, avoiding stats that are always 0.
func TestIngestUsageWritesRecords(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/internal/usage", IngestUsage)

	body := `[{"request_id":"req-1","user_id":"user-1","channel_id":"ch-1","model":"gpt-4o-mini","input_tokens":12,"output_tokens":34,"cost_usd":0.0012,"total_cost_usd":0.0012,"status_code":200},
	          {"request_id":"req-2","user_id":"user-1","channel_id":"ch-1","model":"gpt-4o-mini","status_code":502,"error_category":"upstream"}]`
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/usage", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("ingest status = %d: %s", recorder.Code, recorder.Body.String())
	}

	var count, input, output, errors int
	if err := database.DB.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0), COALESCE(SUM(is_error),0)
		 FROM usage_records WHERE user_id = ?`, "user-1",
	).Scan(&count, &input, &output, &errors); err != nil {
		t.Fatalf("query usage failed: %v", err)
	}
	if count != 2 || input != 12 || output != 34 || errors != 1 {
		t.Fatalf("unexpected usage rows: count=%d input=%d output=%d errors=%d", count, input, output, errors)
	}
}

// A single event object should also be accepted.
func TestIngestUsageAcceptsSingleObject(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/internal/usage", IngestUsage)

	body := `{"request_id":"req-single","user_id":"user-2","channel_id":"ch-2","model":"m"}`
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/usage", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusOK {
		t.Fatalf("ingest status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM usage_records WHERE user_id = ?`, "user-2").Scan(&count); err != nil {
		t.Fatalf("query usage failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 row, got %d", count)
	}
}

// Re-delivering the same request_id keeps only the first row; cost fields are no longer discarded after being received.
func TestIngestUsageIsIdempotentAndPersistsCost(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/internal/usage", IngestUsage)
	body := `{"request_id":"req-dup","user_id":"user-3","channel_id":"ch-3","model":"gpt-4o","input_tokens":100,"output_tokens":50,"cost_usd":0.0025,"total_cost_usd":0.0037}`

	for attempt, wantIngested := range []int{1, 0} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/internal/usage", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("attempt %d: status = %d: %s", attempt, rec.Code, rec.Body.String())
		}
		var resp struct {
			Ingested   int `json:"ingested"`
			Duplicates int `json:"duplicates"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.Ingested != wantIngested {
			t.Fatalf("attempt %d: ingested = %d, want %d", attempt, resp.Ingested, wantIngested)
		}
		if attempt == 1 && resp.Duplicates != 1 {
			t.Fatalf("attempt 1: duplicates = %d, want 1", resp.Duplicates)
		}
	}

	var count int
	var cost, total float64
	if err := database.DB.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(cost_usd),0), COALESCE(SUM(total_cost_usd),0)
		 FROM usage_records WHERE request_id = 'req-dup'`,
	).Scan(&count, &cost, &total); err != nil {
		t.Fatalf("query usage: %v", err)
	}
	if count != 1 {
		t.Fatalf("duplicate rows = %d, want 1", count)
	}
	if cost != 0.0025 || total != 0.0037 {
		t.Fatalf("cost not persisted: cost_usd=%v total_cost_usd=%v", cost, total)
	}
}

// A missing request_id would make stats non-deduplicable, so the whole batch must be rejected rather than silently dropped.
func TestIngestUsageRejectsMissingRequestID(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/internal/usage", IngestUsage)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/usage",
		strings.NewReader(`{"user_id":"user-4","channel_id":"ch-4","model":"m"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	var count int
	_ = database.DB.QueryRow(`SELECT COUNT(*) FROM usage_records`).Scan(&count)
	if count != 0 {
		t.Fatalf("rejected batch wrote %d rows, want 0", count)
	}
}

// The internal reporting endpoint must authenticate: 503 when not configured, 401 on a wrong token, and pass with the correct token.
func TestInternalAuthProtectsIngestRoute(t *testing.T) {
	cases := []struct {
		name   string
		env    string
		header string
		want   int
	}{
		{"not-configured", "", "", http.StatusServiceUnavailable},
		{"anonymous", "test-internal-token", "", http.StatusUnauthorized},
		{"wrong-token", "test-internal-token", "Bearer wrong", http.StatusUnauthorized},
		{"valid", "test-internal-token", "Bearer test-internal-token", http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INTERNAL_API_TOKEN", tc.env)
			t.Setenv("ADMIN_SECRET", "")

			router := gin.New()
			router.POST("/internal/usage", InternalAuth(), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})

			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/internal/usage", strings.NewReader("{}"))
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			router.ServeHTTP(recorder, req)
			if recorder.Code != tc.want {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.want)
			}
		})
	}
}

// The period start must be computed in UTC, ensuring same-day/weekly/monthly stats do not miss the first day.
func TestPeriodStartUTC(t *testing.T) {
	// 2026-10-25 is a Sunday; the UTC same-day start should be 00:00:00.
	now := time.Date(2026, 10, 25, 23, 59, 59, 0, time.UTC)

	day := periodStartUTC(now, "day")
	if want := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC); !day.Equal(want) {
		t.Fatalf("day start = %v, want %v", day, want)
	}

	week := periodStartUTC(now, "week")
	if want := time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC); !week.Equal(want) {
		t.Fatalf("week start = %v, want %v", week, want)
	}

	month := periodStartUTC(now, "month")
	if want := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC); !month.Equal(want) {
		t.Fatalf("month start = %v, want %v", month, want)
	}

	// A local timezone input should also be converted to UTC.
	local := time.Date(2026, 10, 26, 7, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	if got := periodStartUTC(local, "day"); !got.Equal(time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("local day start = %v, want 2026-10-25 UTC", got)
	}
}

// MAG-1: the pricing contract values are persisted, and an unrecognized status is
// never recorded as "priced".
func TestIngestUsagePersistsPricingContract(t *testing.T) {
	initTestDB(t)

	router := gin.New()
	router.POST("/internal/usage", IngestUsage)
	body := `[{"request_id":"req-p1","user_id":"user-p","channel_id":"ch-p","model":"mystery","input_tokens":10,"output_tokens":5,"pricing_status":"fallback","unpriced_tokens":15,"cache_unknown_tokens":3},
	          {"request_id":"req-p2","user_id":"user-p","channel_id":"ch-p","model":"mystery2","pricing_status":"bogus"}]`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/usage", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ingest status = %d: %s", rec.Code, rec.Body.String())
	}

	var status string
	var unpriced, cacheUnknown int
	if err := database.DB.QueryRow(
		`SELECT pricing_status, unpriced_tokens, cache_unknown_tokens FROM usage_records WHERE request_id = 'req-p1'`,
	).Scan(&status, &unpriced, &cacheUnknown); err != nil {
		t.Fatalf("query pricing row: %v", err)
	}
	if status != "fallback" || unpriced != 15 || cacheUnknown != 3 {
		t.Fatalf("pricing row = %q/%d/%d, want fallback/15/3", status, unpriced, cacheUnknown)
	}

	var bogusStatus string
	if err := database.DB.QueryRow(
		`SELECT pricing_status FROM usage_records WHERE request_id = 'req-p2'`,
	).Scan(&bogusStatus); err != nil {
		t.Fatalf("query bogus row: %v", err)
	}
	if bogusStatus != "unpriced" {
		t.Fatalf("unknown status recorded as %q, want unpriced", bogusStatus)
	}
}

func TestNormalizePricingStatus(t *testing.T) {
	cases := map[string]string{
		"":         "priced",
		"PRICED":   "priced",
		"Fallback": "fallback",
		"skipped":  "skipped",
		"weird":    "unpriced",
	}
	for in, want := range cases {
		if got := normalizePricingStatus(in); got != want {
			t.Errorf("normalizePricingStatus(%q) = %q, want %q", in, got, want)
		}
	}
}
