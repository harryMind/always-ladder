// ladder 主入口（跨平台 Windows / macOS / Linux，纯 Go 零外部依赖）。
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"ladder/internal/app"
	"ladder/internal/platform"
	"ladder/internal/server"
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
	headless := flag.Bool("headless", false, "后台服务模式（不自动打开浏览器）")
	noBrowser := flag.Bool("no-browser", false, "同 --headless")
	force := flag.Bool("force", false, "强制结束已有实例后再启动")
	relaunchWait := flag.Bool("relaunch-wait", false, "等待旧实例释放锁与端口（用于提权或更新重启）")
	rootFlag := flag.String("root", "", "指定项目根目录（包含 ui/ bin/ data/）")
	showVer := flag.Bool("version", false, "输出版本号并退出")
	flag.Parse()

	if *showVer {
		fmt.Printf("ladder v%s (%s/%s)\n", version.Version, platform.OS(), platform.Arch())
		return
	}

	root := resolveRoot(*rootFlag)
	exe, _ := os.Executable()

	// 单实例锁必须最先拿到，早于任何孤儿内核清理和端口绑定！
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
		fmt.Fprintln(os.Stderr, "ladder 已在运行。如需强制重启，请加 --force 启动。")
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
	a.Event(fmt.Sprintf("ladder v%s (%s/%s) 启动%s", version.Version, platform.OS(), platform.Arch(), extra))

	addr := fmt.Sprintf("127.0.0.1:%d", a.WebPort)
	var ln net.Listener
	var lastErr error
	attempts := 1
	if *relaunchWait {
		attempts = 30
	}
	for i := 0; i < attempts; i++ {
		ln, lastErr = net.Listen("tcp", addr)
		if lastErr == nil {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if ln == nil {
		fmt.Fprintf(os.Stderr, "端口 %d 被占用，ladder 可能已在运行：%v\n", a.WebPort, lastErr)
		os.Exit(2)
	}

	srv := server.NewServer(a)
	go func() {
		if err := srv.Serve(ln); err != nil && err.Error() != "http: Server closed" {
			fmt.Fprintf(os.Stderr, "HTTP 服务异常: %v\n", err)
		}
	}()
	url := "http://" + addr
	a.Event("控制面 " + url)
	fmt.Printf("ladder v%s 控制面已就绪：%s\n", version.Version, url)

	go func() {
		_ = a.Start()
	}()

	if !*headless && !*noBrowser && a.Settings().UI()["autoOpen"] != false {
		_ = platform.OpenBrowser(url)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	a.Shutdown()
}
