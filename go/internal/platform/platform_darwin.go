//go:build darwin

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

var lockFile *os.File

// AcquireSingleInstance 在 macOS 上使用 flock 持有排他文件锁，进程退出或崩溃时内核自动释放。
func AcquireSingleInstance(lockDir string) (bool, error) {
	if lockDir == "" {
		lockDir = os.TempDir()
	}
	if err := os.MkdirAll(lockDir, 0o755); err != nil {
		return true, err
	}
	p := filepath.Join(lockDir, "ladder.lock")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return false, nil
	}
	_ = f.Truncate(0)
	_, _ = f.WriteString(fmt.Sprintf("%d\n", os.Getpid()))
	lockFile = f
	return true, nil
}

func ReleaseSingleInstance() {
	if lockFile != nil {
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
		lockFile = nil
	}
}

func FocusExisting(_ string) bool { return false }

func IsAdmin() bool { return os.Geteuid() == 0 }

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// RelaunchElevated 通过 macOS 系统提权弹窗（osascript administrator privileges）拉起 root 实例。
func RelaunchElevated(extraArgs []string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	var parts []string
	parts = append(parts, shellQuote(exe))
	for _, a := range os.Args[1:] {
		if a != "--relaunch-wait" {
			parts = append(parts, shellQuote(a))
		}
	}
	for _, a := range extraArgs {
		parts = append(parts, shellQuote(a))
	}
	shellCmd := strings.Join(parts, " ") + " >/dev/null 2>&1 &"
	script := fmt.Sprintf(`do shell script %q with administrator privileges`, shellCmd)
	cmd := exec.Command("osascript", "-e", script)
	return cmd.Run() == nil
}

func OpenBrowser(targetURL string) error {
	return exec.Command("open", targetURL).Start()
}

func ConfigureKernelCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func BindKernelToParent(pid int) func() {
	return func() {
		if pid > 0 {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}
}

func KillOrphanKernels(binPath string) int {
	want := strings.TrimSpace(binPath)
	if want == "" {
		return 0
	}
	out, err := exec.Command("ps", "-eo", "pid=,args=").Output()
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		args := strings.Join(fields[1:], " ")
		if strings.Contains(args, want) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			n++
		}
	}
	return n
}

func KillOtherInstances(exePath string) int {
	want := strings.TrimSpace(exePath)
	if want == "" {
		return 0
	}
	me := os.Getpid()
	out, err := exec.Command("ps", "-eo", "pid=,args=").Output()
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 || pid == me {
			continue
		}
		args := strings.Join(fields[1:], " ")
		if strings.Contains(args, want) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			n++
		}
	}
	return n
}

// SetAutoStart 读写 ~/Library/LaunchAgents/com.ladder-tool.ladder.plist。
func SetAutoStart(enable bool, exePath string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, "Library", "LaunchAgents")
	plist := filepath.Join(dir, "com.ladder-tool.ladder.plist")
	if !enable {
		_ = exec.Command("launchctl", "unload", plist).Run()
		_ = os.Remove(plist)
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>com.ladder-tool.ladder</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>--headless</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <false/>
</dict>
</plist>
`, exePath)
	if err := os.WriteFile(plist, []byte(content), 0o644); err != nil {
		return err
	}
	_ = exec.Command("launchctl", "load", plist).Run()
	return nil
}
