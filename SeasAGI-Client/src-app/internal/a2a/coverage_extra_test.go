package a2a

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestA2ATaskGetInvalidParams 覆盖 tasks/get 参数解析失败的分支。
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

// TestA2ATaskCancelInvalidParams 覆盖 tasks/cancel 参数解析失败的分支。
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

// TestA2ATaskCancelNotFound 覆盖取消不存在任务的分支。
func TestA2ATaskCancelNotFound(t *testing.T) {
	h := NewHandler()
	params, _ := json.Marshal(CancelTaskParams{TaskID: "nonexistent"})
	req := &JSONRPCRequest{JSONRPC: "2.0", ID: 1, Method: MethodTaskCancel, Params: params}
	resp := h.HandleJSONRPC(req)
	if resp.Error == nil || resp.Error.Code != CodeInvalidParams {
		t.Fatalf("expected task not found error, got %+v", resp.Error)
	}
}

// TestA2AHTTPParseError 覆盖 /a2a 请求体 JSON 解析失败时返回解析错误响应的分支。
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

// TestA2AGetHandler 覆盖 GetHandler 访问器。
func TestA2AGetHandler(t *testing.T) {
	srv := NewServer("http://localhost:4318/a2a")
	if h := srv.GetHandler(); h == nil {
		t.Fatal("GetHandler should return the underlying handler")
	}
}
