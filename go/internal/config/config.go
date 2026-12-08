// Package config 读写 data/settings.json：默认值深合并、原子写、并发保护。
//
// 设置用 map[string]any 保存而不是结构体，原因和 util 包一致：
// 用户可能在新版本里留下旧字段，或手工加了字段，强类型会静默丢数据。
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"ladder/internal/util"
)

// defaults 用 JSON 常量表达。
const defaults = `{
  "kernel": {
    "secret": null,
    "mixedPort": 7899,
    "probePort": 7898,
    "controller": "127.0.0.1:9791",
    "webPort": 18080,
    "sysProxy": true,
    "allowLan": false,
    "tun": false,
    "tunStack": "mixed",
    "mode": "rule",
    "arm": "rule",
    "logLevel": "info",
    "dns": {
      "enhancedMode": "fake-ip",
      "leakProtect": true,
      "cnNameserver": ["https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"],
      "proxyNameserver": ["https://dns.cloudflare.com/dns-query", "https://dns.google/dns-query"]
    }
  },
  "policy": {
    "strategy": "stable",
    "region": "auto",
    "probeIntervalSec": 300,
    "guardIntervalSec": 30,
    "healthCheckIntervalSec": 60,
    "geoCheckMinutes": 10,
    "autoFailover": true,
    "selectMode": "auto",
    "manualNode": "",
    "smartSort": true,
    "purityWeight": 30,
    "filterPseudoNodes": true,
    "excludeRegex": "",
    "maxMultiplier": 0,
    "favorites": []
  },
  "scenarios": {
    "ai":        { "enabled": false, "mode": "region", "region": "US", "node": "" },
    "streaming": { "enabled": false, "mode": "region", "region": "SG", "node": "" },
    "dev":       { "enabled": false, "mode": "region", "region": "JP", "node": "" }
  },
  "subscriptions": [],
  "subAuto": { "enabled": false, "intervalSec": 43200, "lastAt": 0, "lastError": "" },
  "rules": {
    "custom": [],
    "presets": { "adBlock": false, "cnDirect": true, "lanDirect": true, "aiProxy": true },
    "providers": []
  },
  "ui": {
    "autoOpen": true,
    "closeToTray": true,
    "autoStart": false,
    "theme": "system",
    "hotkey": "Ctrl+Alt+P",
    "hotkeyEnabled": false
  },
  "update": {
    "owner": "harryMind",
    "repo": "always-ladder",
    "token": "",
    "autoCheck": true,
    "lastCheckAt": 0
  }
}`

// Settings 是并发安全的设置容器。
type Settings struct {
	mu   sync.Mutex
	Path string
	Data map[string]any
}

func (s *Settings) Kernel() map[string]any    { return util.Map(s.Data, "kernel") }
func (s *Settings) Policy() map[string]any    { return util.Map(s.Data, "policy") }
func (s *Settings) Scenarios() map[string]any { return util.Map(s.Data, "scenarios") }
func (s *Settings) UI() map[string]any        { return util.Map(s.Data, "ui") }
func (s *Settings) UpdateCfg() map[string]any { return util.Map(s.Data, "update") }
func (s *Settings) SubAuto() map[string]any   { return util.Map(s.Data, "subAuto") }
func (s *Settings) RulesCfg() map[string]any  { return util.Map(s.Data, "rules") }

// DNS 返回内核 DNS 配置段。
func (s *Settings) DNS() map[string]any {
	return util.Map(s.Kernel(), "dns")
}

// RulePresets 返回内置规则集开关。
func (s *Settings) RulePresets() map[string]any {
	return util.Map(s.RulesCfg(), "presets")
}

// RuleProviders 返回自定义 rule-providers 列表。
func (s *Settings) RuleProviders() []map[string]any {
	return util.Maps(s.RulesCfg(), "providers")
}

// Favorites 返回收藏节点的 shell 集合。
func (s *Settings) Favorites() []string {
	raw := util.List(s.Policy(), "favorites")
	out := make([]string, 0, len(raw))
	for _, it := range raw {
		if str, ok := it.(string); ok && str != "" {
			out = append(out, str)
		}
	}
	return out
}

// Subs 返回订阅列表（元素为 map）。
func (s *Settings) Subs() []map[string]any { return util.Maps(s.Data, "subscriptions") }

// CustomRules 返回自定义规则列表。
func (s *Settings) CustomRules() []map[string]any {
	r := util.Map(s.Data, "rules")
	return util.Maps(r, "custom")
}

// Load 读盘并与默认值合并；secret 为空时生成。
func Load(path string) *Settings {
	s := &Settings{Path: path}
	var def map[string]any
	_ = json.Unmarshal([]byte(defaults), &def)
	s.Data = def

	if raw, err := os.ReadFile(path); err == nil {
		var over map[string]any
		if json.Unmarshal(raw, &over) == nil {
			s.Data = merge(def, over)
		}
	}
	k := util.Map(s.Data, "kernel")
	if util.Str(k, "secret") == "" {
		k["secret"] = randHex(24)
		_ = s.Save()
	}
	return s
}

// merge 深合并：over 覆盖 base，map 逐层递归，其它类型直接替换。
func merge(base, over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if vm, ok := v.(map[string]any); ok {
			if bm, ok2 := out[k].(map[string]any); ok2 {
				out[k] = merge(bm, vm)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// Save 原子写回。
func (s *Settings) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Settings) saveLocked() error {
	b, err := json.MarshalIndent(s.Data, "", "  ")
	if err != nil {
		return err
	}
	return util.AtomicWrite(s.Path, b)
}

// Update 局部更新并落盘，语义与 settings.py 的 update() 一致。
func (s *Settings) Update(patch map[string]any) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Data = merge(s.Data, patch)
	_ = s.saveLocked()
	return s.Data
}

// Set 写单个路径（顶层分组 + 键），并落盘。
func (s *Settings) Set(group, key string, v any) {
	s.Update(map[string]any{group: map[string]any{key: v}})
}

// KernelInt / KernelStr / KernelBool 是常用 kernel 字段的取值助手。
func (s *Settings) KernelInt(key string, def int) int {
	return util.IntOr(s.Kernel(), key, def)
}

func (s *Settings) KernelStr(key, def string) string {
	return util.StrOr(s.Kernel(), key, def)
}

func (s *Settings) KernelBool(key string, def bool) bool {
	return util.BoolOr(s.Kernel(), key, def)
}

func (s *Settings) UIBool(key string, def bool) bool {
	return util.BoolOr(s.UI(), key, def)
}

// Dir 返回设置文件所在目录。
func (s *Settings) Dir() string { return filepath.Dir(s.Path) }

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "000000000000000000000000000000000000000000000000"
	}
	return hex.EncodeToString(b)
}
