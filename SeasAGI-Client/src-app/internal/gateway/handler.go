package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/logs"
	"github.com/SeasAGI/SeasAGI-Client/internal/plugin"
	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
	"github.com/SeasAGI/SeasAGI-Client/internal/providers"
	"github.com/SeasAGI/SeasAGI-Client/internal/responses"
	"github.com/SeasAGI/SeasAGI-Client/internal/routing"
	"github.com/SeasAGI/SeasAGI-Client/internal/rtk"
)

func (s *Service) handleListModels(w http.ResponseWriter, r *http.Request) {
	if !s.validateToken(r) {
		writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
		return
	}

	channels, _ := s.configSvc.ListChannels()
	seen := map[string]struct{}{}
	endpoints := map[string][]string{}
	order := make([]string, 0)
	owner := map[string]string{}
	for _, ch := range channels {
		for _, model := range ch.Models {
			if _, exists := seen[model]; !exists {
				seen[model] = struct{}{}
				owner[model] = ch.ProviderType
				order = append(order, model)
			}
			for _, ep := range endpointsForModalities(ch.SupportedModalities) {
				endpoints[model] = appendUnique(endpoints[model], ep)
			}
		}
	}

	// Optional filter by endpoint: /v1/models?endpoint=/v1/rerank
	filter := strings.TrimSpace(r.URL.Query().Get("endpoint"))
	data := make([]map[string]any, 0, len(order))
	for _, model := range order {
		eps := endpoints[model]
		if len(eps) == 0 {
			eps = []string{"/v1/chat/completions"}
		}
		if filter != "" && !containsString(eps, filter) {
			continue
		}
		data = append(data, map[string]any{
			"id":        model,
			"object":    "model",
			"owned_by":  owner[model],
			"endpoints": eps,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   data,
	})
}

// endpointsForModalities maps the modalities declared by a channel to public endpoints (ENH-8 T4).
func endpointsForModalities(modalities []string) []string {
	out := make([]string, 0, 6)
	for _, m := range modalities {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case "chat":
			for _, ep := range []string{"/v1/chat/completions", "/v1/messages", "/v1/responses", "/v1beta"} {
				out = appendUnique(out, ep)
			}
		case "embeddings":
			out = appendUnique(out, "/v1/embeddings")
		case "image":
			out = appendUnique(out, "/v1/images/generations")
		case "tts":
			out = appendUnique(out, "/v1/audio/speech")
		case "stt":
			out = appendUnique(out, "/v1/audio/transcriptions")
		case "rerank":
			out = appendUnique(out, "/v1/rerank")
		}
	}
	return out
}

func appendUnique(list []string, v string) []string {
	for _, item := range list {
		if item == v {
			return list
		}
	}
	return append(list, v)
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func (s *Service) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	s.handleChat(w, r, "")
}

// handleAnthropicMessages handles the Anthropic Messages API (/v1/messages). Intercepted SDKs
// such as Claude Code use this protocol; the gateway parses requests with Anthropic semantics and converts responses back to this protocol.
func (s *Service) handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	s.handleChat(w, r, protocol.FormatAnthropic)
}

// handleResponses handles the OpenAI Responses API (/v1/responses). Intercepted tools
// such as Codex use this protocol.
func (s *Service) handleResponses(w http.ResponseWriter, r *http.Request) {
	s.handleChat(w, r, protocol.FormatOpenAIResponses)
}

// geminiPathCtxKey carries the model and action parsed from /v1beta/models/{model}:{action}.
type geminiPathCtxKey struct{}

type geminiPathInfo struct {
	Model  string
	Action string
}

// handleGemini handles Gemini / AI Studio native paths (/v1beta/models/*),
// for intercepted Gemini SDKs to forward via subscription authorization.
// Gemini native requests put the model in the URL (the body usually has no model); here the path is parsed first and injected into the payload.
func (s *Service) handleGemini(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "only generateContent/streamGenerateContent are supported")
		return
	}
	model, action := protocol.ParseGeminiPath(r.URL.Path)
	if model == "" {
		writeJSONError(w, http.StatusBadRequest, "model is required: /v1beta/models/{model}:generateContent")
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), geminiPathCtxKey{}, geminiPathInfo{Model: model, Action: action}))
	s.handleChat(w, r, protocol.FormatGemini)
}

// handleChat is the chat completion main chain. When forcedSourceFormat is empty, the protocol is auto-detected from the request body;
// when non-empty, it parses with the specified protocol (for the /v1/messages and /v1/responses dedicated routes).
func (s *Service) handleChat(w http.ResponseWriter, r *http.Request, forcedSourceFormat protocol.Format) {
	authorized := s.validateToken(r)
	if !authorized {
		// The A-side node entry has already verified the HMAC signature in NodeProxy, so no local access token is needed.
		if v, _ := r.Context().Value(nodeAuthCtxKey{}).(bool); !v {
			writeJSONError(w, http.StatusUnauthorized, "Invalid access token")
			return
		}
	}

	// Inject the caller's request headers into the context so Grant forwarding can pass through protocol version headers (anthropic-version, etc.).
	r = r.WithContext(context.WithValue(r.Context(), grantHeaderCtxKey{}, r.Header))

	// Request-level rate limit pre-check: monthly cost hard limit / RPM / TPM / min interval / global concurrency.
	release, allowed := s.checkRateLimits(w)
	if !allowed {
		return
	}
	defer release()

	// DLP (Data Loss Prevention): content governance is performed below -- first run prompt injection detection
	// on the original content, then mask PII/DLP in messages as needed (PII, PEM private key blocks, secret assignment lines)
	// to prevent sensitive information from leaking to third-party LLMs.

	// Request body limit: return 413 directly when exceeded, avoiding memory amplification from unbounded reads (CL-13).
	bodyBytes, ok := readLimitedBody(w, r, maxJSONRequestBody)
	if !ok {
		return
	}

	var rawBody map[string]any
	_ = json.Unmarshal(bodyBytes, &rawBody)

	// P1-5 Responses: resolve the continuation id early; background requests enter the local background task queue.
	prevResponseID := ""
	if forcedSourceFormat == protocol.FormatOpenAIResponses && rawBody != nil {
		if prev, _ := rawBody["previous_response_id"].(string); strings.TrimSpace(prev) != "" {
			prevResponseID = strings.TrimSpace(prev)
		}
		if background, _ := rawBody["background"].(bool); background {
			s.handleBackgroundResponse(w, r, rawBody)
			return
		}
	}

	// Gemini native requests put the model in the URL path, and the body usually has no model:
	// inject it and then go through the unified parsing chain, otherwise it will always be 400 (P0-10).
	if info, ok := r.Context().Value(geminiPathCtxKey{}).(geminiPathInfo); ok && info.Model != "" {
		if rawBody == nil {
			rawBody = map[string]any{}
		}
		if m, _ := rawBody["model"].(string); strings.TrimSpace(m) == "" {
			rawBody["model"] = info.Model
		}
		if info.Action == "streamGenerateContent" {
			rawBody["stream"] = true
		}
		if remarshaled, mErr := json.Marshal(rawBody); mErr == nil {
			bodyBytes = remarshaled
		}
	}

	// ENH-9 T1: when the request explicitly declares X-SeasAGI-MCP: 1, inject the upstream MCP tools into tools
	// under the server__tool namespace; requests without the declaration keep the original behavior.
	if rawBody != nil && r.Header.Get("X-SeasAGI-MCP") == "1" {
		if tools := s.mcpTools(); len(tools) > 0 {
			existing, _ := rawBody["tools"].([]any)
			for _, tool := range tools {
				existing = append(existing, tool)
			}
			rawBody["tools"] = existing
			if remarshaled, mErr := json.Marshal(rawBody); mErr == nil {
				bodyBytes = remarshaled
			}
		}
	}

	// Masking rewrites messages in rawBody in place; after a hit, re-serialize the request body to ensure both the BYOK and
	// Grant relay forwarding paths receive the masked content.
	secCfg := s.configSvc.GetSecurityConfig()
	injection := injectionFinding{}
	maskedHits := 0
	if rawBody != nil {
		injection, maskedHits = s.security.governRequestBody(secCfg, rawBody)
		if maskedHits > 0 {
			if remarshaled, mErr := json.Marshal(rawBody); mErr == nil {
				bodyBytes = remarshaled
			}
			logging.Warningf("PII/DLP masked %d content block(s) in chat request", maskedHits)
		}
	}

	// Plugin onRequest Hook: runs after DLP and before protocol parsing.
	// A plugin may rewrite the request body (e.g. append a system prompt) or block the request outright with a custom response.
	if s.pluginRegistry != nil && rawBody != nil {
		hookModel, _ := rawBody["model"].(string)
		hookCtx := &plugin.PluginContext{
			RequestID: fmt.Sprintf("req_%d", time.Now().UnixNano()),
			Body:      rawBody,
			Model:     hookModel,
			Metadata:  map[string]interface{}{},
		}
		if result := s.pluginRegistry.RunOnRequest(hookCtx); result != nil {
			if result.Blocked {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_ = json.NewEncoder(w).Encode(result.Response)
				return
			}
			// Only map-form body rewrites are accepted; any other type keeps the original request to avoid breaking protocol parsing.
			if body, ok := result.Body.(map[string]any); ok && body != nil {
				if remarshaled, mErr := json.Marshal(body); mErr == nil {
					rawBody = body
					bodyBytes = remarshaled
				}
			}
		}
	}

	req, err := func() (*protocol.CanonicalRequest, error) {
		if forcedSourceFormat == "" {
			return protocol.ParseRequest(bodyBytes)
		}
		return protocol.ParseRequestAs(bodyBytes, forcedSourceFormat)
	}()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Capture response usage in a bypass path (status code/TTFT/token/rate limit) without affecting the original response semantics.
	capture := newUsageCapture(w, req.Stream)
	if req.Stream && s.security != nil && s.security.streamToolCallGuardEnabled(secCfg) {
		// ENH-5: hold streamed tool-call deltas until the PII/DLP verdict is known.
		capture.setStreamGuard(func(args string) bool {
			return s.security.toolCallArgsBlocked(secCfg, args)
		})
	}
	w = capture

	req.Messages = flattenMessagesContent(req.Messages)

	// ENH-6: response cache. Only non-streaming text chat is cached; sensitive requests (PII/injection/entity hit),
	// multimodal, and streaming requests never read or write the cache. Tool schemas are fingerprint-keyed (MAG-8).
	// On a hit, write back directly and mark the response header.
	cacheKey, cacheable := s.cacheKeyFor(r, req, rawBody, req.Model, maskedHits > 0 || injection.Detected || injection.EntityHits > 0)
	if cacheable {
		w.Header().Set("X-SeasAGI-Cache", "miss")
		if cached, hit := s.cacheLookup(cacheKey, req.Model); hit {
			w.Header().Set("X-SeasAGI-Cache", "hit")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(cached)
			// Cache hits are also written to the request log and local usage stats, so requests never "disappear" during troubleshooting (a hit incurs no upstream cost).
			_ = s.logSvc.RecordLog(logs.RequestLog{
				RequestID:        fmt.Sprintf("req_%d", time.Now().UnixNano()),
				CreatedAt:        time.Now().UTC().Format(time.RFC3339),
				LogicalModelName: req.Model,
				ChannelID:        "cache",
				UpstreamModel:    "cache",
				Status:           "success",
				HTTPStatus:       http.StatusOK,
			})
			projectID, costCenter := resolveAttribution(r, s.configSvc.GetAttribution())
			capture.recordUsage(s.usageSvc, usageMeta{
				ChannelID:   "cache",
				ChannelName: "Response Cache",
				Model:       req.Model,
				Provider:    "cache",
				Headers:     w.Header(),
				Always:      true,
				ProjectID:   projectID,
				CostCenter:  costCenter,
			})
			return
		}
		defer func() {
			status, _, _, body := capture.usageSnapshot()
			if status < http.StatusBadRequest && len(body) > 0 {
				s.cacheStore(cacheKey, body)
			}
		}()
	}

	cfg := s.configSvc.GetConfig()

	// The original model name issued by the tool (before any rewrite), used for MITM matching and logging.
	requestedModel := req.Model

	if cfg.DefaultComboName != "" && req.Model == cfg.DefaultModel {
		req.Model = cfg.DefaultComboName
	}

	// MITM routing decision: override req.Model after a "rewrite" action is hit (higher priority than the default Combo fallback,
	// consistent with the priority chain "MITM rules > DefaultModel->DefaultComboName").
	mitm := mitmDecision{}
	if cfg.MITMRouting != nil {
		mitm = resolveMITMRoute(r.Header, effectiveMITMRouting(*cfg.MITMRouting), requestedModel)
		// Header consistency check (P2-13): strict mode rejects, lenient mode only warns and allows.
		if mitm.HeaderMismatch {
			if cfg.MITMRouting.SecurityMode == config.MITMSecurityStrict {
				writeJSONError(w, http.StatusForbidden, "MITM header mismatch: target does not match original host")
				return
			}
			logging.Warningf("mitm header mismatch: target=%s host=%s (lenient, passthrough)", mitm.Target, r.Header.Get(config.HeaderMITMHost))
		}
		if mitm.Matched && mitm.GrantID == "" {
			req.Model = mitm.ResolvedTarget
		}
	}

	// Playground direct subscription (R2-3): a Grant explicitly set in the request header is equivalent to MITM hitting a subscription asset.
	if gid := strings.TrimSpace(r.Header.Get(config.HeaderMarketGrant)); gid != "" && !mitm.Matched {
		mitm = mitmDecision{Matched: true, GrantID: gid}
	}

	// P1-2 local semantic routing: applies only when the request model equals the configured alias (default auto);
	// on failure it falls back to the default candidates without blocking the main path. Explicit MITM rules take higher priority.
	semanticApplied := false
	if !mitm.Matched && prevResponseID == "" {
		if policy := s.configSvc.GetSemanticRouting(); policy.Enabled {
			if resolution, applied := s.resolveSemanticModel(r.Context(), &policy, req.Model, req.Messages); applied {
				req.Model = resolution.Model
				semanticApplied = true
				if req.Extra == nil {
					req.Extra = make(map[string]any)
				}
				req.Extra["_semantic_routing"] = resolution.Audit(policy.Alias)
			}
		}
	}

	if rawBody != nil {
		rawBody = protocol.DedupToolsInRequest(rawBody)
		if toolsRaw, ok := rawBody["tools"]; ok {
			if toolsList, ok := toolsRaw.([]any); ok && len(toolsList) > 0 {
				if req.Extra == nil {
					req.Extra = make(map[string]any)
				}
				req.Extra["tools"] = toolsList
			}
		}
	}

	if cfg.CavemanEnabled {
		req.Messages = rtk.CavemanInjectIntoCanonical(req.Messages, true, cfg.CavemanStyle)
	}

	// RTK: compress tool results returned in the request (role=tool) to reduce upstream token consumption
	rtkPipeline := s.currentRTKPipeline()
	if rtkPipeline != nil && rtkPipeline.Enabled {
		req.Messages = rtk.ApplyPipelineToMessages(req.Messages, rtkPipeline)
	}

	// Combo optimization scenario (global): once a scenario is selected, its system prompt is injected into all requests and all model combos;
	// requests without a model / auto requests are routed to the model combo bound to that scenario. Explicit MITM rules take higher priority.
	if scenario, ok := config.ActiveOptimizationScenario(cfg.Optimizations); ok {
		if !mitm.Matched && !semanticApplied && prevResponseID == "" && scenario.ComboName != "" &&
			(requestedModel == "" || requestedModel == cfg.DefaultModel || strings.EqualFold(requestedModel, "auto")) {
			if _, exists := s.configSvc.GetModelCombo(scenario.ComboName); exists {
				req.Model = scenario.ComboName
			} else {
				logging.Warningf("optimization scenario %s: combo %q not found, keep requested model %q",
					scenario.TaskType, scenario.ComboName, req.Model)
			}
		}
		req.Messages = injectScenarioSystemPrompt(req.Messages, scenario.SystemPrompt)
		if req.Extra == nil {
			req.Extra = make(map[string]any)
		}
		req.Extra["_optimization_scenario"] = scenario.TaskType
	}

	// Caveman/RTK only modify the canonical messages; here the modified messages are written back to rawBody and bodyBytes is
	// re-serialized so that both the Grant relay (forwards bodyBytes directly) and Passthrough (forwards rawBody) paths
	// receive the injected/compressed content, in the same manner as the DLP above. Only for the openai-chat source format:
	// gemini/anthropic and other sources use different wire keys, so writing back would introduce illegal fields.
	if rawBody != nil && req.SourceFormat == protocol.FormatOpenAIChat {
		rawBody["messages"] = req.Messages
		if remarshaled, mErr := json.Marshal(rawBody); mErr == nil {
			bodyBytes = remarshaled
		}
	}

	// Extract task_type from request for task-aware routing
	taskType := ""
	if rawBody != nil {
		if tt, ok := rawBody["task_type"].(string); ok {
			taskType = tt
		} else if tools, ok := rawBody["tools"].([]any); ok && len(tools) > 0 {
			taskType = "tools"
		}
	}
	// v0.2.0: scenario-based intent recognition (Fast Path heuristic), driving Combo to adapt routing on demand
	intent := routing.DetectIntent(req.Messages)
	if taskType == "" || taskType == "chat" {
		// Auto-detect task type from message content when not explicitly set
		if intent.TaskType != "chat" {
			taskType = intent.TaskType
		}
	}
	if taskType == "" {
		taskType = "chat"
	}
	// Store task type in extra for downstream use
	if req.Extra == nil {
		req.Extra = make(map[string]any)
	}
	req.Extra["_task_type"] = taskType

	// Extract request-level constraints from the request body
	appliedConstraints := make(map[string]any)
	if rawBody != nil {
		if v, ok := rawBody["max_price"]; ok {
			appliedConstraints["max_price"] = v
		}
		if v, ok := rawBody["max_latency_ms"]; ok {
			appliedConstraints["max_latency_ms"] = v
		}
		if v, ok := rawBody["data_policy"]; ok {
			appliedConstraints["data_policy"] = v
		}
	}
	// Merge the request-level constraints injected by the MITM mapping (explicit rule config takes precedence over the request body).
	if len(mitm.Constraints) > 0 {
		for k, v := range mitm.Constraints {
			appliedConstraints[k] = v
		}
	}

	// Debug injection switch (local Playground only): on a hit, attach _combo_steps/_intent to the non-streaming response
	debugTrace := false
	if rawBody != nil {
		if v, ok := rawBody["_seasagi_debug"].(bool); ok {
			debugTrace = v
			delete(rawBody, "_seasagi_debug") // do not pass through downstream
			// bodyBytes may already contain this field (re-serialized above); refresh it so the Grant relay /
			// passthrough paths do not forward the Playground-only flag to upstream providers.
			if remarshaled, mErr := json.Marshal(rawBody); mErr == nil {
				bodyBytes = remarshaled
			}
		}
	}

	// P1-5 continuation: if a local binding exists, pin the original route and skip semantic routing / default Combo.
	var boundSteps []routing.PlanStep
	if prevResponseID != "" && s.responseBindings != nil {
		if binding, ok := s.responseBindings.Get(prevResponseID); ok {
			if req.Model == "" {
				req.Model = binding.Model
			} else if binding.Model != "" && !strings.EqualFold(binding.Model, req.Model) {
				writeJSONError(w, http.StatusConflict, "previous response model mismatch")
				return
			}
			steps, routeErr := s.resolver.ResolveBoundPlan(binding.ChannelID, binding.UpstreamModel)
			if routeErr != nil {
				writeJSONError(w, http.StatusConflict, "previous response route unavailable")
				return
			}
			boundSteps = steps
		}
	}

	normalizedModel, plan, err := s.resolver.ResolveChatPlan(req.Model, taskType, intent)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(boundSteps) > 0 {
		plan = boundSteps
		normalizedModel = req.Model
	}
	req.Model = normalizedModel

	// The target channel is known; overlay the per-channel rate limit override.
	if len(plan) > 0 && !s.checkChannelRateLimit(w, plan[0].Channel.ChannelID) {
		return
	}

	// Apply request-level constraints to filter candidates
	if len(appliedConstraints) > 0 {
		plan = s.resolver.FilterCandidatesByConstraints(plan, appliedConstraints)
	}

	// MAG-8: only pass prompt-cache TTL hints to providers known to support them.
	// Unknown providers get the upstream default (the ttl hint is removed) so we
	// never send an option an upstream cannot understand.
	if rawBody != nil {
		provider := ""
		if len(plan) > 0 {
			provider = plan[0].Channel.ProviderType
		}
		if sanitizePromptCacheTTL(rawBody, provider) {
			if remarshaled, mErr := json.Marshal(rawBody); mErr == nil {
				bodyBytes = remarshaled
			}
		}
	}

	// Note: needsReasoning cannot be predicted with the "preferred channel" (CL-14) -- when falling back to other providers
	// it would inject the wrong reasoning placeholder/merge reasoning. Recompute after the actually used channel is determined (see usedStep below).
	start := time.Now()
	sessionKey := s.resolver.GetSessionKey(req.Messages)
	status := "failure"
	var errCode *string
	var errMessage *string
	selectedChannelID := ""
	selectedChannelName := ""
	selectedProvider := ""
	selectedUpstreamModel := ""
	var routeSteps []logs.RouteStep
	routeTrace := summarizeRoutePlan(plan)

	// Serialize constraints for logging
	constraintsJSON := ""
	if len(appliedConstraints) > 0 {
		if b, err := json.Marshal(appliedConstraints); err == nil {
			constraintsJSON = string(b)
		}
	}

	defer func() {
		duration := float64(time.Since(start).Milliseconds())
		intentScenario := ""
		if intent != nil {
			intentScenario = intent.Scenario
		}
		// Capture response-side metrics (HTTP code / TTFT / token) into the request log for monitoring and troubleshooting.
		httpStatus, ttftMs, usageObj, _ := capture.usageSnapshot()
		if ttftMs < 0 {
			ttftMs = 0
		}
		var inputTokens, outputTokens int64
		if usageObj != nil {
			inputTokens = tokenValue(usageObj, "prompt_tokens", "input_tokens")
			outputTokens = tokenValue(usageObj, "completion_tokens", "output_tokens")
		}
		// By default, do not persist the request body/prompt; only record a sanitized snapshot of failed requests when the debug switch is explicitly enabled (CL-S13).
		requestPayload := ""
		if status != "success" && rawBody != nil && logging.PayloadLoggingEnabled() {
			requestPayload = logging.ProtectPayloadForLog(rawBody)
		}
		// MITM observability: record the source and rewrite chain only when the request carries the MITM marker.
		mitmTarget, mitmRuleID, mitmRequested, mitmResolved := "", "", "", ""
		if mitm.Intercepted {
			mitmTarget = mitm.Target
			mitmRuleID = mitm.RuleID
			mitmRequested = requestedModel
			mitmResolved = mitm.ResolvedTarget
		}
		_ = s.logSvc.RecordLog(logs.RequestLog{
			RequestID:          fmt.Sprintf("req_%d", time.Now().UnixNano()),
			CreatedAt:          time.Now().UTC().Format(time.RFC3339),
			LogicalModelName:   req.Model,
			ChannelID:          selectedChannelID,
			UpstreamModel:      selectedUpstreamModel,
			RouteTrace:         routeTrace,
			RouteSteps:         routeSteps,
			Status:             status,
			DurationMs:         duration,
			HTTPStatus:         httpStatus,
			TTFTMs:             ttftMs,
			InputTokens:        inputTokens,
			OutputTokens:       outputTokens,
			ErrorCode:          errCode,
			ErrorMessage:       errMessage,
			AppliedConstraints: constraintsJSON,
			IntentScenario:     intentScenario,
			MITMTarget:         mitmTarget,
			MITMRuleID:         mitmRuleID,
			RequestedModel:     mitmRequested,
			ResolvedTarget:     mitmResolved,
			MITMHeaderMismatch: mitm.HeaderMismatch,
			RequestPayload:     requestPayload,
		})
		projectID, costCenter := resolveAttribution(r, s.configSvc.GetAttribution())
		s.recordUsageAndTokens(capture, usageMeta{
			ChannelID:   selectedChannelID,
			ChannelName: selectedChannelName,
			Model:       req.Model,
			Provider:    selectedProvider,
			Headers:     w.Header(),
			Always:      true,
			ProjectID:   projectID,
			CostCenter:  costCenter,
		})

		// P1-5 register the continuation binding on a successful response; only routing metadata is stored, never the body.
		if forcedSourceFormat == protocol.FormatOpenAIResponses && s.responseBindings != nil {
			if httpStatus, _, _, _ := capture.usageSnapshot(); httpStatus < 400 {
				if responseID := capture.ResponseID(); responseID != "" && selectedChannelID != "" {
					s.responseBindings.Put(responses.Binding{
						ResponseID:    responseID,
						ChannelID:     selectedChannelID,
						UpstreamModel: selectedUpstreamModel,
						Model:         req.Model,
					})
				}
			}
		}
	}()

	// Prompt injection handling: block rejects directly (HTTP 4xx, usage not recorded), warn only logs and allows.
	if injection.Detected {
		if injection.Block {
			status = "failure"
			code := injection.Reason
			if code == "" {
				code = "prompt_injection_blocked"
			}
			message := injection.Detail
			if message == "" {
				message = "Request blocked by security policy: potential prompt injection detected"
			}
			errCode = &code
			errMessage = &message
			writeJSONError(w, http.StatusBadRequest, message)
			return
		}
		logging.Warningf("prompt injection detected: severity=%s model=%s", injection.Severity, req.Model)
	}

	// Combo strategy=fusion: call panel models concurrently and synthesize the final answer with a judge model.
	// Fusion must read the full response before synthesizing, so streaming is unsupported (an explicit error avoids silently degrading to a single model).
	if combo, ok := s.configSvc.GetModelCombo(normalizedModel); ok && strings.EqualFold(combo.Strategy, "fusion") {
		if req.Stream {
			status = "failure"
			code := "fusion_stream_unsupported"
			message := "fusion strategy does not support streaming requests; retry with stream=false"
			errCode = &code
			errMessage = &message
			writeJSONError(w, http.StatusBadRequest, message)
			return
		}
		fusedText, fusionSteps, fusionErr := s.executeFusion(r.Context(), plan, combo, req.Messages)
		routeSteps = fusionSteps
		routeTrace = summarizeAttemptTrace(fusionSteps)
		s.recordComboMetrics(normalizedModel, len(fusionSteps), fusionErr == nil)
		if fusionErr != nil {
			status = "failure"
			code := "fusion_error"
			message := s.security.sanitizeError(secCfg, fusionErr.Error())
			errCode = &code
			errMessage = &message
			writeJSONError(w, http.StatusBadGateway, message)
			return
		}
		status = "success"
		selectedChannelID = "fusion"
		selectedChannelName = "Fusion Router"
		selectedProvider = "fusion"
		selectedUpstreamModel = combo.FusionJudgeModel
		if selectedUpstreamModel == "" {
			selectedUpstreamModel = "fusion:combined"
		}

		promptTokens := estimateMessagesTokens(req.Messages)
		completionTokens := int64(protocol.EstimateTokens(fusedText))
		respMap := map[string]any{
			"id":      fmt.Sprintf("chatcmpl-fusion-%d", time.Now().UnixNano()),
			"object":  "chat.completion",
			"created": time.Now().Unix(),
			"model":   req.Model,
			"choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": fusedText,
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     promptTokens,
				"completion_tokens": completionTokens,
				"total_tokens":      promptTokens + completionTokens,
				"cost_estimated":    true,
			},
		}
		respBytes, marshalErr := json.Marshal(respMap)
		if marshalErr != nil {
			status = "failure"
			writeJSONError(w, http.StatusInternalServerError, "failed to encode fusion response")
			return
		}
		if debugTrace {
			respBytes = injectDebugKeys(respBytes, routeSteps, intent)
		}
		if req.SourceFormat != protocol.FormatOpenAIChat {
			if converted, convErr := protocol.ConvertOpenAIResponseToSource(respBytes, req.SourceFormat, req.Model); convErr == nil {
				respBytes = converted
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respBytes)
		return
	}

	// MITM rule directly selects a subscription asset (market_asset): on a hit, forward that Grant directly through the enterprise relay.
	if mitm.GrantID != "" {
		relayURL := s.configSvc.GetSelectedGrantRelayURL()
		// For Playground direct subscription, the App layer resolves and passes through the relay address (R2-3).
		if override := strings.TrimSpace(r.Header.Get(config.HeaderMarketRelay)); override != "" {
			relayURL = override
		}
		if relayURL == "" {
			writeJSONError(w, http.StatusBadGateway, "token market relay url is not configured")
			return
		}
		resp, gerr := s.forwardViaGrant(r.Context(), relayURL, mitm.GrantID, req.SourceFormat, "", r.URL.Path, bodyBytes)
		if gerr == nil {
			status = "success"
			selectedChannelID = config.MarketGrantChannelPrefix + mitm.GrantID
			selectedChannelName = "Token Market Relay"
			defer resp.Body.Close()
			s.proxyResponse(w, resp)
			return
		}
		// P1: an explicit subscription route failure fails closed by default; silently falling back to BYOK is forbidden.
		if !s.configSvc.GetGrantFallbackToBYOK() {
			status = "failure"
			errCode, errMessage = writeGrantRelayFailure(w, gerr, "token market relay failed and BYOK fallback is disabled")
			return
		}
		logging.Warningf("mitm market_asset relay failed: %v; falling back to normal routing", gerr)
	}

	// P8: Grant routing — if user has an active grant, route through enterprise relay.
	// Priority unification (§4.9-4): when a MITM rule hits a rewrite, skip the global Grant shortcut and use the rewritten
	// Combo/model routing, preventing the rewrite from being bypassed by the global switch.
	grantRelayURL := s.configSvc.GetSelectedGrantRelayURL()
	grantID := s.configSvc.GetSelectedGrantID()
	if grantRelayURL != "" && grantID != "" && !mitm.Matched {
		resp, err := s.forwardViaGrant(r.Context(), grantRelayURL, grantID, req.SourceFormat, "", r.URL.Path, bodyBytes)
		if err == nil {
			status = "success"
			selectedChannelID = "grant_" + grantID
			selectedChannelName = "Token Market Relay"
			defer resp.Body.Close()
			s.proxyResponse(w, resp)
			return
		}
		// P1: when a globally selected Grant fails, fail closed by default to avoid the user thinking they are consuming subscription quota.
		if !s.configSvc.GetGrantFallbackToBYOK() {
			status = "failure"
			errCode, errMessage = writeGrantRelayFailure(w, err, "token market relay failed and BYOK fallback is disabled")
			return
		}
		// Grant routing failed, fall through to normal BYOK routing
	}

	// Token market assets embedded in a Combo: forward the grant:// virtual channels in the plan through the enterprise relay;
	// on total failure, fall back to the remaining (own-Key) steps. Market priority (P3-21) can be disabled:
	// when market_priority=false is explicit, ignore market assets and go directly to own-Key steps.
	if grantSteps, rest := splitMarketGrantSteps(plan); len(grantSteps) > 0 {
		combo, ok := s.configSvc.GetModelCombo(normalizedModel)
		marketFirst := marketFirstForCombo(combo, ok)
		var lastGrantErr error
		if marketFirst {
			for _, step := range grantSteps {
				gid := grantIDFromChannelID(step.Channel.ChannelID)
				if gid == "" || step.Channel.BaseURL == "" {
					continue
				}
				resp, gerr := s.forwardViaGrant(r.Context(), step.Channel.BaseURL, gid, req.SourceFormat,
					step.UpstreamModel, r.URL.Path, bodyBytes)
				if gerr != nil {
					lastGrantErr = gerr
					continue
				}
				status = "success"
				selectedChannelID = step.Channel.ChannelID
				selectedChannelName = "Token Market Relay"
				selectedUpstreamModel = step.UpstreamModel
				defer resp.Body.Close()
				s.proxyResponse(w, resp)
				return
			}
		}
		// P1: when all explicit market steps in a Combo fail, fail closed by default (own-Key is used only if the user enables fallback).
		if marketFirst && !s.configSvc.GetGrantFallbackToBYOK() {
			status = "failure"
			errCode, errMessage = writeGrantRelayFailure(w, lastGrantErr, "all token market grant routes failed and BYOK fallback is disabled")
			return
		}
		// Market priority not enabled (or user allows fallback) -> fall back to own-Key steps.
		plan = rest
		if len(plan) == 0 {
			status = "failure"
			if !marketFirst {
				code, message := "grant_relay_error", "market assets disabled for this combo and no fallback channel available"
				errCode, errMessage = &code, &message
				writeJSONError(w, http.StatusBadGateway, message)
				return
			}
			errCode, errMessage = writeGrantRelayFailure(w, lastGrantErr, "all token market grant routes failed")
			return
		}
	}

	resp, usedStep, attempts, forwardErr := s.forwardRequest(r.Context(), plan, req, sessionKey)
	routeSteps = attempts
	routeTrace = summarizeAttemptTrace(attempts)
	if usedStep != nil {
		selectedChannelID = usedStep.Channel.ChannelID
		selectedChannelName = usedStep.Channel.DisplayName
		selectedProvider = usedStep.Channel.ProviderType
		selectedUpstreamModel = usedStep.UpstreamModel
	}
	// Determine whether reasoning handling is needed based on the actually hit channel/upstream model, avoiding judging by the preferred channel after a fallback (CL-14).
	needsReasoning := usedStep != nil &&
		protocol.NeedsReasoningContent(usedStep.Channel.ProviderType, usedStep.UpstreamModel)
	if forwardErr != nil {
		// Record failure metrics for the combo
		s.recordComboMetrics(normalizedModel, len(attempts), status == "success")
		providerErr, ok := forwardErr.(*providers.ProviderError)
		if ok {
			code := providerErr.Type
			message := s.security.sanitizeError(secCfg, providerErr.Message)
			errCode = &code
			errMessage = &message
			writeJSONError(w, statusFromProviderError(providerErr), message)
			return
		}

		code := "upstream_error"
		message := s.security.sanitizeError(secCfg, forwardErr.Error())
		errCode = &code
		errMessage = &message
		writeJSONError(w, http.StatusBadGateway, message)
		return
	}
	defer resp.Body.Close()

	status = "success"
	// Record success metrics for the combo
	s.recordComboMetrics(normalizedModel, len(attempts), true)
	copyHeaders(w.Header(), resp.Header)
	// When the source protocol is not OpenAI Chat (/v1/messages, /v1/responses), the upstream response must be converted back to that protocol;
	// the length may change after conversion, so remove the upstream Content-Length and let Go re-chunk.
	convertSource := req.SourceFormat != protocol.FormatOpenAIChat
	injectDebug := debugTrace && !req.Stream
	if injectDebug || (convertSource && !req.Stream) {
		w.Header().Del("Content-Length")
	}
	w.WriteHeader(resp.StatusCode)

	if req.Stream {
		if convertSource {
			converted := protocol.ConvertStreamToSource(resp.Body, req.SourceFormat, req.Model)
			_, _ = io.Copy(w, converted)
			_ = converted.Close()
			return
		}
		if needsReasoning {
			_ = protocol.ProcessReasoningSSEStream(resp.Body, w)
			return
		}
		// Response direction passes through verbatim: model output (final answer/tool arguments) is not RTK-rewritten
		_, _ = io.Copy(w, resp.Body)
		return
	}

	if convertSource {
		respBytes, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return
		}
		converted, convErr := protocol.ConvertOpenAIResponseToSource(respBytes, req.SourceFormat, req.Model)
		if convErr != nil {
			_, _ = w.Write(respBytes)
			return
		}
		_, _ = w.Write(converted)
		return
	}

	if needsReasoning {
		respBytes, readErr := io.ReadAll(resp.Body)
		if readErr == nil {
			var respMap map[string]any
			if json.Unmarshal(respBytes, &respMap) == nil {
				reasoning, cleanBody := protocol.ExtractReasoningFromResponse(respMap)
				if reasoning != "" {
					merged := protocol.MergeReasoningIntoContent(cleanBody, reasoning)
					if mergedBytes, marshalErr := json.Marshal(merged); marshalErr == nil {
						w.Write(mergedBytes)
						return
					}
				}
			}
			w.Write(respBytes)
			return
		}
	}

	if injectDebug {
		// ponytail: covers only the normal non-streaming path; the reasoning branch returns early and has no debug fields
		respBytes, readErr := io.ReadAll(resp.Body)
		if readErr == nil {
			_, _ = w.Write(injectDebugKeys(respBytes, routeSteps, intent))
			return
		}
	}

	_, _ = io.Copy(w, resp.Body)
}

// injectDebugKeys attaches the execution-chain trace and recognized intent to a non-streaming JSON response for Playground diagnostics.
func injectDebugKeys(body []byte, routeSteps []logs.RouteStep, intent *routing.IntentContext) []byte {
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil || m == nil {
		return body
	}
	if len(routeSteps) > 0 {
		m["_combo_steps"] = routeSteps
	}
	if intent != nil {
		m["_intent"] = intent
	}
	if out, err := json.Marshal(m); err == nil {
		return out
	}
	return body
}

// messagesWithReasoningPlaceholder returns a copy of messages with a reasoning_content placeholder injected.
// Only the last message is copied to avoid polluting the original request: when a candidate channel fails and falls back to another provider, the original
// messages remain clean (CL-14).
func messagesWithReasoningPlaceholder(messages []map[string]any) []map[string]any {
	if len(messages) == 0 {
		return messages
	}
	copied := make([]map[string]any, len(messages))
	copy(copied, messages)
	lastIdx := len(copied) - 1
	last := make(map[string]any, len(copied[lastIdx])+1)
	for key, value := range copied[lastIdx] {
		last[key] = value
	}
	copied[lastIdx] = last
	return protocol.InjectReasoningPlaceholder(copied)
}

func flattenMessagesContent(messages []map[string]any) []map[string]any {
	for _, msg := range messages {
		content, ok := msg["content"]
		if !ok {
			continue
		}
		arr, ok := content.([]any)
		if !ok || len(arr) == 0 {
			continue
		}
		onlyText := true
		var parts []string
		for _, block := range arr {
			b, ok := block.(map[string]any)
			if !ok {
				onlyText = false
				break
			}
			typ, _ := b["type"].(string)
			if typ == "text" {
				text, _ := b["text"].(string)
				parts = append(parts, text)
			} else {
				onlyText = false
				break
			}
		}
		if onlyText && len(parts) > 0 {
			msg["content"] = strings.Join(parts, "\n")
		}
	}
	return messages
}
