package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Fake enterprise relay implementing the TM-4 tunnel protocol the way
// relay-gateway does: NDJSON request frames down the connect stream,
// signed response frames back via /tunnel/respond.
type fakeTunnelRelay struct {
	secret string
	nodeID string

	mu       sync.Mutex
	connW    http.ResponseWriter
	flush    http.Flusher
	frames   []tunnelResponseFrame
	framesCh chan tunnelResponseFrame
}

func (f *fakeTunnelRelay) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/tunnel/connect", func(w http.ResponseWriter, r *http.Request) {
		if !f.verify(r, "/tunnel/connect", nil) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		fl, _ := w.(http.Flusher)
		f.mu.Lock()
		f.connW, f.flush = w, fl
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		fl.Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/tunnel/respond", func(w http.ResponseWriter, r *http.Request) {
		var raw strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			raw.Write(buf[:n])
			if err != nil {
				break
			}
		}
		body := []byte(raw.String())
		if !f.verify(r, "/tunnel/respond", body) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		var frame tunnelResponseFrame
		if err := json.Unmarshal(body, &frame); err != nil {
			http.Error(w, "bad frame", http.StatusBadRequest)
			return
		}
		f.framesCh <- frame
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

func (f *fakeTunnelRelay) verify(r *http.Request, path string, body []byte) bool {
	secret := f.secret
	ts := r.Header.Get(nodeHeaderTs)
	sig := r.Header.Get(nodeHeaderSig)
	if r.Header.Get(nodeHeaderID) != f.nodeID || ts == "" || sig == "" {
		return false
	}
	return tunnelSign(secret, ts, path, body) == sig
}

func (f *fakeTunnelRelay) pushRequest(t *testing.T, frame tunnelRequestFrame) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		w, fl := f.connW, f.flush
		f.mu.Unlock()
		if w != nil {
			raw, _ := json.Marshal(frame)
			if _, err := fmt.Fprintf(w, "%s\n", raw); err != nil {
				t.Fatalf("push frame: %v", err)
			}
			fl.Flush()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("client never connected to fake relay")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// End-to-end: relay pushes a signed node request down the tunnel, the
// client executes it through NodeProxy against its local upstream, and
// the response streams back as frames.
func TestNodeTunnelEndToEnd(t *testing.T) {
	upstream, rec := newRecordingUpstream(t, "/v1/chat/completions", "tunnel-ok")
	svc := newIntegrationGateway(t, writeIntegrationConfig(t, upstream.URL, nil))
	withNodeSecret(t, "node-secret")

	relay := &fakeTunnelRelay{secret: "node-secret", nodeID: "nd_tun1", framesCh: make(chan tunnelResponseFrame, 32)}
	srv := httptest.NewServer(relay.handler())
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go RunNodeTunnel(ctx, srv.URL, "nd_tun1", svc)

	body := []byte(`{"model":"test-model","messages":[{"role":"user","content":"hi"}]}`)
	req, _ := http.NewRequest(http.MethodPost, "http://node.local/node/v1/chat/completions", strings.NewReader(string(body)))
	signNodeRequest(req, "node-secret", body)
	frame := tunnelRequestFrame{
		Type: "request", RequestID: "tun_test1", Method: "POST",
		Path: "/node/v1/chat/completions", Headers: map[string]string{},
		BodyB64: base64.StdEncoding.EncodeToString(body),
	}
	for k, vs := range req.Header {
		if len(vs) > 0 {
			frame.Headers[k] = vs[0]
		}
	}
	relay.pushRequest(t, frame)

	var assembled strings.Builder
	var firstStatus int
	deadline := time.After(10 * time.Second)
	for {
		select {
		case fr := <-relay.framesCh:
			if fr.Seq == 0 {
				firstStatus = fr.Status
			}
			if fr.BodyB64 != "" {
				chunk, _ := base64.StdEncoding.DecodeString(fr.BodyB64)
				assembled.Write(chunk)
			}
			if fr.Error != "" {
				t.Fatalf("tunnel error frame: %s", fr.Error)
			}
			if fr.Final {
				goto done
			}
		case <-deadline:
			t.Fatal("timed out waiting for tunnel response frames")
		}
	}
done:
	if firstStatus != http.StatusOK {
		t.Fatalf("first frame status = %d, want 200 (body: %s)", firstStatus, assembled.String())
	}
	if !strings.Contains(assembled.String(), "tunnel-ok") {
		t.Fatalf("assembled response missing upstream marker: %s", assembled.String())
	}
	rec.mu.Lock()
	hits := len(rec.bodies)
	rec.mu.Unlock()
	if hits != 1 {
		t.Fatalf("upstream hits = %d, want 1", hits)
	}
	_ = bufio.NewReader
}
