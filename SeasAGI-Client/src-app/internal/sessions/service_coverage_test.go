package sessions

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// writeAppSessionFile writes a file under the session directory of the specified app, used to cover the claude/codex/gemini branches.
func writeAppSessionFile(t *testing.T, homeDir, app, name string, content []byte) string {
	t.Helper()
	var dir string
	switch app {
	case "claude":
		dir = filepath.Join(homeDir, ".claude", "projects")
	case "codex":
		dir = filepath.Join(homeDir, ".codex", "sessions")
	case "gemini":
		dir = filepath.Join(homeDir, ".gemini", "sessions")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestListSessions_UnknownApp(t *testing.T) {
	_, cleanup := setupTestDir(t)
	defer cleanup()

	s := NewService()
	sessions, err := s.ListSessions("unknown", 0)
	if err != nil {
		t.Fatal(err)
	}
	if sessions != nil {
		t.Fatalf("未知 app 应返回 nil，实际 %v", sessions)
	}
}

func TestListSessions_MissingDir(t *testing.T) {
	_, cleanup := setupTestDir(t)
	defer cleanup()

	s := NewService()
	// When the codex directory does not exist, walkFn swallows the lstat error, so an empty result is returned instead of an error
	sessions, err := s.ListSessions("codex", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 0 {
		t.Fatalf("目录不存在时应返回空结果，实际 %d", len(sessions))
	}
}

func TestListSessions_GeminiApp(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	writeAppSessionFile(t, homeDir, "gemini", "g1.json", []byte(`{"title":"Gemini Session","model":"gemini-2.0"}`))

	s := NewService()
	sessions, err := s.ListSessions("gemini", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("期望 1 个会话，实际 %d", len(sessions))
	}
	if sessions[0].App != "gemini" {
		t.Fatalf("App 应为 gemini，实际 %q", sessions[0].App)
	}
}

func TestListSessions_EnrichVariants(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	// A valid file containing title/model/created_at/messages
	writeAppSessionFile(t, homeDir, "codex", "with-meta.json", []byte(`{
		"title": "Meta",
		"model": "gpt-4o",
		"created_at": "2024-01-02T03:04:05Z",
		"messages": [{"role": "user"}, {"role": "assistant"}]
	}`))
	// Invalid created_at format, covering the time.Parse failure branch
	writeAppSessionFile(t, homeDir, "codex", "bad-time.json", []byte(`{"created_at":"not-a-time"}`))
	// Invalid JSON, covering the enrichSession deserialization failure branch
	writeAppSessionFile(t, homeDir, "codex", "broken.json", []byte("not json"))
	// Non-.json/.jsonl extensions should be ignored
	writeAppSessionFile(t, homeDir, "codex", "ignore.txt", []byte("x"))

	s := NewService()
	sessions, err := s.ListSessions("codex", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 3 {
		t.Fatalf("期望 3 个会话，实际 %d", len(sessions))
	}

	byID := make(map[string]Session)
	for _, sess := range sessions {
		byID[sess.ID] = sess
	}
	meta := byID["with-meta"]
	if meta.Title != "Meta" || meta.Model != "gpt-4o" {
		t.Fatalf("enrich 后 title/model 不正确: %+v", meta)
	}
	if meta.MessageCount != 2 {
		t.Fatalf("MessageCount 应为 2，实际 %d", meta.MessageCount)
	}
	if meta.CreatedAt.Year() != 2024 {
		t.Fatalf("CreatedAt 应被解析为 2024 年，实际 %v", meta.CreatedAt)
	}
	if broken := byID["broken"]; broken.Title != "broken" {
		t.Fatalf("反序列化失败时应保留文件名作为标题，实际 %q", broken.Title)
	}
}

func TestListSessions_UnreadableFile(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	path := writeAppSessionFile(t, homeDir, "claude", "secret.json", []byte(`{"title":"x"}`))
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	s := NewService()
	sessions, err := s.ListSessions("claude", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("无法读取内容时仍应返回会话条目，实际 %d", len(sessions))
	}
}

func TestGetSession_UnknownApp(t *testing.T) {
	_, cleanup := setupTestDir(t)
	defer cleanup()

	s := NewService()
	sess, err := s.GetSession("unknown", "id")
	if err != nil {
		t.Fatal(err)
	}
	if sess != nil {
		t.Fatalf("未知 app 应返回 nil，实际 %+v", sess)
	}
}

func TestGetSession_MissingDir(t *testing.T) {
	_, cleanup := setupTestDir(t)
	defer cleanup()

	s := NewService()
	// When the gemini directory does not exist, walkFn swallows the lstat error, so nil is returned instead of an error
	sess, err := s.GetSession("gemini", "id")
	if err != nil {
		t.Fatal(err)
	}
	if sess != nil {
		t.Fatalf("目录不存在时应返回 nil，实际 %+v", sess)
	}
}

func TestGetSession_CodexFound(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	writeAppSessionFile(t, homeDir, "codex", "abc.json", []byte(`{"title":"T"}`))

	s := NewService()
	sess, err := s.GetSession("codex", "abc")
	if err != nil {
		t.Fatal(err)
	}
	if sess == nil || sess.ID != "abc" || sess.App != "codex" {
		t.Fatalf("未按预期找到 codex 会话: %+v", sess)
	}
}

func TestGetSession_NonMatchingFile(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	// An unmatched file exists, so traversal needs to take the "continue traversal" branch
	writeAppSessionFile(t, homeDir, "claude", "other.json", []byte(`{"title":"Other"}`))
	writeAppSessionFile(t, homeDir, "claude", "target.json", []byte(`{"title":"Target"}`))

	s := NewService()
	sess, err := s.GetSession("claude", "target")
	if err != nil {
		t.Fatal(err)
	}
	if sess == nil || sess.ID != "target" {
		t.Fatalf("应找到 target 会话，实际 %+v", sess)
	}
}

func TestGetMessages_GetSessionMissingDir(t *testing.T) {
	_, cleanup := setupTestDir(t)
	defer cleanup()

	s := NewService()
	// When the codex directory does not exist, GetSession returns nil and GetMessages should return nil with no error
	msgs, err := s.GetMessages("codex", "id")
	if err != nil {
		t.Fatal(err)
	}
	if msgs != nil {
		t.Fatalf("会话不存在时应返回 nil，实际 %v", msgs)
	}
}

func TestGetMessages_SessionNotFound(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	if err := os.MkdirAll(filepath.Join(homeDir, ".claude", "projects"), 0755); err != nil {
		t.Fatal(err)
	}

	s := NewService()
	msgs, err := s.GetMessages("claude", "missing")
	if err != nil {
		t.Fatal(err)
	}
	if msgs != nil {
		t.Fatalf("会话不存在时应返回 nil，实际 %v", msgs)
	}
}

func TestGetMessages_InvalidJSON(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	writeAppSessionFile(t, homeDir, "claude", "bad.json", []byte("not json"))

	s := NewService()
	if _, err := s.GetMessages("claude", "bad"); err == nil {
		t.Fatal("非法 JSON 应返回错误")
	}
}

func TestGetMessages_UnreadableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod 000 does not make a file unreadable on Windows")
	}
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	// GetSession matches only by file name (a content read failure does not affect lookup), then GetMessages fails while reading the content
	path := writeAppSessionFile(t, homeDir, "claude", "locked.json", []byte(`{"messages":[]}`))
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	s := NewService()
	if _, err := s.GetMessages("claude", "locked"); err == nil {
		t.Fatal("文件不可读时应返回错误")
	}
}

func TestGetMessages_NonObjectEntry(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	writeAppSessionFile(t, homeDir, "claude", "mixed.json", []byte(`{"messages":["plain",{"role":"user","content":"hi"}]}`))

	s := NewService()
	msgs, err := s.GetMessages("claude", "mixed")
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("非对象条目应被跳过，期望 1 条消息，实际 %d", len(msgs))
	}
	if msgs[0].Role != "user" || msgs[0].Content != "hi" {
		t.Fatalf("消息内容不正确: %+v", msgs[0])
	}
}

func TestSearchSessions_Limit(t *testing.T) {
	homeDir, cleanup := setupTestDir(t)
	defer cleanup()

	createSessionFile(t, homeDir, "s1", map[string]interface{}{"title": "Go A"})
	createSessionFile(t, homeDir, "s2", map[string]interface{}{"title": "Go B"})
	createSessionFile(t, homeDir, "s3", map[string]interface{}{"title": "Go C"})

	s := NewService()
	res, err := s.SearchSessions("claude", "go", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 {
		t.Fatalf("limit 生效后应为 2，实际 %d", len(res))
	}
}

func TestSearchSessions_MissingDir(t *testing.T) {
	_, cleanup := setupTestDir(t)
	defer cleanup()

	s := NewService()
	// When the codex directory does not exist, ListSessions returns an empty result and SearchSessions should return empty with no error
	res, err := s.SearchSessions("codex", "x", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 0 {
		t.Fatalf("目录不存在时应返回空结果，实际 %d", len(res))
	}
}

func TestDeleteSession_MissingDir(t *testing.T) {
	_, cleanup := setupTestDir(t)
	defer cleanup()

	s := NewService()
	// When the gemini directory does not exist, GetSession returns nil and DeleteSession should return nil
	if err := s.DeleteSession("gemini", "x"); err != nil {
		t.Fatalf("会话不存在时应返回 nil，实际 %v", err)
	}
}
