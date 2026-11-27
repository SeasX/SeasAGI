package gateway

import (
	"net/http"
	"strings"
)

// HeaderNativePassthrough marks a request as asking for native protocol
// passthrough (forward the request to the upstream protocol unchanged instead
// of translating it). Passthrough is disabled by default so a caller cannot
// silently bypass the gateway's protocol normalization and governance.
const HeaderNativePassthrough = "X-SeasAGI-Native-Passthrough"

// SetNativePassthroughEnabled toggles native passthrough (disabled by default).
func (s *Service) SetNativePassthroughEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nativePassthrough = enabled
}

// NativePassthroughEnabled reports whether native passthrough is enabled.
func (s *Service) NativePassthroughEnabled() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.nativePassthrough
}

// isNativePassthroughRequest reports whether the request asks for native
// passthrough via the dedicated header.
func isNativePassthroughRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	v := strings.TrimSpace(r.Header.Get(HeaderNativePassthrough))
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
}

// nativePassthroughGate rejects native passthrough requests unless the feature
// has been explicitly enabled. Rejections use a stable error message so clients
// can tell the feature is turned off rather than misconfigured.
func (s *Service) nativePassthroughGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isNativePassthroughRequest(r) && !s.NativePassthroughEnabled() {
			writeJSONError(w, http.StatusForbidden, "native passthrough is disabled")
			return
		}
		next.ServeHTTP(w, r)
	})
}
