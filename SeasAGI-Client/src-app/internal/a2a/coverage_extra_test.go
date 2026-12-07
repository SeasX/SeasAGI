package a2a

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestA2ATaskGetInvalidParams covers the branch where tasks/get parameter parsing fails.
func TestA2ATaskGetInvalidParams(t *testing.T) {
	h := NewHandler()
	req := &JSONRPCRequest{
		JSONRPC: "2.0", ID: 1, Method: MethodTaskGet,
		Params: json.RawMessage(`{invalid}`),
	}
	resp := h.HandleJSONRPC(req)
	if resp.Error == nil || resp.Error.Code != CodeInvalidParams {
		t.Fatalf("expected invalid params error, got %+v", resp.Error)
	}
}

// TestA2ATaskCancelInvalidParams covers the branch where tasks/cancel parameter parsing fails.
func TestA2ATaskCancelInvalidParams(t *testing.T) {
	h := NewHandler()
	req := &JSONRPCRequest{
		JSONRPC: "2.0", ID: 1, Method: MethodTaskCancel,
		Params: json.RawMessage(`{invalid}`),
	}
	resp := h.HandleJSONRPC(req)
	if resp.Error == nil || resp.Error.Code != CodeInvalidParams {
		t.Fatalf("expected invalid params error, got %+v", resp.Error)
	}
}

// TestA2ATaskCancelNotFound covers the branch of cancelling a non-existent task.
func TestA2ATaskCancelNotFound(t *testing.T) {
	h := NewHandler()
	params, _ := json.Marshal(CancelTaskParams{TaskID: "nonexistent"})
	req := &JSONRPCRequest{JSONRPC: "2.0", ID: 1, Method: MethodTaskCancel, Params: params}
	resp := h.HandleJSONRPC(req)
	if resp.Error == nil || resp.Error.Code != CodeInvalidParams {
		t.Fatalf("expected task not found error, got %+v", resp.Error)
	}
}

// TestA2AHTTPParseError covers the branch that returns a parse-error response when the /a2a request body JSON fails to parse.
func TestA2AHTTPParseError(t *testing.T) {
	srv := NewServer("http://localhost:4318/a2a")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/a2a", strings.NewReader("{not json"))
	req.Host = "127.0.0.1:4318"
	req.RemoteAddr = "127.0.0.1:54321"
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp JSONRPCResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Error == nil || resp.Error.Code != CodeParseError {
		t.Fatalf("expected parse error, got %+v", resp.Error)
	}
}

// TestA2AGetHandler covers the GetHandler accessor.
func TestA2AGetHandler(t *testing.T) {
	srv := NewServer("http://localhost:4318/a2a")
	if h := srv.GetHandler(); h == nil {
		t.Fatal("GetHandler should return the underlying handler")
	}
}
