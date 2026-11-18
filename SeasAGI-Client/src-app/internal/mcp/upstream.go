package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// ENH-9 T1/T2：上游 MCP 网关。
// 客户端可以把外部 MCP Server（HTTP/SSE 或 stdio）注册进来，
// 网关拉取工具列表并以 server__tool 命名空间注入 chat 请求，
// 每次 tools/call 记录 server/tool/耗时/成败，供日志与用量观测。

// UpstreamTool 是上游 MCP Server 暴露的工具。
type UpstreamTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ToolCallRecord 是一次工具调用记录。
type ToolCallRecord struct {
	Server    string `json:"server"`
	Tool      string `json:"tool"`
	Duration  int64  `json:"duration_ms"`
	Success   bool   `json:"success"`
	Error     string `json:"error,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// Manager 负责聚合上游 MCP 工具并执行调用，同时维护调用审计。
type Manager struct {
	mu        sync.Mutex
	servers   []MCPServer
	toolCache map[string][]UpstreamTool
	records   []ToolCallRecord
	maxLog    int
	client    *http.Client
}

// NewManager 创建上游 MCP 管理器。
func NewManager() *Manager {
	return &Manager{
		toolCache: make(map[string][]UpstreamTool),
		maxLog:    200,
		client:    &http.Client{Timeout: 20 * time.Second},
	}
}

// SetServers 替换上游 MCP Server 列表，并清空工具缓存。
func (m *Manager) SetServers(servers []MCPServer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.servers = append([]MCPServer(nil), servers...)
	m.toolCache = make(map[string][]UpstreamTool)
}

// AggregatedTools 返回带 server__tool 命名空间的工具定义，供注入 chat 请求。
func (m *Manager) AggregatedTools(ctx context.Context) []map[string]any {
	m.mu.Lock()
	servers := append([]MCPServer(nil), m.servers...)
	m.mu.Unlock()

	out := make([]map[string]any, 0)
	for _, srv := range servers {
		if !srv.Enabled {
			continue
		}
		tools := m.listTools(ctx, srv)
		for _, tool := range tools {
			schema := tool.InputSchema
			if len(schema) == 0 {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			var schemaObj any
			_ = json.Unmarshal(schema, &schemaObj)
			out = append(out, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        namespace(srv.Name, tool.Name),
					"description": tool.Description,
					"parameters":  schemaObj,
				},
			})
		}
	}
	return out
}

// CallTool 调用命名空间工具（server__tool）。
func (m *Manager) CallTool(ctx context.Context, qualified string, args json.RawMessage) (json.RawMessage, error) {
	serverName, toolName := splitNamespace(qualified)
	if serverName == "" || toolName == "" {
		return nil, fmt.Errorf("invalid tool name %q, expected server__tool", qualified)
	}
	var target *MCPServer
	m.mu.Lock()
	for i := range m.servers {
		if m.servers[i].Name == serverName && m.servers[i].Enabled {
			target = &m.servers[i]
			break
		}
	}
	m.mu.Unlock()
	if target == nil {
		return nil, fmt.Errorf("mcp server %q not found or disabled", serverName)
	}

	start := time.Now()
	params, _ := json.Marshal(map[string]any{"name": toolName, "arguments": rawOrEmpty(args)})
	result, err := m.callRemote(ctx, *target, "tools/call", params)
	m.record(ToolCallRecord{
		Server:    serverName,
		Tool:      toolName,
		Duration:  time.Since(start).Milliseconds(),
		Success:   err == nil,
		Error:     errString(err),
		Timestamp: time.Now().Unix(),
	})
	return result, err
}

// RecentToolCalls 返回最近工具调用审计（倒序）。
func (m *Manager) RecentToolCalls(limit int) []ToolCallRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 || limit > len(m.records) {
		limit = len(m.records)
	}
	out := make([]ToolCallRecord, 0, limit)
	for i := len(m.records) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, m.records[i])
	}
	return out
}

func (m *Manager) record(r ToolCallRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, r)
	if len(m.records) > m.maxLog {
		m.records = m.records[len(m.records)-m.maxLog:]
	}
}

func (m *Manager) listTools(ctx context.Context, srv MCPServer) []UpstreamTool {
	m.mu.Lock()
	if cached, ok := m.toolCache[srv.Name]; ok {
		m.mu.Unlock()
		return cached
	}
	m.mu.Unlock()

	result, err := m.callRemote(ctx, srv, "tools/list", nil)
	if err != nil {
		return nil
	}
	var payload struct {
		Tools []UpstreamTool `json:"tools"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return nil
	}
	m.mu.Lock()
	m.toolCache[srv.Name] = payload.Tools
	m.mu.Unlock()
	return payload.Tools
}

// callRemote 按 transport 分发：http/sse 走 JSON-RPC over HTTP，stdio 走子进程。
func (m *Manager) callRemote(ctx context.Context, srv MCPServer, method string, params json.RawMessage) (json.RawMessage, error) {
	transport := strings.ToLower(strings.TrimSpace(srv.Transport))
	switch transport {
	case "stdio":
		return m.callStdio(ctx, srv, method, params)
	case "", "http", "sse", "streamable-http":
		return m.callHTTP(ctx, srv, method, params)
	default:
		return nil, fmt.Errorf("unsupported mcp transport %q", srv.Transport)
	}
}

func (m *Manager) callHTTP(ctx context.Context, srv MCPServer, method string, params json.RawMessage) (json.RawMessage, error) {
	if strings.TrimSpace(srv.URL) == "" {
		return nil, fmt.Errorf("mcp server %q requires url for http transport", srv.Name)
	}
	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": method, "params": rawOrEmpty(params),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range srv.Env {
		if strings.HasPrefix(k, "header.") {
			req.Header.Set(strings.TrimPrefix(k, "header."), v)
		}
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("mcp http status %d", resp.StatusCode)
	}
	// 兼容 SSE 响应：取最后一个 data: 行。
	if strings.HasPrefix(strings.TrimSpace(string(data)), "event:") || bytes.Contains(data, []byte("\ndata:")) {
		data = lastSSEData(data)
	}
	return parseRPCResult(data)
}

func (m *Manager) callStdio(ctx context.Context, srv MCPServer, method string, params json.RawMessage) (json.RawMessage, error) {
	if strings.TrimSpace(srv.Command) == "" {
		return nil, fmt.Errorf("mcp server %q requires command for stdio transport", srv.Name)
	}
	cmd := exec.CommandContext(ctx, srv.Command, srv.Args...)
	cmd.Env = cmd.Environ()
	for k, v := range srv.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	reader := bufio.NewReader(stdout)
	write := func(id int, method string, params json.RawMessage) error {
		line, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": id, "method": method, "params": rawOrEmpty(params),
		})
		_, err := stdin.Write(append(line, '\n'))
		return err
	}
	// initialize 握手（id=1），随后发送 initialized 通知。
	if err := write(1, "initialize", json.RawMessage(`{"protocolVersion":"2024-11-05","clientInfo":{"name":"seasagi","version":"1"}}`)); err != nil {
		return nil, err
	}
	if _, err := readRPCResponse(reader, 1); err != nil {
		return nil, err
	}
	notif, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	if _, err := stdin.Write(append(notif, '\n')); err != nil {
		return nil, err
	}
	if err := write(2, method, params); err != nil {
		return nil, err
	}
	return readRPCResponse(reader, 2)
}

func readRPCResponse(reader *bufio.Reader, id int) (json.RawMessage, error) {
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var resp struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if resp.ID != id {
			continue
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("mcp error: %s", resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func parseRPCResult(data []byte) (json.RawMessage, error) {
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(data), &resp); err != nil {
		return nil, fmt.Errorf("invalid mcp response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("mcp error: %s", resp.Error.Message)
	}
	return resp.Result, nil
}

func lastSSEData(data []byte) []byte {
	var last []byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("data:")) {
			last = bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		}
	}
	if len(last) == 0 {
		return data
	}
	return last
}

func rawOrEmpty(params json.RawMessage) json.RawMessage {
	if len(params) == 0 {
		return json.RawMessage(`{}`)
	}
	return params
}

func namespace(server, tool string) string {
	return server + "__" + tool
}

func splitNamespace(qualified string) (string, string) {
	idx := strings.Index(qualified, "__")
	if idx <= 0 || idx >= len(qualified)-2 {
		return "", ""
	}
	return qualified[:idx], qualified[idx+2:]
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
