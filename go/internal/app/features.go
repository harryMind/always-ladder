package app

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ladder/internal/geodata"
	"ladder/internal/policy"
	"ladder/internal/rules"
	"ladder/internal/traffic"
	"ladder/internal/uri"
	"ladder/internal/util"
	"ladder/internal/version"
)

// TrafficSampler 暴露给桌面端入口用于 WebSocket 实时速率推送。
func (a *App) TrafficSampler() *traffic.Sampler { return a.traffic }

// SetOnChange 注册状态变更回调（托盘刷新、Wails 事件通知、全局快捷键更新等）。
func (a *App) SetOnChange(fn func(reason string)) {
	a.mu.Lock()
	a.onChange = fn
	a.mu.Unlock()
}

func (a *App) notifyChange(reason string) {
	a.mu.RLock()
	fn := a.onChange
	a.mu.RUnlock()
	if fn != nil {
		go fn(reason)
	}
}

// enrichProfilesWithAvg1h 给画像快照注入近 1h 平均延迟（超时按 10000ms 计入），供 P2 智能排序使用。
func (a *App) enrichProfilesWithAvg1h(profs map[string]map[string]any) map[string]map[string]any {
	now := time.Now()
	out := make(map[string]map[string]any, len(profs))
	for sh, p := range profs {
		cp := make(map[string]any, len(p)+1)
		for k, v := range p {
			cp[k] = v
		}
		if avg, cnt, _ := a.probe.History.AvgWindow(sh, time.Hour, now); cnt > 0 && avg != nil {
			cp["avg1h"] = *avg
		}
		out[sh] = cp
	}
	return out
}

// ---------- P1 #5：连接页断开连接 & 一键加规则 ----------

func (a *App) CloseConnection(id string) error {
	if !a.kernel.Alive() {
		return fmt.Errorf("内核未运行")
	}
	if err := a.kernel.CloseConnection(id); err != nil {
		return err
	}
	a.Event("已断开连接：" + id)
	return nil
}

func (a *App) CloseAllConnections() error {
	if !a.kernel.Alive() {
		return fmt.Errorf("内核未运行")
	}
	if err := a.kernel.CloseAllConnections(); err != nil {
		return err
	}
	a.Event("已断开全部活跃连接")
	return nil
}

func (a *App) QuickAddRule(host, target, closeConnID string) (map[string]any, error) {
	ruleText, err := rules.QuickRuleForHost(host, target)
	if err != nil {
		return nil, err
	}
	res, err := a.RulesSet("add", ruleText, "", nil, "连接页快捷添加")
	if err != nil {
		return nil, err
	}
	if closeConnID != "" && a.kernel.Alive() {
		_ = a.kernel.CloseConnection(closeConnID)
	}
	return map[string]any{"rule": ruleText, "rules": res}, nil
}

// ---------- P1 #6：分场景多出口分流 ----------

func (a *App) ScenariosView() map[string]any {
	return a.settings.Scenarios()
}

func (a *App) SetScenarios(patch map[string]any) map[string]any {
	if len(patch) == 0 {
		return a.settings.Scenarios()
	}
	a.settings.Update(map[string]any{"scenarios": patch})
	a.Event("分场景出口策略已更新")
	if a.kernel.Alive() {
		_ = a.Replan("分场景出口变更")
	}
	a.notifyChange("scenarios")
	return a.settings.Scenarios()
}

// ---------- P1 #7：节点收藏置顶 & 多格式 URI/Base64 导入 ----------

func (a *App) ToggleFavorite(shell string) (map[string]any, error) {
	shell = strings.TrimSpace(shell)
	if shell == "" {
		return nil, fmt.Errorf("缺少节点 shell")
	}
	favs := a.settings.Favorites()
	found := false
	next := make([]any, 0, len(favs)+1)
	for _, f := range favs {
		if f == shell {
			found = true
			continue
		}
		next = append(next, f)
	}
	if !found {
		next = append(next, shell)
	}
	a.settings.Update(map[string]any{"policy": map[string]any{"favorites": next}})
	a.notifyChange("favorites")
	return map[string]any{"shell": shell, "favorite": !found, "favorites": next}, nil
}

func (a *App) saveConvertedSubscriptionYAML(sid, yamlText string) (string, error) {
	dir := filepath.Join(a.dataDir, "subs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, sid+".yaml")
	if err := os.WriteFile(p, []byte(yamlText), 0o644); err != nil {
		return "", err
	}
	return p, nil
}

// AddURISubscription 解析单条/多条 URI 或 Base64 内容为本地 Clash YAML 订阅并加载。
func (a *App) AddURISubscription(name, raw string) (map[string]any, error) {
	y, n, err := uri.ConvertToClashYAML(raw)
	if err != nil {
		return nil, err
	}
	sid := randID8()
	p, err := a.saveConvertedSubscriptionYAML(sid, y)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("节点导入(%d)", n)
	}
	sub := map[string]any{
		"id":      sid,
		"name":    name,
		"type":    "file",
		"source":  "uri",
		"path":    p,
		"enabled": true,
		"addedAt": float64(time.Now().Unix()),
	}
	subs := util.List(a.settings.Data, "subscriptions")
	subs = append(subs, sub)
	a.settings.Data["subscriptions"] = subs
	_ = a.settings.Save()
	a.Event(fmt.Sprintf("已通过链接/Base64 导入「%s」（%d 个节点）", name, n))

	if !a.kernel.Alive() {
		a.kernel.Render(a.bootstrapPlan())
		if err := a.kernel.Start(); err != nil {
			return nil, fmt.Errorf("订阅已保存，但内核启动失败：%w", err)
		}
	} else {
		bp := a.bootstrapPlan()
		a.kernel.Render(bp)
		_ = a.kernel.Reload(bp)
	}
	a.kernel.WaitProviders(30 * time.Second)
	_ = a.Replan("导入 URI 节点")
	pinfo := a.kernel.ProviderInfo()[sid]
	count := util.IntOr(pinfo, "count", n)
	if count > 0 {
		a.probe.Request("all")
	}
	return map[string]any{"sub": sub, "nodes": count, "message": fmt.Sprintf("成功解析并导入 %d 个节点", count)}, nil
}

// ---------- P1 #8：常用规则集预设 & 自定义 rule-providers ----------

func (a *App) SetRulePresets(patch map[string]any) map[string]any {
	if len(patch) > 0 {
		a.settings.Update(map[string]any{"rules": map[string]any{"presets": patch}})
		a.Event("内置规则集开关已更新")
		if a.kernel.Alive() {
			_ = a.kernel.Reload(a.Plan())
		}
	}
	return a.RulesView()
}

func (a *App) RuleProviderOp(action string, body map[string]any) (map[string]any, error) {
	rc := util.Map(a.settings.Data, "rules")
	if rc == nil {
		rc = map[string]any{}
		a.settings.Data["rules"] = rc
	}
	list := a.settings.RuleProviders()
	switch action {
	case "add":
		name := strings.TrimSpace(util.Str(body, "name"))
		rurl := strings.TrimSpace(util.Str(body, "url"))
		if rurl == "" || (!strings.HasPrefix(rurl, "http://") && !strings.HasPrefix(rurl, "https://")) {
			return nil, fmt.Errorf("规则集链接必须以 http(s):// 开头")
		}
		if name == "" {
			name = "规则集-" + randID8()[:4]
		}
		beh := util.StrOr(body, "behavior", "domain")
		if beh != "domain" && beh != "ipcidr" && beh != "classical" {
			beh = "domain"
		}
		tgt := strings.ToUpper(util.StrOr(body, "target", "PROXY"))
		list = append(list, map[string]any{
			"id":       randID8(),
			"name":     name,
			"url":      rurl,
			"behavior": beh,
			"target":   tgt,
			"enabled":  true,
		})
		a.Event("新增规则集：" + name)
	case "toggle":
		id := util.Str(body, "id")
		for _, it := range list {
			if util.Str(it, "id") == id {
				if v, ok := body["enabled"]; ok {
					b, _ := v.(bool)
					it["enabled"] = b
				} else {
					it["enabled"] = !util.BoolOr(it, "enabled", true)
				}
			}
		}
	case "delete":
		id := util.Str(body, "id")
		var kept []map[string]any
		for _, it := range list {
			if util.Str(it, "id") != id {
				kept = append(kept, it)
			}
		}
		list = kept
		a.Event("已删除规则集")
	default:
		return nil, fmt.Errorf("未知操作 %q", action)
	}
	arr := make([]any, len(list))
	for i, it := range list {
		arr[i] = it
	}
	rc["providers"] = arr
	_ = a.settings.Save()
	if a.kernel.Alive() {
		if err := a.kernel.Reload(a.Plan()); err != nil {
			return nil, fmt.Errorf("规则集已保存，但内核重载失败：%w", err)
		}
	}
	return a.RulesView(), nil
}

// ---------- P1 #9：GeoData 与内核信息 & 一键更新 ----------

func (a *App) GeoDataView() map[string]any {
	return map[string]any{
		"files":         a.kernel.GeoDataStatus(),
		"kernelVersion": a.kernel.Version,
		"appVersion":    version.Version,
	}
}

func (a *App) UpdateGeoData() map[string]any {
	a.Event("开始在线更新 GeoData（geosite / geoip / Country.mmdb）…")
	ports := a.fetchPorts()
	res := geodata.UpdateAll(a.kernel.Home, a.kernel.Geo, ports, 90*time.Second)
	okCnt := 0
	for _, r := range res {
		if r.OK {
			okCnt++
		}
	}
	if okCnt > 0 && a.kernel.Alive() {
		_ = a.kernel.Reload(a.Plan())
	}
	a.Event(fmt.Sprintf("GeoData 更新完成：成功 %d / %d", okCnt, len(res)))
	return map[string]any{
		"ok":      okCnt > 0,
		"updated": okCnt,
		"total":   len(res),
		"results": res,
		"files":   a.kernel.GeoDataStatus(),
	}
}

// ---------- P2 #11：自定义端口 & 端口冲突自愈 ----------

func (a *App) SetPorts(mixedPort, probePort int, controller string) (map[string]any, error) {
	if mixedPort < 1024 || mixedPort > 65530 {
		return nil, fmt.Errorf("混合代理端口须在 1024–65530 之间")
	}
	if probePort < 1024 || probePort > 65530 {
		return nil, fmt.Errorf("探测端口须在 1024–65530 之间")
	}
	if mixedPort == probePort {
		return nil, fmt.Errorf("混合端口与探测端口不能相同")
	}
	controller = strings.TrimSpace(controller)
	if controller == "" {
		controller = a.settings.KernelStr("controller", "127.0.0.1:9791")
	}
	h, ps, err := net.SplitHostPort(controller)
	if err != nil {
		return nil, fmt.Errorf("控制面地址格式无效（示例 127.0.0.1:9791）")
	}
	cp, err := strconv.Atoi(ps)
	if err != nil || cp < 1024 || cp > 65530 {
		return nil, fmt.Errorf("控制面端口须在 1024–65530 之间")
	}
	if cp == mixedPort || cp == probePort {
		return nil, fmt.Errorf("控制面端口不能与代理口/探测口相同")
	}
	if h == "" {
		h = "127.0.0.1"
	}
	controller = net.JoinHostPort(h, strconv.Itoa(cp))

	// 先释放旧端口的系统代理
	a.releaseSystemProxy()
	a.settings.Update(map[string]any{"kernel": map[string]any{
		"mixedPort":  mixedPort,
		"probePort":  probePort,
		"controller": controller,
	}})
	a.Event(fmt.Sprintf("端口已修改：规则 %d · 探测 %d · 控制 %s，正在重启内核", mixedPort, probePort, controller))
	if a.kernel.Alive() {
		a.kernel.Stop("修改端口")
		_ = a.StartKernelAndPlan("端口变更重启")
	}
	a.notifyChange("ports")
	return map[string]any{
		"mixedPort":  a.settings.KernelInt("mixedPort", 7899),
		"probePort":  a.settings.KernelInt("probePort", 7898),
		"controller": a.settings.KernelStr("controller", "127.0.0.1:9791"),
	}, nil
}

// ---------- P2 #12：DNS 防泄漏配置与缓存清理 ----------

func (a *App) SetDNS(patch map[string]any) map[string]any {
	if len(patch) > 0 {
		a.settings.Update(map[string]any{"kernel": map[string]any{"dns": patch}})
		a.Event("DNS 配置已更新并重载内核")
		if a.kernel.Alive() {
			_ = a.kernel.Reload(a.Plan())
		}
	}
	return a.settings.DNS()
}

func (a *App) FlushDNS() map[string]any {
	res := a.kernel.FlushDNS()
	if util.BoolOr(res, "ok", false) {
		a.Event("已清空内核 Fake-IP 与 DNS 缓存")
	}
	return res
}

// ---------- P2 #13：配置备份与迁移（导入 / 导出） ----------

func (a *App) ExportBackup(redact bool) map[string]any {
	kClean := map[string]any{}
	for k, v := range a.settings.Kernel() {
		if k == "secret" {
			continue
		}
		kClean[k] = v
	}
	var subsOut []map[string]any
	for _, s := range a.settings.Subs() {
		cp := map[string]any{}
		for k, v := range s {
			cp[k] = v
		}
		if redact {
			if u := util.Str(cp, "url"); u != "" {
				cp["url"] = redactURL(u)
			}
		}
		subsOut = append(subsOut, cp)
	}
	upd := map[string]any{}
	for k, v := range a.settings.UpdateCfg() {
		if k == "token" && redact {
			upd[k] = ""
			continue
		}
		upd[k] = v
	}
	return map[string]any{
		"format":        "ladder-backup-v1",
		"exportedAt":    time.Now().Unix(),
		"appVersion":    version.Version,
		"redacted":      redact,
		"kernel":        kClean,
		"policy":        a.settings.Policy(),
		"scenarios":     a.settings.Scenarios(),
		"rules":         a.settings.RulesCfg(),
		"ui":            a.settings.UI(),
		"subAuto":       a.settings.SubAuto(),
		"subscriptions": subsOut,
		"update":        upd,
	}
}

func (a *App) ImportBackup(bundle map[string]any) (map[string]any, error) {
	if bundle == nil {
		return nil, fmt.Errorf("备份内容为空")
	}
	if f := util.Str(bundle, "format"); f != "" && !strings.HasPrefix(f, "ladder-backup") {
		return nil, fmt.Errorf("不支持的备份格式：%s", f)
	}
	patch := map[string]any{}
	for _, key := range []string{"kernel", "policy", "scenarios", "rules", "ui", "subAuto", "update"} {
		if m := util.Map(bundle, key); len(m) > 0 {
			if key == "kernel" {
				delete(m, "secret")
			}
			patch[key] = m
		}
	}
	if len(patch) > 0 {
		a.settings.Update(patch)
	}
	importedSubs := 0
	if rawSubs := util.Maps(bundle, "subscriptions"); len(rawSubs) > 0 {
		var valid []any
		for _, s := range rawSubs {
			if strings.Contains(util.Str(s, "url"), "REDACTED") {
				continue
			}
			valid = append(valid, s)
		}
		if len(valid) > 0 {
			a.settings.Data["subscriptions"] = valid
			_ = a.settings.Save()
			importedSubs = len(valid)
		}
	}
	a.Event(fmt.Sprintf("已导入配置备份（含 %d 条订阅）", importedSubs))
	if a.kernel.Alive() {
		_ = a.Replan("导入配置备份")
	}
	a.syncSystemProxy()
	a.notifyChange("import")
	return map[string]any{"ok": true, "subscriptions": importedSubs}, nil
}

func redactURL(raw string) string {
	idx := strings.Index(raw, "://")
	if idx < 0 {
		return "REDACTED"
	}
	rest := raw[idx+3:]
	slash := strings.Index(rest, "/")
	if slash < 0 {
		return raw[:idx+3] + rest + "/REDACTED"
	}
	return raw[:idx+3] + rest[:slash] + "/REDACTED"
}

// Helper: 检查某节点是否为伪节点
func isPseudoNodeName(name string) bool {
	return policy.IsPseudoNode(name)
}
