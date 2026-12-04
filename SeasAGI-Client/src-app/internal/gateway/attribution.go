package gateway

import (
	"net/http"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
)

const (
	// HeaderProjectID / HeaderCostCenter 是本地项目与成本中心的请求头（P0-3）。
	HeaderProjectID  = "X-SeasAGI-Project"
	HeaderCostCenter = "X-SeasAGI-Cost-Center"

	maxAttributionLen = 64
)

// resolveAttribution 解析本地归属：请求头优先于默认配置。
// 仅用于本地统计与展示，不作为服务端安全边界。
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

// sanitizeAttribution 去除空白与控制字符，并限制长度，避免日志注入或超长标签。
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
