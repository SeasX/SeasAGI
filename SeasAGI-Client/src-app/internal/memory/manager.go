package memory

import (
	"strings"
	"sync"
	"time"
)

// Manager is the memory manager
type Manager struct {
	mu     sync.Mutex
	store  MemoryStore
	config MemoryConfig
}

// NewManager creates a memory manager
func NewManager(store MemoryStore, cfg MemoryConfig) *Manager {
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 100
	}
	if cfg.InjectionCount <= 0 {
		cfg.InjectionCount = 5
	}
	if cfg.TTLHours <= 0 {
		cfg.TTLHours = 168 // default 7 days
	}
	return &Manager{store: store, config: cfg}
}

// ExtractAndStore extracts memories from the conversation and stores them
func (m *Manager) ExtractAndStore(messages []map[string]any, sessionKey string) error {
	if !m.config.Enabled {
		return nil
	}

	for _, msg := range messages {
		role, _ := msg["role"].(string)
		content, _ := msg["content"].(string)
		if content == "" {
			continue
		}

		// Extract preferences/instructions from user messages
		if role == "user" {
			if entry := extractPreference(content); entry != nil {
				if err := m.store.Store(entry); err != nil {
					return err
				}
			}
			if entry := extractInstruction(content); entry != nil {
				if err := m.store.Store(entry); err != nil {
					return err
				}
			}
		}

		// Extract facts from assistant messages
		if role == "assistant" {
			if entry := extractFact(content); entry != nil {
				if err := m.store.Store(entry); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// RetrieveAndInject retrieves relevant memories and injects them into messages
func (m *Manager) RetrieveAndInject(messages []map[string]any, query string) ([]map[string]any, error) {
	if !m.config.Enabled {
		return messages, nil
	}

	entries, err := m.store.Retrieve(query, m.config.InjectionCount)
	if err != nil || len(entries) == 0 {
		return messages, nil
	}

	// Build the memory injection text
	var sb strings.Builder
	sb.WriteString("[Relevant memories from previous conversations]\n")
	for _, e := range entries {
		sb.WriteString("- ")
		sb.WriteString(e.Content)
		sb.WriteString("\n")
	}

	// Inject into the system message
	var result []map[string]any
	injected := false
	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if role == "system" && !injected {
			if content, ok := msg["content"].(string); ok {
				msg["content"] = content + "\n\n" + sb.String()
			}
			injected = true
		}
		result = append(result, msg)
	}

	if !injected {
		// Insert a system message at the beginning
		result = append([]map[string]any{
			{"role": "system", "content": sb.String()},
		}, messages...)
	}

	return result, nil
}

// ListMemories lists all memories
func (m *Manager) ListMemories() ([]MemoryEntry, error) {
	return m.store.List()
}

// DeleteMemory deletes a memory
func (m *Manager) DeleteMemory(id string) error {
	return m.store.Delete(id)
}

// AddMemory manually adds a memory
func (m *Manager) AddMemory(content, category string) error {
	if !m.config.Enabled {
		return nil
	}
	return m.store.Store(&MemoryEntry{
		Content:   content,
		Category:  category,
		Relevance: 1.0,
	})
}

// Cleanup removes expired memories
func (m *Manager) Cleanup() {
	m.store.Cleanup(time.Duration(m.config.TTLHours) * time.Hour)
}

// extractPreference extracts preferences from a user message
func extractPreference(content string) *MemoryEntry {
	lower := strings.ToLower(content)
	if strings.Contains(lower, "i prefer") || strings.Contains(lower, "i like") || strings.Contains(lower, "i always") {
		return &MemoryEntry{
			Content:   content,
			Category:  "preference",
			Relevance: 0.8,
		}
	}
	return nil
}

// extractInstruction extracts instructions from a user message
func extractInstruction(content string) *MemoryEntry {
	lower := strings.ToLower(content)
	if strings.Contains(lower, "always ") || strings.Contains(lower, "never ") || strings.Contains(lower, "remember that") {
		return &MemoryEntry{
			Content:   content,
			Category:  "instruction",
			Relevance: 0.9,
		}
	}
	return nil
}

// extractFact extracts facts from an assistant message
func extractFact(content string) *MemoryEntry {
	// Simplified: long replies may contain useful facts
	if len(content) > 100 && (strings.Contains(content, "is") || strings.Contains(content, "are") || strings.Contains(content, "was")) {
		// Extract only the first 200 characters as the fact summary
		fact := content
		if len(fact) > 200 {
			fact = fact[:200] + "..."
		}
		return &MemoryEntry{
			Content:   fact,
			Category:  "fact",
			Relevance: 0.5,
		}
	}
	return nil
}
