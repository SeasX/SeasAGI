package providers

import "testing"

func TestAPIPathAvoidsDuplicateVersionSegment(t *testing.T) {
	cases := []struct {
		base string
		path string
		want string
	}{
		{"https://api.groq.com/openai/v1", "/chat/completions", "https://api.groq.com/openai/v1/chat/completions"},
		{"https://openrouter.ai/api/v1/", "/chat/completions", "https://openrouter.ai/api/v1/chat/completions"},
		{"https://generativelanguage.googleapis.com/v1beta/openai", "/chat/completions", "https://generativelanguage.googleapis.com/v1beta/openai/chat/completions"},
		{"https://api.deepseek.com/v1", "/models", "https://api.deepseek.com/v1/models"},
		{"https://api.openai.com", "/chat/completions", "https://api.openai.com/v1/chat/completions"},
		{"https://example.com/api", "/models", "https://example.com/api/v1/models"},
	}
	for _, tc := range cases {
		if got := apiPath(tc.base, tc.path); got != tc.want {
			t.Errorf("apiPath(%q, %q) = %q, want %q", tc.base, tc.path, got, tc.want)
		}
	}
}
