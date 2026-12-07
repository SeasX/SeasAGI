package gateway

// cache_key.go supplemental tests: covers the exceptional branches of tools normalization / empty-value checks / fingerprint computation.

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestNormalizeToolsValueEdgeCases(t *testing.T) {
	// Blank RawMessage / []byte normalize to nil
	for _, in := range []any{json.RawMessage("   "), []byte(""), json.RawMessage("")} {
		v, err := normalizeToolsValue(in)
		if err != nil || v != nil {
			t.Fatalf("%T: expect (nil,nil), got (%v,%v)", in, v, err)
		}
	}

	// Invalid JSON returns an error
	for _, in := range []any{json.RawMessage("{"), []byte("not-json")} {
		if _, err := normalizeToolsValue(in); err == nil {
			t.Fatalf("%T: invalid JSON must return an error", in)
		}
	}

	// A value that cannot be JSON-serialized returns an error
	if _, err := normalizeToolsValue(func() {}); err == nil {
		t.Fatal("func value must fail to marshal")
	}

	// A valid RawMessage is parsed into a generic structure
	v, err := normalizeToolsValue(json.RawMessage(`[{"type":"function"}]`))
	if err != nil {
		t.Fatalf("valid raw message: %v", err)
	}
	slice, ok := v.([]any)
	if !ok || len(slice) != 1 {
		t.Fatalf("unexpected normalized value: %#v", v)
	}
}

func TestCanonicalToolsFingerprintInvalid(t *testing.T) {
	if got := CanonicalToolsFingerprint(func() {}); got != invalidToolsFingerprint {
		t.Fatalf("unmarshalable tools must yield %q, got %q", invalidToolsFingerprint, got)
	}
	if got := CanonicalToolsFingerprint(json.RawMessage("{")); got != invalidToolsFingerprint {
		t.Fatalf("invalid raw JSON must yield %q, got %q", invalidToolsFingerprint, got)
	}
}

func TestCanonicalToolsFingerprintMarshalError(t *testing.T) {
	orig := canonicalToolsJSONMarshal
	canonicalToolsJSONMarshal = func(any) ([]byte, error) { return nil, errors.New("marshal failed") }
	t.Cleanup(func() { canonicalToolsJSONMarshal = orig })

	if got := CanonicalToolsFingerprint(sampleTools()); got != invalidToolsFingerprint {
		t.Fatalf("marshal failure must yield %q, got %q", invalidToolsFingerprint, got)
	}
}

func TestIsEmptyToolsValueKinds(t *testing.T) {
	var nilPtr *int
	x := 0

	cases := []struct {
		name string
		in   any
		want bool
	}{
		{"nil", nil, true},
		{"empty-slice", []any{}, true},
		{"empty-map", map[string]any{}, true},
		{"empty-array", [0]int{}, true},
		{"blank-string", "   ", true},
		{"nil-pointer", nilPtr, true},
		{"pointer-to-zero", &x, false},
		{"non-empty-string", "x", false},
		{"number", 0, false},
		{"non-empty-slice", []any{1}, false},
	}
	for _, tc := range cases {
		if got := isEmptyToolsValue(tc.in); got != tc.want {
			t.Errorf("%s: isEmptyToolsValue = %v, want %v", tc.name, got, tc.want)
		}
	}
}
