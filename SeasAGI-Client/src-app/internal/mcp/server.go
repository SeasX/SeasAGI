package mcp

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
)

// TransportType is the MCP transport type.
type TransportType string

const (
	TransportStdio TransportType = "stdio"
	TransportSSE   TransportType = "sse"
)

// builtinServer is the catalog server name for built-in tools.
const builtinServer = "builtin"

// maxAuditLog caps the in-memory audit log so long-running sessions do not grow unbounded.
const maxAuditLog = 200

// GatewayServer is the SeasAGI MCP Server — provides the MCP protocol interface.
type GatewayServer struct {
	mu         sync.RWMutex
	tools      map[string]MCPTool
	auditLog   []AuditEntry
	dataSource DataSource
	// catalog deduplicates built-in tools; router adds whitelist enforcement and
	// per-tool statistics at the call entry point.
	catalog *ToolCatalog
	router  *Router
}

// AuditEntry is an audit log entry.
type AuditEntry struct {
	ToolName  string      `json:"tool_name"`
	Args      interface{} `json:"args"`
	Success   bool        `json:"success"`
	Error     string      `json:"error,omitempty"`
	Timestamp string      `json:"timestamp"`
}

// NewGatewayServer creates an MCP Server.
func NewGatewayServer() *GatewayServer {
	catalog := NewToolCatalog()
	server := &GatewayServer{
		tools:    make(map[string]MCPTool),
		auditLog: make([]AuditEntry, 0),
		catalog:  catalog,
		// Built-in tools are exposed through MCP itself, so dynamic discovery is
		// always available; whitelist enforcement stays opt-in via SetWhitelist.
		router: NewRouter(catalog, NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true})),
	}
	server.registerBuiltinTools()
	return server
}

// ToolCatalog exposes the deduplicated catalog of built-in tools.
func (s *GatewayServer) ToolCatalog() *ToolCatalog {
	return s.catalog
}

// Router exposes the tool governance router (whitelist and statistics).
func (s *GatewayServer) Router() *Router {
	return s.router
}

// SetDataSource injects the desktop-side real data source; without it, tools that depend on data return an explicit error.
func (s *GatewayServer) SetDataSource(ds DataSource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dataSource = ds
}

// RegisterTool registers a tool and records it in the tool catalog (deduplicated).
func (s *GatewayServer) RegisterTool(tool MCPTool) {
	s.mu.Lock()
	s.tools[tool.Name] = tool
	s.mu.Unlock()

	if s.catalog == nil {
		return
	}
	var schema json.RawMessage
	if tool.InputSchema != nil {
		if raw, err := json.Marshal(tool.InputSchema); err == nil {
			schema = raw
		}
	}
	s.catalog.Register(builtinServer, UpstreamTool{
		Name:        tool.Name,
		Description: tool.Description,
		InputSchema: schema,
	})
}

// GetTool retrieves a tool.
func (s *GatewayServer) GetTool(name string) (MCPTool, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tool, ok := s.tools[name]
	return tool, ok
}

// ListTools lists all tools.
func (s *GatewayServer) ListTools() []MCPTool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]MCPTool, 0, len(s.tools))
	for _, tool := range s.tools {
		result = append(result, tool)
	}
	return result
}

// CallTool invokes a tool (with audit logging).
func (s *GatewayServer) CallTool(name string, args map[string]interface{}) (interface{}, error) {
	s.mu.Lock()

	tool, ok := s.tools[name]
	if !ok {
		s.mu.Unlock()
		s.addAudit(name, args, false, fmt.Sprintf("tool not found: %s", name))
		return nil, fmt.Errorf("tool not found: %s", name)
	}
	s.mu.Unlock()

	var result interface{}
	invoke := func() error {
		var callErr error
		result, callErr = tool.Handler(args)
		return callErr
	}

	var err error
	if s.router != nil {
		// Whitelist enforcement (opt-in) and per-tool stats at the call entry.
		err = s.router.CallTool(builtinServer, name, invoke)
	} else {
		err = invoke()
	}

	s.mu.Lock()
	if err != nil {
		s.addAudit(name, args, false, err.Error())
	} else {
		s.addAudit(name, args, true, "")
	}
	s.mu.Unlock()

	return result, err
}

// addAudit appends an audit log entry, keeping only the most recent maxAuditLog entries.
func (s *GatewayServer) addAudit(toolName string, args interface{}, success bool, errMsg string) {
	s.auditLog = append(s.auditLog, AuditEntry{
		ToolName:  toolName,
		Args:      args,
		Success:   success,
		Error:     errMsg,
		Timestamp: nowFormatted(),
	})
	if len(s.auditLog) > maxAuditLog {
		s.auditLog = s.auditLog[len(s.auditLog)-maxAuditLog:]
	}
}

// GetAuditLog returns the audit log.
func (s *GatewayServer) GetAuditLog() []AuditEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]AuditEntry, len(s.auditLog))
	copy(result, s.auditLog)
	return result
}

// HandleStdio handles JSON-RPC requests over stdio transport.
func (s *GatewayServer) HandleStdio(input io.Reader, output io.Writer) error {
	decoder := json.NewDecoder(input)
	encoder := json.NewEncoder(output)

	for {
		var request map[string]interface{}
		if err := decoder.Decode(&request); err != nil {
			if err == io.EOF {
				return nil
			}
			continue
		}

		response := s.handleJSONRPC(request)
		if err := encoder.Encode(response); err != nil {
			return err
		}
	}
}

// handleJSONRPC handles a JSON-RPC request.
func (s *GatewayServer) handleJSONRPC(request map[string]interface{}) map[string]interface{} {
	method, _ := request["method"].(string)
	id := request["id"]

	switch method {
	case "initialize":
		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]interface{}{
				"protocolVersion": "2024-11-05",
				"serverInfo": map[string]interface{}{
					"name":    "seasagi-mcp",
					"version": "1.0.0",
				},
			},
		}

	case "tools/list":
		tools := s.ListTools()
		toolList := make([]map[string]interface{}, 0, len(tools))
		for _, tool := range tools {
			toolList = append(toolList, map[string]interface{}{
				"name":        tool.Name,
				"description": tool.Description,
				"inputSchema": tool.InputSchema,
			})
		}
		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]interface{}{
				"tools": toolList,
			},
		}

	case "tools/call":
		params, _ := request["params"].(map[string]interface{})
		toolName, _ := params["name"].(string)
		args, _ := params["arguments"].(map[string]interface{})

		result, err := s.CallTool(toolName, args)
		if err != nil {
			return map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      id,
				"error": map[string]interface{}{
					"code":    -32603,
					"message": err.Error(),
				},
			}
		}

		// The structured result must be serialized to valid JSON: %v outputs Go map text (map[...]), which an MCP client cannot parse.
		payload, mErr := json.Marshal(result)
		if mErr != nil {
			payload = []byte(fmt.Sprintf(`{"error":%q}`, mErr.Error()))
		}
		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"result": map[string]interface{}{
				"content": []map[string]interface{}{
					{
						"type": "text",
						"text": string(payload),
					},
				},
			},
		}

	default:
		return map[string]interface{}{
			"jsonrpc": "2.0",
			"id":      id,
			"error": map[string]interface{}{
				"code":    -32601,
				"message": "method not found: " + method,
			},
		}
	}
}

// nowFormatted returns the current UTC timestamp in RFC3339 format.
func nowFormatted() string {
	return time.Now().UTC().Format(time.RFC3339)
}
