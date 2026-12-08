// Package platform 封装 Windows / macOS / Linux 的操作系统差异：
// 单实例锁、孤儿内核清理、提权、内核随父退出、开机自启、浏览器打开。
package platform

import "runtime"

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
