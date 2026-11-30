//go:build darwin

package keychain

import (
	"strings"
	"testing"
	"unsafe"
)

func TestKeychainReadBranches(t *testing.T) {
	orig := kcReadRaw
	t.Cleanup(func() { kcReadRaw = orig })

	// Success with data: keychainRead returns the raw value, platformGet trims it.
	kcReadRaw = func(_, _ unsafe.Pointer) (unsafe.Pointer, unsafe.Pointer, int) {
		return unsafe.Pointer(cString("  token  ")), nil, 0
	}
	got, rc, errMsg := keychainRead("k")
	if got != "  token  " || rc != 0 || errMsg != "" {
		t.Fatalf("keychainRead = %q, %d, %q", got, rc, errMsg)
	}
	if masked, err := platformGet("k"); err != nil || masked != "token" {
		t.Fatalf("platformGet = %q, %v", masked, err)
	}

	// Not found.
	kcReadRaw = func(_, _ unsafe.Pointer) (unsafe.Pointer, unsafe.Pointer, int) {
		return nil, nil, 1
	}
	if got, err := platformGet("k"); err != nil || got != "" {
		t.Fatalf("platformGet not-found = %q, %v", got, err)
	}

	// Success without data.
	kcReadRaw = func(_, _ unsafe.Pointer) (unsafe.Pointer, unsafe.Pointer, int) {
		return nil, nil, 0
	}
	if got, rc, errMsg := keychainRead("k"); got != "" || rc != 0 || errMsg != "" {
		t.Fatalf("keychainRead empty = %q, %d, %q", got, rc, errMsg)
	}

	// Failure.
	kcReadRaw = func(_, _ unsafe.Pointer) (unsafe.Pointer, unsafe.Pointer, int) {
		return nil, unsafe.Pointer(cString("boom")), -1
	}
	if _, err := platformGet("k"); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("platformGet expected error containing boom, got %v", err)
	}
}

func TestKeychainWriteBranches(t *testing.T) {
	orig := kcWriteRaw
	t.Cleanup(func() { kcWriteRaw = orig })

	kcWriteRaw = func(_, _, _ unsafe.Pointer) (unsafe.Pointer, int) { return nil, 0 }
	if rc, msg := keychainWrite("k", "v"); rc != 0 || msg != "" {
		t.Fatalf("keychainWrite = %d, %q", rc, msg)
	}
	if err := platformSave("k", "v"); err != nil {
		t.Fatalf("platformSave: %v", err)
	}

	kcWriteRaw = func(_, _, _ unsafe.Pointer) (unsafe.Pointer, int) {
		return unsafe.Pointer(cString("denied")), -1
	}
	if err := platformSave("k", "v"); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("platformSave expected error containing denied, got %v", err)
	}
}

func TestKeychainRemoveBranches(t *testing.T) {
	orig := kcRemoveRaw
	t.Cleanup(func() { kcRemoveRaw = orig })

	kcRemoveRaw = func(_, _ unsafe.Pointer) (unsafe.Pointer, int) { return nil, 0 }
	if rc, msg := keychainRemove("k"); rc != 0 || msg != "" {
		t.Fatalf("keychainRemove = %d, %q", rc, msg)
	}
	if err := platformDelete("k"); err != nil {
		t.Fatalf("platformDelete: %v", err)
	}

	kcRemoveRaw = func(_, _ unsafe.Pointer) (unsafe.Pointer, int) {
		return unsafe.Pointer(cString("denied")), -1
	}
	if err := platformDelete("k"); err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("platformDelete expected error containing denied, got %v", err)
	}
}

func TestCStringHelpers(t *testing.T) {
	if got := cErrString(nil); got != "unknown keychain error" {
		t.Fatalf("cErrString(nil) = %q", got)
	}

	p := cString("  boom \n")
	if got := cErrString(p); got != "boom" {
		t.Fatalf("cErrString = %q, want boom", got)
	}
	freeCString(p)
	freeCString(nil)
}
