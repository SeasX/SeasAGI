package keychain

import "testing"

func TestMemoryStoreRoundTrip(t *testing.T) {
	if err := memorySave("k1", "v1"); err != nil {
		t.Fatalf("memorySave: %v", err)
	}
	got, err := memoryGet("k1")
	if err != nil || got != "v1" {
		t.Fatalf("memoryGet = %q, %v; want v1", got, err)
	}
	if err := memoryDelete("k1"); err != nil {
		t.Fatalf("memoryDelete: %v", err)
	}
	got, _ = memoryGet("k1")
	if got != "" {
		t.Fatalf("memoryGet after delete = %q, want empty", got)
	}
}

func TestTestBinaryDefaultsToMemoryStore(t *testing.T) {
	// This test itself runs in a .test binary, so the public API
	// must be served by the memory store, never the OS keychain.
	if !runningInThrowawayBinary() {
		t.Fatal("test binary not detected as a throwaway binary")
	}
	if err := SavePlatformToken("tok-123"); err != nil {
		t.Fatalf("SavePlatformToken: %v", err)
	}
	got, err := GetPlatformToken()
	if err != nil || got != "tok-123" {
		t.Fatalf("GetPlatformToken = %q, %v; want the memory value", got, err)
	}
	if err := ClearPlatformToken(); err != nil {
		t.Fatalf("ClearPlatformToken: %v", err)
	}
}
