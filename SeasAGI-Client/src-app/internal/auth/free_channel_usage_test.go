package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func loggedInAuthService() *Service {
	return &Service{
		info:  AuthInfo{IsLoggedIn: true},
		token: "test-token",
	}
}

// TestReportFreeChannelUsageResolvesCatalogID verifies the provider -> catalog id mapping,
// the POST body, bearer auth, and the short-lived cache that avoids refetching the catalog.
func TestReportFreeChannelUsageResolvesCatalogID(t *testing.T) {
	var listCalls, usageCalls int32
	var lastAuth string
	var lastBody map[string]int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/public/free-channels":
			atomic.AddInt32(&listCalls, 1)
			lastAuth = r.Header.Get("Authorization")
			fmt.Fprint(w, `{"object":"list","data":[{"id":7,"provider_id":"cerebras"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/public/free-channels/7/usage":
			atomic.AddInt32(&usageCalls, 1)
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
			fmt.Fprint(w, `{"data":{"quota_limit":10,"quota_used":1,"quota_remaining":9}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/public/funnel-events":
			fmt.Fprint(w, `{"recorded":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := loggedInAuthService()
	if err := svc.ReportFreeChannelUsage(context.Background(), "cerebras"); err != nil {
		t.Fatalf("first report: %v", err)
	}
	if err := svc.ReportFreeChannelUsage(context.Background(), "cerebras"); err != nil {
		t.Fatalf("second report: %v", err)
	}
	if got := atomic.LoadInt32(&listCalls); got != 1 {
		t.Fatalf("catalog fetches = %d, want 1 (cached)", got)
	}
	if got := atomic.LoadInt32(&usageCalls); got != 2 {
		t.Fatalf("usage posts = %d, want 2", got)
	}
	if lastAuth != "Bearer test-token" {
		t.Fatalf("authorization = %q", lastAuth)
	}
	if lastBody["count"] != 1 {
		t.Fatalf("usage body = %#v, want count=1", lastBody)
	}
}

func TestReportFreeChannelUsageSkipsAnonymous(t *testing.T) {
	var calls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := &Service{info: AuthInfo{IsLoggedIn: false}}
	if err := svc.ReportFreeChannelUsage(context.Background(), "cerebras"); err != nil {
		t.Fatalf("anonymous report returned error: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("anonymous report made %d requests, want 0", got)
	}
}

func TestReportFreeChannelUsageSurfacesServerError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":[{"id":7,"provider_id":"cerebras"}]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := loggedInAuthService()
	if err := svc.ReportFreeChannelUsage(context.Background(), "cerebras"); err == nil {
		t.Fatal("a rejected usage report must return an error")
	}
}

func TestReportFreeChannelUsageUnknownProviderIsNoop(t *testing.T) {
	var usageCalls int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":[{"id":7,"provider_id":"cerebras"}]}`)
			return
		}
		atomic.AddInt32(&usageCalls, 1)
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := loggedInAuthService()
	if err := svc.ReportFreeChannelUsage(context.Background(), "unknown-provider"); err != nil {
		t.Fatalf("unknown provider returned error: %v", err)
	}
	if got := atomic.LoadInt32(&usageCalls); got != 0 {
		t.Fatalf("unknown provider posted %d times, want 0", got)
	}
}

func TestFetchFreeChannelsForwardsRegion(t *testing.T) {
	var gotRegion string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRegion = r.URL.Query().Get("region")
		fmt.Fprint(w, `{"data":[]}`)
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := &Service{}
	if _, err := svc.FetchFreeChannels(context.Background(), "CN"); err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if gotRegion != "CN" {
		t.Fatalf("region = %q, want CN", gotRegion)
	}
}

func TestReportSponsorEvent(t *testing.T) {
	var events int32
	var lastKind string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/public/free-channels":
			fmt.Fprint(w, `{"data":[{"id":7,"provider_id":"cerebras"}]}`)
		case "/public/free-channels/7/sponsor-event":
			atomic.AddInt32(&events, 1)
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			lastKind = body["kind"]
			fmt.Fprint(w, `{"recorded":true}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := loggedInAuthService()
	if err := svc.ReportSponsorEvent(context.Background(), "cerebras", "impression"); err != nil {
		t.Fatalf("impression: %v", err)
	}
	if atomic.LoadInt32(&events) != 1 || lastKind != "impression" {
		t.Fatalf("events = %d, kind = %q", events, lastKind)
	}
	// Unknown kinds are dropped before any network call.
	if err := svc.ReportSponsorEvent(context.Background(), "cerebras", "purchase"); err != nil {
		t.Fatalf("invalid kind returned error: %v", err)
	}
	if atomic.LoadInt32(&events) != 1 {
		t.Fatalf("invalid kind posted %d events, want 1", events)
	}
}

func TestFreeChannelRewardsEndpoints(t *testing.T) {
	var redeeemBody map[string]string
	var authHeader string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/free-channels/rewards":
			if r.Method != http.MethodGet {
				t.Errorf("rewards method = %s, want GET", r.Method)
			}
			fmt.Fprint(w, `{"data":{"invite_code":"ABCD2345","bonus":20,"streak_days":4,"breakdown":{"invite":20}}}`)
		case "/free-channels/invite/redeem":
			if r.Method != http.MethodPost {
				t.Errorf("redeem method = %s, want POST", r.Method)
			}
			_ = json.NewDecoder(r.Body).Decode(&redeeemBody)
			fmt.Fprint(w, `{"data":{"invitee_bonus":20,"inviter_bonus":20}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := loggedInAuthService()
	data, err := svc.GetFreeChannelRewards(context.Background())
	if err != nil {
		t.Fatalf("rewards: %v", err)
	}
	if data["invite_code"] != "ABCD2345" {
		t.Fatalf("invite_code = %v", data["invite_code"])
	}
	if authHeader != "Bearer test-token" {
		t.Fatalf("authorization = %q", authHeader)
	}

	redeemed, err := svc.RedeemInviteCode(context.Background(), "abcd2345")
	if err != nil {
		t.Fatalf("redeem: %v", err)
	}
	if redeeemBody["code"] != "abcd2345" {
		t.Fatalf("redeem body = %#v", redeeemBody)
	}
	if redeemed["invitee_bonus"].(float64) != 20 {
		t.Fatalf("invitee_bonus = %v", redeemed["invitee_bonus"])
	}
}

func TestFreeChannelRewardsRequiresLogin(t *testing.T) {
	svc := &Service{info: AuthInfo{IsLoggedIn: false}}
	if _, err := svc.GetFreeChannelRewards(context.Background()); err == nil {
		t.Fatal("anonymous rewards must fail")
	}
	if _, err := svc.RedeemInviteCode(context.Background(), "ABCD2345"); err == nil {
		t.Fatal("anonymous redeem must fail")
	}
	if _, err := svc.RedeemInviteCode(context.Background(), "  "); err == nil {
		t.Fatal("empty code must fail")
	}
}

func TestRedeemInviteCodeSurfacesServerError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"error":"每个账号只能兑换一次邀请码"}`)
	}))
	defer ts.Close()
	t.Setenv("ENTERPRISE_API_BASE_URL", ts.URL)

	svc := loggedInAuthService()
	if _, err := svc.RedeemInviteCode(context.Background(), "ABCD2345"); err == nil {
		t.Fatal("a rejected redemption must return an error")
	}
}
