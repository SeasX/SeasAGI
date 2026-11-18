// Package a2a 提供 A2A（Agent-to-Agent）协议的服务端实现。
//
// 状态：未接入生产路径（ENH-9 T3 决定收敛入口而非补齐闭环）：
// gateway 不注册 /a2a 路由，前端也不暴露相关配置，因此产品层面不宣称支持 A2A。
// 本包仅保留协议骨架与测试；若未来要重新启用，必须先补齐鉴权、Host/Origin
// 校验与请求体上限，并同步更新对外文档，避免「文档写了、实际不可用」。
package a2a

import (
	"encoding/json"
	"net/http"

	"github.com/SeasAGI/SeasAGI-Client/internal/httpguard"
)

// Server A2A HTTP 服务器
type Server struct {
	handler  *Handler
	metadata AgentMetadata
}

// NewServer 创建 A2A 服务器
func NewServer(endpoint string) *Server {
	return &Server{
		handler:  NewHandler(),
		metadata: GetAgentMetadata(endpoint),
	}
}

// ServeHTTP 处理 HTTP 请求；仅允许本机 Host/Origin 访问并限制请求体大小。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	httpguard.LocalOnly(http.HandlerFunc(s.serveHTTP)).ServeHTTP(w, r)
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/agent.json":
		s.handleMetadata(w, r)
	case "/a2a":
		s.handleA2A(w, r)
	default:
		http.NotFound(w, r)
	}
}

// handleMetadata 返回 Agent 元数据
func (s *Server) handleMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.metadata)
}

// handleA2A 处理 JSON-RPC 请求
func (s *Server) handleA2A(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req JSONRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(errorResponse(nil, CodeParseError, "parse error: "+err.Error(), nil))
		return
	}

	resp := s.handler.HandleJSONRPC(&req)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// GetHandler 获取处理器（用于测试）
func (s *Server) GetHandler() *Handler {
	return s.handler
}
