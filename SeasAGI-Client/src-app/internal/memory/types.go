package memory

import (
	"time"
)

// MemoryEntry is a memory entry
type MemoryEntry struct {
	ID        string    `json:"id"`
	Content   string    `json:"content"`
	Category  string    `json:"category"` // fact / preference / instruction / context
	CreatedAt time.Time `json:"created_at"`
	Relevance float64   `json:"relevance"`
}

// MemoryConfig is the memory configuration
type MemoryConfig struct {
	Enabled        bool `json:"enabled"`
	MaxEntries     int  `json:"max_entries"`
	InjectionCount int  `json:"injection_count"` // number of entries injected each time
	TTLHours       int  `json:"ttl_hours"`
}

// MemoryStore is the memory storage interface
type MemoryStore interface {
	Store(entry *MemoryEntry) error
	Retrieve(query string, limit int) ([]MemoryEntry, error)
	List() ([]MemoryEntry, error)
	Delete(id string) error
	Cleanup(ttl time.Duration) error
}
