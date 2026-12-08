//go:build windows

package platform

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const (
	errorAlreadyExists = 183
	mutexName          = `Local\ladder-tool-singleton`
	createNoWindow     = 0x08000000
	processAllAccess   = 0x1F0FFF
	jobObjectExtLimit  = 9
	killOnJobClose     = 0x00002000
)

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modWinInet  = syscall.NewLazyDLL("wininet.dll")

	procCreateMutexW            = modKernel32.NewProc("CreateMutexW")
	procCloseHandle             = modKernel32.NewProc("CloseHandle")
	procCreateJobObjectW        = modKernel32.NewProc("CreateJobObjectW")
	procSetInfoJobObject        = modKernel32.NewProc("SetInformationJobObject")
	procOpenProcess             = modKernel32.NewProc("OpenProcess")
	procAssignProcessToJobObj   = modKernel32.NewProc("AssignProcessToJobObject")
	procFindWindowW             = modUser32.NewProc("FindWindowW")
	procShowWindow              = modUser32.NewProc("ShowWindow")
	procSetForegroundWindow     = modUser32.NewProc("SetForegroundWindow")
	procIsUserAnAdmin           = modShell32.NewProc("IsUserAnAdmin")
	procShellExecuteW           = modShell32.NewProc("ShellExecuteW")
	procInternetSetOptionW      = modWinInet.NewProc("InternetSetOptionW")

	singletonHandle uintptr
)

// AcquireSingleInstance 尝试拿到命名 Mutex。返回 (true, nil) 表示唯一实例，(false, nil) 表示已有实例。
func AcquireSingleInstance(_ string) (bool, error) {
	namePtr, err := syscall.UTF16PtrFromString(mutexName)
	if err != nil {
		return true, err
	}
	h, _, lastErr := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(namePtr)))
	if h == 0 {
		return true, lastErr
	}
	if errno, ok := lastErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		procCloseHandle.Call(h)
		return false, nil
	}
	singletonHandle = h
	return true, nil
}

func ReleaseSingleInstance() {
	if singletonHandle != 0 {
		procCloseHandle.Call(singletonHandle)
		singletonHandle = 0
	}
}

func FocusExisting(title string) bool {
	if title == "" {
		title = "ladder 代理控制台"
	}
	tPtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return false
	}
	h, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(tPtr)))
	if h == 0 {
		return false
	}
	procShowWindow.Call(h, 5) // SW_SHOW（收托盘隐藏时先显窗）
	procShowWindow.Call(h, 9) // SW_RESTORE
	procSetForegroundWindow.Call(h)
	return true
}

func IsAdmin() bool {
	r, _, _ := procIsUserAnAdmin.Call()
	return r != 0
}

func quoteWinArg(s string) string {
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func RelaunchElevated(extraArgs []string) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	var args []string
	for _, a := range os.Args[1:] {
		if a != "--relaunch-wait" {
			args = append(args, a)
		}
	}
	args = append(args, extraArgs...)
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = quoteWinArg(a)
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	params, _ := syscall.UTF16PtrFromString(strings.Join(quoted, " "))
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(params)), 0, 1)
	return r > 32
}

func OpenBrowser(targetURL string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Start()
}

func ConfigureKernelCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

type jobObjectBasicLimit struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type jobObjectExtendedLimit struct {
	BasicLimitInformation jobObjectBasicLimit
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

// BindKernelToParent 将内核进程绑定到 Windows Job Object，父进程退出时内核随父退出。
func BindKernelToParent(pid int) func() {
	job, _, _ := procCreateJobObjectW.Call(0, 0)
	if job == 0 {
		return func() {}
	}
	var info jobObjectExtendedLimit
	info.BasicLimitInformation.LimitFlags = killOnJobClose
	procSetInfoJobObject.Call(job, jobObjectExtLimit, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	hProc, _, _ := procOpenProcess.Call(processAllAccess, 0, uintptr(pid))
	if hProc != 0 {
		procAssignProcessToJobObj.Call(job, hProc)
		procCloseHandle.Call(hProc)
	}
	return func() {
		procCloseHandle.Call(job)
	}
}

type winProcInfo struct {
	ProcessID      int    `json:"ProcessId"`
	ExecutablePath string `json:"ExecutablePath"`
}

func listWinProcs(filter string) []winProcInfo {
	ps := fmt.Sprintf("Get-CimInstance Win32_Process %s | Select-Object ProcessId,ExecutablePath | ConvertTo-Json -Compress", filter)
	cmd := exec.Command("powershell", "-NoProfile", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	s := strings.TrimSpace(string(out))
	if s == "" || strings.EqualFold(s, "null") {
		return nil
	}
	var list []winProcInfo
	if strings.HasPrefix(s, "[") {
		_ = json.Unmarshal([]byte(s), &list)
	} else {
		var one winProcInfo
		if json.Unmarshal([]byte(s), &one) == nil {
			list = append(list, one)
		}
	}
	return list
}

func KillOrphanKernels(binPath string) int {
	want := strings.ToLower(strings.TrimSpace(binPath))
	if want == "" {
		return 0
	}
	n := 0
	for _, p := range listWinProcs(`-Filter "Name='mihomo.exe'"`) {
		if strings.ToLower(strings.TrimSpace(p.ExecutablePath)) == want {
			cmd := exec.Command("taskkill", "/PID", fmt.Sprint(p.ProcessID), "/F")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
			_ = cmd.Run()
			n++
		}
	}
	return n
}

func KillOtherInstances(exePath string) int {
	want := strings.ToLower(strings.TrimSpace(exePath))
	if want == "" {
		return 0
	}
	me := os.Getpid()
	n := 0
	for _, p := range listWinProcs("") {
		if p.ProcessID == 0 || p.ProcessID == me {
			continue
		}
		if strings.ToLower(strings.TrimSpace(p.ExecutablePath)) == want {
			cmd := exec.Command("taskkill", "/PID", fmt.Sprint(p.ProcessID), "/F")
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
			_ = cmd.Run()
			n++
		}
	}
	return n
}

func SetAutoStart(enable bool, exePath string) error {
	key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	var cmd *exec.Cmd
	if enable {
		cmd = exec.Command("reg", "add", key, "/v", "ladder", "/t", "REG_SZ", "/d", fmt.Sprintf(`"%s"`, exePath), "/f")
	} else {
		cmd = exec.Command("reg", "delete", key, "/v", "ladder", "/f")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	err := cmd.Run()
	if !enable {
		return nil
	}
	return err
}

const (
	winInetSettingsPath  = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
	winProxyBypassList   = "localhost;127.*;10.*;172.16.*;172.17.*;172.18.*;172.19.*;172.20.*;172.21.*;172.22.*;172.23.*;172.24.*;172.25.*;172.26.*;172.27.*;172.28.*;172.29.*;172.30.*;172.31.*;192.168.*;<local>"
	internetOptionRefresh         = 37
	internetOptionSettingsChanged = 39
)

// SetSystemProxy 设置或关闭 Windows 用户级系统代理，并立即通知 WinINet 刷新。
func SetSystemProxy(enable bool, host string, port int) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, winInetSettingsPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	if enable {
		if host == "" {
			host = "127.0.0.1"
		}
		if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
			return err
		}
		if err := k.SetStringValue("ProxyServer", fmt.Sprintf("%s:%d", host, port)); err != nil {
			return err
		}
		if err := k.SetStringValue("ProxyOverride", winProxyBypassList); err != nil {
			return err
		}
	} else {
		if err := k.SetDWordValue("ProxyEnable", 0); err != nil {
			return err
		}
	}
	procInternetSetOptionW.Call(0, internetOptionSettingsChanged, 0, 0)
	procInternetSetOptionW.Call(0, internetOptionRefresh, 0, 0)
	return nil
}

// GetSystemProxy 读取当前 Windows 用户级系统代理开关与地址。
func GetSystemProxy() (bool, string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, winInetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		return false, ""
	}
	defer k.Close()
	en, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil {
		return false, ""
	}
	srv, _, _ := k.GetStringValue("ProxyServer")
	return en != 0, strings.TrimSpace(srv)
}
