// Package guard 守护：内核存活、透明连通性、熔断、自动换地区、legacy 端口接管。
package guard

import (
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"time"

	"ladder/internal/config"
	"ladder/internal/kernel"
	"ladder/internal/policy"
	"ladder/internal/probe"
	"ladder/internal/util"
)

const (
	CNCheckURL  = "https://www.baidu.com"
	IPAPIDirect = "http://ip-api.com/json/?fields=status,countryCode,query,isp"
)

// Host 定义 Guard 需要调用的 App 能力，避免循环依赖。
type Host interface {
	Kernel() *kernel.Kernel
	Settings() *config.Settings
	Plan() *policy.Plan
	DataDir() string
	Event(msg string)
	StartKernelAndPlan(reason string) error
	Replan(reason string) error
	RequestProbe(scope string)
	SetPolicy(patch map[string]any)
}

// Guard 定期巡检内核与网络连通性。
type Guard struct {
	host Host

	mu                     sync.RWMutex
	Last                   map[string]any
	consecutiveForeignFail int
	trippedAt              int64
	tripCount              int
	tripWindowStart        int64
	Locked                 bool
	lastGeoCheck           int64
	lastExit               string
	lastNodeRegion         string
	lastNodeShell          string
	tunFail                int

	stopCh  chan struct{}
	started bool
}

func New(h Host) *Guard {
	return &Guard{
		host: h,
		Last: map[string]any{"at": nil, "ok": nil, "msg": "尚未巡检", "foreign": nil, "cn": nil},
	}
}

func (g *Guard) Start() {
	g.mu.Lock()
	if g.started {
		g.mu.Unlock()
		return
	}
	g.started = true
	g.stopCh = make(chan struct{})
	stopCh := g.stopCh
	g.mu.Unlock()

	go g.loop(stopCh)
}

func (g *Guard) Stop() {
	g.mu.Lock()
	if !g.started {
		g.mu.Unlock()
		return
	}
	g.started = false
	close(g.stopCh)
	g.mu.Unlock()
}

func (g *Guard) Unlock() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.Locked = false
	g.trippedAt = 0
	g.tripCount = 0
	g.tunFail = 0
	g.consecutiveForeignFail = 0
}

func (g *Guard) Status() map[string]any {
	g.mu.RLock()
	defer g.mu.RUnlock()
	cp := map[string]any{}
	for k, v := range g.Last {
		cp[k] = v
	}
	var tripped any
	if g.trippedAt > 0 {
		tripped = g.trippedAt
	}
	return map[string]any{
		"last":    cp,
		"tripped": tripped,
		"locked":  g.Locked,
	}
}

func (g *Guard) loop(stopCh chan struct{}) {
	select {
	case <-stopCh:
		return
	case <-time.After(12 * time.Second):
	}
	for {
		interval := time.Duration(util.IntOr(g.host.Settings().Policy(), "guardIntervalSec", 30)) * time.Second
		if interval < 10*time.Second {
			interval = 10 * time.Second
		}
		g.Check()
		g.writeStatus()
		select {
		case <-stopCh:
			return
		case <-time.After(interval):
		}
	}
}

func (g *Guard) setLast(m map[string]any) {
	g.mu.Lock()
	g.Last = m
	g.mu.Unlock()
}

func (g *Guard) Check() {
	k := g.host.Kernel()
	s := g.host.Settings()
	now := time.Now().Unix()

	g.mu.Lock()
	locked := g.Locked
	trippedAt := g.trippedAt
	g.mu.Unlock()

	// 1. 熔断锁定
	if locked {
		g.setLast(map[string]any{"at": now, "ok": false, "msg": "熔断锁定：请在界面点击「重启内核」", "foreign": nil, "cn": nil})
		return
	}

	// 2. 熔断冷却
	if trippedAt > 0 && now-trippedAt < 90 {
		g.setLast(map[string]any{"at": now, "ok": false, "msg": fmt.Sprintf("熔断中，%ds 后重试", 90-(now-trippedAt)), "foreign": false, "cn": false})
		return
	}
	if trippedAt > 0 && now-trippedAt >= 90 {
		log.Printf("WARNING ladder.guard: 熔断冷却结束，重新拉起内核")
		g.mu.Lock()
		g.trippedAt = 0
		g.mu.Unlock()
		if err := g.host.StartKernelAndPlan("熔断恢复"); err != nil {
			g.trip(fmt.Sprintf("恢复失败 %v", err))
			return
		}
	}

	// 3. 进程与 API
	if !k.Alive() {
		log.Printf("WARNING ladder.guard: 内核进程不存在，重启")
		if err := g.host.StartKernelAndPlan("守护重启"); err != nil {
			g.setLast(map[string]any{"at": now, "ok": false, "msg": fmt.Sprintf("内核重启失败 %v", err), "foreign": nil, "cn": nil})
		} else {
			g.setLast(map[string]any{"at": now, "ok": true, "msg": "内核已重启", "foreign": nil, "cn": nil})
		}
		return
	}
	if !k.APIReady(2 * time.Second) {
		log.Printf("WARNING ladder.guard: 内核 API 无响应，重启")
		_ = k.Restart("API 无响应")
		_ = g.host.Replan("API 恢复")
		return
	}

	// 3b. TUN 一致性
	if s.KernelBool("tun", false) && s.KernelStr("mode", "rule") != "direct" {
		ts := k.TunState()
		if len(ts) > 0 && !util.BoolOr(ts, "tun", false) {
			g.mu.Lock()
			g.tunFail++
			fails := g.tunFail
			if fails >= 3 {
				g.tunFail = 0
			}
			g.mu.Unlock()
			if fails >= 3 {
				g.host.Event("TUN 连续 3 次巡检未开启，重启内核")
				_ = k.Restart("TUN 未开启")
				_ = g.host.Replan("TUN 恢复")
				return
			}
		} else {
			g.mu.Lock()
			g.tunFail = 0
			g.mu.Unlock()
		}
	}

	// 4. 连通性
	port := s.KernelInt("mixedPort", 7899)
	if s.KernelBool("tun", false) {
		port = 0
	}
	mode := util.Str(k.TunState(), "mode")
	if mode == "" {
		mode = s.KernelStr("mode", "rule")
	}

	if mode == "direct" {
		stC, _, _ := probe.Fetch(CNCheckURL, port, "GET", 6*time.Second, nil, nil)
		if stC != 200 {
			g.trip("代理关闭状态下国内直连也不通，判定 TUN 路由异常")
			return
		}
		g.mu.Lock()
		g.consecutiveForeignFail = 0
		g.mu.Unlock()
		g.legacyCheck()
		g.setLast(map[string]any{"at": now, "ok": true, "msg": "代理已关闭（直连模式），国内直连正常", "foreign": nil, "cn": true, "node": nil, "region": nil})
		return
	}

	stF, _, msF := probe.Fetch(kernel.HealthURL, port, "GET", 8*time.Second, nil, nil)
	foreignOK := stF == 204
	stC, _, _ := probe.Fetch(CNCheckURL, port, "GET", 6*time.Second, nil, nil)
	cnOK := stC == 200

	if !foreignOK && !cnOK {
		g.trip("国内直连与代理均失败，判定 TUN 路由异常")
		return
	}

	msg := "正常"
	if !foreignOK {
		msg = "代理不可用，国内直连正常"
		g.mu.Lock()
		g.consecutiveForeignFail++
		fails := g.consecutiveForeignFail
		g.mu.Unlock()
		g.host.Event(fmt.Sprintf("代理探测失败 ×%d", fails))
		g.host.RequestProbe("region")
		if fails >= 3 && util.BoolOr(s.Policy(), "autoFailover", true) {
			g.autoSwitchRegion()
			g.mu.Lock()
			g.consecutiveForeignFail = 0
			g.mu.Unlock()
		}
	} else {
		g.mu.Lock()
		g.consecutiveForeignFail = 0
		g.mu.Unlock()
	}

	// 5. 节点切换观测
	ps := k.ProxyState()
	curRegion := util.Str(ps[kernel.ProxyGroup], "now")
	plan := g.host.Plan()
	curNode := ""
	if plan != nil {
		if _, isNode := plan.Nodes[curRegion]; isNode {
			curNode = curRegion
		} else if curRegion != "" {
			curNode = util.Str(ps[curRegion], "now")
		}
	}
	g.mu.Lock()
	prevNode := g.lastNodeShell
	changed := prevNode != "" && curNode != "" && (g.lastNodeRegion != curRegion || prevNode != curNode)
	g.lastNodeRegion = curRegion
	g.lastNodeShell = curNode
	g.mu.Unlock()
	if changed && plan != nil {
		prevName := prevNode
		if pn, ok := plan.Nodes[prevNode]; ok {
			prevName = pn.Name
		}
		curName := curNode
		if cn, ok := plan.Nodes[curNode]; ok {
			curName = cn.Name
		}
		g.host.Event(fmt.Sprintf("节点自动切换：%s → %s", prevName, curName))
	}

	// 6. 出口一致性
	geoMin := int64(util.IntOr(s.Policy(), "geoCheckMinutes", 10))
	g.mu.RLock()
	lastGeo := g.lastGeoCheck
	lastExit := g.lastExit
	g.mu.RUnlock()
	if foreignOK && now-lastGeo > geoMin*60 {
		g.mu.Lock()
		g.lastGeoCheck = now
		g.mu.Unlock()
		st, body, _ := probe.Fetch(IPAPIDirect, port, "GET", 8*time.Second, nil, nil)
		if st == 200 {
			var j map[string]any
			if json.Unmarshal([]byte(body), &j) == nil {
				ip := util.Str(j, "query")
				if lastExit != "" && ip != "" && lastExit != ip {
					g.host.Event(fmt.Sprintf("出口 IP 变化 %s → %s，触发重判", lastExit, ip))
					g.host.RequestProbe("region")
				}
				if ip != "" {
					g.mu.Lock()
					g.lastExit = ip
					g.mu.Unlock()
				}
			}
		}
	}

	// 7. legacy 端口接管
	g.legacyCheck()

	g.setLast(map[string]any{
		"at":        now,
		"ok":        foreignOK,
		"msg":       msg,
		"foreign":   foreignOK,
		"cn":        cnOK,
		"foreignMs": msF,
		"node":      curNode,
		"region":    curRegion,
	})
}

func (g *Guard) legacyCheck() {
	lp := g.host.Settings().KernelInt("legacyPort", 0)
	if lp > 0 && kernel.PortFree(lp) && !g.host.Kernel().LegacyBound {
		g.host.Event(fmt.Sprintf("端口 %d 已空出，接管为兼容入口", lp))
		_ = g.host.Replan("legacy 接管")
	}
}

func (g *Guard) trip(why string) {
	now := time.Now().Unix()
	g.mu.Lock()
	g.tripCount++
	if g.tripWindowStart == 0 || now-g.tripWindowStart > 600 {
		g.tripWindowStart = now
		g.tripCount = 1
	}
	cnt := g.tripCount
	g.trippedAt = now
	if cnt >= 3 {
		g.Locked = true
	}
	g.mu.Unlock()

	log.Printf("ERROR ladder.guard: 熔断：%s（第 %d 次）", why, cnt)
	g.host.Event("熔断：" + why)
	g.host.Kernel().Stop("熔断")
	if cnt >= 3 {
		g.host.Event("10 分钟内熔断 3 次，已锁定，需手动重启内核")
	}
	g.setLast(map[string]any{"at": now, "ok": false, "msg": "熔断：" + why, "foreign": false, "cn": false})
}

func (g *Guard) autoSwitchRegion() {
	s := g.host.Settings()
	if util.Str(s.Policy(), "selectMode") == "manual" {
		g.host.Event("手动选择模式：跳过自动换地区")
		return
	}
	plan := g.host.Plan()
	if plan == nil || len(plan.Order) < 2 {
		return
	}
	cur := plan.Selected
	idx := -1
	for i, iso := range plan.Order {
		if iso == cur {
			idx = i
			break
		}
	}
	nxt := plan.Order[(idx+1)%len(plan.Order)]
	g.host.Event(fmt.Sprintf("当前地区 %s 连续不可用，自动切换到 %s", cur, nxt))
	g.host.SetPolicy(map[string]any{"region": nxt})
}

func (g *Guard) writeStatus() {
	ps := map[string]map[string]any{}
	if g.host.Kernel().Alive() {
		ps = g.host.Kernel().ProxyState()
	}
	selected := ""
	if p := g.host.Plan(); p != nil {
		selected = p.Selected
	}
	g.mu.RLock()
	doc := map[string]any{
		"guard":    g.Last,
		"tripped":  g.trippedAt,
		"locked":   g.Locked,
		"proxy":    ps,
		"selected": selected,
		"at":       time.Now().Unix(),
	}
	g.mu.RUnlock()
	_ = util.WriteJSON(filepath.Join(g.host.DataDir(), "status.json"), doc, " ")
}
