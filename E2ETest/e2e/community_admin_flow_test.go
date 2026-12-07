package e2e

import (
	"net/http"
	"strings"
	"testing"

	"seasagi/e2etest/harness"
)

// TestCommunityAdminChannelAndCombo community admin API: channel CRUD + user combo CRUD.
// Public HTTP contracts only (ADMIN_SECRET Bearer and user JWT), never internal implementation.
func TestCommunityAdminChannelAndCombo(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)

	userToken := api.Register(t, "community-admin@example.com", "community-password-123")

	// Create a channel (admin API) with one model.
	created := api.DoJSON(t, http.MethodPost, "/api/v1/admin/channels", map[string]any{
		"channel_id":    "e2e_admin_ch",
		"channel_type":  "platform",
		"provider_type": "openai",
		"display_name":  "E2E Admin Channel",
		"base_url":      up.URL(),
		"enabled":       true,
		"models": []map[string]string{
			{"model_id": "gpt-4o-mini", "model_name": "gpt-4o-mini", "capability": "chat"},
		},
	}, env.AdminSecret)
	if created.Status != http.StatusCreated {
		t.Fatalf("创建通道: 期望 201 实际 %d: %s", created.Status, created.Raw)
	}

	// It appears in the list, with its model.
	listed := api.DoJSON(t, http.MethodGet, "/api/v1/admin/channels", nil, env.AdminSecret)
	if listed.Status != http.StatusOK {
		t.Fatalf("通道列表: 期望 200 实际 %d: %s", listed.Status, listed.Raw)
	}
	if !strings.Contains(listed.Raw, "e2e_admin_ch") || !strings.Contains(listed.Raw, "gpt-4o-mini") {
		t.Fatalf("通道列表未包含新建通道/模型: %s", listed.Raw)
	}

	// Update the name.
	updated := api.DoJSON(t, http.MethodPut, "/api/v1/admin/channels/e2e_admin_ch", map[string]any{
		"display_name": "E2E Admin Channel Renamed",
	}, env.AdminSecret)
	if updated.Status != http.StatusOK {
		t.Fatalf("更新通道: 期望 200 实际 %d: %s", updated.Status, updated.Raw)
	}
	if !strings.Contains(updated.Raw, "Renamed") {
		t.Fatalf("更新后的通道未体现新名称: %s", updated.Raw)
	}

	// User-level combo: create → list → delete.
	combo := api.DoJSON(t, http.MethodPost, "/api/v1/combos", map[string]any{
		"logical_name": "e2e-combo",
		"display_name": "E2E Combo",
		"strategy":     "fallback",
		"steps":        []map[string]string{{"model": "gpt-4o-mini"}},
	}, userToken)
	if combo.Status != http.StatusCreated && combo.Status != http.StatusOK {
		t.Fatalf("创建 Combo: 期望 201/200 实际 %d: %s", combo.Status, combo.Raw)
	}
	comboID := ""
	if data, ok := combo.Get("data").(map[string]any); ok {
		comboID, _ = data["combo_id"].(string)
	}
	if comboID == "" {
		t.Fatalf("创建 Combo 未返回 combo_id: %s", combo.Raw)
	}

	combos := api.DoJSON(t, http.MethodGet, "/api/v1/combos", nil, userToken)
	if combos.Status != http.StatusOK || !strings.Contains(combos.Raw, "e2e-combo") {
		t.Fatalf("Combo 列表未包含新建项: %d %s", combos.Status, combos.Raw)
	}

	deletedCombo := api.DoJSON(t, http.MethodDelete, "/api/v1/combos/"+comboID, nil, userToken)
	if deletedCombo.Status != http.StatusOK {
		t.Fatalf("删除 Combo: 期望 200 实际 %d: %s", deletedCombo.Status, deletedCombo.Raw)
	}

	// Delete the channel.
	deleted := api.DoJSON(t, http.MethodDelete, "/api/v1/admin/channels/e2e_admin_ch", nil, env.AdminSecret)
	if deleted.Status != http.StatusOK {
		t.Fatalf("删除通道: 期望 200 实际 %d: %s", deleted.Status, deleted.Raw)
	}
}

// TestCommunityUsageStatsAndDevices after internal usage reporting, admin statistics are visible; the device bind/unbind loop closes.
func TestCommunityUsageStatsAndDevices(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)

	userToken := api.Register(t, "community-usage@example.com", "community-password-123")
	profile := api.DoJSON(t, http.MethodGet, "/api/v1/user/profile", nil, userToken)
	userID, _ := profile.Get("user_id").(string)
	if userID == "" {
		t.Fatalf("profile 未返回 user_id: %s", profile.Raw)
	}

	// Report usage for 3 requests (the platform fixes request_count at 1 per event, so distinct request_ids are used to accumulate).
	for _, id := range []string{"req-stats-1", "req-stats-2", "req-stats-3"} {
		ingest := api.DoJSON(t, http.MethodPost, "/api/v1/internal/usage", map[string]any{
			"request_id":    id,
			"user_id":       userID,
			"channel_id":    "e2e_community",
			"model":         "gpt-4o-mini",
			"input_tokens":  100,
			"output_tokens": 50,
			"status_code":   200,
		}, env.InternalToken)
		if ingest.Status != http.StatusOK {
			t.Fatalf("用量上报 %s: 期望 200 实际 %d: %s", id, ingest.Status, ingest.Raw)
		}
	}

	stats := api.DoJSON(t, http.MethodGet, "/api/v1/admin/usage/stats?user_id="+userID, nil, env.AdminSecret)
	if stats.Status != http.StatusOK {
		t.Fatalf("用量统计: 期望 200 实际 %d: %s", stats.Status, stats.Raw)
	}
	reqs, _ := stats.Get("total_requests").(float64)
	if reqs < 3 {
		t.Fatalf("total_requests = %v，期望 >= 3: %s", stats.Get("total_requests"), stats.Raw)
	}
	if tokens, _ := stats.Get("total_input_tokens").(float64); tokens < 300 {
		t.Fatalf("total_input_tokens = %v，期望 >= 300", stats.Get("total_input_tokens"))
	}

	// Device bind → list → unbind.
	bound := api.DoJSON(t, http.MethodPost, "/api/v1/devices/bind", map[string]string{
		"device_name": "E2E Device",
		"platform":    "darwin",
	}, userToken)
	if bound.Status != http.StatusCreated {
		t.Fatalf("绑定设备: 期望 201 实际 %d: %s", bound.Status, bound.Raw)
	}
	deviceID, _ := bound.Get("device_id").(string)
	if deviceID == "" {
		t.Fatalf("绑定设备未返回 device_id: %s", bound.Raw)
	}

	devices := api.DoJSON(t, http.MethodGet, "/api/v1/devices", nil, userToken)
	if devices.Status != http.StatusOK || !strings.Contains(devices.Raw, deviceID) {
		t.Fatalf("设备列表未包含新设备: %d %s", devices.Status, devices.Raw)
	}

	removed := api.DoJSON(t, http.MethodDelete, "/api/v1/devices/"+deviceID, nil, userToken)
	if removed.Status != http.StatusOK {
		t.Fatalf("解绑设备: 期望 200 实际 %d: %s", removed.Status, removed.Raw)
	}
}

// TestCommunityRelayOpsDrain data-plane ops: after drain business requests are rejected, and forwarding resumes after restore.
func TestCommunityRelayOpsDrain(t *testing.T) {
	if testing.Short() {
		t.Skip("E2E 需要编译并拉起真实进程，跳过 -short")
	}
	up := harness.NewFakeUpstream(t)
	up.SetContent("pong-drain")
	env := communityEnv(t, up.URL())
	api := harness.NewClient(env.PlatformURL)
	relay := harness.NewClient(env.RelayURL)
	token := api.Register(t, "community-drain@example.com", "community-password-123")
	body := map[string]any{
		"model":    "gpt-4o-mini",
		"messages": []map[string]string{{"role": "user", "content": "ping"}},
	}

	// Baseline: forwarding succeeds.
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
		t.Fatalf("基线转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}

	// drain: the channel is disabled.
	drained := relay.DoJSON(t, http.MethodPost, "/ops/channels/e2e_community/drain", nil, env.AdminSecret)
	if drained.Status != http.StatusOK {
		t.Fatalf("drain: 期望 200 实际 %d: %s", drained.Status, drained.Raw)
	}
	blocked := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token)
	if blocked.Status != http.StatusBadRequest {
		t.Fatalf("drain 后转发: 期望 400（无可用通道）实际 %d: %s", blocked.Status, blocked.Raw)
	}

	// restore: forwarding resumes.
	restored := relay.DoJSON(t, http.MethodPost, "/ops/channels/e2e_community/restore", nil, env.AdminSecret)
	if restored.Status != http.StatusOK {
		t.Fatalf("restore: 期望 200 实际 %d: %s", restored.Status, restored.Raw)
	}
	if resp := relay.DoJSON(t, http.MethodPost, "/relay/chat/completions", body, token); resp.Status != http.StatusOK {
		t.Fatalf("restore 后转发: 期望 200 实际 %d: %s", resp.Status, resp.Raw)
	}
}
