package a2a

import "encoding/json"

// JSONRPCRequest is a JSON-RPC 2.0 request
type JSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// JSONRPCResponse is a JSON-RPC 2.0 response
type JSONRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError   `json:"error,omitempty"`
}

// JSONRPCError is a JSON-RPC 2.0 error
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// AgentMetadata is agent metadata (/.well-known/agent.json)
type AgentMetadata struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Version      string   `json:"version"`
	Capabilities []string `json:"capabilities"`
	Endpoint     string   `json:"endpoint"`
}

// Task is an A2A task
type Task struct {
	ID     string         `json:"id"`
	Status string         `json:"status"` // pending / working / completed / failed / canceled
	Input  map[string]any `json:"input,omitempty"`
	Output map[string]any `json:"output,omitempty"`
	Error  string         `json:"error,omitempty"`
}

// SendTaskParams are the tasks/send params
type SendTaskParams struct {
	Message map[string]any `json:"message"`
}

// GetTaskParams are the tasks/get params
type GetTaskParams struct {
	TaskID string `json:"task_id"`
}

// CancelTaskParams are the tasks/cancel params
type CancelTaskParams struct {
	TaskID string `json:"task_id"`
}

// Error codes
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// A2A method names
const (
	MethodTaskSend   = "tasks/send"
	MethodTaskGet    = "tasks/get"
	MethodTaskCancel = "tasks/cancel"
)
