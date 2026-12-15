package factbase

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SeasAGI/SeasAGI-Client/internal/sessions"
)

func msg(role, content string) sessions.Message {
	return sessions.Message{Role: role, Content: content, Timestamp: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)}
}

func TestExtractNoteAndRedaction(t *testing.T) {
	facts := Extract("proj", "s1", []sessions.Message{
		msg("user", "记住：这个项目部署不要用 root 账号，密钥是 sk-abcdefgh12345678"),
		msg("assistant", "好的，已记录"),
	})
	var note *Fact
	for i := range facts {
		if facts[i].Kind == KindNote {
			note = &facts[i]
		}
	}
	if note == nil {
		t.Fatalf("no note fact extracted from %v", facts)
	}
	if strings.Contains(note.Text, "sk-abcdefgh") {
		t.Fatalf("note stored a raw secret: %q", note.Text)
	}
	if !strings.Contains(note.Text, "部署不要用 root") {
		t.Fatalf("note text = %q, want the stated fact kept", note.Text)
	}
}

func TestExtractAmbientFactsNeedRepetition(t *testing.T) {
	msgs := []sessions.Message{
		msg("user", "帮我看下 internal/router/router.go 和 web/app.ts"),
		msg("assistant", "我看了 internal/router/router.go，用 `go test` 跑一下，再 `go build`。这个项目用 react 和 sqlite。"),
		msg("user", "再确认下 internal/router/router.go，`go test` 再跑一遍，react 版本呢"),
	}
	store := NewStore(filepath.Join(t.TempDir(), "facts.json"))
	store.Merge(Extract("proj", "s1", msgs))
	visible := store.List("proj")
	kinds := map[Kind]int{}
	for _, f := range visible {
		kinds[f.Kind]++
	}
	if kinds[KindPath] != 1 {
		t.Fatalf("path facts = %d, want 1 (only the thrice-referenced path)", kinds[KindPath])
	}
	if kinds[KindCommand] == 0 {
		t.Fatal("expected go test / go build command facts")
	}
	// web/app.ts was mentioned once: below the evidence threshold.
	for _, f := range visible {
		if f.Text == "web/app.ts" {
			t.Fatal("single-mention path should not be visible yet")
		}
	}
	// Ordinary prose sediments nothing.
	plain := Extract("proj", "s2", []sessions.Message{msg("user", "今天天气不错，我们聊聊别的")})
	for _, f := range plain {
		if f.Kind == KindNote {
			t.Fatalf("plain prose produced a note: %+v", f)
		}
	}
}

func TestMergeAccumulatesAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "facts.json")
	s1 := NewStore(path)
	s1.Merge(Extract("proj", "s1", []sessions.Message{msg("user", "记住：发布前先跑全量测试")}))
	s1.Merge(Extract("proj", "s2", []sessions.Message{msg("user", "记住：发布前先跑全量测试")}))
	facts := s1.List("proj")
	if len(facts) != 1 || facts[0].Evidence != 2 || facts[0].Sessions != 2 {
		t.Fatalf("merged facts = %+v, want one fact with evidence 2 across 2 sessions", facts)
	}
	if err := s1.Save(); err != nil {
		t.Fatal(err)
	}
	s2 := NewStore(path)
	if err := s2.Load(); err != nil {
		t.Fatal(err)
	}
	if got := s2.List("proj"); len(got) != 1 || got[0].Evidence != 2 {
		t.Fatalf("reloaded facts = %+v", got)
	}
	if projects := s2.Projects(); len(projects) != 1 || projects[0] != "proj" {
		t.Fatalf("projects = %v", projects)
	}
}
