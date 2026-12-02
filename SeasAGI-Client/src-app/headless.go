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

// startHeadlessControl 启动仅回环、仅 Bearer 授权的控制接口，供自动化驱动平台侧能力。
// 只有在显式设置 SEASAGI_HEADLESS_CONTROL_PORT 时才启用；令牌复用 SEASAGI_HEADLESS_TOKEN。
// 该接口不暴露任何本地模型密钥，只代理平台登录/资料/用量/免费通道这几类公开契约。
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
