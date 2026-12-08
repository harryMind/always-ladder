// Package rules 自定义分流规则：校验、规范化、渲染。
package rules

import (
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"

	"ladder/internal/util"
)

var AllowedTargets = []string{"DIRECT", "PROXY", "REJECT", "AI", "STREAMING", "DEV"}

var allowedTargetSet = map[string]bool{
	"DIRECT":    true,
	"PROXY":     true,
	"REJECT":    true,
	"AI":        true,
	"STREAMING": true,
	"DEV":       true,
}

var allowedTypeSet = map[string]bool{
	"DOMAIN": true, "DOMAIN-SUFFIX": true, "DOMAIN-KEYWORD": true, "DOMAIN-REGEX": true,
	"IP-CIDR": true, "IP-CIDR6": true, "GEOIP": true, "GEOSITE": true,
	"PROCESS-NAME": true, "PROCESS-PATH": true, "PROCESS-NAME-REGEX": true,
	"DST-PORT": true, "SRC-PORT": true, "SRC-IP": true, "IN-PORT": true, "IN-TYPE": true, "IN-USER": true, "IN-NAME": true,
	"RULE-SET": true, "AND": true, "OR": true, "NOT": true, "NETWORK": true, "UID": true,
}

var allowedParamSet = map[string]bool{
	"no-resolve": true,
	"src":        true,
	"dst":        true,
}

var typeRe = regexp.MustCompile(`^[A-Z][A-Z0-9-]*$`)

// RuleError 规则校验失败错误，消息直接展示给用户。
type RuleError struct {
	Msg string
}

func (e *RuleError) Error() string { return e.Msg }

func ruleErr(format string, args ...any) error {
	return &RuleError{Msg: fmt.Sprintf(format, args...)}
}

// Parsed 是一条规范化后的规则。
type Parsed struct {
	Type    string
	Matcher []string
	Target  string
	Params  []string
}

func splitTop(s string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	for _, ch := range s {
		if ch == '(' {
			depth++
		} else if ch == ')' && depth > 0 {
			depth--
		}
		if ch == ',' && depth == 0 {
			if p := strings.TrimSpace(cur.String()); p != "" {
				out = append(out, p)
			}
			cur.Reset()
			continue
		}
		cur.WriteRune(ch)
	}
	if p := strings.TrimSpace(cur.String()); p != "" {
		out = append(out, p)
	}
	return out
}

// Normalize 校验并规范化一条规则。
func Normalize(text string) (*Parsed, error) {
	if strings.ContainsAny(text, "\n\r\t#") {
		return nil, ruleErr("规则不能包含换行、制表符或 #")
	}
	s := strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if s == "" {
		return nil, ruleErr("规则为空")
	}
	if len([]rune(s)) > 300 {
		return nil, ruleErr("规则过长（上限 300 字符）")
	}
	if strings.Count(s, "(") != strings.Count(s, ")") {
		return nil, ruleErr("括号不配对")
	}

	parts := splitTop(s)
	if len(parts) < 2 {
		return nil, ruleErr("格式应为「类型,匹配值,策略」，例如 DOMAIN-SUFFIX,example.com,DIRECT")
	}

	rtype := strings.ToUpper(parts[0])
	if rtype == "MATCH" {
		return nil, ruleErr("不能自定义 MATCH：它会吞掉后面所有规则，兜底规则由程序维护")
	}
	if !typeRe.MatchString(rtype) {
		return nil, ruleErr("规则类型 %q 不合法（应为大写字母与连字符）", parts[0])
	}
	if !allowedTypeSet[rtype] {
		return nil, ruleErr("不支持的规则类型 %s", rtype)
	}

	ti := -1
	for i := len(parts) - 1; i >= 1; i-- {
		if allowedTargetSet[strings.ToUpper(parts[i])] {
			ti = i
			break
		}
	}
	if ti < 0 {
		return nil, ruleErr("策略必须是 %s 之一，当前规则里没有找到", strings.Join(AllowedTargets, " / "))
	}
	target := strings.ToUpper(parts[ti])
	extras := parts[ti+1:]
	for _, e := range extras {
		if !allowedParamSet[strings.ToLower(e)] {
			keys := make([]string, 0, len(allowedParamSet))
			for k := range allowedParamSet {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return nil, ruleErr("不认识的规则参数 %q（支持：%s）", e, strings.Join(keys, "、"))
		}
	}

	matcher := parts[1:ti]
	if len(matcher) == 0 && rtype != "NETWORK" {
		return nil, ruleErr("缺少匹配值：格式应为「类型,匹配值,策略」")
	}
	var dup []string
	for _, m := range matcher {
		if allowedTargetSet[strings.ToUpper(m)] {
			dup = append(dup, m)
		}
	}
	if len(dup) > 0 {
		return nil, ruleErr("一条规则只能有一个策略，当前出现了多个：%s", strings.Join(dup, "、"))
	}
	if rtype == "AND" || rtype == "OR" || rtype == "NOT" {
		if len(matcher) != 1 || !(strings.HasPrefix(matcher[0], "((") && strings.HasSuffix(matcher[0], "))")) {
			return nil, ruleErr("%s 的匹配值必须是双层括号包起来的子规则列表，如 AND,((DOMAIN,a.com),(NETWORK,tcp)),DIRECT", rtype)
		}
	}
	for _, m := range matcher {
		if strings.ToUpper(strings.TrimSpace(m)) == "MATCH" {
			return nil, ruleErr("子规则里不能出现 MATCH")
		}
	}
	return &Parsed{Type: rtype, Matcher: matcher, Target: target, Params: extras}, nil
}

// NormalizeStr 规范化后返回可直接写进内核配置的字符串。
func NormalizeStr(text string) (string, error) {
	p, err := Normalize(text)
	if err != nil {
		return "", err
	}
	parts := make([]string, 0, 2+len(p.Matcher)+len(p.Params))
	parts = append(parts, p.Type)
	parts = append(parts, p.Matcher...)
	parts = append(parts, p.Target)
	parts = append(parts, p.Params...)
	return strings.Join(parts, ","), nil
}

// Render 把自定义规则列表渲染成内核规则字符串数组（保持顺序，跳过停用或坏规则）。
func Render(custom []map[string]any) []string {
	var out []string
	for _, item := range custom {
		if item == nil || !util.BoolOr(item, "enabled", true) {
			continue
		}
		rule := util.Str(item, "rule")
		norm, err := NormalizeStr(rule)
		if err != nil {
			continue
		}
		out = append(out, norm)
	}
	return out
}

// QuickRuleForHost 根据活跃连接的 host（域名或 IP）与目标策略生成规范规则字符串。
func QuickRuleForHost(host, target string) (string, error) {
	h := strings.TrimSpace(host)
	h = strings.Trim(h, "[]")
	if h == "" || h == "—" {
		return "", ruleErr("无效的目标主机")
	}
	t := strings.ToUpper(strings.TrimSpace(target))
	if !allowedTargetSet[t] {
		return "", ruleErr("不支持的策略 %q", target)
	}
	if ip := net.ParseIP(h); ip != nil {
		if ip.To4() != nil {
			return NormalizeStr(fmt.Sprintf("IP-CIDR,%s/32,%s,no-resolve", ip.To4().String(), t))
		}
		return NormalizeStr(fmt.Sprintf("IP-CIDR6,%s/128,%s,no-resolve", ip.String(), t))
	}
	// 去除末尾点与端口号
	h = strings.TrimSuffix(h, ".")
	if idx := strings.LastIndex(h, ":"); idx > 0 {
		h = h[:idx]
	}
	return NormalizeStr(fmt.Sprintf("DOMAIN-SUFFIX,%s,%s", h, t))
}
