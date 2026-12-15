package policyguard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestEvaluateSensitiveWarnByDefault(t *testing.T) {
	body := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"use this key sk-abcdefgh12345678 please"}]}`)
	findings := Evaluate(body, DefaultConfig())
	if len(findings) != 1 || findings[0].Rule != "sensitive_content" {
		t.Fatalf("findings = %+v, want one sensitive_content", findings)
	}
	if findings[0].Tier != TierWarn {
		t.Fatalf("tier = %q, want warn by default", findings[0].Tier)
	}
	if strings.Contains(findings[0].Detail, "sk-abcdefgh") {
		t.Fatal("finding detail must never contain the secret itself")
	}
}

func TestEvaluateSensitiveBlocksOnlyWhenExplicit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.BlockSensitive = true
	body := []byte(`{"messages":[{"role":"user","content":"-----BEGIN RSA PRIVATE KEY-----"}]}`)
	findings := Evaluate(body, cfg)
	if len(findings) != 1 || findings[0].Tier != TierBlock {
		t.Fatalf("findings = %+v, want one block-tier finding", findings)
	}
}

func TestEvaluateLargeAndMaxTokens(t *testing.T) {
	cfg := DefaultConfig()
	cfg.WarnBodyBytes = 10
	cfg.WarnMaxTokens = 100
	body := []byte(`{"model":"m","max_tokens":4000,"messages":[]}`)
	rules := map[string]bool{}
	for _, f := range Evaluate(body, cfg) {
		rules[f.Rule] = true
		if f.Tier != TierWarn {
			t.Fatalf("rule %s tier = %q, cost-proxy findings are always warn", f.Rule, f.Tier)
		}
	}
	if !rules["large_request"] || !rules["large_max_tokens"] {
		t.Fatalf("rules = %v, want large_request and large_max_tokens", rules)
	}
}

func TestEvaluateOffAndClean(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = "off"
	if got := Evaluate([]byte(`sk-abcdefgh12345678`), cfg); len(got) != 0 {
		t.Fatalf("off mode findings = %v, want none", got)
	}
	if got := Evaluate([]byte(`{"messages":[{"role":"user","content":"hello"}]}`), DefaultConfig()); len(got) != 0 {
		t.Fatalf("clean request findings = %v, want none", got)
	}
}

func TestMiddlewareWarnPassesAndBlockRejects(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secretBody := `{"messages":[{"role":"user","content":"sk-abcdefgh12345678"}]}`

	// Warn mode: request passes, header names the rule, body survives intact.
	r := gin.New()
	r.Use(Middleware(DefaultConfig()))
	r.POST("/v1/chat/completions", func(c *gin.Context) {
		b, _ := io.ReadAll(c.Request.Body)
		if string(b) != secretBody {
			t.Errorf("handler body = %q, middleware must restore the body", string(b))
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(secretBody))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("warn mode status = %d, want 200", w.Code)
	}
	if got := w.Header().Get("X-SeasAGI-Policy-Warnings"); got != "sensitive_content" {
		t.Fatalf("warnings header = %q, want sensitive_content", got)
	}

	// Block mode (explicit hard rule): 400, handler never runs.
	cfg := DefaultConfig()
	cfg.BlockSensitive = true
	r2 := gin.New()
	r2.Use(Middleware(cfg))
	r2.POST("/v1/chat/completions", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(secretBody))
	r2.ServeHTTP(w2, req2)
	if w2.Code != http.StatusBadRequest {
		t.Fatalf("block mode status = %d, want 400", w2.Code)
	}
}
