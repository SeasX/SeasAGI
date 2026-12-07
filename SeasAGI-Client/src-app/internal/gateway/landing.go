package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/SeasAGI/SeasAGI-Client/internal/buildinfo"
)

// handleHealth is the lightweight liveness probe used by scripts and the
// release checklist. It never exposes credentials.
func (s *Service) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":       "ok",
		"service":      "seasagi-local-gateway",
		"version":      buildinfo.Version,
		"gateway_root": fmt.Sprintf("http://127.0.0.1:%d", s.GetListenPort()),
	})
}

// handleRoot serves a human-readable landing page when the gateway address is
// opened in a browser. Any other unknown path keeps returning 404.
func (s *Service) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeJSONError(w, http.StatusNotFound, "unknown endpoint: "+r.URL.Path)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, landingHTML, buildinfo.Version, s.GetListenPort(), s.GetListenPort(), s.GetListenPort(), s.GetListenPort())
}

const landingHTML = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>SeasAGI 本地网关</title>
<style>
  :root { color-scheme: light dark; }
  body { margin: 0; font: 15px/1.7 -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif; background: #0f1115; color: #e6e8ee; }
  main { max-width: 760px; margin: 48px auto; padding: 0 24px 64px; }
  h1 { font-size: 26px; margin: 0 0 4px; }
  .badge { display: inline-block; padding: 2px 10px; border-radius: 999px; background: rgba(35,165,89,.18); color: #35c46a; font-size: 13px; }
  h2 { font-size: 18px; margin: 32px 0 8px; }
  code { background: rgba(148,163,184,.16); padding: 2px 6px; border-radius: 6px; }
  pre { background: rgba(148,163,184,.12); padding: 14px; border-radius: 10px; overflow: auto; }
  ul { padding-left: 20px; }
  .muted { color: #98a2b3; }
  a { color: #6ea8fe; }
</style>
</head>
<body>
<main>
  <span class="badge">网关运行中</span>
  <h1>SeasAGI 本地网关</h1>
  <p class="muted">版本 %s · 监听 127.0.0.1:%d</p>

  <h2>把编码工具接过来</h2>
  <ul>
    <li><strong>Claude Code</strong>：<code>ANTHROPIC_BASE_URL=http://127.0.0.1:%d</code>（根地址，不要带 /v1）</li>
    <li><strong>Codex CLI</strong>：provider <code>base_url = http://127.0.0.1:%d/v1</code>，<code>wire_api = "chat"</code></li>
    <li><strong>OpenCode</strong>：<code>baseURL = http://127.0.0.1:%d/v1</code>，使用 <code>@ai-sdk/openai-compatible</code></li>
  </ul>
  <p class="muted">打开 SeasAGI 客户端 →「客户端接入」可复制片段或一键写入，写入前会自动备份。</p>

  <h2>鉴权</h2>
  <p>请求需带 <code>Authorization: Bearer &lt;本地网关 Token&gt;</code>，Token 在客户端「访问令牌」页复制。</p>

  <h2>常用端点</h2>
  <ul>
    <li><code>GET /health</code> — 健康检查</li>
    <li><code>GET /v1/models</code> — 可用模型列表</li>
    <li><code>POST /v1/chat/completions</code> — OpenAI 兼容对话</li>
    <li><code>POST /v1/messages</code> — Anthropic 兼容对话</li>
    <li><code>POST /v1/responses</code> — Responses 协议</li>
    <li><code>/v1beta/*</code> — Gemini 兼容接口</li>
  </ul>

  <h2>排障</h2>
  <p class="muted">若模型列表为空，请先在客户端添加并启用渠道；若返回 401，请重新复制本地网关 Token。</p>
</main>
</body>
</html>
`
