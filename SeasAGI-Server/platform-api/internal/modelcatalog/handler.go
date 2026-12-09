package modelcatalog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/logging"
)

const modelSelectColumns = `model_id, display_name, description, category, family, provider, modality, context_window, max_output_tokens, input_price_micro_per_1m, output_price_micro_per_1m, cache_read_price_micro_per_1m, cache_write_5m_price_micro_per_1m, cache_write_1h_price_micro_per_1m, image_price_micro_per_1m, audio_price_micro_per_1m, reasoning_price_micro_per_1m, request_fixed_price_micro, endpoints, aliases, capabilities, input_modalities, output_modalities, supported_parameters, metadata, status, source, deprecated_at, updated_at`

const upsertSQL = `INSERT INTO model_catalog (
	model_id, display_name, description, category, family, provider, modality,
	context_window, max_output_tokens,
	input_price_micro_per_1m, output_price_micro_per_1m,
	cache_read_price_micro_per_1m, cache_write_5m_price_micro_per_1m, cache_write_1h_price_micro_per_1m,
	image_price_micro_per_1m, audio_price_micro_per_1m, reasoning_price_micro_per_1m, request_fixed_price_micro,
	endpoints, aliases,
	capabilities, input_modalities, output_modalities, supported_parameters, metadata,
	status, source, deprecated_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?, CURRENT_TIMESTAMP)
ON CONFLICT(model_id) DO UPDATE SET
	display_name = excluded.display_name,
	description = excluded.description,
	category = excluded.category,
	family = excluded.family,
	provider = excluded.provider,
	modality = excluded.modality,
	context_window = excluded.context_window,
	max_output_tokens = excluded.max_output_tokens,
	input_price_micro_per_1m = excluded.input_price_micro_per_1m,
	output_price_micro_per_1m = excluded.output_price_micro_per_1m,
	cache_read_price_micro_per_1m = excluded.cache_read_price_micro_per_1m,
	cache_write_5m_price_micro_per_1m = excluded.cache_write_5m_price_micro_per_1m,
	cache_write_1h_price_micro_per_1m = excluded.cache_write_1h_price_micro_per_1m,
	image_price_micro_per_1m = excluded.image_price_micro_per_1m,
	audio_price_micro_per_1m = excluded.audio_price_micro_per_1m,
	reasoning_price_micro_per_1m = excluded.reasoning_price_micro_per_1m,
	request_fixed_price_micro = excluded.request_fixed_price_micro,
	endpoints = excluded.endpoints,
	aliases = excluded.aliases,
	capabilities = excluded.capabilities,
	input_modalities = excluded.input_modalities,
	output_modalities = excluded.output_modalities,
	supported_parameters = excluded.supported_parameters,
	metadata = excluded.metadata,
	source = excluded.source,
	deprecated_at = excluded.deprecated_at,
	updated_at = CURRENT_TIMESTAMP
WHERE model_catalog.source != 'admin'`

type modelRow struct {
	ModelID   string
	Display   string
	Desc      string
	Category  string
	Family    string
	Provider  string
	Modality  string
	Context   int
	MaxOutput int

	InputMicro        int64
	OutputMicro       int64
	CacheReadMicro    int64
	CacheWrite5mMicro int64
	CacheWrite1hMicro int64
	ImageMicro        int64
	AudioMicro        int64
	ReasoningMicro    int64
	RequestFixed      int64

	Endpoints           string
	Aliases             string
	Capabilities        string
	InputModalities     string
	OutputModalities    string
	SupportedParameters string
	Metadata            string

	Status       string
	Source       string
	DeprecatedAt string
	UpdatedAt    string
}

type scanner interface {
	Scan(dest ...interface{}) error
}

func scanModel(s scanner) (modelRow, error) {
	var r modelRow
	err := s.Scan(
		&r.ModelID, &r.Display, &r.Desc, &r.Category, &r.Family, &r.Provider, &r.Modality,
		&r.Context, &r.MaxOutput,
		&r.InputMicro, &r.OutputMicro,
		&r.CacheReadMicro, &r.CacheWrite5mMicro, &r.CacheWrite1hMicro,
		&r.ImageMicro, &r.AudioMicro, &r.ReasoningMicro, &r.RequestFixed,
		&r.Endpoints, &r.Aliases,
		&r.Capabilities, &r.InputModalities, &r.OutputModalities, &r.SupportedParameters, &r.Metadata,
		&r.Status, &r.Source, &r.DeprecatedAt, &r.UpdatedAt,
	)
	return r, err
}

func (r modelRow) pricing() Pricing {
	return Pricing{
		InputMicroPer1M:        r.InputMicro,
		OutputMicroPer1M:       r.OutputMicro,
		CacheReadMicroPer1M:    r.CacheReadMicro,
		CacheWrite5mMicroPer1M: r.CacheWrite5mMicro,
		CacheWrite1hMicroPer1M: r.CacheWrite1hMicro,
		ImageMicroPer1M:        r.ImageMicro,
		AudioMicroPer1M:        r.AudioMicro,
		ReasoningMicroPer1M:    r.ReasoningMicro,
		RequestFixedMicro:      r.RequestFixed,
	}
}

func (r modelRow) toResponse() gin.H {
	var capabilities, inputModalities, outputModalities, supportedParameters, endpoints, aliases []string
	_ = json.Unmarshal([]byte(r.Capabilities), &capabilities)
	_ = json.Unmarshal([]byte(r.InputModalities), &inputModalities)
	_ = json.Unmarshal([]byte(r.OutputModalities), &outputModalities)
	_ = json.Unmarshal([]byte(r.SupportedParameters), &supportedParameters)
	_ = json.Unmarshal([]byte(r.Endpoints), &endpoints)
	_ = json.Unmarshal([]byte(r.Aliases), &aliases)
	var metadata map[string]string
	_ = json.Unmarshal([]byte(r.Metadata), &metadata)
	p := r.pricing()
	return gin.H{
		"id":                      r.ModelID,
		"name":                    r.ModelID,
		"display_name":            r.Display,
		"description":             r.Desc,
		"category":                r.Category,
		"family":                  r.Family,
		"provider":                r.Provider,
		"modality":                r.Modality,
		"context_window":          r.Context,
		"max_output_tokens":       r.MaxOutput,
		"pricing":                 p,
		"input_micro_per_1m":      p.InputMicroPer1M,
		"output_micro_per_1m":     p.OutputMicroPer1M,
		"input_price_usd_per_1m":  USDPer1M(p.InputMicroPer1M),
		"output_price_usd_per_1m": USDPer1M(p.OutputMicroPer1M),
		"endpoints":               endpoints,
		"aliases":                 aliases,
		"capabilities":            capabilities,
		"input_modalities":        inputModalities,
		"output_modalities":       outputModalities,
		"supported_parameters":    supportedParameters,
		"metadata":                metadata,
		"status":                  r.Status,
		"source":                  r.Source,
		"deprecated_at":           r.DeprecatedAt,
		"updated_at":              r.UpdatedAt,
	}
}

// readCatalogFile reads the catalog file from disk. It is a package-level
// variable only so tests can simulate read failures; production behavior is
// unchanged.
var readCatalogFile = os.ReadFile

// findCatalogFile searches for data/model-catalog.yaml in the current working
// directory and a few parent directories.
func findCatalogFile() (string, error) {
	var candidates []string
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, "data", "model-catalog.yaml"))
		dir := cwd
		for i := 0; i < 6; i++ {
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
			candidates = append(candidates, filepath.Join(dir, "data", "model-catalog.yaml"))
		}
	}
	candidates = append(candidates, filepath.Join("data", "model-catalog.yaml"))
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("data/model-catalog.yaml not found in candidate paths")
}

// adminOverriddenModels returns all models whose price/availability has been overridden in the admin console; they are skipped during sync,
// ensuring "DB values take precedence over YAML".
func adminOverriddenModels() (map[string]bool, error) {
	rows, err := database.DB.Query(`SELECT model_id FROM model_catalog WHERE source = 'admin'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	overridden := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		overridden[id] = true
	}
	return overridden, rows.Err()
}

func upsertModel(m ModelEntry) error {
	capabilitiesJSON, err := json.Marshal(m.Capabilities)
	if err != nil {
		return fmt.Errorf("marshal capabilities: %w", err)
	}
	inputModalitiesJSON, err := json.Marshal(m.InputModalities)
	if err != nil {
		return fmt.Errorf("marshal input_modalities: %w", err)
	}
	outputModalitiesJSON, err := json.Marshal(m.OutputModalities)
	if err != nil {
		return fmt.Errorf("marshal output_modalities: %w", err)
	}
	supportedParametersJSON, err := json.Marshal(m.SupportedParameters)
	if err != nil {
		return fmt.Errorf("marshal supported_parameters: %w", err)
	}
	endpointsJSON, err := json.Marshal(m.Endpoints)
	if err != nil {
		return fmt.Errorf("marshal endpoints: %w", err)
	}
	aliasesJSON, err := json.Marshal(m.Aliases)
	if err != nil {
		return fmt.Errorf("marshal aliases: %w", err)
	}
	metadataJSON, err := json.Marshal(m.Metadata)
	if err != nil {
		return fmt.Errorf("marshal metadata: %w", err)
	}
	_, err = database.DB.Exec(upsertSQL,
		m.Name, m.DisplayName, m.Description, m.Category, m.Family, m.Provider, m.Modality,
		m.ContextWindow, m.MaxOutputTokens,
		m.Pricing.InputMicroPer1M, m.Pricing.OutputMicroPer1M,
		m.Pricing.CacheReadMicroPer1M, m.Pricing.CacheWrite5mMicroPer1M, m.Pricing.CacheWrite1hMicroPer1M,
		m.Pricing.ImageMicroPer1M, m.Pricing.AudioMicroPer1M, m.Pricing.ReasoningMicroPer1M, m.Pricing.RequestFixedMicro,
		string(endpointsJSON), string(aliasesJSON),
		string(capabilitiesJSON), string(inputModalitiesJSON), string(outputModalitiesJSON),
		string(supportedParametersJSON), string(metadataJSON),
		m.Source, m.DeprecatedAt,
	)
	return err
}

// LoadAndSyncCatalog locates, parses and upserts the model catalog into the database.
// A validation failure returns an error directly (startup failure), avoiding continuing to serve with wrong prices or duplicate models.
func LoadAndSyncCatalog() error {
	path, err := findCatalogFile()
	if err != nil {
		return err
	}
	data, err := readCatalogFile(path)
	if err != nil {
		return fmt.Errorf("read catalog file: %w", err)
	}
	catalog, err := ParseCatalog(data)
	if err != nil {
		return err
	}
	overridden, err := adminOverriddenModels()
	if err != nil {
		return fmt.Errorf("query admin overrides: %w", err)
	}
	synced, skipped := 0, 0
	for _, m := range catalog.Models {
		if overridden[m.Name] {
			skipped++
			continue
		}
		if err := upsertModel(m); err != nil {
			logging.Errorf("modelcatalog: failed to upsert model %s: %v", m.Name, err)
			continue
		}
		synced++
	}
	logging.Infof("modelcatalog: synced %d/%d models from %s (admin overrides skipped: %d)",
		synced, len(catalog.Models), path, skipped)
	return nil
}

// ListModels returns all models stored in the catalog.
func ListModels(c *gin.Context) {
	query := `SELECT ` + modelSelectColumns + ` FROM model_catalog ORDER BY model_id`
	rows, err := database.DB.Query(query)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query models"})
		return
	}
	defer rows.Close()
	models := make([]gin.H, 0)
	for rows.Next() {
		r, err := scanModel(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to scan model"})
			return
		}
		models = append(models, r.toResponse())
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read models"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"object": "list", "data": models})
}

// GetModel returns a single model by name.
func GetModel(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "model name is required"})
		return
	}
	query := `SELECT ` + modelSelectColumns + ` FROM model_catalog WHERE model_id = ?`
	r, err := scanModel(database.DB.QueryRow(query, name))
	if err != nil {
		if err == sql.ErrNoRows {
			c.JSON(http.StatusNotFound, gin.H{"error": "model not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to query model"})
		return
	}
	c.JSON(http.StatusOK, r.toResponse())
}

// SyncCatalog (admin) reloads and syncs the model catalog from disk.
func SyncCatalog(c *gin.Context) {
	if err := LoadAndSyncCatalog(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("sync failed: %v", err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"object": "sync", "status": "ok"})
}

// UpdateModelRequest is the admin price/availability update request. Pointer fields distinguish "not provided" from "set to 0".
type UpdateModelRequest struct {
	InputMicroPer1M  *int64 `json:"input_micro_per_1m"`
	OutputMicroPer1M *int64 `json:"output_micro_per_1m"`
	Status           string `json:"status"`
}

// UpdateModel (admin) modifies a single model's micro-unit prices and availability status; the change is marked
// with source='admin', so subsequent YAML syncs will not overwrite it.
func UpdateModel(c *gin.Context) {
	name := c.Param("name")
	var req UpdateModelRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	if req.InputMicroPer1M != nil && *req.InputMicroPer1M < 0 ||
		req.OutputMicroPer1M != nil && *req.OutputMicroPer1M < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "price must not be negative"})
		return
	}
	if req.Status != "" && req.Status != "active" && req.Status != "deprecated" && req.Status != "disabled" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "status must be active, deprecated or disabled"})
		return
	}

	sets := make([]string, 0, 4)
	args := make([]any, 0, 5)
	if req.InputMicroPer1M != nil {
		sets = append(sets, "input_price_micro_per_1m = ?")
		args = append(args, *req.InputMicroPer1M)
	}
	if req.OutputMicroPer1M != nil {
		sets = append(sets, "output_price_micro_per_1m = ?")
		args = append(args, *req.OutputMicroPer1M)
	}
	if req.Status != "" {
		sets = append(sets, "status = ?")
		args = append(args, req.Status)
	}
	if len(sets) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "no fields to update"})
		return
	}
	sets = append(sets, "source = 'admin'", "updated_at = CURRENT_TIMESTAMP")
	args = append(args, name)

	res, err := database.DB.Exec(`UPDATE model_catalog SET `+strings.Join(sets, ", ")+` WHERE model_id = ?`, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update model"})
		return
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "model not found"})
		return
	}

	logging.Infof("modelcatalog: admin updated model %s (status=%q input_micro=%v output_micro=%v) at %s",
		name, req.Status, req.InputMicroPer1M, req.OutputMicroPer1M, time.Now().UTC().Format(time.RFC3339))

	query := `SELECT ` + modelSelectColumns + ` FROM model_catalog WHERE model_id = ?`
	r, err := scanModel(database.DB.QueryRow(query, name))
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"object": "model", "status": "ok"})
		return
	}
	c.JSON(http.StatusOK, r.toResponse())
}
