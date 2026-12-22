package providers

// PX-16 iteration 17 (2026-12-20): Gemini Code Assist and
// Antigravity subscription calls.
//
// A Gemini subscription token does not work against the public
// generativelanguage endpoint the way an AI Studio key does. The
// subscription backends live on the Code Assist host
// (cloudcode-pa.googleapis.com) behind the v1internal API, and
// every call is an envelope around the plain Gemini request:
//
//	POST https://cloudcode-pa.googleapis.com/v1internal:generateContent
//	POST https://cloudcode-pa.googleapis.com/v1internal:streamGenerateContent?alt=sse
//
//	Gemini flavor:      {"model": ..., "project": ..., "request": {...}}
//	Antigravity flavor: {"project": ..., "requestId": "agent-<uuid>",
//	                     "userAgent": "antigravity",
//	                     "requestType": "agent", "model": ...,
//	                     "request": {...}}
//
// Responses wrap the real Gemini response in a "response" field,
// which is unwrapped before the standard Gemini translators run.
// The envelope shapes and header sets were cross-checked against
// the sub2api gateway sources on 2026-12-20.
//
// Detection is OAuth-mode only and deliberately redundant, like
// the Codex adapter: the login bindings stamp subscription_vendor
// and store the discovered project id on the channel, and either
// signal is enough. A Gemini channel with neither project id is a
// personal (Google One) account: it stays on the standard endpoint
// and only the auth header changes (Bearer instead of
// x-goog-api-key); see GeminiExecutor.
//
// Not covered yet: ListModels for these channels still uses the
// standard endpoint; quota-window probing is iteration 19.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/google/uuid"
)

const (
	// CodeAssistProjectConfigKey is where the Gemini login binding
	// stores the project discovered via loadCodeAssist.
	CodeAssistProjectConfigKey = "code_assist_project_id"
	// AntigravityProjectConfigKey is the Antigravity twin.
	AntigravityProjectConfigKey = "antigravity_project_id"

	SubscriptionVendorGemini      = "gemini"
	SubscriptionVendorAntigravity = "antigravity"

	cloudCodeFlavorGemini      = "gemini"
	cloudCodeFlavorAntigravity = "antigravity"

	// geminiCLIUserAgent mirrors the value verified gateways send
	// to the Code Assist host; the upstream accepts it as-is.
	geminiCLIUserAgent = "GeminiCLI/0.1.5 (Windows; AMD64)"
)

// cloudCodeBaseURL is a var so tests can point the adapter at a
// local server.
var cloudCodeBaseURL = "https://cloudcode-pa.googleapis.com"

// cloudCodeFlavorOf reports which subscription flavor a channel
// belongs to and which project its calls must carry. ok is false
// for anything that is not a Code Assist / Antigravity
// subscription call.
func cloudCodeFlavorOf(config *ProviderConfig) (flavor, project string, ok bool) {
	if config == nil || config.CredentialMode != CredentialModeOAuth {
		return "", "", false
	}
	psc := config.ProviderSpecificConfig
	vendor := strings.ToLower(strings.TrimSpace(psc[SubscriptionVendorConfigKey]))
	if vendor == SubscriptionVendorAntigravity || strings.TrimSpace(psc[AntigravityProjectConfigKey]) != "" {
		return cloudCodeFlavorAntigravity, strings.TrimSpace(psc[AntigravityProjectConfigKey]), true
	}
	if project = strings.TrimSpace(psc[CodeAssistProjectConfigKey]); project != "" {
		return cloudCodeFlavorGemini, project, true
	}
	return "", "", false
}

// isCloudCodeSubscriptionChannel is the OpenAIExecutor dispatch
// check: Antigravity channels created as OpenAI-compatible land
// there instead of in the Gemini executor.
func isCloudCodeSubscriptionChannel(config *ProviderConfig) bool {
	_, _, ok := cloudCodeFlavorOf(config)
	return ok
}

// cloudCodeChatCompletions runs one chat completion against the
// Code Assist host in the flavor the channel was detected as.
func cloudCodeChatCompletions(ctx context.Context, config *ProviderConfig, req *UpstreamRequest) (*UpstreamResponse, error) {
	flavor, project, ok := cloudCodeFlavorOf(config)
	if !ok {
		return nil, &ProviderError{Type: "configuration_error", Message: "not a Code Assist subscription channel"}
	}
	if project == "" {
		// The backend rejects project-less envelopes; fail here
		// with a message that names the actual problem instead of
		// forwarding an opaque upstream 400.
		return nil, &ProviderError{Type: "configuration_error", Message: "subscription channel has no Code Assist project id; sign in again so project discovery can run"}
	}
	client := sharedHTTPClient

	inner := protocol.CanonicalToGemini(&protocol.CanonicalRequest{
		Model:    req.Model,
		Messages: req.Messages,
		Stream:   req.Stream,
		Extra:    req.Extra,
	})

	envelope := map[string]any{
		"model":   req.Model,
		"project": project,
		"request": inner,
	}
	userAgent := geminiCLIUserAgent
	if flavor == cloudCodeFlavorAntigravity {
		envelope["requestId"] = "agent-" + uuid.NewString()
		envelope["userAgent"] = "antigravity"
		envelope["requestType"] = "agent"
		userAgent = AntigravityUserAgent()
	}

	bodyReader, contentType, err := encodeJSONBody(envelope)
	if err != nil {
		return nil, err
	}

	action := "generateContent"
	query := ""
	if req.Stream {
		action = "streamGenerateContent"
		query = "?alt=sse"
	}
	endpoint := fmt.Sprintf("%s/v1internal:%s%s", strings.TrimRight(cloudCodeBaseURL, "/"), action, query)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", contentType)
	httpReq.Header.Set("Authorization", "Bearer "+config.APIKey)
	httpReq.Header.Set("User-Agent", userAgent)
	forwardProviderHeaders(httpReq, config.ProviderSpecificConfig, "header.")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, classifyError(err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return nil, classifyStatusError(resp.StatusCode, resp.Body)
	}

	if req.Stream {
		translatedBody, headers := translateGeminiStream(unwrapCloudCodeStream(resp.Body), req.Model)
		return &UpstreamResponse{
			Status:  http.StatusOK,
			Headers: headers,
			Body:    translatedBody,
		}, nil
	}

	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, classifyError(err)
	}
	translatedBody, headers, err := translateGeminiResponse(io.NopCloser(bytes.NewReader(unwrapCloudCodeResponse(raw))), req.Model)
	if err != nil {
		return nil, err
	}
	return &UpstreamResponse{
		Status:  http.StatusOK,
		Headers: headers,
		Body:    translatedBody,
	}, nil
}

// unwrapCloudCodeResponse extracts the "response" payload from a
// v1internal reply. Bodies without the wrapper (an upstream error
// shape, or a future API change) pass through untouched.
func unwrapCloudCodeResponse(raw []byte) []byte {
	var envelope struct {
		Response json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || len(envelope.Response) == 0 {
		return raw
	}
	return envelope.Response
}

// unwrapCloudCodeStream rewrites a v1internal SSE stream into the
// plain Gemini SSE shape translateGeminiStream consumes: every
// data payload loses its envelope. Non-data lines and payloads
// without a "response" field pass through unchanged.
func unwrapCloudCodeStream(body io.ReadCloser) io.ReadCloser {
	reader, writer := io.Pipe()
	go func() {
		defer body.Close()
		defer writer.Close()
		scanner := bufio.NewScanner(body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "data:") {
				payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if payload != "" && payload != "[DONE]" {
					line = "data: " + string(unwrapCloudCodeResponse([]byte(payload)))
				}
			}
			if _, err := io.WriteString(writer, line+"\n"); err != nil {
				return
			}
		}
	}()
	return reader
}
