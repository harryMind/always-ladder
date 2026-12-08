package traffic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"ladder/internal/util"
)

// WSProvider 提供 mihomo 控制面地址和鉴权密钥（由 kernel.Kernel 实现）。
type WSProvider interface {
	KernelAPI
	Controller() string
	Secret() string
}

type wsTrafficMsg struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// Stream 通过 mihomo WebSocket /traffic 持续推送实时流量，断线自动重连，直至 ctx 取消。
// 每秒推送一条与 Sample() 同结构的 map（补充累计字节、连接数、内存、峰值）。
func (s *Sampler) Stream(ctx context.Context, wp WSProvider, emit func(map[string]any)) {
	if wp == nil || emit == nil {
		return
	}
	var metaMu sync.Mutex
	var lastDnTotal, lastUpTotal, lastMem int64
	var lastConns int
	var lastMetaAt time.Time

	refreshMeta := func() {
		if !wp.Alive() {
			return
		}
		st, raw, err := wp.API("GET", "/connections", nil, 2*time.Second)
		if err != nil || st != 200 {
			return
		}
		r, ok := raw.(map[string]any)
		if !ok {
			return
		}
		dnTotal := int64(util.IntOr(r, "downloadTotal", 0))
		upTotal := int64(util.IntOr(r, "uploadTotal", 0))
		if f, ok := util.Float(r, "downloadTotal"); ok {
			dnTotal = int64(f)
		}
		if f, ok := util.Float(r, "uploadTotal"); ok {
			upTotal = int64(f)
		}
		mem, _ := util.Float(r, "memory")
		conns := len(util.List(r, "connections"))
		metaMu.Lock()
		lastDnTotal = dnTotal
		lastUpTotal = upTotal
		lastMem = int64(mem)
		lastConns = conns
		lastMetaAt = time.Now()
		metaMu.Unlock()
	}

	dialer := websocket.Dialer{
		Proxy:            nil,
		HandshakeTimeout: 4 * time.Second,
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if !wp.Alive() {
			emit(map[string]any{
				"ok": false, "down": 0, "up": 0, "downTotal": 0, "upTotal": 0,
				"connections": 0, "memory": 0, "peakDown": 0, "peakUp": 0,
				"since": s.started.Unix(), "at": time.Now().Unix(),
			})
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}

		q := url.Values{}
		if sec := wp.Secret(); sec != "" {
			q.Set("token", sec)
		}
		u := "ws://" + wp.Controller() + "/traffic"
		if enc := q.Encode(); enc != "" {
			u += "?" + enc
		}
		hdr := http.Header{}
		if sec := wp.Secret(); sec != "" {
			hdr.Set("Authorization", "Bearer "+sec)
		}
		conn, _, err := dialer.DialContext(ctx, u, hdr)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}

		refreshMeta()
		doneCh := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				_ = conn.Close()
			case <-doneCh:
			}
		}()

		for {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			_, data, err := conn.ReadMessage()
			if err != nil {
				break
			}
			var m wsTrafficMsg
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			s.mu.Lock()
			if m.Down > s.peakDn {
				s.peakDn = m.Down
			}
			if m.Up > s.peakUp {
				s.peakUp = m.Up
			}
			peakDn, peakUp := s.peakDn, s.peakUp
			s.mu.Unlock()

			metaMu.Lock()
			needMeta := time.Since(lastMetaAt) >= 2*time.Second
			dnTot, upTot, mem, conns := lastDnTotal, lastUpTotal, lastMem, lastConns
			metaMu.Unlock()
			if needMeta {
				go refreshMeta()
			}

			emit(map[string]any{
				"ok":          true,
				"ws":          true,
				"down":        m.Down,
				"up":          m.Up,
				"downTotal":   dnTot,
				"upTotal":     upTot,
				"connections": conns,
				"memory":      mem,
				"peakDown":    peakDn,
				"peakUp":      peakUp,
				"since":       s.started.Unix(),
				"at":          time.Now().Unix(),
			})
		}
		close(doneCh)
		_ = conn.Close()
		select {
		case <-ctx.Done():
			return
		case <-time.After(1500 * time.Millisecond):
		}
	}
}
