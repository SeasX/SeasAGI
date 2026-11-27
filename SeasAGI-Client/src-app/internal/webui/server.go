package webui

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
	"github.com/SeasAGI/SeasAGI-Client/internal/httpguard"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
	"github.com/SeasAGI/SeasAGI-Client/internal/updater"
)

const (
	// defaultWebHost keeps the web UI on loopback unless explicitly overridden.
	defaultWebHost = "127.0.0.1"
	webBindHostEnv = "SEASAGI_WEB_BIND_HOST"
)

// bindHost resolves the listen host, defaulting to loopback.
func (s *Server) bindHost() string {
	if h := strings.TrimSpace(os.Getenv(webBindHostEnv)); h != "" {
		return h
	}
	return defaultWebHost
}

type Server struct {
	mu     sync.Mutex
	server *http.Server
	port   int
	assets embed.FS
}

func NewServer(assets embed.FS, port int) *Server {
	return &Server{
		assets: assets,
		port:   port,
	}
}

func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// MAG-14: the embedded web form is loopback-only. Refuse to start when a
	// non-loopback bind host is configured instead of exposing it to the LAN.
	host := s.bindHost()
	if !updater.WebBindAllowed(host) {
		return fmt.Errorf("refusing to bind Web UI to non-loopback address %q (set %s to a loopback address)", host, webBindHostEnv)
	}

	sub, err := fs.Sub(s.assets, "frontend/dist")
	if err != nil {
		return fmt.Errorf("failed to create sub filesystem: %w", err)
	}

	mux := http.NewServeMux()

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	mux.HandleFunc("/api/info", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"name":    "SeasAGI Web UI",
			"version": buildinfo.Version,
			"mode":    "web",
		})
	})

	fileServer := http.FileServer(http.FS(sub))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})

	listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(s.port)))
	if err != nil {
		return fmt.Errorf("failed to listen on port %d: %w", s.port, err)
	}

	server := &http.Server{
		Handler: httpguard.LocalOnly(mux),
		BaseContext: func(_ net.Listener) context.Context {
			return ctx
		},
	}
	s.server = server

	go func() {
		<-ctx.Done()
		server.Close()
	}()

	go func() {
		logging.Infof("SeasAGI Web UI listening on http://%s", net.JoinHostPort(host, strconv.Itoa(s.port)))
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			logging.Errorf("Web UI server error: %v", err)
		}
	}()

	return nil
}

func (s *Server) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.server != nil {
		s.server.Close()
		s.server = nil
	}
}

func (s *Server) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.server != nil
}

func (s *Server) URL() string {
	return "http://" + net.JoinHostPort(s.bindHost(), strconv.Itoa(s.port))
}
