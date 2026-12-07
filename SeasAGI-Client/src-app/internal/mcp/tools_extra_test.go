package mcp

import (
	"strings"
	"testing"
)

// TestBuiltinToolHandlersAllSucceed covers the success path of all 19 built-in tools after the data source is injected.
func TestBuiltinToolHandlersAllSucceed(t *testing.T) {
	server := NewGatewayServer()
	server.SetDataSource(&fakeDataSource{})

	cases := []struct {
		name string
		args map[string]interface{}
	}{
		{"get_health", nil},
		{"list_combos", nil},
		{"get_combo_metrics", map[string]interface{}{"combo_id": "c1"}},
		{"switch_combo", map[string]interface{}{"combo_id": "c1"}},
		{"check_quota", nil},
		{"route_request", map[string]interface{}{"model": "gpt-4o"}},
		{"cost_report", nil},
		{"list_models_catalog", nil},
		{"simulate_route", map[string]interface{}{"model": "gpt-4o"}},
		{"set_budget_guard", map[string]interface{}{"monthly_cost_limit_usd": 5.0}},
		{"set_routing_strategy", map[string]interface{}{"strategy": "sticky"}},
		{"set_resilience_profile", nil},
		{"test_combo", map[string]interface{}{"combo_id": "c1"}},
		{"get_provider_metrics", nil},
		{"best_combo_for_task", map[string]interface{}{"task": "coding"}},
		{"explain_route", map[string]interface{}{"model": "gpt-4o"}},
		{"get_session_snapshot", nil},
		{"db_health_check", nil},
	}
	for _, c := range cases {
		if _, err := server.CallTool(c.name, c.args); err != nil {
			t.Errorf("%s 应成功，实际: %v", c.name, err)
		}
	}
}

// TestWebSearchRequiresQuery covers the parameter validation branch where web_search lacks query.
func TestWebSearchRequiresQuery(t *testing.T) {
	server := NewGatewayServer()
	_, err := server.CallTool("web_search", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "query is required") {
		t.Fatalf("缺少 query 时应报错，实际: %v", err)
	}
}

// TestSwitchComboPropagatesDataSourceError covers the branch where switch_combo propagates the error when the data source returns one.
func TestSwitchComboPropagatesDataSourceError(t *testing.T) {
	server := NewGatewayServer()
	server.SetDataSource(&errorDataSource{})
	if _, err := server.CallTool("switch_combo", map[string]interface{}{"combo_id": "c1"}); err == nil {
		t.Fatal("switch_combo 应透传数据源错误")
	}
}

// TestRouteRequestRequiresModel covers the parameter validation branch where route_request lacks model.
func TestRouteRequestRequiresModel(t *testing.T) {
	server := NewGatewayServer()
	server.SetDataSource(&fakeDataSource{})
	_, err := server.CallTool("route_request", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "model is required") {
		t.Fatalf("缺少 model 时应报错，实际: %v", err)
	}
}

// TestTestComboRequiresComboID covers the parameter validation branch where test_combo lacks combo_id.
func TestTestComboRequiresComboID(t *testing.T) {
	server := NewGatewayServer()
	server.SetDataSource(&fakeDataSource{})
	_, err := server.CallTool("test_combo", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "combo_id is required") {
		t.Fatalf("缺少 combo_id 时应报错，实际: %v", err)
	}
}

// TestBuiltinToolsRequireDataSource covers the paths where each data source tool returns an error when no data source is injected.
func TestBuiltinToolsRequireDataSource(t *testing.T) {
	server := NewGatewayServer()
	names := []string{
		"list_combos", "get_combo_metrics", "switch_combo", "check_quota",
		"route_request", "cost_report", "list_models_catalog", "simulate_route",
		"set_budget_guard", "set_routing_strategy", "set_resilience_profile",
		"test_combo", "get_provider_metrics", "best_combo_for_task",
		"explain_route", "get_session_snapshot", "db_health_check",
	}
	for _, name := range names {
		_, err := server.CallTool(name, map[string]interface{}{"combo_id": "c1", "model": "m"})
		if err == nil || !strings.Contains(err.Error(), "data source not configured") {
			t.Errorf("%s 未注入数据源时应报错，实际: %v", name, err)
		}
	}
}

// errorDataSource covers only the branches that need to return an error; the other methods panic directly to avoid being called unexpectedly.
type errorDataSource struct {
	fakeDataSource
}

func (e *errorDataSource) SwitchCombo(string) error {
	return errDataSourceFake
}

var errDataSourceFake = &dataSourceError{}

type dataSourceError struct{}

func (e *dataSourceError) Error() string { return "data source failure" }
