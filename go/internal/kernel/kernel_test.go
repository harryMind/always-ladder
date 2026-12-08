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
	if strings.Contains(out, "legacy-in") || strings.Contains(out, "10090") || strings.Contains(out, "mihomo-windows-386") {
		t.Fatalf("unexpected legacy listener or third-party process rule in YAML:\n%s", out)
	}
	if !strings.Contains(out, "allow-lan: false") || !strings.Contains(out, `bind-address: "127.0.0.1"`) {
		t.Fatalf("expected default allow-lan false & 127.0.0.1:\n%s", out)
	}

	s.Update(map[string]any{"kernel": map[string]any{"allowLan": true}})
	outLan := k.Render(plan)
	if !strings.Contains(outLan, "allow-lan: true") || !strings.Contains(outLan, `bind-address: "*"`) {
		t.Fatalf("expected allow-lan true & wildcard bind-address:\n%s", outLan)
	}
}

func TestRenderScenariosPresetsAndDNS(t *testing.T) {
	dir := t.TempDir()
	s := config.Load(filepath.Join(dir, "data", "settings.json"))
	s.Update(map[string]any{
		"scenarios": map[string]any{
			"ai": map[string]any{"enabled": true, "mode": "region", "region": "US"},
		},
		"rules": map[string]any{
			"presets": map[string]any{"adBlock": true, "cnDirect": true, "lanDirect": true},
			"providers": []any{
				map[string]any{"id": "myads", "name": "MyAds", "url": "https://example.com/ads.yaml", "behavior": "domain", "target": "REJECT", "enabled": true},
			},
		},
		"kernel": map[string]any{
			"dns": map[string]any{
				"enhancedMode":    "redir-host",
				"leakProtect":     true,
				"proxyNameserver": []any{"https://dns.quad9.net/dns-query"},
			},
		},
	})
	k := New(dir, s)
	plan := &policy.Plan{
		Nodes:   map[string]policy.PlanNode{"N-1": {Name: "US-1", Sub: "s1", Type: "ss"}},
		Regions: map[string][]string{"US": {"N-1"}},
		Order:   []string{"US"},
	}
	out := k.Render(plan)
	for _, want := range []string{
		`name: "AI"`,
		`DOMAIN-SUFFIX,openai.com,AI`,
		`GEOSITE,category-ads-all,REJECT`,
		`rule-providers:`,
		`RULE-SET,rp_myads,REJECT`,
		`enhanced-mode: "redir-host"`,
		`respect-rules: true`,
		`https://dns.quad9.net/dns-query#PROXY`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in rendered YAML:\n%s", want, out)
		}
	}
}
