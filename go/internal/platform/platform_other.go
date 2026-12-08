//go:build !windows && !darwin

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
func IsAdmin() bool               { return os.Geteuid() == 0 }
func RelaunchElevated(_ []string) bool {
	return false
}
func OpenBrowser(targetURL string) error {
	return exec.Command("xdg-open", targetURL).Start()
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
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		if strings.Contains(strings.Join(fields[1:], " "), want) {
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
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 || pid == me {
			continue
		}
		if strings.Contains(strings.Join(fields[1:], " "), want) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			n++
		}
	}
	return n
}
func SetAutoStart(_ bool, _ string) error          { return fmt.Errorf("当前平台不支持自动设置开机自启") }
func SetSystemProxy(_ bool, _ string, _ int) error { return nil }
func GetSystemProxy() (bool, string)               { return false, "" }
