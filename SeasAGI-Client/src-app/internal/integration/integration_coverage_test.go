package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// --- Notion ---

func TestNotionErrorString(t *testing.T) {
	err := (&NotionError{Type: "auth", Message: "bad token"}).Error()
	if !strings.Contains(err, "auth") || !strings.Contains(err, "bad token") {
		t.Fatalf("NotionError.Error() 输出不正确: %s", err)
	}
}

func TestNotionClassifyStatuses(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{401, "auth"},
		{403, "auth"},
		{404, "not_found"},
		{409, "validation"},
		{400, "validation"},
		{300, "validation"},
		{500, "server"},
		{429, "rate_limit"},
	}
	for _, tc := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"status":  tc.status,
				"code":    "x",
				"message": "boom",
			})
		}))

		client := NewNotionClient("k")
		client.apiBase = server.URL
		client.maxRetries = 0
		_, err := client.GetPage("p")
		server.Close()

		if err == nil {
			t.Fatalf("status %d 应返回错误", tc.status)
		}
		notionErr, ok := err.(*NotionError)
		if !ok {
			t.Fatalf("status %d 应为 NotionError，实际 %T", tc.status, err)
		}
		if notionErr.Type != tc.want {
			t.Fatalf("status %d 类型 = %q, want %q", tc.status, notionErr.Type, tc.want)
		}
	}
}

func TestNotionUpdatePageProperties(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PATCH" {
			t.Errorf("方法应为 PATCH，实际 %s", r.Method)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"id": "page-1"})
	}))
	defer server.Close()

	client := NewNotionClient("k")
	client.apiBase = server.URL

	result, err := client.UpdatePageProperties("page-1", map[string]interface{}{"Name": "x"})
	if err != nil {
		t.Fatalf("更新页面属性失败: %v", err)
	}
	if result["id"] != "page-1" {
		t.Fatal("页面 ID 不匹配")
	}
}

func TestNotionGetDatabase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/databases/db-9") {
			t.Errorf("路径不正确: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"id": "db-9"})
	}))
	defer server.Close()

	client := NewNotionClient("k")
	client.apiBase = server.URL

	db, err := client.GetDatabase("db-9")
	if err != nil {
		t.Fatalf("获取数据库失败: %v", err)
	}
	if db["id"] != "db-9" {
		t.Fatal("数据库 ID 不匹配")
	}
}

func TestNotionGetDatabaseError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		json.NewEncoder(w).Encode(map[string]interface{}{"message": "not found"})
	}))
	defer server.Close()

	client := NewNotionClient("k")
	client.apiBase = server.URL

	if _, err := client.GetDatabase("missing"); err == nil {
		t.Fatal("404 应返回错误")
	}
}

// newNotionInvalidJSONServer returns 200 but with a body that is not valid JSON, used to cover each method's deserialization failure branch.
func newNotionInvalidJSONServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte("not-json"))
	}))
}

func TestNotionUnmarshalErrors(t *testing.T) {
	server := newNotionInvalidJSONServer(t)
	defer server.Close()

	newClient := func() *NotionClient {
		c := NewNotionClient("k")
		c.apiBase = server.URL
		return c
	}

	if _, err := newClient().SearchPagesAndDatabases("q", 1); err == nil {
		t.Fatal("SearchPagesAndDatabases 应返回反序列化错误")
	}
	if _, err := newClient().GetPage("p"); err == nil {
		t.Fatal("GetPage 应返回反序列化错误")
	}
	if _, err := newClient().AppendBlocks("p", []interface{}{}); err == nil {
		t.Fatal("AppendBlocks 应返回反序列化错误")
	}
	if _, err := newClient().CreatePage("p", "t", "page_id"); err == nil {
		t.Fatal("CreatePage 应返回反序列化错误")
	}
	if _, err := newClient().UpdatePageProperties("p", map[string]interface{}{}); err == nil {
		t.Fatal("UpdatePageProperties 应返回反序列化错误")
	}
	if _, err := newClient().GetDatabase("d"); err == nil {
		t.Fatal("GetDatabase 应返回反序列化错误")
	}
	if _, err := newClient().QueryDatabase("d", map[string]interface{}{}); err == nil {
		t.Fatal("QueryDatabase 应返回反序列化错误")
	}
}

func TestNotionDoRequestMarshalError(t *testing.T) {
	client := NewNotionClient("k")
	client.apiBase = "http://127.0.0.1:1"
	client.maxRetries = 0
	// channel cannot be serialized by json.Marshal
	if _, err := client.doRequest("POST", "/x", make(chan int)); err == nil {
		t.Fatal("不可序列化的请求体应返回错误")
	}
}

func TestNotionDoRequestRequestError(t *testing.T) {
	client := NewNotionClient("k")
	client.apiBase = "://bad"
	client.maxRetries = 0
	if _, err := client.doRequest("GET", "/x", nil); err == nil {
		t.Fatal("非法 URL 应返回错误")
	}
}

func TestNotionDoRequestTransportError(t *testing.T) {
	client := NewNotionClient("k")
	// Point to a port with no listener to trigger a transport-layer error (timeout branch)
	client.apiBase = "http://127.0.0.1:1"
	client.maxRetries = 0
	if _, err := client.doRequest("GET", "/x", nil); err == nil {
		t.Fatal("传输失败应返回错误")
	}
}

func TestNotionRetriesExhausted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		json.NewEncoder(w).Encode(map[string]interface{}{"message": "server down"})
	}))
	defer server.Close()

	client := NewNotionClient("k")
	client.apiBase = server.URL
	client.maxRetries = 0

	_, err := client.GetPage("p")
	if err == nil {
		t.Fatal("重试耗尽后应返回错误")
	}
	if notionErr, ok := err.(*NotionError); !ok || notionErr.Type != "server" {
		t.Fatalf("应为 server 类型错误，实际 %v", err)
	}
}

func TestNotionMethodsPropagateRequestError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		json.NewEncoder(w).Encode(map[string]interface{}{"message": "unauthorized"})
	}))
	defer server.Close()

	newClient := func() *NotionClient {
		c := NewNotionClient("k")
		c.apiBase = server.URL
		return c
	}

	if _, err := newClient().SearchPagesAndDatabases("q", 1); err == nil {
		t.Fatal("SearchPagesAndDatabases 应透传错误")
	}
	if _, err := newClient().AppendBlocks("p", []interface{}{}); err == nil {
		t.Fatal("AppendBlocks 应透传错误")
	}
	if _, err := newClient().CreatePage("p", "t", "page_id"); err == nil {
		t.Fatal("CreatePage 应透传错误")
	}
	if _, err := newClient().UpdatePageProperties("p", map[string]interface{}{}); err == nil {
		t.Fatal("UpdatePageProperties 应透传错误")
	}
	if _, err := newClient().QueryDatabase("d", map[string]interface{}{}); err == nil {
		t.Fatal("QueryDatabase 应透传错误")
	}
}

// --- Obsidian ---

func TestObsidianErrorString(t *testing.T) {
	err := (&ObsidianError{Type: "not_found", Message: "gone"}).Error()
	if !strings.Contains(err, "not_found") || !strings.Contains(err, "gone") {
		t.Fatalf("ObsidianError.Error() 输出不正确: %s", err)
	}
}

func TestObsidianClassifyStatuses(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{401, "auth"},
		{403, "auth"},
		{404, "not_found"},
		{500, "server"},
		{400, "server"},
	}
	for _, tc := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			w.Write([]byte("boom"))
		}))

		client := NewObsidianClient("k", server.URL)
		client.maxRetries = 0
		_, err := client.GetFile("x.md")
		server.Close()

		if err == nil {
			t.Fatalf("status %d 应返回错误", tc.status)
		}
		obsErr, ok := err.(*ObsidianError)
		if !ok {
			t.Fatalf("status %d 应为 ObsidianError，实际 %T", tc.status, err)
		}
		if obsErr.Type != tc.want {
			t.Fatalf("status %d 类型 = %q, want %q", tc.status, obsErr.Type, tc.want)
		}
	}
}

func TestObsidianDeleteFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			t.Errorf("方法应为 DELETE，实际 %s", r.Method)
		}
		w.WriteHeader(204)
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	if err := client.DeleteFile("notes/old.md"); err != nil {
		t.Fatalf("删除文件失败: %v", err)
	}
}

func TestObsidianPatchFileWithTarget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		json.NewDecoder(r.Body).Decode(&body)
		if body["target"] != "heading" {
			t.Errorf("target 不正确: %v", body["target"])
		}
		if body["targetType"] != "heading" {
			t.Errorf("targetType 不正确: %v", body["targetType"])
		}
		w.WriteHeader(204)
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	if err := client.PatchFile("notes/a.md", "replace", "new", "heading", "heading"); err != nil {
		t.Fatalf("PatchFile 失败: %v", err)
	}
}

func TestObsidianGsonSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/search/gson") {
			t.Errorf("路径不正确: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]interface{}{
			{"filename": "a.md"},
		})
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	results, err := client.GsonSearch("query")
	if err != nil {
		t.Fatalf("GsonSearch 失败: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("应有 1 条结果，实际 %d", len(results))
	}
}

func TestObsidianGetPeriodicNote(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/periodic/daily/") {
			t.Errorf("路径不正确: %s", r.URL.Path)
		}
		w.Write([]byte("# Daily"))
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	content, err := client.GetPeriodicNote("daily", "2024-01-01")
	if err != nil {
		t.Fatalf("获取周期笔记失败: %v", err)
	}
	if !strings.Contains(content, "Daily") {
		t.Fatal("周期笔记内容不正确")
	}
}

func TestObsidianCreatePeriodicNote(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("方法应为 POST，实际 %s", r.Method)
		}
		w.Write([]byte("created"))
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	content, err := client.CreatePeriodicNote("weekly")
	if err != nil {
		t.Fatalf("创建周期笔记失败: %v", err)
	}
	if content != "created" {
		t.Fatalf("返回内容不正确: %q", content)
	}
}

func TestObsidianListDirectory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/vault/") {
			t.Errorf("空路径应归一化到 /vault/，实际 %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]interface{}{
			{"path": "a.md"},
		})
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	results, err := client.ListDirectory("")
	if err != nil {
		t.Fatalf("列出目录失败: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("应有 1 条结果，实际 %d", len(results))
	}
}

func TestObsidianSimpleSearchNoContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "contextLength") {
			t.Errorf("未指定 contextLength 时不应带该参数: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]interface{}{})
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	if _, err := client.SimpleSearch("q", ""); err != nil {
		t.Fatalf("SimpleSearch 失败: %v", err)
	}
}

// newObsidianInvalidJSONServer returns 200 but with a body that is not valid JSON.
func newObsidianInvalidJSONServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte("not-json"))
	}))
}

func TestObsidianUnmarshalErrors(t *testing.T) {
	server := newObsidianInvalidJSONServer(t)
	defer server.Close()

	newClient := func() *ObsidianClient { return NewObsidianClient("k", server.URL) }

	if _, err := newClient().SimpleSearch("q", ""); err == nil {
		t.Fatal("SimpleSearch 应返回反序列化错误")
	}
	if _, err := newClient().GsonSearch("q"); err == nil {
		t.Fatal("GsonSearch 应返回反序列化错误")
	}
	if _, err := newClient().ListDirectory("/"); err == nil {
		t.Fatal("ListDirectory 应返回反序列化错误")
	}
}

func TestObsidianDoRequestMarshalError(t *testing.T) {
	client := NewObsidianClient("k", "http://127.0.0.1:1")
	client.maxRetries = 0
	if _, err := client.doRequest("POST", "/x", make(chan int), nil); err == nil {
		t.Fatal("不可序列化的请求体应返回错误")
	}
}

func TestObsidianDoRequestRequestError(t *testing.T) {
	client := NewObsidianClient("k", "://bad")
	client.maxRetries = 0
	if _, err := client.doRequest("GET", "/x", nil, nil); err == nil {
		t.Fatal("非法 URL 应返回错误")
	}
}

func TestObsidianDoRequestTransportError(t *testing.T) {
	client := NewObsidianClient("k", "http://127.0.0.1:1")
	client.maxRetries = 0
	if _, err := client.doRequest("GET", "/x", nil, nil); err == nil {
		t.Fatal("传输失败应返回错误")
	}
}

func TestObsidianRetriesExhausted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		w.Write([]byte("server down"))
	}))
	defer server.Close()

	client := NewObsidianClient("k", server.URL)
	client.maxRetries = 0

	if _, err := client.GetFile("x.md"); err == nil {
		t.Fatal("重试耗尽后应返回错误")
	}
}

func TestObsidianMethodsPropagateRequestError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		w.Write([]byte("not found"))
	}))
	defer server.Close()

	newClient := func() *ObsidianClient { return NewObsidianClient("k", server.URL) }

	if _, err := newClient().GetPeriodicNote("daily", "2024-01-01"); err == nil {
		t.Fatal("GetPeriodicNote 应透传错误")
	}
	if _, err := newClient().CreatePeriodicNote("daily"); err == nil {
		t.Fatal("CreatePeriodicNote 应透传错误")
	}
	if _, err := newClient().SimpleSearch("q", ""); err == nil {
		t.Fatal("SimpleSearch 应透传错误")
	}
	if _, err := newClient().GsonSearch("q"); err == nil {
		t.Fatal("GsonSearch 应透传错误")
	}
	if _, err := newClient().ListDirectory("/"); err == nil {
		t.Fatal("ListDirectory 应透传错误")
	}
}
