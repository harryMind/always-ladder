// Package traffic 实时流量与速率：轮询内核 /connections，对累计字节做差分得到速率。
package traffic

import (
	"sort"
	"sync"
	"time"

	"ladder/internal/util"
)

// KernelAPI 定义 TrafficSampler 所需的最小内核接口。
type KernelAPI interface {
	Alive() bool
	API(method, path string, body any, timeout time.Duration) (int, any, error)
}

// Sampler 对 /connections 的累计字节做差分得到实时速率。
type Sampler struct {
	kernel  KernelAPI
	mu      sync.Mutex
	hasPrev bool
	prevT   time.Time
	prevDn  int64
	prevUp  int64
	peakDn  int64
	peakUp  int64
	started time.Time
}

func NewSampler(k KernelAPI) *Sampler {
	return &Sampler{kernel: k, started: time.Now()}
}

func (s *Sampler) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hasPrev = false
}

// Sample 返回实时流量视图，内核不可用时返回 nil。
func (s *Sampler) Sample() map[string]any {
	if s.kernel == nil || !s.kernel.Alive() {
		return nil
	}
	st, raw, err := s.kernel.API("GET", "/connections", nil, 3*time.Second)
	if err != nil || st != 200 {
		return nil
	}
	r, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	now := time.Now()
	dnTotal := int64(util.IntOr(r, "downloadTotal", 0))
	upTotal := int64(util.IntOr(r, "uploadTotal", 0))
	if f, ok := util.Float(r, "downloadTotal"); ok {
		dnTotal = int64(f)
	}
	if f, ok := util.Float(r, "uploadTotal"); ok {
		upTotal = int64(f)
	}
	connCount := len(util.List(r, "connections"))

	var dn, up int64
	s.mu.Lock()
	if s.hasPrev {
		dt := now.Sub(s.prevT).Seconds()
		dd := dnTotal - s.prevDn
		du := upTotal - s.prevUp
		if dt >= 0.2 && dd >= 0 && du >= 0 {
			dn = int64(float64(dd) / dt)
			up = int64(float64(du) / dt)
			if dn > s.peakDn {
				s.peakDn = dn
			}
			if up > s.peakUp {
				s.peakUp = up
			}
		}
	}
	s.hasPrev = true
	s.prevT = now
	s.prevDn = dnTotal
	s.prevUp = upTotal
	peakDn, peakUp := s.peakDn, s.peakUp
	s.mu.Unlock()

	mem, _ := util.Float(r, "memory")
	return map[string]any{
		"down":        dn,
		"up":          up,
		"downTotal":   dnTotal,
		"upTotal":     upTotal,
		"connections": connCount,
		"memory":      int64(mem),
		"peakDown":    peakDn,
		"peakUp":      peakUp,
		"since":       s.started.Unix(),
		"at":          now.Unix(),
	}
}

// ExplainConnections 把 /connections 的原始连接列表整理成 UI 用的规则命中视图。
func ExplainConnections(r map[string]any, limit int) []map[string]any {
	if r == nil {
		return []map[string]any{}
	}
	conns := util.List(r, "connections")
	if len(conns) == 0 {
		return []map[string]any{}
	}
	if limit <= 0 {
		limit = 200
	}
	if len(conns) > limit {
		conns = conns[:limit]
	}
	out := make([]map[string]any, 0, len(conns))
	for _, it := range conns {
		c, ok := it.(map[string]any)
		if !ok {
			continue
		}
		meta := util.Map(c, "metadata")
		chains := util.List(c, "chains")
		if chains == nil {
			chains = []any{}
		}
		host := util.Str(meta, "host")
		if host == "" {
			host = util.Str(meta, "destinationIP")
		}
		if host == "" {
			host = "—"
		}
		var proc any
		if p := util.Str(meta, "processPath"); p != "" {
			proc = p
		} else if p := util.Str(meta, "process"); p != "" {
			proc = p
		}
		var ruleVal, payloadVal any
		if rv := util.Str(c, "rule"); rv != "" {
			ruleVal = rv
		}
		if pv := util.Str(c, "rulePayload"); pv != "" {
			payloadVal = pv
		}
		upF, _ := util.Float(c, "upload")
		dnF, _ := util.Float(c, "download")
		out = append(out, map[string]any{
			"id":          c["id"],
			"host":        host,
			"dstIp":       meta["destinationIP"],
			"dstPort":     meta["destinationPort"],
			"network":     meta["network"],
			"type":        meta["type"],
			"process":     proc,
			"rule":        ruleVal,
			"rulePayload": payloadVal,
			"chains":      chains,
			"start":       c["start"],
			"upload":      int64(upF),
			"download":    int64(dnF),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		ti := out[i]["upload"].(int64) + out[i]["download"].(int64)
		tj := out[j]["upload"].(int64) + out[j]["download"].(int64)
		return ti > tj
	})
	return out
}
