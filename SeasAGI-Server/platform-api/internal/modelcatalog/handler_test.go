package modelcatalog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

func initTestDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := database.Init(filepath.Join(t.TempDir(), "test.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

func sampleEntry(name string, inputMicro int64) ModelEntry {
	return ModelEntry{
		Name:         name,
		Provider:     "openai",
		Modality:     "chat",
		Pricing:      Pricing{InputMicroPer1M: inputMicro, OutputMicroPer1M: 10_000_000},
		Endpoints:    []string{"chat/completions"},
		Source:       "seasagi-standard-catalog",
		UpdatedAt:    "2026-11-18",
		Metadata:     map[string]string{},
		Capabilities: []string{"chat"},
	}
}

func queryInputMicro(t *testing.T, name string) (int64, string) {
	t.Helper()
	var micro int64
	var source string
	if err := database.DB.QueryRow(`SELECT input_price_micro_per_1m, source FROM model_catalog WHERE model_id = ?`, name).
		Scan(&micro, &source); err != nil {
		t.Fatalf("query model %s failed: %v", name, err)
	}
	return micro, source
}

func TestUpsertModelPersistsMicroPriceAndEndpoints(t *testing.T) {
	initTestDB(t)
	if err := upsertModel(sampleEntry("gpt-4o", 2_500_000)); err != nil {
		t.Fatalf("upsertModel failed: %v", err)
	}
	micro, source := queryInputMicro(t, "gpt-4o")
	if micro != 2_500_000 {
		t.Fatalf("expected micro price 2500000, got %d", micro)
	}
	if source != "seasagi-standard-catalog" {
		t.Fatalf("expected catalog source, got %q", source)
	}
	var endpoints string
	if err := database.DB.QueryRow(`SELECT endpoints FROM model_catalog WHERE model_id = ?`, "gpt-4o").Scan(&endpoints); err != nil {
		t.Fatalf("query endpoints failed: %v", err)
	}
	if endpoints != `["chat/completions"]` {
		t.Fatalf("unexpected endpoints json: %s", endpoints)
	}
}

// After an admin price change (source=admin), a subsequent YAML sync must not overwrite the admin value.
func TestUpsertModelPreservesAdminOverride(t *testing.T) {
	initTestDB(t)
	if err := upsertModel(sampleEntry("gpt-4o", 2_500_000)); err != nil {
		t.Fatalf("upsertModel failed: %v", err)
	}
	if _, err := database.DB.Exec(`UPDATE model_catalog SET input_price_micro_per_1m = 999999, source = 'admin' WHERE model_id = 'gpt-4o'`); err != nil {
		t.Fatalf("admin update failed: %v", err)
	}
	if err := upsertModel(sampleEntry("gpt-4o", 1)); err != nil {
		t.Fatalf("second upsertModel failed: %v", err)
	}
	micro, source := queryInputMicro(t, "gpt-4o")
	if micro != 999999 {
		t.Fatalf("expected admin price to be preserved, got %d", micro)
	}
	if source != "admin" {
		t.Fatalf("expected admin source to be preserved, got %q", source)
	}
}

func TestListAndGetModelHandlers(t *testing.T) {
	initTestDB(t)
	if err := upsertModel(sampleEntry("gpt-4o", 2_500_000)); err != nil {
		t.Fatalf("upsertModel failed: %v", err)
	}
	router := gin.New()
	router.GET("/models", ListModels)
	router.GET("/models/:name", GetModel)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list failed: %v", err)
	}
	if len(list.Data) != 1 {
		t.Fatalf("expected 1 model, got %d", len(list.Data))
	}
	if got, _ := list.Data[0]["input_micro_per_1m"].(float64); int64(got) != 2_500_000 {
		t.Fatalf("unexpected input micro in list: %v", list.Data[0]["input_micro_per_1m"])
	}
	if got, _ := list.Data[0]["input_price_usd_per_1m"].(float64); got != 2.5 {
		t.Fatalf("unexpected legacy usd price: %v", list.Data[0]["input_price_usd_per_1m"])
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/models/gpt-4o", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateModelHandler(t *testing.T) {
	initTestDB(t)
	if err := upsertModel(sampleEntry("gpt-4o", 2_500_000)); err != nil {
		t.Fatalf("upsertModel failed: %v", err)
	}

	router := gin.New()
	router.PUT("/admin/models/:name", UpdateModel)

	body := `{"input_micro_per_1m": 1234567, "status": "deprecated"}`
	req := httptest.NewRequest(http.MethodPut, "/admin/models/gpt-4o", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
	if payload["status"] != "deprecated" {
		t.Fatalf("expected deprecated status, got %v", payload["status"])
	}
	micro, source := queryInputMicro(t, "gpt-4o")
	if micro != 1234567 || source != "admin" {
		t.Fatalf("unexpected persisted override: micro=%d source=%q", micro, source)
	}
}

func TestUpdateModelHandlerRejectsInvalid(t *testing.T) {
	initTestDB(t)
	if err := upsertModel(sampleEntry("gpt-4o", 2_500_000)); err != nil {
		t.Fatalf("upsertModel failed: %v", err)
	}
	router := gin.New()
	router.PUT("/admin/models/:name", UpdateModel)

	cases := []struct {
		name string
		body string
		code int
	}{
		{"negative price", `{"input_micro_per_1m": -1}`, http.StatusBadRequest},
		{"invalid status", `{"status": "archived"}`, http.StatusBadRequest},
		{"empty update", `{}`, http.StatusBadRequest},
		{"missing model", `{"input_micro_per_1m": 1}`, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := "/admin/models/gpt-4o"
			if tc.name == "missing model" {
				target = "/admin/models/unknown"
			}
			req := httptest.NewRequest(http.MethodPut, target, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != tc.code {
				t.Fatalf("expected %d, got %d: %s", tc.code, rec.Code, rec.Body.String())
			}
		})
	}
}
