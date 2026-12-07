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

// The alias layer sorts targets by weight and inherits undeclared capability declarations from the primary target.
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
	// An explicitly narrowed input modality wins; other declarations are inherited from the primary target.
	if len(fast.InputModalities) != 1 || fast.InputModalities[0] != "text" {
		t.Fatalf("explicit modalities must win: %v", fast.InputModalities)
	}
	if len(fast.Capabilities) != 3 || fast.ContextWindow != 128000 {
		t.Fatalf("declarations not inherited: %+v", fast)
	}

	// Even without routes, an old catalog must be able to derive same-name routes.
	derived := findRoute(t, routes, "gpt-4o-mini")
	if !derived.Derived || derived.PrimaryModel() != "gpt-4o-mini" {
		t.Fatalf("unexpected derived route: %+v", derived)
	}
}

// Only explicit aliases take part in admission; derived routes and undeclared models keep their previous behavior.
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

// Undeclared models keep "model name is the upstream model name"; explicit aliases return all candidate targets.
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
