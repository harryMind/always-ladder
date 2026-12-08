// Package speedtest 节点带宽测速：经探测口限时下载样本测吞吐。
package speedtest

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"time"
)

const (
	SpeedURL     = "https://speed.cloudflare.com/__down?bytes=%d"
	DefaultBytes = 25 * 1024 * 1024
	MaxSeconds   = 8.0
	ChunkSize    = 64 * 1024
)

// Measure 经 port（0=直连）下载样本，返回 {ok, mbps, bytes, seconds, error}。
func Measure(port int, targetURL string, maxBytes int64, maxSeconds float64, timeout time.Duration) map[string]any {
	if maxBytes <= 0 {
		maxBytes = DefaultBytes
	}
	if maxSeconds <= 0 {
		maxSeconds = MaxSeconds
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if targetURL == "" {
		targetURL = fmt.Sprintf(SpeedURL, maxBytes)
	}

	tr := &http.Transport{Proxy: nil}
	if port > 0 {
		pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
		tr.Proxy = http.ProxyURL(pu)
	}
	client := &http.Client{Transport: tr, Timeout: timeout}
	req, err := http.NewRequest("GET", targetURL, nil)
	if err != nil {
		return map[string]any{"ok": false, "mbps": nil, "bytes": int64(0), "seconds": 0.0, "error": err.Error()}
	}
	req.Header.Set("User-Agent", "clash.meta")

	var got int64
	t0 := time.Now()
	var errStr any
	resp, err := client.Do(req)
	if err != nil {
		errStr = err.Error()
	} else {
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			errStr = fmt.Sprintf("HTTP %d", resp.StatusCode)
		} else {
			buf := make([]byte, ChunkSize)
			for {
				if time.Since(t0).Seconds() >= maxSeconds {
					break
				}
				n, rerr := resp.Body.Read(buf)
				if n > 0 {
					got += int64(n)
				}
				if got >= maxBytes {
					break
				}
				if rerr != nil {
					if rerr != io.EOF {
						errStr = rerr.Error()
					}
					break
				}
			}
		}
	}

	dt := time.Since(t0).Seconds()
	if dt < 1e-6 {
		dt = 1e-6
	}
	sec := math.Round(dt*100) / 100
	if got < 64*1024 {
		if errStr == nil {
			errStr = fmt.Sprintf("样本过小（%d 字节）", got)
		}
		return map[string]any{"ok": false, "mbps": nil, "bytes": got, "seconds": sec, "error": errStr}
	}
	mbps := math.Round(((float64(got)*8)/dt/1_000_000.0)*10) / 10
	return map[string]any{
		"ok":      errStr == nil,
		"mbps":    mbps,
		"bytes":   got,
		"seconds": sec,
		"error":   errStr,
	}
}
