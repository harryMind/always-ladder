// Package policy 策略引擎：硬过滤 → 排序 → 地区分组 → plan。
package policy

import (
	"sort"
	"strings"

	"ladder/internal/regions"
	"ladder/internal/util"
)

// Node 表示从 provider 发现的一个节点。
type Node struct {
	Shell string `json:"shell"`
	Name  string `json:"name"`
	Sub   string `json:"sub"`
	Type  string `json:"type"`
}

// PlanNode 是 Plan.Nodes 里的值结构。
type PlanNode struct {
	Name string `json:"name"`
	Sub  string `json:"sub"`
	Type string `json:"type"`
}

// RegionStat 是单个地区的统计信息。
type RegionStat struct {
	Total         int  `json:"total"`
	Eligible      int  `json:"eligible"`
	Healthy       int  `json:"healthy"`
	MedianLatency *int `json:"medianLatency"`
}

// Plan 是策略引擎输出的路由计划。
type Plan struct {
	Nodes    map[string]PlanNode    `json:"nodes"`
	Regions  map[string][]string    `json:"regions"`
	Order    []string               `json:"order"`
	Selected string                 `json:"selected"`
	Manual   bool                   `json:"manual"`
	Excluded map[string]string      `json:"excluded"`
	Stats    map[string]*RegionStat `json:"stats"`
	Legacy   bool                   `json:"legacy"`
}

// RegionOf 地区以实测出口为准，没有画像时回退到节点名。
func RegionOf(node Node, prof map[string]any) (string, string) {
	if prof != nil {
		if cc := strings.ToUpper(strings.TrimSpace(util.Str(prof, "countryCode"))); cc != "" {
			return cc, "exit"
		}
	}
	iso, _ := regions.Classify(node.Name)
	return strings.ToUpper(iso), "name"
}

// HardFilter 返回 (ok, reason)。没有画像 = 未探测，放行但排后。
func HardFilter(prof, pol map[string]any) (bool, string) {
	if prof == nil {
		return true, "unknown"
	}
	if alive, ok := util.Bool(prof, "alive"); ok && !alive {
		return false, "down"
	}
	if util.BoolOr(pol, "requireGoogle", false) && util.Str(prof, "google") == "blocked" {
		return false, "google"
	}
	if util.BoolOr(pol, "requireCodex", false) && util.Str(prof, "codex") == "blocked" {
		return false, "codex"
	}
	if util.BoolOr(pol, "requireClaude", false) && util.Str(prof, "claude") == "blocked" {
		return false, "claude"
	}
	if !util.BoolOr(pol, "allowHosting", false) {
		if h, ok := util.Bool(prof, "hosting"); ok && h {
			return false, "hosting"
		}
	}
	if !util.BoolOr(pol, "allowProxyFlag", true) {
		if p, ok := util.Bool(prof, "proxy"); ok && p {
			return false, "proxyflag"
		}
	}
	if util.BoolOr(pol, "extHard", false) {
		repProxy, _ := util.Bool(prof, "repProxy")
		repType := util.Str(prof, "repType")
		repRisk, _ := util.Int(prof, "repRisk")
		if repProxy || repType == "VPN" || repType == "TOR" || repRisk > 66 {
			return false, "extrep"
		}
	}
	return true, "ok"
}

type sortTuple struct {
	tier  int
	bad   int
	k1    int
	k2    int
	k3    int
}

func makeSortTuple(prof map[string]any, strategy string) sortTuple {
	const inf = 1_000_000_000
	if prof == nil {
		return sortTuple{tier: 2, bad: 0, k1: 0, k2: 0, k3: inf}
	}
	okStreak := util.IntOr(prof, "okStreak", 0)
	lat := util.IntOr(prof, "latencyMs", 0)
	if lat <= 0 {
		lat = inf
	}
	fails := util.IntOr(prof, "failCount", 0)
	tier := 1
	if okStreak > 0 {
		tier = 0
	}
	repProxy, _ := util.Bool(prof, "repProxy")
	repRisk := util.IntOr(prof, "repRisk", 0)
	bad := 0
	if repProxy || repRisk > 66 {
		bad = 1
	}
	if strategy == "fast" {
		return sortTuple{tier: tier, bad: bad, k1: lat, k2: fails, k3: -okStreak}
	}
	return sortTuple{tier: tier, bad: bad, k1: -okStreak, k2: fails, k3: lat}
}

func lessTuple(a, b sortTuple) bool {
	if a.tier != b.tier {
		return a.tier < b.tier
	}
	if a.bad != b.bad {
		return a.bad < b.bad
	}
	if a.k1 != b.k1 {
		return a.k1 < b.k1
	}
	if a.k2 != b.k2 {
		return a.k2 < b.k2
	}
	return a.k3 < b.k3
}

// BuildPlan 根据节点、画像与策略构建路由计划。
func BuildPlan(nodes []Node, profiles map[string]map[string]any, pol map[string]any, strategy, region string) *Plan {
	if strategy == "" {
		strategy = util.StrOr(pol, "strategy", "stable")
	}
	wantRegion := strings.ToUpper(strings.TrimSpace(region))
	if wantRegion == "" {
		wantRegion = strings.ToUpper(util.StrOr(pol, "region", "auto"))
	}

	type entry struct {
		shell string
		prof  map[string]any
		ok    bool
	}
	byRegion := map[string][]entry{}
	excluded := map[string]string{}
	planNodes := map[string]PlanNode{}

	for _, n := range nodes {
		prof := profiles[n.Shell]
		iso, _ := RegionOf(n, prof)
		ok, reason := HardFilter(prof, pol)
		planNodes[n.Shell] = PlanNode{Name: n.Name, Sub: n.Sub, Type: n.Type}
		if !ok {
			excluded[n.Shell] = reason
		}
		if iso != "" {
			byRegion[iso] = append(byRegion[iso], entry{shell: n.Shell, prof: prof, ok: ok})
		}
	}

	regionsOut := map[string][]string{}
	stats := map[string]*RegionStat{}
	for iso, entries := range byRegion {
		var good []entry
		for _, e := range entries {
			if e.ok {
				good = append(good, e)
			}
		}
		sort.SliceStable(good, func(i, j int) bool {
			return lessTuple(makeSortTuple(good[i].prof, strategy), makeSortTuple(good[j].prof, strategy))
		})
		shells := make([]string, 0, len(good))
		var lats []int
		healthy := 0
		for _, e := range good {
			shells = append(shells, e.shell)
			if e.prof != nil && util.BoolOr(e.prof, "alive", false) {
				healthy++
				if ms := util.IntOr(e.prof, "latencyMs", 0); ms > 0 {
					lats = append(lats, ms)
				}
			}
		}
		regionsOut[iso] = shells
		var med *int
		if len(lats) > 0 {
			sort.Ints(lats)
			m := lats[len(lats)/2]
			if len(lats)%2 == 0 {
				m = (lats[len(lats)/2-1] + lats[len(lats)/2]) / 2
			}
			med = &m
		}
		stats[iso] = &RegionStat{
			Total:         len(entries),
			Eligible:      len(good),
			Healthy:       healthy,
			MedianLatency: med,
		}
	}

	var order []string
	for iso, list := range regionsOut {
		if len(list) > 0 {
			order = append(order, iso)
		}
	}
	const inf = 1_000_000_000
	sort.Slice(order, func(i, j int) bool {
		a, b := stats[order[i]], stats[order[j]]
		if a.Healthy != b.Healthy {
			return a.Healthy > b.Healthy
		}
		la, lb := inf, inf
		if a.MedianLatency != nil {
			la = *a.MedianLatency
		}
		if b.MedianLatency != nil {
			lb = *b.MedianLatency
		}
		if la != lb {
			return la < lb
		}
		return order[i] < order[j]
	})

	selected := ""
	if wantRegion != "AUTO" && len(regionsOut[wantRegion]) > 0 {
		selected = wantRegion
	} else if len(order) > 0 {
		selected = order[0]
	}

	manual := false
	if util.Str(pol, "selectMode") == "manual" {
		if ms := util.Str(pol, "manualNode"); ms != "" {
			if _, exists := planNodes[ms]; exists {
				manual = true
				selected = ms
			}
		}
	}
	return &Plan{
		Nodes:    planNodes,
		Regions:  regionsOut,
		Order:    order,
		Selected: selected,
		Manual:   manual,
		Excluded: excluded,
		Stats:    stats,
		Legacy:   true,
	}
}
