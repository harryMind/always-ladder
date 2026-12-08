// Package probe 探测：延迟、出口画像、AI 三探针（Google / Codex / Claude）、纯净度与外部情报。
package probe

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ladder/internal/config"
	"ladder/internal/history"
	"ladder/internal/kernel"
	"ladder/internal/policy"
	"ladder/internal/regions"
	"ladder/internal/util"
)

const (
	IPAPIURL    = "http://ip-api.com/json/?fields=status,country,countryCode,regionName,city,isp,org,as,proxy,hosting,mobile,query,timezone,offset"
	IPAPIByIP   = "http://ip-api.com/json/%s?fields=status,country,countryCode,regionName,city,isp,org,as,proxy,hosting,mobile,query,timezone,offset"
	CFTraceURL  = "https://www.cloudflare.com/cdn-cgi/trace"
	CFMetaURL   = "https://speed.cloudflare.com/meta"
	GoogleProbe = "https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"
	CodexProbe  = "https://api.openai.com/v1/models"
	ClaudeProbe = "https://api.anthropic.com/v1/models"
	BashWSURL   = "https://bash.ws/dnsleak/test/%s"
	CNEchoURL   = "https://myip.ipip.net"
	ProxyCheck  = "https://proxycheck.io/v2/%s?vpn=1&risk=1&asn=1"
)

var (
	classKeys = []string{"alive", "google", "codex", "claude", "hosting", "proxy", "countryCode", "latencyMs", "tzMismatch", "relayMs"}
	ipv4Re    = regexp.MustCompile(`(\d+\.\d+\.\d+\.\d+)`)
	cnDNSHint = []string{"alidns", "doh.pub", "223.5.5.5", "119.29.29.29", "dnspod"}
	nsBlockRe = regexp.MustCompile(`\n  nameserver:\n((?:    - .+\n)+)`)
	nsItemRe  = regexp.MustCompile(`- (.+)`)
)

// Fetch 显式控制代理：port=0 直连（TUN 下透明分流），port>0 经本地监听口。返回 (status, body, ms)。
func Fetch(rawURL string, port int, method string, timeout time.Duration, body []byte, headers map[string]string) (int, string, int) {
	if method == "" {
		method = "GET"
	}
	if timeout <= 0 {
		timeout = 6 * time.Second
	}
	tr := &http.Transport{Proxy: nil}
	if port > 0 {
		pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
		tr.Proxy = http.ProxyURL(pu)
	}
	client := &http.Client{Transport: tr, Timeout: timeout}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, rawURL, reader)
	if err != nil {
		return 0, err.Error(), 0
	}
	req.Header.Set("User-Agent", "ladder-probe/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	t0 := time.Now()
	resp, err := client.Do(req)
	ms := int(time.Since(t0).Milliseconds())
	if err != nil {
		msg := err.Error()
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return 0, msg, ms
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, string(b), ms
}

func ClassifyAI(status int) string {
	switch status {
	case 200, 401, 404:
		return "ok"
	case 400, 403:
		return "blocked"
	default:
		return "error"
	}
}

func DeviceUTCOffset() int {
	_, off := time.Now().Zone()
	return off
}

func TZOffsetOf(iana string) *int {
	if iana == "" {
		return nil
	}
	loc, err := time.LoadLocation(iana)
	if err != nil {
		return nil
	}
	_, off := time.Now().In(loc).Zone()
	return &off
}

func TCPRTTMS(host string, port int, timeout time.Duration) *int {
	if host == "" || port <= 0 {
		return nil
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	t0 := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return nil
	}
	conn.Close()
	ms := int(time.Since(t0).Milliseconds())
	return &ms
}

func NodeAddr(dataDir, subID, name string) (string, int) {
	if subID == "" || name == "" {
		return "", 0
	}
	p := filepath.Join(dataDir, "runtime", "providers", "sub_"+subID+".yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		return "", 0
	}
	txt := string(b)
	rx, err := regexp.Compile(`name:\s*['"]?` + regexp.QuoteMeta(name) + `['"]?[\s,]`)
	if err != nil {
		return "", 0
	}
	loc := rx.FindStringIndex(txt)
	if loc == nil {
		return "", 0
	}
	end := loc[1] + 600
	if end > len(txt) {
		end = len(txt)
	}
	seg := txt[loc[1]:end]
	sRe := regexp.MustCompile(`server:\s*([^,\s}]+)`)
	pRe := regexp.MustCompile(`port:\s*(\d+)`)
	var srv string
	var prt int
	if m := sRe.FindStringSubmatch(seg); len(m) > 1 {
		srv = strings.Trim(m[1], `"'`)
	}
	if m := pRe.FindStringSubmatch(seg); len(m) > 1 {
		prt, _ = strconv.Atoi(m[1])
	}
	return srv, prt
}

// ScoreBreakdown 返回纯净度综合分（10~100）及逐项扣分明细。
func ScoreBreakdown(geo, audit, rep map[string]any) (int, []map[string]any) {
	s := 100
	items := make([]map[string]any, 0, 6)

	if h, ok := util.Bool(geo, "hosting"); ok {
		if h {
			s -= 60
			items = append(items, map[string]any{"key": "hosting", "label": "机房 / 数据中心 IP", "delta": -60, "status": "warn", "detail": "属托管/云服务网络，非家庭宽带"})
		} else {
			items = append(items, map[string]any{"key": "hosting", "label": "机房 / 数据中心 IP", "delta": 0, "status": "ok", "detail": "非机房网络（家宽/移动）"})
		}
	} else {
		items = append(items, map[string]any{"key": "hosting", "label": "机房 / 数据中心 IP", "delta": 0, "status": "mut", "detail": "未判定"})
	}

	geoProxy, hasGeoProxy := util.Bool(geo, "proxy")
	repProxy := rep != nil && util.BoolOr(rep, "proxy", false)
	if hasGeoProxy && geoProxy {
		s -= 30
		items = append(items, map[string]any{"key": "proxy", "label": "代理 / VPN 标记", "delta": -30, "status": "warn", "detail": "ip-api 标记为公开代理/VPN 出口"})
	} else if repProxy {
		s -= 30
		items = append(items, map[string]any{"key": "proxy", "label": "代理 / VPN 标记", "delta": -30, "status": "warn", "detail": fmt.Sprintf("proxycheck 标记为 %s", util.StrOr(rep, "type", "VPN/代理"))})
	} else if hasGeoProxy || rep != nil {
		items = append(items, map[string]any{"key": "proxy", "label": "代理 / VPN 标记", "delta": 0, "status": "ok", "detail": "未命中公开代理/VPN 标记"})
	} else {
		items = append(items, map[string]any{"key": "proxy", "label": "代理 / VPN 标记", "delta": 0, "status": "mut", "detail": "未判定"})
	}

	if rep != nil && util.Str(rep, "type") == "TOR" {
		s -= 40
		items = append(items, map[string]any{"key": "tor", "label": "TOR 出口节点", "delta": -40, "status": "bad", "detail": "命中 TOR 匿名出口"})
	}

	if rep != nil {
		if r, ok := util.Int(rep, "risk"); ok {
			if r > 66 {
				s -= 20
				items = append(items, map[string]any{"key": "extRisk", "label": "外部风险情报 (proxycheck)", "delta": -20, "status": "bad", "detail": fmt.Sprintf("风险值 %d/100（高危 >66）", r)})
			} else if r >= 34 {
				s -= 10
				items = append(items, map[string]any{"key": "extRisk", "label": "外部风险情报 (proxycheck)", "delta": -10, "status": "warn", "detail": fmt.Sprintf("风险值 %d/100（偏高 34–66）", r)})
			} else {
				items = append(items, map[string]any{"key": "extRisk", "label": "外部风险情报 (proxycheck)", "delta": 0, "status": "ok", "detail": fmt.Sprintf("风险值 %d/100（低风险）", r)})
			}
		}
	}

	if audit != nil {
		if tz, ok := util.Bool(audit, "tzMismatch"); ok {
			if tz {
				s -= 10
				items = append(items, map[string]any{"key": "tz", "label": "IP 时区 ↔ 系统时区", "delta": -10, "status": "warn", "detail": "IP 时区与本机时区不一致"})
			} else {
				items = append(items, map[string]any{"key": "tz", "label": "IP 时区 ↔ 系统时区", "delta": 0, "status": "ok", "detail": "时区一致"})
			}
		}
		if relay, ok := util.Int(audit, "relayMs"); ok {
			if relay > 120 {
				s -= 10
				items = append(items, map[string]any{"key": "relay", "label": "中转延迟特征", "delta": -10, "status": "warn", "detail": fmt.Sprintf("中转段 %d ms（>120ms）", relay)})
			} else {
				items = append(items, map[string]any{"key": "relay", "label": "中转延迟特征", "delta": 0, "status": "ok", "detail": fmt.Sprintf("中转段 %d ms（正常）", relay)})
			}
		}
	}

	if s < 10 {
		s = 10
	}
	return s, items
}

func RiskScore(geo, audit, rep map[string]any) int {
	s, _ := ScoreBreakdown(geo, audit, rep)
	return s
}

func ExitAudit(port int) map[string]any {
	st, body, ms := Fetch(CFMetaURL, port, "GET", 8*time.Second, nil, nil)
	if st != 200 {
		return nil
	}
	var j map[string]any
	if json.Unmarshal([]byte(body), &j) != nil {
		return nil
	}
	cip := util.Str(j, "clientIp")
	if cip == "" {
		return nil
	}
	dev := DeviceUTCOffset()
	var ipOff any
	if off, ok := util.Int(j, "timezoneOffset"); ok {
		ipOff = off
	} else if o := TZOffsetOf(util.Str(j, "timezone")); o != nil {
		ipOff = *o
	}
	var relay any
	if tcp, ok := util.Float(j, "clientTcpRtt"); ok {
		r := ms - int(tcp)
		if r < 0 {
			r = 0
		}
		relay = r
	}
	tzMismatch := false
	if ipOffInt, ok := ipOff.(int); ok {
		tzMismatch = ipOffInt != dev
	}
	return map[string]any{
		"exitIp":       cip,
		"cfTcpRtt":     j["clientTcpRtt"],
		"fetchMs":      ms,
		"relayMs":      relay,
		"ipTimezone":   j["timezone"],
		"ipOffset":     ipOff,
		"deviceOffset": dev,
		"tzMismatch":   tzMismatch,
		"cfColo":       j["colo"],
		"asn":          j["asn"],
		"auditAt":      time.Now().Unix(),
	}
}

func DNSLeakTest(port int, timeout time.Duration) []any {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	tid := fmt.Sprintf("%d", 1000000000+rand.Int63n(9000000000))
	Fetch(fmt.Sprintf("https://%s.bash.ws", tid), port, "GET", timeout, nil, nil)
	st, body, _ := Fetch(fmt.Sprintf(BashWSURL, tid), port, "GET", timeout, nil, nil)
	if st != 200 {
		return nil
	}
	var out []any
	if json.Unmarshal([]byte(body), &out) != nil {
		return nil
	}
	return out
}

func DualExit(port int) map[string]any {
	var cn, fo any
	st, body, _ := Fetch(CNEchoURL, port, "GET", 8*time.Second, nil, nil)
	if st == 200 {
		if m := ipv4Re.FindStringSubmatch(body); len(m) > 1 {
			cn = m[1]
		}
	}
	st2, body2, _ := Fetch(IPAPIURL, port, "GET", 8*time.Second, nil, nil)
	if st2 == 200 {
		var j map[string]any
		if json.Unmarshal([]byte(body2), &j) == nil && util.Str(j, "query") != "" {
			fo = util.Str(j, "query")
		}
	}
	return map[string]any{"cnIp": cn, "foreignIp": fo}
}

func DNSConfigAudit(configPath string) map[string]any {
	b, err := os.ReadFile(configPath)
	if err != nil {
		return nil
	}
	m := nsBlockRe.FindStringSubmatch(string(b))
	var hosts, cn []string
	if len(m) > 1 {
		for _, item := range nsItemRe.FindAllStringSubmatch(m[1], -1) {
			h := strings.Trim(strings.TrimSpace(item[1]), `"`)
			hosts = append(hosts, h)
			for _, hint := range cnDNSHint {
				if strings.Contains(h, hint) {
					cn = append(cn, h)
					break
				}
			}
		}
	}
	return map[string]any{
		"fallbackHosts": hosts,
		"cnHosts":       cn,
		"fallbackCn":    len(cn) > 0 && len(cn) == len(hosts),
	}
}

func PurityLabel(prof map[string]any) string {
	if prof == nil || util.Str(prof, "exitIp") == "" {
		return "未知"
	}
	h, hasH := util.Bool(prof, "hosting")
	if hasH && h {
		return "机房"
	}
	if !hasH {
		return "未判定"
	}
	if p, ok := util.Bool(prof, "proxy"); ok && p {
		return "代理标记"
	}
	return "纯净"
}

type geoIPCacheEntry struct {
	at  int64
	geo map[string]any
}

type repCacheEntry struct {
	At  float64        `json:"at"`
	Rep map[string]any `json:"rep"`
}

// Probe 周期探测节点延迟、出口画像、AI 可用性与外部情报。
type Probe struct {
	Kernel       *kernel.Kernel
	Settings     *config.Settings
	DataDir      string
	ProfilesPath string
	GeoPath      string
	RepPath      string
	History      *history.LatencyHistory

	onChange     func()
	regionGetter func() string

	mu          sync.RWMutex
	probePortMu sync.Mutex
	Profiles    map[string]map[string]any
	GeoCache    map[string]map[string]any
	geoIPCache  map[string]geoIPCacheEntry
	repCache    map[string][]any // 兼容 Python 的 [ts, rep] 格式
	dirty       int
	Running     bool
	Scope       string
	Progress    string
	LastCycleAt float64
	NextCycleAt float64
	Cycles      int
	LastError   string

	stopCh  chan struct{}
	trigCh  chan string
	started bool
}

func New(k *kernel.Kernel, s *config.Settings, dataDir string, onChange func(), regionGetter func() string) *Probe {
	p := &Probe{
		Kernel:       k,
		Settings:     s,
		DataDir:      dataDir,
		ProfilesPath: filepath.Join(dataDir, "profiles.json"),
		GeoPath:      filepath.Join(dataDir, "geoip_cache.json"),
		RepPath:      filepath.Join(dataDir, "rep_cache.json"),
		History:      history.New(filepath.Join(dataDir, "latency_history.json"), history.MaxPoints),
		onChange:     onChange,
		regionGetter: regionGetter,
		Profiles:     map[string]map[string]any{},
		GeoCache:     map[string]map[string]any{},
		geoIPCache:   map[string]geoIPCacheEntry{},
		repCache:     map[string][]any{},
		Scope:        "auto",
		trigCh:       make(chan string, 4),
	}
	_ = util.ReadJSON(p.ProfilesPath, &p.Profiles)
	_ = util.ReadJSON(p.GeoPath, &p.GeoCache)
	_ = util.ReadJSON(p.RepPath, &p.repCache)
	return p
}

func (p *Probe) Save() {
	p.mu.RLock()
	profs := p.snapshotProfilesLocked()
	geos := p.snapshotGeoLocked()
	p.mu.RUnlock()
	_ = util.WriteJSON(p.ProfilesPath, profs, " ")
	_ = util.WriteJSON(p.GeoPath, geos, " ")
	p.History.Save()
}

func (p *Probe) snapshotProfilesLocked() map[string]map[string]any {
	out := make(map[string]map[string]any, len(p.Profiles))
	for k, v := range p.Profiles {
		cp := make(map[string]any, len(v))
		for kk, vv := range v {
			cp[kk] = vv
		}
		out[k] = cp
	}
	return out
}

func (p *Probe) snapshotGeoLocked() map[string]map[string]any {
	out := make(map[string]map[string]any, len(p.GeoCache))
	for k, v := range p.GeoCache {
		cp := make(map[string]any, len(v))
		for kk, vv := range v {
			cp[kk] = vv
		}
		out[k] = cp
	}
	return out
}

func (p *Probe) SnapshotProfiles() map[string]map[string]any {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.snapshotProfilesLocked()
}

func (p *Probe) GetProfile(shell string) map[string]any {
	p.mu.RLock()
	defer p.mu.RUnlock()
	v, ok := p.Profiles[shell]
	if !ok {
		return nil
	}
	cp := make(map[string]any, len(v))
	for kk, vv := range v {
		cp[kk] = vv
	}
	return cp
}

func (p *Probe) UpdateProfile(shell string, patch map[string]any) {
	p.mu.Lock()
	cur, ok := p.Profiles[shell]
	if !ok {
		cur = map[string]any{}
		p.Profiles[shell] = cur
	}
	for k, v := range patch {
		cur[k] = v
	}
	p.mu.Unlock()
}

// GeoOfIP ip-api 按 IP 直查（10 分钟缓存）。
func (p *Probe) GeoOfIP(ip string) map[string]any {
	if ip == "" {
		return nil
	}
	now := time.Now().Unix()
	p.mu.RLock()
	ent, ok := p.geoIPCache[ip]
	p.mu.RUnlock()
	if ok && now-ent.at < 600 {
		return ent.geo
	}
	st, body, _ := Fetch(fmt.Sprintf(IPAPIByIP, url.PathEscape(ip)), 0, "GET", 6*time.Second, nil, nil)
	var g map[string]any
	if st == 200 {
		var j map[string]any
		if json.Unmarshal([]byte(body), &j) == nil && util.Str(j, "status") == "success" {
			g = j
		}
	}
	p.mu.Lock()
	p.geoIPCache[ip] = geoIPCacheEntry{at: now, geo: g}
	p.mu.Unlock()
	return g
}

// Reputation proxycheck.io 外部纯净度情报（24h 缓存，失败 60s 缓存）。
func (p *Probe) Reputation(ip string) map[string]any {
	if ip == "" {
		return nil
	}
	now := float64(time.Now().Unix())
	p.mu.RLock()
	ent, ok := p.repCache[ip]
	p.mu.RUnlock()
	if ok && len(ent) == 2 {
		ts, _ := ent[0].(float64)
		repMap, _ := ent[1].(map[string]any)
		ttl := 60.0
		if repMap != nil {
			ttl = 86400.0
		}
		if now-ts < ttl {
			return repMap
		}
	}
	st, body, _ := Fetch(fmt.Sprintf(ProxyCheck, url.PathEscape(ip)), 0, "GET", 10*time.Second, nil, nil)
	var rep map[string]any
	if st == 200 {
		var j map[string]any
		if json.Unmarshal([]byte(body), &j) == nil && util.Str(j, "status") == "ok" {
			if d := util.Map(j, ip); len(d) > 0 {
				rep = map[string]any{
					"proxy":    util.Str(d, "proxy") == "yes",
					"type":     d["type"],
					"risk":     d["risk"],
					"provider": d["provider"],
					"country":  d["isocode"],
					"timezone": d["timezone"],
				}
			}
		}
	}
	p.mu.Lock()
	p.repCache[ip] = []any{now, rep}
	rcCopy := make(map[string][]any, len(p.repCache))
	for k, v := range p.repCache {
		rcCopy[k] = v
	}
	p.mu.Unlock()
	_ = util.WriteJSON(p.RepPath, rcCopy, "")
	return rep
}

func (p *Probe) GeoLookup(port int) map[string]any {
	st, body, _ := Fetch(IPAPIURL, port, "GET", 8*time.Second, nil, nil)
	if st == 200 {
		var j map[string]any
		if json.Unmarshal([]byte(body), &j) == nil && util.Str(j, "status") == "success" {
			g := map[string]any{"exitIp": j["query"]}
			for _, k := range []string{"country", "countryCode", "regionName", "city", "isp", "org", "as", "proxy", "hosting", "mobile", "timezone", "offset"} {
				g[k] = j[k]
			}
			return g
		}
	}
	st, body, _ = Fetch(CFTraceURL, port, "GET", 8*time.Second, nil, nil)
	if st == 200 {
		kv := map[string]string{}
		for _, ln := range strings.Split(body, "\n") {
			if k, v, ok := strings.Cut(ln, "="); ok {
				kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		if kv["ip"] != "" {
			cc := strings.ToUpper(kv["loc"])
			var ccVal, cnVal any
			if cc != "" {
				ccVal = cc
				if n, ok := regions.Names[cc]; ok {
					cnVal = n
				}
			}
			return map[string]any{
				"exitIp": kv["ip"], "countryCode": ccVal, "country": cnVal,
				"isp": nil, "hosting": nil, "proxy": nil, "mobile": nil, "source": "cf-trace",
			}
		}
	}
	return nil
}

func classSig(m map[string]any) string {
	var sb strings.Builder
	for _, k := range classKeys {
		fmt.Fprintf(&sb, "%v|", m[k])
	}
	return sb.String()
}

func (p *Probe) ProfileNode(node policy.Node, full bool) map[string]any {
	shell := node.Shell
	prev := p.GetProfile(shell)
	if prev == nil {
		prev = map[string]any{}
	}
	before := classSig(prev)
	now := time.Now().Unix()

	prof := map[string]any{}
	for k, v := range prev {
		prof[k] = v
	}
	prof["name"] = node.Name
	prof["sub"] = node.Sub
	prof["checkedAt"] = now

	lat := p.Kernel.Delay(shell, 5000)
	if lat == nil {
		prof["alive"] = false
		prof["latencyMs"] = nil
		prof["okStreak"] = 0
		prof["failCount"] = util.IntOr(prev, "failCount", 0) + 1
		prof["lastFailAt"] = now
		prof["lastError"] = "delay timeout"
		p.mu.Lock()
		p.Profiles[shell] = prof
		if before != classSig(prof) {
			p.dirty++
		}
		p.mu.Unlock()
		p.History.Add(shell, nil, now)
		return prof
	}
	prof["alive"] = true
	prof["latencyMs"] = *lat
	prof["failCount"] = 0
	prof["okStreak"] = util.IntOr(prev, "okStreak", 0) + 1
	prof["lastOkAt"] = now
	p.History.Add(shell, lat, now)

	if full {
		p.probePurityLocked(node, prof, now)
	}

	p.mu.Lock()
	p.Profiles[shell] = prof
	if before != classSig(prof) {
		p.dirty++
	}
	p.mu.Unlock()
	return prof
}

// probePurityLocked 经探测口 7898（proxy: PROBE）获取节点真实出口画像与纯净度评分（直连/代理模式均可用）。
func (p *Probe) probePurityLocked(node policy.Node, prof map[string]any, now int64) {
	port := p.Settings.KernelInt("probePort", 7898)
	p.probePortMu.Lock()
	if !p.Kernel.SelectProbe(node.Shell) {
		p.probePortMu.Unlock()
		prof["lastError"] = "probe select failed"
		return
	}
	geo := p.GeoLookup(port)
	var audit map[string]any
	if geo != nil {
		audit = ExitAudit(port)
	}
	p.probePortMu.Unlock()

	if geo != nil {
		ip := util.Str(geo, "exitIp")
		if ip != "" && geo["hosting"] == nil {
			p.mu.RLock()
			cached := p.GeoCache[ip]
			p.mu.RUnlock()
			for k, v := range cached {
				if v != nil {
					geo[k] = v
				}
			}
		}
		if ip != "" {
			gc := map[string]any{}
			for _, k := range []string{"country", "countryCode", "regionName", "city", "isp", "org", "as", "proxy", "hosting", "mobile", "timezone", "offset"} {
				gc[k] = geo[k]
			}
			p.mu.Lock()
			p.GeoCache[ip] = gc
			p.mu.Unlock()
		}
		for _, k := range []string{"exitIp", "country", "countryCode", "regionName", "city", "isp", "org", "as", "proxy", "hosting", "mobile", "timezone", "offset"} {
			prof[k] = geo[k]
		}
		if audit != nil {
			for _, k := range []string{"cfTcpRtt", "fetchMs", "relayMs", "ipTimezone", "ipOffset", "deviceOffset", "tzMismatch", "cfColo", "auditAt"} {
				prof[k] = audit[k]
			}
			if util.Str(prof, "timezone") == "" {
				prof["timezone"] = audit["ipTimezone"]
			}
			if prof["offset"] == nil {
				prof["offset"] = audit["ipOffset"]
			}
		}
		if prof["tzMismatch"] == nil {
			if off, ok := util.Int(prof, "offset"); ok {
				prof["tzMismatch"] = off != DeviceUTCOffset()
			}
		}
		if audit != nil && audit["relayMs"] != nil {
			prof["relayVia"] = "cf-meta"
		}
		if prof["relayMs"] == nil {
			srv, prt := NodeAddr(p.DataDir, node.Sub, node.Name)
			if r := TCPRTTMS(srv, prt, 5*time.Second); r != nil {
				prof["relayMs"] = *r
				prof["relayVia"] = "tcp-node"
			}
		}
		audForScore := map[string]any{}
		if prof["tzMismatch"] != nil {
			audForScore["tzMismatch"] = prof["tzMismatch"]
		}
		if prof["relayMs"] != nil {
			audForScore["relayMs"] = prof["relayMs"]
		}
		prof["riskScore"] = RiskScore(geo, audForScore, nil)
		prof["purityCheckedAt"] = now
		delete(prof, "lastError")
	}
}

// ProbeSingle 同步单节点测试：测延迟 + 出口纯净度与评分，立即落盘并返回画像。
func (p *Probe) ProbeSingle(node policy.Node) map[string]any {
	prof := p.ProfileNode(node, true)
	p.Save()
	return prof
}

func (p *Probe) Start() {
	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	p.started = true
	p.stopCh = make(chan struct{})
	stopCh := p.stopCh
	p.mu.Unlock()

	go p.loop(stopCh)
}

func (p *Probe) Stop() {
	p.mu.Lock()
	if !p.started {
		p.mu.Unlock()
		return
	}
	p.started = false
	close(p.stopCh)
	p.mu.Unlock()
}

func (p *Probe) Request(scope string) {
	if scope == "" {
		scope = "auto"
	}
	select {
	case p.trigCh <- scope:
	default:
	}
}

func (p *Probe) loop(stopCh chan struct{}) {
	select {
	case <-stopCh:
		return
	case <-time.After(8 * time.Second):
	}
	first := true
	for {
		sc := "auto"
		if first {
			sc = "all"
			first = false
		}
		p.RunCycle(sc, stopCh)

		interval := time.Duration(util.IntOr(p.Settings.Policy(), "probeIntervalSec", 300)) * time.Second
		if interval < 30*time.Second {
			interval = 30 * time.Second
		}
		p.mu.Lock()
		p.NextCycleAt = float64(time.Now().Add(interval).Unix())
		p.mu.Unlock()

		select {
		case <-stopCh:
			return
		case reqScope := <-p.trigCh:
			p.RunCycle(reqScope, stopCh)
		case <-time.After(interval):
		}
	}
}

func (p *Probe) RunCycle(scope string, stopCh chan struct{}) {
	p.mu.Lock()
	p.Running = true
	p.LastError = ""
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.Running = false
		p.LastCycleAt = float64(time.Now().Unix())
		p.Progress = ""
		p.mu.Unlock()
	}()

	nodes, err := p.Kernel.ListNodes()
	if err != nil {
		p.mu.Lock()
		p.LastError = err.Error()
		p.mu.Unlock()
		return
	}
	if len(nodes) == 0 {
		p.mu.Lock()
		p.Progress = "无节点"
		p.mu.Unlock()
		return
	}
	selected := ""
	if p.regionGetter != nil {
		selected = strings.ToUpper(p.regionGetter())
	}
	p.mu.Lock()
	p.Cycles++
	cycles := p.Cycles
	p.mu.Unlock()

	// 阶段 1：并发测全部节点延迟（直连/代理模式均可用，迅速筛出可用节点）
	const maxConc = 6
	sem := make(chan struct{}, maxConc)
	var wg sync.WaitGroup
	var done int
	for _, nd := range nodes {
		select {
		case <-stopCh:
			break
		default:
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(node policy.Node) {
			defer wg.Done()
			defer func() { <-sem }()
			select {
			case <-stopCh:
				return
			default:
			}
			p.ProfileNode(node, false)
			p.mu.Lock()
			done++
			p.Progress = fmt.Sprintf("延迟 %d/%d %s", done, len(nodes), node.Name)
			p.mu.Unlock()
		}(nd)
	}
	wg.Wait()

	// 阶段 2：对存活节点经探测口 7898 测出口纯净度与评分（直连模式同样走节点出站）
	var purityTargets []policy.Node
	for _, node := range nodes {
		prof := p.GetProfile(node.Shell)
		if !util.BoolOr(prof, "alive", false) {
			continue
		}
		iso := strings.ToUpper(util.Str(prof, "countryCode"))
		if iso == "" {
			iso, _ = regions.Classify(node.Name)
			iso = strings.ToUpper(iso)
		}
		never := util.IntOr(prof, "purityCheckedAt", 0) == 0 || util.Str(prof, "exitIp") == ""
		doPurity := scope == "all" || scope == "delay" || never ||
			(scope == "region" && iso != "" && iso == selected) ||
			(scope == "auto" && ((iso != "" && iso == selected) || cycles%3 == 1))
		if doPurity {
			purityTargets = append(purityTargets, node)
		}
	}

	for i, node := range purityTargets {
		select {
		case <-stopCh:
			return
		default:
		}
		p.mu.Lock()
		p.Progress = fmt.Sprintf("纯净度 %d/%d %s", i+1, len(purityTargets), node.Name)
		p.mu.Unlock()

		prev := p.GetProfile(node.Shell)
		before := classSig(prev)
		prof := map[string]any{}
		for k, v := range prev {
			prof[k] = v
		}
		p.probePurityLocked(node, prof, time.Now().Unix())
		p.mu.Lock()
		p.Profiles[node.Shell] = prof
		if before != classSig(prof) {
			p.dirty++
		}
		p.mu.Unlock()

		if (i+1)%8 == 0 {
			p.Save()
		}
		time.Sleep(1100 * time.Millisecond)
	}

	p.Save()
	p.mu.Lock()
	changed := p.dirty > 0
	p.dirty = 0
	p.mu.Unlock()
	if changed && p.onChange != nil {
		p.onChange()
	}
	log.Printf("INFO ladder.probe: 探测完成（%s）：共 %d 个节点，纯净度画像 %d 个", scope, len(nodes), len(purityTargets))
}

func (p *Probe) Status() map[string]any {
	p.mu.RLock()
	defer p.mu.RUnlock()
	var lastAt, nextAt, lastErr any
	if p.LastCycleAt > 0 {
		lastAt = p.LastCycleAt
	}
	if p.NextCycleAt > 0 {
		nextAt = p.NextCycleAt
	}
	if p.LastError != "" {
		lastErr = p.LastError
	}
	return map[string]any{
		"running":     p.Running,
		"progress":    p.Progress,
		"lastCycleAt": lastAt,
		"nextCycleAt": nextAt,
		"cycles":      p.Cycles,
		"lastError":   lastErr,
	}
}
