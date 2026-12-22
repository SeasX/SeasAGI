package logging

import (
	"strings"
	"testing"
)

func TestRedactTextMasksSecretsAndPII(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		wantHas string
		banned  string
	}{
		{"bearer", "Authorization: Bearer abcdefgh12345678", "Bearer [REDACTED]", "abcdefgh12345678"},
		{"openai key", "key sk-proj-abcdefgh1234567890 failed", "[REDACTED]", "sk-proj-abcdefgh1234567890"},
		{"anthropic key", "sk-ant-api03-abcdefgh1234567890", "[REDACTED]", "abcdefgh1234567890"},
		{"aws key", "creds AKIAIOSFODNN7EXAMPLE here", "[REDACTED]", "AKIAIOSFODNN7EXAMPLE"},
		{"github pat", "github_pat_11ABCDEFG0abcdefghijklmnopqrstuvwxyz", "[REDACTED]", "github_pat_11ABCDEFG0"},
		{"jwt", "token eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.signaturepart123", "[REDACTED]", "eyJzdWIiOiIxMjM0NTY3ODkwIn0"},
		{"email", "contact zhang.san@example.com for details", "z***@example.com", "zhang.san@"},
		{"cn phone", "call 13812345678 now", "138****5678", "13812345678"},
		{"intl phone", "call +1 415-555-0132 now", "+1 415-****0132", "555-0132"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactText(tc.in)
			if !strings.Contains(got, tc.wantHas) {
				t.Fatalf("RedactText(%q) = %q, want it to contain %q", tc.in, got, tc.wantHas)
			}
			if strings.Contains(got, tc.banned) {
				t.Fatalf("RedactText(%q) = %q, still contains banned %q", tc.in, got, tc.banned)
			}
		})
	}
}

func TestRedactTextLeavesOrdinaryTextAlone(t *testing.T) {
	in := "upstream returned 429 for model gpt-5 after 1200 ms, tokens 4096"
	if got := RedactText(in); got != in {
		t.Fatalf("RedactText changed ordinary text: %q -> %q", in, got)
	}
	if got := RedactText(""); got != "" {
		t.Fatalf("RedactText(\"\") = %q, want empty", got)
	}
}
