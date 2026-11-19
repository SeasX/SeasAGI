package protocol

import "encoding/json"

// ResponsesRequest is the OpenAI Responses API request format
type ResponsesRequest struct {
	Model              string          `json:"model"`
	Input              json.RawMessage `json:"input"` // string | []ResponseInputItem
	Instructions       string          `json:"instructions,omitempty"`
	Stream             bool            `json:"stream,omitempty"`
	Temperature        *float64        `json:"temperature,omitempty"`
	MaxOutputTokens    *int            `json:"max_output_tokens,omitempty"`
	TopP               *float64        `json:"top_p,omitempty"`
	Tools              []any           `json:"tools,omitempty"`
	PreviousResponseID string          `json:"previous_response_id,omitempty"`
}

// ResponseInputItem is a Responses API input item
type ResponseInputItem struct {
	Type    string `json:"type"`
	Role    string `json:"role,omitempty"`
	Content any    `json:"content,omitempty"`
}

// ResponseOutputItem is a Responses API output item
//
// function_call items use CallID/Name/Arguments; message items use Role/Content.
type ResponseOutputItem struct {
	Type      string `json:"type"`
	ID        string `json:"id,omitempty"`
	Role      string `json:"role,omitempty"`
	Status    string `json:"status,omitempty"`
	Content   any    `json:"content,omitempty"`
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// ResponsesUsage Responses API usage
type ResponsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

// ResponsesResponse is the OpenAI Responses API response format
type ResponsesResponse struct {
	ID        string               `json:"id"`
	Object    string               `json:"object"` // "response"
	Status    string               `json:"status"` // "completed"
	Model     string               `json:"model"`
	Output    []ResponseOutputItem `json:"output"`
	Usage     ResponsesUsage       `json:"usage"`
	CreatedAt int64                `json:"created_at"`
}

// IsResponsesRequest checks whether the request is a Responses API request
func IsResponsesRequest(body map[string]any) bool {
	if body == nil {
		return false
	}
	_, hasInput := body["input"]
	return hasInput
}

// ParseResponsesRequest parses a Responses API request from a JSON body
func ParseResponsesRequest(body []byte) (*ResponsesRequest, error) {
	var req ResponsesRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, err
	}
	return &req, nil
}
