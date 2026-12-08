package policy

import "testing"

func TestBuildPlan(t *testing.T) {
	nodes := []Node{
		{Shell: "N-us1", Name: "🇺🇸 US-1", Sub: "s1", Type: "ss"},
		{Shell: "N-us2", Name: "🇺🇸 US-2", Sub: "s1", Type: "ss"},
		{Shell: "N-jp1", Name: "🇯🇵 JP-1", Sub: "s1", Type: "ss"},
	}
	profs := map[string]map[string]any{
		"N-us1": {"alive": true, "latencyMs": 180, "okStreak": 5, "countryCode": "US", "hosting": false},
		"N-us2": {"alive": false, "latencyMs": nil, "okStreak": 0, "countryCode": "US"},
		"N-jp1": {"alive": true, "latencyMs": 60, "okStreak": 3, "countryCode": "JP", "hosting": false},
	}
	pol := map[string]any{
		"strategy": "stable", "region": "auto",
	}
	plan := BuildPlan(nodes, profs, pol, "", "")
	if plan.Excluded["N-us2"] != "down" {
		t.Errorf("expected N-us2 excluded as down, got %q", plan.Excluded["N-us2"])
	}
	// JP 与 US 各 1 个健康节点，JP 延迟更低应排第一
	if plan.Selected != "JP" {
		t.Errorf("Selected = %q, want JP (order=%v)", plan.Selected, plan.Order)
	}

	// 手动模式允许选中任意节点（含离线的 N-us2）
	pol["selectMode"] = "manual"
	pol["manualNode"] = "N-us2"
	plan2 := BuildPlan(nodes, profs, pol, "", "")
	if !plan2.Manual || plan2.Selected != "N-us2" {
		t.Errorf("manual mode failed: manual=%v selected=%q", plan2.Manual, plan2.Selected)
	}
}

func TestSmartSortAndFilters(t *testing.T) {
	nodes := []Node{
		{Shell: "N-flaky", Name: "🇺🇸 US-Flaky 1x", Sub: "s1", Type: "ss"},
		{Shell: "N-stable", Name: "🇺🇸 US-Stable 1x", Sub: "s1", Type: "ss"},
		{Shell: "N-highmult", Name: "🇺🇸 US-Expensive 5x", Sub: "s1", Type: "ss"},
		{Shell: "N-pseudo", Name: "剩余流量：120 GB", Sub: "s1", Type: "ss"},
	}
	profs := map[string]map[string]any{
		// N-flaky 瞬时延迟低，但近 1h 因超时均值飙升到 3500ms
		"N-flaky":    {"alive": true, "latencyMs": 90, "avg1h": 3500, "okStreak": 5, "countryCode": "US", "riskScore": 90},
		"N-stable":   {"alive": true, "latencyMs": 150, "avg1h": 155, "okStreak": 5, "countryCode": "US", "riskScore": 95},
		"N-highmult": {"alive": true, "latencyMs": 80, "avg1h": 80, "okStreak": 5, "countryCode": "US", "riskScore": 95},
		"N-pseudo":   {"alive": true, "latencyMs": 50, "avg1h": 50, "okStreak": 5, "countryCode": "US"},
	}
	pol := map[string]any{
		"strategy":          "stable",
		"region":            "US",
		"smartSort":         true,
		"purityWeight":      30,
		"filterPseudoNodes": true,
		"maxMultiplier":     2.0,
	}
	plan := BuildPlan(nodes, profs, pol, "", "")
	if plan.Excluded["N-pseudo"] != "pseudo" {
		t.Errorf("expected N-pseudo excluded as pseudo, got %q", plan.Excluded["N-pseudo"])
	}
	if plan.Excluded["N-highmult"] != "multiplier" {
		t.Errorf("expected N-highmult excluded as multiplier, got %q", plan.Excluded["N-highmult"])
	}
	us := plan.Regions["US"]
	if len(us) != 2 || us[0] != "N-stable" || us[1] != "N-flaky" {
		t.Errorf("expected N-stable before N-flaky via avg1h smart sort, got %v", us)
	}
}
