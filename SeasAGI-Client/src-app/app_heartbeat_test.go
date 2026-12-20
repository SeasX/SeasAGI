package main

import "testing"

// MSG-4: heartbeat deliveries merge into the inbox cache once, and
// the unread badge counts only messages neither read nor dismissed.
func TestMergeInboxDedupesAndCountsUnread(t *testing.T) {
	a := &App{}
	m1 := ClientMessage{ID: "msg_1", Kind: "dm", Title: "one"}
	m2 := ClientMessage{ID: "msg_2", Kind: "ad", Title: "two"}

	fresh := a.mergeInbox([]ClientMessage{m1, m2})
	if len(fresh) != 2 {
		t.Fatalf("fresh = %d, want 2", len(fresh))
	}
	// REV-6: fresh is newest-first — the toast shows fresh[0], which
	// must be m2 (the later message), not m1.
	if fresh[0].ID != "msg_2" || fresh[1].ID != "msg_1" {
		t.Fatalf("fresh order = [%s %s], want [msg_2 msg_1]", fresh[0].ID, fresh[1].ID)
	}
	if got := a.GetUnreadClientMessageCount(); got != 2 {
		t.Fatalf("unread = %d, want 2", got)
	}
	// Same delivery again (heartbeat retry): nothing new.
	if fresh := a.mergeInbox([]ClientMessage{m1}); len(fresh) != 0 {
		t.Fatalf("re-delivery fresh = %d, want 0", len(fresh))
	}
	a.msgMu.Lock()
	a.msgInbox[1].ReadAt = "2026-12-18T00:00:00Z" // m1 sits behind m2 (prepend order)
	a.msgMu.Unlock()
	if got := a.GetUnreadClientMessageCount(); got != 1 {
		t.Fatalf("unread after read = %d, want 1", got)
	}
}
