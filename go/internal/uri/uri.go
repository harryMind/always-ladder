// Package uri 解析单条分享链接（ss / vmess / vless / trojan / hysteria2）或 Base64 订阅并转换为 mihomo Clash YAML。
package uri

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"ladder/internal/yaml"
)

// IsClashYAML 粗略判断内容是否已是 Clash YAML（含 proxies: 段）。
func IsClashYAML(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if t == "proxies:" || strings.HasPrefix(t, "proxies:") {
			return true
		}
	}
	return false
}

// ConvertToClashYAML 把多行 URI 或 Base64 订阅内容转换为 mihomo 可加载的 proxies YAML。
func ConvertToClashYAML(raw string) (string, int, error) {
	lines := extractLines(raw)
	if len(lines) == 0 {
		return "", 0, fmt.Errorf("未识别到有效的节点链接（支持 vless / vmess / trojan / ss / hysteria2 或 Base64 订阅）")
	}
	var proxies []any
	usedNames := map[string]int{}
	for _, line := range lines {
		p, err := parseURI(line)
		if err != nil || p == nil {
			continue
		}
		name := fmt.Sprint(p.Vals["name"])
		if name == "" {
			name = fmt.Sprintf("Node-%d", len(proxies)+1)
		}
		if cnt := usedNames[name]; cnt > 0 {
			usedNames[name] = cnt + 1
			name = fmt.Sprintf("%s #%d", name, cnt+1)
		} else {
			usedNames[name] = 1
		}
		p.Set("name", name)
		proxies = append(proxies, p)
	}
	if len(proxies) == 0 {
		return "", 0, fmt.Errorf("未能从输入中解析出有效节点（支持 vless / vmess / trojan / ss / hysteria2）")
	}
	doc := yaml.NewOM()
	doc.Set("proxies", proxies)
	return yaml.Marshal(doc), len(proxies), nil
}

func extractLines(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	// 如果不含任何已知 scheme，尝试整体 Base64 解码
	if !containsScheme(s) {
		if dec, err := decodeBase64Flexible(s); err == nil && containsScheme(dec) {
			s = dec
		}
	}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if hasScheme(line) {
			out = append(out, line)
		}
	}
	return out
}

func containsScheme(s string) bool {
	for _, p := range []string{"vless://", "vmess://", "trojan://", "ss://", "hysteria2://", "hy2://"} {
		if strings.Contains(s, p) {
			return true
		}
	}
	return false
}

func hasScheme(s string) bool {
	l := strings.ToLower(s)
	for _, p := range []string{"vless://", "vmess://", "trojan://", "ss://", "hysteria2://", "hy2://"} {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return false
}

func decodeBase64Flexible(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, " ", "")
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return string(b), nil
		}
	}
	// 补齐 padding 再试一次
	if rem := len(s) % 4; rem != 0 {
		padded := s + strings.Repeat("=", 4-rem)
		if b, err := base64.StdEncoding.DecodeString(padded); err == nil {
			return string(b), nil
		}
		if b, err := base64.URLEncoding.DecodeString(padded); err == nil {
			return string(b), nil
		}
	}
	return "", fmt.Errorf("invalid base64")
}

func parseURI(line string) (*yaml.OM, error) {
	l := strings.ToLower(line)
	switch {
	case strings.HasPrefix(l, "vmess://"):
		return parseVMess(line[8:])
	case strings.HasPrefix(l, "vless://"):
		return parseVLESS(line)
	case strings.HasPrefix(l, "trojan://"):
		return parseTrojan(line)
	case strings.HasPrefix(l, "ss://"):
		return parseSS(line)
	case strings.HasPrefix(l, "hysteria2://"), strings.HasPrefix(l, "hy2://"):
		return parseHysteria2(line)
	default:
		return nil, fmt.Errorf("unsupported scheme")
	}
}

func parseVMess(payload string) (*yaml.OM, error) {
	dec, err := decodeBase64Flexible(payload)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(dec), &m); err != nil {
		return nil, err
	}
	str := func(k string) string {
		if v, ok := m[k]; ok && v != nil {
			return strings.TrimSpace(fmt.Sprint(v))
		}
		return ""
	}
	server := str("add")
	port, _ := strconv.Atoi(str("port"))
	uuid := str("id")
	if server == "" || port <= 0 || uuid == "" {
		return nil, fmt.Errorf("incomplete vmess")
	}
	aid, _ := strconv.Atoi(str("aid"))
	name := str("ps")
	if name == "" {
		name = fmt.Sprintf("vmess-%s:%d", server, port)
	}
	cipher := str("scy")
	if cipher == "" {
		cipher = "auto"
	}
	p := yaml.Obj(
		"name", name,
		"type", "vmess",
		"server", server,
		"port", port,
		"uuid", uuid,
		"alterId", aid,
		"cipher", cipher,
		"udp", true,
	)
	if strings.EqualFold(str("tls"), "tls") {
		p.Set("tls", true)
		if sni := str("sni"); sni != "" {
			p.Set("servername", sni)
		} else if host := str("host"); host != "" {
			p.Set("servername", host)
		}
		if fp := str("fp"); fp != "" {
			p.Set("client-fingerprint", fp)
		}
	}
	netw := strings.ToLower(str("net"))
	if netw == "ws" {
		p.Set("network", "ws")
		wsOpts := yaml.NewOM()
		if path := str("path"); path != "" {
			wsOpts.Set("path", path)
		}
		if host := str("host"); host != "" {
			wsOpts.Set("headers", yaml.Obj("Host", host))
		}
		p.Set("ws-opts", wsOpts)
	} else if netw == "grpc" {
		p.Set("network", "grpc")
		if path := str("path"); path != "" {
			p.Set("grpc-opts", yaml.Obj("grpc-service-name", path))
		}
	}
	return p, nil
}

func parseVLESS(raw string) (*yaml.OM, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	server := u.Hostname()
	port, _ := strconv.Atoi(u.Port())
	uuid := u.User.Username()
	if server == "" || port <= 0 || uuid == "" {
		return nil, fmt.Errorf("incomplete vless")
	}
	q := u.Query()
	name, _ := url.QueryUnescape(u.Fragment)
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("vless-%s:%d", server, port)
	}
	p := yaml.Obj(
		"name", strings.TrimSpace(name),
		"type", "vless",
		"server", server,
		"port", port,
		"uuid", uuid,
		"udp", true,
	)
	if flow := q.Get("flow"); flow != "" {
		p.Set("flow", flow)
	}
	sec := strings.ToLower(q.Get("security"))
	if sec == "tls" || sec == "reality" {
		p.Set("tls", true)
		if sni := q.Get("sni"); sni != "" {
			p.Set("servername", sni)
		}
		if fp := q.Get("fp"); fp != "" {
			p.Set("client-fingerprint", fp)
		}
		if q.Get("allowInsecure") == "1" || q.Get("insecure") == "1" {
			p.Set("skip-cert-verify", true)
		}
		if sec == "reality" {
			ro := yaml.NewOM()
			if pbk := q.Get("pbk"); pbk != "" {
				ro.Set("public-key", pbk)
			}
			if sid := q.Get("sid"); sid != "" {
				ro.Set("short-id", sid)
			}
			p.Set("reality-opts", ro)
		}
	}
	typ := strings.ToLower(q.Get("type"))
	if typ == "ws" {
		p.Set("network", "ws")
		wsOpts := yaml.NewOM()
		if path := q.Get("path"); path != "" {
			wsOpts.Set("path", path)
		}
		if host := q.Get("host"); host != "" {
			wsOpts.Set("headers", yaml.Obj("Host", host))
		}
		p.Set("ws-opts", wsOpts)
	} else if typ == "grpc" {
		p.Set("network", "grpc")
		if sn := q.Get("serviceName"); sn != "" {
			p.Set("grpc-opts", yaml.Obj("grpc-service-name", sn))
		}
	}
	return p, nil
}

func parseTrojan(raw string) (*yaml.OM, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	server := u.Hostname()
	port, _ := strconv.Atoi(u.Port())
	pwd := u.User.Username()
	if server == "" || port <= 0 || pwd == "" {
		return nil, fmt.Errorf("incomplete trojan")
	}
	q := u.Query()
	name, _ := url.QueryUnescape(u.Fragment)
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("trojan-%s:%d", server, port)
	}
	p := yaml.Obj(
		"name", strings.TrimSpace(name),
		"type", "trojan",
		"server", server,
		"port", port,
		"password", pwd,
		"udp", true,
	)
	if sni := q.Get("sni"); sni != "" {
		p.Set("sni", sni)
	} else if peer := q.Get("peer"); peer != "" {
		p.Set("sni", peer)
	}
	if q.Get("allowInsecure") == "1" || q.Get("insecure") == "1" {
		p.Set("skip-cert-verify", true)
	}
	if fp := q.Get("fp"); fp != "" {
		p.Set("client-fingerprint", fp)
	}
	typ := strings.ToLower(q.Get("type"))
	if typ == "ws" {
		p.Set("network", "ws")
		wsOpts := yaml.NewOM()
		if path := q.Get("path"); path != "" {
			wsOpts.Set("path", path)
		}
		if host := q.Get("host"); host != "" {
			wsOpts.Set("headers", yaml.Obj("Host", host))
		}
		p.Set("ws-opts", wsOpts)
	} else if typ == "grpc" {
		p.Set("network", "grpc")
		if sn := q.Get("serviceName"); sn != "" {
			p.Set("grpc-opts", yaml.Obj("grpc-service-name", sn))
		}
	}
	return p, nil
}

func parseSS(raw string) (*yaml.OM, error) {
	body := raw[5:]
	name := ""
	if idx := strings.Index(body, "#"); idx >= 0 {
		name, _ = url.QueryUnescape(body[idx+1:])
		body = body[:idx]
	}
	if idx := strings.Index(body, "?"); idx >= 0 {
		body = body[:idx]
	}
	var method, password, server string
	var port int
	if at := strings.LastIndex(body, "@"); at >= 0 {
		// SIP002: base64(method:password)@host:port 或明文 method:password@host:port
		userPart := body[:at]
		hostPart := body[at+1:]
		if !strings.Contains(userPart, ":") {
			if dec, err := decodeBase64Flexible(userPart); err == nil {
				userPart = dec
			}
		}
		if colon := strings.Index(userPart, ":"); colon > 0 {
			method = userPart[:colon]
			password = userPart[colon+1:]
		}
		u, err := url.Parse("ss://" + hostPart)
		if err == nil {
			server = u.Hostname()
			port, _ = strconv.Atoi(u.Port())
		}
	} else {
		// Legacy: base64(method:password@host:port)
		dec, err := decodeBase64Flexible(body)
		if err != nil {
			return nil, err
		}
		at := strings.LastIndex(dec, "@")
		if at <= 0 {
			return nil, fmt.Errorf("invalid ss uri")
		}
		userPart := dec[:at]
		hostPart := dec[at+1:]
		if colon := strings.Index(userPart, ":"); colon > 0 {
			method = userPart[:colon]
			password = userPart[colon+1:]
		}
		u, err := url.Parse("ss://" + hostPart)
		if err == nil {
			server = u.Hostname()
			port, _ = strconv.Atoi(u.Port())
		}
	}
	if server == "" || port <= 0 || method == "" {
		return nil, fmt.Errorf("incomplete ss")
	}
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("ss-%s:%d", server, port)
	}
	return yaml.Obj(
		"name", strings.TrimSpace(name),
		"type", "ss",
		"server", server,
		"port", port,
		"cipher", method,
		"password", password,
		"udp", true,
	), nil
}

func parseHysteria2(raw string) (*yaml.OM, error) {
	norm := raw
	if strings.HasPrefix(strings.ToLower(norm), "hy2://") {
		norm = "hysteria2://" + norm[6:]
	}
	u, err := url.Parse(norm)
	if err != nil {
		return nil, err
	}
	server := u.Hostname()
	port, _ := strconv.Atoi(u.Port())
	pwd := u.User.Username()
	if server == "" || port <= 0 || pwd == "" {
		return nil, fmt.Errorf("incomplete hysteria2")
	}
	q := u.Query()
	name, _ := url.QueryUnescape(u.Fragment)
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("hy2-%s:%d", server, port)
	}
	p := yaml.Obj(
		"name", strings.TrimSpace(name),
		"type", "hysteria2",
		"server", server,
		"port", port,
		"password", pwd,
	)
	if sni := q.Get("sni"); sni != "" {
		p.Set("sni", sni)
	}
	if q.Get("insecure") == "1" || q.Get("allowInsecure") == "1" {
		p.Set("skip-cert-verify", true)
	}
	if obfs := q.Get("obfs"); obfs != "" {
		p.Set("obfs", obfs)
		if op := q.Get("obfs-password"); op != "" {
			p.Set("obfs-password", op)
		}
	}
	return p, nil
}
