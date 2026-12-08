package policy

import "testing"

func TestBuildPlan(t *testing.T) {
	nodes := []Node{
		{Shell: "N-us1", Name: "🇺🇸 US-1", Sub: "s1", Type: "ss"},
		{Shell: "N-us2", Name: "🇺🇸 US-2", Sub: "s1", Type: "ss"},
		{Shell: "N-jp1", Name: "🇯🇵 JP-1", Sub: "s1", Type: "ss"},
	}
	profs := map[string]map[string]any{
		"N-us1": {"alive": true, "latencyMs": 180, "okStreak": 5, "countryCode": "US", "hosting": false, "google": "ok", "codex": "ok"},
		"N-us2": {"alive": true, "latencyMs": 90, "okStreak": 1, "countryCode": "US", "hosting": true, "google": "ok", "codex": "ok"},
		"N-jp1": {"alive": true, "latencyMs": 60, "okStreak": 3, "countryCode": "JP", "hosting": false, "google": "ok", "codex": "ok"},
	}
	pol := map[string]any{
		"strategy": "stable", "region": "auto",
		"requireGoogle": true, "requireCodex": true, "allowHosting": false,
	}
	plan := BuildPlan(nodes, profs, pol, "", "")
	if plan.Excluded["N-us2"] != "hosting" {
		t.Errorf("expected N-us2 excluded as hosting, got %q", plan.Excluded["N-us2"])
	}
	// JP 与 US 各 1 个健康节点，JP 延迟更低应排第一
	if plan.Selected != "JP" {
		t.Errorf("Selected = %q, want JP (order=%v)", plan.Selected, plan.Order)
	}

	// 手动模式允许选中被淘汰的 N-us2
	pol["selectMode"] = "manual"
	pol["manualNode"] = "N-us2"
	plan2 := BuildPlan(nodes, profs, pol, "", "")
	if !plan2.Manual || plan2.Selected != "N-us2" {
		t.Errorf("manual mode failed: manual=%v selected=%q", plan2.Manual, plan2.Selected)
	}
}
