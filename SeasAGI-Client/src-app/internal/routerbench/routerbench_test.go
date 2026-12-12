package routerbench

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeExecutor struct {
	answers map[string]string
	fail    map[string]bool
}

func (f *fakeExecutor) Complete(_ context.Context, model, prompt string) (Completion, error) {
	if f.fail[model] {
		return Completion{}, errors.New("upstream exploded")
	}
	return Completion{
		Content:          f.answers[model],
		PromptTokens:     40,
		CompletionTokens: 10,
		Latency:          15 * time.Millisecond,
	}, nil
}

func TestBuiltinTasksAreStable(t *testing.T) {
	tasks := BuiltinTasks()
	if len(tasks) < 20 {
		t.Fatalf("want at least 20 builtin tasks, got %d", len(tasks))
	}
	seen := map[string]bool{}
	for _, task := range tasks {
		if task.ID == "" || task.Prompt == "" || len(task.ExpectContains) == 0 {
			t.Fatalf("incomplete task: %+v", task)
		}
		if seen[task.ID] {
			t.Fatalf("duplicate task id %q", task.ID)
		}
		seen[task.ID] = true
	}
}

func TestNormalizeTaskIDs(t *testing.T) {
	tasks := BuiltinTasks()
	got := NormalizeTaskIDs(tasks, []string{tasks[0].ID, "does-not-exist", tasks[1].ID})
	if len(got) != 2 || got[0].ID != tasks[0].ID || got[1].ID != tasks[1].ID {
		t.Fatalf("unexpected tasks: %+v", got)
	}
	if len(NormalizeTaskIDs(tasks, nil)) != len(tasks) {
		t.Fatal("empty ids must keep the whole set")
	}
}

func TestRunnerScoresSuccessAndFailure(t *testing.T) {
	tasks := []Task{
		{ID: "a", Prompt: "p1", ExpectContains: []string{"func"}},
		{ID: "b", Prompt: "p2", ExpectContains: []string{"select"}},
	}
	ex := &fakeExecutor{answers: map[string]string{"good": "func main() {} select 1", "bad": "nothing useful"}}
	results := Runner(context.Background(), ex, tasks, []Strategy{{Name: "good", Model: "good"}, {Name: "bad", Model: "bad"}}, 2)
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	good, bad := results[0].Run, results[1].Run
	if good.Success != 2 || good.SuccessRate != 1 {
		t.Fatalf("good run = %+v", good)
	}
	if bad.Success != 0 || bad.Failed != 2 {
		t.Fatalf("bad run = %+v", bad)
	}
	if good.TotalTokens != 100 || good.AvgLatencyMS != 15 {
		t.Fatalf("usage not aggregated: %+v", good)
	}
	if good.TasksPerMinute <= 0 {
		t.Fatal("throughput should be positive")
	}
	if results[1].Outcomes[0].Missing != "func" {
		t.Fatalf("missing keyword = %q", results[1].Outcomes[0].Missing)
	}
}

func TestRunnerCountsExecutorErrors(t *testing.T) {
	ex := &fakeExecutor{fail: map[string]bool{"down": true}}
	results := Runner(context.Background(), ex, []Task{{ID: "a", Prompt: "p", ExpectContains: []string{"x"}}},
		[]Strategy{{Name: "down", Model: "down"}}, 1)
	if results[0].Run.Success != 0 || results[0].Run.Failed != 1 {
		t.Fatalf("error not counted: %+v", results[0].Run)
	}
	if !strings.Contains(results[0].Outcomes[0].Error, "exploded") {
		t.Fatalf("error not recorded: %+v", results[0].Outcomes[0])
	}
}

func TestEstimateCost(t *testing.T) {
	if got := estimateCost("gpt-4o-mini-x", 1_000_000); got <= 0 {
		t.Fatalf("gpt-4o cost = %v, want > 0", got)
	}
	cheap := estimateCost("deepseek-chat", 1_000_000)
	pricey := estimateCost("o3-mini", 1_000_000)
	if cheap >= pricey {
		t.Fatalf("deepseek (%v) should be cheaper than o3 (%v)", cheap, pricey)
	}
}

func TestStoreAppendAndTrim(t *testing.T) {
	store := &Store{Path: filepath.Join(t.TempDir(), "runs.json")}
	if got := store.Load(); got != nil {
		t.Fatalf("empty store should return nil, got %v", got)
	}
	var runs []Run
	for i := 0; i < maxStoredRuns+5; i++ {
		runs = append(runs, Run{Strategy: "s", CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)})
		time.Sleep(time.Microsecond)
	}
	if err := store.Append(runs); err != nil {
		t.Fatalf("append: %v", err)
	}
	loaded := store.Load()
	if len(loaded) != maxStoredRuns {
		t.Fatalf("stored %d runs, want %d", len(loaded), maxStoredRuns)
	}
}
