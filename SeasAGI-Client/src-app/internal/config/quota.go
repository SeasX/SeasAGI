package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// KeyQuota is a per-key USD quota.
//
// Quota state is persisted to a JSON file and survives process restarts; when no path is specified it degrades to an in-memory-only mode
// (for tests or scenarios where persistence is not enabled).
type KeyQuota struct {
	mu     sync.Mutex
	quotas map[string]*quotaEntry
	path   string
}

type quotaEntry struct {
	MonthlyLimitUSD float64   `json:"monthly_limit_usd"`
	UsedUSD         float64   `json:"used_usd"`
	ResetAt         time.Time `json:"reset_at"`
}

// DefaultQuotaPath returns the default quota persistence path: ~/.seasagi/key_quotas.json.
func DefaultQuotaPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".seasagi", "key_quotas.json")
}

// NewKeyQuota creates an in-memory-only quota manager (no persistence).
func NewKeyQuota() *KeyQuota {
	return &KeyQuota{quotas: make(map[string]*quotaEntry)}
}

// NewPersistentKeyQuota creates a quota manager with persistence.
// An empty path is equivalent to NewKeyQuota; a load failure does not block startup and only logs a warning.
func NewPersistentKeyQuota(path string) *KeyQuota {
	q := &KeyQuota{quotas: make(map[string]*quotaEntry), path: path}
	q.load()
	return q
}

// load restores quota state from disk.
func (q *KeyQuota) load() {
	if q.path == "" {
		return
	}
	data, err := os.ReadFile(q.path)
	if err != nil {
		if !os.IsNotExist(err) {
			logging.Warningf("key quota: read %s failed: %v", q.path, err)
		}
		return
	}
	var loaded map[string]*quotaEntry
	if err := json.Unmarshal(data, &loaded); err != nil {
		logging.Warningf("key quota: decode %s failed: %v", q.path, err)
		return
	}
	for key, entry := range loaded {
		if entry != nil {
			q.quotas[key] = entry
		}
	}
}

// persistLocked atomically writes quota state; the caller must already hold q.mu.
func (q *KeyQuota) persistLocked() {
	if q.path == "" {
		return
	}
	data, err := json.MarshalIndent(q.quotas, "", "  ")
	if err != nil {
		logging.Warningf("key quota: encode failed: %v", err)
		return
	}
	dir := filepath.Dir(q.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		logging.Warningf("key quota: create dir %s failed: %v", dir, err)
		return
	}
	tmp := q.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		logging.Warningf("key quota: write %s failed: %v", tmp, err)
		return
	}
	if err := os.Rename(tmp, q.path); err != nil {
		logging.Warningf("key quota: rename %s failed: %v", q.path, err)
	}
}

// SetQuota sets the monthly quota for a key.
func (q *KeyQuota) SetQuota(keyID string, monthlyLimitUSD float64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.quotas[keyID] = &quotaEntry{
		MonthlyLimitUSD: monthlyLimitUSD,
		UsedUSD:         0,
		ResetAt:         nextMonthStart(time.Now()),
	}
	q.persistLocked()
}

// GetQuota gets the quota info for a key.
func (q *KeyQuota) GetQuota(keyID string) (monthlyLimit, usedUSD float64, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	entry, exists := q.quotas[keyID]
	if !exists {
		return 0, 0, false
	}
	if q.checkReset(keyID, entry) {
		q.persistLocked()
	}
	return entry.MonthlyLimitUSD, entry.UsedUSD, true
}

// Deduct deducts quota and returns whether it succeeded.
func (q *KeyQuota) Deduct(keyID string, costUSD float64) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	entry, exists := q.quotas[keyID]
	if !exists {
		return true // no quota limit
	}
	if q.checkReset(keyID, entry) {
		defer q.persistLocked()
	}
	if entry.MonthlyLimitUSD > 0 && entry.UsedUSD+costUSD > entry.MonthlyLimitUSD {
		return false // over quota
	}
	entry.UsedUSD += costUSD
	q.persistLocked()
	return true
}

// RemoveQuota deletes the quota.
func (q *KeyQuota) RemoveQuota(keyID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.quotas, keyID)
	q.persistLocked()
}

// checkReset checks whether a monthly reset is needed and returns whether one occurred.
func (q *KeyQuota) checkReset(keyID string, entry *quotaEntry) bool {
	if time.Now().After(entry.ResetAt) {
		entry.UsedUSD = 0
		entry.ResetAt = nextMonthStart(time.Now())
		return true
	}
	return false
}

// nextMonthStart returns the first day of the next month.
func nextMonthStart(t time.Time) time.Time {
	year := t.Year()
	month := t.Month() + 1
	if month > 12 {
		year++
		month = 1
	}
	return time.Date(year, month, 1, 0, 0, 0, 0, t.Location())
}
