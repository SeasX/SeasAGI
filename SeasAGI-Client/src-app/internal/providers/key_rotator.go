package providers

import (
	"sync"
	"sync/atomic"
)

// KeyRotator round-robins across multiple API keys.
//
// Note: SetKeys is a no-op when the key list is unchanged and does not reset the rotation index —
// otherwise every request would start from keys[0] and multi-key channels would only ever use the
// first key. "Blacklisting" failed keys is handled by CooldownManager (with expiry and persistence);
// this type only handles sequential rotation.
type KeyRotator struct {
	mu    sync.RWMutex
	keys  []string
	index atomic.Int64
}

func NewKeyRotator(keys []string) *KeyRotator {
	if len(keys) == 0 {
		keys = []string{""}
	}
	return &KeyRotator{keys: append([]string(nil), keys...)}
}

// Next returns the next key to use (round-robin).
func (kr *KeyRotator) Next() string {
	kr.mu.RLock()
	defer kr.mu.RUnlock()

	if len(kr.keys) == 0 {
		return ""
	}
	if len(kr.keys) == 1 {
		return kr.keys[0]
	}

	idx := kr.index.Add(1) - 1
	return kr.keys[idx%int64(len(kr.keys))]
}

// Current returns the key selected by the most recent Next.
func (kr *KeyRotator) Current() string {
	kr.mu.RLock()
	defer kr.mu.RUnlock()

	if len(kr.keys) == 0 {
		return ""
	}
	idx := kr.index.Load()
	if idx == 0 {
		return kr.keys[0]
	}
	return kr.keys[(idx-1)%int64(len(kr.keys))]
}

// SetKeys updates the key list. The rotation index is preserved when the list contents are unchanged.
func (kr *KeyRotator) SetKeys(keys []string) {
	if len(keys) == 0 {
		keys = []string{""}
	}
	kr.mu.Lock()
	defer kr.mu.Unlock()
	if equalKeys(kr.keys, keys) {
		return
	}
	kr.keys = append([]string(nil), keys...)
	kr.index.Store(0)
}

func (kr *KeyRotator) Count() int {
	kr.mu.RLock()
	defer kr.mu.RUnlock()
	return len(kr.keys)
}

func equalKeys(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
