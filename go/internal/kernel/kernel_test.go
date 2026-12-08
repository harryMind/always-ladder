package kernel

import (
	"path/filepath"
	"strings"
	"testing"

	"ladder/internal/config"
	"ladder/internal/policy"
)

func TestRenderYAMLOrderAndRules(t *testing.T) {
	dir := t.TempDir()
	s := config.Load(filepath.Join(dir, "data", "settings.json"))
	s.Data["rules"] = map[string]any{
		"custom": []any{
			map[string]any{"id": "1", "rule": "DOMAIN-SUFFIX,example.com,DIRECT", "enabled": true},
		},
	}
	k := New(dir, s)
	plan := &policy.Plan{
		Nodes: map[string]policy.PlanNode{
			"N-11111111": {Name: "🇺🇸 US-01", Sub: "sub1", Type: "ss"},
		},
		Regions: map[string][]string{"US": {"N-11111111"}},
		Order:   []string{"US"},
	}
	out := k.Render(plan)
	idxCustom := strings.Index(out, "DOMAIN-SUFFIX,example.com,DIRECT")
	idxMatch := strings.Index(out, "MATCH,PROXY")
	if idxCustom < 0 || idxMatch < 0 || idxCustom >= idxMatch {
		t.Fatalf("custom rule must appear before MATCH,PROXY:\n%s", out)
	}
	if !strings.Contains(out, "PROCESS-NAME,mihomo,DIRECT") {
		t.Fatalf("expected macOS/Linux mihomo loop-prevention rule in YAML")
	}
	if !strings.Contains(out, "REGION-US") {
		t.Fatalf("expected REGION-US group in YAML")
	}
}
