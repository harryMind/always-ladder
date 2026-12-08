// Package app 应用编排：目录、日志、内核 + 探测 + 守护 + 重计划、Web API 状态视图与用户操作。
package app

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"ladder/internal/capture"
	"ladder/internal/config"
	"ladder/internal/guard"
	"ladder/internal/kernel"
	"ladder/internal/platform"
	"ladder/internal/policy"
	"ladder/internal/probe"
	"ladder/internal/regions"
	"ladder/internal/rules"
	"ladder/internal/rulestats"
	"ladder/internal/speedtest"
	"ladder/internal/subcheck"
	"ladder/internal/subinfo"
	"ladder/internal/traffic"
	"ladder/internal/update"
	"ladder/internal/util"
)

type logEntry struct {
	At    float64 `json:"at"`
	Level string  `json:"level"`
	Mod   string  `json:"mod"`
	Msg   string  `json:"msg"`
}

type ringLogger struct {
	mu   sync.Mutex
	buf  []logEntry
	max  int
	file *os.File
}

func newRingLogger(logPath string, max int) *ringLogger {
	_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
	f, _ := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	return &ringLogger{max: max, file: f}
}

func (r *ringLogger) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	if line != "" {
		r.record("INFO", "ladder", line)
	}
	if r.file != nil {
		_, _ = r.file.Write(p)
	}
	return len(p), nil
}

func (r *ringLogger) record(level, mod, msg string) {
	r.mu.Lock()
	r.buf = append(r.buf, logEntry{
		At:    float64(time.Now().UnixNano()) / 1e9,
		Level: level,
		Mod:   mod,
		Msg:   msg,
	})
	if len(r.buf) > r.max {
		r.buf = r.buf[len(r.buf)-r.max:]
	}
	r.mu.Unlock()
}

func (r *ringLogger) tail(n int) []logEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n <= 0 || n > len(r.buf) {
		n = len(r.buf)
	}
	out := make([]logEntry, n)
	copy(out, r.buf[len(r.buf)-n:])
	return out
}

func (r *ringLogger) close() {
	if r.file != nil {
		_ = r.file.Close()
	}
}

type eventEntry struct {
	At  float64 `json:"at"`
	Msg string  `json:"msg"`
}

// App 是 ladder-tool 的核心编排器。
type App struct {
	Root    string
	dataDir string
	WebPort int

	settings  *config.Settings
	kernel    *kernel.Kernel
	probe     *probe.Probe
	guard     *guard.Guard
	capture   *capture.Capture
	updater   *update.Updater
	traffic   *traffic.Sampler
	rulestats *rulestats.RuleStats

	ring *ringLogger

	mu               sync.RWMutex
	plan             *policy.Plan
	nodes            []policy.Node
	nodesCachePath   string
	lastReplan       map[string]any
	lastBrowserAudit map[string]any
	events           []eventEntry
	startedAt        int64

	speedMu sync.Mutex
	speed   map[string]any

	replanCh chan struct{}
	stopCh   chan struct{}
	stopOnce sync.Once
}

func New(root string) *App {
	dataDir := filepath.Join(root, "data")
	_ = os.MkdirAll(filepath.Join(dataDir, "logs"), 0o755)
	logPath := filepath.Join(dataDir, "logs", "ladder.log")
	ring := newRingLogger(logPath, 400)
	log.SetOutput(io.MultiWriter(ring, os.Stderr))
	log.SetFlags(log.Ldate | log.Ltime)

	s := config.Load(filepath.Join(dataDir, "settings.json"))
	k := kernel.New(root, s)

	a := &App{
		Root:           root,
		dataDir:        dataDir,
		WebPort:        s.KernelInt("webPort", 18080),
		settings:       s,
		kernel:         k,
		plan:           &policy.Plan{Nodes: map[string]policy.PlanNode{}, Regions: map[string][]string{}, Excluded: map[string]string{}, Stats: map[string]*policy.RegionStat{}, Legacy: true},
		nodesCachePath: filepath.Join(dataDir, "nodes.json"),
		traffic:        traffic.NewSampler(k),
		rulestats:      rulestats.New(filepath.Join(dataDir, "rule_stats.json")),
		ring:           ring,
		startedAt:      time.Now().Unix(),
		speed: map[string]any{
			"running": false, "shell": nil, "queue": []string{},
			"done": 0, "total": 0, "error": "", "at": 0,
		},
		replanCh: make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
	}

	a.probe = probe.New(k, s, dataDir, func() { a.ScheduleReplan("探测结果变化") }, func() string {
		if p := a.Plan(); p != nil {
			return p.Selected
		}
		return ""
	})
	a.capture = capture.New(k, a.shellName, func() int { return s.KernelInt("probePort", 7898) }, probe.Fetch)
	a.updater = update.New(s, dataDir, a.updatePorts, a.exitForUpdate)
	a.guard = guard.New(a)

	a.loadNodesCache()
	if len(a.nodes) > 0 {
		log.Printf("INFO ladder.app: 载入缓存节点 %d 个", len(a.nodes))
	}
	return a
}

// ---------- Guard Host 接口 ----------
func (a *App) Kernel() *kernel.Kernel    { return a.kernel }
func (a *App) Settings() *config.Settings { return a.settings }
func (a *App) DataDir() string           { return a.dataDir }
func (a *App) Plan() *policy.Plan {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.plan
}
func (a *App) RequestProbe(scope string) { a.probe.Request(scope) }

func (a *App) Event(msg string) {
	log.Printf("INFO ladder.app: EVENT %s", msg)
	a.ring.record("INFO", "event", msg)
	a.mu.Lock()
	a.events = append(a.events, eventEntry{At: float64(time.Now().Unix()), Msg: msg})
	if len(a.events) > 200 {
		a.events = a.events[len(a.events)-200:]
	}
	a.mu.Unlock()
}

func (a *App) loadNodesCache() {
	var list []policy.Node
	if util.ReadJSON(a.nodesCachePath, &list) == nil && len(list) > 0 {
		a.nodes = list
	}
}

func (a *App) bootstrapPlan() *policy.Plan {
	a.mu.RLock()
	nodes := append([]policy.Node(nil), a.nodes...)
	a.mu.RUnlock()
	p := policy.BuildPlan(nodes, a.probe.SnapshotProfiles(), a.settings.Policy(), "", "")
	p.Legacy = true
	return p
}

// ---------- 启停 ----------
func (a *App) StartKernelAndPlan(reason string) error {
	a.kernel.Render(a.bootstrapPlan())
	if err := a.kernel.Start(); err != nil {
		return err
	}
	a.traffic.Reset()
	if reason == "" {
		reason = "启动"
	}
	return a.Replan(reason)
}

func (a *App) Start() error {
	if err := a.StartKernelAndPlan("启动"); err != nil {
		a.Event("内核启动失败：" + err.Error())
		log.Printf("ERROR ladder.app: 启动内核失败: %v", err)
	}
	go a.replanLoop()
	a.probe.Start()
	a.guard.Start()
	a.capture.Start()
	a.updater.StartAutoCheck(8 * time.Second)
	go a.subAutoLoop()
	return nil
}

func (a *App) Shutdown() {
	a.stopOnce.Do(func() {
		close(a.stopCh)
		a.probe.Stop()
		a.guard.Stop()
		a.capture.Stop()
		a.probe.Save()
		a.rulestats.Save()
		a.kernel.Stop("应用退出")
		a.ring.close()
	})
}

func (a *App) exitForUpdate() {
	a.Shutdown()
	os.Exit(0)
}

// ---------- 重计划 ----------
func (a *App) ScheduleReplan(_ string) {
	select {
	case a.replanCh <- struct{}{}:
	default:
	}
}

func (a *App) replanLoop() {
	for {
		select {
		case <-a.stopCh:
			return
		case <-a.replanCh:
			select {
			case <-a.stopCh:
				return
			case <-time.After(4 * time.Second):
			}
			_ = a.Replan("探测结果变化")
		}
	}
}

func (a *App) Replan(reason string) error {
	nodes, err := a.kernel.ListNodes()
	if err != nil {
		log.Printf("WARNING ladder.app: replan 节点发现失败: %v", err)
		a.mu.RLock()
		nodes = append([]policy.Node(nil), a.nodes...)
		a.mu.RUnlock()
	}
	a.mu.Lock()
	a.nodes = nodes
	a.mu.Unlock()
	_ = util.WriteJSON(a.nodesCachePath, nodes, " ")

	profs := a.probe.SnapshotProfiles()
	plan := policy.BuildPlan(nodes, profs, a.settings.Policy(), "", "")
	plan.Legacy = true
	a.mu.Lock()
	a.plan = plan
	a.mu.Unlock()

	if a.kernel.Alive() {
		if _, err := a.kernel.Reload(plan); err != nil {
			log.Printf("ERROR ladder.app: 重载失败，改为重启内核: %v", err)
			a.kernel.Render(plan)
			if rerr := a.kernel.Restart("重载失败"); rerr == nil {
				a.kernel.WaitProviders(20 * time.Second)
			}
		}
		if plan.Selected != "" {
			target := kernel.RegionGroup(plan.Selected)
			if plan.Manual {
				target = plan.Selected
			}
			a.kernel.ApplySelection(target)
		}
		if util.Str(a.settings.Policy(), "selectMode") == "manual" && !plan.Manual {
			log.Printf("WARNING ladder.app: 手动节点 %s 不存在，本轮回退自动选择", util.Str(a.settings.Policy(), "manualNode"))
		}
	}

	a.mu.Lock()
	a.lastReplan = map[string]any{
		"at":       float64(time.Now().Unix()),
		"reason":   reason,
		"nodes":    len(nodes),
		"selected": plan.Selected,
		"order":    plan.Order,
	}
	a.mu.Unlock()
	log.Printf("INFO ladder.app: replan[%s]: 节点 %d，地区顺序 %v，生效 %s", reason, len(nodes), plan.Order, plan.Selected)
	return nil
}

// ---------- 用户操作 ----------
func (a *App) SetMode(mode string) (map[string]any, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "rule"
	}
	if mode != "rule" && mode != "global" && mode != "direct" {
		return nil, fmt.Errorf("模式必须是 rule / global / direct")
	}
	a.settings.Update(map[string]any{"kernel": map[string]any{"mode": mode}})
	a.maybeElevate()

	rt := mode
	if a.kernel.Alive() {
		m, err := a.kernel.SetMode(mode)
		if err != nil {
			a.Event("切换模式失败：" + err.Error())
			return nil, fmt.Errorf("内核切换模式失败：%w", err)
		}
		rt = m
	}
	labels := map[string]string{"rule": "规则分流（开启）", "global": "全局代理", "direct": "直连（关闭代理）"}
	a.Event("代理模式切换为 " + labels[mode])
	if mode != "direct" {
		a.probe.Request("auto")
	}
	return map[string]any{"mode": mode, "runtime": rt}, nil
}

func (a *App) SetArm(arm string) (map[string]any, error) {
	arm = strings.ToLower(strings.TrimSpace(arm))
	if arm == "" {
		arm = "rule"
	}
	if arm != "rule" && arm != "global" && arm != "tun" {
		return nil, fmt.Errorf("模式必须是 rule / global / tun")
	}
	a.settings.Update(map[string]any{"kernel": map[string]any{"arm": arm}})
	if a.settings.KernelStr("mode", "rule") != "direct" {
		return a.SetProxy(true)
	}
	labels := map[string]string{"rule": "规则分流", "global": "全局代理", "tun": "TUN 透明"}
	a.Event("预选模式 " + labels[arm] + "（打开代理开关后生效）")
	return map[string]any{"arm": arm}, nil
}

func (a *App) SetProxy(on bool) (map[string]any, error) {
	prevTun := a.settings.KernelBool("tun", false)
	if !on {
		if prevTun {
			a.settings.Update(map[string]any{"kernel": map[string]any{"tun": false}})
		}
		r, err := a.SetMode("direct")
		if prevTun && a.kernel.Alive() {
			a.kernel.Stop("关闭代理")
			_ = a.StartKernelAndPlan("关闭代理")
		}
		return r, err
	}
	arm := a.settings.KernelStr("arm", "rule")
	wantTun := arm == "tun"
	if wantTun != prevTun {
		a.settings.Update(map[string]any{"kernel": map[string]any{"tun": wantTun}})
	}
	targetMode := arm
	if wantTun {
		targetMode = "rule"
	}
	r, err := a.SetMode(targetMode)
	nowTun := a.settings.KernelBool("tun", false)
	if nowTun != prevTun && a.kernel.Alive() {
		a.kernel.Stop("TUN 切换")
		_ = a.StartKernelAndPlan("TUN 切换")
	}
	return r, err
}

func (a *App) SetTun(enable bool) {
	a.settings.Update(map[string]any{"kernel": map[string]any{"tun": enable}})
	a.maybeElevate()
	txt := "关闭"
	if enable {
		txt = "开启"
	}
	a.Event("TUN " + txt + "，重启内核生效")
	a.kernel.Stop("TUN 切换")
	_ = a.StartKernelAndPlan("TUN 切换")
}

func (a *App) maybeElevate() {
	if !(a.settings.KernelBool("tun", false) && a.settings.KernelStr("mode", "rule") != "direct") {
		return
	}
	if platform.IsAdmin() {
		return
	}
	if platform.RelaunchElevated([]string{"--relaunch-wait"}) {
		a.Shutdown()
		os.Exit(0)
	}
	a.settings.Update(map[string]any{"kernel": map[string]any{"tun": false}})
	a.Event("TUN 需要管理员权限：提权被取消，已改为关闭 TUN")
}

func (a *App) SetPolicy(patch map[string]any) {
	a.settings.Update(map[string]any{"policy": patch})
	_ = a.Replan("策略变更")
}

func (a *App) SetRegion(region string) {
	region = strings.ToUpper(strings.TrimSpace(region))
	if region == "" {
		region = "AUTO"
	}
	if region != "AUTO" {
		found := false
		if p := a.Plan(); p != nil {
			for _, iso := range p.Order {
				if iso == region {
					found = true
					break
				}
			}
		}
		if !found {
			a.Event(fmt.Sprintf("地区 %s 当前没有合格节点", region))
		}
	}
	a.SetPolicy(map[string]any{"region": region})
	a.Event("地区设置为 " + region)
	if region != "AUTO" {
		a.probe.Request("region")
	}
}

func (a *App) SetSelection(mode, node string) (map[string]any, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "manual" {
		return nil, fmt.Errorf("selectMode 必须是 auto / manual")
	}
	patch := map[string]any{"selectMode": mode}
	if mode == "manual" {
		shell := node
		if shell == "" {
			shell = util.Str(a.settings.Policy(), "manualNode")
		}
		a.mu.RLock()
		foundName := ""
		for _, n := range a.nodes {
			if n.Shell == shell {
				foundName = n.Name
				break
			}
		}
		a.mu.RUnlock()
		if foundName == "" {
			return nil, fmt.Errorf("节点不存在：%s", shell)
		}
		patch["manualNode"] = shell
		a.Event("手动选用节点：" + foundName)
	} else {
		a.Event("恢复自动选择（固定地区+策略）")
	}
	a.settings.Update(map[string]any{"policy": patch})
	_ = a.Replan("选择模式变更")
	return a.settings.Policy(), nil
}

func (a *App) SetUI(patch map[string]any) map[string]any {
	a.settings.Update(map[string]any{"ui": patch})
	if v, ok := patch["autoStart"]; ok {
		en, _ := v.(bool)
		exe, _ := os.Executable()
		err := platform.SetAutoStart(en, exe)
		txt := "已关闭"
		if en {
			txt = "已开启"
		}
		if err != nil {
			a.Event("开机自启" + txt + "（写入失败：" + err.Error() + "）")
		} else {
			a.Event("开机自启" + txt)
		}
	}
	return a.settings.UI()
}

func (a *App) KernelAction(action string) {
	switch action {
	case "restart":
		a.guard.Unlock()
		a.kernel.Stop("手动")
		_ = a.StartKernelAndPlan("手动重启")
		a.Event("内核已手动重启")
	case "stop":
		a.kernel.Stop("手动停止")
		a.Event("内核已手动停止（TUN 随之关闭）")
	case "start":
		a.guard.Unlock()
		_ = a.StartKernelAndPlan("手动启动")
		a.Event("内核已手动启动")
	}
}

// ---------- 订阅 ----------
func (a *App) fetchPorts() []int {
	var ports []int
	if a.kernel.Alive() {
		ports = append(ports, a.settings.KernelInt("mixedPort", 7899))
	}
	lp := a.settings.KernelInt("legacyPort", 0)
	if lp > 0 && !kernel.PortFree(lp) {
		dup := false
		for _, p := range ports {
			if p == lp {
				dup = true
				break
			}
		}
		if !dup {
			ports = append(ports, lp)
		}
	}
	ports = append(ports, 0) // 直连兜底
	return ports
}

func (a *App) updatePorts() []int {
	ports := []int{0}
	for _, p := range a.fetchPorts() {
		if p > 0 {
			ports = append(ports, p)
		}
	}
	return ports
}

func randID8() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *App) AddSubscription(name, typ, value string) (map[string]any, error) {
	if typ != "file" {
		typ = "url"
	}
	value = strings.TrimSpace(value)
	if typ == "url" && !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
		return nil, fmt.Errorf("订阅链接必须以 http(s):// 开头")
	}
	if typ == "file" {
		if _, err := os.Stat(value); err != nil {
			return nil, fmt.Errorf("本地文件不存在")
		}
	}
	if strings.TrimSpace(name) == "" {
		parts := strings.Split(value, "/")
		last := parts[len(parts)-1]
		if len(last) > 24 {
			last = last[:24]
		}
		if last == "" {
			last = "订阅"
		}
		name = last
	}
	sid := randID8()
	sub := map[string]any{
		"id":      sid,
		"name":    name,
		"type":    typ,
		"enabled": true,
		"addedAt": float64(time.Now().Unix()),
	}
	if typ == "file" {
		abs, _ := filepath.Abs(value)
		sub["path"] = abs
	} else {
		sub["url"] = value
		pre := subcheck.Check(value, a.fetchPorts(), 20*time.Second)
		if !util.BoolOr(pre, "ok", false) {
			a.Event(fmt.Sprintf("订阅预检失败「%s」经 %s：%s", name, util.Str(pre, "via"), util.Str(pre, "message")))
			return nil, fmt.Errorf("机场服务端拒绝（经 %s）：%s", util.Str(pre, "via"), util.Str(pre, "message"))
		}
		a.Event(fmt.Sprintf("订阅预检通过「%s」经 %s：%s", name, util.Str(pre, "via"), util.Str(pre, "message")))
		sub["info"] = subinfo.FetchInfo(value, a.fetchPorts(), 20*time.Second)
	}

	subs := util.List(a.settings.Data, "subscriptions")
	subs = append(subs, sub)
	a.settings.Data["subscriptions"] = subs
	_ = a.settings.Save()
	a.Event(fmt.Sprintf("已添加订阅「%s」", name))

	if !a.kernel.Alive() {
		a.kernel.Render(a.bootstrapPlan())
		if err := a.kernel.Start(); err != nil {
			a.Event("添加订阅后内核启动失败：" + err.Error())
			return nil, fmt.Errorf("订阅已保存，但内核启动失败：%w", err)
		}
	} else {
		bp := a.bootstrapPlan()
		a.kernel.Render(bp)
		_, _ = a.kernel.Reload(bp)
	}
	a.kernel.WaitProviders(30 * time.Second)
	_ = a.Replan("新增订阅")

	pinfo := a.kernel.ProviderInfo()[sid]
	count := util.IntOr(pinfo, "count", 0)
	if count > 0 {
		a.probe.Request("all")
	}
	msg := ""
	if count == 0 {
		msg = "内核未从该订阅解析出任何节点，请检查链接格式或文件内容"
		a.Event(fmt.Sprintf("订阅「%s」解析结果为空", name))
	}
	return map[string]any{"sub": sub, "nodes": count, "message": msg}, nil
}

func (a *App) RefreshSubscriptions(sid, reason string) map[string]any {
	if reason == "" {
		reason = "手动刷新"
	}
	subs := a.settings.Subs()
	var targets []map[string]any
	for _, s := range subs {
		if !util.BoolOr(s, "enabled", true) {
			continue
		}
		if sid == "" || util.Str(s, "id") == sid {
			targets = append(targets, s)
		}
	}
	if len(targets) == 0 {
		return map[string]any{"ok": false, "refreshed": 0, "failed": 0, "message": "没有可刷新的订阅"}
	}
	refreshed, failed := 0, 0
	for _, s := range targets {
		if util.Str(s, "type") != "url" || util.Str(s, "url") == "" {
			continue
		}
		info := subinfo.FetchInfo(util.Str(s, "url"), a.fetchPorts(), 20*time.Second)
		if info != nil {
			s["info"] = info
			refreshed++
		} else {
			failed++
			a.Event(fmt.Sprintf("订阅「%s」未返回流量账本", util.Str(s, "name")))
		}
	}
	_ = a.settings.Save()
	if a.kernel.Alive() {
		if _, err := a.kernel.Reload(a.Plan()); err != nil {
			a.Event(fmt.Sprintf("%s后重载失败：%v", reason, err))
			return map[string]any{"ok": false, "refreshed": refreshed, "failed": failed, "message": err.Error()}
		}
		a.kernel.WaitProviders(30 * time.Second)
	}
	_ = a.Replan(reason)
	extra := ""
	if failed > 0 {
		extra = fmt.Sprintf("，%d 个未返回账本", failed)
	}
	a.Event(fmt.Sprintf("%s：%d 个订阅已更新%s", reason, refreshed, extra))
	return map[string]any{"ok": true, "refreshed": refreshed, "failed": failed, "message": ""}
}

func (a *App) RemoveSubscription(sid string) {
	var kept []any
	for _, s := range a.settings.Subs() {
		if util.Str(s, "id") != sid {
			kept = append(kept, s)
		}
	}
	a.settings.Data["subscriptions"] = kept
	_ = a.settings.Save()
	a.Event("已删除订阅")
	_ = a.Replan("删除订阅")
}

func (a *App) ToggleSubscription(sid string, enabled *bool) {
	for _, s := range a.settings.Subs() {
		if util.Str(s, "id") == sid {
			if enabled == nil {
				s["enabled"] = !util.BoolOr(s, "enabled", true)
			} else {
				s["enabled"] = *enabled
			}
		}
	}
	_ = a.settings.Save()
	_ = a.Replan("订阅启停")
}

func (a *App) SetSubAuto(patch map[string]any) map[string]any {
	cur := a.settings.SubAuto()
	if cur == nil {
		cur = map[string]any{}
		a.settings.Data["subAuto"] = cur
	}
	if v, ok := patch["enabled"]; ok {
		en, _ := v.(bool)
		cur["enabled"] = en
	}
	if v, ok := patch["intervalSec"]; ok {
		cur["intervalSec"] = v
	}
	sec := util.IntOr(cur, "intervalSec", 43200)
	if sec < 900 {
		sec = 900
	}
	if sec > 604800 {
		sec = 604800
	}
	cur["intervalSec"] = sec
	_ = a.settings.Save()
	enTxt := "关闭"
	if util.BoolOr(cur, "enabled", false) {
		enTxt = "开启"
	}
	intTxt := fmt.Sprintf("%d 分钟", maxInt(1, sec/60))
	if sec%3600 == 0 {
		intTxt = fmt.Sprintf("%d 小时", sec/3600)
	}
	a.Event(fmt.Sprintf("订阅自动更新已%s（每 %s）", enTxt, intTxt))
	return cur
}

func (a *App) subAutoLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-ticker.C:
			cfg := a.settings.SubAuto()
			if !util.BoolOr(cfg, "enabled", false) {
				continue
			}
			interval := float64(util.IntOr(cfg, "intervalSec", 43200))
			last, _ := util.Float(cfg, "lastAt")
			if float64(time.Now().Unix())-last < interval {
				continue
			}
			r := a.RefreshSubscriptions("", "订阅自动更新")
			cfg["lastAt"] = float64(time.Now().Unix())
			if util.BoolOr(r, "ok", false) {
				cfg["lastError"] = ""
			} else {
				cfg["lastError"] = util.StrOr(r, "message", "刷新失败")
			}
			_ = a.settings.Save()
		}
	}
}

// ---------- 流量、连接、规则、历史、测速 ----------
func (a *App) TrafficView() map[string]any {
	t := a.traffic.Sample()
	if t == nil {
		return map[string]any{
			"ok": false, "down": 0, "up": 0, "downTotal": 0, "upTotal": 0,
			"connections": 0, "memory": 0, "peakDown": 0, "peakUp": 0, "since": 0, "at": 0,
		}
	}
	t["ok"] = true
	return t
}

func (a *App) ConnectionsView(limit int) map[string]any {
	if !a.kernel.Alive() {
		return map[string]any{"ok": false, "list": []any{}, "total": 0}
	}
	raw, err := a.kernel.Connections()
	if err != nil {
		return map[string]any{"ok": false, "list": []any{}, "total": 0}
	}
	lst := traffic.ExplainConnections(raw, limit)
	a.rulestats.Ingest(lst, a.settings.CustomRules())
	total := len(util.List(raw, "connections"))
	if total == 0 {
		total = len(lst)
	}
	return map[string]any{"ok": true, "list": lst, "total": total}
}

func (a *App) RuleStatsView() map[string]any {
	v := a.rulestats.View(a.settings.CustomRules())
	v["ok"] = true
	return v
}

func (a *App) RuleStatsReset() map[string]any {
	a.rulestats.Reset()
	a.Event("已清空规则流量统计")
	return a.RuleStatsView()
}

func (a *App) HistoryView(shell string) map[string]any {
	if shell != "" {
		if s := a.probe.History.Summary(shell); s != nil {
			return s
		}
		return map[string]any{"points": 0, "t": []any{}, "ms": []any{}}
	}
	return map[string]any{"nodes": a.probe.History.Count()}
}

func (a *App) SpeedView() map[string]any {
	a.speedMu.Lock()
	defer a.speedMu.Unlock()
	cp := map[string]any{}
	for k, v := range a.speed {
		cp[k] = v
	}
	return cp
}

func (a *App) SpeedRun(shells []string) (map[string]any, error) {
	if !a.kernel.Alive() {
		return nil, fmt.Errorf("内核未运行，无法测速")
	}
	if len(shells) == 0 {
		profs := a.probe.SnapshotProfiles()
		a.mu.RLock()
		for _, n := range a.nodes {
			if util.BoolOr(profs[n.Shell], "alive", false) {
				shells = append(shells, n.Shell)
			}
		}
		a.mu.RUnlock()
	}
	var clean []string
	for _, s := range shells {
		if strings.TrimSpace(s) != "" {
			clean = append(clean, strings.TrimSpace(s))
		}
	}
	if len(clean) == 0 {
		return nil, fmt.Errorf("没有可测速的节点")
	}
	a.speedMu.Lock()
	if util.BoolOr(a.speed, "running", false) {
		a.speedMu.Unlock()
		return nil, fmt.Errorf("测速正在进行中")
	}
	a.speed["running"] = true
	a.speed["shell"] = nil
	a.speed["queue"] = clean
	a.speed["done"] = 0
	a.speed["total"] = len(clean)
	a.speed["error"] = ""
	a.speed["at"] = time.Now().Unix()
	a.speedMu.Unlock()

	go a.speedWorker()
	return map[string]any{"started": true, "total": len(clean)}, nil
}

func (a *App) speedWorker() {
	port := a.settings.KernelInt("probePort", 7898)
	for {
		a.speedMu.Lock()
		q, _ := a.speed["queue"].([]string)
		if len(q) == 0 {
			a.speed["running"] = false
			a.speed["shell"] = nil
			a.speed["at"] = time.Now().Unix()
			a.speedMu.Unlock()
			break
		}
		sh := q[0]
		a.speed["queue"] = q[1:]
		a.speed["shell"] = sh
		a.speedMu.Unlock()

		now := time.Now().Unix()
		if !a.kernel.SelectProbe(sh) {
			a.probe.UpdateProfile(sh, map[string]any{"speedMbps": nil, "speedAt": now, "speedError": "切换节点失败"})
		} else {
			r := speedtest.Measure(port, "", 0, 0, 10*time.Second)
			errMsg := util.Str(r, "error")
			if errMsg == "" && !util.BoolOr(r, "ok", false) {
				errMsg = "测速失败"
			}
			a.probe.UpdateProfile(sh, map[string]any{"speedMbps": r["mbps"], "speedAt": now, "speedError": errMsg})
		}

		a.speedMu.Lock()
		a.speed["done"] = util.IntOr(a.speed, "done", 0) + 1
		a.speedMu.Unlock()
	}
	a.probe.Save()
	a.Event("测速完成")
}

func (a *App) RulesView() map[string]any {
	return map[string]any{
		"custom":  a.settings.CustomRules(),
		"targets": rules.AllowedTargets,
		"types": []string{
			"DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "DOMAIN-REGEX",
			"IP-CIDR", "IP-CIDR6", "GEOIP", "GEOSITE",
			"PROCESS-NAME", "PROCESS-PATH", "PROCESS-NAME-REGEX",
			"DST-PORT", "SRC-PORT", "SRC-IP", "IN-PORT", "IN-TYPE", "IN-USER", "IN-NAME",
			"RULE-SET", "AND", "OR", "NOT", "NETWORK", "UID",
		},
	}
}

func (a *App) RulesSet(action, ruleText, rid string, enabled *bool, note string) (map[string]any, error) {
	rc := util.Map(a.settings.Data, "rules")
	if rc == nil {
		rc = map[string]any{"custom": []any{}}
		a.settings.Data["rules"] = rc
	}
	lst := a.settings.CustomRules()
	switch action {
	case "add":
		norm, err := rules.NormalizeStr(ruleText)
		if err != nil {
			return nil, err
		}
		for _, x := range lst {
			if util.Str(x, "rule") == norm {
				return nil, fmt.Errorf("已存在相同规则")
			}
		}
		if len(note) > 60 {
			note = note[:60]
		}
		lst = append(lst, map[string]any{
			"id":      randID8(),
			"rule":    norm,
			"enabled": true,
			"note":    note,
			"addedAt": time.Now().Unix(),
		})
		a.Event("新增自定义规则：" + norm)
	case "delete":
		var kept []map[string]any
		for _, x := range lst {
			if util.Str(x, "id") != rid {
				kept = append(kept, x)
			}
		}
		lst = kept
		a.Event("删除自定义规则")
	case "toggle":
		en := false
		if enabled != nil {
			en = *enabled
		}
		for _, x := range lst {
			if util.Str(x, "id") == rid {
				x["enabled"] = en
			}
		}
		if en {
			a.Event("自定义规则已启用")
		} else {
			a.Event("自定义规则已停用")
		}
	case "clear":
		lst = nil
		a.Event("清空自定义规则")
	default:
		return nil, fmt.Errorf("未知操作：%s", action)
	}

	rawList := make([]any, len(lst))
	keepIDs := map[string]bool{}
	for i, x := range lst {
		rawList[i] = x
		if id := util.Str(x, "id"); id != "" {
			keepIDs[id] = true
		}
	}
	rc["custom"] = rawList
	_ = a.settings.Save()
	a.rulestats.Prune(keepIDs)
	_ = a.Replan("自定义规则变更")
	return a.RulesView(), nil
}

// ---------- 更新 ----------
func (a *App) Updater() *update.Updater              { return a.updater }
func (a *App) UpdateView() map[string]any            { return a.updater.View() }
func (a *App) UpdateCheck() map[string]any           { return a.updater.Check() }
func (a *App) UpdateDownload() map[string]any        { return a.updater.Download() }
func (a *App) UpdateInstall() map[string]any         { return a.updater.Install() }
func (a *App) SetUpdate(p map[string]any) map[string]any { return a.updater.ApplyConfig(p) }

// ---------- 状态与视图 ----------
func (a *App) Status() map[string]any {
	k := a.kernel
	alive := k.Alive()
	ps := map[string]map[string]any{}
	tun := map[string]any{}
	pinfo := map[string]map[string]any{}
	if alive {
		ps = k.ProxyState()
		tun = k.TunState()
		pinfo = k.ProviderInfo()
	}
	plan := a.Plan()
	curRegion := util.Str(ps[kernel.ProxyGroup], "now")
	curShell := ""
	if curRegion != "" {
		if _, isNode := plan.Nodes[curRegion]; isNode {
			curShell = curRegion
		} else {
			curShell = util.Str(ps[curRegion], "now")
		}
	}
	curProf := a.probe.GetProfile(curShell)

	subs := make([]map[string]any, 0, len(a.settings.Subs()))
	for _, s := range a.settings.Subs() {
		item := map[string]any{}
		for kk, vv := range s {
			item[kk] = vv
		}
		if extra, ok := pinfo[util.Str(s, "id")]; ok {
			for kk, vv := range extra {
				item[kk] = vv
			}
		}
		inf := util.Map(item, "info")
		if r, ok := subinfo.UsageRatio(inf); ok {
			item["usage"] = r
		} else {
			item["usage"] = nil
		}
		if d, ok := subinfo.DaysLeft(inf, time.Time{}); ok {
			item["daysLeft"] = d
		} else {
			item["daysLeft"] = nil
		}
		subs = append(subs, item)
	}
	sort.Slice(subs, func(i, j int) bool {
		return util.IntOr(subs[i], "count", 0) > util.IntOr(subs[j], "count", 0)
	})

	var pid any
	var uptime int64
	if alive {
		pid = k.PID()
		if k.StartedAt > 0 {
			uptime = time.Now().Unix() - k.StartedAt
		}
	}
	var curNodeName any
	if curShell != "" {
		if pn, ok := plan.Nodes[curShell]; ok {
			curNodeName = pn.Name
		}
	}
	var exitIP, country, latMS any
	if curProf != nil {
		exitIP = curProf["exitIp"]
		country = curProf["country"]
		latMS = curProf["latencyMs"]
	}

	gSt := a.guard.Status()
	gMap := map[string]any{}
	if lm, ok := gSt["last"].(map[string]any); ok {
		for kk, vv := range lm {
			gMap[kk] = vv
		}
	}
	gMap["tripped"] = gSt["tripped"]
	gMap["locked"] = gSt["locked"]

	pSt := a.probe.Status()
	a.mu.RLock()
	evts := a.events
	if len(evts) > 40 {
		evts = evts[len(evts)-40:]
	}
	evtsCopy := append([]eventEntry(nil), evts...)
	lastRep := a.lastReplan
	a.mu.RUnlock()

	regCode := strings.TrimPrefix(curRegion, kernel.RegionPrefix)
	var regZh any
	if n, ok := regions.Names[regCode]; ok {
		regZh = n
	}

	return map[string]any{
		"kernel": map[string]any{
			"running":     alive,
			"pid":         pid,
			"version":     k.Version,
			"uptime":      uptime,
			"lastError":   k.LastError,
			"legacyBound": k.LegacyBound,
			"tun":         tun["tun"],
			"mode":        tun["mode"],
			"mixedPort":   a.settings.KernelInt("mixedPort", 7899),
			"legacyPort":  a.settings.KernelInt("legacyPort", 10090),
			"os":          platform.OS(),
			"arch":        platform.Arch(),
		},
		"policy": a.settings.Policy(),
		"plan": map[string]any{
			"selected":   plan.Selected,
			"order":      plan.Order,
			"stats":      plan.Stats,
			"lastReplan": lastRep,
		},
		"current": map[string]any{
			"region":    curRegion,
			"regionZh":  regZh,
			"shell":     curShell,
			"node":      curNodeName,
			"exitIp":    exitIP,
			"country":   country,
			"latencyMs": latMS,
		},
		"guard": gMap,
		"probe": map[string]any{
			"running":   pSt["running"],
			"progress":  pSt["progress"],
			"lastCycle": pSt["lastCycleAt"],
			"nextCycle": pSt["nextCycleAt"],
			"lastError": pSt["lastError"],
			"profiles":  len(a.probe.SnapshotProfiles()),
		},
		"agy":           map[string]any{"running": false},
		"subscriptions": subs,
		"events":        evtsCopy,
	}
}

func (a *App) NodesView() []map[string]any {
	a.mu.RLock()
	nodes := append([]policy.Node(nil), a.nodes...)
	plan := a.plan
	a.mu.RUnlock()
	profs := a.probe.SnapshotProfiles()
	pol := a.settings.Policy()

	out := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		prof := profs[n.Shell]
		iso, src := policy.RegionOf(n, prof)
		ok, reason := policy.HardFilter(prof, pol)
		inGroup := false
		for _, m := range plan.Regions[iso] {
			if m == n.Shell {
				inGroup = true
				break
			}
		}
		var mult any
		if mv, has := regions.Multiplier(n.Name); has {
			mult = mv
		}
		var exReason any
		if !ok {
			exReason = reason
		}
		regZh := "未知"
		if iso != "" {
			regZh = regions.Name(iso)
		}
		ipTz := util.Str(prof, "timezone")
		if ipTz == "" {
			ipTz = util.Str(prof, "ipTimezone")
		}
		var ipTzVal any
		if ipTz != "" {
			ipTzVal = ipTz
		}
		out = append(out, map[string]any{
			"shell": n.Shell, "name": n.Name, "sub": n.Sub, "type": n.Type,
			"region": iso, "regionZh": regZh, "regionSource": src, "mult": mult,
			"eligible": ok, "excludeReason": exReason, "inRegionGroup": inGroup,
			"alive": prof["alive"], "latencyMs": prof["latencyMs"],
			"exitIp": prof["exitIp"], "country": prof["countryCode"], "isp": prof["isp"],
			"hosting": prof["hosting"], "proxyFlag": prof["proxy"], "riskScore": prof["riskScore"],
			"purity": probe.PurityLabel(prof), "google": prof["google"], "codex": prof["codex"],
			"claude": prof["claude"], "okStreak": prof["okStreak"], "failCount": prof["failCount"],
			"checkedAt": prof["checkedAt"],
			"tzMismatch": prof["tzMismatch"], "relayMs": prof["relayMs"],
			"cfTcpRtt": prof["cfTcpRtt"], "ipTimezone": ipTzVal, "relayVia": prof["relayVia"],
			"repProxy": prof["repProxy"], "repType": prof["repType"],
			"repRisk": prof["repRisk"], "repProvider": prof["repProvider"],
			"webrtcLeak": prof["webrtcLeak"], "browserRtt": prof["browserRtt"],
			"speedMbps": prof["speedMbps"], "speedAt": prof["speedAt"], "speedError": prof["speedError"],
			"history": a.probe.History.Summary(n.Shell),
		})
	}
	const inf = 1_000_000_000
	sort.Slice(out, func(i, j int) bool {
		ri := util.StrOr(out[i], "region", "ZZ")
		rj := util.StrOr(out[j], "region", "ZZ")
		if ri != rj {
			return ri < rj
		}
		gi := util.BoolOr(out[i], "inRegionGroup", false)
		gj := util.BoolOr(out[j], "inRegionGroup", false)
		if gi != gj {
			return gi
		}
		li := util.IntOr(out[i], "latencyMs", inf)
		lj := util.IntOr(out[j], "latencyMs", inf)
		if li != lj {
			return li < lj
		}
		return util.Str(out[i], "name") < util.Str(out[j], "name")
	})
	return out
}

func (a *App) RegionsView() []map[string]any {
	plan := a.Plan()
	seen := map[string]bool{}
	for iso := range plan.Stats {
		seen[iso] = true
	}
	for iso := range plan.Regions {
		seen[iso] = true
	}
	out := make([]map[string]any, 0, len(seen))
	for iso := range seen {
		st := plan.Stats[iso]
		members := plan.Regions[iso]
		if members == nil {
			members = []string{}
		}
		row := map[string]any{
			"iso":     iso,
			"zh":      regions.Name(iso),
			"members": members,
		}
		if st != nil {
			row["total"] = st.Total
			row["eligible"] = st.Eligible
			row["healthy"] = st.Healthy
			row["medianLatency"] = st.MedianLatency
		}
		out = append(out, row)
	}
	const inf = 1_000_000_000
	sort.Slice(out, func(i, j int) bool {
		hi := util.IntOr(out[i], "healthy", 0)
		hj := util.IntOr(out[j], "healthy", 0)
		if hi != hj {
			return hi > hj
		}
		li, lj := inf, inf
		if p, ok := out[i]["medianLatency"].(*int); ok && p != nil {
			li = *p
		}
		if p, ok := out[j]["medianLatency"].(*int); ok && p != nil {
			lj = *p
		}
		if li != lj {
			return li < lj
		}
		return util.Str(out[i], "iso") < util.Str(out[j], "iso")
	})
	return out
}

func (a *App) RepView(ip string) map[string]any {
	return a.probe.Reputation(ip)
}

func (a *App) AuditView() map[string]any {
	k := a.kernel
	alive := k.Alive()
	mode := a.settings.KernelStr("mode", "rule")
	if alive {
		if m := util.Str(k.TunState(), "mode"); m != "" {
			mode = m
		}
	}
	port := 0
	if alive && mode != "direct" {
		port = a.settings.KernelInt("probePort", 7898)
	}
	aud := probe.ExitAudit(port)
	ps := map[string]map[string]any{}
	if alive {
		ps = k.ProxyState()
	}
	curRegion := util.Str(ps[kernel.ProxyGroup], "now")
	curShell := ""
	if curRegion != "" {
		curShell = util.Str(ps[curRegion], "now")
	}
	prof := a.probe.GetProfile(curShell)
	if prof == nil {
		prof = map[string]any{}
	}
	via := "direct"
	if port > 0 {
		via = "proxy"
	}
	out := map[string]any{
		"via": via, "mode": mode,
		"node": prof["name"], "isp": prof["isp"], "as": prof["as"],
		"hosting": prof["hosting"], "proxyFlag": prof["proxy"],
		"purity": probe.PurityLabel(prof), "riskScore": prof["riskScore"],
	}
	for kk, vv := range aud {
		out[kk] = vv
	}
	a.mu.RLock()
	out["browser"] = a.lastBrowserAudit
	a.mu.RUnlock()

	nip := util.Str(prof, "exitIp")
	if nip != "" {
		if g := a.probe.GeoOfIP(nip); g != nil {
			dev := probe.DeviceUTCOffset()
			tzMismatch := false
			if off, ok := util.Int(g, "offset"); ok {
				tzMismatch = off != dev
			}
			out["nodeAudit"] = map[string]any{
				"exitIp": nip, "hosting": g["hosting"], "proxyFlag": g["proxy"],
				"ipTimezone": g["timezone"], "ipOffset": g["offset"],
				"countryCode": g["countryCode"], "as": g["as"], "isp": g["isp"],
				"tzMismatch": tzMismatch,
			}
		}
		out["nodeRep"] = a.probe.Reputation(nip)
	}
	if eip := util.Str(out, "exitIp"); eip != "" {
		out["extRep"] = a.probe.Reputation(eip)
	}
	out["dnsConfig"] = probe.DNSConfigAudit(k.ConfigPath)

	dual := probe.DualExit(port)
	cnIP := util.Str(dual, "cnIp")
	foIP := util.Str(dual, "foreignIp")
	var cc string
	if foIP != "" {
		if g := a.probe.GeoOfIP(foIP); g != nil {
			cc = util.Str(g, "countryCode")
		}
	}
	dl := probe.DNSLeakTest(port, 10*time.Second)
	var dm any
	if len(dl) > 0 && cc != "" {
		mismatch := false
		for _, it := range dl {
			if rm, ok := it.(map[string]any); ok {
				rc := strings.ToUpper(util.Str(rm, "country"))
				if rc != "" && rc != strings.ToUpper(cc) {
					mismatch = true
					break
				}
			}
		}
		dm = mismatch
	}
	out["dnsServer"] = map[string]any{"resolvers": dl, "exitCountry": cc, "mismatch": dm}

	var verdict any
	if cnIP != "" && foIP != "" {
		if cnIP == foIP {
			verdict = "single"
		} else if mode == "global" {
			verdict = "leak"
		} else if mode == "rule" {
			verdict = "split-design"
		} else {
			verdict = "unexpected"
		}
	}
	out["dualExit"] = map[string]any{"cnIp": dual["cnIp"], "foreignIp": dual["foreignIp"], "mode": mode, "verdict": verdict}

	if mode == "direct" && cnIP != "" {
		if g := a.probe.GeoOfIP(cnIP); g != nil {
			out["exitIp"] = cnIP
			for _, key := range []string{"country", "city", "isp", "org", "as", "hosting", "mobile"} {
				if g[key] != nil {
					out[key] = g[key]
				}
			}
			out["proxyFlag"] = g["proxy"]
			out["proxy"] = g["proxy"]
			if off, ok := util.Int(g, "offset"); ok {
				out["ipOffset"] = off
				out["ipTimezone"] = g["timezone"]
				out["tzMismatch"] = off != probe.DeviceUTCOffset()
			}
			out["extRep"] = a.probe.Reputation(cnIP)
			out["riskScore"] = probe.RiskScore(out, nil, util.Map(out, "extRep"))
		}
	}
	if out["relayMs"] == nil && curShell != "" && alive {
		if list, err := k.ListNodes(); err == nil {
			for _, nd := range list {
				if nd.Shell == curShell {
					srv, prt := probe.NodeAddr(a.dataDir, nd.Sub, nd.Name)
					if r := probe.TCPRTTMS(srv, prt, 5*time.Second); r != nil {
						out["relayMs"] = *r
						out["relayVia"] = "tcp-node"
					}
					break
				}
			}
		}
	}
	if aud == nil {
		fallbacks := map[string]any{
			"tzMismatch": prof["tzMismatch"], "relayMs": prof["relayMs"],
			"cfTcpRtt": prof["cfTcpRtt"], "ipTimezone": prof["timezone"], "exitIp": prof["exitIp"],
		}
		for kk, vv := range fallbacks {
			if out[kk] == nil {
				out[kk] = vv
			}
		}
	}
	return out
}

func (a *App) BrowserAuditReport(body map[string]any) map[string]any {
	keys := []string{"at", "exitIp", "browserRtt", "cfTcpRtt", "relayMs", "relayVia", "tzMismatch",
		"ipTimezone", "deviceOffset", "ipOffset", "webrtcIPs", "webrtcLeak",
		"hosting", "proxyFlag", "metaError", "dnsResolvers", "dnsExitCC"}
	rep := map[string]any{}
	for _, k := range keys {
		rep[k] = body[k]
	}
	rep["extRep"] = a.probe.Reputation(util.Str(rep, "exitIp"))
	a.mu.Lock()
	a.lastBrowserAudit = rep
	a.mu.Unlock()

	if a.kernel.Alive() {
		ps := a.kernel.ProxyState()
		curRegion := util.Str(ps[kernel.ProxyGroup], "now")
		curShell := util.Str(ps[curRegion], "now")
		if curShell != "" {
			prof := a.probe.GetProfile(curShell)
			same := util.Str(rep, "exitIp") != "" && util.Str(rep, "exitIp") == util.Str(prof, "exitIp")
			patch := map[string]any{
				"webrtcLeak":     rep["webrtcLeak"],
				"webrtcIPs":      rep["webrtcIPs"],
				"browserAuditAt": rep["at"],
			}
			if util.Str(rep, "relayVia") == "tcp-node" && rep["relayMs"] != nil {
				patch["relayMs"] = rep["relayMs"]
				patch["relayVia"] = "tcp-node"
			}
			if same {
				patch["browserRtt"] = rep["browserRtt"]
				for _, kk := range []string{"relayMs", "relayVia", "cfTcpRtt", "tzMismatch", "ipTimezone"} {
					if rep[kk] != nil {
						patch[kk] = rep[kk]
					}
				}
			}
			a.probe.UpdateProfile(curShell, patch)
			a.probe.Save()
		}
	}
	wTxt := "无泄露"
	if util.BoolOr(rep, "webrtcLeak", false) {
		wTxt = "泄露"
	}
	a.Event(fmt.Sprintf("浏览器侧体检：出口 %s · WebRTC %s · 中转 %vms", util.StrOr(rep, "exitIp", "—"), wTxt, rep["relayMs"]))
	return rep
}

func (a *App) shellName(shell string) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, n := range a.nodes {
		if n.Shell == shell && n.Name != "" {
			return n.Name
		}
	}
	return shell
}

func (a *App) CaptureView() map[string]any          { return a.capture.View() }
func (a *App) CaptureProbe(pid string) map[string]any { return a.capture.ProbeProvider(pid) }
func (a *App) Logs(n int) []logEntry                 { return a.ring.tail(n) }

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
