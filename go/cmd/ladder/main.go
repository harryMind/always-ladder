// ladder 原生桌面客户端入口（Wails v2 原生 Bind IPC + EventsEmit + Windows WebView2 / macOS WKWebView）。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"ladder/internal/app"
	"ladder/internal/bridge"
	"ladder/internal/hotkey"
	"ladder/internal/platform"
	"ladder/internal/tray"
	"ladder/internal/util"
	"ladder/internal/version"
)

func resolveRoot(flagRoot string) string {
	if flagRoot != "" {
		abs, err := filepath.Abs(flagRoot)
		if err == nil {
			return abs
		}
		return flagRoot
	}
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		if _, err := os.Stat(filepath.Join(dir, "ui", "index.html")); err == nil {
			return dir
		}
		// macOS .app bundle: Contents/MacOS/ladder -> Contents/Resources
		resDir := filepath.Clean(filepath.Join(dir, "..", "Resources"))
		if _, err := os.Stat(filepath.Join(resDir, "ui", "index.html")); err == nil {
			return resDir
		}
	}
	wd, _ := os.Getwd()
	if _, err := os.Stat(filepath.Join(wd, "ui", "index.html")); err == nil {
		return wd
	}
	parent := filepath.Dir(wd)
	if _, err := os.Stat(filepath.Join(parent, "ui", "index.html")); err == nil {
		return parent
	}
	return wd
}

func main() {
	force := flag.Bool("force", false, "强制结束已有实例后再启动")
	relaunchWait := flag.Bool("relaunch-wait", false, "等待旧实例释放锁（用于提权或更新重启）")
	rootFlag := flag.String("root", "", "指定应用资源根目录（包含 ui/ bin/ data/）")
	showVer := flag.Bool("version", false, "输出版本号并退出")
	flag.Parse()

	if *showVer {
		fmt.Printf("ladder v%s (%s/%s)\n", version.Version, platform.OS(), platform.Arch())
		return
	}

	root := resolveRoot(*rootFlag)
	exe, _ := os.Executable()

	// 单实例锁必须最先拿到，早于任何孤儿内核清理！
	if *force {
		if n := platform.KillOtherInstances(exe); n > 0 {
			fmt.Fprintf(os.Stderr, "已结束 %d 个旧实例\n", n)
			time.Sleep(time.Second)
		}
	}
	lockDir := filepath.Join(root, "data")
	got, _ := platform.AcquireSingleInstance(lockDir)
	if !got {
		waitDur := 3 * time.Second
		if *relaunchWait {
			waitDur = 25 * time.Second
		}
		deadline := time.Now().Add(waitDur)
		for !got && time.Now().Before(deadline) {
			time.Sleep(300 * time.Millisecond)
			got, _ = platform.AcquireSingleInstance(lockDir)
		}
	}
	if !got {
		platform.FocusExisting("ladder 代理控制台")
		fmt.Fprintln(os.Stderr, "ladder 已在运行，已为你将窗口提到前台。如需强制重启，请加 --force 启动。")
		os.Exit(2)
	}
	defer platform.ReleaseSingleInstance()

	binPath := filepath.Join(root, "bin", platform.KernelBinaryName())
	killed := platform.KillOrphanKernels(binPath)

	a := app.New(root)
	// 仅 TUN + 代理开启时需要管理员权限；否则普通权限直接运行
	if a.Settings().KernelBool("tun", false) && a.Settings().KernelStr("mode", "rule") != "direct" && !platform.IsAdmin() {
		if platform.RelaunchElevated([]string{"--relaunch-wait"}) {
			return
		}
		a.Settings().Update(map[string]any{"kernel": map[string]any{"tun": false}})
		a.Event("TUN 需要管理员权限：提权被取消，本次以关闭 TUN 继续")
	}

	extra := ""
	if killed > 0 {
		extra = fmt.Sprintf("（清理残留内核 %d 个）", killed)
	}
	a.Event(fmt.Sprintf("ladder v%s (%s/%s) Wails 桌面端启动%s", version.Version, platform.OS(), platform.Arch(), extra))

	wb := bridge.NewWailsBridge(a)
	var appCtx context.Context
	var streamCancel context.CancelFunc
	var quitting atomic.Bool
	var tr *tray.Tray
	var hk *hotkey.Manager

	syncHotkey := func() {
		if hk == nil {
			return
		}
		ui := a.Settings().UI()
		en := util.BoolOr(ui, "hotkeyEnabled", false)
		spec := util.StrOr(ui, "hotkey", "Ctrl+Alt+P")
		if err := hk.Apply(en, spec); err != nil {
			a.Event("全局快捷键设置失败：" + err.Error())
		}
	}

	err := wails.Run(&options.App{
		Title:     "ladder 代理控制台",
		Width:     1280,
		Height:    860,
		MinWidth:  960,
		MinHeight: 640,
		AssetServer: &assetserver.Options{
			Handler: bridge.NewHandler(a),
		},
		Bind: []interface{}{
			wb,
		},
		BackgroundColour: &options.RGBA{R: 32, G: 32, B: 32, A: 255},
		OnStartup: func(ctx context.Context) {
			appCtx = ctx
			wb.SetContext(ctx)
			wb.SetWindowTheme(util.StrOr(a.Settings().UI(), "theme", "system"))

			tr = tray.Start(tray.Callbacks{
				GetState: func() tray.State {
					mode := a.Settings().KernelStr("mode", "rule")
					arm := a.Settings().KernelStr("arm", "rule")
					on := mode != "direct"
					tip := "ladder · 直连（代理关闭）"
					if on {
						lbl := map[string]string{"rule": "规则分流", "global": "全局代理", "tun": "TUN 透明"}[arm]
						if lbl == "" {
							lbl = mode
						}
						tip = fmt.Sprintf("ladder · 已开启（%s）", lbl)
					}
					return tray.State{ProxyOn: on, Arm: arm, Tooltip: tip}
				},
				OnShow: func() {
					if appCtx != nil {
						wailsRuntime.WindowShow(appCtx)
						wailsRuntime.WindowUnminimise(appCtx)
					}
					platform.FocusExisting("ladder 代理控制台")
				},
				OnToggleProxy: func(on bool) {
					_, _ = a.SetProxy(on)
				},
				OnSetArm: func(arm string) {
					_, _ = a.SetArm(arm)
				},
				OnQuit: func() {
					quitting.Store(true)
					if appCtx != nil {
						wailsRuntime.Quit(appCtx)
					}
				},
			})

			hk = hotkey.New(func() {
				curOn := a.Settings().KernelStr("mode", "rule") != "direct"
				_, _ = a.SetProxy(!curOn)
			})
			syncHotkey()

			a.SetOnChange(func(reason string) {
				if tr != nil {
					tr.Refresh()
				}
				if reason == "ui" || reason == "import" {
					wb.SetWindowTheme(util.StrOr(a.Settings().UI(), "theme", "system"))
					syncHotkey()
				}
				if appCtx != nil {
					wailsRuntime.EventsEmit(appCtx, "ladder:changed", reason)
				}
			})

			// 通过 mihomo WebSocket /traffic 实时推送速率到 Wails 前端
			sctx, cancel := context.WithCancel(ctx)
			streamCancel = cancel
			go a.TrafficSampler().Stream(sctx, a.Kernel(), func(m map[string]any) {
				if appCtx != nil {
					wailsRuntime.EventsEmit(appCtx, "ladder:traffic", m)
				}
			})

			go func() {
				_ = a.Start()
				tr.Refresh()
			}()
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if !quitting.Load() && a.Settings().UIBool("closeToTray", true) {
				wailsRuntime.WindowHide(ctx)
				return true
			}
			return false
		},
		OnShutdown: func(_ context.Context) {
			if streamCancel != nil {
				streamCancel()
			}
			if hk != nil {
				hk.Stop()
			}
			if tr != nil {
				tr.Stop()
			}
			a.Shutdown()
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			Theme:                windows.SystemDefault,
		},
		Mac: &mac.Options{
			TitleBar: mac.TitleBarDefault(),
			About: &mac.AboutInfo{
				Title:   "ladder 代理控制台",
				Message: "v" + version.Version + " · 本地代理编排桌面客户端",
			},
		},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "启动桌面窗口失败: %v\n", err)
		a.Shutdown()
		os.Exit(1)
	}
}
