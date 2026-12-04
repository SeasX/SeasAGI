package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

func TestResolveAttributionHeaderWins(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	r.Header.Set(HeaderProjectID, "  proj-a  ")
	r.Header.Set(HeaderCostCenter, "cc-1")

	project, costCenter := resolveAttribution(r, config.AttributionConfig{
		DefaultProjectID:  "default-proj",
		DefaultCostCenter: "default-cc",
	})
	if project != "proj-a" || costCenter != "cc-1" {
		t.Fatalf("header must win: project=%q costCenter=%q", project, costCenter)
	}
}

func TestResolveAttributionDefaults(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	project, costCenter := resolveAttribution(r, config.AttributionConfig{
		DefaultProjectID:  "default-proj",
		DefaultCostCenter: "default-cc",
	})
	if project != "default-proj" || costCenter != "default-cc" {
		t.Fatalf("defaults not applied: project=%q costCenter=%q", project, costCenter)
	}
}

func TestSanitizeAttribution(t *testing.T) {
	if got := sanitizeAttribution("  a\x00b\x1fc  "); got != "abc" {
		t.Fatalf("control chars must be removed, got %q", got)
	}
	long := strings.Repeat("x", maxAttributionLen+20)
	if got := sanitizeAttribution(long); len(got) > maxAttributionLen {
		t.Fatalf("attribution must be capped at %d, got %d", maxAttributionLen, len(got))
	}
	if got := sanitizeAttribution("   "); got != "" {
		t.Fatalf("blank attribution must be empty, got %q", got)
	}
}
