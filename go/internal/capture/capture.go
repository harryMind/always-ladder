// Package capture 模型连通：从 mihomo 连接流过滤 LLM 域名会话 + 厂商主动连通探针。
package capture

import (
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"ladder/internal/kernel"
	"ladder/internal/util"
)

// ProviderDef 定义一个 LLM 厂商的域名与探针地址。
type ProviderDef struct {
	ID      string
	Name    string
	Domains []string
	Probe   string
}

var Providers = []ProviderDef{
	{ID: "openai", Name: "OpenAI / GPT",
		Domains: []string{"openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com"},
		Probe:   "https://api.openai.com/v1/models"},
	{ID: "gemini", Name: "Google Gemini",
		Domains: []string{"gemini.google.com", "generativelanguage.googleapis.com", "aistudio.google.com", "ai.google.dev"},
		Probe:   "https://generativelanguage.googleapis.com/$discovery/rest?version=v1beta"},
	{ID: "anthropic", Name: "Anthropic Claude",
		Domains: []string{"anthropic.com", "claude.ai", "claude.com"},
		Probe:   "https://api.anthropic.com/v1/models"},
	{ID: "deepseek", Name: "DeepSeek",
		Domains: []string{"deepseek.com"},
		Probe:   "https://api.deepseek.com/v1/models"},
	{ID: "xai", Name: "xAI Grok",
		Domains: []string{"x.ai", "grok.com"},
		Probe:   "https://api.x.ai/v1/models"},
}

// FetchFunc 注入 HTTP 探测函数，避免与 probe 包循环依赖。
type FetchFunc func(rawURL string, port int, method string, timeout time.Duration, body []byte, headers map[string]string) (int, string, int)

func ProviderOf(host string) string {
	host = strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return ""
	}
	for _, p := range Providers {
		for _, d := range p.Domains {
			if host == d || strings.HasSuffix(host, "."+d) {
				return p.ID
			}
		}
	}
	return ""
}

func parseStart(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return float64(t.UnixNano()) / 1e9
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return float64(t.Unix())
	}
	return 0
}

func chainLabel(conn map[string]any, resolve func(string) string) string {
	chains := util.List(conn, "chains")
	if len(chains) == 0 {
		return "直连"
	}
	var first string
	for _, cv := range chains {
		s, _ := cv.(string)
		if first == "" {
			first = s
		}
		if s == "DIRECT" {
			return "直连"
		}
	}
	for _, cv := range chains {
		s, _ := cv.(string)
		if strings.HasPrefix(s, "N-") {
			return resolve(s)
		}
	}
	return resolve(first)
}

// Capture 被动捕获 LLM 会话并提供主动探针。
type Capture struct {
	kernel     *kernel.Kernel
	resolve    func(string) string
	portGetter func() int
	fetchFn    FetchFunc

	mu     sync.Mutex
	active map[string]map[string]any
	done   []map[string]any
	probes map[string]map[string]any

	stopCh chan struct{}
	once   sync.Once
}

func New(k *kernel.Kernel, resolve func(string) string, portGetter func() int, fetchFn FetchFunc) *Capture {
	return &Capture{
		kernel:     k,
		resolve:    resolve,
		portGetter: portGetter,
		fetchFn:    fetchFn,
		active:     map[string]map[string]any{},
		done:       []map[string]any{},
		probes:     map[string]map[string]any{},
	}
}

func (c *Capture) Start() {
	c.mu.Lock()
	if c.stopCh != nil {
		c.mu.Unlock()
		return
	}
	ch := make(chan struct{})
	c.stopCh = ch
	c.mu.Unlock()

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ch:
				return
			case <-ticker.C:
				c.tick()
			}
		}
	}()
}

func (c *Capture) Stop() {
	c.mu.Lock()
	ch := c.stopCh
	c.stopCh = nil
	c.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (c *Capture) tick() {
	if c.kernel == nil || !c.kernel.Alive() {
		return
	}
	st, raw, err := c.kernel.API("GET", "/connections", nil, 3*time.Second)
	if err != nil || st != 200 {
		return
	}
	j, ok := raw.(map[string]any)
	if !ok {
		return
	}
	now := float64(time.Now().UnixNano()) / 1e9
	seen := map[string]bool{}

	c.mu.Lock()
	defer c.mu.Unlock()
	for _, it := range util.List(j, "connections") {
		conn, ok := it.(map[string]any)
		if !ok {
			continue
		}
		md := util.Map(conn, "metadata")
		pid := ProviderOf(util.Str(md, "host"))
		if pid == "" {
			continue
		}
		cid := util.Str(conn, "id")
		if cid == "" {
			continue
		}
		seen[cid] = true
		rec, ok := c.active[cid]
		if !ok {
			first := parseStart(util.Str(conn, "start"))
			if first == 0 {
				first = now
			}
			host := util.Str(md, "host")
			if host == "" {
				host = util.Str(md, "destinationIP")
			}
			if host == "" {
				host = "?"
			}
			rec = map[string]any{
				"id":       cid,
				"provider": pid,
				"host":     host,
				"first":    first,
				"up":       int64(0),
				"down":     int64(0),
				"chain":    chainLabel(conn, c.resolve),
				"rule":     util.Str(conn, "rule"),
				"dport":    md["destinationPort"],
			}
			c.active[cid] = rec
		}
		upF, _ := util.Float(conn, "upload")
		dnF, _ := util.Float(conn, "download")
		rec["up"] = int64(upF)
		rec["down"] = int64(dnF)
		rec["last"] = now
	}

	for cid, rec := range c.active {
		if seen[cid] {
			continue
		}
		delete(c.active, cid)
		rec["end"] = now
		last, _ := rec["last"].(float64)
		if last == 0 {
			last = now
		}
		first, _ := rec["first"].(float64)
		dur := math.Max(0, last-first)
		rec["dur"] = math.Round(dur*10) / 10
		up, _ := rec["up"].(int64)
		dn, _ := rec["down"].(int64)
		if up+dn > 0 {
			rec["result"] = "ok"
		} else {
			rec["result"] = "empty"
		}
		c.done = append([]map[string]any{rec}, c.done...)
		if len(c.done) > 400 {
			c.done = c.done[:400]
		}
	}
}

func (c *Capture) View() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := float64(time.Now().UnixNano()) / 1e9
	active := make([]map[string]any, 0, len(c.active))
	for _, r := range c.active {
		cp := map[string]any{}
		for k, v := range r {
			cp[k] = v
		}
		first, _ := cp["first"].(float64)
		cp["age"] = math.Round((now-first)*10) / 10
		active = append(active, cp)
	}
	sort.Slice(active, func(i, j int) bool {
		fi, _ := active[i]["first"].(float64)
		fj, _ := active[j]["first"].(float64)
		return fi > fj
	})
	doneLimit := len(c.done)
	if doneLimit > 200 {
		doneLimit = 200
	}
	done := make([]map[string]any, doneLimit)
	copy(done, c.done[:doneLimit])

	provs := make([]map[string]any, 0, len(Providers))
	for _, p := range Providers {
		provs = append(provs, map[string]any{"id": p.ID, "name": p.Name})
	}
	probes := map[string]any{}
	for k, v := range c.probes {
		probes[k] = v
	}
	return map[string]any{
		"providers": provs,
		"active":    active,
		"done":      done,
		"probes":    probes,
	}
}

func (c *Capture) ProbeProvider(pid string) map[string]any {
	port := 0
	if c.portGetter != nil {
		port = c.portGetter()
	}
	for _, p := range Providers {
		if pid != "" && pid != p.ID {
			continue
		}
		st, _, ms := c.fetchFn(p.Probe, port, "GET", 8*time.Second, nil, nil)
		label := "error"
		switch st {
		case 200, 401, 404, 405:
			label = "ok"
		case 400, 403:
			label = "blocked"
		}
		c.mu.Lock()
		c.probes[p.ID] = map[string]any{
			"at":     float64(time.Now().Unix()),
			"status": st,
			"ms":     ms,
			"label":  label,
		}
		c.mu.Unlock()
		log.Printf("INFO ladder.capture: 厂商探针 %s: %s（HTTP %d, %d ms）", p.ID, label, st, ms)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]any{}
	for k, v := range c.probes {
		out[k] = v
	}
	return out
}
