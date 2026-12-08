package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"ladder/internal/app"
	"ladder/internal/platform"
	"ladder/internal/version"
)

// WailsBridge 绑定到 Wails v2 前端的原生 Go 服务（window.go.bridge.WailsBridge.*）。
// 前端通过原生 Wails IPC 直接调用 Go 后端方法，不再依赖本地 HTTP 端口或 fetch 模拟。
type WailsBridge struct {
	app *app.App
	ctx context.Context
}

// NewWailsBridge 创建 Wails 原生绑定对象。
func NewWailsBridge(a *app.App) *WailsBridge {
	return &WailsBridge{app: a}
}

// SetContext 在 Wails OnStartup 中注入运行时上下文。
func (w *WailsBridge) SetContext(ctx context.Context) {
	w.ctx = ctx
}

// Invoke 原生 Wails IPC 统一调用入口（供前端 api() 直接调用 Go 后端）。
func (w *WailsBridge) Invoke(method, path string, body map[string]any) map[string]any {
	_, payload := Dispatch(w.app, method, path, nil, body)
	return payload
}

// PlatformInfo 返回 Wails 运行环境与版本信息。
func (w *WailsBridge) PlatformInfo() map[string]any {
	return map[string]any{
		"wails":   true,
		"os":      platform.OS(),
		"arch":    platform.Arch(),
		"version": version.Version,
	}
}

// CopyText 通过 Wails 原生系统剪贴板写入文本。
func (w *WailsBridge) CopyText(text string) error {
	if w.ctx == nil {
		return fmt.Errorf("wails context not ready")
	}
	return wailsRuntime.ClipboardSetText(w.ctx, text)
}

// OpenExternal 使用系统默认浏览器打开外部链接。
func (w *WailsBridge) OpenExternal(rawURL string) {
	if w.ctx == nil || rawURL == "" {
		return
	}
	wailsRuntime.BrowserOpenURL(w.ctx, rawURL)
}

// SetWindowTheme 同步 Wails 原生窗口暗色/亮色标题栏主题。
func (w *WailsBridge) SetWindowTheme(theme string) {
	if w.ctx == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "dark":
		wailsRuntime.WindowSetDarkTheme(w.ctx)
		wailsRuntime.WindowSetBackgroundColour(w.ctx, 32, 32, 32, 255)
	case "light":
		wailsRuntime.WindowSetLightTheme(w.ctx)
		wailsRuntime.WindowSetBackgroundColour(w.ctx, 243, 243, 243, 255)
	default:
		wailsRuntime.WindowSetSystemDefaultTheme(w.ctx)
	}
}

// SaveBackupFile 打开系统原生存档对话框并导出 JSON 配置备份。
func (w *WailsBridge) SaveBackupFile(redact bool) map[string]any {
	if w.ctx == nil {
		return map[string]any{"ok": false, "error": "wails context not ready"}
	}
	defName := fmt.Sprintf("ladder-backup-%s.json", time.Now().Format("20060102-150405"))
	path, err := wailsRuntime.SaveFileDialog(w.ctx, wailsRuntime.SaveDialogOptions{
		Title:           "导出 ladder 配置备份",
		DefaultFilename: defName,
		Filters:         []wailsRuntime.FileFilter{{DisplayName: "JSON 备份文件 (*.json)", Pattern: "*.json"}},
	})
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if path == "" {
		return map[string]any{"ok": false, "cancelled": true}
	}
	bundle := w.app.ExportBackup(redact)
	raw, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "path": path, "redacted": redact}
}

// OpenBackupFile 打开系统原生文件选择对话框并导入 JSON 配置备份。
func (w *WailsBridge) OpenBackupFile() map[string]any {
	if w.ctx == nil {
		return map[string]any{"ok": false, "error": "wails context not ready"}
	}
	path, err := wailsRuntime.OpenFileDialog(w.ctx, wailsRuntime.OpenDialogOptions{
		Title:   "导入 ladder 配置备份",
		Filters: []wailsRuntime.FileFilter{{DisplayName: "JSON 备份文件 (*.json)", Pattern: "*.json"}},
	})
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if path == "" {
		return map[string]any{"ok": false, "cancelled": true}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	var bundle map[string]any
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return map[string]any{"ok": false, "error": "备份文件 JSON 格式无效：" + err.Error()}
	}
	res, err := w.app.ImportBackup(bundle)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	res["path"] = path
	return res
}
