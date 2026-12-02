package harness

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"testing"
	"time"
)

// Client 是面向 platform-api 公开 REST 契约的最小黑盒 HTTP 客户端。
// 只提供通用请求原语与注册/登录两个最基础动作，业务断言留在 e2e 用例侧。
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// NewClient 返回指向 base（如 http://127.0.0.1:xxxx）的客户端。
func NewClient(base string) *Client {
	return &Client{BaseURL: base, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// Response 保留原始响应文本、响应头与解码后的顶层 JSON，便于测试灵活断言。
type Response struct {
	Status int
	Header http.Header
	Raw    string
	JSON   map[string]any
}

// Get 返回顶层 JSON 字段的值，不存在时返回 nil。
func (r *Response) Get(key string) any {
	if r.JSON == nil {
		return nil
	}
	return r.JSON[key]
}

// String 返回顶层 JSON 字段的字符串形式，不存在或非字符串时返回空串。
func (r *Response) String(key string) string {
	v, _ := r.JSON[key].(string)
	return v
}

// DoJSON 发送一次 JSON 请求：body 非 nil 时序列化，token 非空时携带 Bearer。
func (c *Client) DoJSON(t *testing.T, method, path string, body any, token string) *Response {
	t.Helper()
	return c.DoJSONWithHeaders(t, method, path, body, token, nil)
}

// DoMultipart 发送一次 multipart/form-data 请求（用于音频/文件类端点）。
// fields 写入普通表单字段；fileName 非空时以字段名 "file" 上传文件内容。
func (c *Client) DoMultipart(t *testing.T, path string, fields map[string]string, fileName, fileContent, token string) *Response {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("DoMultipart: 写字段 %s: %v", k, err)
		}
	}
	if fileName != "" {
		part, err := w.CreateFormFile("file", fileName)
		if err != nil {
			t.Fatalf("DoMultipart: 创建文件字段: %v", err)
		}
		if _, err := part.Write([]byte(fileContent)); err != nil {
			t.Fatalf("DoMultipart: 写文件内容: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("DoMultipart: 关闭 multipart writer: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, c.BaseURL+path, &buf)
	if err != nil {
		t.Fatalf("DoMultipart: 构造请求 %s: %v", path, err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		t.Fatalf("DoMultipart: 执行 %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := &Response{Status: resp.StatusCode, Header: resp.Header.Clone(), Raw: string(raw)}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out.JSON)
	}
	return out
}

// DoJSONWithHeaders 在 DoJSON 基础上附加自定义请求头（如 X-Grant-Id）。
func (c *Client) DoJSONWithHeaders(t *testing.T, method, path string, body any, token string, headers map[string]string) *Response {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("DoJSON: 序列化请求体: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.BaseURL+path, rd)
	if err != nil {
		t.Fatalf("DoJSON: 构造请求 %s %s: %v", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		t.Fatalf("DoJSON: 执行 %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := &Response{Status: resp.StatusCode, Header: resp.Header.Clone(), Raw: string(raw)}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out.JSON)
	}
	return out
}

// Register 注册新用户，断言 201（auth.Register 返回 http.StatusCreated）并返回 access_token。
// 密码须满足策略（≥12 字符），email 须唯一（重复注册返回 409）。
func (c *Client) Register(t *testing.T, email, password string) string {
	t.Helper()
	resp := c.DoJSON(t, http.MethodPost, "/api/v1/auth/register",
		map[string]string{"email": email, "password": password}, "")
	if resp.Status != http.StatusCreated {
		t.Fatalf("Register(%s): 期望 201 实际 %d: %s", email, resp.Status, resp.Raw)
	}
	tok := resp.String("access_token")
	if tok == "" {
		t.Fatalf("Register(%s): 响应缺少 access_token: %s", email, resp.Raw)
	}
	return tok
}

// Login 登录既有用户，断言 200 并返回 access_token。
func (c *Client) Login(t *testing.T, email, password string) string {
	t.Helper()
	resp := c.DoJSON(t, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"email": email, "password": password}, "")
	if resp.Status != http.StatusOK {
		t.Fatalf("Login(%s): 期望 200 实际 %d: %s", email, resp.Status, resp.Raw)
	}
	tok := resp.String("access_token")
	if tok == "" {
		t.Fatalf("Login(%s): 响应缺少 access_token: %s", email, resp.Raw)
	}
	return tok
}
