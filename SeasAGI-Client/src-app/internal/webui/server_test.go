package webui

import (
	"context"
	"embed"
	"testing"
)

func TestURL(t *testing.T) {
	s := NewServer(embed.FS{}, 17600)
	if got := s.URL(); got != "http://127.0.0.1:17600" {
		t.Fatalf("URL() = %q, want %q", got, "http://127.0.0.1:17600")
	}
}

func TestStopBeforeStartIsSafe(t *testing.T) {
	s := NewServer(embed.FS{}, 0)
	if s.IsRunning() {
		t.Fatal("expected server not running before Start")
	}
	s.Stop()
	if s.IsRunning() {
		t.Fatal("expected server not running after Stop")
	}
}

func TestStartAndStop(t *testing.T) {
	s := NewServer(embed.FS{}, 0) // port 0 => OS picks a free port
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := s.Start(ctx); err != nil {
		t.Fatalf("Start returned error: %v", err)
	}
	if !s.IsRunning() {
		t.Fatal("expected server to be running after Start")
	}
	s.Stop()
	if s.IsRunning() {
		t.Fatal("expected server to stop after Stop")
	}
}

func TestStartRejectsNonLoopbackBind(t *testing.T) {
	for _, host := range []string{"0.0.0.0", "::", "192.168.1.10", "example.com"} {
		t.Setenv(webBindHostEnv, host)
		s := NewServer(embed.FS{}, 0)
		if err := s.Start(context.Background()); err == nil {
			s.Stop()
			t.Fatalf("non-loopback bind %q must be rejected", host)
		}
	}
}

func TestStartAllowsLoopbackBind(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost", "::1"} {
		t.Setenv(webBindHostEnv, host)
		s := NewServer(embed.FS{}, 0)
		ctx, cancel := context.WithCancel(context.Background())
		if err := s.Start(ctx); err != nil {
			cancel()
			t.Fatalf("loopback bind %q should be allowed: %v", host, err)
		}
		s.Stop()
		cancel()
	}
}
