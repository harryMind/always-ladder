// Package policy 策略引擎：硬过滤 → 排序 → 地区分组 → plan。
package policy

import (
	"regexp"
	"sort"
	"strings"

	"ladder/internal/regions"
	"ladder/internal/util"
)

var pseudoNodeRe = regexp.MustCompile(`(?i)(剩余流量|套餐到期|距离下次重置|过期时间|到期时间|流量重置|官网|最新网址|最新地址|失联|防失联|群组|频道|客服|公告|通知|余额|购买|续费|订阅更新|故障|维护|traffic|expire|reset|website|official|support|notice|channel)`)

// IsPseudoNode 判断节点名是否为机场信息伪节点（如“剩余流量：xxx”、“套餐到期：xxx”）。
func IsPseudoNode(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return true
	}
	return pseudoNodeRe.MatchString(s)
}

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

// HardFilter 返回 (ok, reason)。仅过滤离线节点；未探测节点放行但排后。
func HardFilter(prof, pol map[string]any) (bool, string) {
	if prof == nil {
		return true, "unknown"
	}
	if alive, ok := util.Bool(prof, "alive"); ok && !alive {
		return false, "down"
	}
	return true, "ok"
}

// NodeFilter 综合检查伪节点、自定义排除正则、倍率上限与在线状态。
func NodeFilter(node Node, prof, pol map[string]any, exRe *regexp.Regexp) (bool, string) {
	if util.BoolOr(pol, "filterPseudoNodes", true) && IsPseudoNode(node.Name) {
		return false, "pseudo"
	}
	if exRe != nil && exRe.MatchString(node.Name) {
		return false, "regex"
	}
	if maxM, ok := util.Float(pol, "maxMultiplier"); ok && maxM > 0 {
		if mv, has := regions.Multiplier(node.Name); has && mv > maxM {
			return false, "multiplier"
		}
	}
	return HardFilter(prof, pol)
}

type sortTuple struct {
	tier int
	bad  int
	k1   int
	k2   int
	k3   int
}

func makeSortTuple(prof, pol map[string]any, strategy string) sortTuple {
	const inf = 1_000_000_000
	if prof == nil {
		return sortTuple{tier: 2, bad: 0, k1: inf, k2: 0, k3: inf}
	}
	okStreak := util.IntOr(prof, "okStreak", 0)
	lat := util.IntOr(prof, "latencyMs", 0)
	if lat <= 0 {
		lat = inf
	}
	avg1h := util.IntOr(prof, "avg1h", 0)
	fails := util.IntOr(prof, "failCount", 0)
	tier := 1
	if okStreak > 0 {
		tier = 0
	}
	bad := 0
	if h, ok := util.Bool(prof, "hosting"); ok && h {
		bad = 1
	}

	// P2 智能选节点：用近 1h 均值（超时按 10000ms 计入）+ 纯净度加权驱动综合排序
	if util.BoolOr(pol, "smartSort", true) {
		effLat := lat
		if avg1h > 0 {
			effLat = avg1h
		}
		weight := util.IntOr(pol, "purityWeight", 30)
		if weight < 0 {
			weight = 0
		}
		if weight > 100 {
			weight = 100
		}
		penalty := 0
		if sc, ok := util.Int(prof, "riskScore"); ok && sc >= 0 && sc <= 100 {
			penalty = ((100 - sc) * weight * 4) / 100
		} else if bad == 1 {
			penalty = (60 * weight * 4) / 100
		}
		score := effLat
		if score < inf {
			score += penalty
		}
		if strategy == "fast" {
			return sortTuple{tier: tier, bad: 0, k1: score, k2: fails, k3: -okStreak}
		}
		// stable 模式同样让近 1h 稳定性得分（含 10000ms 超时惩罚）与纯净度主导排序
		return sortTuple{tier: tier, bad: 0, k1: score, k2: fails, k3: -okStreak}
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

	var exRe *regexp.Regexp
	if pat := strings.TrimSpace(util.Str(pol, "excludeRegex")); pat != "" {
		if r, err := regexp.Compile(pat); err == nil {
			exRe = r
		}
	}

	for _, n := range nodes {
		prof := profiles[n.Shell]
		iso, _ := RegionOf(n, prof)
		ok, reason := NodeFilter(n, prof, pol, exRe)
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
			return lessTuple(makeSortTuple(good[i].prof, pol, strategy), makeSortTuple(good[j].prof, pol, strategy))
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
	}
}
