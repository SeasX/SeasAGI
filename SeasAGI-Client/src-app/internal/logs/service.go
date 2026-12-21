package logs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// genesisHash is the starting point of the hash chain (all-zero hex), meaning there is no earlier protected record before this one.
const genesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

type RequestLog struct {
	RequestID          string      `json:"request_id"`
	CreatedAt          string      `json:"created_at"`
	LogicalModelName   string      `json:"logical_model_name"`
	ChannelID          string      `json:"channel_id"`
	// Token Market reconciliation attribution (P0): the grant this call
	// consumed (buyer side) or served (seller node side), plus the
	// relay's billing request id. Both sides persist the same pair so
	// one call can be matched across buyer, seller and platform rows.
	GrantID        string `json:"grant_id,omitempty"`
	RelayRequestID string `json:"relay_request_id,omitempty"`
	UpstreamModel      string      `json:"upstream_model"`
	RouteTrace         string      `json:"route_trace"`
	RouteSteps         []RouteStep `json:"route_steps,omitempty"`
	Status             string      `json:"status"`
	DurationMs         float64     `json:"duration_ms"`
	HTTPStatus         int         `json:"http_status"`   // HTTP status code returned to the client
	TTFTMs             int64       `json:"ttft_ms"`       // time to first byte in milliseconds; 0 means not received
	InputTokens        int64       `json:"input_tokens"`  // input token count returned by the upstream
	OutputTokens       int64       `json:"output_tokens"` // output token count returned by the upstream
	ErrorCode          *string     `json:"error_code"`
	ErrorMessage       *string     `json:"error_message"`
	AppliedConstraints string      `json:"applied_constraints,omitempty"` // JSON of constraint conditions applied
	IntentScenario     string      `json:"intent_scenario,omitempty"`     // M4.5: scenario intent (code_logic/image_gen/...)
	// MITM routing observability fields: record the full rewrite path from source tool to target.
	MITMTarget     string `json:"mitm_target,omitempty"`     // source tool (e.g. cursor)
	MITMRuleID     string `json:"mitm_rule_id,omitempty"`    // matched rule ID
	RequestedModel string `json:"requested_model,omitempty"` // original model name issued by the tool
	ResolvedTarget string `json:"resolved_target,omitempty"` // final Combo name or model name it maps to
	// MITMHeaderMismatch indicates that Target does not match the reverse lookup of Original-Host (audit-only in lenient mode).
	MITMHeaderMismatch bool `json:"mitm_header_mismatch,omitempty"`
	// RequestBody is the locally retained request body of a request the
	// local gateway handled (P0 local retention). It stays on the user's
	// own machine (their data, their retention) and is never sent to
	// the platform. Capped at 1MB; RequestBodyTruncated marks a body
	// cut at the cap. Like the other free-text fields it is redacted
	// before the record is hashed or persisted.
	RequestBody          string `json:"request_body,omitempty"`
	RequestBodyTruncated bool   `json:"request_body_truncated,omitempty"`
	// RequestPayload is a redacted request body snapshot of a failed request (sensitive fields already REDACTED), for troubleshooting and auditing.
	RequestPayload string `json:"request_payload,omitempty"`
	// PrevHash / Hash form a tamper-evident hash chain: Hash = SHA256(PrevHash + canonical record JSON).
	// Any modified field makes the Hash mismatch, which is detected by VerifyIntegrity (audit tamper detection).
	PrevHash string `json:"prev_hash,omitempty"`
	Hash     string `json:"hash,omitempty"`
}

type RouteStep struct {
	ChannelID     string `json:"channel_id"`
	UpstreamModel string `json:"upstream_model"`
	Status        string `json:"status"`
	Error         string `json:"error,omitempty"`
	StepRole      string `json:"step_role,omitempty"`      // primary / backup / last_resort
	WithinStep    bool   `json:"within_step,omitempty"`    // true when this is a provider-fallback within the same logical step
	LatencyMs     int64  `json:"latency_ms,omitempty"`     // total elapsed time of this attempt (including multi-Key rotation), for the diagnostics page
	MaxPrice      *int   `json:"max_price,omitempty"`      // effective max_price constraint for this attempt
	MaxLatencyMs  *int   `json:"max_latency_ms,omitempty"` // effective max_latency_ms constraint
}

const (
	// maxLogs is the maximum number of log entries kept in memory; the oldest records are discarded when exceeded.
	maxLogs = 500
	// compactAfter is the number of appends allowed between two full compactions. The append-log file entry count
	// is therefore limited to about 2*maxLogs, preventing unbounded disk growth from append-only writes.
	compactAfter = maxLogs
	// maxLogFileBytes is the disk size limit of the append log; it is compacted immediately once exceeded.
	maxLogFileBytes = 8 << 20
)

type Service struct {
	mu       sync.RWMutex
	logs     []RequestLog
	filePath string
	// appended / appendedBytes record the number of entries and bytes appended since the last full compaction.
	appended      int
	appendedBytes int64
}

func NewService() *Service {
	homeDir, _ := os.UserHomeDir()
	filePath := filepath.Join(homeDir, ".seasagi", "logs.json")

	svc := &Service{
		logs:     make([]RequestLog, 0, 128),
		filePath: filePath,
	}
	svc.loadFromDisk()
	return svc
}

func (s *Service) loadFromDisk() {
	data, err := os.ReadFile(s.filePath)
	if err != nil || len(data) == 0 {
		return
	}

	// The new format is an append log (JSONL, ordered oldest to newest within the file); the old format is a whole-file JSON array
	// (newest first). Both must be readable so historical logs are not lost after an upgrade.
	if ordered, ok := parseLogLines(data); ok {
		if len(ordered) > maxLogs {
			ordered = ordered[len(ordered)-maxLogs:]
		}
		loaded := make([]RequestLog, len(ordered))
		for i := range ordered {
			loaded[i] = ordered[len(ordered)-1-i]
		}
		// Backfill the hash chain for historical (unsigned) data so old logs are not falsely reported as a "broken chain".
		if !logsHaveIntegrity(loaded) {
			backfillHashes(loaded)
		}
		s.logs = loaded
		return
	}

	var loaded []RequestLog
	if err := json.Unmarshal(data, &loaded); err != nil {
		return
	}
	if len(loaded) > maxLogs {
		loaded = loaded[:maxLogs]
	}
	// Backfill the hash chain for historical (unsigned) data so old logs are not falsely reported as a "broken chain".
	if !logsHaveIntegrity(loaded) {
		backfillHashes(loaded)
	}
	s.logs = loaded
	// The old format is a whole-file JSON array, which append writes would corrupt; migrate to JSONL immediately after loading.
	s.persistToDisk()
}

// parseLogLines parses the append log line by line. Returns ok=false if any line is not a standalone JSON object,
// so the caller falls back to parsing the legacy whole-file JSON array.
func parseLogLines(data []byte) ([]RequestLog, bool) {
	var logs []RequestLog
	sawLine := false
	for _, raw := range bytes.Split(data, []byte("\n")) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var l RequestLog
		if err := json.Unmarshal(line, &l); err != nil {
			return nil, false
		}
		sawLine = true
		logs = append(logs, l)
	}
	return logs, sawLine
}

// computeLogHash computes the hash of a single record: SHA256(prevHash + canonical JSON). Canonicalization excludes
// the Hash field itself so the hash covers only the record content and the previous link.
func computeLogHash(prevHash string, log RequestLog) string {
	log.Hash = ""
	data, err := json.Marshal(log)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(append([]byte(prevHash), data...))
	return hex.EncodeToString(sum[:])
}

// logsHaveIntegrity reports whether all records already carry a hash.
func logsHaveIntegrity(logs []RequestLog) bool {
	for i := range logs {
		if logs[i].Hash == "" {
			return false
		}
	}
	return true
}

// backfillHashes recomputes the hash chain from the oldest record to the newest (logs are ordered newest first).
func backfillHashes(logs []RequestLog) {
	for i := len(logs) - 1; i >= 0; i-- {
		prev := genesisHash
		if i < len(logs)-1 {
			prev = logs[i+1].Hash
		}
		logs[i].PrevHash = prev
		logs[i].Hash = computeLogHash(prev, logs[i])
	}
}

// Dir returns the directory that holds the persisted request log file.
func (s *Service) Dir() string {
	return filepath.Dir(s.filePath)
}

// persistToDisk fully rewrites the log file (JSONL, ordered oldest to newest).
// Only called on low-frequency paths such as compaction and clearing; the hot path uses appendLogToDisk.
func (s *Service) persistToDisk() {
	var buf bytes.Buffer
	for i := len(s.logs) - 1; i >= 0; i-- {
		line, err := json.Marshal(s.logs[i])
		if err != nil {
			return
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}

	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		logging.Warningf("logs: create dir for %s failed: %v", s.filePath, err)
		return
	}
	tmpFile := s.filePath + ".tmp"
	if err := os.WriteFile(tmpFile, buf.Bytes(), 0600); err != nil {
		logging.Warningf("logs: write temp file %s failed: %v", tmpFile, err)
		return
	}
	if err := os.Rename(tmpFile, s.filePath); err != nil {
		logging.Warningf("logs: rename %s -> %s failed: %v", tmpFile, s.filePath, err)
		return
	}
	s.appended = 0
	s.appendedBytes = 0
}

// appendLogToDisk appends a single record (O(1) IO), avoiding a full rewrite of the log file on every request.
func (s *Service) appendLogToDisk(log RequestLog) bool {
	line, err := json.Marshal(log)
	if err != nil {
		logging.Warningf("logs: marshal record failed: %v", err)
		return false
	}
	if err := os.MkdirAll(filepath.Dir(s.filePath), 0700); err != nil {
		logging.Warningf("logs: create dir for %s failed: %v", s.filePath, err)
		return false
	}
	f, err := os.OpenFile(s.filePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		logging.Warningf("logs: open %s for append failed: %v", s.filePath, err)
		return false
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		logging.Warningf("logs: append record to %s failed: %v", s.filePath, err)
		return false
	}
	s.appended++
	s.appendedBytes += int64(len(line) + 1)
	return true
}

// maybeCompact performs a full compaction when too many entries have been appended or the file is too large,
// bringing the on-disk entry count down to maxLogs. The caller must hold s.mu.
func (s *Service) maybeCompact() {
	if s.appended >= compactAfter || s.appendedBytes >= maxLogFileBytes {
		s.persistToDisk()
	}
}

func (s *Service) RecordLog(log RequestLog) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if log.CreatedAt == "" {
		log.CreatedAt = time.Now().Format(time.RFC3339)
	}

	// Redact free-text fields before the record is hashed or persisted:
	// upstream error text and route traces can echo API keys, email
	// addresses, or phone numbers, and the on-disk log must not keep them
	// in the clear. Redaction happens before hashing so the hash chain
	// covers exactly what is stored.
	log.RouteTrace = logging.RedactText(log.RouteTrace)
	log.AppliedConstraints = logging.RedactText(log.AppliedConstraints)
	log.RequestPayload = logging.RedactText(log.RequestPayload)
	log.RequestBody = logging.RedactText(log.RequestBody)
	if log.ErrorMessage != nil {
		redacted := logging.RedactText(*log.ErrorMessage)
		log.ErrorMessage = &redacted
	}
	for i := range log.RouteSteps {
		log.RouteSteps[i].Error = logging.RedactText(log.RouteSteps[i].Error)
	}

	// Compute the tamper-evident hash chain: PrevHash points to the hash of the current newest record.
	log.PrevHash = genesisHash
	if len(s.logs) > 0 {
		log.PrevHash = s.logs[0].Hash
	}
	log.Hash = computeLogHash(log.PrevHash, log)

	s.logs = append([]RequestLog{log}, s.logs...)
	if len(s.logs) > maxLogs {
		s.logs = s.logs[:maxLogs]
	}

	// The hot path only appends one record instead of rewriting the whole file per request; compaction happens after the threshold is reached.
	if s.appendLogToDisk(log) {
		s.maybeCompact()
	}

	return nil
}

func (s *Service) ListLogs(limit, offset int) ([]RequestLog, error) {
	return s.ListLogsFiltered(limit, offset, "", "", "", "", "")
}

// GetIntentScenarioStats aggregates the intent distribution of recent logs by scenario (M4.5).
// ponytail: 500 in-memory logs are counted linearly without an index/time bucket; add time bucketing when a trend chart is needed.
func (s *Service) GetIntentScenarioStats() []map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	counts := make(map[string]int)
	total := 0
	for _, l := range s.logs {
		if l.IntentScenario == "" {
			continue
		}
		counts[l.IntentScenario]++
		total++
	}
	stats := make([]map[string]any, 0, len(counts))
	for scenario, count := range counts {
		share := 0.0
		if total > 0 {
			share = float64(count) / float64(total)
		}
		stats = append(stats, map[string]any{
			"scenario": scenario,
			"count":    count,
			"share":    share,
		})
	}
	sort.Slice(stats, func(i, j int) bool { return stats[i]["count"].(int) > stats[j]["count"].(int) })
	return stats
}

func (s *Service) ListLogsFiltered(limit, offset int, status, channelID, timeFrom, timeTo, keyword string) ([]RequestLog, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	filtered := s.logs
	if status != "" {
		filtered = filterByStatus(filtered, status)
	}
	if channelID != "" {
		filtered = filterByChannel(filtered, channelID)
	}
	if timeFrom != "" || timeTo != "" {
		filtered = filterByTimeRange(filtered, timeFrom, timeTo)
	}
	if keyword != "" {
		filtered = filterByKeyword(filtered, keyword)
	}

	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 100
	}
	if offset >= len(filtered) {
		return []RequestLog{}, nil
	}

	end := offset + limit
	if end > len(filtered) {
		end = len(filtered)
	}

	result := make([]RequestLog, 0, end-offset)
	result = append(result, filtered[offset:end]...)
	return result, nil
}

func filterByStatus(logs []RequestLog, status string) []RequestLog {
	var result []RequestLog
	for _, l := range logs {
		if l.Status == status {
			result = append(result, l)
		}
	}
	return result
}

func filterByChannel(logs []RequestLog, channelID string) []RequestLog {
	var result []RequestLog
	for _, l := range logs {
		if l.ChannelID == channelID {
			result = append(result, l)
		}
	}
	return result
}

func filterByTimeRange(logs []RequestLog, timeFrom, timeTo string) []RequestLog {
	var result []RequestLog
	fromTime, _ := time.Parse(time.RFC3339, timeFrom)
	toTime, _ := time.Parse(time.RFC3339, timeTo)
	for _, l := range logs {
		t, err := time.Parse(time.RFC3339, l.CreatedAt)
		if err != nil {
			continue
		}
		if !fromTime.IsZero() && t.Before(fromTime) {
			continue
		}
		if !toTime.IsZero() && t.After(toTime) {
			continue
		}
		result = append(result, l)
	}
	return result
}

func filterByKeyword(logs []RequestLog, keyword string) []RequestLog {
	kw := strings.ToLower(keyword)
	var result []RequestLog
	for _, l := range logs {
		if strings.Contains(strings.ToLower(l.LogicalModelName), kw) ||
			strings.Contains(strings.ToLower(l.ChannelID), kw) ||
			strings.Contains(strings.ToLower(l.UpstreamModel), kw) ||
			strings.Contains(strings.ToLower(l.RouteTrace), kw) ||
			(l.ErrorMessage != nil && strings.Contains(strings.ToLower(*l.ErrorMessage), kw)) ||
			strings.Contains(strings.ToLower(l.RequestID), kw) {
			result = append(result, l)
		}
	}
	return result
}

func (s *Service) ClearLogs() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.logs = nil
	s.persistToDisk()

	return nil
}

// VerifyIntegrity validates the hash chain and returns the index of the first record that fails verification; -1 means the chain is intact.
// Tampering (modifying/deleting/replacing) with any record field causes its hash or link to mismatch and be detected.
func (s *Service) VerifyIntegrity() int {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for i, l := range s.logs {
		if l.Hash == "" || l.Hash != computeLogHash(l.PrevHash, l) {
			return i
		}
		// Adjacent link: the current record's PrevHash should equal the hash of the next (older) record.
		if i+1 < len(s.logs) && l.PrevHash != s.logs[i+1].Hash {
			return i
		}
	}
	return -1
}
