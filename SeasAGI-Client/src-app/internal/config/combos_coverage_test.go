package config

import (
	"testing"

	"github.com/SeasAGI/SeasAGI-Client/internal/usage"
)

// TestModelCostBranches covers the lookup branches of ModelCost / modelCost
// against the unified pricing table generated from pricing/model-prices.yaml.
// Expected values are read from the table itself: list prices drift with
// every verification pass (claude-sonnet-5's output price moved 15 -> 10 in
// the 2026-12-10 pass), so hardcoding prices makes this test fail on data
// updates that change no code.
func TestModelCostBranches(t *testing.T) {
	tablePrice := func(model string) float64 {
		p, ok := usage.LookupPricing(model)
		if !ok {
			t.Fatalf("model %s missing from the pricing table; pick a listed model", model)
		}
		return p.OutputPriceUSDPer1M()
	}
	// Exact hits in the usage pricing table.
	if got, want := ModelCost("gpt-4o"), tablePrice("gpt-4o"); got != want {
		t.Fatalf("ModelCost(gpt-4o) = %v, want %v", got, want)
	}
	if got, want := ModelCost("o3"), tablePrice("o3"); got != want {
		t.Fatalf("ModelCost(o3) = %v, want %v", got, want)
	}
	// Prefix hit: a dated snapshot resolves through its base model entry.
	if got, want := ModelCost("claude-sonnet-5-20260101"), tablePrice("claude-sonnet-5"); got != want {
		t.Fatalf("ModelCost(claude-sonnet-5-20260101) = %v, want base entry %v", got, want)
	}
	// All miss -> default 1.0.
	if got := ModelCost("totally-unknown-model"); got != 1.0 {
		t.Fatalf("ModelCost(unknown) = %v, want 1", got)
	}
}

// TestFindComboByModelViaModels covers looking up by model when only Models (no Steps) is configured.
func TestFindComboByModelViaModels(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	svc.config.ModelCombos = []ModelCombo{
		{Name: "models-only", Models: []string{"gpt-4o"}},
		{Name: "steps-only", Steps: []ModelComboStep{{Model: "claude-sonnet-5"}}},
	}

	found := svc.FindComboByModel("gpt-4o")
	if found == nil || found.Name != "models-only" {
		t.Fatalf("应通过 Models 命中, got %+v", found)
	}
	if found := svc.FindComboByModel("claude-sonnet-5"); found == nil || found.Name != "steps-only" {
		t.Fatalf("应通过 Steps 命中, got %+v", found)
	}
}

// TestNormalizeComboForReadBuildsSteps covers the branch that derives Steps from Models.
func TestNormalizeComboForReadBuildsSteps(t *testing.T) {
	got := normalizeComboForRead(ModelCombo{
		Name:        "models-only",
		Description: "  desc  ",
		Tags:        []string{" a ", "", "a", "b"},
		Models:      []string{"m1", "m2"},
	})
	if len(got.Steps) != 2 || got.Steps[0].Model != "m1" || got.Steps[1].Model != "m2" {
		t.Fatalf("Steps 未从 Models 构建: %+v", got.Steps)
	}
	if got.Description != "desc" {
		t.Fatalf("Description 未 trim: %q", got.Description)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "a" || got.Tags[1] != "b" {
		t.Fatalf("Tags 未归一化: %v", got.Tags)
	}
	if len(got.Models) != 2 || got.Models[0] != "m1" {
		t.Fatalf("Models 未由 Steps 重建: %v", got.Models)
	}
}

// TestSaveComboTemplateBranches covers the various branches of saving a template.
func TestSaveComboTemplateBranches(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})

	if err := svc.SaveComboTemplate(ModelCombo{Name: "  "}); err == nil {
		t.Fatal("空名称应报错")
	}
	if err := svc.SaveComboTemplate(ModelCombo{Name: "empty"}); err == nil {
		t.Fatal("无步骤应报错")
	}

	// Only Models provided -> derive Steps.
	if err := svc.SaveComboTemplate(ModelCombo{
		Name:     "models-only",
		Models:   []string{"gpt-4o", "gpt-4o-mini"},
		Strategy: "",
		Tags:     []string{" x "},
	}); err != nil {
		t.Fatalf("models-only 模板: %v", err)
	}
	got := svc.config.ComboTemplates
	var saved *ModelCombo
	for i := range got {
		if got[i].Name == "models-only" {
			saved = &got[i]
		}
	}
	if saved == nil || len(saved.Steps) != 2 {
		t.Fatalf("Models 未反推 Steps: %+v", saved)
	}
	if saved.Strategy != "fallback" || saved.StickyUses != 1 {
		t.Fatalf("默认值未补齐: strategy=%q sticky=%d", saved.Strategy, saved.StickyUses)
	}

	// Updating with the same name goes through the replace branch.
	if err := svc.SaveComboTemplate(ModelCombo{
		Name:  "models-only",
		Steps: []ModelComboStep{{Model: "claude-sonnet-5"}},
	}); err != nil {
		t.Fatalf("更新模板: %v", err)
	}
	count := 0
	for _, tpl := range svc.config.ComboTemplates {
		if tpl.Name == "models-only" {
			count++
			if len(tpl.Steps) != 1 || tpl.Steps[0].Model != "claude-sonnet-5" {
				t.Fatalf("模板未被替换: %+v", tpl)
			}
		}
	}
	if count != 1 {
		t.Fatalf("同名模板应仅保留一份, got %d", count)
	}
}

// TestRenameComboTemplateErrors covers the error branches of renaming a template.
func TestRenameComboTemplateErrors(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	if err := svc.RenameComboTemplate("", "new"); err == nil {
		t.Fatal("旧名称为空应报错")
	}
	if err := svc.RenameComboTemplate("old", "  "); err == nil {
		t.Fatal("新名称为空应报错")
	}
	if err := svc.RenameComboTemplate("missing", "new"); err == nil {
		t.Fatal("不存在的模板应报错")
	}
}

// TestSaveModelComboUpdateExisting covers the update branch for a combo with the same name.
func TestSaveModelComboUpdateExisting(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	base := ModelCombo{
		Name:        "combo",
		Description: "first",
		Steps:       []ModelComboStep{{Model: "gpt-4o"}},
	}
	if err := svc.SaveModelCombo(base); err != nil {
		t.Fatalf("首次保存: %v", err)
	}
	base.Description = "second"
	base.Steps = []ModelComboStep{{Model: "gpt-4o-mini"}}
	if err := svc.SaveModelCombo(base); err != nil {
		t.Fatalf("更新保存: %v", err)
	}
	combos := svc.ListModelCombos()
	if len(combos) != 1 {
		t.Fatalf("同名组合应仅保留一份, got %d", len(combos))
	}
	if combos[0].Description != "second" || combos[0].Steps[0].Model != "gpt-4o-mini" {
		t.Fatalf("组合未被更新: %+v", combos[0])
	}
}

// TestDeleteModelComboMixed covers combos that are hit and missed during deletion.
func TestDeleteModelComboMixed(t *testing.T) {
	svc := newCoverageService(t, AppConfig{})
	for _, name := range []string{"keep", "remove"} {
		if err := svc.SaveModelCombo(ModelCombo{
			Name:  name,
			Steps: []ModelComboStep{{Model: "gpt-4o"}},
		}); err != nil {
			t.Fatalf("save %s: %v", name, err)
		}
	}
	if err := svc.DeleteModelCombo("remove"); err != nil {
		t.Fatalf("DeleteModelCombo: %v", err)
	}
	if _, ok := svc.GetModelCombo("keep"); !ok {
		t.Fatal("未命中的组合不应被删除")
	}
	if _, ok := svc.GetModelCombo("remove"); ok {
		t.Fatal("目标组合应被删除")
	}
}

// TestNormalizeComboHelpers covers the dedup/empty-value branches of step and tag normalization.
func TestNormalizeComboHelpers(t *testing.T) {
	steps := normalizeComboSteps([]ModelComboStep{
		{Model: " a "},
		{Model: ""},
		{Model: "a"},
		{Model: " b ", ChannelID: " c "},
	})
	if len(steps) != 2 {
		t.Fatalf("steps = %d, want 2: %+v", len(steps), steps)
	}
	if steps[0].Model != "a" || steps[1].Model != "b" || steps[1].ChannelID != "c" {
		t.Fatalf("steps 归一化不符: %+v", steps)
	}

	tags := normalizeTags([]string{" a ", "", "a", "b", "b"})
	if len(tags) != 2 || tags[0] != "a" || tags[1] != "b" {
		t.Fatalf("tags 归一化不符: %v", tags)
	}
}
