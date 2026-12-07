package main

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/auth"
	"github.com/SeasAGI/SeasAGI-Client/internal/logging"
)

// startHeadlessControl starts a loopback-only, Bearer-authorized control endpoint for automation to drive platform-side capabilities.
// It is enabled only when SEASAGI_HEADLESS_CONTROL_PORT is explicitly set; the token reuses SEASAGI_HEADLESS_TOKEN.
// The endpoint exposes no local model secrets and only proxies the public contracts of platform login/profile/usage/free channels.
func startHeadlessControl(port, token string, authSvc *auth.Service) (*http.Server, error) {
	mux := http.NewServeMux()

	guard := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
				writeHeadlessJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid headless token"})
				return
			}
			next(w, r)
		}
	}

	mux.HandleFunc("/platform/login", guard(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeHeadlessJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Email == "" || req.Password == "" {
			writeHeadlessJSON(w, http.StatusBadRequest, map[string]string{"error": "email and password are required"})
			return
		}
		if err := authSvc.Login(req.Email, req.Password); err != nil {
			writeHeadlessJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		writeHeadlessJSON(w, http.StatusOK, map[string]any{"logged_in": true})
	}))

	mux.HandleFunc("/platform/profile", guard(func(w http.ResponseWriter, r *http.Request) {
		status, body, err := authSvc.DoPlatformRequest(http.MethodGet, "/user/profile", nil)
		if err != nil {
			writeHeadlessJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))

	mux.HandleFunc("/platform/usage", guard(func(w http.ResponseWriter, _ *http.Request) {
		usage, err := authSvc.FetchCloudUsage()
		if err != nil {
			writeHeadlessJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeHeadlessJSON(w, http.StatusOK, usage)
	}))

	mux.HandleFunc("/platform/free-channels", guard(func(w http.ResponseWriter, r *http.Request) {
		channels, err := authSvc.FetchFreeChannels(r.Context())
		if err != nil {
			writeHeadlessJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeHeadlessJSON(w, http.StatusOK, map[string]any{"data": channels})
	}))

	srv := &http.Server{
		Addr:              "127.0.0.1:" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return nil, err
	}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			logging.Errorf("headless control server stopped: %v", err)
		}
	}()
	return srv, nil
}

func writeHeadlessJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
