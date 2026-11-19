package mitm

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/config"
	"github.com/SeasAGI/SeasAGI-Client/internal/urlguard"
)

// Proxy is the MITM interception proxy server. It listens on a local port and intercepts HTTPS requests
// that match the rules (dynamically issuing certificates), transparently forwarding non-matching requests.
type Proxy struct {
	mu           sync.Mutex
	listener     net.Listener
	server       *http.Server
	ca           *CertificateAuthority
	rules        *Rules
	gatewayURL   string // http://127.0.0.1:4318
	accessToken  string // local gateway access token, injected before forwarding intercepted requests
	interceptLog InterceptLogger
	addr         string
	// P3-23: callback on the first interception of a source tool (for tray bubble notification).
	notifier        func(target, host string)
	notifiedTargets map[string]bool
}

// NewProxy creates a Proxy instance. addr is the listen address (e.g. ":8080"), gatewayURL is the local gateway address.
func NewProxy(addr string, ca *CertificateAuthority, rules *Rules, gatewayURL string, logger InterceptLogger) *Proxy {
	// CL-S11: only domains matching the interception rules may have leaf certificates issued by the trusted root.
	if ca != nil && rules != nil {
		ca.SetDomainPolicy(rules.Match)
	}
	return &Proxy{
		ca:           ca,
		rules:        rules,
		gatewayURL:   gatewayURL,
		interceptLog: logger,
		addr:         addr,
	}
}

// SetAccessToken sets the local gateway access token injected when forwarding intercepted requests.
func (p *Proxy) SetAccessToken(token string) {
	p.mu.Lock()
	p.accessToken = token
	p.mu.Unlock()
}

// injectAuth overrides the auth header of an intercepted request with the local access token. The intercepted SDK
// carries the vendor's own key, while the local gateway validates the local token; without rewriting it, forwarding would always 401.
func (p *Proxy) injectAuth(req *http.Request) {
	p.mu.Lock()
	token := p.accessToken
	p.mu.Unlock()
	if token == "" {
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	// The Anthropic SDK uses x-api-key; the gateway only validates Authorization, so remove it to avoid ambiguity.
	req.Header.Del("x-api-key")
}

// injectMITMHeaders injects source marker headers so the gateway can identify the source tool and endpoint of intercepted requests.
// It does not read or modify the request body, preserving the existing performance characteristics for streaming and large bodies.
func (p *Proxy) injectMITMHeaders(req *http.Request, originalHost string) {
	req.Header.Set(config.HeaderMITMSource, "1")
	req.Header.Set(config.HeaderMITMHost, originalHost)
	req.Header.Set(config.HeaderMITMEndpoint, req.URL.Path)
	if target := ResolveTarget(originalHost); target != nil {
		req.Header.Set(config.HeaderMITMTarget, target.ID)
	}
}

// SetInterceptNotifier sets the callback triggered on the first interception of a source tool (P3-23).
func (p *Proxy) SetInterceptNotifier(fn func(target, host string)) {
	p.mu.Lock()
	p.notifier = fn
	p.mu.Unlock()
}

// notifyNewIntercept triggers the callback once on the first interception of a source tool, avoiding repeated interruptions for the same tool.
func (p *Proxy) notifyNewIntercept(originalHost string) {
	p.mu.Lock()
	fn := p.notifier
	if fn == nil {
		p.mu.Unlock()
		return
	}
	target := ResolveTarget(originalHost)
	key := originalHost
	if target != nil {
		key = target.ID
	}
	if p.notifiedTargets == nil {
		p.notifiedTargets = make(map[string]bool)
	}
	if p.notifiedTargets[key] {
		p.mu.Unlock()
		return
	}
	p.notifiedTargets[key] = true
	p.mu.Unlock()
	fn(key, originalHost)
}

// Start starts the proxy server.
func (p *Proxy) Start(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.listener != nil {
		return fmt.Errorf("proxy already running")
	}

	listener, err := net.Listen("tcp", p.addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", p.addr, err)
	}
	p.listener = listener

	// Use the handler function directly instead of ServeMux—ServeMux routes the CONNECT method inconsistently
	p.server = &http.Server{
		Handler:           http.HandlerFunc(p.handleRequest),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		p.mu.Lock()
		srv := p.server
		p.mu.Unlock()
		if srv != nil {
			_ = srv.Serve(listener)
		}
	}()

	return nil
}

// Stop stops the proxy server. Idempotent.
func (p *Proxy) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.server == nil {
		return nil
	}

	_ = p.server.Close()
	p.server = nil
	p.listener = nil
	return nil
}

// IsHealthy determines whether the Proxy is running by probing the local TCP endpoint.
func (p *Proxy) IsHealthy() bool {
	p.mu.Lock()
	listener := p.listener
	p.mu.Unlock()
	if listener == nil {
		return false
	}
	addr := listener.Addr().String()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// handleRequest handles all incoming HTTP/HTTPS requests.
func (p *Proxy) handleRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleHTTP(w, r)
}

// gatewayAddr returns the host:port of the local gateway, avoiding an out-of-bounds panic from hardcoded slicing.
func (p *Proxy) gatewayAddr() string {
	return strings.TrimPrefix(p.gatewayURL, "http://")
}

// handleConnect handles HTTPS CONNECT tunnel requests.
// Domains matching the rules: intercept (dynamically issue certificate + forward to gateway after TLS interception).
// Non-matching domains: passthrough (establish a TCP tunnel, bidirectional io.Copy).
func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	// In CONNECT requests r.URL.Host may be empty, so it must be obtained from r.Host
	host := r.URL.Host
	if host == "" {
		host = r.Host
	}
	// Strip the port
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	// Prevent the local proxy from being used as a springboard to access loopback/link-local (including cloud metadata) targets (CL-S18).
	targetAddr := r.Host
	if targetAddr == "" {
		targetAddr = host
	}
	if err := urlguard.ValidateProxyTarget(targetAddr); err != nil {
		http.Error(w, "proxy target not allowed", http.StatusForbidden)
		return
	}
	if p.rules.Match(host) {
		p.interceptConnect(w, r, host)
		return
	}
	p.passthroughConnect(w, r, host)
}

// interceptConnect intercepts an HTTPS connection: hijack the TCP connection → wrap in TLS (using the dynamically issued certificate) → read the HTTP request → forward to the gateway.
func (p *Proxy) interceptConnect(w http.ResponseWriter, r *http.Request, host string) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}

	clientConn, _, err := hijacker.Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer clientConn.Close()

	// Reply 200 so the client starts the TLS handshake
	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	// Use the CA to dynamically issue a certificate
	tlsConfig := &tls.Config{
		GetCertificate: p.ca.GetCertificate,
		NextProtos:     []string{"http/1.1"}, // downgrade to HTTP/1.1, do not use HTTP/2
	}

	tlsConn := tls.Server(clientConn, tlsConfig)
	if err := tlsConn.Handshake(); err != nil {
		return
	}
	defer tlsConn.Close()

	// Read the HTTP request on the TLS connection and forward it to the gateway
	p.serveInterceptedTLS(tlsConn, host)
}

// serveInterceptedTLS reads HTTP requests on an intercepted TLS connection and forwards them to the local gateway.
func (p *Proxy) serveInterceptedTLS(tlsConn net.Conn, originalHost string) {
	bufReader := newBufReader(tlsConn)
	for {
		req, err := http.ReadRequest(bufReader)
		if err != nil {
			return
		}

		// Rewrite the request target to the local gateway
		req.URL.Scheme = "http"
		req.URL.Host = p.gatewayAddr()
		// Inject the local access token: the intercepted SDK carries the vendor key, while the gateway validates the local token.
		p.injectAuth(req)
		// Inject source marker headers (source tool / original domain / endpoint) for the gateway's routing mapping.
		p.injectMITMHeaders(req, originalHost)
		// P3-23: notify once on the first interception of this source tool.
		p.notifyNewIntercept(originalHost)

		// Record the interception log
		startTime := time.Now()
		intercepted := true

		// Forward to the gateway
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			resp = &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       io.NopCloser(stringReader(fmt.Sprintf("gateway error: %v", err))),
				Header:     make(http.Header),
				Proto:      "HTTP/1.1",
				ProtoMajor: 1,
				ProtoMinor: 1,
			}
		}

		if p.interceptLog != nil {
			p.interceptLog.Log(InterceptEntry{
				Time:        startTime,
				Method:      req.Method,
				Host:        originalHost,
				Path:        req.URL.Path,
				Status:      resp.StatusCode,
				Intercepted: intercepted,
				DurationMs:  float64(time.Since(startTime).Microseconds()) / 1000.0,
			})
		}

		_ = resp.Write(tlsConn)
		if resp.Body != nil {
			_ = resp.Body.Close()
		}

		// Exit if not Keep-Alive
		if req.Close || resp.Close {
			return
		}
	}
}

// passthroughConnect transparently forwards an HTTPS CONNECT tunnel (without interception).
func (p *Proxy) passthroughConnect(w http.ResponseWriter, r *http.Request, host string) {
	// r.Host of a CONNECT request contains host:port
	targetAddr := r.Host
	if targetAddr == "" {
		targetAddr = host + ":443"
	}

	targetConn, err := net.DialTimeout("tcp", targetAddr, 30*time.Second)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer targetConn.Close()

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking not supported", http.StatusInternalServerError)
		return
	}

	clientConn, _, err := hijacker.Hijack()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer clientConn.Close()

	_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))

	// Bidirectional io.Copy pipe with a 60s timeout to prevent leaks
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(targetConn, clientConn)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(clientConn, targetConn)
		done <- struct{}{}
	}()

	select {
	case <-done:
	case <-time.After(60 * time.Second):
	}
}

// handleHTTP handles plaintext HTTP requests (non-HTTPS).
func (p *Proxy) handleHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if p.rules.Match(host) {
		p.interceptRequest(host, w, r)
		return
	}
	p.passthroughHTTP(host, w, r)
}

// interceptRequest intercepts an HTTP request matching the rules and forwards it to the local gateway.
func (p *Proxy) interceptRequest(host string, w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()

	// Rewrite the request target to the local gateway
	r.URL.Scheme = "http"
	r.URL.Host = p.gatewayAddr()
	// Inject the local access token
	p.injectAuth(r)
	// Inject source marker headers
	p.injectMITMHeaders(r, host)
	// P3-23: notify once on the first interception of this source tool.
	p.notifyNewIntercept(host)

	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		http.Error(w, fmt.Sprintf("gateway error: %v", err), http.StatusBadGateway)
		if p.interceptLog != nil {
			p.interceptLog.Log(InterceptEntry{
				Time:        startTime,
				Method:      r.Method,
				Host:        host,
				Path:        r.URL.Path,
				Status:      http.StatusBadGateway,
				Intercepted: true,
				DurationMs:  float64(time.Since(startTime).Microseconds()) / 1000.0,
			})
		}
		return
	}
	defer resp.Body.Close()

	// Copy response headers
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)

	if p.interceptLog != nil {
		p.interceptLog.Log(InterceptEntry{
			Time:        startTime,
			Method:      r.Method,
			Host:        host,
			Path:        r.URL.Path,
			Status:      resp.StatusCode,
			Intercepted: true,
			DurationMs:  float64(time.Since(startTime).Microseconds()) / 1000.0,
		})
	}
}

// passthroughHTTP transparently forwards an HTTP request that does not match the rules to the origin server.
func (p *Proxy) passthroughHTTP(host string, w http.ResponseWriter, r *http.Request) {
	r.URL.Scheme = "http"
	r.URL.Host = host

	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}
