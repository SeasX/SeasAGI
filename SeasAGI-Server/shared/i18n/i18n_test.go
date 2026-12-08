package i18n

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
)

// resetI18n resets the package-level cache and points it at a temp locale directory, restoring the defaults when the test ends.
func resetI18n(t *testing.T, dir string) {
	t.Helper()
	locales = nil
	loadOnce = sync.Once{}
	localesDir = dir
	t.Cleanup(func() {
		locales = nil
		loadOnce = sync.Once{}
		localesDir = "locales"
	})
}

// writeLocale writes a locale file into a temp directory.
func writeLocale(t *testing.T, dir, lang, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, lang+".json"), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s locale failed: %v", lang, err)
	}
}

// A locale bundle matches by language, falls back to zh-CN when missing, and finally falls back to the key itself.
func TestTranslationFallbackChain(t *testing.T) {
	dir := t.TempDir()
	writeLocale(t, dir, "zh-CN", `{"hello":"你好","only_zh":"仅中文"}`)
	writeLocale(t, dir, "en", `{"hello":"Hello"}`)
	writeLocale(t, dir, "ja", `{not valid json`)
	resetI18n(t, dir)

	cases := []struct {
		lang, key, want string
	}{
		{"en", "hello", "Hello"},
		{"zh-CN", "hello", "你好"},
		{"ja", "hello", "你好"},    // An unparsable bundle becomes an empty map, falling back to zh-CN
		{"ko", "hello", "你好"},    // Missing locale file, falling back to zh-CN
		{"fr", "hello", "你好"},    // Unknown language, falling back to zh-CN
		{"en", "only_zh", "仅中文"}, // The target language lacks this key, falling back to zh-CN
		{"en", "missing", "missing"},
	}
	for _, tc := range cases {
		if got := T(tc.lang, tc.key); got != tc.want {
			t.Fatalf("T(%q, %q) = %q, want %q", tc.lang, tc.key, got, tc.want)
		}
	}
}

// T returns the key as-is when the locale directory does not exist.
func TestTranslationWithoutLocalesDir(t *testing.T) {
	resetI18n(t, filepath.Join(t.TempDir(), "no-such-dir"))
	if got := T("en", "hello"); got != "hello" {
		t.Fatalf("T = %q, want key fallback %q", got, "hello")
	}
}

// newI18nContext builds a test context with the given query and Accept-Language.
func newI18nContext(target, acceptLanguage string) *gin.Context {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, target, nil)
	if acceptLanguage != "" {
		c.Request.Header.Set("Accept-Language", acceptLanguage)
	}
	return c
}

// Request language precedence: query lang > Accept-Language > zh-CN.
func TestGetLangFromRequest(t *testing.T) {
	cases := []struct {
		target string
		accept string
		want   string
	}{
		{"/x?lang=ja", "en-US", "ja"},
		{"/x?lang=ko", "", "ko"},
		{"/x", "en-US,en;q=0.9", "en"},
		{"/x", "ja-JP", "ja"},
		{"/x", "ko-KR", "ko"},
		{"/x", "fr-FR", "zh-CN"},
		{"/x", "", "zh-CN"},
	}
	for _, tc := range cases {
		c := newI18nContext(tc.target, tc.accept)
		if got := GetLangFromRequest(c); got != tc.want {
			t.Fatalf("GetLangFromRequest(target=%q, accept=%q) = %q, want %q", tc.target, tc.accept, got, tc.want)
		}
	}
}

// TFromContext must translate using the request language.
func TestTFromContext(t *testing.T) {
	dir := t.TempDir()
	writeLocale(t, dir, "en", `{"hello":"Hello"}`)
	writeLocale(t, dir, "zh-CN", `{"hello":"你好"}`)
	resetI18n(t, dir)

	if got := TFromContext(newI18nContext("/x?lang=en", ""), "hello"); got != "Hello" {
		t.Fatalf("TFromContext(en) = %q, want Hello", got)
	}
	if got := TFromContext(newI18nContext("/x", ""), "hello"); got != "你好" {
		t.Fatalf("TFromContext(default) = %q, want 你好", got)
	}
}
