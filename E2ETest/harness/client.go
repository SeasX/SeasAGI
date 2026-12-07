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

// Client is a minimal black-box HTTP client for platform-api's public REST contract.
// It only provides generic request primitives plus register/login, the two most basic actions; business assertions stay in the e2e cases.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// NewClient returns a client pointed at base (e.g. http://127.0.0.1:xxxx).
func NewClient(base string) *Client {
	return &Client{BaseURL: base, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

// Response keeps the raw response text, the headers, and the decoded top-level JSON for flexible assertions.
type Response struct {
	Status int
	Header http.Header
	Raw    string
	JSON   map[string]any
}

// Get returns a top-level JSON field's value, or nil when absent.
func (r *Response) Get(key string) any {
	if r.JSON == nil {
		return nil
	}
	return r.JSON[key]
}

// String returns a top-level JSON field as a string, or an empty string when absent or not a string.
func (r *Response) String(key string) string {
	v, _ := r.JSON[key].(string)
	return v
}

// DoJSON sends one JSON request: the body is serialized when non-nil, and a Bearer token is attached when non-empty.
func (c *Client) DoJSON(t *testing.T, method, path string, body any, token string) *Response {
	t.Helper()
	return c.DoJSONWithHeaders(t, method, path, body, token, nil)
}

// DoMultipart sends one multipart/form-data request (for audio/file endpoints).
// fields are written as regular form fields; when fileName is non-empty the file content is uploaded under the field name "file".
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

// DoJSONWithHeaders adds custom headers (such as X-Grant-Id) on top of DoJSON.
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

// Register signs up a new user, asserts 201 (auth.Register returns http.StatusCreated), and returns access_token.
// The password must satisfy the policy (>=12 characters) and the email must be unique (duplicate registration returns 409).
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

// Login signs in an existing user, asserts 200, and returns access_token.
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
