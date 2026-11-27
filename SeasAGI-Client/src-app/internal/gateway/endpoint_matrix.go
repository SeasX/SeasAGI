package gateway

import (
	"net/http"
	"strings"
)

// EndpointCapability describes which governance capabilities a non-chat endpoint allows.
//
// Callers must reject a request when the endpoint is not registered (ok == false)
// instead of falling back to a permissive default.
type EndpointCapability struct {
	// AllowChat reports whether the endpoint accepts chat-style completion calls.
	AllowChat bool `json:"allow_chat"`
	// AllowToolCall reports whether function/tool calling is meaningful for the endpoint.
	AllowToolCall bool `json:"allow_tool_call"`
	// AllowMCP reports whether MCP tool traffic may be routed through the endpoint.
	AllowMCP bool `json:"allow_mcp"`
	// AllowWriteOperation reports whether the endpoint mutates upstream state (generate/upload/job submission).
	AllowWriteOperation bool `json:"allow_write_operation"`
	// Supported reports whether the endpoint is delivered. Unsupported endpoints are
	// registered so callers can distinguish "known but not delivered" from "unknown".
	Supported bool `json:"supported"`
}

// endpointCapabilityRegistry maps a normalized path to its declared capability.
var endpointCapabilityRegistry = map[string]EndpointCapability{
	// Chat-family endpoints: chat + tool calling (+ MCP tools flowing through tool calls).
	"/v1/chat/completions": {
		AllowChat: true, AllowToolCall: true, AllowMCP: true, AllowWriteOperation: false, Supported: true,
	},
	"/v1/messages": {
		AllowChat: true, AllowToolCall: true, AllowMCP: true, AllowWriteOperation: false, Supported: true,
	},
	"/v1/responses": {
		AllowChat: true, AllowToolCall: true, AllowMCP: true, AllowWriteOperation: false, Supported: true,
	},
	// Gemini native protocol (/v1beta/models/{model}:{action}).
	"/v1beta": {
		AllowChat: true, AllowToolCall: true, AllowMCP: true, AllowWriteOperation: false, Supported: true,
	},
	// Read-only retrieval endpoints: chat only.
	"/v1/embeddings": {
		AllowChat: true, AllowToolCall: false, AllowMCP: false, AllowWriteOperation: false, Supported: true,
	},
	"/v1/rerank": {
		AllowChat: true, AllowToolCall: false, AllowMCP: false, AllowWriteOperation: false, Supported: true,
	},
	// Write-heavy media endpoints: no chat, but they do mutate upstream state.
	"/v1/images/generations": {
		AllowChat: false, AllowToolCall: false, AllowMCP: false, AllowWriteOperation: true, Supported: true,
	},
	"/v1/audio/speech": {
		AllowChat: false, AllowToolCall: false, AllowMCP: false, AllowWriteOperation: true, Supported: true,
	},
	"/v1/audio/transcriptions": {
		AllowChat: false, AllowToolCall: false, AllowMCP: false, AllowWriteOperation: true, Supported: true,
	},
	// Batch jobs submit work and allow chat-style payloads.
	"/v1/batches": {
		AllowChat: true, AllowToolCall: false, AllowMCP: false, AllowWriteOperation: true, Supported: true,
	},
	// Interactive/streaming sessions (WebSocket bridge).
	"/v1/realtime": {
		AllowChat: true, AllowToolCall: true, AllowMCP: true, AllowWriteOperation: false, Supported: true,
	},
	"/v1/ws": {
		AllowChat: true, AllowToolCall: true, AllowMCP: true, AllowWriteOperation: false, Supported: true,
	},
	// Not delivered yet: registered so callers can reject explicitly instead of 404-ing blindly.
	"/v1/videos": {
		Supported: false,
	},
	"/v1/videos/generations": {
		Supported: false,
	},
}

// knownHTTPMethods is the set of HTTP methods accepted by the capability lookup.
var knownHTTPMethods = map[string]struct{}{
	"GET": {}, "HEAD": {}, "POST": {}, "PUT": {}, "PATCH": {}, "DELETE": {}, "OPTIONS": {},
}

// EndpointCapabilities returns the declared capability for method+path.
//
// It returns ok == false for unknown endpoints and for endpoints registered as
// not delivered (Supported == false); callers must reject those requests rather
// than defaulting to permissive behavior.
func EndpointCapabilities(method, path string) (EndpointCapability, bool) {
	if _, valid := knownHTTPMethods[strings.ToUpper(strings.TrimSpace(method))]; !valid {
		return EndpointCapability{}, false
	}
	cap, known := lookupEndpointCapability(path)
	if !known || !cap.Supported {
		return cap, false
	}
	return cap, true
}

// lookupEndpointCapability resolves a path against the registry, including
// sub-resource prefixes that are served by a registered parent route
// (/v1/batches/{id}, /v1beta/models/...).
func lookupEndpointCapability(path string) (EndpointCapability, bool) {
	p := normalizeEndpointPath(path)
	if cap, ok := endpointCapabilityRegistry[p]; ok {
		return cap, true
	}
	switch {
	case strings.HasPrefix(p, "/v1/batches/"):
		return endpointCapabilityRegistry["/v1/batches"], true
	case strings.HasPrefix(p, "/v1beta/"):
		return endpointCapabilityRegistry["/v1beta"], true
	case strings.HasPrefix(p, "/v1/videos/"):
		return EndpointCapability{Supported: false}, true
	}
	return EndpointCapability{}, false
}

// nonInferenceEndpoints are served by the gateway but are not inference calls;
// they bypass the capability gate.
var nonInferenceEndpoints = map[string]struct{}{
	"/v1/models": {},
}

// isInferenceEndpointPath reports whether a request path belongs to the /v1 or
// /v1beta inference surface and therefore needs a capability check.
func isInferenceEndpointPath(path string) bool {
	p := normalizeEndpointPath(path)
	if p == "/v1" || p == "/v1beta" {
		return true
	}
	return strings.HasPrefix(p, "/v1/") || strings.HasPrefix(p, "/v1beta/")
}

// endpointCapabilityGate rejects unsupported or unregistered inference endpoints
// before they reach the mux. Non-inference paths (health checks, static assets,
// /v1/models, the node entry) pass through untouched.
func endpointCapabilityGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isInferenceEndpointPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		if _, ok := nonInferenceEndpoints[normalizeEndpointPath(r.URL.Path)]; ok {
			next.ServeHTTP(w, r)
			return
		}
		cap, known := lookupEndpointCapability(r.URL.Path)
		if !known {
			writeJSONError(w, http.StatusNotFound, "unknown endpoint: "+normalizeEndpointPath(r.URL.Path))
			return
		}
		if !cap.Supported {
			writeJSONError(w, http.StatusNotImplemented, "endpoint not supported: "+normalizeEndpointPath(r.URL.Path))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// normalizeEndpointPath trims whitespace, drops query/fragment, and removes a
// trailing slash so lookups are stable across equivalent request paths.
func normalizeEndpointPath(path string) string {
	p := strings.TrimSpace(path)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}
