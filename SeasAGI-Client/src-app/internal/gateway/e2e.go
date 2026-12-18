package gateway

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TM-18: end-to-end encryption for Token Market node calls
// (design: Token市场.12.17.md §8).
//
// The buyer's gateway seals the request body to the seller node's
// X25519 public key before it leaves the machine; the enterprise
// relay only ever handles the envelope (routing metadata in
// cleartext, payload as ciphertext). The seller's gateway (NodeProxy)
// decrypts locally, runs the normal local chain, seals the response
// back in frames, and signs a usage attestation the relay settles
// from. All primitives are Go standard library: X25519 ECDH,
// HKDF-SHA256 key derivation, AES-256-GCM.

const (
	e2eHeader           = "X-SeasAGI-E2E"
	nodeHeaderRequestID = "X-SeasAGI-Request-Id"

	e2eVersion   = 1
	e2eFrameSize = 32 * 1024
)

// e2eEnvelope is the sealed request document the relay forwards
// opaquely. Only the metadata fields are cleartext — they are the
// same fields the relay reads from a plaintext body today.
type e2eEnvelope struct {
	E2E       int    `json:"e2e"`
	V         int    `json:"v"`
	Req       string `json:"req"`
	Model     string `json:"model"`
	Stream    bool   `json:"stream"`
	MaxTokens int64  `json:"max_tokens,omitempty"`
	Eph       string `json:"eph"`
	Nonce     string `json:"nonce"`
	CT        string `json:"ct"`
}

// e2eFrame is one line of the sealed response stream: either a data
// frame (ct) or the terminal attestation frame (attest).
type e2eFrame struct {
	E2E    int    `json:"e2e"`
	Seq    int    `json:"seq"`
	CT     string `json:"ct,omitempty"`
	Attest string `json:"attest,omitempty"`
}

func e2eDeriveKey(shared []byte, direction, grantID, reqID string) ([]byte, error) {
	info := "seasagi-e2e-v1/" + direction + "\n" + grantID + "\n" + reqID
	key, err := hkdfSHA256(shared, nil, []byte(info), 32)
	if err != nil {
		return nil, err
	}
	return key, nil
}

func hkdfSHA256(secret, salt, info []byte, length int) ([]byte, error) {
	// crypto/hkdf (Go 1.24+, standard library).
	return hkdf.Key(sha256.New, secret, salt, string(info), length)
}

func e2eSeal(key, aad, plaintext []byte) (nonce, ct []byte, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, err
	}
	return nonce, gcm.Seal(nil, nonce, plaintext, aad), nil
}

func e2eOpen(key, aad, nonce, ct []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("bad nonce size")
	}
	return gcm.Open(nil, nonce, ct, aad)
}

func e2eRequestAAD(grantID, reqID, model string) []byte {
	return []byte(grantID + "\n" + reqID + "\n" + model)
}

func e2eFrameAAD(grantID, reqID string, seq int) []byte {
	return []byte(grantID + "\n" + reqID + "\n" + strconv.Itoa(seq))
}

// sealE2ERequest seals a market request body to the seller node's
// public key (base64 X25519). It returns the envelope bytes and the
// response key + request id the caller must keep to open the reply.
func sealE2ERequest(nodePubB64, grantID string, body []byte) (envelope []byte, respKey []byte, reqID string, err error) {
	pubRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(nodePubB64))
	if err != nil || len(pubRaw) != 32 {
		return nil, nil, "", fmt.Errorf("invalid node e2e public key")
	}
	nodePub, err := ecdh.X25519().NewPublicKey(pubRaw)
	if err != nil {
		return nil, nil, "", err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	shared, err := eph.ECDH(nodePub)
	if err != nil {
		return nil, nil, "", err
	}
	idBytes := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, idBytes); err != nil {
		return nil, nil, "", err
	}
	reqID = "e2e_" + hex.EncodeToString(idBytes)

	var meta struct {
		Model               string `json:"model"`
		Stream              bool   `json:"stream"`
		MaxTokens           *int64 `json:"max_tokens"`
		MaxCompletionTokens *int64 `json:"max_completion_tokens"`
	}
	_ = json.Unmarshal(body, &meta)
	var maxTokens int64
	switch {
	case meta.MaxTokens != nil:
		maxTokens = *meta.MaxTokens
	case meta.MaxCompletionTokens != nil:
		maxTokens = *meta.MaxCompletionTokens
	}

	reqKey, err := e2eDeriveKey(shared, "request", grantID, reqID)
	if err != nil {
		return nil, nil, "", err
	}
	nonce, ct, err := e2eSeal(reqKey, e2eRequestAAD(grantID, reqID, meta.Model), body)
	if err != nil {
		return nil, nil, "", err
	}
	respKey, err = e2eDeriveKey(shared, "response", grantID, reqID)
	if err != nil {
		return nil, nil, "", err
	}
	env := e2eEnvelope{
		E2E: 1, V: e2eVersion, Req: reqID, Model: meta.Model, Stream: meta.Stream,
		MaxTokens: maxTokens,
		Eph:       base64.StdEncoding.EncodeToString(eph.PublicKey().Bytes()),
		Nonce:     base64.StdEncoding.EncodeToString(nonce),
		CT:        base64.StdEncoding.EncodeToString(ct),
	}
	out, err := json.Marshal(env)
	if err != nil {
		return nil, nil, "", err
	}
	return out, respKey, reqID, nil
}

// openE2ERequest is the seller side: decrypt an envelope with the
// node private key, returning the plaintext body and the response
// key for sealing the reply.
func openE2ERequest(priv *ecdh.PrivateKey, envelopeBody []byte, grantID string) (*e2eEnvelope, []byte, []byte, error) {
	var env e2eEnvelope
	if err := json.Unmarshal(envelopeBody, &env); err != nil {
		return nil, nil, nil, fmt.Errorf("invalid e2e envelope: %w", err)
	}
	if env.E2E != 1 || env.V != e2eVersion {
		return nil, nil, nil, fmt.Errorf("unsupported e2e envelope version")
	}
	ephRaw, err := base64.StdEncoding.DecodeString(env.Eph)
	if err != nil || len(ephRaw) != 32 {
		return nil, nil, nil, fmt.Errorf("invalid ephemeral key in envelope")
	}
	ephPub, err := ecdh.X25519().NewPublicKey(ephRaw)
	if err != nil {
		return nil, nil, nil, err
	}
	shared, err := priv.ECDH(ephPub)
	if err != nil {
		return nil, nil, nil, err
	}
	reqKey, err := e2eDeriveKey(shared, "request", grantID, env.Req)
	if err != nil {
		return nil, nil, nil, err
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("invalid envelope nonce")
	}
	ct, err := base64.StdEncoding.DecodeString(env.CT)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("invalid envelope ciphertext")
	}
	plain, err := e2eOpen(reqKey, e2eRequestAAD(grantID, env.Req, env.Model), nonce, ct)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("envelope decryption failed: %w", err)
	}
	respKey, err := e2eDeriveKey(shared, "response", grantID, env.Req)
	if err != nil {
		return nil, nil, nil, err
	}
	return &env, plain, respKey, nil
}

// --- node private key (seller side) ---

var (
	nodeE2EMu  sync.RWMutex
	nodeE2EKey *ecdh.PrivateKey
)

// SetNodeE2EPrivateKey installs the node's X25519 private key
// (base64) used to open sealed market requests. Empty clears it.
func SetNodeE2EPrivateKey(b64 string) {
	nodeE2EMu.Lock()
	defer nodeE2EMu.Unlock()
	nodeE2EKey = nil
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != 32 {
		return
	}
	if key, err := ecdh.X25519().NewPrivateKey(raw); err == nil {
		nodeE2EKey = key
	}
}

// NodeE2EPublicKey returns the base64 public key matching the
// installed private key ("" when none).
func NodeE2EPublicKey() string {
	nodeE2EMu.RLock()
	defer nodeE2EMu.RUnlock()
	if nodeE2EKey == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(nodeE2EKey.PublicKey().Bytes())
}

func currentNodeE2EPrivateKey() *ecdh.PrivateKey {
	nodeE2EMu.RLock()
	defer nodeE2EMu.RUnlock()
	return nodeE2EKey
}

// GenerateNodeE2EKeyPair creates a fresh node keypair, returning
// (privateB64, publicB64).
func GenerateNodeE2EKeyPair() (string, string, error) {
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(key.Bytes()),
		base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

// --- replay protection (seller side) ---

var e2eSeenRequests = struct {
	sync.Mutex
	m map[string]time.Time
}{m: make(map[string]time.Time)}

// claimE2ERequest records a sealed request id; false means replay.
func claimE2ERequest(reqID string) bool {
	if reqID == "" {
		return false
	}
	now := time.Now()
	e2eSeenRequests.Lock()
	defer e2eSeenRequests.Unlock()
	for id, at := range e2eSeenRequests.m {
		if now.Sub(at) > 5*time.Minute {
			delete(e2eSeenRequests.m, id)
		}
	}
	if _, seen := e2eSeenRequests.m[reqID]; seen {
		return false
	}
	e2eSeenRequests.m[reqID] = now
	return true
}

// --- response sealing (seller side) ---

// e2eEncryptWriter turns the plaintext response stream produced by
// the local gateway chain into sealed frames. The terminal frame
// carries the signed usage attestation for the relay.
type e2eEncryptWriter struct {
	http.ResponseWriter
	key     []byte
	grantID string
	reqID   string

	seq     int
	buf     bytes.Buffer
	started bool
	status  int
	attest  string
}

func newE2EEncryptWriter(w http.ResponseWriter, key []byte, grantID, reqID string) *e2eEncryptWriter {
	return &e2eEncryptWriter{ResponseWriter: w, key: key, grantID: grantID, reqID: reqID, status: http.StatusOK}
}

func (w *e2eEncryptWriter) WriteHeader(code int) { w.status = code }

func (w *e2eEncryptWriter) Write(p []byte) (int, error) {
	w.buf.Write(p)
	for w.buf.Len() >= e2eFrameSize {
		if err := w.flushFrame(); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *e2eEncryptWriter) Flush() {
	_ = w.flushFrame()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// SetAttestation attaches the signed usage attestation emitted as
// the terminal frame by Finish.
func (w *e2eEncryptWriter) SetAttestation(v string) { w.attest = v }

// Finish flushes the remaining plaintext and the attestation frame.
func (w *e2eEncryptWriter) Finish() {
	_ = w.flushFrame()
	if w.attest != "" {
		line, _ := json.Marshal(e2eFrame{E2E: 1, Seq: w.seq, Attest: w.attest})
		w.seq++
		_, _ = w.ResponseWriter.Write(append(line, '\n'))
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *e2eEncryptWriter) flushFrame() error {
	if w.buf.Len() == 0 && w.started {
		return nil
	}
	if !w.started {
		h := w.ResponseWriter.Header()
		h.Set(e2eHeader, "1")
		h.Del("Content-Length") // framed body length differs from plaintext
		w.ResponseWriter.WriteHeader(w.status)
		w.started = true
	}
	if w.buf.Len() == 0 {
		return nil
	}
	chunk := w.buf.Bytes()
	nonce, ct, err := e2eSeal(w.key, e2eFrameAAD(w.grantID, w.reqID, w.seq), chunk)
	if err != nil {
		return err
	}
	frame := struct {
		e2eFrame
		Nonce string `json:"nonce"`
	}{e2eFrame{E2E: 1, Seq: w.seq, CT: base64.StdEncoding.EncodeToString(ct)},
		base64.StdEncoding.EncodeToString(nonce)}
	w.seq++
	w.buf.Reset()
	line, _ := json.Marshal(frame)
	_, err = w.ResponseWriter.Write(append(line, '\n'))
	return err
}

// --- response opening (buyer side) ---

// e2eDecryptReader reassembles the plaintext response from sealed
// frames, verifying order and authenticity. The attestation frame
// is consumed silently. Any framing/decryption failure surfaces as
// a read error — the buyer never renders garbage as content.
type e2eDecryptReader struct {
	io.ReadCloser
	scanner *bufio.Reader
	key     []byte
	grantID string
	reqID   string
	seq     int
	plain   bytes.Buffer
	done    bool
	err     error
}

func newE2EDecryptReader(rc io.ReadCloser, key []byte, grantID, reqID string) *e2eDecryptReader {
	return &e2eDecryptReader{
		ReadCloser: rc,
		scanner:    bufio.NewReader(rc),
		key:        key, grantID: grantID, reqID: reqID,
	}
}

func (r *e2eDecryptReader) Read(p []byte) (int, error) {
	for r.plain.Len() == 0 {
		if r.err != nil {
			return 0, r.err
		}
		if r.done {
			return 0, io.EOF
		}
		if err := r.nextFrame(); err != nil {
			if err == io.EOF {
				r.done = true
				if r.plain.Len() == 0 {
					return 0, io.EOF
				}
				break
			}
			r.err = err
			return 0, err
		}
	}
	return r.plain.Read(p)
}

// maxE2EFrameLine bounds one framed line (a 32KB plaintext chunk is
// ~44KB in base64; 2MB is generous headroom) so a broken or hostile
// node cannot make the buyer buffer an unbounded line (TM-23,
// review hardening).
const maxE2EFrameLine = 2 << 20

func (r *e2eDecryptReader) readFrameLine() ([]byte, error) {
	var buf []byte
	for {
		frag, err := r.scanner.ReadSlice('\n')
		buf = append(buf, frag...)
		if len(buf) > maxE2EFrameLine {
			return nil, errors.New("sealed response frame exceeds size limit")
		}
		switch err {
		case nil:
			return buf, nil
		case bufio.ErrBufferFull:
			continue
		default:
			return buf, err
		}
	}
}

func (r *e2eDecryptReader) nextFrame() error {
	line, err := r.readFrameLine()
	if len(line) == 0 {
		return err
	}
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		if err != nil {
			return err
		}
		return nil
	}
	var frame struct {
		e2eFrame
		Nonce string `json:"nonce"`
	}
	if jerr := json.Unmarshal(trimmed, &frame); jerr != nil || frame.E2E != 1 {
		return fmt.Errorf("sealed response is not framed (possible downgrade or node error)")
	}
	if frame.Seq != r.seq {
		return fmt.Errorf("sealed response frame out of order: got %d want %d", frame.Seq, r.seq)
	}
	r.seq++
	if frame.Attest != "" {
		r.done = true
		return nil
	}
	nonce, derr := base64.StdEncoding.DecodeString(frame.Nonce)
	if derr != nil {
		return fmt.Errorf("bad frame nonce")
	}
	ct, derr := base64.StdEncoding.DecodeString(frame.CT)
	if derr != nil {
		return fmt.Errorf("bad frame ciphertext")
	}
	plain, derr := e2eOpen(r.key, e2eFrameAAD(r.grantID, r.reqID, frame.Seq), nonce, ct)
	if derr != nil {
		return fmt.Errorf("sealed response frame failed authentication")
	}
	r.plain.Write(plain)
	if err != nil { // final line without trailing newline
		return nil
	}
	return nil
}

// --- usage attestation (seller builds, relay verifies) ---

// usageAttestation mirrors the relay's canonical form:
// HMAC-SHA256(secret, request_id \n grant_id \n input \n output \n ts),
// transported as base64url(json) + "." + hex(mac).
type usageAttestation struct {
	RequestID    string `json:"request_id"`
	GrantID      string `json:"grant_id"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Ts           int64  `json:"ts"`
}

func buildUsageAttestation(secret string, a usageAttestation) string {
	mac := hmac.New(sha256.New, []byte(secret))
	for i, part := range []string{
		a.RequestID, a.GrantID,
		strconv.FormatInt(a.InputTokens, 10),
		strconv.FormatInt(a.OutputTokens, 10),
		strconv.FormatInt(a.Ts, 10),
	} {
		if i > 0 {
			mac.Write([]byte("\n"))
		}
		mac.Write([]byte(part))
	}
	raw, _ := json.Marshal(a)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + hex.EncodeToString(mac.Sum(nil))
}
