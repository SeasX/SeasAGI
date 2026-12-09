package modelcatalog

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
)

// writeCatalogFile writes data/model-catalog.yaml under a temp dir and switches the working directory there
// so findCatalogFile can locate the test directory.
func writeCatalogFile(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatalf("mkdir data dir failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data", "model-catalog.yaml"), []byte(body), 0o644); err != nil {
		t.Fatalf("write catalog file failed: %v", err)
	}
	t.Chdir(dir)
}

func newCatalogRouter() *gin.Engine {
	router := gin.New()
	router.GET("/models", ListModels)
	router.GET("/models/:name", GetModel)
	router.PUT("/admin/models/:name", UpdateModel)
	router.POST("/admin/models/sync", SyncCatalog)
	return router
}

// brokenCatalogSchema creates a model_catalog with a matching column count but wrong types, to trigger the Scan failure branch.
const brokenCatalogSchema = `CREATE TABLE model_catalog (
	model_id TEXT, display_name TEXT, description TEXT, category TEXT, family TEXT,
	provider TEXT, modality TEXT, context_window TEXT, max_output_tokens TEXT,
	input_price_micro_per_1m TEXT, output_price_micro_per_1m TEXT,
	cache_read_price_micro_per_1m TEXT, cache_write_5m_price_micro_per_1m TEXT,
	cache_write_1h_price_micro_per_1m TEXT, image_price_micro_per_1m TEXT,
	audio_price_micro_per_1m TEXT, reasoning_price_micro_per_1m TEXT,
	request_fixed_price_micro TEXT, endpoints TEXT, aliases TEXT, capabilities TEXT,
	input_modalities TEXT, output_modalities TEXT, supported_parameters TEXT, metadata TEXT,
	status TEXT, source TEXT, deprecated_at TEXT, updated_at TEXT)`

// breakCatalogTable replaces model_catalog with a type-mismatched table to simulate a Scan failure on read.
func breakCatalogTable(t *testing.T) {
	t.Helper()
	if _, err := database.DB.Exec(`DROP TABLE model_catalog`); err != nil {
		t.Fatalf("drop model_catalog failed: %v", err)
	}
	if _, err := database.DB.Exec(brokenCatalogSchema); err != nil {
		t.Fatalf("create broken model_catalog failed: %v", err)
	}
	if _, err := database.DB.Exec(`INSERT INTO model_catalog (model_id, context_window) VALUES ('broken', 'not-a-number')`); err != nil {
		t.Fatalf("insert broken row failed: %v", err)
	}
}

const syncCatalogYAML = `version: 1
models:
  - name: "sync-a"
    provider: "openai"
    pricing: {input_micro_per_1m: 1000000, output_micro_per_1m: 2000000}
    endpoints: ["chat/completions"]
    updated_at: "2026-11-18"
  - name: "sync-admin"
    provider: "openai"
    pricing: {input_micro_per_1m: 3000000, output_micro_per_1m: 4000000}
    updated_at: "2026-11-18"
`

// Load and sync the catalog from disk: regular models are written to the database, while models overridden by admin should be skipped.
func TestLoadAndSyncCatalogFromDisk(t *testing.T) {
	initTestDB(t)
	if _, err := database.DB.Exec(`INSERT INTO model_catalog (model_id, provider, input_price_micro_per_1m, output_price_micro_per_1m, source, updated_at)
		VALUES ('sync-admin', 'openai', 999, 999, 'admin', CURRENT_TIMESTAMP)`); err != nil {
		t.Fatalf("seed admin override failed: %v", err)
	}
	writeCatalogFile(t, syncCatalogYAML)

	if err := LoadAndSyncCatalog(); err != nil {
		t.Fatalf("LoadAndSyncCatalog failed: %v", err)
	}
	if micro, source := queryInputMicro(t, "sync-a"); micro != 1_000_000 || source != "seasagi-standard-catalog" {
		t.Fatalf("unexpected synced model: micro=%d source=%q", micro, source)
	}
	if micro, source := queryInputMicro(t, "sync-admin"); micro != 999 || source != "admin" {
		t.Fatalf("admin override must be preserved: micro=%d source=%q", micro, source)
	}
}

// Missing catalog file, invalid YAML, read failure, and admin query failure all should return errors.
func TestLoadAndSyncCatalogErrors(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		initTestDB(t)
		t.Chdir(t.TempDir())
		if err := LoadAndSyncCatalog(); err == nil {
			t.Fatal("expected error when catalog file is missing")
		}
	})

	t.Run("invalid yaml", func(t *testing.T) {
		initTestDB(t)
		writeCatalogFile(t, "models: 42")
		if err := LoadAndSyncCatalog(); err == nil {
			t.Fatal("expected error for invalid yaml")
		}
	})

	t.Run("read failure", func(t *testing.T) {
		initTestDB(t)
		writeCatalogFile(t, syncCatalogYAML)
		orig := readCatalogFile
		readCatalogFile = func(string) ([]byte, error) { return nil, errors.New("boom") }
		t.Cleanup(func() { readCatalogFile = orig })
		if err := LoadAndSyncCatalog(); err == nil || !strings.Contains(err.Error(), "read catalog file") {
			t.Fatalf("expected read failure, got %v", err)
		}
	})

	t.Run("admin query failure", func(t *testing.T) {
		initTestDB(t)
		writeCatalogFile(t, syncCatalogYAML)
		if err := database.DB.Close(); err != nil {
			t.Fatalf("close db failed: %v", err)
		}
		if err := LoadAndSyncCatalog(); err == nil || !strings.Contains(err.Error(), "query admin overrides") {
			t.Fatalf("expected admin query failure, got %v", err)
		}
	})
}

// When a single model write fails it is only logged and syncing continues with the remaining models.
func TestLoadAndSyncCatalogContinuesOnUpsertFailure(t *testing.T) {
	initTestDB(t)
	if _, err := database.DB.Exec(`CREATE TRIGGER reject_bad BEFORE INSERT ON model_catalog
		WHEN NEW.model_id = 'bad-model' BEGIN SELECT RAISE(ABORT, 'rejected'); END`); err != nil {
		t.Fatalf("create trigger failed: %v", err)
	}
	writeCatalogFile(t, `version: 1
models:
  - name: "good-model"
    provider: "openai"
    pricing: {input_micro_per_1m: 1000000, output_micro_per_1m: 2000000}
    updated_at: "2026-11-18"
  - name: "bad-model"
    provider: "openai"
    pricing: {input_micro_per_1m: 1000000, output_micro_per_1m: 2000000}
    updated_at: "2026-11-18"
`)

	if err := LoadAndSyncCatalog(); err != nil {
		t.Fatalf("LoadAndSyncCatalog failed: %v", err)
	}
	if micro, _ := queryInputMicro(t, "good-model"); micro != 1_000_000 {
		t.Fatalf("good model not synced: %d", micro)
	}
	var count int
	if err := database.DB.QueryRow(`SELECT COUNT(*) FROM model_catalog WHERE model_id = 'bad-model'`).Scan(&count); err != nil {
		t.Fatalf("count bad model failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("bad-model should not be persisted, got %d rows", count)
	}
}

// Admin override query: returns the set normally and an error when the database is unavailable.
func TestAdminOverriddenModels(t *testing.T) {
	t.Run("normal", func(t *testing.T) {
		initTestDB(t)
		if _, err := database.DB.Exec(`INSERT INTO model_catalog (model_id, source) VALUES ('overridden', 'admin'), ('plain', 'catalog')`); err != nil {
			t.Fatalf("seed rows failed: %v", err)
		}
		got, err := adminOverriddenModels()
		if err != nil {
			t.Fatalf("adminOverriddenModels failed: %v", err)
		}
		if !got["overridden"] || got["plain"] {
			t.Fatalf("unexpected overridden set: %v", got)
		}
	})

	t.Run("query failure", func(t *testing.T) {
		initTestDB(t)
		if err := database.DB.Close(); err != nil {
			t.Fatalf("close db failed: %v", err)
		}
		if _, err := adminOverriddenModels(); err == nil {
			t.Fatal("expected error on closed database")
		}
	})
}

// List/detail reads: return 500 when the database is unavailable or row scanning fails.
func TestListAndGetModelErrorPaths(t *testing.T) {
	t.Run("list query failure", func(t *testing.T) {
		initTestDB(t)
		router := newCatalogRouter()
		if err := database.DB.Close(); err != nil {
			t.Fatalf("close db failed: %v", err)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/models", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("list scan failure", func(t *testing.T) {
		initTestDB(t)
		breakCatalogTable(t)
		router := newCatalogRouter()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/models", nil))
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "failed to scan model") {
			t.Fatalf("expected scan failure, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("get empty name", func(t *testing.T) {
		initTestDB(t)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/models/", nil)
		GetModel(c)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("get not found", func(t *testing.T) {
		initTestDB(t)
		router := newCatalogRouter()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/models/unknown", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("get scan failure", func(t *testing.T) {
		initTestDB(t)
		breakCatalogTable(t)
		router := newCatalogRouter()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/models/broken", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}

// Admin update: invalid JSON, unavailable database, and failing read-back after update each take a different branch.
func TestUpdateModelExtraPaths(t *testing.T) {
	t.Run("invalid json", func(t *testing.T) {
		initTestDB(t)
		router := newCatalogRouter()
		req := httptest.NewRequest(http.MethodPut, "/admin/models/gpt-4o", strings.NewReader("{"))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid request body") {
			t.Fatalf("expected invalid body 400, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("exec failure", func(t *testing.T) {
		initTestDB(t)
		router := newCatalogRouter()
		if err := database.DB.Close(); err != nil {
			t.Fatalf("close db failed: %v", err)
		}
		req := httptest.NewRequest(http.MethodPut, "/admin/models/gpt-4o", strings.NewReader(`{"input_micro_per_1m": 1}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("rescan failure falls back to ok", func(t *testing.T) {
		initTestDB(t)
		breakCatalogTable(t)
		router := newCatalogRouter()
		req := httptest.NewRequest(http.MethodPut, "/admin/models/broken", strings.NewReader(`{"output_micro_per_1m": 20}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"status":"ok"`) {
			t.Fatalf("expected fallback status ok body, got %s", rec.Body.String())
		}
	})
}

// upsertModel should propagate the error when the database is unavailable.
func TestUpsertModelExecError(t *testing.T) {
	initTestDB(t)
	if err := database.DB.Close(); err != nil {
		t.Fatalf("close db failed: %v", err)
	}
	if err := upsertModel(sampleEntry("gpt-4o", 1)); err == nil {
		t.Fatal("expected upsert error on closed database")
	}
}

// Admin sync endpoint: 200 on success, 500 on failure.
func TestSyncCatalogHandler(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		initTestDB(t)
		writeCatalogFile(t, syncCatalogYAML)
		router := newCatalogRouter()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/models/sync", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("failure", func(t *testing.T) {
		initTestDB(t)
		t.Chdir(t.TempDir())
		router := newCatalogRouter()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/models/sync", nil))
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "sync failed") {
			t.Fatalf("expected sync failure 500, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}
