// Package kernel 自持 mihomo 内核：配置渲染、进程生命周期、REST 客户端、热重载。
package kernel

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ladder/internal/config"
	"ladder/internal/platform"
	"ladder/internal/policy"
	"ladder/internal/rules"
	"ladder/internal/util"
	"ladder/internal/yaml"
)

const (
	ShellPrefix  = "N-"
	RegionPrefix = "REGION-"
	ProxyGroup   = "PROXY"
	ProbeGroup   = "PROBE"
	HealthURL    = "https://www.gstatic.com/generate_204"
)

var (
	nodeTypesSkip = map[string]bool{
		"Direct": true, "Reject": true, "RejectDrop": true,
		"Compatible": true, "Pass": true, "DNS": true,
	}
	geoFiles   = []string{"geosite.dat", "geoip.dat", "Country.mmdb"}
	re2Special = regexp.MustCompile(`([\\.+*?\[\]{}()|^$])`)
)

func ShellID(subID, name string) string {
	h := md5.Sum([]byte(subID + "|" + name))
	return ShellPrefix + hex.EncodeToString(h[:])[:8]
}

func RE2Escape(s string) string {
	return re2Special.ReplaceAllString(s, `\$1`)
}

func RegionGroup(iso string) string {
	return RegionPrefix + strings.ToUpper(iso)
}

// Kernel 管理 mihomo 进程与其 REST 控制接口。
type Kernel struct {
	Root       string
	Settings   *config.Settings
	Bin        string
	Geo        string
	Home       string
	ConfigPath string

	mu            sync.RWMutex
	cmd           *exec.Cmd
	exited        chan struct{}
	unbindParent  func()
	logFile       *os.File
	StartedAt     int64
	LastError     []string
	Version       string
	CurrentConfig string
	httpClient    *http.Client
}

func New(root string, settings *config.Settings) *Kernel {
	home := filepath.Join(root, "data", "runtime")
	return &Kernel{
		Root:       root,
		Settings:   settings,
		Bin:        filepath.Join(root, "bin", platform.KernelBinaryName()),
		Geo:        filepath.Join(root, "bin", "geodata"),
		Home:       home,
		ConfigPath: filepath.Join(home, "config.yaml"),
		httpClient: &http.Client{
			Transport: &http.Transport{Proxy: nil},
		},
	}
}

func (k *Kernel) Controller() string { return k.Settings.KernelStr("controller", "127.0.0.1:9791") }
func (k *Kernel) Secret() string     { return k.Settings.KernelStr("secret", "") }

func (k *Kernel) EnsureHome() error {
	if err := os.MkdirAll(filepath.Join(k.Home, "providers"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(k.Home, "rules"), 0o755); err != nil {
		return err
	}
	for _, f := range geoFiles {
		dst := filepath.Join(k.Home, f)
		src := filepath.Join(k.Geo, f)
		if _, err := os.Stat(dst); os.IsNotExist(err) {
			if _, err2 := os.Stat(src); err2 == nil {
				_ = copyFile(src, dst)
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// API 调用 mihomo REST API。
func (k *Kernel) API(method, path string, body any, timeout time.Duration) (int, any, error) {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	u := "http://" + k.Controller() + path
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, u, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+k.Secret())
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{
		Transport: k.httpClient.Transport,
		Timeout:   timeout,
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("controller 不可达: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if len(raw) == 0 {
		return resp.StatusCode, nil, nil
	}
	var parsed any
	if json.Unmarshal(raw, &parsed) == nil {
		return resp.StatusCode, parsed, nil
	}
	return resp.StatusCode, string(raw), nil
}

func (k *Kernel) Alive() bool {
	k.mu.RLock()
	cmd := k.cmd
	ch := k.exited
	k.mu.RUnlock()
	if cmd == nil || cmd.Process == nil {
		return false
	}
	select {
	case <-ch:
		return false
	default:
		return true
	}
}

func (k *Kernel) PID() int {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.cmd != nil && k.cmd.Process != nil {
		return k.cmd.Process.Pid
	}
	return 0
}

func (k *Kernel) APIReady(timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	st, v, err := k.API("GET", "/version", nil, timeout)
	if err != nil || st != 200 {
		return false
	}
	_, ok := v.(map[string]any)
	return ok
}

// ListNodes 从 /providers/proxies 发现所有启用的订阅节点。
func (k *Kernel) ListNodes() ([]policy.Node, error) {
	st, raw, err := k.API("GET", "/providers/proxies", nil, 10*time.Second)
	if err != nil {
		return nil, err
	}
	r, ok := raw.(map[string]any)
	if st != 200 || !ok {
		return nil, fmt.Errorf("/providers/proxies 失败: %d %v", st, raw)
	}
	subs := map[string]bool{}
	for _, s := range k.Settings.Subs() {
		if util.BoolOr(s, "enabled", true) {
			subs[util.Str(s, "id")] = true
		}
	}
	providers := util.Map(r, "providers")
	var nodes []policy.Node
	seen := map[string]bool{}
	for pname, pv := range providers {
		if !strings.HasPrefix(pname, "sub_") {
			continue
		}
		subID := pname[4:]
		if !subs[subID] {
			continue
		}
		pm, ok := pv.(map[string]any)
		if !ok {
			continue
		}
		for _, pxv := range util.List(pm, "proxies") {
			px, ok := pxv.(map[string]any)
			if !ok {
				continue
			}
			t := util.Str(px, "type")
			if nodeTypesSkip[t] {
				continue
			}
			name := strings.TrimSpace(util.Str(px, "name"))
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			nodes = append(nodes, policy.Node{
				Name:  name,
				Type:  t,
				Sub:   subID,
				Shell: ShellID(subID, name),
			})
		}
	}
	return nodes, nil
}

func (k *Kernel) ProviderInfo() map[string]map[string]any {
	out := map[string]map[string]any{}
	st, raw, err := k.API("GET", "/providers/proxies", nil, 10*time.Second)
	if err != nil || st != 200 {
		return out
	}
	r, ok := raw.(map[string]any)
	if !ok {
		return out
	}
	for pname, pv := range util.Map(r, "providers") {
		if !strings.HasPrefix(pname, "sub_") {
			continue
		}
		if pm, ok := pv.(map[string]any); ok {
			out[pname[4:]] = map[string]any{
				"count":       len(util.List(pm, "proxies")),
				"updatedAt":   pm["updatedAt"],
				"vehicleType": pm["vehicleType"],
			}
		}
	}
	return out
}

// Render 按 plan 渲染 mihomo YAML 配置。
func (k *Kernel) Render(plan *policy.Plan) string {
	ks := k.Settings.Kernel()
	ps := k.Settings.Policy()
	mode := util.StrOr(ks, "mode", "rule")
	if mode != "rule" && mode != "global" && mode != "direct" {
		mode = "rule"
	}
	hcInterval := util.IntOr(ps, "healthCheckIntervalSec", 60)

	cfg := yaml.NewOM()
	allowLan := util.BoolOr(ks, "allowLan", false)
	bindAddr := "127.0.0.1"
	if allowLan {
		bindAddr = "*"
	}
	cfg.Set("mixed-port", util.IntOr(ks, "mixedPort", 7899))
	cfg.Set("allow-lan", allowLan)
	cfg.Set("bind-address", bindAddr)
	cfg.Set("mode", mode)
	cfg.Set("log-level", util.StrOr(ks, "logLevel", "info"))
	cfg.Set("ipv6", false)
	cfg.Set("external-controller", util.StrOr(ks, "controller", "127.0.0.1:9791"))
	cfg.Set("secret", util.Str(ks, "secret"))
	cfg.Set("unified-delay", true)
	cfg.Set("tcp-concurrent", true)
	cfg.Set("find-process-mode", "always")
	cfg.Set("geodata-mode", false)
	cfg.Set("geo-auto-update", false)
	cfg.Set("profile", yaml.Obj("store-selected", true, "store-fake-ip", true))

	tunEnable := util.BoolOr(ks, "tun", false) && mode != "direct"
	cfg.Set("tun", yaml.Obj(
		"enable", tunEnable,
		"stack", util.StrOr(ks, "tunStack", "mixed"),
		"device", platform.DefaultTunDevice(),
		"auto-route", true,
		"auto-redirect", false,
		"auto-detect-interface", true,
		"strict-route", false,
		"dns-hijack", []any{"any:53", "tcp://any:53"},
		"mtu", 1500,
	))

	dnsCfg := k.Settings.DNS()
	enhMode := util.StrOr(dnsCfg, "enhancedMode", "fake-ip")
	if enhMode != "fake-ip" && enhMode != "redir-host" {
		enhMode = "fake-ip"
	}
	leakProtect := util.BoolOr(dnsCfg, "leakProtect", true)
	cnNS := toAnyStrSlice(dnsCfg["cnNameserver"], []string{"https://dns.alidns.com/dns-query", "https://doh.pub/dns-query"})
	proxyNS := toAnyStrSlice(dnsCfg["proxyNameserver"], []string{"https://dns.cloudflare.com/dns-query", "https://dns.google/dns-query"})
	proxyNSWithTag := make([]any, 0, len(proxyNS))
	for _, it := range proxyNS {
		s := fmt.Sprint(it)
		if !strings.Contains(s, "#") {
			s += "#" + ProxyGroup
		}
		proxyNSWithTag = append(proxyNSWithTag, s)
	}
	dnsObj := yaml.Obj(
		"enable", true,
		"ipv6", false,
		"enhanced-mode", enhMode,
		"fake-ip-range", "198.18.0.1/16",
		"fake-ip-filter", []any{
			"*.lan", "*.local", "*.msftconnecttest.com", "*.msftncsi.com",
			"time.*.com", "ntp.*.com", "+.market.xiaomi.com", "+.stun.*.*",
			"+.xboxlive.com", "localhost.ptlogin2.qq.com", "*.battlenet.com",
			"*.qq.com", "*.weixin.qq.com", "*.tencent.com", "+.douyin.com",
			"+.bytedance.com", "+.pinduoduo.com",
		},
		"default-nameserver", []any{"223.5.5.5", "119.29.29.29"},
		"nameserver", cnNS,
		"proxy-server-nameserver", cnNS,
	)
	if leakProtect {
		dnsObj.Set("respect-rules", true)
		dnsObj.Set("fallback", proxyNSWithTag)
		dnsObj.Set("fallback-filter", yaml.Obj("geoip", true, "geoip-code", "CN", "ipcidr", []any{"240.0.0.0/4"}))
		dnsObj.Set("nameserver-policy", yaml.Obj(
			"geosite:cn", []any{"223.5.5.5", "119.29.29.29"},
			"geosite:geolocation-!cn", proxyNSWithTag,
		))
	} else {
		dnsObj.Set("nameserver-policy", yaml.Obj(
			"geosite:cn", []any{"223.5.5.5", "119.29.29.29"},
		))
	}
	cfg.Set("dns", dnsObj)

	// 订阅 provider
	providers := yaml.NewOM()
	var allSubs []any
	for _, s := range k.Settings.Subs() {
		if !util.BoolOr(s, "enabled", true) {
			continue
		}
		sid := util.Str(s, "id")
		pid := "sub_" + sid
		allSubs = append(allSubs, pid)
		hc := yaml.Obj("enable", true, "url", HealthURL, "interval", hcInterval, "lazy", true)
		if util.Str(s, "type") == "file" {
			dst := filepath.Join(k.Home, "providers", pid+".yaml")
			src, err := filepath.Abs(util.Str(s, "path"))
			if err == nil && src != dst {
				srcInfo, err1 := os.Stat(src)
				dstInfo, err2 := os.Stat(dst)
				if err1 == nil && (err2 != nil || srcInfo.ModTime() != dstInfo.ModTime() || srcInfo.Size() != dstInfo.Size()) {
					_ = os.MkdirAll(filepath.Dir(dst), 0o755)
					_ = copyFile(src, dst)
				}
			}
			providers.Set(pid, yaml.Obj("type", "file", "path", "./providers/"+pid+".yaml", "health-check", hc))
		} else {
			providers.Set(pid, yaml.Obj(
				"type", "http",
				"url", util.Str(s, "url"),
				"interval", 3600,
				"path", "./providers/"+pid+".yaml",
				"proxy", ProxyGroup,
				"header", yaml.Obj("User-Agent", []any{"clash.meta"}),
				"health-check", hc,
			))
		}
	}

	// 代理组：PROXY → 地区 fallback → 节点壳组
	var groups []any
	var proxyMembers []any
	var shellKeys []string
	if plan != nil {
		for _, iso := range plan.Order {
			if len(plan.Regions[iso]) > 0 {
				proxyMembers = append(proxyMembers, RegionGroup(iso))
			}
		}
		for sh := range plan.Nodes {
			shellKeys = append(shellKeys, sh)
		}
		sort.Strings(shellKeys)
		for _, sh := range shellKeys {
			proxyMembers = append(proxyMembers, sh)
		}
	}
	proxyMembers = append(proxyMembers, "DIRECT")
	groups = append(groups, yaml.Obj("name", ProxyGroup, "type", "select", "proxies", proxyMembers))

	// 分场景出口组（AI / STREAMING / DEV）
	scenarios := k.Settings.Scenarios()
	scenarioDefs := []struct {
		key   string
		group string
	}{
		{"ai", "AI"},
		{"streaming", "STREAMING"},
		{"dev", "DEV"},
	}
	enabledScenarios := map[string]bool{}
	for _, sc := range scenarioDefs {
		sm := util.Map(scenarios, sc.key)
		if !util.BoolOr(sm, "enabled", false) {
			continue
		}
		enabledScenarios[sc.group] = true
		var members []any
		modeSc := util.StrOr(sm, "mode", "region")
		wantNode := util.Str(sm, "node")
		wantReg := strings.ToUpper(util.Str(sm, "region"))
		if plan != nil {
			if modeSc == "manual" && wantNode != "" {
				if _, ok := plan.Nodes[wantNode]; ok {
					members = append(members, wantNode)
				}
			} else if wantReg != "" && len(plan.Regions[wantReg]) > 0 {
				members = append(members, RegionGroup(wantReg))
			}
		}
		members = append(members, ProxyGroup)
		if plan != nil {
			for _, iso := range plan.Order {
				rg := RegionGroup(iso)
				if len(plan.Regions[iso]) > 0 && (len(members) == 0 || members[0] != rg) {
					members = append(members, rg)
				}
			}
		}
		members = append(members, "DIRECT")
		groups = append(groups, yaml.Obj("name", sc.group, "type", "select", "proxies", members))
	}

	if len(shellKeys) > 0 {
		probeList := make([]any, len(shellKeys))
		for i, sh := range shellKeys {
			probeList[i] = sh
		}
		groups = append(groups, yaml.Obj("name", ProbeGroup, "type", "select", "proxies", probeList))
	}

	if plan != nil {
		for _, iso := range plan.Order {
			members := plan.Regions[iso]
			if len(members) == 0 {
				continue
			}
			ml := make([]any, len(members))
			for i, m := range members {
				ml[i] = m
			}
			groups = append(groups, yaml.Obj(
				"name", RegionGroup(iso),
				"type", "fallback",
				"proxies", ml,
				"url", HealthURL,
				"interval", hcInterval,
				"lazy", false,
				"tolerance", 0,
				"timeout", 5000,
				"max-failed-times", 3,
			))
		}
		for _, sh := range shellKeys {
			n := plan.Nodes[sh]
			groups = append(groups, yaml.Obj(
				"name", sh,
				"type", "select",
				"use", allSubs,
				"filter", "^"+RE2Escape(n.Name)+"$",
			))
		}
	}
	cfg.Set("proxy-providers", providers)
	cfg.Set("proxy-groups", groups)

	// 自定义 rule-providers
	ruleProvs := k.Settings.RuleProviders()
	if len(ruleProvs) > 0 {
		rpMap := yaml.NewOM()
		for _, rp := range ruleProvs {
			if !util.BoolOr(rp, "enabled", true) {
				continue
			}
			rpid := util.Str(rp, "id")
			rurl := util.Str(rp, "url")
			if rpid == "" || rurl == "" {
				continue
			}
			beh := util.StrOr(rp, "behavior", "domain")
			if beh != "domain" && beh != "ipcidr" && beh != "classical" {
				beh = "domain"
			}
			rpMap.Set("rp_"+rpid, yaml.Obj(
				"type", "http",
				"behavior", beh,
				"url", rurl,
				"path", "./rules/rp_"+rpid+".yaml",
				"interval", 86400,
				"proxy", ProxyGroup,
			))
		}
		if len(rpMap.Keys) > 0 {
			cfg.Set("rule-providers", rpMap)
		}
	}

	// 监听器
	listeners := []any{
		yaml.Obj("name", "probe-in", "type", "mixed", "port", util.IntOr(ks, "probePort", 7898), "listen", "127.0.0.1", "proxy", ProbeGroup),
	}
	cfg.Set("listeners", listeners)

	// 规则优先级：防环 → 自定义规则 → 自定义规则集 → 内置预设(去广告/场景分流/AI/内网/国内) → 兜底 MATCH
	presets := k.Settings.RulePresets()
	adBlock := util.BoolOr(presets, "adBlock", false)
	cnDirect := util.BoolOr(presets, "cnDirect", true)
	lanDirect := util.BoolOr(presets, "lanDirect", true)
	aiProxy := util.BoolOr(presets, "aiProxy", true)

	ruleList := []any{
		"PROCESS-NAME,mihomo.exe,DIRECT",
		"PROCESS-NAME,mihomo,DIRECT",
	}
	for _, r := range rules.Render(k.Settings.CustomRules()) {
		// 跳过引用了未启用场景组的自定义规则，避免内核启动报错
		if usesDisabledScenario(r, enabledScenarios) {
			continue
		}
		ruleList = append(ruleList, r)
	}
	for _, rp := range ruleProvs {
		if !util.BoolOr(rp, "enabled", true) {
			continue
		}
		rpid := util.Str(rp, "id")
		if rpid == "" || util.Str(rp, "url") == "" {
			continue
		}
		tgt := strings.ToUpper(util.StrOr(rp, "target", "PROXY"))
		if tgt != "DIRECT" && tgt != "PROXY" && tgt != "REJECT" && !enabledScenarios[tgt] {
			tgt = "PROXY"
		}
		ruleList = append(ruleList, fmt.Sprintf("RULE-SET,rp_%s,%s", rpid, tgt))
	}
	if adBlock {
		ruleList = append(ruleList, "GEOSITE,category-ads-all,REJECT")
	}
	if enabledScenarios["AI"] {
		ruleList = append(ruleList,
			"DOMAIN-SUFFIX,openai.com,AI",
			"DOMAIN-SUFFIX,chatgpt.com,AI",
			"DOMAIN-SUFFIX,oaistatic.com,AI",
			"DOMAIN-SUFFIX,oaiusercontent.com,AI",
			"DOMAIN-SUFFIX,anthropic.com,AI",
			"DOMAIN-SUFFIX,claude.ai,AI",
			"DOMAIN-SUFFIX,googleapis.com,AI",
			"DOMAIN-SUFFIX,generativelanguage.googleapis.com,AI",
			"DOMAIN-SUFFIX,aistudio.google.com,AI",
			"DOMAIN-SUFFIX,gemini.google.com,AI",
			"DOMAIN-SUFFIX,perplexity.ai,AI",
			"DOMAIN-SUFFIX,x.ai,AI",
		)
	} else if aiProxy {
		ruleList = append(ruleList,
			"DOMAIN-SUFFIX,googleapis.com,PROXY",
			"DOMAIN-SUFFIX,anthropic.com,PROXY",
			"DOMAIN-SUFFIX,openai.com,PROXY",
			"DOMAIN-SUFFIX,claude.ai,PROXY",
		)
	}
	if enabledScenarios["STREAMING"] {
		ruleList = append(ruleList,
			"DOMAIN-SUFFIX,netflix.com,STREAMING",
			"DOMAIN-SUFFIX,nflxvideo.net,STREAMING",
			"DOMAIN-SUFFIX,disneyplus.com,STREAMING",
			"DOMAIN-SUFFIX,youtube.com,STREAMING",
			"DOMAIN-SUFFIX,googlevideo.com,STREAMING",
			"DOMAIN-SUFFIX,spotify.com,STREAMING",
			"DOMAIN-SUFFIX,tiktok.com,STREAMING",
			"DOMAIN-SUFFIX,twitch.tv,STREAMING",
		)
	}
	if enabledScenarios["DEV"] {
		ruleList = append(ruleList,
			"DOMAIN-SUFFIX,github.com,DEV",
			"DOMAIN-SUFFIX,githubusercontent.com,DEV",
			"DOMAIN-SUFFIX,githubassets.com,DEV",
			"DOMAIN-SUFFIX,docker.io,DEV",
			"DOMAIN-SUFFIX,docker.com,DEV",
			"DOMAIN-SUFFIX,npmjs.org,DEV",
			"DOMAIN-SUFFIX,pypi.org,DEV",
			"DOMAIN-SUFFIX,golang.org,DEV",
			"DOMAIN-SUFFIX,pkg.go.dev,DEV",
		)
	}
	if lanDirect {
		ruleList = append(ruleList,
			"GEOSITE,private,DIRECT",
			"GEOIP,private,DIRECT,no-resolve",
		)
	}
	if cnDirect {
		ruleList = append(ruleList,
			"GEOSITE,cn,DIRECT",
			"GEOIP,CN,DIRECT",
		)
	}
	ruleList = append(ruleList, "MATCH,PROXY")
	cfg.Set("rules", ruleList)

	rendered := yaml.Marshal(cfg)
	k.mu.Lock()
	k.CurrentConfig = rendered
	k.mu.Unlock()
	return rendered
}

// Start 启动 mihomo 子进程并等待 API / providers / TUN 就绪。
func (k *Kernel) Start() error {
	k.mu.Lock()
	if k.cmd != nil && k.cmd.Process != nil {
		select {
		case <-k.exited:
		default:
			k.mu.Unlock()
			return nil
		}
	}
	if _, err := os.Stat(k.Bin); err != nil {
		k.mu.Unlock()
		return fmt.Errorf("内核不存在: %s", k.Bin)
	}
	if err := k.EnsureHome(); err != nil {
		k.mu.Unlock()
		return err
	}
	if k.CurrentConfig == "" {
		placeholder := yaml.Obj(
			"mixed-port", k.Settings.KernelInt("mixedPort", 7899),
			"external-controller", k.Controller(),
			"secret", k.Secret(),
			"mode", "rule",
			"log-level", "info",
			"proxy-groups", []any{yaml.Obj("name", ProxyGroup, "type", "select", "proxies", []any{"DIRECT"})},
			"rules", []any{"MATCH,DIRECT"},
		)
		k.CurrentConfig = yaml.Marshal(placeholder)
	}
	if err := os.WriteFile(k.ConfigPath, []byte(k.CurrentConfig), 0o644); err != nil {
		k.mu.Unlock()
		return err
	}
	lf, err := os.OpenFile(filepath.Join(k.Home, "kernel.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		k.mu.Unlock()
		return err
	}
	_, _ = fmt.Fprintf(lf, "\n===== ladder start %s =====\n", time.Now().Format("2006-01-02 15:04:05"))

	cmd := exec.Command(k.Bin, "-d", k.Home, "-f", k.ConfigPath)
	cmd.Dir = k.Home
	cmd.Stdout = lf
	cmd.Stderr = lf
	platform.ConfigureKernelCmd(cmd)
	if err := cmd.Start(); err != nil {
		lf.Close()
		k.mu.Unlock()
		return fmt.Errorf("启动内核失败: %w", err)
	}
	ch := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(ch)
	}()
	k.cmd = cmd
	k.exited = ch
	k.logFile = lf
	k.unbindParent = platform.BindKernelToParent(cmd.Process.Pid)
	k.mu.Unlock()

	deadline := time.Now().Add(20 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		if !k.Alive() {
			tail := k.KernelLogTail(8)
			k.mu.Lock()
			k.LastError = tail
			k.mu.Unlock()
			n := len(tail)
			if n > 3 {
				tail = tail[n-3:]
			}
			return fmt.Errorf("内核启动即退出: %s", strings.Join(tail, " | "))
		}
		if k.APIReady(1500 * time.Millisecond) {
			ready = true
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if !ready {
		k.Stop("API 未就绪")
		return fmt.Errorf("内核 API 20s 内未就绪")
	}

	k.mu.Lock()
	k.StartedAt = time.Now().Unix()
	k.LastError = nil
	k.mu.Unlock()

	if st, v, err := k.API("GET", "/version", nil, 5*time.Second); err == nil && st == 200 {
		if vm, ok := v.(map[string]any); ok {
			k.mu.Lock()
			k.Version = util.Str(vm, "version")
			k.mu.Unlock()
		}
	}
	k.WaitProviders(25 * time.Second)
	if k.Settings.KernelBool("tun", false) && k.Settings.KernelStr("mode", "rule") != "direct" {
		if !k.WaitTun(35 * time.Second) {
			log.Printf("WARNING ladder.kernel: 内核已启动但 TUN 在 35s 内未就绪")
		}
	}
	log.Printf("INFO ladder.kernel: 内核已启动 pid=%d version=%s", k.PID(), k.Version)
	return nil
}

func (k *Kernel) WaitTun(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ts := k.TunState(); util.BoolOr(ts, "tun", false) {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

func (k *Kernel) WaitProviders(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if len(k.Settings.Subs()) == 0 {
			return true
		}
		info := k.ProviderInfo()
		if len(info) > 0 {
			allOK := true
			for _, v := range info {
				if util.IntOr(v, "count", 0) <= 0 {
					allOK = false
					break
				}
			}
			if allOK {
				return true
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

func (k *Kernel) Stop(reason string) {
	k.mu.Lock()
	cmd := k.cmd
	ch := k.exited
	unbind := k.unbindParent
	lf := k.logFile
	k.cmd = nil
	k.exited = nil
	k.unbindParent = nil
	k.logFile = nil
	k.StartedAt = 0
	k.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			if ch != nil {
				select {
				case <-ch:
				case <-time.After(2 * time.Second):
				}
			}
		}
		log.Printf("INFO ladder.kernel: 内核已停止 %s", reason)
	}
	if unbind != nil {
		unbind()
	}
	if lf != nil {
		_ = lf.Close()
	}
}

func (k *Kernel) Restart(reason string) error {
	k.Stop(reason)
	time.Sleep(time.Second)
	return k.Start()
}

func (k *Kernel) Reload(plan *policy.Plan) error {
	if !k.Alive() {
		return fmt.Errorf("内核未运行")
	}
	yamlText := k.Render(plan)
	st, r, err := k.API("PUT", "/configs?force=true", map[string]any{"payload": yamlText}, 30*time.Second)
	if err != nil {
		return err
	}
	if st != 200 && st != 204 {
		return fmt.Errorf("热重载失败 %d: %v", st, r)
	}
	_ = os.WriteFile(k.ConfigPath, []byte(yamlText), 0o644)
	log.Printf("INFO ladder.kernel: 配置已热重载（%d 字节）", len(yamlText))
	return nil
}

func (k *Kernel) ApplySelection(group string) bool {
	st, _, err := k.API("PUT", "/proxies/"+ProxyGroup, map[string]any{"name": group}, 10*time.Second)
	return err == nil && (st == 200 || st == 204)
}

func (k *Kernel) SelectProbe(shell string) bool {
	st, _, err := k.API("PUT", "/proxies/"+ProbeGroup, map[string]any{"name": shell}, 10*time.Second)
	return err == nil && (st == 200 || st == 204)
}

func (k *Kernel) SetMode(mode string) (string, error) {
	if mode != "rule" && mode != "global" && mode != "direct" {
		return "", fmt.Errorf("未知模式 %s", mode)
	}
	st, r, err := k.API("PATCH", "/configs", map[string]any{"mode": mode}, 10*time.Second)
	if err != nil {
		return "", err
	}
	if st != 200 && st != 204 {
		return "", fmt.Errorf("切换模式失败 %d: %v", st, r)
	}
	if mode == "global" {
		_, _, _ = k.API("PUT", "/proxies/GLOBAL", map[string]any{"name": ProxyGroup}, 10*time.Second)
	}
	if m := util.Str(k.TunState(), "mode"); m != "" {
		return m, nil
	}
	return mode, nil
}

func (k *Kernel) Connections() (map[string]any, error) {
	st, r, err := k.API("GET", "/connections", nil, 5*time.Second)
	if err != nil {
		return nil, err
	}
	m, ok := r.(map[string]any)
	if st != 200 || !ok {
		return nil, fmt.Errorf("/connections 失败: %d %v", st, r)
	}
	return m, nil
}

// CloseConnection 断开单条活跃连接。
func (k *Kernel) CloseConnection(id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("连接 ID 不能为空")
	}
	st, r, err := k.API("DELETE", "/connections/"+url.PathEscape(id), nil, 5*time.Second)
	if err != nil {
		return err
	}
	if st != 200 && st != 204 {
		return fmt.Errorf("断开连接失败 %d: %v", st, r)
	}
	return nil
}

// CloseAllConnections 断开全部活跃连接。
func (k *Kernel) CloseAllConnections() error {
	st, r, err := k.API("DELETE", "/connections", nil, 5*time.Second)
	if err != nil {
		return err
	}
	if st != 200 && st != 204 {
		return fmt.Errorf("断开全部连接失败 %d: %v", st, r)
	}
	return nil
}

// FlushDNS 清空 mihomo Fake-IP 与 DNS 缓存。
func (k *Kernel) FlushDNS() map[string]any {
	if !k.Alive() {
		return map[string]any{"ok": false, "message": "内核未运行"}
	}
	st1, _, err1 := k.API("POST", "/cache/fakeip/flush", nil, 5*time.Second)
	st2, _, err2 := k.API("POST", "/cache/dns/flush", nil, 5*time.Second)
	fakeOK := err1 == nil && (st1 == 200 || st1 == 204)
	dnsOK := err2 == nil && (st2 == 200 || st2 == 204)
	return map[string]any{
		"ok":      fakeOK || dnsOK,
		"fakeip":  fakeOK,
		"dns":     dnsOK,
		"message": fmt.Sprintf("Fake-IP 缓存=%v · DNS 缓存=%v", fakeOK, dnsOK),
	}
}

// CheckAndHealPorts 检查混合口/探测口/控制口是否被其他进程占用；冲突时自动顺延至可用端口。
func (k *Kernel) CheckAndHealPorts() []string {
	if k.Alive() {
		return nil
	}
	var notes []string
	used := map[int]bool{}

	pickFree := func(host string, want int) (int, bool) {
		if want < 1024 || want > 65500 {
			want = 7899
		}
		if !used[want] && isPortFree(host, want) {
			used[want] = true
			return want, false
		}
		for p := want + 1; p <= want+60 && p <= 65530; p++ {
			if !used[p] && isPortFree(host, p) {
				used[p] = true
				return p, true
			}
		}
		used[want] = true
		return want, false
	}

	patch := map[string]any{}
	mixed := k.Settings.KernelInt("mixedPort", 7899)
	if got, changed := pickFree("127.0.0.1", mixed); changed {
		patch["mixedPort"] = got
		notes = append(notes, fmt.Sprintf("混合端口 %d 被占用，已自动顺延至 %d", mixed, got))
	}
	probeP := k.Settings.KernelInt("probePort", 7898)
	if got, changed := pickFree("127.0.0.1", probeP); changed {
		patch["probePort"] = got
		notes = append(notes, fmt.Sprintf("探测端口 %d 被占用，已自动顺延至 %d", probeP, got))
	}
	ctrl := k.Controller()
	host, portStr, err := net.SplitHostPort(ctrl)
	if err == nil {
		if cp, err2 := strconv.Atoi(portStr); err2 == nil {
			if got, changed := pickFree(host, cp); changed {
				patch["controller"] = net.JoinHostPort(host, strconv.Itoa(got))
				notes = append(notes, fmt.Sprintf("控制端口 %d 被占用，已自动顺延至 %d", cp, got))
			}
		}
	}
	if len(patch) > 0 {
		k.Settings.Update(map[string]any{"kernel": patch})
	}
	return notes
}

func isPortFree(host string, port int) bool {
	if host == "" || host == "*" {
		host = "127.0.0.1"
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// GeoDataStatus 返回内置 GeoData 文件状态（大小、更新时间）。
func (k *Kernel) GeoDataStatus() []map[string]any {
	out := make([]map[string]any, 0, len(geoFiles))
	for _, f := range geoFiles {
		p := filepath.Join(k.Home, f)
		info, err := os.Stat(p)
		if err != nil {
			p2 := filepath.Join(k.Geo, f)
			info, err = os.Stat(p2)
			if err == nil {
				p = p2
			}
		}
		item := map[string]any{"name": f, "exists": err == nil}
		if err == nil {
			item["size"] = info.Size()
			item["updatedAt"] = info.ModTime().Unix()
			item["path"] = p
		}
		out = append(out, item)
	}
	return out
}

func toAnyStrSlice(v any, def []string) []any {
	var out []any
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			if s := strings.TrimSpace(fmt.Sprint(it)); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		for _, s := range x {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	if len(out) == 0 {
		for _, s := range def {
			out = append(out, s)
		}
	}
	return out
}

func usesDisabledScenario(rule string, enabled map[string]bool) bool {
	parts := strings.Split(rule, ",")
	for _, p := range parts {
		u := strings.ToUpper(strings.TrimSpace(p))
		if (u == "AI" || u == "STREAMING" || u == "DEV") && !enabled[u] {
			return true
		}
	}
	return false
}

func (k *Kernel) ProxyState() map[string]map[string]any {
	out := map[string]map[string]any{}
	st, r, err := k.API("GET", "/proxies", nil, 5*time.Second)
	if err != nil || st != 200 {
		return out
	}
	m, ok := r.(map[string]any)
	if !ok {
		return out
	}
	for name, pv := range util.Map(m, "proxies") {
		if strings.HasPrefix(name, RegionPrefix) || name == ProxyGroup || name == ProbeGroup {
			if pm, ok := pv.(map[string]any); ok {
				out[name] = map[string]any{"now": pm["now"], "type": pm["type"], "all": pm["all"]}
			}
		}
	}
	return out
}

func (k *Kernel) TunState() map[string]any {
	st, r, err := k.API("GET", "/configs", nil, 5*time.Second)
	if err != nil || st != 200 {
		return map[string]any{}
	}
	m, ok := r.(map[string]any)
	if !ok {
		return map[string]any{}
	}
	tun := util.Map(m, "tun")
	return map[string]any{
		"tun":  util.BoolOr(tun, "enable", false),
		"mode": util.Str(m, "mode"),
	}
}

func (k *Kernel) Delay(name string, timeoutMS int) *int {
	if timeoutMS <= 0 {
		timeoutMS = 5000
	}
	q := url.Values{}
	q.Set("timeout", fmt.Sprint(timeoutMS))
	q.Set("url", HealthURL)
	path := fmt.Sprintf("/proxies/%s/delay?%s", url.PathEscape(name), q.Encode())
	st, r, err := k.API("GET", path, nil, time.Duration(timeoutMS)*time.Millisecond+2*time.Second)
	if err != nil || st != 200 {
		return nil
	}
	if m, ok := r.(map[string]any); ok {
		if d, ok := util.Int(m, "delay"); ok {
			return &d
		}
	}
	return nil
}

func (k *Kernel) KernelLogTail(n int) []string {
	if n <= 0 {
		n = 20
	}
	b, err := os.ReadFile(filepath.Join(k.Home, "kernel.log"))
	if err != nil {
		return []string{}
	}
	lines := strings.Split(strings.TrimRight(string(b), "\r\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], "\r")
	}
	return lines
}
