package channel

import (
	"errors"
	"testing"
)

func routeFixture() catalogFile {
	return catalogFile{
		Routes: []catalogRoute{{
			Alias:           "chat-fast",
			DisplayName:     "Fast chat",
			InputModalities: []string{"text"},
			Targets: []catalogRouteTarget{
				{Model: "qwen-turbo", Weight: 10},
				{Model: "gpt-4o-mini", Weight: 50},
			},
		}},
		Models: []catalogModel{
			{
				Name:                "gpt-4o-mini",
				DisplayName:         "GPT-4o mini",
				Provider:            "openai",
				ContextWindow:       128000,
				MaxOutputTokens:     16384,
				Capabilities:        []string{"chat", "vision", "tools"},
				SupportedParameters: []string{"temperature", "tools", "response_format"},
				InputModalities:     []string{"text", "image"},
				Endpoints:           []string{"chat/completions", "responses"},
			},
			{
				Name:                "qwen-turbo",
				Provider:            "qwen",
				ContextWindow:       8192,
				Capabilities:        []string{"chat"},
				SupportedParameters: []string{"temperature"},
				InputModalities:     []string{"text"},
				Endpoints:           []string{"chat/completions"},
			},
		},
	}
}

func findRoute(t *testing.T, routes []ModelRoute, alias string) ModelRoute {
	t.Helper()
	for _, r := range routes {
		if r.Alias == alias {
			return r
		}
	}
	t.Fatalf("route %q not found", alias)
	return ModelRoute{}
}

// 别名层按权重排序目标，并从主目标继承未声明的能力声明。
func TestNormalizeCatalogRoutesInheritsAndSorts(t *testing.T) {
	routes := normalizeCatalogRoutes(routeFixture())

	fast := findRoute(t, routes, "chat-fast")
	if fast.Derived {
		t.Fatal("explicit route must not be derived")
	}
	if fast.PrimaryModel() != "gpt-4o-mini" {
		t.Fatalf("primary must follow weight order, got %q", fast.PrimaryModel())
	}
	if got := fast.TargetModels(); len(got) != 2 || got[0] != "gpt-4o-mini" || got[1] != "qwen-turbo" {
		t.Fatalf("unexpected target order: %v", got)
	}
	// 显式收窄的输入模态优先，其余声明从主目标继承。
	if len(fast.InputModalities) != 1 || fast.InputModalities[0] != "text" {
		t.Fatalf("explicit modalities must win: %v", fast.InputModalities)
	}
	if len(fast.Capabilities) != 3 || fast.ContextWindow != 128000 {
		t.Fatalf("declarations not inherited: %+v", fast)
	}

	// 旧目录即使没有 routes，也必须能派生出同名路由。
	derived := findRoute(t, routes, "gpt-4o-mini")
	if !derived.Derived || derived.PrimaryModel() != "gpt-4o-mini" {
		t.Fatalf("unexpected derived route: %+v", derived)
	}
}

// 只有显式别名参与准入；派生路由与未声明模型保持原有行为。
func TestCheckModelAdmission(t *testing.T) {
	s := &Store{}
	s.SetRoutes(normalizeCatalogRoutes(routeFixture()))

	cases := []struct {
		name     string
		model    string
		endpoint string
		features RequestFeatures
		wantErr  string
	}{
		{name: "declared endpoint allowed", model: "chat-fast", endpoint: "chat/completions"},
		{name: "text only allows text", model: "chat-fast", endpoint: "chat/completions", features: RequestFeatures{InputModalities: []string{"text"}}},
		{name: "image rejected", model: "chat-fast", endpoint: "chat/completions", features: RequestFeatures{InputModalities: []string{"image"}}, wantErr: "input modality"},
		{name: "endpoint rejected", model: "chat-fast", endpoint: "images/generations", wantErr: "endpoint"},
		{name: "parameter inherited allowed", model: "chat-fast", endpoint: "chat/completions", features: RequestFeatures{Parameters: []string{"tools"}}},
		{name: "parameter rejected", model: "chat-fast", endpoint: "chat/completions", features: RequestFeatures{Parameters: []string{"reasoning"}}, wantErr: "parameter"},
		{name: "derived route not enforced", model: "gpt-4o-mini", endpoint: "images/generations", features: RequestFeatures{InputModalities: []string{"image"}}},
		{name: "unknown model not enforced", model: "not-in-catalog", endpoint: "embeddings"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := s.CheckModelAdmission(tc.model, tc.endpoint, tc.features)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected admission error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected admission error containing %q", tc.wantErr)
			}
			var ae *AdmissionError
			if !errors.As(err, &ae) {
				t.Fatalf("expected *AdmissionError, got %T", err)
			}
			if ae.Field != tc.wantErr {
				t.Fatalf("expected field %q, got %q (%v)", tc.wantErr, ae.Field, err)
			}
		})
	}
}

// 未声明的模型保持「模型名即上游模型名」，显式别名返回全部候选目标。
func TestRouteTargetModelsFallback(t *testing.T) {
	s := &Store{}
	s.SetRoutes(normalizeCatalogRoutes(routeFixture()))

	if got := s.RouteTargetModels("chat-fast"); len(got) != 2 || got[0] != "gpt-4o-mini" {
		t.Fatalf("unexpected alias targets: %v", got)
	}
	if got := s.RouteTargetModels("legacy-model"); len(got) != 1 || got[0] != "legacy-model" {
		t.Fatalf("legacy model must pass through, got %v", got)
	}
	if got := s.PrimaryRouteModel("chat-fast"); got != "gpt-4o-mini" {
		t.Fatalf("unexpected primary: %q", got)
	}
	if got := s.PrimaryRouteModel("gpt-4o-mini"); got != "" {
		t.Fatalf("derived route must not be treated as explicit alias: %q", got)
	}
	if got := s.ListDeclaredRoutes(); len(got) != 1 || got[0].Alias != "chat-fast" {
		t.Fatalf("unexpected declared routes: %+v", got)
	}
}
