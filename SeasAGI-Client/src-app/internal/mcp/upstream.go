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

// ENH-9 T1/T2: upstream MCP gateway.
// Clients can register external MCP Servers (HTTP/SSE or stdio);
// the gateway pulls tool lists and injects them into chat requests under the server__tool namespace,
// recording server/tool/duration/success for each tools/call for logging and usage observability.

// UpstreamTool is a tool exposed by an upstream MCP Server.
type UpstreamTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ToolCallRecord is a single tool call record.
type ToolCallRecord struct {
	Server    string `json:"server"`
	Tool      string `json:"tool"`
	Duration  int64  `json:"duration_ms"`
	Success   bool   `json:"success"`
	Error     string `json:"error,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// Manager aggregates upstream MCP tools, executes calls, and maintains call audit records.
type Manager struct {
	mu        sync.Mutex
	servers   []MCPServer
	toolCache map[string][]UpstreamTool
	records   []ToolCallRecord
	maxLog    int
	client    *http.Client
}

// NewManager creates an upstream MCP manager.
func NewManager() *Manager {
	return &Manager{
		toolCache: make(map[string][]UpstreamTool),
		maxLog:    200,
		client:    &http.Client{Timeout: 20 * time.Second},
	}
}

// SetServers replaces the upstream MCP Server list and clears the tool cache.
func (m *Manager) SetServers(servers []MCPServer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.servers = append([]MCPServer(nil), servers...)
	m.toolCache = make(map[string][]UpstreamTool)
}

// AggregatedTools returns tool definitions under the server__tool namespace for injection into chat requests.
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

// CallTool invokes a namespaced tool (server__tool).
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

// RecentToolCalls returns recent tool call audit records (newest first).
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

// callRemote dispatches by transport: http/sse uses JSON-RPC over HTTP, stdio uses a subprocess.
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
	// Handle SSE responses: take the last data: line.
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
	// initialize handshake (id=1), then send the initialized notification.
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
