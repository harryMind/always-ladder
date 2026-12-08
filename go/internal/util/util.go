// Package util 提供原子写、JSON 读写与 map 取值的小工具。
//
// 这里刻意用 map[string]any 承载设置与画像数据：它们来自磁盘上的 JSON、
// 字段会随内核版本增删，强类型结构体反而会在缺字段时丢掉用户数据。
package util

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// AtomicWrite 先写临时文件再改名，避免读到写了一半的 JSON。
func AtomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// WriteJSON 以指定缩进原子写 JSON。
func WriteJSON(path string, v any, indent string) error {
	var (
		b   []byte
		err error
	)
	if indent != "" {
		b, err = json.MarshalIndent(v, "", indent)
	} else {
		b, err = json.Marshal(v)
	}
	if err != nil {
		return err
	}
	return AtomicWrite(path, b)
}

// ReadJSON 读 JSON；文件不存在或格式坏掉时保持 out 不变并返回错误。
func ReadJSON(path string, out any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// Str / Int / Float / Bool / Map / List 是 map[string]any 上的取值助手。
// JSON 数字一律是 float64，所以 Int 必须做一次转换。

func Str(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func StrOr(m map[string]any, k, def string) string {
	if s := Str(m, k); s != "" {
		return s
	}
	return def
}

func Int(m map[string]any, k string) (int, bool) {
	if m == nil {
		return 0, false
	}
	switch v := m[k].(type) {
	case float64:
		return int(v), true
	case float32:
		return int(v), true
	case int:
		return v, true
	case int64:
		return int(v), true
	case json.Number:
		n, err := v.Int64()
		if err != nil {
			return 0, false
		}
		return int(n), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

func IntOr(m map[string]any, k string, def int) int {
	if v, ok := Int(m, k); ok {
		return v
	}
	return def
}

func Float(m map[string]any, k string) (float64, bool) {
	if m == nil {
		return 0, false
	}
	switch v := m[k].(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	}
	return 0, false
}

func Bool(m map[string]any, k string) (bool, bool) {
	if m == nil {
		return false, false
	}
	switch v := m[k].(type) {
	case bool:
		return v, true
	case string:
		return v == "true", true
	}
	return false, false
}

func BoolOr(m map[string]any, k string, def bool) bool {
	if v, ok := Bool(m, k); ok {
		return v
	}
	return def
}

func Map(m map[string]any, k string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[k].(map[string]any); ok {
		return v
	}
	return nil
}

func List(m map[string]any, k string) []any {
	if m == nil {
		return nil
	}
	if v, ok := m[k].([]any); ok {
		return v
	}
	return nil
}

func Maps(m map[string]any, k string) []map[string]any {
	raw := List(m, k)
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		if x, ok := it.(map[string]any); ok {
			out = append(out, x)
		}
	}
	return out
}
