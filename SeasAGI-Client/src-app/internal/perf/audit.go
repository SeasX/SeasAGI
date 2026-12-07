package perf

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"
)

// Finding is a performance audit finding.
type Finding struct {
	ID          string  `json:"id"`
	Category    string  `json:"category"` // "cold_start" / "db_query" / "memory" / "goroutine"
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Effort      int     `json:"effort"` // 1-5 (5 is the highest effort)
	Impact      int     `json:"impact"` // 1-5 (5 is the greatest impact)
	Score       float64 `json:"score"`  // effort × impact
}

// ColdStartResult is the cold start measurement result.
type ColdStartResult struct {
	TotalMs        int64         `json:"total_ms"`
	Phases         []PhaseTiming `json:"phases"`
	GoroutineCount int           `json:"goroutine_count"`
	MemAllocBytes  uint64        `json:"mem_alloc_bytes"`
}

// PhaseTiming is the timing of a single phase.
type PhaseTiming struct {
	Name       string `json:"name"`
	DurationMs int64  `json:"duration_ms"`
}

// DBQueryProfile is a DB query performance profile.
type DBQueryProfile struct {
	Query      string `json:"query"`
	DurationMs int64  `json:"duration_ms"`
	Rows       int    `json:"rows"`
	Slow       bool   `json:"slow"`
}

// Auditor is the performance auditor.
type Auditor struct {
	mu              sync.Mutex
	coldStartPhases []PhaseTiming
	dbQueries       []DBQueryProfile
	findings        []Finding
}

// NewAuditor creates an auditor.
func NewAuditor() *Auditor {
	return &Auditor{
		coldStartPhases: make([]PhaseTiming, 0),
		dbQueries:       make([]DBQueryProfile, 0),
		findings:        make([]Finding, 0),
	}
}

// MeasureColdStart measures cold start time.
// phaseFn executes the phases in order and records their durations.
// Note: do not hold a.mu during measurement — phaseFn may call RecordDBQuery/AddFinding,
// and executing while holding the lock previously deadlocked directly because sync.Mutex is not reentrant.
func (a *Auditor) MeasureColdStart(phaseFn func(recorder PhaseRecorder)) *ColdStartResult {
	phases := make([]PhaseTiming, 0)
	recorder := PhaseRecorder{phases: &phases}
	start := time.Now()

	phaseFn(recorder)

	totalMs := time.Since(start).Milliseconds()

	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)

	a.mu.Lock()
	a.coldStartPhases = phases
	a.mu.Unlock()

	return &ColdStartResult{
		TotalMs:        totalMs,
		Phases:         phases,
		GoroutineCount: runtime.NumGoroutine(),
		MemAllocBytes:  memStats.Alloc,
	}
}

// PhaseRecorder records phase timings.
type PhaseRecorder struct {
	phases *[]PhaseTiming
}

// Phase records the duration of a single phase.
func (r PhaseRecorder) Phase(name string, fn func()) {
	if r.phases == nil {
		fn()
		return
	}
	start := time.Now()
	fn()
	*r.phases = append(*r.phases, PhaseTiming{
		Name:       name,
		DurationMs: time.Since(start).Milliseconds(),
	})
}

// RecordDBQuery records a DB query profile.
func (a *Auditor) RecordDBQuery(query string, durationMs int64, rows int) {
	a.mu.Lock()
	defer a.mu.Unlock()

	slow := durationMs > 100 // Queries over 100ms are considered slow

	a.dbQueries = append(a.dbQueries, DBQueryProfile{
		Query:      query,
		DurationMs: durationMs,
		Rows:       rows,
		Slow:       slow,
	})

	if slow {
		a.findings = append(a.findings, Finding{
			ID:          fmt.Sprintf("slow-query-%d", len(a.findings)+1),
			Category:    "db_query",
			Title:       "Slow DB Query",
			Description: fmt.Sprintf("Query '%s' took %dms", query, durationMs),
			Effort:      2,
			Impact:      3,
			Score:       6,
		})
	}
}

// GetDBQueries returns all recorded DB queries.
func (a *Auditor) GetDBQueries() []DBQueryProfile {
	a.mu.Lock()
	defer a.mu.Unlock()

	result := make([]DBQueryProfile, len(a.dbQueries))
	copy(result, a.dbQueries)
	return result
}

// AddFinding adds a finding.
func (a *Auditor) AddFinding(finding Finding) {
	a.mu.Lock()
	defer a.mu.Unlock()

	finding.Score = float64(finding.Effort) * float64(finding.Impact)
	a.findings = append(a.findings, finding)
}

// GetFindings returns the findings sorted by Score in descending order.
func (a *Auditor) GetFindings() []Finding {
	a.mu.Lock()
	defer a.mu.Unlock()

	result := make([]Finding, len(a.findings))
	copy(result, a.findings)

	// Sort by Score descending (high impact, low effort first)
	sort.Slice(result, func(i, j int) bool {
		return result[i].Score > result[j].Score
	})

	return result
}

// GenerateReport generates an audit report.
func (a *Auditor) GenerateReport() *AuditReport {
	a.mu.Lock()
	defer a.mu.Unlock()

	findings := make([]Finding, len(a.findings))
	copy(findings, a.findings)
	sort.Slice(findings, func(i, j int) bool {
		return findings[i].Score > findings[j].Score
	})

	slowQueries := 0
	for _, q := range a.dbQueries {
		if q.Slow {
			slowQueries++
		}
	}

	return &AuditReport{
		TotalFindings:  len(a.findings),
		SlowQueries:    slowQueries,
		TotalDBQueries: len(a.dbQueries),
		Findings:       findings,
		GeneratedAt:    time.Now().UTC().Format(time.RFC3339),
	}
}

// AuditReport is an audit report.
type AuditReport struct {
	TotalFindings  int       `json:"total_findings"`
	SlowQueries    int       `json:"slow_queries"`
	TotalDBQueries int       `json:"total_db_queries"`
	Findings       []Finding `json:"findings"`
	GeneratedAt    string    `json:"generated_at"`
}

// Reset resets the auditor.
func (a *Auditor) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.coldStartPhases = make([]PhaseTiming, 0)
	a.dbQueries = make([]DBQueryProfile, 0)
	a.findings = make([]Finding, 0)
}
