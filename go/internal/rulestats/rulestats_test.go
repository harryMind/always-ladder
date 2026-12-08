package rulestats

import (
	"path/filepath"
	"testing"
)

func TestRuleStatsIngestAndCamelCase(t *testing.T) {
	dir := t.TempDir()
	rs := New(filepath.Join(dir, "rule_stats.json"))
	custom := []map[string]any{
		{"id": "r1", "rule": "DOMAIN-SUFFIX,example.com,PROXY", "enabled": true},
	}

	// 内核 /connections 返回驼峰 DomainSuffix
	conns1 := []map[string]any{
		{"id": "c1", "rule": "DomainSuffix", "rulePayload": "example.com", "host": "api.example.com", "upload": int64(100), "download": int64(500)},
		{"id": "c2", "rule": "GeoSite", "rulePayload": "cn", "host": "baidu.com", "upload": int64(50), "download": int64(50)},
	}
	rs.Ingest(conns1, custom)

	// 同一连接继续增长：只记增量
	conns2 := []map[string]any{
		{"id": "c1", "rule": "DomainSuffix", "rulePayload": "example.com", "host": "api.example.com", "upload": int64(150), "download": int64(900)},
	}
	rs.Ingest(conns2, custom)

	// 累计值回退（内核重启）：不记负数
	conns3 := []map[string]any{
		{"id": "c1", "rule": "DomainSuffix", "rulePayload": "example.com", "host": "api.example.com", "upload": int64(10), "download": int64(20)},
	}
	rs.Ingest(conns3, custom)

	v := rs.View(custom)
	list := v["rules"].([]map[string]any)
	if len(list) != 1 {
		t.Fatalf("expected 1 rule stat, got %d", len(list))
	}
	if list[0]["hits"].(int) != 1 {
		t.Errorf("hits = %v, want 1", list[0]["hits"])
	}
	if list[0]["up"].(int64) != 150 || list[0]["down"].(int64) != 900 {
		t.Errorf("up/down = %v/%v, want 150/900", list[0]["up"], list[0]["down"])
	}

	// Prune
	if n := rs.Prune(map[string]bool{}); n != 1 {
		t.Errorf("Prune = %d, want 1", n)
	}
}
