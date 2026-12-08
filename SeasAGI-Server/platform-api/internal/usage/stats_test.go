package usage

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// execUsageSQL runs a SQL statement and asserts success, letting statistics tests build usage_records data directly.
func execUsageSQL(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := database.DB.Exec(query, args...); err != nil {
		t.Fatalf("exec failed: %v\nquery: %s", err, query)
	}
}

// newUsageUserRouter builds a test router with user_id injected.
func newUsageUserRouter(method, path, userID string, handler gin.HandlerFunc) *gin.Engine {
	router := gin.New()
	router.Handle(method, path, func(c *gin.Context) {
		c.Set("user_id", userID)
		handler(c)
	})
	return router
}

// serveUsage performs one request and returns the recorder.
func serveUsage(router *gin.Engine, method, path string, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, req)
	return recorder
}

func decodeUsageJSON[T any](t *testing.T, body []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode body failed: %v: %s", err, string(body))
	}
	return out
}

// GetUserUsage must aggregate by period and separate unpriced requests.
func TestGetUserUsageAggregatesPeriod(t *testing.T) {
	initTestDB(t)

	execUsageSQL(t, `INSERT INTO usage_records
		(user_id, channel_id, model, capability, input_tokens, output_tokens, request_count, is_error, pricing_status, unpriced_tokens)
		VALUES (?, ?, ?, ?, ?, ?, 1, 0, 'priced', 0)`, "u-usage", "c-1", "gpt-4o", "chat", 10, 5)
	execUsageSQL(t, `INSERT INTO usage_records
		(user_id, channel_id, model, capability, input_tokens, output_tokens, request_count, is_error, error_category, pricing_status, unpriced_tokens)
		VALUES (?, ?, ?, ?, 0, 0, 1, 1, 'upstream', 'unpriced', 7)`, "u-usage", "c-1", "gpt-4o", "chat")
	execUsageSQL(t, `INSERT INTO usage_records
		(user_id, channel_id, model, capability, input_tokens, output_tokens, request_count)
		VALUES (?, ?, ?, ?, 100, 100, 1)`, "u-other", "c-2", "gpt-4o", "chat")

	router := newUsageUserRouter(http.MethodGet, "/usage", "u-usage", GetUserUsage)

	recorder := serveUsage(router, http.MethodGet, "/usage?period=day", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	summary := decodeUsageJSON[UsageSummary](t, recorder.Body.Bytes())
	if summary.Period != "day" {
		t.Errorf("period = %q, want day", summary.Period)
	}
	if summary.TotalRequests != 2 || summary.TotalInputTok != 10 || summary.TotalOutputTok != 5 {
		t.Errorf("totals = %d/%d/%d, want 2/10/5", summary.TotalRequests, summary.TotalInputTok, summary.TotalOutputTok)
	}
	if summary.TotalTokens != 15 {
		t.Errorf("total tokens = %d, want 15", summary.TotalTokens)
	}
	if summary.TotalErrors != 1 {
		t.Errorf("total errors = %d, want 1", summary.TotalErrors)
	}
	if summary.UnpricedRequests != 1 || summary.UnpricedTokens != 7 {
		t.Errorf("unpriced = %d/%d, want 1/7", summary.UnpricedRequests, summary.UnpricedTokens)
	}

	// Without a period it aggregates by month by default.
	recorder = serveUsage(router, http.MethodGet, "/usage", "")
	summary = decodeUsageJSON[UsageSummary](t, recorder.Body.Bytes())
	if summary.Period != "month" {
		t.Errorf("default period = %q, want month", summary.Period)
	}
}

// A failing query should return an empty summary rather than 500.
func TestGetUserUsageHandlesQueryError(t *testing.T) {
	initTestDB(t)
	execUsageSQL(t, `DROP TABLE usage_records`)

	router := newUsageUserRouter(http.MethodGet, "/usage", "u-usage", GetUserUsage)
	recorder := serveUsage(router, http.MethodGet, "/usage?period=week", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	summary := decodeUsageJSON[UsageSummary](t, recorder.Body.Bytes())
	if summary.Period != "week" || summary.TotalRequests != 0 || summary.TotalTokens != 0 {
		t.Errorf("unexpected summary on query error: %+v", summary)
	}
}

// GetUserModelUsage groups by model/capability and orders by request count descending.
func TestGetUserModelUsageGroupsByModel(t *testing.T) {
	initTestDB(t)

	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, capability, input_tokens, output_tokens, request_count)
		VALUES (?, ?, 'model-a', 'chat', 1, 2, 1)`, "u-model", "c-1")
	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, capability, input_tokens, output_tokens, request_count)
		VALUES (?, ?, 'model-a', 'chat', 3, 4, 1)`, "u-model", "c-1")
	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, capability, input_tokens, output_tokens, request_count)
		VALUES (?, ?, 'model-b', 'embedding', 5, 6, 1)`, "u-model", "c-1")

	router := newUsageUserRouter(http.MethodGet, "/usage/models", "u-model", GetUserModelUsage)
	recorder := serveUsage(router, http.MethodGet, "/usage/models", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	payload := decodeUsageJSON[struct {
		Object string       `json:"object"`
		Data   []ModelUsage `json:"data"`
	}](t, recorder.Body.Bytes())
	if payload.Object != "list" || len(payload.Data) != 2 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if payload.Data[0].Model != "model-a" || payload.Data[0].TotalRequests != 2 {
		t.Errorf("first item = %+v, want model-a/2", payload.Data[0])
	}
	if payload.Data[0].TotalInputTok != 4 || payload.Data[0].TotalOutputTok != 6 {
		t.Errorf("model-a tokens = %d/%d, want 4/6", payload.Data[0].TotalInputTok, payload.Data[0].TotalOutputTok)
	}

	// A user without data should get an empty array rather than null.
	recorder = serveUsage(newUsageUserRouter(http.MethodGet, "/usage/models", "u-none", GetUserModelUsage), http.MethodGet, "/usage/models?period=day", "")
	if !strings.Contains(recorder.Body.String(), `"data":[]`) {
		t.Errorf("empty model usage = %s, want empty data array", recorder.Body.String())
	}
}

func TestGetUserModelUsageQueryError(t *testing.T) {
	initTestDB(t)
	execUsageSQL(t, `DROP TABLE usage_records`)

	router := newUsageUserRouter(http.MethodGet, "/usage/models", "u-model", GetUserModelUsage)
	recorder := serveUsage(router, http.MethodGet, "/usage/models", "")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
}

// GetErrorDistribution counts only failed requests, grouped by category.
func TestGetErrorDistributionCountsCategories(t *testing.T) {
	initTestDB(t)

	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, is_error, error_category)
		VALUES ('u-err', 'c-1', 'm', 1, 'upstream')`)
	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, is_error, error_category)
		VALUES ('u-err', 'c-1', 'm', 1, 'upstream')`)
	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, is_error, error_category)
		VALUES ('u-err', 'c-1', 'm', 1, 'timeout')`)
	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, is_error, error_category)
		VALUES ('u-err', 'c-1', 'm', 0, 'ignored')`)

	router := newUsageUserRouter(http.MethodGet, "/usage/errors", "u-err", GetErrorDistribution)
	recorder := serveUsage(router, http.MethodGet, "/usage/errors", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	payload := decodeUsageJSON[struct {
		Data []ErrorDistribution `json:"data"`
	}](t, recorder.Body.Bytes())
	if len(payload.Data) != 2 {
		t.Fatalf("distributions = %+v, want 2 entries", payload.Data)
	}
	if payload.Data[0].Category != "upstream" || payload.Data[0].Count != 2 {
		t.Errorf("first distribution = %+v, want upstream/2", payload.Data[0])
	}

	recorder = serveUsage(newUsageUserRouter(http.MethodGet, "/usage/errors", "u-none", GetErrorDistribution), http.MethodGet, "/usage/errors?period=day", "")
	if !strings.Contains(recorder.Body.String(), `"data":[]`) {
		t.Errorf("empty user distribution = %s, want empty data array", recorder.Body.String())
	}
}

func TestGetErrorDistributionQueryError(t *testing.T) {
	initTestDB(t)
	execUsageSQL(t, `DROP TABLE usage_records`)

	router := newUsageUserRouter(http.MethodGet, "/usage/errors", "u-err", GetErrorDistribution)
	recorder := serveUsage(router, http.MethodGet, "/usage/errors", "")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
}

// GetUsageTimeline buckets by hour/day and computes the success rate.
func TestGetUsageTimelineBuckets(t *testing.T) {
	initTestDB(t)

	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, is_error) VALUES ('u-tl', 'c-1', 'm', 0)`)
	execUsageSQL(t, `INSERT INTO usage_records (user_id, channel_id, model, is_error) VALUES ('u-tl', 'c-1', 'm', 1)`)

	router := newUsageUserRouter(http.MethodGet, "/usage/timeline", "u-tl", GetUsageTimeline)

	recorder := serveUsage(router, http.MethodGet, "/usage/timeline", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	payload := decodeUsageJSON[struct {
		Data []TimelinePoint `json:"data"`
	}](t, recorder.Body.Bytes())
	if len(payload.Data) != 1 {
		t.Fatalf("timeline points = %+v, want 1 bucket", payload.Data)
	}
	point := payload.Data[0]
	if point.TotalCount != 2 || point.ErrorCount != 1 {
		t.Errorf("bucket counts = %d/%d, want 2/1", point.TotalCount, point.ErrorCount)
	}
	if math.Abs(point.SuccessRate-50.0) > 0.0001 {
		t.Errorf("success rate = %v, want 50", point.SuccessRate)
	}

	// Both day-level bucketing and the 7d/30d periods should work.
	for _, query := range []string{"/usage/timeline?period=7d&interval=day", "/usage/timeline?period=30d&interval=day"} {
		recorder = serveUsage(router, http.MethodGet, query, "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d: %s", query, recorder.Code, recorder.Body.String())
		}
		payload = decodeUsageJSON[struct {
			Data []TimelinePoint `json:"data"`
		}](t, recorder.Body.Bytes())
		if len(payload.Data) != 1 {
			t.Fatalf("%s points = %+v, want 1 bucket", query, payload.Data)
		}
	}
}

func TestGetUsageTimelineQueryError(t *testing.T) {
	initTestDB(t)
	execUsageSQL(t, `DROP TABLE usage_records`)

	router := newUsageUserRouter(http.MethodGet, "/usage/timeline", "u-tl", GetUsageTimeline)
	recorder := serveUsage(router, http.MethodGet, "/usage/timeline", "")
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", recorder.Code, recorder.Body.String())
	}
}

// failingReader simulates a failure while reading the request body.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

// Invalid JSON and a read failure both return 400.
func TestIngestUsageRejectsBadRequestBody(t *testing.T) {
	initTestDB(t)
	router := gin.New()
	router.POST("/internal/usage", IngestUsage)

	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/usage", failingReader{})
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("read-error status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}

	recorder = serveUsage(router, http.MethodPost, "/internal/usage", `{"invalid":`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid-json status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
}

// If any item in a batch is missing a field the whole batch is rejected and the failing index is returned.
func TestIngestUsageRejectsBatchMissingFields(t *testing.T) {
	initTestDB(t)
	router := gin.New()
	router.POST("/internal/usage", IngestUsage)

	body := `[{"request_id":"r-1","user_id":"u-1","channel_id":"c-1","model":"m"},
	          {"request_id":"r-2","user_id":"u-1","channel_id":"c-1"}]`
	recorder := serveUsage(router, http.MethodPost, "/internal/usage", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
	payload := decodeUsageJSON[struct {
		Index int `json:"index"`
	}](t, recorder.Body.Bytes())
	if payload.Index != 1 {
		t.Errorf("index = %d, want 1", payload.Index)
	}
}

// A failing single write is logged and skipped; the response is still 200 with ingested 0.
func TestIngestUsageSkipsDatabaseFailures(t *testing.T) {
	initTestDB(t)
	execUsageSQL(t, `DROP TABLE usage_records`)

	router := gin.New()
	router.POST("/internal/usage", IngestUsage)
	body := `{"request_id":"r-db","user_id":"u-db","channel_id":"c-db","model":"m"}`
	recorder := serveUsage(router, http.MethodPost, "/internal/usage", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	payload := decodeUsageJSON[struct {
		Ingested   int `json:"ingested"`
		Duplicates int `json:"duplicates"`
	}](t, recorder.Body.Bytes())
	if payload.Ingested != 0 || payload.Duplicates != 0 {
		t.Errorf("response = %+v, want 0/0", payload)
	}
}

// InternalAuth falls back to ADMIN_SECRET when INTERNAL_API_TOKEN is unset and accepts the X-Internal-Token header.
func TestInternalAuthFallsBackToAdminSecret(t *testing.T) {
	cases := []struct {
		name       string
		authHeader string
		xToken     string
		want       int
	}{
		{"x-internal-token", "", "admin-secret", http.StatusOK},
		{"authorization", "Bearer admin-secret", "", http.StatusOK},
		{"wrong", "", "nope", http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INTERNAL_API_TOKEN", "")
			t.Setenv("ADMIN_SECRET", "admin-secret")

			router := gin.New()
			router.POST("/internal/usage", InternalAuth(), func(c *gin.Context) {
				c.Status(http.StatusOK)
			})
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/internal/usage", strings.NewReader("{}"))
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			if tc.xToken != "" {
				req.Header.Set("X-Internal-Token", tc.xToken)
			}
			router.ServeHTTP(recorder, req)
			if recorder.Code != tc.want {
				t.Fatalf("status = %d, want %d", recorder.Code, tc.want)
			}
		})
	}
}
