package responses

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBindingStorePutGet(t *testing.T) {
	store := NewBindingStore("")
	store.Put(Binding{ResponseID: "resp_1", ChannelID: "ch1", UpstreamModel: "m1", Model: "m1"})

	got, ok := store.Get("resp_1")
	if !ok || got.ChannelID != "ch1" || got.UpstreamModel != "m1" {
		t.Fatalf("binding not stored: %+v ok=%v", got, ok)
	}
	if _, ok := store.Get("missing"); ok {
		t.Fatalf("missing binding must not resolve")
	}
}

func TestBindingStoreExpiry(t *testing.T) {
	store := NewBindingStore("")
	store.Put(Binding{
		ResponseID: "resp_old",
		ChannelID:  "ch1",
		ExpiresAt:  time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
	})
	if _, ok := store.Get("resp_old"); ok {
		t.Fatalf("expired binding must not resolve")
	}
	if store.Len() != 0 {
		t.Fatalf("expired binding must be pruned, len=%d", store.Len())
	}
}

func TestBindingStorePersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bindings.json")
	store := NewBindingStore(path)
	store.Put(Binding{ResponseID: "resp_p", ChannelID: "ch9", UpstreamModel: "m9", Model: "m9"})

	reloaded := NewBindingStore(path)
	got, ok := reloaded.Get("resp_p")
	if !ok || got.ChannelID != "ch9" {
		t.Fatalf("binding did not persist: %+v ok=%v", got, ok)
	}
}

func TestJobStoreLifecycle(t *testing.T) {
	store := NewJobStore("")
	job := store.Create("test-model", []byte(`{"model":"test-model"}`))
	if job.Status != JobQueued {
		t.Fatalf("new job must be queued: %+v", job)
	}

	claimed, ok := store.ClaimNext()
	if !ok || claimed.Status != JobRunning || claimed.Attempts != 1 || claimed.ID != job.ID {
		t.Fatalf("unexpected claim: %+v ok=%v", claimed, ok)
	}
	if _, ok := store.ClaimNext(); ok {
		t.Fatalf("running job must not be claimed twice")
	}

	store.Finish(job.ID, JobSucceeded, []byte(`{"id":"resp_x","status":"completed"}`), "")
	done, ok := store.Get(job.ID)
	if !ok || done.Status != JobSucceeded || len(done.Result) == 0 || done.Body != nil {
		t.Fatalf("unexpected finished job: %+v", done)
	}
}

func TestJobStoreCancelQueued(t *testing.T) {
	store := NewJobStore("")
	job := store.Create("m", []byte(`{}`))
	if !store.Cancel(job.ID) {
		t.Fatalf("queued job should be cancellable")
	}
	got, _ := store.Get(job.ID)
	if got.Status != JobCancelled {
		t.Fatalf("unexpected status after cancel: %s", got.Status)
	}

	running := store.Create("m", []byte(`{}`))
	if _, ok := store.ClaimNext(); !ok {
		t.Fatalf("expected claim")
	}
	if store.Cancel(running.ID) {
		t.Fatalf("running job must not be cancellable")
	}
}

func TestJobStoreRequeuesInterruptedJobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	store := NewJobStore(path)
	job := store.Create("m", []byte(`{"model":"m"}`))
	if _, ok := store.ClaimNext(); !ok {
		t.Fatalf("expected claim")
	}

	// Simulate the process exiting during task execution: after reloading, running should return to queued.
	reloaded := NewJobStore(path)
	got, ok := reloaded.Get(job.ID)
	if !ok || got.Status != JobQueued {
		t.Fatalf("interrupted job must be requeued: %+v ok=%v", got, ok)
	}
}
