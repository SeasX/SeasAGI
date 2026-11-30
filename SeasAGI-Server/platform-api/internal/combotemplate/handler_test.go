package combotemplate

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Server/platform-api/internal/database"
	"github.com/gin-gonic/gin"
)

// zhCNLocale 提供测试所需的自定义语言包：
// Tags 值使用带引号的模型列表，便于验证 splitTags 的 JSON 解析分支。
const zhCNLocale = `{
  "combotemplate.defaultFallback": "官方推荐：优先主力模型。",
  "combotemplate.defaultFallbackTags": "\"官方推荐\",\"稳定\"",
  "combotemplate.defaultCostEffective": "官方推荐：优先经济模型。",
  "combotemplate.defaultCostEffectiveTags": "\"官方推荐\",\"低成本\"",
  "combotemplate.defaultPolling": "官方推荐：单模型轮询。",
  "combotemplate.defaultPollingTags": "\"官方推荐\",\"并发\""
}`

// TestMain 在临时目录中准备 locales/zh-CN.json 并切换工作目录，
// 让 i18n.T 在本包内确定性地加载测试语言包，而不是依赖开发机上的 locale 文件。
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "combotemplate-locales")
	if err != nil {
		os.Exit(m.Run())
	}
	localesDir := filepath.Join(dir, "locales")
	wd, wdErr := os.Getwd()
	if err := os.MkdirAll(localesDir, 0o755); err != nil || wdErr != nil {
		_ = os.RemoveAll(dir)
		os.Exit(m.Run())
	}
	if err := os.WriteFile(filepath.Join(localesDir, "zh-CN.json"), []byte(zhCNLocale), 0o644); err != nil {
		_ = os.RemoveAll(dir)
		os.Exit(m.Run())
	}
	if err := os.Chdir(dir); err != nil {
		_ = os.RemoveAll(dir)
		os.Exit(m.Run())
	}
	code := m.Run()
	_ = os.Chdir(wd)
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func initTemplateDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := database.Init(filepath.Join(t.TempDir(), "combotemplate.db")); err != nil {
		t.Fatalf("database init failed: %v", err)
	}
	t.Cleanup(database.Close)
}

func callTemplate(handler gin.HandlerFunc, method, target, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	c.Request = httptest.NewRequest(method, target, reader)
	if reader != nil {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	handler(c)
	return w
}

func mustExecTemplate(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := database.DB.Exec(query, args...); err != nil {
		t.Fatalf("exec failed: %v (query=%s)", err, query)
	}
}

func insertPlatformCombo(t *testing.T, comboID, logicalName, description, tags, stepsJSON, status string) {
	t.Helper()
	mustExecTemplate(t,
		`INSERT INTO model_combos (combo_id, scope, logical_name, display_name, description, tags, strategy,
			sticky_uses, steps_json, status, source)
		 VALUES (?, 'platform', ?, ?, ?, ?, 'fallback', 2, ?, ?, 'official')`,
		comboID, logicalName, logicalName, description, tags, stepsJSON, status,
	)
}

func decodeTemplates(t *testing.T, w *httptest.ResponseRecorder) (string, []OfficialTemplate) {
	t.Helper()
	var resp struct {
		Object string             `json:"object"`
		Data   []OfficialTemplate `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response failed: %v (body=%s)", err, w.Body.String())
	}
	return resp.Object, resp.Data
}

// 当 model_combos 中存在平台级模板时，应优先返回数据库数据。
func TestListOfficialTemplatesFromDB(t *testing.T) {
	initTemplateDB(t)
	insertPlatformCombo(t, "c1", "official-a", "desc a", `["官方推荐","稳定"]`, `[{"model":"m1"},{"model":"m2"}]`, "active")
	insertPlatformCombo(t, "c2", "official-b", "desc b", "not-json", `[{"model":"m3"},{"model":""}]`, "active")
	insertPlatformCombo(t, "c3", "official-draft", "desc c", `[]`, `[{"model":"m4"}]`, "draft")
	mustExecTemplate(t, `INSERT INTO model_combos (combo_id, scope, logical_name, display_name, description, tags,
		strategy, sticky_uses, steps_json, status, source)
		VALUES ('t1', 'tenant', 'tenant-combo', 'Tenant', '', '[]', 'fallback', 1, '[]', 'active', 'tenant')`)

	w := callTemplate(ListOfficialTemplates, http.MethodGet, "/combos/templates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	object, data := decodeTemplates(t, w)
	if object != "list" || len(data) != 2 {
		t.Fatalf("unexpected response: object=%q len=%d", object, len(data))
	}
	if data[0].Name != "official-a" || data[0].Source != "platform" || data[0].StickyUses != 2 {
		t.Fatalf("unexpected first template: %+v", data[0])
	}
	if len(data[0].Tags) != 2 || data[0].Tags[1] != "稳定" {
		t.Fatalf("tags not parsed: %+v", data[0].Tags)
	}
	if len(data[0].Models) != 2 || data[0].Models[1] != "m2" {
		t.Fatalf("models not derived from steps: %+v", data[0].Models)
	}
	// 非法 tags 退化为 nil；空 model 的步骤不进入 models。
	if data[1].Tags != nil || len(data[1].Models) != 1 || data[1].Models[0] != "m3" {
		t.Fatalf("unexpected second template: %+v", data[1])
	}
}

// 没有平台级模板时回退到内置模板，并使用默认模型与语言包文案。
func TestListOfficialTemplatesFallback(t *testing.T) {
	initTemplateDB(t)

	w := callTemplate(ListOfficialTemplates, http.MethodGet, "/combos/templates?lang=zh-CN", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	object, data := decodeTemplates(t, w)
	if object != "list" || len(data) != 3 {
		t.Fatalf("unexpected response: object=%q len=%d", object, len(data))
	}
	names := []string{"official-balanced-fallback", "official-efficient-first", "official-burst-round-robin"}
	strategies := []string{"fallback", "fallback", "round_robin"}
	sticky := []int{1, 1, 3}
	for i, template := range data {
		if template.Name != names[i] || template.Strategy != strategies[i] || template.StickyUses != sticky[i] {
			t.Fatalf("template[%d] = %+v", i, template)
		}
		if template.Source != "fallback_dynamic" {
			t.Fatalf("template[%d] source = %q", i, template.Source)
		}
		if len(template.Models) == 0 || template.Models[0] != "gpt-4o-mini" {
			t.Fatalf("template[%d] models = %+v", i, template.Models)
		}
	}
	if data[0].Description != "官方推荐：优先主力模型。" {
		t.Fatalf("description not localized: %q", data[0].Description)
	}
	if len(data[0].Tags) != 2 || data[0].Tags[0] != "官方推荐" {
		t.Fatalf("tags not parsed from locale: %+v", data[0].Tags)
	}
}

// 数据库不可用时应回退到内置模板，而不是返回错误。
func TestListOfficialTemplatesDatabaseError(t *testing.T) {
	initTemplateDB(t)
	_ = database.DB.Close()

	w := callTemplate(ListOfficialTemplates, http.MethodGet, "/combos/templates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	_, data := decodeTemplates(t, w)
	if len(data) != 3 || data[0].Name != "official-balanced-fallback" {
		t.Fatalf("expected built-in templates on db error, got %+v", data)
	}
}

func TestQueryPlatformCombosSkipsInvalidRows(t *testing.T) {
	initTemplateDB(t)
	insertPlatformCombo(t, "bad-steps", "bad-steps", "", `[]`, "not-json", "active")
	insertPlatformCombo(t, "good", "good", "", `["tag"]`, `[{"model":"m1"}]`, "active")

	templates, err := queryPlatformCombos()
	if err != nil {
		t.Fatalf("queryPlatformCombos failed: %v", err)
	}
	if len(templates) != 1 || templates[0].Name != "good" {
		t.Fatalf("unexpected templates: %+v", templates)
	}
}

func TestQueryPlatformCombosEmpty(t *testing.T) {
	initTemplateDB(t)
	templates, err := queryPlatformCombos()
	if err != nil {
		t.Fatalf("queryPlatformCombos failed: %v", err)
	}
	if templates != nil {
		t.Fatalf("expected nil templates, got %+v", templates)
	}
}

func TestBuildOfficialTemplatesModelSelection(t *testing.T) {
	// 无可用模型时使用默认模型，且去重与跳过空字符串。
	templates := buildOfficialTemplates([]string{"", "a", "a", "b"}, "zh-CN")
	if len(templates) != 3 {
		t.Fatalf("expected 3 templates, got %d", len(templates))
	}
	if templates[0].Steps[0].Model != "a" || templates[0].Steps[1].Model != "b" {
		t.Fatalf("unexpected fallback steps: %+v", templates[0].Steps)
	}
	if templates[1].Steps[0].Model != "b" || templates[1].Steps[1].Model != "a" {
		t.Fatalf("unexpected efficient-first steps: %+v", templates[1].Steps)
	}
	if len(templates[2].Steps) != 1 || templates[2].Steps[0].Model != "a" {
		t.Fatalf("unexpected polling steps: %+v", templates[2].Steps)
	}

	// 空模型列表回退到默认模型。
	defaultTemplates := buildOfficialTemplates(nil, "en")
	if defaultTemplates[0].Steps[0].Model != "gpt-4o-mini" {
		t.Fatalf("default model = %q, want gpt-4o-mini", defaultTemplates[0].Steps[0].Model)
	}
	// 英文语言包缺失时回退到 zh-CN。
	if defaultTemplates[0].Description != "官方推荐：优先主力模型。" {
		t.Fatalf("description fallback = %q", defaultTemplates[0].Description)
	}
}

func TestDedupeModels(t *testing.T) {
	got := dedupeModels([]string{"a", "", "a", "b"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("dedupeModels = %+v", got)
	}
	if got := dedupeModels(nil); len(got) != 0 {
		t.Fatalf("dedupeModels(nil) = %+v", got)
	}
}

func TestSplitTagsFallbackToGeneral(t *testing.T) {
	for _, key := range []string{"combotemplate.missing", ""} {
		tags := splitTags("zh-CN", key)
		if len(tags) != 1 || tags[0] != "General" {
			t.Fatalf("splitTags(%q) = %+v, want [General]", key, tags)
		}
	}
}
