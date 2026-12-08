// Package subcheck 订阅链接预检：经内核代理口 / 直连依次拉取，把机场服务端的真实报错带回 UI，
// 并在 200 响应时顺带解析 subscription-userinfo，避免添加订阅时重复请求一次链接。
package subcheck

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"ladder/internal/subinfo"
	"ladder/internal/uri"
)

const UA = "clash.meta"

var (
	yamlNodeRe = regexp.MustCompile(`(?m)^\s*-\s*\{?\s*name\s*:`)
	jsonNodeRe = regexp.MustCompile(`"name"\s*:\s*"`)
)

func isHTML(txt string) bool {
	s := strings.TrimLeft(txt, " \t\r\n")
	if len(s) > 300 {
		s = s[:300]
	}
	head := strings.ToLower(s)
	return strings.HasPrefix(head, "<!doctype") || strings.HasPrefix(head, "<html") || strings.Contains(head, "<body")
}

func extractMessage(txt string) string {
	var j map[string]any
	if json.Unmarshal([]byte(txt), &j) == nil {
		if m, ok := j["message"].(string); ok && m != "" {
			return m
		}
		if e, ok := j["error"].(string); ok && e != "" {
			return e
		}
	}
	s := strings.ReplaceAll(txt, "\n", " ")
	if len(s) > 120 {
		s = s[:120]
	}
	if strings.TrimSpace(s) == "" {
		return "(空响应)"
	}
	return s
}

func fetch(rawURL string, port int, timeout time.Duration) (int, string, http.Header, error) {
	tr := &http.Transport{Proxy: nil}
	if port > 0 {
		pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
		tr.Proxy = http.ProxyURL(pu)
	}
	client := &http.Client{Transport: tr, Timeout: timeout}
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return 0, "", nil, err
	}
	req.Header.Set("User-Agent", UA)
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	return resp.StatusCode, string(b), resp.Header.Clone(), nil
}

// Check ports 按优先级排列，0 代表直连。
func Check(rawURL string, ports []int, timeout time.Duration) map[string]any {
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	if len(ports) == 0 {
		ports = []int{0}
	}
	last := map[string]any{"ok": false, "via": "—", "status": nil, "count": 0, "message": "未执行"}
	for _, port := range ports {
		via := "直连"
		if port > 0 {
			via = fmt.Sprintf("127.0.0.1:%d", port)
		}
		status, body, hdr, err := fetch(rawURL, port, timeout)
		if err != nil {
			last = map[string]any{
				"ok": false, "via": via, "status": nil, "count": 0,
				"message": fmt.Sprintf("无法建立连接（%v）", err),
			}
			continue
		}
		if status == 200 {
			if isHTML(body) {
				last = map[string]any{"ok": false, "via": via, "status": 200, "count": 0, "message": "返回的是网页而非订阅内容"}
				continue
			}
			count := len(yamlNodeRe.FindAllString(body, -1))
			if count == 0 {
				count = len(jsonNodeRe.FindAllString(body, -1))
			}
			msg := "已获取（非 Clash 格式，内核将自行解析）"
			convertedYAML := ""
			if count > 0 {
				msg = "Clash 订阅"
			} else if !uri.IsClashYAML(body) {
				if y, n, err := uri.ConvertToClashYAML(body); err == nil && n > 0 {
					count = n
					convertedYAML = y
					msg = fmt.Sprintf("Base64/URI 订阅（自动解析 %d 个节点）", n)
				}
			}
			var info map[string]any
			if parsed := subinfo.ParseUserinfo(subinfo.PickHeader(hdr)); parsed != nil {
				parsed["via"] = via
				parsed["at"] = time.Now().Unix()
				info = parsed
			}
			res := map[string]any{"ok": true, "via": via, "status": 200, "count": count, "message": msg, "info": info}
			if convertedYAML != "" {
				res["convertedYaml"] = convertedYAML
			}
			return res
		}
		last = map[string]any{
			"ok": false, "via": via, "status": status, "count": 0,
			"message": fmt.Sprintf("HTTP %d：%s", status, extractMessage(body)),
		}
		if status == 401 || status == 403 || status == 404 {
			return last
		}
	}
	return last
}
