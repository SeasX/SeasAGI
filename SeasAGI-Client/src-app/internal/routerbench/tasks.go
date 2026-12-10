// Package routerbench runs a fixed, repeatable task set against candidate models/combos so routing
// decisions can be compared on success rate, cost, latency and fallbacks instead of intuition.
// It never participates in live traffic: results are recorded for the execution-analysis page only.
package routerbench

import "strings"

// Task is one deterministic benchmark case. A response counts as successful when it is non-empty
// and contains every ExpectedContains keyword (case-insensitive).
type Task struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Prompt         string   `json:"prompt"`
	ExpectContains []string `json:"expect_contains"`
	TaskType       string   `json:"task_type"`
}

// BuiltinTasks is the fixed 20-task coding benchmark shipped with the client.
// Prompts are intentionally small so a full run costs little; keywords are language-level facts,
// not exact answers, so scoring stays stable across model versions.
func BuiltinTasks() []Task {
	return []Task{
		{"go-hello", "Go hello world", "Write a minimal Go program that prints hello. Reply with code only.", []string{"package main"}, "code"},
		{"go-error", "Go error handling", "Show the idiomatic Go way to wrap an error with context. Reply with a code snippet.", []string{"fmt.Errorf"}, "code"},
		{"go-context", "Go context cancel", "Write a Go function that runs work until context cancellation. Reply with code.", []string{"context.Context"}, "code"},
		{"go-json", "Go JSON struct", "Give a Go struct with JSON tags for id and name. Reply with code.", []string{"json:\""}, "code"},
		{"sql-topn", "SQL top-N", "Write a SQL query returning the 10 newest orders. Reply with SQL only.", []string{"select"}, "code"},
		{"sql-index", "SQL index", "Write a SQL statement to add an index on users(email). Reply with SQL only.", []string{"index"}, "code"},
		{"py-dict", "Python dict comprehension", "Show a Python dict comprehension mapping names to lengths. Reply with code.", []string{"for "}, "code"},
		{"py-except", "Python exception", "Show a Python try/except that catches ValueError. Reply with code.", []string{"except"}, "code"},
		{"js-fetch", "JS fetch", "Show a JavaScript fetch call with async/await. Reply with code.", []string{"await"}, "code"},
		{"ts-interface", "TypeScript interface", "Define a TypeScript interface for a user with id and email. Reply with code.", []string{"interface"}, "code"},
		{"http-404", "HTTP semantics", "Which HTTP status means not found? Answer with the number only.", []string{"404"}, "qa"},
		{"http-201", "HTTP created", "Which HTTP status means created? Answer with the number only.", []string{"201"}, "qa"},
		{"git-revert", "Git revert", "Give the git command that reverts a commit by hash. Answer with the command only.", []string{"git revert"}, "qa"},
		{"git-branch", "Git branch", "Give the git command that lists local branches. Answer with the command only.", []string{"git branch"}, "qa"},
		{"regex-email", "Regex email", "Write a regex that matches a simple email address. Reply with the regex only.", []string{"@"}, "code"},
		{"shell-port", "Shell port check", "Show a shell command that lists listening ports. Reply with the command only.", []string{"lsof"}, "qa"},
		{"docker-build", "Docker build", "Give the docker command to build an image tagged app:latest from the current directory.", []string{"docker build"}, "qa"},
		{"k8s-logs", "kubectl logs", "Give the kubectl command to follow logs of pod web-1.", []string{"kubectl logs"}, "qa"},
		{"css-center", "CSS centering", "Show CSS that centers a div horizontally and vertically. Reply with code.", []string{"flex"}, "code"},
		{"json-parse", "JSON parse", "Explain in one sentence how to parse JSON in Go. Mention the package name.", []string{"encoding/json"}, "qa"},
	}
}

// NormalizeTaskIDs filters unknown ids and de-duplicates while keeping input order.
func NormalizeTaskIDs(tasks []Task, ids []string) []Task {
	if len(ids) == 0 {
		return tasks
	}
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[strings.TrimSpace(id)] = true
	}
	out := make([]Task, 0, len(tasks))
	for _, t := range tasks {
		if want[t.ID] {
			out = append(out, t)
		}
	}
	return out
}
