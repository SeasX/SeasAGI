// Package a2a provides a server-side implementation of the A2A (Agent-to-Agent) protocol.
//
// Status: not wired into the production path (ENH-9 T3 chose to converge the entry point rather than complete the loop):
// the gateway does not register the /a2a route and the frontend does not expose related config, so the product does not claim A2A support.
// This package keeps only the protocol skeleton and tests; if it is re-enabled in the future, authentication, Host/Origin
// validation, and request body limits must be added first, and the public docs updated in sync to avoid "documented but unusable".
package a2a

import (
	"encoding/json"
	"net/http"

	"github.com/SeasAGI/SeasAGI-Client/internal/httpguard"
)

// Server is the A2A HTTP server
type Server struct {
	handler  *Handler
	metadata AgentMetadata
}

// NewServer creates an A2A server
func NewServer(endpoint string) *Server {
	return &Server{
		handler:  NewHandler(),
		metadata: GetAgentMetadata(endpoint),
	}
}

// ServeHTTP handles HTTP requests; it only allows local Host/Origin access and limits the request body size.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	httpguard.LocalOnly(http.HandlerFunc(s.serveHTTP)).ServeHTTP(w, r)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/agent.json":
		s.handleMetadata(w, r)
	case "/a2a":
		s.handleA2A(w, r)
	default:
		http.NotFound(w, r)
	}
}

// handleMetadata returns the agent metadata
func (s *Server) handleMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.metadata)
}

// handleA2A handles a JSON-RPC request
func (s *Server) handleA2A(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req JSONRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(errorResponse(nil, CodeParseError, "parse error: "+err.Error(), nil))
		return
	}

	resp := s.handler.HandleJSONRPC(&req)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// GetHandler returns the handler (for tests)
func (s *Server) GetHandler() *Handler {
	return s.handler
}
