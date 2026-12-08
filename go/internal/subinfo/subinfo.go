// Package subinfo 订阅流量与到期信息：解析机场返回的 subscription-userinfo 响应头。
package subinfo

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ladder/internal/util"
)

const UA = "clash.meta"

var kvRe = regexp.MustCompile(`([A-Za-z_-]+)\s*=\s*(-?\d+)`)

// ParseUserinfo 把响应头解析成 {upload, download, total, expire}，失败返回 nil。
func ParseUserinfo(header string) map[string]any {
	if strings.TrimSpace(header) == "" {
		return nil
	}
	out := map[string]any{}
	for _, m := range kvRe.FindAllStringSubmatch(header, -1) {
		key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(m[1])), "-", "")
		if key == "upload" || key == "download" || key == "total" || key == "expire" {
			if n, err := strconv.ParseInt(m[2], 10, 64); err == nil {
				out[key] = float64(n)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// PickHeader 从响应头中提取 subscription-userinfo（大小写与下划线不敏感）。
func PickHeader(h http.Header) string {
	if h == nil {
		return ""
	}
	if v := h.Get("Subscription-Userinfo"); v != "" {
		return v
	}
	for k, vals := range h {
		if strings.ReplaceAll(strings.ToLower(k), "_", "-") == "subscription-userinfo" && len(vals) > 0 {
			return vals[0]
		}
	}
	return ""
}

// FetchInfo 按 ports 优先级（0=直连）拉一次订阅，只取响应头。
func FetchInfo(rawURL string, ports []int, timeout time.Duration) map[string]any {
	if strings.TrimSpace(rawURL) == "" {
		return nil
	}
	if len(ports) == 0 {
		ports = []int{0}
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	for _, port := range ports {
		via := "直连"
		tr := &http.Transport{Proxy: nil}
		if port > 0 {
			via = fmt.Sprintf("127.0.0.1:%d", port)
			pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
			tr.Proxy = http.ProxyURL(pu)
		}
		client := &http.Client{Transport: tr, Timeout: timeout}
		req, err := http.NewRequest("GET", rawURL, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", UA)
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		raw := PickHeader(resp.Header)
		resp.Body.Close()
		info := ParseUserinfo(raw)
		if info != nil {
			info["via"] = via
			info["at"] = time.Now().Unix()
			return info
		}
	}
	return nil
}

// UsageRatio 已用比例 0..1；缺 total 时返回 (0, false)。
func UsageRatio(info map[string]any) (float64, bool) {
	if info == nil {
		return 0, false
	}
	total, ok := util.Float(info, "total")
	if !ok || total <= 0 {
		return 0, false
	}
	up, _ := util.Float(info, "upload")
	down, _ := util.Float(info, "download")
	if up < 0 {
		up = 0
	}
	if down < 0 {
		down = 0
	}
	return math.Min(1.0, (up+down)/total), true
}

// DaysLeft 距到期还有几天；已过期返回负数，缺 expire 返回 (0, false)。
func DaysLeft(info map[string]any, now time.Time) (float64, bool) {
	if info == nil {
		return 0, false
	}
	exp, ok := util.Float(info, "expire")
	if !ok || exp == 0 {
		return 0, false
	}
	if now.IsZero() {
		now = time.Now()
	}
	return (exp - float64(now.Unix())) / 86400.0, true
}
