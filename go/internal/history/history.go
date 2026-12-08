// Package history 延迟历史：每个节点一条滚动时间序列，供 UI 画趋势线。
package history

import (
	"sync"
	"time"

	"ladder/internal/util"
)

const (
	MaxPoints        = 288
	SaveEvery        = 12
	Version          = 1
	TimeoutPenaltyMS = 10000
)

type nodeSeries struct {
	T  []int64 `json:"t"`
	MS []*int  `json:"ms"`
}

type diskDoc struct {
	V     int                    `json:"v"`
	Nodes map[string]*nodeSeries `json:"nodes"`
}

// LatencyHistory 并发安全的延迟历史存储。
type LatencyHistory struct {
	path      string
	maxPoints int
	mu        sync.Mutex
	dirty     int
	nodes     map[string]*nodeSeries
}

func New(path string, maxPoints int) *LatencyHistory {
	if maxPoints <= 0 {
		maxPoints = MaxPoints
	}
	h := &LatencyHistory{
		path:      path,
		maxPoints: maxPoints,
		nodes:     map[string]*nodeSeries{},
	}
	var doc diskDoc
	if err := util.ReadJSON(path, &doc); err == nil && doc.V == Version && doc.Nodes != nil {
		h.nodes = doc.Nodes
	}
	return h
}

func (h *LatencyHistory) writeLocked() {
	_ = util.WriteJSON(h.path, diskDoc{V: Version, Nodes: h.nodes}, "")
}

// Add 追加一个点；ms 为 nil 表示超时。返回是否已落盘。
func (h *LatencyHistory) Add(shell string, ms *int, ts int64) bool {
	if shell == "" {
		return false
	}
	if ts == 0 {
		ts = time.Now().Unix()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ent, ok := h.nodes[shell]
	if !ok {
		ent = &nodeSeries{}
		h.nodes[shell] = ent
	}
	ent.T = append(ent.T, ts)
	if ms == nil {
		ent.MS = append(ent.MS, nil)
	} else {
		v := *ms
		ent.MS = append(ent.MS, &v)
	}
	if len(ent.T) > h.maxPoints {
		cut := len(ent.T) - h.maxPoints
		ent.T = append([]int64(nil), ent.T[cut:]...)
		ent.MS = append([]*int(nil), ent.MS[cut:]...)
	}
	h.dirty++
	if h.dirty >= SaveEvery {
		h.dirty = 0
		h.writeLocked()
		return true
	}
	return false
}

func (h *LatencyHistory) Save() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.dirty = 0
	h.writeLocked()
}

// Get 返回完整历史视图，无数据时返回 nil。
func (h *LatencyHistory) Get(shell string) map[string]any {
	h.mu.Lock()
	ent, ok := h.nodes[shell]
	if !ok || len(ent.T) == 0 {
		h.mu.Unlock()
		return nil
	}
	t := append([]int64(nil), ent.T...)
	ms := make([]any, len(ent.MS))
	var vals []int
	for i, p := range ent.MS {
		if p == nil {
			ms[i] = nil
		} else {
			ms[i] = *p
			vals = append(vals, *p)
		}
	}
	h.mu.Unlock()

	var okRate, avg, minV, maxV any
	if len(ms) > 0 {
		okRate = float64(len(vals)) / float64(len(ms))
	}
	if len(vals) > 0 {
		sum, mn, mx := 0, vals[0], vals[0]
		for _, v := range vals {
			sum += v
			if v < mn {
				mn = v
			}
			if v > mx {
				mx = v
			}
		}
		avg = sum / len(vals)
		minV = mn
		maxV = mx
	}
	return map[string]any{
		"t":      t,
		"ms":     ms,
		"ok":     okRate,
		"avg":    avg,
		"min":    minV,
		"max":    maxV,
		"last":   ms[len(ms)-1],
		"points": len(ms),
	}
}

// AvgWindow 计算最近 window 内的平均延迟（超时按 TimeoutPenaltyMS=10000ms 计入以拉大均值）。
func (h *LatencyHistory) AvgWindow(shell string, window time.Duration, now time.Time) (*int, int, int) {
	if window <= 0 {
		window = time.Hour
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Unix() - int64(window.Seconds())

	h.mu.Lock()
	defer h.mu.Unlock()
	ent, ok := h.nodes[shell]
	if !ok || len(ent.T) == 0 {
		return nil, 0, 0
	}
	var sum int64
	count, timeouts := 0, 0
	for i := range ent.T {
		if ent.T[i] < cutoff {
			continue
		}
		count++
		if i < len(ent.MS) && ent.MS[i] != nil {
			sum += int64(*ent.MS[i])
		} else {
			sum += TimeoutPenaltyMS
			timeouts++
		}
	}
	if count == 0 {
		return nil, 0, 0
	}
	avg := int((sum + int64(count)/2) / int64(count))
	return &avg, count, timeouts
}

// Summary 给列表用的精简版（最近 48 点 + 近 1h 均值）。
func (h *LatencyHistory) Summary(shell string) map[string]any {
	g := h.Get(shell)
	if g == nil {
		return nil
	}
	t := g["t"].([]int64)
	ms := g["ms"].([]any)
	const tail = 48
	if len(t) > tail {
		t = t[len(t)-tail:]
		ms = ms[len(ms)-tail:]
	}
	avg1h, cnt1h, to1h := h.AvgWindow(shell, time.Hour, time.Now())
	var avg1hVal any
	if avg1h != nil {
		avg1hVal = *avg1h
	}
	return map[string]any{
		"ok":         g["ok"],
		"avg":        g["avg"],
		"min":        g["min"],
		"max":        g["max"],
		"last":       g["last"],
		"points":     g["points"],
		"t":          t,
		"ms":         ms,
		"avg1h":      avg1hVal,
		"count1h":    cnt1h,
		"timeouts1h": to1h,
	}
}

// Prune 清掉已不存在的节点。
func (h *LatencyHistory) Prune(keepShells map[string]bool) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	dead := 0
	for k := range h.nodes {
		if !keepShells[k] {
			delete(h.nodes, k)
			dead++
		}
	}
	if dead > 0 {
		h.dirty += SaveEvery
	}
	return dead
}

func (h *LatencyHistory) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.nodes)
}
