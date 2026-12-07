package webui

import (
	"context"
	"embed"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// reserveFreePort picks a currently free port on the loopback address, so tests can connect to a real HTTP service.
func reserveFreePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

// TestStartServesEndpoints covers the three route handlers and BaseContext, verifying that the health check,
// info endpoint, and static resource entry all respond normally.
func TestStartServesEndpoints(t *testing.T) {
	port := reserveFreePort(t)
	s := NewServer(embed.FS{}, port)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := s.Start(ctx); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	defer s.Stop()

	base := "http://127.0.0.1:" + strconv.Itoa(port)
	client := &http.Client{Timeout: time.Second}

	// Wait for the listener to be ready, then check /api/health.
	var lastErr error
	ready := false
	for i := 0; i < 100; i++ {
		resp, err := client.Get(base + "/api/health")
		if err != nil {
			lastErr = err
			time.Sleep(20 * time.Millisecond)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("/api/health status = %d, want 200", resp.StatusCode)
		}
		if len(body) == 0 {
			t.Fatal("/api/health returned empty body")
		}
		ready = true
		break
	}
	if !ready {
		t.Fatalf("server never became ready: %v", lastErr)
	}

	// The remaining routes (/api/info and the static file entry /) also need to be requested.
	for _, path := range []string{"/api/info", "/"} {
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

// TestStartListenError covers the error branch where net.Listen fails when the port is occupied.
func TestStartListenError(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer l.Close()

	port := l.Addr().(*net.TCPAddr).Port
	s := NewServer(embed.FS{}, port)
	if err := s.Start(context.Background()); err == nil {
		s.Stop()
		t.Fatal("expected Start to fail when the port is already in use")
	}
}
