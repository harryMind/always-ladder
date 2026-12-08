// Package platform 封装 Windows / macOS / Linux 的操作系统差异：
// 单实例锁、孤儿内核清理、提权、内核随父退出、开机自启、系统代理、局域网 IP 探测。
package platform

import (
	"net"
	"runtime"
	"sort"
	"strings"
)

// KernelBinaryName 返回当前平台 mihomo 可执行文件名。
func KernelBinaryName() string {
	if runtime.GOOS == "windows" {
		return "mihomo.exe"
	}
	return "mihomo"
}

// OS 返回当前运行平台（windows / darwin / linux）。
func OS() string { return runtime.GOOS }

// Arch 返回当前运行架构（amd64 / arm64）。
func Arch() string { return runtime.GOARCH }

// DefaultTunDevice 返回默认 TUN 设备名（macOS 必须为 utun* 或由内核自动分配）。
func DefaultTunDevice() string {
	if runtime.GOOS == "darwin" {
		return "utun198"
	}
	return "Ladder"
}

// LocalLANIPs 返回本机可用的局域网私有 IPv4 地址（排除回环、链路本地、fake-ip 与 TUN 虚拟网卡）。
func LocalLANIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		lname := strings.ToLower(ifc.Name)
		if strings.Contains(lname, "ladder") || strings.Contains(lname, "utun") ||
			strings.Contains(lname, "wintun") || strings.Contains(lname, "tun") ||
			strings.Contains(lname, "loopback") || strings.Contains(lname, "wsl") ||
			strings.Contains(lname, "vethernet") || strings.Contains(lname, "docker") {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			// 排除 mihomo fake-ip 网段 198.18.0.0/15
			if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
				continue
			}
			isPriv := ip4[0] == 10 ||
				(ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) ||
				(ip4[0] == 192 && ip4[1] == 168)
			if !isPriv {
				continue
			}
			s := ip4.String()
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		// 192.168.* 优先展示，最常见家用/办公局域网
		pi := strings.HasPrefix(out[i], "192.168.")
		pj := strings.HasPrefix(out[j], "192.168.")
		if pi != pj {
			return pi
		}
		return out[i] < out[j]
	})
	return out
}
