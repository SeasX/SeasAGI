package relay

import (
	"io"
	"strings"
	"testing"
)

func TestPeekStreamFirstChunkRejectsEmptyStream(t *testing.T) {
	if _, _, err := peekStreamFirstChunk(strings.NewReader("")); err == nil {
		t.Fatal("empty stream must be rejected before committing headers")
	}
}

func TestPeekStreamFirstChunkReplaysData(t *testing.T) {
	const payload = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"
	prefix, reader, err := peekStreamFirstChunk(strings.NewReader(payload))
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if string(prefix) != payload {
		t.Fatalf("prefix mismatch: %q", string(prefix))
	}
	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}
	if string(rest) != payload {
		t.Fatalf("replayed payload mismatch: %q", string(rest))
	}
}
