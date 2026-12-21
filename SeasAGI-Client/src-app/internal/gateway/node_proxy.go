package gateway

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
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
	// TM-18: a sealed (end-to-end encrypted) market call is opened
	// here, on the seller's own machine — the relay only forwarded
	// the envelope.
	if r.Header.Get(e2eHeader) == "1" {
		s.serveSealedNodeRequest(w, r, body, path)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r = r.WithContext(context.WithValue(r.Context(), nodeAuthCtxKey{}, true))
	// P0 reconciliation: hand the local chain the grant + relay
	// billing request id from the signed headers so the request log
	// and usage record carry the same ids as the platform ledger.
	r = r.WithContext(withMarketAttribution(r.Context(), marketAttribution{
		GrantID:        r.Header.Get("X-Grant-Id"),
		RelayRequestID: r.Header.Get(nodeHeaderRequestID),
	}))
	// TM-6: count what this node served for the 30s activity report
	// (grant + upstream model come from the relay's signed headers).
	capture := &usageCaptureWriter{ResponseWriter: w}
	s.handleChat(capture, r, formatForPath(path))
	if grantID := r.Header.Get("X-Grant-Id"); grantID != "" {
		in, out := extractUsage(capture.tail)
		recordMarketActivityResult("seller", grantID, r.Header.Get(nodeHeaderModel), in, out, capture.status >= 400)
	}
}

// serveSealedNodeRequest handles a sealed market call: decrypt the
// envelope with the node private key, run the normal local chain on
// the plaintext, seal the response back in frames, and sign the
// usage attestation the relay settles from (TM-18).
func (s *Service) serveSealedNodeRequest(w http.ResponseWriter, r *http.Request, envelopeBody []byte, path string) {
	grantID := r.Header.Get("X-Grant-Id")
	priv := currentNodeE2EPrivateKey()
	if priv == nil {
		writeJSONError(w, http.StatusBadRequest, "node does not accept sealed calls")
		return
	}
	env, plain, respKey, err := openE2ERequest(priv, envelopeBody, grantID)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "sealed request rejected")
		return
	}
	if !claimE2ERequest(env.Req) {
		writeJSONError(w, http.StatusConflict, "sealed request replay detected")
		return
	}
	plain = alignSealedRequestBody(plain, r.Header.Get(nodeHeaderModel), path)
	r.Body = io.NopCloser(bytes.NewReader(plain))
	r.ContentLength = int64(len(plain))
	r.Header.Del(e2eHeader)
	r = r.WithContext(context.WithValue(r.Context(), nodeAuthCtxKey{}, true))
	// P0 reconciliation: same attribution hand-off as the plain path.
	r = r.WithContext(withMarketAttribution(r.Context(), marketAttribution{
		GrantID:        grantID,
		RelayRequestID: r.Header.Get(nodeHeaderRequestID),
	}))

	enc := newE2EEncryptWriter(w, respKey, grantID, env.Req)
	capture := &usageCaptureWriter{ResponseWriter: enc}
	s.handleChat(capture, r, formatForPath(path))
	in, out := extractUsage(capture.tail)
	if grantID != "" {
		recordMarketActivityResult("seller", grantID, r.Header.Get(nodeHeaderModel), in, out, capture.status >= 400)
	}
	if secret := currentNodeSecret(); secret != "" && grantID != "" {
		attestation := buildUsageAttestation(secret, usageAttestation{
			RequestID:    r.Header.Get(nodeHeaderRequestID),
			GrantID:      grantID,
			InputTokens:  in,
			OutputTokens: out,
			Ts:           time.Now().Unix(),
		})
		enc.SetAttestation(attestation)
		// P0 reconciliation: keep the attestation this node produced
		// on the local usage record, so the seller can later prove
		// what it attested for this request id.
		if usageSvc := s.currentUsageService(); usageSvc != nil {
			usageSvc.AttachAttestation(r.Header.Get(nodeHeaderRequestID), attestation)
		}
	}
	enc.Finish()
}

// alignSealedRequestBody applies, on the seller's machine and on
// plaintext, the two adjustments the relay performs for unsealed
// calls but cannot perform on an envelope: pinning the upstream
// model from the signed header, and asking streaming chat upstreams
// for a final usage frame (the seller's attestation depends on real
// usage being present in the response).
func alignSealedRequestBody(body []byte, upstreamModel, path string) []byte {
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		return body
	}
	changed := false
	if upstreamModel != "" {
		if cur, _ := payload["model"].(string); cur != upstreamModel {
			payload["model"] = upstreamModel
			changed = true
		}
	}
	if strings.HasSuffix(path, "/chat/completions") {
		if stream, _ := payload["stream"].(bool); stream {
			opts, _ := payload["stream_options"].(map[string]any)
			if opts == nil {
				opts = map[string]any{}
			}
			if _, ok := opts["include_usage"]; !ok {
				opts["include_usage"] = true
				payload["stream_options"] = opts
				changed = true
			}
		}
	}
	if !changed {
		return body
	}
	out, err := json.Marshal(payload)
	if err != nil {
		return body
	}
	return out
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
