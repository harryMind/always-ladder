// Package tray 提供纯 Go 原生系统托盘图标与右键菜单（Windows 零 CGO Win32 实现，其他平台安全空实现）。
package tray

// State 描述托盘当前需要展示的代理状态。
type State struct {
	ProxyOn bool
	Arm     string // "rule" | "global" | "tun"
	Tooltip string
}

// Callbacks 定义托盘用户交互回调。
type Callbacks struct {
	GetState      func() State
	OnShow        func()
	OnToggleProxy func(on bool)
	OnSetArm      func(arm string)
	OnQuit        func()
}
