package eval

import "time"

// TargetType is an Eval target type.
type TargetType string

const (
	// TargetSuiteDefault runs on suite-default (default configuration).
	TargetSuiteDefault TargetType = "suite-default"
	// TargetModel runs on the specified model.
	TargetModel TargetType = "model"
	// TargetCombo runs on the specified combo.
	TargetCombo TargetType = "combo"
)

// MatchStrategy is the matching strategy.
type MatchStrategy string

const (
	// MatchContains checks that the output contains the expected string.
	MatchContains MatchStrategy = "contains"
	// MatchExact checks that the output equals the expected string exactly.
	MatchExact MatchStrategy = "exact"
	// MatchRegex checks that the output matches the regular expression.
	MatchRegex MatchStrategy = "regex"
	// MatchCustom uses a custom match function.
	MatchCustom MatchStrategy = "custom"
)

// CaseStatus is the status of a single case.
type CaseStatus string

const (
	CasePassed  CaseStatus = "passed"
	CaseFailed  CaseStatus = "failed"
	CaseError   CaseStatus = "error"
	CaseSkipped CaseStatus = "skipped"
)

// EvalCase is a single test case.
type EvalCase struct {
	ID        string                 `json:"id"`
	Name      string                 `json:"name"`
	Prompt    string                 `json:"prompt"`
	Expected  string                 `json:"expected"`
	Match     MatchStrategy          `json:"match"`
	MatchFunc func(string) bool      `json:"-"`
	Timeout   int                    `json:"timeout,omitempty"` // seconds
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
}

// EvalSuite is a test suite.
type EvalSuite struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	TargetType  TargetType `json:"target_type"`
	TargetRef   string     `json:"target_ref,omitempty"` // model id / combo id
	Cases       []EvalCase `json:"cases"`
	CreatedAt   string     `json:"created_at"`
	UpdatedAt   string     `json:"updated_at"`
}

// CaseResult is the run result of a single case.
type CaseResult struct {
	CaseID    string     `json:"case_id"`
	CaseName  string     `json:"case_name"`
	Status    CaseStatus `json:"status"`
	Output    string     `json:"output"`
	LatencyMs int64      `json:"latency_ms"`
	Error     string     `json:"error,omitempty"`
}

// PersistedEvalRun is a persisted Eval run record.
type PersistedEvalRun struct {
	ID           string       `json:"id"`
	SuiteID      string       `json:"suite_id"`
	SuiteName    string       `json:"suite_name"`
	TargetType   TargetType   `json:"target_type"`
	TargetRef    string       `json:"target_ref"`
	Total        int          `json:"total"`
	Passed       int          `json:"passed"`
	Failed       int          `json:"failed"`
	Errors       int          `json:"errors"`
	Skipped      int          `json:"skipped"`
	PassRate     float64      `json:"pass_rate"`
	AvgLatencyMs int64        `json:"avg_latency_ms"`
	Results      []CaseResult `json:"results,omitempty"`
	CreatedAt    string       `json:"created_at"`
}

// EvalScorecard is a scorecard.
type EvalScorecard struct {
	SuiteID      string     `json:"suite_id"`
	SuiteName    string     `json:"suite_name"`
	TargetType   TargetType `json:"target_type"`
	TargetRef    string     `json:"target_ref"`
	PassRate     float64    `json:"pass_rate"`
	Total        int        `json:"total"`
	Passed       int        `json:"passed"`
	Failed       int        `json:"failed"`
	Errors       int        `json:"errors"`
	Skipped      int        `json:"skipped"`
	AvgLatencyMs int64      `json:"avg_latency_ms"`
	GeneratedAt  string     `json:"generated_at"`
}

// ScorecardSummary is an aggregated scorecard.
type ScorecardSummary struct {
	OverallPassRate float64         `json:"overall_pass_rate"`
	PerSuite        []EvalScorecard `json:"per_suite"`
	TotalRuns       int             `json:"total_runs"`
	GeneratedAt     string          `json:"generated_at"`
}

// nowFormatted returns a timestamp in RFC3339 format.
func nowFormatted() string {
	return time.Now().UTC().Format(time.RFC3339)
}
