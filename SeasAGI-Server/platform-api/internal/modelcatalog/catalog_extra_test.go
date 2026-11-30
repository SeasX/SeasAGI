package modelcatalog

import (
	"errors"
	"strings"
	"testing"
)

// 价格换算：负值与零统一归零，正数按四舍五入换算为微单位。
func TestUSDToMicro(t *testing.T) {
	cases := []struct {
		name string
		usd  float64
		want int64
	}{
		{"zero", 0, 0},
		{"negative clamped", -2.5, 0},
		{"round up", 2.5, 2_500_000},
		{"round down to zero", 0.0000004, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := USDToMicro(tc.usd); got != tc.want {
				t.Fatalf("USDToMicro(%v) = %d, want %d", tc.usd, got, tc.want)
			}
		})
	}
}

// YAML 结构与 Catalog 不匹配时应直接返回解析错误。
func TestParseCatalogRejectsMalformedYAML(t *testing.T) {
	if _, err := ParseCatalog([]byte("models: 42")); err == nil {
		t.Fatal("expected yaml type mismatch error")
	}
}

// nil catalog 必须被校验拒绝并返回聚合错误类型。
func TestValidateCatalogNil(t *testing.T) {
	err := ValidateCatalog(nil)
	if err == nil {
		t.Fatal("expected nil catalog to be rejected")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected *ValidationError, got %T", err)
	}
	if len(ve.Problems) != 1 || ve.Problems[0] != "catalog is nil" {
		t.Fatalf("unexpected problems: %v", ve.Problems)
	}
}

// 各类校验失败分支应聚合输出，而不是只报第一个问题。
func TestValidateCatalogProblemBranches(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "empty name",
			yaml: "  - name: \"\"\n    provider: \"openai\"\n    updated_at: \"2026-11-18\"\n",
			want: "name is required",
		},
		{
			name: "missing provider",
			yaml: "  - name: \"no-provider\"\n    updated_at: \"2026-11-18\"\n",
			want: "provider is required",
		},
		{
			name: "empty alias",
			yaml: "  - name: \"a\"\n    provider: \"openai\"\n    aliases: [\"\"]\n    updated_at: \"2026-11-18\"\n",
			want: "alias must not be empty",
		},
		{
			name: "alias duplicates own name",
			yaml: "  - name: \"self\"\n    provider: \"openai\"\n    aliases: [\"self\"]\n    updated_at: \"2026-11-18\"\n",
			want: "duplicates its own name",
		},
		{
			name: "bad deprecated_at",
			yaml: "  - name: \"dep\"\n    provider: \"openai\"\n    updated_at: \"2026-11-18\"\n    deprecated_at: \"2026/11/18\"\n",
			want: "must be YYYY-MM-DD",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseCatalog([]byte("version: 1\nmodels:\n" + tc.yaml))
			if err == nil {
				t.Fatalf("expected validation error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, err.Error())
			}
		})
	}
}

// 根目录场景：找不到 data/model-catalog.yaml 时返回错误（覆盖向上查找的终止分支）。
func TestFindCatalogFileNotFoundAtRoot(t *testing.T) {
	t.Chdir("/")
	if _, err := findCatalogFile(); err == nil {
		t.Fatal("expected error when catalog file is absent")
	}
}
