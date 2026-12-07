package gateway

import (
	"net/http"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

const (
	// HeaderProjectID / HeaderCostCenter are the request headers for local project and cost center (P0-3).
	HeaderProjectID  = "X-SeasAGI-Project"
	HeaderCostCenter = "X-SeasAGI-Cost-Center"

	maxAttributionLen = 64
)

// resolveAttribution resolves local attribution: request headers take precedence over default config.
// Used only for local statistics and display, not as a server-side security boundary.
func resolveAttribution(r *http.Request, defaults config.AttributionConfig) (string, string) {
	projectID := sanitizeAttribution(r.Header.Get(HeaderProjectID))
	if projectID == "" {
		projectID = sanitizeAttribution(defaults.DefaultProjectID)
	}
	costCenter := sanitizeAttribution(r.Header.Get(HeaderCostCenter))
	if costCenter == "" {
		costCenter = sanitizeAttribution(defaults.DefaultCostCenter)
	}
	return projectID, costCenter
}

// sanitizeAttribution trims whitespace and control characters and caps the length, to avoid log injection or overly long labels.
func sanitizeAttribution(value string) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= maxAttributionLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
