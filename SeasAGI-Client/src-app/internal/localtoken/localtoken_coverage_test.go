package localtoken

import (
	"errors"
	"testing"
)

// fakeKeychain is an in-memory stand-in for the three keychain hooks so tests never touch
// the real OS keychain. Each field controls one hook's behavior and records call counts.
type fakeKeychain struct {
	getOrCreateResult string
	getOrCreateErr    error
	getResult         string
	getErr            error
	resetResult       string
	resetErr          error

	getOrCreateCalls int
	getCalls         int
	resetCalls       int
}

func (f *fakeKeychain) install(t *testing.T) {
	t.Helper()
	prevGetOrCreate, prevGet, prevReset := getOrCreateAccessToken, getAccessToken, resetAccessToken
	getOrCreateAccessToken = func() (string, error) {
		f.getOrCreateCalls++
		return f.getOrCreateResult, f.getOrCreateErr
	}
	getAccessToken = func() (string, error) {
		f.getCalls++
		return f.getResult, f.getErr
	}
	resetAccessToken = func() (string, error) {
		f.resetCalls++
		return f.resetResult, f.resetErr
	}
	t.Cleanup(func() {
		getOrCreateAccessToken = prevGetOrCreate
		getAccessToken = prevGet
		resetAccessToken = prevReset
	})
}

func TestStoreGetOrCreate_Success(t *testing.T) {
	fake := &fakeKeychain{getOrCreateResult: "token-abc"}
	fake.install(t)

	store, err := NewStore()
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	token, err := store.GetOrCreate()
	if err != nil {
		t.Fatalf("GetOrCreate() error = %v", err)
	}
	if token != "token-abc" {
		t.Fatalf("GetOrCreate() = %q, want %q", token, "token-abc")
	}
	if fake.getOrCreateCalls != 1 {
		t.Fatalf("GetOrCreate() hook calls = %d, want 1", fake.getOrCreateCalls)
	}
}

func TestStoreGetOrCreate_Error(t *testing.T) {
	wantErr := errors.New("keychain unavailable")
	fake := &fakeKeychain{getOrCreateErr: wantErr}
	fake.install(t)

	store := &Store{}
	token, err := store.GetOrCreate()
	if !errors.Is(err, wantErr) {
		t.Fatalf("GetOrCreate() error = %v, want %v", err, wantErr)
	}
	if token != "" {
		t.Fatalf("GetOrCreate() token = %q, want empty", token)
	}
	if fake.getOrCreateCalls != 1 {
		t.Fatalf("GetOrCreate() hook calls = %d, want 1", fake.getOrCreateCalls)
	}
}

func TestStoreGet_Success(t *testing.T) {
	fake := &fakeKeychain{getResult: "token-xyz"}
	fake.install(t)

	store := &Store{}
	token, err := store.Get()
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if token != "token-xyz" {
		t.Fatalf("Get() = %q, want %q", token, "token-xyz")
	}
	if fake.getCalls != 1 {
		t.Fatalf("Get() hook calls = %d, want 1", fake.getCalls)
	}
}

func TestStoreGet_Error(t *testing.T) {
	wantErr := errors.New("read failed")
	fake := &fakeKeychain{getErr: wantErr}
	fake.install(t)

	store := &Store{}
	token, err := store.Get()
	if !errors.Is(err, wantErr) {
		t.Fatalf("Get() error = %v, want %v", err, wantErr)
	}
	if token != "" {
		t.Fatalf("Get() token = %q, want empty", token)
	}
	if fake.getCalls != 1 {
		t.Fatalf("Get() hook calls = %d, want 1", fake.getCalls)
	}
}

func TestStoreReset_Success(t *testing.T) {
	fake := &fakeKeychain{resetResult: "token-new"}
	fake.install(t)

	store := &Store{}
	token, err := store.Reset()
	if err != nil {
		t.Fatalf("Reset() error = %v", err)
	}
	if token != "token-new" {
		t.Fatalf("Reset() = %q, want %q", token, "token-new")
	}
	if fake.resetCalls != 1 {
		t.Fatalf("Reset() hook calls = %d, want 1", fake.resetCalls)
	}
}

func TestStoreReset_Error(t *testing.T) {
	wantErr := errors.New("save failed")
	fake := &fakeKeychain{resetErr: wantErr}
	fake.install(t)

	store := &Store{}
	token, err := store.Reset()
	if !errors.Is(err, wantErr) {
		t.Fatalf("Reset() error = %v, want %v", err, wantErr)
	}
	if token != "" {
		t.Fatalf("Reset() token = %q, want empty", token)
	}
	if fake.resetCalls != 1 {
		t.Fatalf("Reset() hook calls = %d, want 1", fake.resetCalls)
	}
}

// TestStoreLifecycle verifies the constructor and Close semantics and that distinct method
// calls are routed to their own hooks (no cross-talk between Get/GetOrCreate/Reset).
func TestStoreLifecycle(t *testing.T) {
	fake := &fakeKeychain{
		getOrCreateResult: "created",
		getResult:         "got",
		resetResult:       "reset",
	}
	fake.install(t)

	store, err := NewStore()
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	if store == nil {
		t.Fatal("NewStore() returned nil store")
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	// Close is idempotent and safe to call again.
	if err := store.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}

	if got, err := store.GetOrCreate(); err != nil || got != "created" {
		t.Fatalf("GetOrCreate() = %q, %v; want %q, nil", got, err, "created")
	}
	if got, err := store.Get(); err != nil || got != "got" {
		t.Fatalf("Get() = %q, %v; want %q, nil", got, err, "got")
	}
	if got, err := store.Reset(); err != nil || got != "reset" {
		t.Fatalf("Reset() = %q, %v; want %q, nil", got, err, "reset")
	}

	if fake.getOrCreateCalls != 1 || fake.getCalls != 1 || fake.resetCalls != 1 {
		t.Fatalf("hook calls = (%d, %d, %d), want (1, 1, 1)",
			fake.getOrCreateCalls, fake.getCalls, fake.resetCalls)
	}
}
