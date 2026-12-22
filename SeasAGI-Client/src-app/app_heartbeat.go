package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// MSG-4 (2026-12-18, 私信.12.18.md): the client's standalone
// heartbeat. TM-7's presence used to ride the 30-second market
// report loop; the heartbeat is now its own loop on the cadence the
// server expects — once at startup, then every 10 minutes while
// logged in. The server records the caller's IP and account email
// from the request itself and returns any pending server→client
// messages (private messages / ads) in the heartbeat response, which
// is the only inbound channel a desktop client has.

const heartbeatInterval = 10 * time.Minute

// heartbeatTimeout bounds a single heartbeat request (Neeke,
// 2026-12-18): if the platform has not answered within 60 seconds
// the request is aborted and the connection closed, so a stuck
// heartbeat never holds a server connection or blocks the loop.
const heartbeatTimeout = 60 * time.Second

// clientMessagesEvent is emitted to the frontend when a heartbeat
// delivers new messages, so the UI can toast and bump the badge.
const clientMessagesEvent = "client-messages-received"

// ClientMessage mirrors the server's clientmessage.Message.
type ClientMessage struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // dm | ad
	Title       string `json:"title"`
	Body        string `json:"body"`
	LinkURL     string `json:"link_url,omitempty"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at,omitempty"`
	DeliveredAt string `json:"delivered_at,omitempty"`
	ReadAt      string `json:"read_at,omitempty"`
	DismissedAt string `json:"dismissed_at,omitempty"`
}

// startHeartbeat runs the 10-minute heartbeat loop for the app's
// lifetime. Safe to call more than once.
func (a *App) startHeartbeat(ctx context.Context) {
	if !atomic.CompareAndSwapInt32(&a.heartbeatRunning, 0, 1) {
		return
	}
	go func() {
		defer atomic.StoreInt32(&a.heartbeatRunning, 0)
		a.heartbeatTick()
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.heartbeatTick()
			}
		}
	}()
}

func (a *App) heartbeatTick() {
	if !a.authSvc.IsLoggedIn() {
		return
	}
	deviceID := a.ensureDeviceID()
	if deviceID == "" {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"device_id":   deviceID,
		"app_version": buildinfo.Version,
		"os":          runtime.GOOS + "/" + runtime.GOARCH,
		"timezone":    a.localTimezone(),
	})
	ctx, cancel := context.WithTimeout(context.Background(), heartbeatTimeout)
	defer cancel()
	status, respBody, err := a.authSvc.DoPlatformRequestContext(ctx, http.MethodPost, "/client/presence", body)
	if err != nil || status != http.StatusOK {
		return
	}
	var resp struct {
		Data struct {
			Messages []ClientMessage `json:"messages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil || len(resp.Data.Messages) == 0 {
		return
	}
	fresh := a.mergeInbox(resp.Data.Messages)
	if len(fresh) > 0 && a.ctx != nil {
		wailsruntime.EventsEmit(a.ctx, clientMessagesEvent, fresh)
	}
}

// mergeInbox adds newly delivered messages to the local cache,
// skipping ones already known, and returns only the new arrivals,
// newest first (the server sends oldest first; the arrival toast
// shows fresh[0], which must be the newest message, not the oldest
// of the batch — REV-6).
func (a *App) mergeInbox(incoming []ClientMessage) []ClientMessage {
	a.msgMu.Lock()
	defer a.msgMu.Unlock()
	known := make(map[string]bool, len(a.msgInbox))
	for _, m := range a.msgInbox {
		known[m.ID] = true
	}
	var fresh []ClientMessage
	for _, m := range incoming {
		if known[m.ID] {
			continue
		}
		a.msgInbox = append([]ClientMessage{m}, a.msgInbox...)
		fresh = append([]ClientMessage{m}, fresh...)
	}
	return fresh
}

// GetClientMessages returns the inbox: a fresh copy from the server
// when reachable (the server is the authority — it knows about
// recalls and dismissals on other devices), the local cache
// otherwise.
func (a *App) GetClientMessages() []ClientMessage {
	if a.authSvc.IsLoggedIn() {
		status, respBody, err := a.authSvc.DoPlatformRequest(http.MethodGet, "/client/messages", nil)
		if err == nil && status == http.StatusOK {
			var resp struct {
				Data []ClientMessage `json:"data"`
			}
			if json.Unmarshal(respBody, &resp) == nil && resp.Data != nil {
				a.msgMu.Lock()
				a.msgInbox = resp.Data
				a.msgMu.Unlock()
				return resp.Data
			}
		}
	}
	a.msgMu.Lock()
	defer a.msgMu.Unlock()
	out := make([]ClientMessage, len(a.msgInbox))
	copy(out, a.msgInbox)
	return out
}

// GetUnreadClientMessageCount counts cached messages never opened.
func (a *App) GetUnreadClientMessageCount() int {
	a.msgMu.Lock()
	defer a.msgMu.Unlock()
	n := 0
	for _, m := range a.msgInbox {
		if m.ReadAt == "" && m.DismissedAt == "" {
			n++
		}
	}
	return n
}

// AckClientMessage reports a read or dismiss action to the server
// and mirrors it in the local cache.
func (a *App) AckClientMessage(id, action string) error {
	body, _ := json.Marshal(map[string]any{"action": action})
	status, _, err := a.authSvc.DoPlatformRequest(http.MethodPost, "/client/messages/"+id+"/ack", body)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("message ack failed with status %d", status)
	}
	a.msgMu.Lock()
	defer a.msgMu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	for i := range a.msgInbox {
		if a.msgInbox[i].ID != id {
			continue
		}
		switch action {
		case "read":
			if a.msgInbox[i].ReadAt == "" {
				a.msgInbox[i].ReadAt = now
			}
		case "dismiss":
			if a.msgInbox[i].DismissedAt == "" {
				a.msgInbox[i].DismissedAt = now
			}
		}
	}
	return nil
}
