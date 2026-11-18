package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAggregatedToolsNamespaced(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "tools/list" {
			t.Errorf("unexpected method %s", req.Method)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{"tools": []map[string]any{
				{"name": "search", "description": "web search", "inputSchema": map[string]any{"type": "object"}},
			}},
		})
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	tools := m.AggregatedTools(context.Background())
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(tools))
	}
	fn := tools[0]["function"].(map[string]any)
	if fn["name"] != "web__search" {
		t.Fatalf("expected namespaced tool name, got %v", fn["name"])
	}
}

func TestAggregatedToolsSkipsDisabled(t *testing.T) {
	m := NewManager()
	m.SetServers([]MCPServer{{Name: "off", Transport: "http", URL: "http://127.0.0.1:1", Enabled: false}})
	if tools := m.AggregatedTools(context.Background()); len(tools) != 0 {
		t.Fatalf("disabled server should not yield tools, got %d", len(tools))
	}
}

func TestCallToolRecordsAndRoutes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "tools/call" || req.Params.Name != "search" {
			t.Errorf("unexpected call: %+v", req)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}},
		})
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	res, err := m.CallTool(context.Background(), "web__search", json.RawMessage(`{"q":"hello"}`))
	if err != nil {
		t.Fatalf("call tool failed: %v", err)
	}
	if len(res) == 0 {
		t.Fatal("expected result body")
	}
	logs := m.RecentToolCalls(10)
	if len(logs) != 1 || logs[0].Server != "web" || logs[0].Tool != "search" || !logs[0].Success {
		t.Fatalf("unexpected audit log: %+v", logs)
	}
}

func TestCallToolUnknownServer(t *testing.T) {
	m := NewManager()
	m.SetServers(nil)
	if _, err := m.CallTool(context.Background(), "ghost__tool", nil); err == nil {
		t.Fatal("expected error for unknown server")
	}
	if _, err := m.CallTool(context.Background(), "no-namespace", nil); err == nil {
		t.Fatal("expected error for invalid tool name")
	}
}

func TestParseSSEResponse(t *testing.T) {
	data := []byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\n\n")
	result, err := parseRPCResult(lastSSEData(data))
	if err != nil {
		t.Fatalf("parse sse: %v", err)
	}
	if string(result) != `{"ok":true}` {
		t.Fatalf("unexpected result: %s", result)
	}
}

func TestSplitNamespace(t *testing.T) {
	if s, tool := splitNamespace("web__search"); s != "web" || tool != "search" {
		t.Fatalf("split failed: %q %q", s, tool)
	}
	if s, tool := splitNamespace("nope"); s != "" || tool != "" {
		t.Fatalf("expected empty split, got %q %q", s, tool)
	}
}
