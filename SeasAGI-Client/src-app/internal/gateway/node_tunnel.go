package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TM-4 outbound tunnel, client side (2026-12-17). Sellers without a
// public address keep one long-lived connection to the enterprise
// relay; the relay pushes authorized market requests down it as
// NDJSON frames and this client executes them through the very same
// NodeProxy chain used for direct node traffic (signature verified
// locally, credentials never leave this machine), streaming the
// response back as signed response frames.

const (
	tunnelConnectPath = "/tunnel/connect"
	tunnelRespondPath = "/tunnel/respond"
	tunnelChunkSize   = 32 << 10
)

type tunnelRequestFrame struct {
	Type      string            `json:"type"`
	RequestID string            `json:"request_id"`
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Headers   map[string]string `json:"headers"`
	BodyB64   string            `json:"body_b64,omitempty"`
}

type tunnelResponseFrame struct {
	Type      string            `json:"type"`
	RequestID string            `json:"request_id"`
	Seq       int               `json:"seq"`
	Status    int               `json:"status,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	BodyB64   string            `json:"body_b64,omitempty"`
	Final     bool              `json:"final"`
	Error     string            `json:"error,omitempty"`
}

func tunnelSign(secret, ts, path string, body []byte) string {
	bodySum := sha256.Sum256(body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("\n"))
	mac.Write([]byte(path))
	mac.Write([]byte("\n"))
	mac.Write([]byte(hex.EncodeToString(bodySum[:])))
	return hex.EncodeToString(mac.Sum(nil))
}

func tunnelAuthHeaders(secret, nodeID, path string, body []byte) http.Header {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	h := http.Header{}
	h.Set(nodeHeaderID, nodeID)
	h.Set(nodeHeaderTs, ts)
	h.Set(nodeHeaderSig, tunnelSign(secret, ts, path, body))
	return h
}

// RunNodeTunnel maintains the outbound tunnel until ctx is cancelled,
// reconnecting with backoff. relayBase is the enterprise relay base
// URL; nodeID is this node's platform id.
func RunNodeTunnel(ctx context.Context, relayBase, nodeID string, svc *Service) {
	relayBase = strings.TrimRight(relayBase, "/")
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		connectedFor := runTunnelOnce(ctx, relayBase, nodeID, svc)
		if connectedFor > time.Minute {
			backoff = 2 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

func runTunnelOnce(ctx context.Context, relayBase, nodeID string, svc *Service) time.Duration {
	start := time.Now()
	secret := currentNodeSecret()
	if secret == "" || nodeID == "" || relayBase == "" {
		return 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, relayBase+tunnelConnectPath, nil)
	if err != nil {
		return 0
	}
	req.Header = tunnelAuthHeaders(secret, nodeID, tunnelConnectPath, nil)
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0
	}
	reader := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimRight(line, "\n")
			// Dispatch on the parsed frame type — a substring check
			// for "ping" would also swallow a request frame whose
			// headers happen to contain that literal (TM-14).
			var frame tunnelRequestFrame
			if len(line) > 0 && json.Unmarshal(line, &frame) == nil && frame.Type == "request" {
				go executeTunnelRequest(ctx, relayBase, nodeID, secret, svc, frame)
			}
		}
		if err != nil {
			return time.Since(start)
		}
	}
}

func executeTunnelRequest(ctx context.Context, relayBase, nodeID, secret string, svc *Service, frame tunnelRequestFrame) {
	body, _ := base64.StdEncoding.DecodeString(frame.BodyB64)
	req, err := http.NewRequestWithContext(ctx, frame.Method, "http://node.local"+frame.Path, bytes.NewReader(body))
	if err != nil {
		postTunnelFrame(ctx, relayBase, nodeID, secret, tunnelResponseFrame{
			RequestID: frame.RequestID, Final: true, Error: "bad request frame",
		})
		return
	}
	for k, v := range frame.Headers {
		req.Header.Set(k, v)
	}
	w := &tunnelResponseWriter{
		ctx: ctx, relayBase: relayBase, nodeID: nodeID, secret: secret,
		requestID: frame.RequestID, header: http.Header{},
	}
	svc.NodeProxy(w, req)
	w.finish()
}

// tunnelResponseWriter streams a NodeProxy response back as frames.
type tunnelResponseWriter struct {
	ctx       context.Context
	relayBase string
	nodeID    string
	secret    string
	requestID string

	header http.Header
	status int
	buf    bytes.Buffer
	seq    int
	sent   bool
	mu     sync.Mutex
}

func (w *tunnelResponseWriter) Header() http.Header { return w.header }

func (w *tunnelResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *tunnelResponseWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.buf.Write(p)
	for w.buf.Len() >= tunnelChunkSize {
		w.flushLocked(false)
	}
	return len(p), nil
}

func (w *tunnelResponseWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushLocked(false)
}

func (w *tunnelResponseWriter) finish() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushLocked(true)
}

func (w *tunnelResponseWriter) flushLocked(final bool) {
	chunk := w.buf.Bytes()
	frame := tunnelResponseFrame{RequestID: w.requestID, Seq: w.seq, Final: final}
	if !w.sent {
		frame.Status = w.status
		frame.Headers = map[string]string{}
		for k, vs := range w.header {
			if len(vs) > 0 {
				frame.Headers[k] = vs[0]
			}
		}
		w.sent = true
	}
	if len(chunk) > 0 {
		frame.BodyB64 = base64.StdEncoding.EncodeToString(chunk)
		w.buf.Reset()
	}
	w.seq++
	postTunnelFrame(w.ctx, w.relayBase, w.nodeID, w.secret, frame)
}

func postTunnelFrame(ctx context.Context, relayBase, nodeID, secret string, frame tunnelResponseFrame) {
	frame.Type = "response"
	raw, err := json.Marshal(frame)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, relayBase+tunnelRespondPath, bytes.NewReader(raw))
	if err != nil {
		return
	}
	req.Header = tunnelAuthHeaders(secret, nodeID, tunnelRespondPath, raw)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

var _ = fmt.Sprintf
