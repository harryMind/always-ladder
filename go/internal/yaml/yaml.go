// Package yaml 是一个"只覆盖本项目用到的结构"的 YAML 发射器。
//
// 为什么不用 gopkg.in/yaml.v3：内核配置的结构与顺序由我们完全掌控，
// 手写发射器可以保证 key 的顺序、引号风格和 Python 版完全一致，
// 便于对照排查，也少一个依赖。
package yaml

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// OM 是保持插入顺序的 map。
type OM struct {
	Keys []string
	Vals map[string]any
}

func NewOM() *OM { return &OM{Vals: map[string]any{}} }

func (o *OM) Set(k string, v any) *OM {
	if _, ok := o.Vals[k]; !ok {
		o.Keys = append(o.Keys, k)
	}
	o.Vals[k] = v
	return o
}

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_.\-!]+$`)

func scalar(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		b, _ := json.Marshal(x) // JSON 字符串与 YAML 双引号风格一致，且会转义
		return string(b)
	}
	b, err := json.Marshal(fmt.Sprint(v))
	if err != nil {
		return `""`
	}
	return string(b)
}

func emit(sb *strings.Builder, v any, indent int) {
	pad := strings.Repeat("  ", indent)
	switch x := v.(type) {
	case *OM:
		if len(x.Keys) == 0 {
			sb.WriteString(pad + "{}\n")
			return
		}
		for _, k := range x.Keys {
			val := x.Vals[k]
			key := k
			if !plainKey.MatchString(k) {
				key = scalar(k)
			}
			switch child := val.(type) {
			case *OM:
				if len(child.Keys) > 0 {
					sb.WriteString(pad + key + ":\n")
					emit(sb, child, indent+1)
				} else {
					sb.WriteString(pad + key + ": {}\n")
				}
			case []any:
				if len(child) > 0 {
					sb.WriteString(pad + key + ":\n")
					emit(sb, child, indent+1)
				} else {
					sb.WriteString(pad + key + ": []\n")
				}
			default:
				sb.WriteString(pad + key + ": " + scalar(val) + "\n")
			}
		}
	case []any:
		for _, it := range x {
			switch child := it.(type) {
			case *OM:
				if len(child.Keys) > 0 {
					var sub strings.Builder
					emit(&sub, child, indent+1)
					lines := strings.Split(strings.TrimRight(sub.String(), "\n"), "\n")
					sb.WriteString(pad + "- " + strings.TrimSpace(lines[0]) + "\n")
					for _, ln := range lines[1:] {
						sb.WriteString(ln + "\n")
					}
				} else {
					sb.WriteString(pad + "- {}\n")
				}
			case []any:
				if len(child) > 0 {
					sb.WriteString(pad + "-\n")
					emit(sb, child, indent+1)
				} else {
					sb.WriteString(pad + "- []\n")
				}
			default:
				sb.WriteString(pad + "- " + scalar(child) + "\n")
			}
		}
	default:
		sb.WriteString(pad + scalar(v) + "\n")
	}
}

// Marshal 渲染成 YAML 文本。
func Marshal(v any) string {
	var sb strings.Builder
	emit(&sb, v, 0)
	return sb.String()
}

// Obj 是构造 *OM 的简写：Obj("a", 1, "b", "x")。
func Obj(kv ...any) *OM {
	o := NewOM()
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(fmt.Sprint(kv[i]), kv[i+1])
	}
	return o
}
