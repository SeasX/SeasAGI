package gateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/protocol"
)

// Constants related to the A-side node (Inbound Relay); must stay consistent with relay-gateway.
const (
	nodeHeaderTs    = "X-SeasAGI-Node-Ts"
	nodeHeaderSig   = "X-SeasAGI-Node-Sig"
	nodeHeaderID    = "X-SeasAGI-Node-Id"
	nodeHeaderModel = "X-Upstream-Model"
	nodePathPrefix  = "/node"
	nodeSigTTL      = 5 * time.Minute
)

type nodeAuthCtxKey struct{}

var (
	nodeSecretMu    sync.RWMutex
	nodeSecretValue string
)

// SetNodeSecret sets the node shared secret; an empty string means node mode is disabled.
func SetNodeSecret(secret string) {
	nodeSecretMu.Lock()
	nodeSecretValue = secret
	nodeSecretMu.Unlock()
}

// NodeSecretConfigured reports whether a node secret is configured.
func NodeSecretConfigured() bool {
	nodeSecretMu.RLock()
	defer nodeSecretMu.RUnlock()
	return nodeSecretValue != ""
}

func currentNodeSecret() string {
	nodeSecretMu.RLock()
	defer nodeSecretMu.RUnlock()
	return nodeSecretValue
}

// NodeProxy is the A-side node entry point: after verifying the enterprise relay's HMAC signature, it reuses the local forwarding chain.
// Only this entry point is exposed, so nodes do not need to expose the local /v1/* endpoints to the public internet.
func (s *Service) NodeProxy(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	defer r.Body.Close()

	if !verifyNodeSignature(r, body) {
		writeJSONError(w, http.StatusUnauthorized, "invalid node signature")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, nodePathPrefix)
	if path == "" {
		path = "/v1/chat/completions"
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), nodeAuthCtxKey{}, true))
	// TM-6: count what this node served for the 30s activity report
	// (grant + upstream model come from the relay's signed headers).
	capture := &usageCaptureWriter{ResponseWriter: w}
	s.handleChat(capture, r, formatForPath(path))
	if grantID := r.Header.Get("X-Grant-Id"); grantID != "" {
		in, out := extractUsage(capture.tail)
		recordMarketActivity("seller", grantID, r.Header.Get(nodeHeaderModel), in, out)
	}
}

// verifyNodeSignature validates HMAC-SHA256(secret, ts + "\n" + path + "\n" + sha256(body)) and the time window.
func verifyNodeSignature(r *http.Request, body []byte) bool {
	secret := currentNodeSecret()
	if secret == "" {
		return false
	}
	ts := r.Header.Get(nodeHeaderTs)
	sig := r.Header.Get(nodeHeaderSig)
	if ts == "" || sig == "" {
		return false
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	delta := time.Since(time.Unix(sec, 0))
	if delta > nodeSigTTL || delta < -nodeSigTTL {
		return false
	}

	bodySum := sha256.Sum256(body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("\n"))
	mac.Write([]byte(r.URL.Path))
	mac.Write([]byte("\n"))
	mac.Write([]byte(hex.EncodeToString(bodySum[:])))
	expected := hex.EncodeToString(mac.Sum(nil))

	return subtle.ConstantTimeCompare([]byte(expected), []byte(sig)) == 1
}

// formatForPath infers the source protocol from the request path.
func formatForPath(path string) protocol.Format {
	switch {
	case strings.HasPrefix(path, "/v1/messages"):
		return protocol.FormatAnthropic
	case strings.HasPrefix(path, "/v1/responses"):
		return protocol.FormatOpenAIResponses
	case strings.HasPrefix(path, "/v1beta"):
		return protocol.FormatGemini
	default:
		return protocol.FormatOpenAIChat
	}
}
