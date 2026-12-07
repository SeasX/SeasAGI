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

// mcpCallTimeout is the upper bound of a single tool call, preventing a permanent hang when the subprocess or upstream is unresponsive.
const mcpCallTimeout = 30 * time.Second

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

	// catalog holds deduplicated discovered tools; router adds the optional
	// whitelist, capability negotiation and per-tool statistics on top.
	catalog *ToolCatalog
	router  *Router
	// dynamicDiscovery mirrors the client capability. Only when the client
	// declares dynamic discovery do calls go through the router; otherwise the
	// legacy direct path is used.
	dynamicDiscovery bool
}

// NewManager creates an upstream MCP manager.
func NewManager() *Manager {
	catalog := NewToolCatalog()
	return &Manager{
		toolCache: make(map[string][]UpstreamTool),
		maxLog:    200,
		client: &http.Client{
			Timeout: 20 * time.Second,
			// Do not follow redirects: the MCP Server address comes from user config, avoiding 30x taking the request to another host.
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		catalog: catalog,
		router:  NewRouter(catalog, NewCapabilityNegotiator(ClientCapabilities{})),
	}
}

// ToolCatalog exposes the deduplicated catalog of discovered upstream tools.
func (m *Manager) ToolCatalog() *ToolCatalog {
	return m.catalog
}

// Router exposes the tool governance router (whitelist and statistics).
func (m *Manager) Router() *Router {
	return m.router
}

// SetClientCapabilities toggles the optional router path. With dynamic
// discovery disabled, tool calls keep using the legacy direct path.
func (m *Manager) SetClientCapabilities(caps ClientCapabilities) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dynamicDiscovery = caps.DynamicDiscovery
	m.router.SetCapabilities(caps)
}

// SetServers replaces the upstream MCP Server list and clears the tool cache only when the list actually changed.
func (m *Manager) SetServers(servers []MCPServer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Keep the tool cache when the config is unchanged: it was previously cleared before every request injection, causing frequent repeated tools/list.
	if a, err1 := json.Marshal(m.servers); err1 == nil {
		if b, err2 := json.Marshal(servers); err2 == nil && bytes.Equal(a, b) {
			return
		}
	}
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
	// Add a call timeout uniformly: the stdio path previously used context.Background(), so a subprocess producing no output blocked forever.
	ctx, cancel := context.WithTimeout(ctx, mcpCallTimeout)
	defer cancel()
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

	m.mu.Lock()
	dynamicDiscovery := m.dynamicDiscovery
	m.mu.Unlock()

	start := time.Now()
	var result json.RawMessage
	invoke := func() error {
		params, _ := json.Marshal(map[string]any{"name": toolName, "arguments": rawOrEmpty(args)})
		var callErr error
		result, callErr = m.callRemote(ctx, *target, "tools/call", params)
		return callErr
	}

	var err error
	if dynamicDiscovery {
		// Whitelist authorization and execution stats come from the router.
		err = m.router.CallTool(serverName, toolName, invoke)
	} else {
		err = invoke()
	}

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
	// Register discovered tools into the catalog; duplicates are ignored.
	for _, tool := range payload.Tools {
		m.catalog.Register(srv.Name, tool)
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

// stdioProcess abstracts a spawned stdio MCP transport so tests can substitute an
// in-memory pipe transport. The production implementation wraps *exec.Cmd.
type stdioProcess interface {
	stdin() io.WriteCloser
	stdout() io.Reader
	close()
}

// startStdioProcess spawns the stdio transport for srv. It is a package-level
// variable so tests can swap in an in-memory transport; production keeps the
// exec-backed behavior.
var startStdioProcess = startExecStdioProcess

type execStdioProcess struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out io.Reader
}

func (p *execStdioProcess) stdin() io.WriteCloser { return p.in }
func (p *execStdioProcess) stdout() io.Reader     { return p.out }
func (p *execStdioProcess) close() {
	_ = p.in.Close()
	_ = p.cmd.Process.Kill()
	_, _ = p.cmd.Process.Wait()
}

func startExecStdioProcess(ctx context.Context, srv MCPServer) (stdioProcess, error) {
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
	return &execStdioProcess{cmd: cmd, in: stdin, out: stdout}, nil
}

func (m *Manager) callStdio(ctx context.Context, srv MCPServer, method string, params json.RawMessage) (json.RawMessage, error) {
	if strings.TrimSpace(srv.Command) == "" {
		return nil, fmt.Errorf("mcp server %q requires command for stdio transport", srv.Name)
	}
	proc, err := startStdioProcess(ctx, srv)
	if err != nil {
		return nil, err
	}
	defer proc.close()

	reader := bufio.NewReader(proc.stdout())
	write := func(id int, method string, params json.RawMessage) error {
		line, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0", "id": id, "method": method, "params": rawOrEmpty(params),
		})
		_, err := proc.stdin().Write(append(line, '\n'))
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
	if _, err := proc.stdin().Write(append(notif, '\n')); err != nil {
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
