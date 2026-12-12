package routerbench

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Completion is one model answer plus the usage numbers needed for scoring.
type Completion struct {
	Content          string
	PromptTokens     int
	CompletionTokens int
	Latency          time.Duration
}

// Executor runs one prompt against one model (or combo) and returns the answer.
// Production wiring posts to the local gateway; tests inject a fake.
type Executor interface {
	Complete(ctx context.Context, model, prompt string) (Completion, error)
}

// Strategy is a candidate the benchmark compares. Model may be a model name or a combo name,
// since the gateway accepts both in the `model` field.
type Strategy struct {
	Name  string `json:"name"`
	Model string `json:"model"`
}

// Run is one benchmark result for one strategy.
type Run struct {
	ID               string  `json:"id"`
	CreatedAt        string  `json:"created_at"`
	Strategy         string  `json:"strategy"`
	Model            string  `json:"model"`
	Tasks            int     `json:"tasks"`
	Success          int     `json:"success"`
	Failed           int     `json:"failed"`
	SuccessRate      float64 `json:"success_rate"`
	AvgLatencyMS     int64   `json:"avg_latency_ms"`
	TotalTokens      int     `json:"total_tokens"`
	EstimatedCostUSD float64 `json:"estimated_cost_usd"`
	Fallbacks        int     `json:"fallbacks"`
	TasksPerMinute   float64 `json:"tasks_per_minute"`
}

// TaskOutcome is the per-task detail kept for diagnosis (not persisted for long).
type TaskOutcome struct {
	TaskID    string `json:"task_id"`
	Success   bool   `json:"success"`
	LatencyMS int64  `json:"latency_ms"`
	Tokens    int    `json:"tokens"`
	Error     string `json:"error,omitempty"`
	Missing   string `json:"missing,omitempty"`
}

// RunResult bundles the row shown in the UI with per-task detail.
type RunResult struct {
	Run      Run           `json:"run"`
	Outcomes []TaskOutcome `json:"outcomes"`
}

// Runner executes a task set for several strategies. Concurrency is capped so a run does not flood the gateway.
func Runner(ctx context.Context, ex Executor, tasks []Task, strategies []Strategy, concurrency int) []RunResult {
	if concurrency <= 0 {
		concurrency = 2
	}
	results := make([]RunResult, len(strategies))
	var wg sync.WaitGroup
	for i, strategy := range strategies {
		wg.Add(1)
		go func(i int, strategy Strategy) {
			defer wg.Done()
			results[i] = runStrategy(ctx, ex, tasks, strategy, concurrency)
		}(i, strategy)
	}
	wg.Wait()
	return results
}

func runStrategy(ctx context.Context, ex Executor, tasks []Task, strategy Strategy, concurrency int) RunResult {
	started := time.Now()
	outcomes := make([]TaskOutcome, len(tasks))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, task Task) {
			defer wg.Done()
			defer func() { <-sem }()
			begin := time.Now()
			completion, err := ex.Complete(ctx, strategy.Model, task.Prompt)
			outcome := TaskOutcome{TaskID: task.ID, LatencyMS: time.Since(begin).Milliseconds()}
			if err != nil {
				outcome.Error = err.Error()
				outcomes[i] = outcome
				return
			}
			outcome.LatencyMS = completion.Latency.Milliseconds()
			if outcome.LatencyMS == 0 {
				outcome.LatencyMS = time.Since(begin).Milliseconds()
			}
			outcome.Tokens = completion.PromptTokens + completion.CompletionTokens
			missing := missingKeywords(completion.Content, task.ExpectContains)
			outcome.Success = strings.TrimSpace(completion.Content) != "" && missing == ""
			outcome.Missing = missing
			outcomes[i] = outcome
		}(i, task)
	}
	wg.Wait()

	run := Run{
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
		Strategy:  strategy.Name,
		Model:     strategy.Model,
		Tasks:     len(tasks),
	}
	var latencySum int64
	for _, o := range outcomes {
		if o.Success {
			run.Success++
		}
		latencySum += o.LatencyMS
		run.TotalTokens += o.Tokens
	}
	run.Failed = run.Tasks - run.Success
	if run.Tasks > 0 {
		run.SuccessRate = float64(run.Success) / float64(run.Tasks)
		run.AvgLatencyMS = latencySum / int64(run.Tasks)
	}
	elapsed := time.Since(started)
	if elapsed < time.Millisecond {
		// A run can finish inside one clock tick (an instant fake
		// executor in tests, fully cached answers in production).
		// A zero elapsed would record a throughput of 0, so floor
		// the measurement at 1ms.
		elapsed = time.Millisecond
	}
	run.TasksPerMinute = float64(run.Tasks) / elapsed.Minutes()
	run.EstimatedCostUSD = estimateCost(strategy.Model, run.TotalTokens)
	return RunResult{Run: run, Outcomes: outcomes}
}

func missingKeywords(content string, expected []string) string {
	if len(expected) == 0 {
		return ""
	}
	lower := strings.ToLower(content)
	for _, kw := range expected {
		if !strings.Contains(lower, strings.ToLower(kw)) {
			return kw
		}
	}
	return ""
}

// pricePerMillion returns (input, output) USD per 1M tokens for a coarse model family lookup.
var priceTable = []struct {
	prefix string
	in     float64
	out    float64
}{
	{"gpt-4o", 2.5, 10},
	{"gpt-4", 10, 30},
	{"o1", 15, 60},
	{"o3", 15, 60},
	{"claude-3-5", 3, 15},
	{"claude-3", 3, 15},
	{"gemini-1.5-pro", 1.25, 5},
	{"gemini", 0.5, 1.5},
	{"deepseek", 0.27, 1.1},
	{"qwen", 0.4, 1.2},
}

func estimateCost(model string, totalTokens int) float64 {
	m := strings.ToLower(model)
	in, out := 0.5, 1.5
	for _, row := range priceTable {
		if strings.HasPrefix(m, row.prefix) {
			in, out = row.in, row.out
			break
		}
	}
	// Without a split, assume a 3:1 input/output mix — good enough for relative comparisons.
	prompt := float64(totalTokens) * 0.75
	completion := float64(totalTokens) * 0.25
	return (prompt*in + completion*out) / 1_000_000
}
