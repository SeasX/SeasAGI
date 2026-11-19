package a2a

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// Handler handles A2A requests
type Handler struct {
	mu    sync.Mutex
	tasks map[string]*Task
}

// NewHandler creates an A2A handler
func NewHandler() *Handler {
	return &Handler{tasks: make(map[string]*Task)}
}

// HandleJSONRPC handles a JSON-RPC request
func (h *Handler) HandleJSONRPC(req *JSONRPCRequest) *JSONRPCResponse {
	switch req.Method {
	case MethodTaskSend:
		return h.handleTaskSend(req)
	case MethodTaskGet:
		return h.handleTaskGet(req)
	case MethodTaskCancel:
		return h.handleTaskCancel(req)
	default:
		return errorResponse(req.ID, CodeMethodNotFound, "method not found: "+req.Method, nil)
	}
}

// handleTaskSend handles tasks/send
func (h *Handler) handleTaskSend(req *JSONRPCRequest) *JSONRPCResponse {
	var params SendTaskParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid params: "+err.Error(), nil)
	}

	task := &Task{
		ID:     generateTaskID(),
		Status: "completed",
		Input:  params.Message,
		Output: map[string]any{
			"response": "Task processed successfully",
			"time":     time.Now().Format(time.RFC3339),
		},
	}

	h.mu.Lock()
	h.tasks[task.ID] = task
	h.mu.Unlock()

	result, _ := json.Marshal(task)
	return successResponse(req.ID, result)
}

// handleTaskGet handles tasks/get
func (h *Handler) handleTaskGet(req *JSONRPCRequest) *JSONRPCResponse {
	var params GetTaskParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid params: "+err.Error(), nil)
	}

	h.mu.Lock()
	task, ok := h.tasks[params.TaskID]
	h.mu.Unlock()

	if !ok {
		return errorResponse(req.ID, CodeInvalidParams, "task not found: "+params.TaskID, nil)
	}

	result, _ := json.Marshal(task)
	return successResponse(req.ID, result)
}

// handleTaskCancel handles tasks/cancel
func (h *Handler) handleTaskCancel(req *JSONRPCRequest) *JSONRPCResponse {
	var params CancelTaskParams
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, CodeInvalidParams, "invalid params: "+err.Error(), nil)
	}

	h.mu.Lock()
	task, ok := h.tasks[params.TaskID]
	if ok {
		task.Status = "canceled"
	}
	h.mu.Unlock()

	if !ok {
		return errorResponse(req.ID, CodeInvalidParams, "task not found: "+params.TaskID, nil)
	}

	result, _ := json.Marshal(task)
	return successResponse(req.ID, result)
}

// GetAgentMetadata returns the agent metadata
func GetAgentMetadata(endpoint string) AgentMetadata {
	return AgentMetadata{
		Name:         "SeasAGI Agent",
		Description:  "SeasAGI A2A Agent — LLM API gateway with smart routing",
		Version:      "1.0.0",
		Capabilities: []string{"tasks/send", "tasks/get", "tasks/cancel", "streaming"},
		Endpoint:     endpoint,
	}
}

// successResponse creates a success response
func successResponse(id any, result json.RawMessage) *JSONRPCResponse {
	return &JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

// errorResponse creates an error response
func errorResponse(id any, code int, message string, data any) *JSONRPCResponse {
	return &JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &JSONRPCError{Code: code, Message: message, Data: data},
	}
}

// generateTaskID generates a task ID
func generateTaskID() string {
	return fmt.Sprintf("task_%d", time.Now().UnixNano())
}
