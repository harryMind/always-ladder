// Package rulestats 自定义规则的流量与访问统计。
package rulestats

import (
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"ladder/internal/rules"
	"ladder/internal/util"
)

const (
	Version   = 1
	MaxHosts  = 60
	SaveEvery = 10
	StaleSec  = 600
)

type hostStat struct {
	N    int   `json:"n"`
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
	At   int64 `json:"at"`
}

type ruleEntry struct {
	Hits    int                  `json:"hits"`
	Up      int64                `json:"up"`
	Down    int64                `json:"down"`
	Hosts   map[string]*hostStat `json:"hosts"`
	LastAt  int64                `json:"lastAt"`
	FirstAt int64                `json:"firstAt"`
}

type liveConn struct {
	rid  string
	up   int64
	down int64
	seen int64
}

type diskDoc struct {
	V     int                   `json:"v"`
	Rules map[string]*ruleEntry `json:"rules"`
}

// CanonType 把规则类型统一成"去掉分隔符的大写"形式（如 DomainSuffix / DOMAIN-SUFFIX → DOMAINSUFFIX）。
func CanonType(t string) string {
	var sb strings.Builder
	for _, r := range strings.ToUpper(t) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

type indexedRule struct {
	rid   string
	rtype string
	keys  map[string]bool
}

func matcherKeys(ruleText string) (string, map[string]bool, bool) {
	p, err := rules.Normalize(ruleText)
	if err != nil {
		return "", nil, false
	}
	keys := map[string]bool{}
	for _, m := range p.Matcher {
		m = strings.TrimSpace(m)
		if m == "" || strings.HasPrefix(m, "((") {
			continue
		}
		keys[strings.ToLower(m)] = true
	}
	return CanonType(p.Type), keys, true
}

// RuleStats 并发安全地累计自定义规则命中数、流量与访问目标。
type RuleStats struct {
	path  string
	mu    sync.Mutex
	dirty int
	rules map[string]*ruleEntry
	live  map[string]*liveConn
}

func New(path string) *RuleStats {
	rs := &RuleStats{
		path:  path,
		rules: map[string]*ruleEntry{},
		live:  map[string]*liveConn{},
	}
	var doc diskDoc
	if err := util.ReadJSON(path, &doc); err == nil && doc.V == Version && doc.Rules != nil {
		rs.rules = doc.Rules
	}
	return rs
}

func (rs *RuleStats) writeLocked() {
	_ = util.WriteJSON(rs.path, diskDoc{V: Version, Rules: rs.rules}, "")
}

func (rs *RuleStats) Save() {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.dirty = 0
	rs.writeLocked()
}

func (rs *RuleStats) entryLocked(rid string) *ruleEntry {
	ent, ok := rs.rules[rid]
	if !ok {
		ent = &ruleEntry{Hosts: map[string]*hostStat{}}
		rs.rules[rid] = ent
	}
	if ent.Hosts == nil {
		ent.Hosts = map[string]*hostStat{}
	}
	return ent
}

// Ingest 吃一轮 ExplainConnections 输出，按规则累计增量。
func (rs *RuleStats) Ingest(conns []map[string]any, customRules []map[string]any) {
	if len(customRules) == 0 {
		rs.mu.Lock()
		rs.live = map[string]*liveConn{}
		rs.mu.Unlock()
		return
	}
	index := make([]indexedRule, 0, len(customRules))
	for _, item := range customRules {
		rid := util.Str(item, "id")
		if rid == "" {
			continue
		}
		rtype, keys, ok := matcherKeys(util.Str(item, "rule"))
		if !ok {
			continue
		}
		index = append(index, indexedRule{rid: rid, rtype: rtype, keys: keys})
	}
	if len(index) == 0 {
		return
	}

	now := time.Now().Unix()
	alive := map[string]bool{}

	rs.mu.Lock()
	defer rs.mu.Unlock()

	for _, c := range conns {
		cid := util.Str(c, "id")
		if cid == "" {
			continue
		}
		cr := strings.TrimSpace(util.Str(c, "rule"))
		if cr == "" {
			continue
		}
		cp := strings.ToLower(strings.TrimSpace(util.Str(c, "rulePayload")))
		crCanon := CanonType(cr)

		hit := ""
		for _, ir := range index {
			if ir.rtype != crCanon {
				continue
			}
			if len(ir.keys) > 0 && cp != "" && ir.keys[cp] {
				hit = ir.rid
				break
			}
			if len(ir.keys) == 0 {
				hit = ir.rid
				break
			}
		}
		if hit == "" {
			continue
		}

		alive[cid] = true
		upF, _ := util.Float(c, "upload")
		dnF, _ := util.Float(c, "download")
		up, dn := int64(upF), int64(dnF)

		prev, hasPrev := rs.live[cid]
		var du, dd int64
		if hasPrev && prev.rid == hit {
			du = up - prev.up
			dd = dn - prev.down
			if du < 0 || dd < 0 {
				du, dd = 0, 0
			}
		} else {
			du, dd = up, dn
			ent := rs.entryLocked(hit)
			ent.Hits++
			if ent.FirstAt == 0 {
				ent.FirstAt = now
			}
		}
		ent := rs.entryLocked(hit)
		ent.Up += du
		ent.Down += dd
		ent.LastAt = now
		rs.live[cid] = &liveConn{rid: hit, up: up, down: dn, seen: now}

		host := strings.TrimSpace(util.Str(c, "host"))
		if host != "" && host != "—" {
			hs, ok := ent.Hosts[host]
			if !ok {
				hs = &hostStat{}
				ent.Hosts[host] = hs
			}
			if !hasPrev {
				hs.N++
			}
			hs.Up += du
			hs.Down += dd
			hs.At = now
		}
	}

	stale := now - StaleSec
	for cid, v := range rs.live {
		if !alive[cid] || v.seen < stale {
			delete(rs.live, cid)
		}
	}

	for _, ent := range rs.rules {
		if len(ent.Hosts) > MaxHosts {
			type kv struct {
				h string
				s *hostStat
			}
			list := make([]kv, 0, len(ent.Hosts))
			for h, s := range ent.Hosts {
				list = append(list, kv{h, s})
			}
			sort.Slice(list, func(i, j int) bool {
				return (list[i].s.Up + list[i].s.Down) > (list[j].s.Up + list[j].s.Down)
			})
			trimmed := make(map[string]*hostStat, MaxHosts)
			for _, it := range list[:MaxHosts] {
				trimmed[it.h] = it.s
			}
			ent.Hosts = trimmed
		}
	}

	rs.dirty++
	if rs.dirty >= SaveEvery {
		rs.dirty = 0
		rs.writeLocked()
	}
}

func (rs *RuleStats) Reset() {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.rules = map[string]*ruleEntry{}
	rs.live = map[string]*liveConn{}
	rs.dirty = 0
	rs.writeLocked()
}

// View 给 UI 的统计视图。
func (rs *RuleStats) View(customRules []map[string]any) map[string]any {
	now := time.Now().Unix()
	rs.mu.Lock()
	defer rs.mu.Unlock()

	liveByRid := map[string]int{}
	for _, v := range rs.live {
		liveByRid[v.rid]++
	}
	out := make([]map[string]any, 0, len(customRules))
	for _, item := range customRules {
		if item == nil {
			continue
		}
		rid := util.Str(item, "id")
		ent := rs.rules[rid]
		var hits int
		var up, down, firstAt, lastAt int64
		hosts := []map[string]any{}
		if ent != nil {
			hits = ent.Hits
			up = ent.Up
			down = ent.Down
			firstAt = ent.FirstAt
			lastAt = ent.LastAt
			for h, hs := range ent.Hosts {
				hosts = append(hosts, map[string]any{
					"host": h,
					"n":    hs.N,
					"up":   hs.Up,
					"down": hs.Down,
					"at":   hs.At,
				})
			}
			sort.Slice(hosts, func(i, j int) bool {
				ti := hosts[i]["up"].(int64) + hosts[i]["down"].(int64)
				tj := hosts[j]["up"].(int64) + hosts[j]["down"].(int64)
				return ti > tj
			})
			if len(hosts) > MaxHosts {
				hosts = hosts[:MaxHosts]
			}
		}
		out = append(out, map[string]any{
			"id":      rid,
			"rule":    item["rule"],
			"enabled": util.BoolOr(item, "enabled", true),
			"hits":    hits,
			"up":      up,
			"down":    down,
			"live":    liveByRid[rid],
			"firstAt": firstAt,
			"lastAt":  lastAt,
			"hosts":   hosts,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		ti := out[i]["up"].(int64) + out[i]["down"].(int64)
		tj := out[j]["up"].(int64) + out[j]["down"].(int64)
		return ti > tj
	})
	return map[string]any{"rules": out, "at": now}
}

func (rs *RuleStats) Prune(keepIDs map[string]bool) int {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	dead := 0
	for k := range rs.rules {
		if !keepIDs[k] {
			delete(rs.rules, k)
			dead++
		}
	}
	if dead > 0 {
		rs.dirty += SaveEvery
	}
	return dead
}
