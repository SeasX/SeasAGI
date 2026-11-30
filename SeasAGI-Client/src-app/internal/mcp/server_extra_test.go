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

// TestRegisterToolWithoutCatalog 覆盖 catalog 为 nil 时 RegisterTool 直接返回的分支。
func TestRegisterToolWithoutCatalog(t *testing.T) {
	server := NewGatewayServer()
	server.catalog = nil

	// 不应 panic，也不应写入 catalog。
	server.RegisterTool(MCPTool{Name: "extra", Description: "x"})
	if _, ok := server.GetTool("extra"); !ok {
		t.Fatal("工具仍应被注册到 tools 表中")
	}
}

// TestCallToolWithoutRouter 覆盖 router 为 nil 时的直连调用分支。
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

// TestAuditLogTrimsToMax 覆盖审计日志超过上限后的裁剪分支。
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

// TestHandleStdioSkipsDecodeErrors 覆盖非法 JSON 被跳过、随后正常处理的循环分支。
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

// TestHandleStdioEncodeError 覆盖输出写入失败时返回错误的分支。
func TestHandleStdioEncodeError(t *testing.T) {
	server := NewGatewayServer()
	input := `{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n"
	if err := server.HandleStdio(strings.NewReader(input), failingWriter{}); err == nil {
		t.Fatal("写入失败时应返回错误")
	}
}

// TestHandleJSONRPCUnknownMethod 覆盖 method not found 分支。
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

// TestHandleJSONRPCToolsCallSuccess 覆盖 tools/call 的成功路径。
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

// TestHandleJSONRPCToolsCallError 覆盖 tools/call 调用失败时的错误响应。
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

// TestHandleJSONRPCToolsCallMarshalError 覆盖结果无法序列化时回退为 JSON 错误文本的分支。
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
