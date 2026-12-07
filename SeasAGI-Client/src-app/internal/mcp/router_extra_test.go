package mcp

import (
	"errors"
	"testing"
)

func TestToolCatalogRegisterRejectsEmpty(t *testing.T) {
	catalog := NewToolCatalog()
	if catalog.Register("", UpstreamTool{Name: "echo"}) {
		t.Fatal("空 server 应被拒绝")
	}
	if catalog.Register("srv", UpstreamTool{}) {
		t.Fatal("空 tool 名应被拒绝")
	}
	if entries := catalog.List(); len(entries) != 0 {
		t.Fatalf("不应登记任何条目，实际 %d", len(entries))
	}
}

func TestRouterCatalogAndFindToolsSupported(t *testing.T) {
	catalog := NewToolCatalog()
	if !catalog.Register("srv", UpstreamTool{Name: "echo"}) {
		t.Fatal("注册失败")
	}
	router := NewRouter(catalog, NewCapabilityNegotiator(ClientCapabilities{DynamicDiscovery: true}))
	if router.Catalog() != catalog {
		t.Fatal("Catalog 应返回同一实例")
	}
	got, err := router.FindTools("srv")
	if err != nil {
		t.Fatalf("FindTools: %v", err)
	}
	if len(got) != 1 || got[0].Tool.Name != "echo" {
		t.Fatalf("FindTools 结果不符: %+v", got)
	}
}

// TestRouterNilNegotiatorDefaults covers the default branch of NewRouter when negotiator is nil.
func TestRouterNilNegotiatorDefaults(t *testing.T) {
	router := NewRouter(nil, nil)
	if router.Catalog() == nil {
		t.Fatal("catalog 应回退为非 nil 空目录")
	}
	if _, err := router.FindTools("srv"); !errors.Is(err, ErrCapabilityUnsupported) {
		t.Fatalf("默认客户端能力应不支持动态发现，实际 %v", err)
	}
}

// TestRouterSetCapabilitiesEnablesDiscovery covers the branch that allows dynamic discovery after SetCapabilities.
func TestRouterSetCapabilitiesEnablesDiscovery(t *testing.T) {
	router := NewRouter(NewToolCatalog(), nil)
	if _, err := router.FindTools("srv"); !errors.Is(err, ErrCapabilityUnsupported) {
		t.Fatalf("初始应不支持动态发现，实际 %v", err)
	}
	router.SetCapabilities(ClientCapabilities{DynamicDiscovery: true})
	if _, err := router.FindTools("srv"); err != nil {
		t.Fatalf("启用后应允许 FindTools，实际 %v", err)
	}
}
