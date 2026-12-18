// Package policyguard is the relay's request policy layer, warn tier
// first.
//
// Design rules (deliberate, do not relax casually):
//   - The default mode is warn: findings are logged (redacted — never the
//     secret itself) and surfaced in a response header, and the request
//     proceeds. Warnings are information, not enforcement.
//   - Blocking exists only for rules the operator explicitly marks as
//     hard rules (RELAY_POLICY_BLOCK_SENSITIVE=1). Nothing blocks by
//     default.
//   - The guard evaluates the request alone. It never consults quota or
//     market-reserve state, so it cannot fight the market data plane's
//     degrade-open tradeoff: a reserve failure stays a routing concern,
//     never a policy block.
//   - A guard malfunction must not take down the data plane: evaluation
//     errors are swallowed (fail-open) except for explicit block hits.
package policyguard

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/SeasAGI/SeasAGI-Server/relay-gateway/internal/logging"
)

// Tier is a finding's enforcement level.
type Tier string

const (
	TierWarn  Tier = "warn"
	TierBlock Tier = "block"
)

// Finding is one policy observation about a request.
type Finding struct {
	Rule   string `json:"rule"`
	Tier   Tier   `json:"tier"`
	Detail string `json:"detail"` // redacted, safe to log
}

// Config controls the guard. Zero values get the documented defaults.
type Config struct {
	Mode           string // off | warn (default warn)
	BlockSensitive bool   // explicit hard rule: block credential-bearing requests
	WarnBodyBytes  int    // warn above this request-body size (cost proxy)
	WarnMaxTokens  int    // warn when max_tokens exceeds this (cost proxy)
	ScanLimitBytes int    // cap on bytes scanned for sensitive patterns
}

// DefaultConfig returns the warn-tier defaults.
func DefaultConfig() Config {
	return Config{
		Mode:           "warn",
		WarnBodyBytes:  256 << 10,
		WarnMaxTokens:  32000,
		ScanLimitBytes: 1 << 20,
	}
}

// FromEnv builds the config from RELAY_POLICY_* environment variables.
func FromEnv() Config {
	cfg := DefaultConfig()
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("RELAY_POLICY_MODE"))); v != "" {
		cfg.Mode = v
	}
	if v := strings.TrimSpace(os.Getenv("RELAY_POLICY_BLOCK_SENSITIVE")); v == "1" || strings.EqualFold(v, "true") {
		cfg.BlockSensitive = true
	}
	if v, err := strconv.Atoi(os.Getenv("RELAY_POLICY_WARN_BODY_BYTES")); err == nil && v > 0 {
		cfg.WarnBodyBytes = v
	}
	if v, err := strconv.Atoi(os.Getenv("RELAY_POLICY_WARN_MAX_TOKENS")); err == nil && v > 0 {
		cfg.WarnMaxTokens = v
	}
	return cfg
}

var sensitivePatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"openai-style key", regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{12,}`)},
	{"aws access key", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{"github token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`)},
	{"slack token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`)},
	{"private key block", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}`)},
}

// Evaluate inspects one request body and returns its findings. It is a
// pure function of the body bytes and the config.
func Evaluate(body []byte, cfg Config) []Finding {
	if cfg.Mode == "off" {
		return nil
	}
	var findings []Finding

	scan := body
	if cfg.ScanLimitBytes > 0 && len(scan) > cfg.ScanLimitBytes {
		scan = scan[:cfg.ScanLimitBytes]
	}
	text := string(scan)
	for _, p := range sensitivePatterns {
		if p.re.MatchString(text) {
			tier := TierWarn
			if cfg.BlockSensitive {
				tier = TierBlock
			}
			findings = append(findings, Finding{
				Rule:   "sensitive_content",
				Tier:   tier,
				Detail: "request body contains a " + p.name + " (value not logged)",
			})
			break // one sensitive finding per request is enough signal
		}
	}

	if cfg.WarnBodyBytes > 0 && len(body) > cfg.WarnBodyBytes {
		findings = append(findings, Finding{
			Rule:   "large_request",
			Tier:   TierWarn,
			Detail: "request body is " + strconv.Itoa(len(body)) + " bytes (warn threshold " + strconv.Itoa(cfg.WarnBodyBytes) + ")",
		})
	}

	if cfg.WarnMaxTokens > 0 {
		var probe struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.Unmarshal(body, &probe); err == nil && probe.MaxTokens > cfg.WarnMaxTokens {
			findings = append(findings, Finding{
				Rule:   "large_max_tokens",
				Tier:   TierWarn,
				Detail: "max_tokens " + strconv.Itoa(probe.MaxTokens) + " exceeds warn threshold " + strconv.Itoa(cfg.WarnMaxTokens),
			})
		}
	}
	return findings
}

// Middleware returns the gin middleware enforcing the config. Warn
// findings are logged and named in the X-SeasAGI-Policy-Warnings header;
// block findings (explicit hard rules only) reject the request with 400.
func Middleware(cfg Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		if cfg.Mode == "off" || c.Request.Method != http.MethodPost || c.Request.Body == nil {
			c.Next()
			return
		}
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.Next() // fail-open: a body read error is not a policy event
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))

		findings := Evaluate(body, cfg)
		if len(findings) == 0 {
			c.Next()
			return
		}
		warns := make([]string, 0, len(findings))
		for _, f := range findings {
			_ = logging.Warning("policyguard: "+f.Rule+": "+f.Detail, map[string]string{
				"path": c.Request.URL.Path,
				"tier": string(f.Tier),
			})
			if f.Tier == TierBlock {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
					"error": "request blocked by relay policy rule: " + f.Rule,
				})
				return
			}
			warns = append(warns, f.Rule)
		}
		if len(warns) > 0 {
			c.Writer.Header().Set("X-SeasAGI-Policy-Warnings", strings.Join(warns, ","))
		}
		c.Next()
	}
}
