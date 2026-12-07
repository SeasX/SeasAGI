package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// TestHTTPRedirectNotFollowed covers the branch of not following redirects (the CheckRedirect callback).
func TestHTTPRedirectNotFollowed(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	if _, err := m.CallTool(context.Background(), "web__tool", nil); err == nil {
		t.Fatal("重定向应返回状态错误")
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("不应跟随重定向，实际请求 %d 次", got)
	}
}

// TestHTTPSSEResponse covers the SSE response parsing branch.
func TestHTTPSSEResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}\n\n")
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "sse", URL: srv.URL, Enabled: true}})
	res, err := m.CallTool(context.Background(), "web__tool", nil)
	if err != nil {
		t.Fatalf("SSE 调用失败: %v", err)
	}
	if string(res) != `{"ok":true}` {
		t.Fatalf("SSE 结果不符: %s", res)
	}
}

// TestHTTPStatusError covers the branch where the upstream returns a non-2xx status code.
func TestHTTPStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	if _, err := m.CallTool(context.Background(), "web__tool", nil); err == nil {
		t.Fatal("500 状态应返回错误")
	}
}

// TestHTTPInvalidResponse covers the branch where the response body is not valid JSON.
func TestHTTPInvalidResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "not json")
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	if _, err := m.CallTool(context.Background(), "web__tool", nil); err == nil {
		t.Fatal("非法 JSON 应返回错误")
	}
}

// TestHTTPErrorResponse covers the JSON-RPC error response branch.
func TestHTTPErrorResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"message":"boom"}}`)
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	_, err := m.CallTool(context.Background(), "web__tool", nil)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("应透传上游错误，实际: %v", err)
	}
}

// TestHTTPHeaderEnv covers the branch of injecting request headers from Env.
func TestHTTPHeaderEnv(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Test")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`)
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{
		Name:      "web",
		Transport: "http",
		URL:       srv.URL,
		Enabled:   true,
		Env:       map[string]string{"header.X-Test": "v", "PLAIN": "ignored"},
	}})
	if _, err := m.CallTool(context.Background(), "web__tool", nil); err != nil {
		t.Fatalf("调用失败: %v", err)
	}
	if gotHeader != "v" {
		t.Fatalf("请求头未注入，实际 %q", gotHeader)
	}
}

func TestHTTPEmptyURL(t *testing.T) {
	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", Enabled: true}})
	if tools := m.AggregatedTools(context.Background()); len(tools) != 0 {
		t.Fatalf("缺少 URL 时应无工具，实际 %d", len(tools))
	}
}

func TestHTTPInvalidURL(t *testing.T) {
	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: "://bad", Enabled: true}})
	if tools := m.AggregatedTools(context.Background()); len(tools) != 0 {
		t.Fatalf("非法 URL 时应无工具，实际 %d", len(tools))
	}
}

type errRoundTripper struct{}

func (errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("network down")
}

func TestHTTPTransportError(t *testing.T) {
	m := NewManager()
	m.client = &http.Client{Transport: errRoundTripper{}}
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: "http://example.invalid", Enabled: true}})
	if tools := m.AggregatedTools(context.Background()); len(tools) != 0 {
		t.Fatalf("传输错误时应无工具，实际 %d", len(tools))
	}
}

func TestListToolsCaches(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"search","description":"d"}]}}`)
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	if got := len(m.AggregatedTools(context.Background())); got != 1 {
		t.Fatalf("首次应返回 1 个工具，实际 %d", got)
	}
	if got := len(m.AggregatedTools(context.Background())); got != 1 {
		t.Fatalf("第二次应命中缓存返回 1 个工具，实际 %d", got)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("缓存应避免重复请求，实际请求 %d 次", got)
	}
}

func TestListToolsInvalidJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "nope")
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	if tools := m.AggregatedTools(context.Background()); len(tools) != 0 {
		t.Fatalf("非法 tools 响应应为空，实际 %d", len(tools))
	}
}

func TestListToolsInvalidPayload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":"not-an-object"}`)
	}))
	defer srv.Close()

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "http", URL: srv.URL, Enabled: true}})
	if tools := m.AggregatedTools(context.Background()); len(tools) != 0 {
		t.Fatalf("result 结构不合法时应为空，实际 %d", len(tools))
	}
}

func TestUnsupportedTransport(t *testing.T) {
	m := NewManager()
	m.SetServers([]MCPServer{{Name: "web", Transport: "carrier-pigeon", Enabled: true}})
	if tools := m.AggregatedTools(context.Background()); len(tools) != 0 {
		t.Fatalf("不支持的传输应无工具，实际 %d", len(tools))
	}
}

func TestRecordTrimsLog(t *testing.T) {
	m := NewManager()
	m.maxLog = 2
	for i := 0; i < 3; i++ {
		m.record(ToolCallRecord{Server: "s", Tool: fmt.Sprintf("t%d", i)})
	}
	records := m.RecentToolCalls(0)
	if len(records) != 2 {
		t.Fatalf("应裁剪到 2 条，实际 %d", len(records))
	}
	if records[0].Tool != "t2" {
		t.Fatalf("应保留最新记录，实际 %+v", records)
	}
}

func TestLastSSEDataWithoutPrefix(t *testing.T) {
	data := []byte("plain-body")
	if got := lastSSEData(data); string(got) != "plain-body" {
		t.Fatalf("无 data: 前缀时应返回原始内容，实际 %q", got)
	}
}

func TestParseRPCResultErrors(t *testing.T) {
	if _, err := parseRPCResult([]byte("not json")); err == nil {
		t.Fatal("非法 JSON 应返回错误")
	}
	_, err := parseRPCResult([]byte(`{"error":{"message":"bad"}}`))
	if err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("应返回上游错误，实际 %v", err)
	}
}

func TestReadRPCResponse(t *testing.T) {
	input := strings.Join([]string{
		"",
		"not-json",
		`{"id":9,"result":{"skip":true}}`,
		`{"id":2,"result":{"ok":true}}`,
	}, "\n") + "\n"
	got, err := readRPCResponse(bufio.NewReader(strings.NewReader(input)), 2)
	if err != nil {
		t.Fatalf("应跳过无效行并返回目标响应: %v", err)
	}
	if string(got) != `{"ok":true}` {
		t.Fatalf("结果不符: %s", got)
	}

	_, err = readRPCResponse(bufio.NewReader(strings.NewReader(`{"id":2,"error":{"message":"bad"}}`+"\n")), 2)
	if err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("错误响应应返回错误，实际 %v", err)
	}

	if _, err := readRPCResponse(bufio.NewReader(strings.NewReader("")), 1); err == nil {
		t.Fatal("空输入应返回 EOF 错误")
	}
}

func TestCallStdioEmptyCommand(t *testing.T) {
	m := NewManager()
	if _, err := m.callStdio(context.Background(), MCPServer{Name: "x"}, "tools/list", nil); err == nil {
		t.Fatal("缺少 command 应返回错误")
	}
}

type fakeStdioProcess struct {
	in  io.WriteCloser
	out io.Reader
}

func (p *fakeStdioProcess) stdin() io.WriteCloser { return p.in }
func (p *fakeStdioProcess) stdout() io.Reader     { return p.out }
func (p *fakeStdioProcess) close()                { _ = p.in.Close() }

type errWriteCloser struct{}

func (errWriteCloser) Write([]byte) (int, error) { return 0, errors.New("write failed") }
func (errWriteCloser) Close() error              { return nil }

type flakyWriteCloser struct {
	failAt int
	n      int
}

func (w *flakyWriteCloser) Write(p []byte) (int, error) {
	w.n++
	if w.n >= w.failAt {
		return 0, errors.New("write failed")
	}
	return len(p), nil
}

func (w *flakyWriteCloser) Close() error { return nil }

// installFakeStdio replaces the stdio transport with in-memory pipes, avoiding a real subprocess.
func installFakeStdio(t *testing.T, responder func(req map[string]any) (map[string]any, bool)) {
	t.Helper()
	orig := startStdioProcess
	t.Cleanup(func() { startStdioProcess = orig })
	startStdioProcess = func(ctx context.Context, srv MCPServer) (stdioProcess, error) {
		switch srv.Command {
		case "fail-start":
			return nil, errors.New("spawn failed")
		case "write-fail":
			return &fakeStdioProcess{in: errWriteCloser{}, out: strings.NewReader("")}, nil
		case "notify-fail":
			resp := `{"jsonrpc":"2.0","id":1,"result":{}}` + "\n"
			return &fakeStdioProcess{in: &flakyWriteCloser{failAt: 2}, out: strings.NewReader(resp)}, nil
		}
		serverIn, clientIn := io.Pipe()
		clientOut, serverOut := io.Pipe()
		go func() {
			defer serverOut.Close()
			scanner := bufio.NewScanner(serverIn)
			for scanner.Scan() {
				var req map[string]any
				if json.Unmarshal(scanner.Bytes(), &req) != nil {
					continue
				}
				resp, ok := responder(req)
				if !ok {
					continue
				}
				b, _ := json.Marshal(resp)
				if _, err := serverOut.Write(append(b, '\n')); err != nil {
					return
				}
			}
		}()
		return &fakeStdioProcess{in: clientIn, out: clientOut}, nil
	}
}

func stdioResponder(req map[string]any) (map[string]any, bool) {
	id, _ := req["id"].(float64)
	switch req["method"] {
	case "initialize":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": "2024-11-05"}}, true
	case "tools/call":
		return map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"content": []map[string]any{{"type": "text", "text": "ok"}}}}, true
	}
	return nil, false
}

func TestCallStdioSuccess(t *testing.T) {
	installFakeStdio(t, stdioResponder)

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "std", Transport: "stdio", Command: "fake", Enabled: true}})
	res, err := m.CallTool(context.Background(), "std__echo", json.RawMessage(`{"q":1}`))
	if err != nil {
		t.Fatalf("stdio 调用失败: %v", err)
	}
	if !strings.Contains(string(res), "ok") {
		t.Fatalf("结果不符: %s", res)
	}
}

func TestCallStdioStartError(t *testing.T) {
	installFakeStdio(t, stdioResponder)

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "std", Transport: "stdio", Command: "fail-start", Enabled: true}})
	if _, err := m.CallTool(context.Background(), "std__echo", nil); err == nil {
		t.Fatal("启动失败应返回错误")
	}
}

func TestCallStdioWriteError(t *testing.T) {
	installFakeStdio(t, stdioResponder)

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "std", Transport: "stdio", Command: "write-fail", Enabled: true}})
	if _, err := m.CallTool(context.Background(), "std__echo", nil); err == nil {
		t.Fatal("写入失败应返回错误")
	}
}

func TestCallStdioNotificationWriteError(t *testing.T) {
	installFakeStdio(t, stdioResponder)

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "std", Transport: "stdio", Command: "notify-fail", Enabled: true}})
	if _, err := m.CallTool(context.Background(), "std__echo", nil); err == nil {
		t.Fatal("初始化通知写入失败应返回错误")
	}
}

func TestCallStdioInitErrorResponse(t *testing.T) {
	installFakeStdio(t, func(req map[string]any) (map[string]any, bool) {
		id, _ := req["id"].(float64)
		if req["method"] == "initialize" {
			return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"message": "init failed"}}, true
		}
		return nil, false
	})

	m := NewManager()
	m.SetServers([]MCPServer{{Name: "std", Transport: "stdio", Command: "fake", Enabled: true}})
	if _, err := m.CallTool(context.Background(), "std__echo", nil); err == nil {
		t.Fatal("初始化错误应返回错误")
	}
}
