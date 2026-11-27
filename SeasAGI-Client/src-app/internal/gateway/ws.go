package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SeasAGI/SeasAGI-Client/internal/httpguard"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

const (
	wsReadTimeout = 120 * time.Second
	wsPingPeriod  = 30 * time.Second
	wsWriteWait   = 10 * time.Second
)

// WSBridge handles WebSocket connections for real-time chat.
// All requests entering via WebSocket reuse the gateway HTTP main chain (auth / rate limiting / DLP / routing /
// forwarding / accounting), ensuring WebSocket is not a governance blind spot.
type WSBridge struct {
	upgrader websocket.Upgrader
	svc      *Service
	mu       sync.RWMutex
	conns    map[*websocket.Conn]string // conn -> verified access token
	writeMu  sync.Mutex                 // gorilla connections do not support concurrent writes; serialize all writes
}

// NewWSBridge creates a new WebSocket bridge bound to the gateway service.
func NewWSBridge(svc *Service) *WSBridge {
	return &WSBridge{
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				// Clients without an Origin (CLI/SDK) are allowed; browsers must come from the local machine or be same-origin with Host,
				// preventing arbitrary web pages from using the user's browser to connect to the local gateway (CL-S9).
				origin := strings.TrimSpace(r.Header.Get("Origin"))
				if origin == "" {
					return true
				}
				if httpguard.IsLocalOrigin(origin) {
					return true
				}
				u, err := url.Parse(origin)
				if err != nil {
					return false
				}
				return strings.EqualFold(u.Host, r.Host)
			},
		},
		svc:   svc,
		conns: make(map[*websocket.Conn]string),
	}
}

// WSMessage is the message format exchanged over WebSocket.
// It mirrors the HTTP API request format for consistency.
type WSMessage struct {
	Type      string          `json:"type"`       // "chat", "models", "ping"
	Request   json.RawMessage `json:"request"`    // The actual API request body
	RequestID string          `json:"request_id"` // Client-generated ID for response correlation
}

// WSResponse is the response sent back over WebSocket.
type WSResponse struct {
	Type      string          `json:"type"`       // "chat", "chat_chunk", "models", "pong", "error"
	RequestID string          `json:"request_id"` // Matches the request ID
	Status    int             `json:"status"`     // HTTP status code equivalent
	Data      json.RawMessage `json:"data"`       // Response data
	Error     string          `json:"error,omitempty"`
}

// HandleWS handles a WebSocket connection upgrade and message loop.
func (wb *WSBridge) HandleWS(w http.ResponseWriter, r *http.Request) {
	token, ok := wb.authorize(r)
	if !ok {
		http.Error(w, "Invalid access token", http.StatusUnauthorized)
		return
	}

	conn, err := wb.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	// ENH-8 T3: record realtime session duration and message count for usage observability.
	sessionStart := time.Now()
	messageCount := 0
	defer func() {
		logging.Infof("ws realtime session closed: duration_ms=%d messages=%d", time.Since(sessionStart).Milliseconds(), messageCount)
	}()

	wb.mu.Lock()
	wb.conns[conn] = token
	wb.mu.Unlock()

	defer func() {
		wb.mu.Lock()
		delete(wb.conns, conn)
		wb.mu.Unlock()
	}()

	// Set read deadline for idle connections
	conn.SetReadDeadline(time.Now().Add(wsReadTimeout))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(wsReadTimeout))
		return nil
	})

	// Start ping ticker to keep the connection alive and detect half-open peers.
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(wsPingPeriod)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				wb.writeMu.Lock()
				conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
				err := conn.WriteMessage(websocket.PingMessage, nil)
				wb.writeMu.Unlock()
				if err != nil {
					return
				}
			}
		}
	}()

	for {
		messageType, msgBytes, err := conn.ReadMessage()
		if err != nil {
			break
		}
		messageCount++

		var msg WSMessage
		if err := json.Unmarshal(msgBytes, &msg); err != nil {
			wb.sendError(conn, "", fmt.Sprintf("invalid message format: %v", err))
			continue
		}

		switch msg.Type {
		case "ping":
			wb.sendMessage(conn, WSResponse{
				Type:      "pong",
				RequestID: msg.RequestID,
				Status:    200,
			})
		case "chat":
			// MAG-5: text-frame chat frames get the same pre-call entity/injection governance as HTTP.
			// Binary frames and non-JSON payloads are left untouched so the WS protocol is never broken.
			if messageType == websocket.TextMessage {
				if allowed, detail := wb.governTextFrame(&msg); !allowed {
					wb.sendError(conn, msg.RequestID, detail)
					continue
				}
			}
			wb.handleChatRequest(conn, msg)
		case "models":
			wb.handleModelsRequest(conn, msg)
		default:
			wb.sendError(conn, msg.RequestID, fmt.Sprintf("unknown message type: %s", msg.Type))
		}
	}
}

// authorize validates the WebSocket client's access token: prefer Authorization: Bearer,
// then fall back to the ?token= query parameter (the browser WebSocket API cannot set custom request headers).
func (wb *WSBridge) authorize(r *http.Request) (string, bool) {
	if wb.svc == nil {
		return "", false
	}
	token := ""
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		token = strings.TrimSpace(auth[7:])
	}
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	return token, wb.svc.tokenMatches(token)
}

// handleChatRequest handles a chat request received over WebSocket by reusing the HTTP main chain,
// returning the real upstream response (auth / rate limiting / DLP / routing / accounting all take effect).
func (wb *WSBridge) handleChatRequest(conn *websocket.Conn, msg WSMessage) {
	token := wb.tokenFor(conn)
	status, body := wb.svc.ServeGatewayRequest("/v1/chat/completions", msg.Request, token)
	wb.sendMessage(conn, WSResponse{
		Type:      "chat",
		RequestID: msg.RequestID,
		Status:    status,
		Data:      body,
	})
}

// governTextFrame runs the shared pre-call entity/injection governance on a
// text-frame chat message (MAG-5). It returns allowed=false with the block
// detail when policy forbids the request; masked content is written back into
// the frame's request so the forwarded body carries the masked text. Binary
// frames and non-chat / non-JSON frames are always allowed so the protocol is
// not disturbed.
func (wb *WSBridge) governTextFrame(msg *WSMessage) (bool, string) {
	if wb == nil || wb.svc == nil || wb.svc.security == nil || wb.svc.configSvc == nil {
		return true, ""
	}
	if msg == nil || msg.Type != "chat" || len(msg.Request) == 0 {
		return true, ""
	}
	var body map[string]any
	if err := json.Unmarshal(msg.Request, &body); err != nil || body == nil {
		return true, ""
	}
	secCfg := wb.svc.configSvc.GetSecurityConfig()
	finding, maskedHits := wb.svc.security.governRequestBody(secCfg, body)
	if finding.Block {
		detail := finding.Detail
		if detail == "" {
			detail = "Request blocked by security policy"
		}
		return false, detail
	}
	if maskedHits > 0 {
		if out, err := json.Marshal(body); err == nil {
			msg.Request = out
		}
	}
	return true, ""
}

// handleModelsRequest processes a list models request over WebSocket.
func (wb *WSBridge) handleModelsRequest(conn *websocket.Conn, msg WSMessage) {
	status, body := wb.svc.ServeGatewayRequest("/v1/models", nil, wb.tokenFor(conn))
	wb.sendMessage(conn, WSResponse{
		Type:      "models",
		RequestID: msg.RequestID,
		Status:    status,
		Data:      body,
	})
}

// tokenFor returns the access token verified when the connection was established.
func (wb *WSBridge) tokenFor(conn *websocket.Conn) string {
	wb.mu.RLock()
	defer wb.mu.RUnlock()
	return wb.conns[conn]
}

// sendMessage sends a WSResponse to a specific connection.
func (wb *WSBridge) sendMessage(conn *websocket.Conn, resp WSResponse) {
	data, err := json.Marshal(resp)
	if err != nil {
		return
	}
	wb.writeMu.Lock()
	defer wb.writeMu.Unlock()
	conn.WriteMessage(websocket.TextMessage, data)
}

// sendError sends an error response to a specific connection.
func (wb *WSBridge) sendError(conn *websocket.Conn, requestID, errMsg string) {
	wb.sendMessage(conn, WSResponse{
		Type:      "error",
		RequestID: requestID,
		Status:    400,
		Error:     errMsg,
	})
}

// ActiveConnections returns the number of active WebSocket connections.
func (wb *WSBridge) ActiveConnections() int {
	wb.mu.RLock()
	defer wb.mu.RUnlock()
	return len(wb.conns)
}

// CloseAll closes all active WebSocket connections.
func (wb *WSBridge) CloseAll() {
	wb.mu.Lock()
	defer wb.mu.Unlock()
	for conn := range wb.conns {
		conn.Close()
		delete(wb.conns, conn)
	}
}
