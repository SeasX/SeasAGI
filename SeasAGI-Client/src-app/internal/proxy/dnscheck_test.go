package proxy

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestDNSDetectorCheckSuccess(t *testing.T) {
	d := NewDNSDetector(func(ctx context.Context, host string) ([]string, error) {
		if host != "api.example.com" {
			t.Fatalf("host = %q, want api.example.com", host)
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("expected a bounded deadline on the lookup context")
		}
		return []string{"192.0.2.1"}, nil
	})

	ok, class, err := d.Check("api.example.com:443", time.Second)
	if !ok || err != nil || class != "" {
		t.Fatalf("expected success, got ok=%v class=%q err=%v", ok, class, err)
	}
}

func TestDNSDetectorCheckDNSError(t *testing.T) {
	dnsErr := &net.DNSError{Err: "no such host", Name: "nope.example.com", IsNotFound: true}
	d := NewDNSDetector(func(ctx context.Context, host string) ([]string, error) {
		return nil, dnsErr
	})

	ok, class, err := d.Check("nope.example.com", time.Second)
	if ok || err == nil {
		t.Fatalf("expected failure, got ok=%v err=%v", ok, err)
	}
	if class != NetworkErrorDNS {
		t.Fatalf("class = %q, want %q", class, NetworkErrorDNS)
	}
}

func TestDNSDetectorCheckTimeout(t *testing.T) {
	d := NewDNSDetector(func(ctx context.Context, host string) ([]string, error) {
		return nil, context.DeadlineExceeded
	})

	ok, class, err := d.Check("slow.example.com", 10*time.Millisecond)
	if ok || err == nil {
		t.Fatalf("expected failure, got ok=%v err=%v", ok, err)
	}
	if class != NetworkErrorTimeout {
		t.Fatalf("class = %q, want %q", class, NetworkErrorTimeout)
	}
}

func TestDNSDetectorCheckEmptyResult(t *testing.T) {
	d := NewDNSDetector(func(ctx context.Context, host string) ([]string, error) {
		return nil, nil
	})

	ok, class, err := d.Check("empty.example.com", time.Second)
	if ok || err == nil {
		t.Fatalf("expected failure, got ok=%v err=%v", ok, err)
	}
	if class != NetworkErrorDNS {
		t.Fatalf("class = %q, want %q", class, NetworkErrorDNS)
	}
}

func TestNeedDNSCanaryDefaultOff(t *testing.T) {
	t.Setenv(dnsCanaryEnv, "")
	if NeedDNSCanary() {
		t.Fatal("DNS canary must be disabled by default")
	}

	t.Setenv(dnsCanaryEnv, "1")
	if !NeedDNSCanary() {
		t.Fatal("explicit opt-in should enable the DNS canary")
	}
}
