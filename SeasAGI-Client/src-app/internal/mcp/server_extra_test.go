package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestGatewayServerGetTool(t *testing.T) {
	server := NewGatewayServer()

	tool, ok := server.GetTool("get_health")
	if !ok || tool.Name != "get_health" {
		t.Fatalf("应能取到 get_health，实际 %v %+v", ok, tool)
	}
	if _, ok := server.GetTool("missing"); ok {
		t.Fatal("未知工具应返回 false")
	}
}

// TestRegisterToolWithoutCatalog covers the branch where RegisterTool returns directly when catalog is nil.
func TestRegisterToolWithoutCatalog(t *testing.T) {
	server := NewGatewayServer()
	server.catalog = nil

	// It should not panic, nor write to the catalog.
	server.RegisterTool(MCPTool{Name: "extra", Description: "x"})
	if _, ok := server.GetTool("extra"); !ok {
		t.Fatal("工具仍应被注册到 tools 表中")
	}
}

// TestCallToolWithoutRouter covers the direct-call branch when router is nil.
func TestCallToolWithoutRouter(t *testing.T) {
	server := NewGatewayServer()
	server.RegisterTool(MCPTool{
		Name: "echo",
		Handler: func(args map[string]interface{}) (interface{}, error) {
			return args["value"], nil
		},
	})
	server.router = nil

	result, err := server.CallTool("echo", map[string]interface{}{"value": "hello"})
	if err != nil {
		t.Fatalf("直连调用应成功: %v", err)
	}
	if result != "hello" {
		t.Fatalf("返回值不符: %v", result)
	}
}

// TestAuditLogTrimsToMax covers the trimming branch after the audit log exceeds the limit.
func TestAuditLogTrimsToMax(t *testing.T) {
	server := NewGatewayServer()
	for i := 0; i < maxAuditLog+5; i++ {
		_, _ = server.CallTool("missing", nil)
	}
	log := server.GetAuditLog()
	if len(log) != maxAuditLog {
		t.Fatalf("审计日志应被裁剪到 %d 条，实际 %d", maxAuditLog, len(log))
	}
}

// TestHandleStdioSkipsDecodeErrors covers the loop branch where invalid JSON is skipped and processing continues normally.
func TestHandleStdioSkipsDecodeErrors(t *testing.T) {
	server := NewGatewayServer()
	input := strings.Join([]string{
		"[1,2,3]",
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		"",
	}, "\n") + "\n"

	output := &bytes.Buffer{}
	if err := server.HandleStdio(strings.NewReader(input), output); err != nil {
		t.Fatalf("HandleStdio 应跳过非法行并正常结束: %v", err)
	}
	if !strings.Contains(output.String(), "seasagi-mcp") {
		t.Fatalf("应输出 initialize 响应，实际: %s", output.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

// TestHandleStdioEncodeError covers the branch that returns an error when writing the output fails.
func TestHandleStdioEncodeError(t *testing.T) {
	server := NewGatewayServer()
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n"
	if err := server.HandleStdio(strings.NewReader(input), failingWriter{}); err == nil {
		t.Fatal("写入失败时应返回错误")
	}
}

// TestHandleJSONRPCUnknownMethod covers the method not found branch.
func TestHandleJSONRPCUnknownMethod(t *testing.T) {
	server := NewGatewayServer()
	resp := server.handleJSONRPC(map[string]interface{}{"id": 7, "method": "no/such"})
	errObj, ok := resp["error"].(map[string]interface{})
	if !ok {
		t.Fatalf("应返回 error 对象，实际 %+v", resp)
	}
	if errObj["code"] != -32601 {
		t.Fatalf("错误码应为 -32601，实际 %v", errObj["code"])
	}
}

// TestHandleJSONRPCToolsCallSuccess covers the success path of tools/call.
func TestHandleJSONRPCToolsCallSuccess(t *testing.T) {
	server := NewGatewayServer()
	server.SetDataSource(&fakeDataSource{})

	resp := server.handleJSONRPC(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name":      "get_health",
			"arguments": map[string]interface{}{},
		},
	})
	result, ok := resp["result"].(map[string]interface{})
	if !ok {
		t.Fatalf("应返回 result，实际 %+v", resp)
	}
	content, ok := result["content"].([]map[string]interface{})
	if !ok || len(content) != 1 {
		t.Fatalf("应返回一条 content，实际 %+v", result["content"])
	}
	if !strings.Contains(content[0]["text"].(string), "gateway_running") {
		t.Fatalf("payload 应包含健康数据，实际: %v", content[0]["text"])
	}
}

// TestHandleJSONRPCToolsCallError covers the error response when tools/call fails.
func TestHandleJSONRPCToolsCallError(t *testing.T) {
	server := NewGatewayServer()
	resp := server.handleJSONRPC(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      4,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name": "missing",
		},
	})
	if _, ok := resp["error"].(map[string]interface{}); !ok {
		t.Fatalf("应返回 error，实际 %+v", resp)
	}
}

// TestHandleJSONRPCToolsCallMarshalError covers the branch that falls back to JSON error text when the result cannot be serialized.
func TestHandleJSONRPCToolsCallMarshalError(t *testing.T) {
	server := NewGatewayServer()
	server.RegisterTool(MCPTool{
		Name: "unmarshalable",
		Handler: func(map[string]interface{}) (interface{}, error) {
			return make(chan int), nil
		},
	})

	resp := server.handleJSONRPC(map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name": "unmarshalable",
		},
	})
	result, ok := resp["result"].(map[string]interface{})
	if !ok {
		t.Fatalf("应返回 result，实际 %+v", resp)
	}
	content := result["content"].([]map[string]interface{})
	text := content[0]["text"].(string)
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("回退文本应为合法 JSON，实际 %q: %v", text, err)
	}
	if _, ok := payload["error"]; !ok {
		t.Fatalf("回退文本应包含 error，实际 %q", text)
	}
}
