// Package hotkey 跨平台全局快捷键（Windows 纯 Go Win32 RegisterHotKey，零 CGO）。
package hotkey

import (
	"fmt"
	"strings"
)

const (
	ModAlt   uint32 = 0x0001
	ModCtrl  uint32 = 0x0002
	ModShift uint32 = 0x0004
	ModWin   uint32 = 0x0008
)

// Parse 解析如 "Ctrl+Alt+P"、"Ctrl+Shift+F9" 为 (modifiers, vk)。
func Parse(spec string) (uint32, uint32, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return 0, 0, fmt.Errorf("快捷键为空")
	}
	parts := strings.Split(s, "+")
	var mods uint32
	var vk uint32
	for _, raw := range parts {
		p := strings.ToUpper(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		switch p {
		case "CTRL", "CONTROL":
			mods |= ModCtrl
		case "ALT", "OPTION":
			mods |= ModAlt
		case "SHIFT":
			mods |= ModShift
		case "WIN", "META", "CMD", "SUPER":
			mods |= ModWin
		default:
			if vk != 0 {
				return 0, 0, fmt.Errorf("只能包含一个主键：%s", spec)
			}
			code, ok := parseKeyCode(p)
			if !ok {
				return 0, 0, fmt.Errorf("不支持的按键：%s", raw)
			}
			vk = code
		}
	}
	if mods == 0 || vk == 0 {
		return 0, 0, fmt.Errorf("快捷键需包含修饰键和主键（如 Ctrl+Alt+P）")
	}
	return mods, vk, nil
}

func parseKeyCode(k string) (uint32, bool) {
	if len(k) == 1 {
		c := k[0]
		if (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			return uint32(c), true
		}
	}
	if strings.HasPrefix(k, "F") && len(k) >= 2 && len(k) <= 3 {
		var n int
		if _, err := fmt.Sscanf(k, "F%d", &n); err == nil && n >= 1 && n <= 12 {
			return uint32(0x70 + n - 1), true
		}
	}
	switch k {
	case "SPACE":
		return 0x20, true
	case "TAB":
		return 0x09, true
	case "ENTER":
		return 0x0D, true
	case "ESC", "ESCAPE":
		return 0x1B, true
	}
	return 0, false
}
