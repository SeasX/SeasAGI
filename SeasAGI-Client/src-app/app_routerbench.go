package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/gateway"
	"github.com/SeasAGI/SeasAGI-Client/internal/routerbench"
)

// gatewayBenchExecutor drives the local OpenAI-compatible endpoint, so benchmarks measure the real
// routing/Combo pipeline instead of a parallel code path.
type gatewayBenchExecutor struct {
	baseURL string
	token   string
	client  *http.Client
}

func (e gatewayBenchExecutor) Complete(ctx context.Context, model, prompt string) (routerbench.Completion, error) {
	payload := map[string]any{
		"model":      model,
		"stream":     false,
		"max_tokens": 256,
		"messages":   []map[string]any{{"role": "user", "content": prompt}},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return routerbench.Completion{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return routerbench.Completion{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.token)
	started := time.Now()
	resp, err := e.client.Do(req)
	if err != nil {
		return routerbench.Completion{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	latency := time.Since(started)
	if resp.StatusCode >= 400 {
		return routerbench.Completion{}, fmt.Errorf("gateway %d: %s", resp.StatusCode, truncate(string(body), 200))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return routerbench.Completion{}, fmt.Errorf("decode response: %w", err)
	}
	content := ""
	if len(parsed.Choices) > 0 {
		content = parsed.Choices[0].Message.Content
	}
	return routerbench.Completion{
		Content:          content,
		PromptTokens:     parsed.Usage.PromptTokens,
		CompletionTokens: parsed.Usage.CompletionTokens,
		Latency:          latency,
	}, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// GetRouterBenchTasks returns the fixed task set used by the benchmark.
func (a *App) GetRouterBenchTasks() []routerbench.Task {
	return routerbench.BuiltinTasks()
}

// GetRouterBenchRuns returns recent benchmark rows, newest first.
func (a *App) GetRouterBenchRuns() []routerbench.Run {
	return a.routerBenchStore.Load()
}

// RunRouterBench runs the fixed task set against up to five models/combos and records the results.
// It requires the local gateway to be running; it never changes live routing.
func (a *App) RunRouterBench(models []string, taskIDs []string, concurrency int) (map[string]any, error) {
	if a.gatewaySvc == nil || !a.gatewaySvc.IsRunning() {
		return nil, fmt.Errorf("local gateway is not running")
	}
	var strategies []routerbench.Strategy
	seen := map[string]bool{}
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		strategies = append(strategies, routerbench.Strategy{Name: m, Model: m})
	}
	if len(strategies) == 0 {
		return nil, fmt.Errorf("at least one model or combo is required")
	}
	if len(strategies) > 5 {
		strategies = strategies[:5]
	}
	tasks := routerbench.NormalizeTaskIDs(routerbench.BuiltinTasks(), taskIDs)
	if len(tasks) == 0 {
		return nil, fmt.Errorf("no matching tasks")
	}
	if concurrency <= 0 || concurrency > 4 {
		concurrency = 2
	}
	// Fallback counts come from the gateway's combo metrics delta around the whole run.
	before := comboFallbackCounts(a.gatewaySvc)
	exec := gatewayBenchExecutor{
		baseURL: fmt.Sprintf("http://127.0.0.1:%d", a.gatewaySvc.GetListenPort()),
		token:   a.gatewaySvc.LocalAccessToken(),
		client:  &http.Client{Timeout: 120 * time.Second},
	}
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Minute)
	defer cancel()
	results := routerbench.Runner(ctx, exec, tasks, strategies, concurrency)
	after := comboFallbackCounts(a.gatewaySvc)

	runs := make([]routerbench.Run, 0, len(results))
	runID := fmt.Sprintf("rb-%d", time.Now().UnixNano())
	for i := range results {
		row := results[i].Run
		row.ID = fmt.Sprintf("%s-%d", runID, i)
		if delta := after[row.Model] - before[row.Model]; delta > 0 {
			row.Fallbacks = delta
		}
		runs = append(runs, row)
	}
	if err := a.routerBenchStore.Append(runs); err != nil {
		return nil, fmt.Errorf("failed to persist results: %w", err)
	}
	return map[string]any{"results": results, "tasks": len(tasks), "strategies": len(strategies)}, nil
}

func comboFallbackCounts(svc *gateway.Service) map[string]int {
	counts := map[string]int{}
	for _, m := range svc.GetComboRouteMetrics() {
		counts[m.ComboName] = m.TotalFallbacks
	}
	return counts
}
