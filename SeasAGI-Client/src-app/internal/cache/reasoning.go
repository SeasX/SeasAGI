package cache

import (
	"sync"
	"time"
)

// ReasoningCache caches reasoning_content for reinjection in multi-turn conversations
type ReasoningCache struct {
	mu    sync.Mutex
	store map[string][]ReasoningEntry
	ttl   time.Duration
}

// ReasoningEntry is a reasoning cache entry
type ReasoningEntry struct {
	Content   string    `json:"content"`
	Timestamp time.Time `json:"timestamp"`
}

// NewReasoningCache creates a reasoning cache
func NewReasoningCache(ttlHours int) *ReasoningCache {
	if ttlHours <= 0 {
		ttlHours = 1
	}
	return &ReasoningCache{
		store: make(map[string][]ReasoningEntry),
		ttl:   time.Duration(ttlHours) * time.Hour,
	}
}

// Put stores the reasoning content
func (c *ReasoningCache) Put(sessionKey string, reasoning string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store[sessionKey] = append(c.store[sessionKey], ReasoningEntry{
		Content:   reasoning,
		Timestamp: time.Now(),
	})
}

// Get gets the reasoning content
func (c *ReasoningCache) Get(sessionKey string) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entries, ok := c.store[sessionKey]
	if !ok || len(entries) == 0 {
		return nil, false
	}
	// Filter out expired entries
	var result []string
	now := time.Now()
	for _, e := range entries {
		if now.Sub(e.Timestamp) <= c.ttl {
			result = append(result, e.Content)
		}
	}
	if len(result) == 0 {
		delete(c.store, sessionKey)
		return nil, false
	}
	return result, true
}

// Reinject reinjects the cached reasoning content into messages
func (c *ReasoningCache) Reinject(messages []map[string]any, sessionKey string) []map[string]any {
	reasonings, ok := c.Get(sessionKey)
	if !ok || len(reasonings) == 0 {
		return messages
	}

	// Find the position of the first assistant message and inject reasoning before it
	var result []map[string]any
	injected := false
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if !injected && role == "assistant" {
			// Inject reasoning as the prefix of the assistant message
			for _, r := range reasonings {
				result = append(result, map[string]any{
					"role":    "assistant",
					"content": r,
				})
			}
			injected = true
		}
		result = append(result, msg)
	}
	if !injected {
		// No assistant message, append to the end
		for _, r := range reasonings {
			result = append(messages, map[string]any{
				"role":    "assistant",
				"content": r,
			})
		}
		return result
	}
	return result
}

// Cleanup purges expired entries
func (c *ReasoningCache) Cleanup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for key, entries := range c.store {
		var valid []ReasoningEntry
		for _, e := range entries {
			if now.Sub(e.Timestamp) <= c.ttl {
				valid = append(valid, e)
			}
		}
		if len(valid) == 0 {
			delete(c.store, key)
		} else {
			c.store[key] = valid
		}
	}
}

// Delete deletes the session's reasoning cache
func (c *ReasoningCache) Delete(sessionKey string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.store, sessionKey)
}
