package harness

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// UpstreamCapture 是假上游收到的一次请求快照，便于断言转发路径、鉴权头与请求体。
type UpstreamCapture struct {
	Method        string
	Path          string
	Authorization string
	Body          string
}

// FakeUpstream 是 E2E 内置的假上游：模拟 OpenAI 兼容服务。
// 支持三种响应形态——普通 JSON、SSE 流式、指定状态码失败——并记录每次请求。
// 客户端与社区 relay 都把它当作真实供应商端点。
type FakeUpstream struct {
	Server *httptest.Server

	mu          sync.Mutex
	captures    []UpstreamCapture
	content     string
	failStatus  int
	delay       time.Duration
	abortStream bool
}

// NewFakeUpstream 启动假上游并注册测试清理。
func NewFakeUpstream(t *testing.T) *FakeUpstream {
	t.Helper()
	u := &FakeUpstream{content: "pong-e2e"}
	u.Server = httptest.NewServer(http.HandlerFunc(u.handle))
	t.Cleanup(u.Server.Close)
	return u
}

// URL 返回假上游根地址（不含路径）。
func (u *FakeUpstream) URL() string { return u.Server.URL }

// SetContent 设置普通响应与流式响应里的内容标记。
func (u *FakeUpstream) SetContent(content string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.content = content
}

// SetFailStatus 让后续请求一律返回指定状态码（0 表示恢复正常）。
func (u *FakeUpstream) SetFailStatus(code int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.failStatus = code
}

// SetDelay 为后续请求增加固定延迟，用于验证限流/并发语义。
func (u *FakeUpstream) SetDelay(d time.Duration) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.delay = d
}

// SetStreamAbort 让流式请求在写入任何内容前直接断开连接，模拟上游流中断。
func (u *FakeUpstream) SetStreamAbort(abort bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.abortStream = abort
}

// ChatCaptures 返回所有 POST 请求（排除健康检查等 GET 探测），
// 便于断言「业务请求是否真的被转发」而不受后台 health check 干扰。
func (u *FakeUpstream) ChatCaptures() []UpstreamCapture {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]UpstreamCapture, 0, len(u.captures))
	for _, c := range u.captures {
		if c.Method == http.MethodPost {
			out = append(out, c)
		}
	}
	return out
}

// ChatCount 返回 POST 业务请求数。
func (u *FakeUpstream) ChatCount() int {
	return len(u.ChatCaptures())
}

func (u *FakeUpstream) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.captures = append(u.captures, UpstreamCapture{
		Method:        r.Method,
		Path:          r.URL.Path,
		Authorization: r.Header.Get("Authorization"),
		Body:          string(raw),
	})
	content, failStatus, delay, abortStream := u.content, u.failStatus, u.delay, u.abortStream
	u.mu.Unlock()

	if delay > 0 {
		time.Sleep(delay)
	}
	if failStatus > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(failStatus)
		_, _ = io.WriteString(w, `{"error":"upstream failure"}`)
		return
	}

	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"gpt-4o-mini","object":"model"}]}`)
		return
	}

	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	model, _ := payload["model"].(string)
	if model == "" {
		model = "gpt-4o-mini"
	}
	stream, _ := payload["stream"].(bool)

	if stream {
		if abortStream {
			// 模拟「上游返回 200 后立即关闭、未写任何字节」：
			// 这是客户端 errStreamEndedBeforeContent 的真实触发条件（首个 Read 得到 n==0）。
			// 不能直接断开连接，否则会被当成网络错误而非「流在首包前结束」。
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		chunk := fmt.Sprintf(`{"id":"chatcmpl-e2e","object":"chat.completion.chunk","model":%q,"choices":[{"index":0,"delta":{"content":%q},"finish_reason":null}]}`+"\n\n", model, content)
		_, _ = io.WriteString(w, "data: "+chunk)
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl-e2e","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"id":"chatcmpl-e2e","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		model, content)
}
