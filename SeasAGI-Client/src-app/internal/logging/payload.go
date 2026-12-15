package logging

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
)

// PayloadLoggingEnabled reports whether request bodies may be written to local logs.
// Disabled by default; enabled only when SEASAGI_LOG_PAYLOADS=1 is explicitly set, to avoid persisting prompts/PII over the long term.
func PayloadLoggingEnabled() bool {
	return strings.TrimSpace(os.Getenv("SEASAGI_LOG_PAYLOADS")) == "1"
}

// sensitiveKeys are sensitive keys requiring redaction (compared in lowercase after stripping `_`/`-`).
var sensitiveKeys = map[string]bool{
	"apikey":        true,
	"apisecret":     true,
	"authorization": true,
	"auth":          true,
	"token":         true,
	"accesstoken":   true,
	"refreshtoken":  true,
	"password":      true,
	"passwd":        true,
	"secret":        true,
	"clientsecret":  true,
	"privatekey":    true,
	"xapikey":       true,
	"apikeyid":      true,
	"credential":    true,
}

// tokenCounterKeys are "counter fields" that end in tokens but are not credentials, to avoid over-redacting and hurting observability.
var tokenCounterKeys = map[string]bool{
	"maxtokens":           true,
	"maxcompletiontokens": true,
	"maxtokencount":       true,
	"prompttokens":        true,
	"completiontokens":    true,
	"totaltokens":         true,
	"inputtokens":         true,
	"outputtokens":        true,
	"cachedtokens":        true,
	"reasoningtokens":     true,
	"tokencount":          true,
	"tokens":              true,
	"tokensused":          true,
}

// normalizeKey normalizes a field name: lowercase and strip separators.
func normalizeKey(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	k = strings.ReplaceAll(k, "_", "")
	k = strings.ReplaceAll(k, "-", "")
	return k
}

// maxPayloadLength is the maximum number of characters when serializing a payload.
const maxPayloadLength = 65536

// IsSensitiveKey reports whether a key is sensitive (exact match after normalization, or fragment match).
func IsSensitiveKey(key string) bool {
	k := normalizeKey(key)
	if k == "" {
		return false
	}
	if sensitiveKeys[k] {
		return true
	}
	for _, frag := range []string{"apikey", "secret", "password", "passwd", "credential", "privatekey", "authorization"} {
		if strings.Contains(k, frag) {
			return true
		}
	}
	if strings.HasSuffix(k, "token") && !tokenCounterKeys[k] {
		return true
	}
	return false
}

// RedactPayload recursively redacts sensitive fields in maps/slices.
func RedactPayload(data interface{}) interface{} {
	switch v := data.(type) {
	case map[string]interface{}:
		result := make(map[string]interface{}, len(v))
		for key, value := range v {
			if IsSensitiveKey(key) {
				result[key] = "[REDACTED]"
			} else {
				result[key] = RedactPayload(value)
			}
		}
		return result
	case []interface{}:
		result := make([]interface{}, len(v))
		for i, item := range v {
			result[i] = RedactPayload(item)
		}
		return result
	default:
		return data
	}
}

var (
	bearerPattern    = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._\-+/=]{8,}`)
	tokenPattern     = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_\-]{12,}|AIza[0-9A-Za-z_\-]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|\bAKIA[0-9A-Z]{16}\b|eyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,})`)
	emailPattern     = regexp.MustCompile(`([A-Za-z0-9._%+\-])[A-Za-z0-9._%+\-]*@([A-Za-z0-9.\-]+\.[A-Za-z]{2,})`)
	cnPhonePattern   = regexp.MustCompile(`\b(1[3-9]\d)\d{4}(\d{4})\b`)
	intlPhonePattern = regexp.MustCompile(`(\+\d{1,3}[- ]\d{2,4}[- ])\d{2,}[- ](\d{4})\b`)
	usPhonePattern   = regexp.MustCompile(`(\(\d{3}\)\s?\d{3}-)\d{4}\b`)
)

// RedactBearerToken redacts all Bearer tokens and common key formats in a string (CL-S13).
func RedactBearerToken(s string) string {
	return RedactText(s)
}

// RedactText masks secrets and personal identifiers in free text before it
// is persisted: bearer tokens and common API-key formats are replaced
// outright; email addresses keep their first character and domain; phone
// numbers keep their prefix and last digits. Redaction is preferred over
// blocking: the surrounding text stays readable for troubleshooting.
func RedactText(s string) string {
	if s == "" {
		return s
	}
	s = bearerPattern.ReplaceAllString(s, "Bearer [REDACTED]")
	s = tokenPattern.ReplaceAllString(s, "[REDACTED]")
	s = emailPattern.ReplaceAllString(s, "${1}***@${2}")
	s = cnPhonePattern.ReplaceAllString(s, "${1}****${2}")
	s = intlPhonePattern.ReplaceAllString(s, "${1}****${2}")
	s = usPhonePattern.ReplaceAllString(s, "${1}****")
	return s
}

// SerializePayloadForStorage serializes a payload and truncates it to the maximum length.
func SerializePayloadForStorage(data interface{}) string {
	bytes, err := json.Marshal(data)
	if err != nil {
		return ""
	}
	s := string(bytes)
	if len(s) > maxPayloadLength {
		return s[:maxPayloadLength] + "...[truncated]"
	}
	return s
}

// IsOpaqueBinary reports whether the data is binary ([]byte / ArrayBuffer).
func IsOpaqueBinary(data interface{}) bool {
	switch data.(type) {
	case []byte:
		return true
	default:
		return false
	}
}

// ProtectPayloadForLog combines redaction steps: normalize → PII sanitize → redact.
func ProtectPayloadForLog(data interface{}) string {
	if IsOpaqueBinary(data) {
		return "[binary data]"
	}
	redacted := RedactPayload(data)
	serialized := SerializePayloadForStorage(redacted)
	serialized = RedactBearerToken(serialized)
	return serialized
}
