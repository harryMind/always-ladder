//go:build windows

package hotkey

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

const (
	wmHotkey = 0x0312
	wmQuit   = 0x0012
	hkID     = 1
)

var (
	hkUser32             = syscall.NewLazyDLL("user32.dll")
	hkKernel32           = syscall.NewLazyDLL("kernel32.dll")
	procRegisterHotKey   = hkUser32.NewProc("RegisterHotKey")
	procUnregisterHotKey = hkUser32.NewProc("UnregisterHotKey")
	procGetMessageW      = hkUser32.NewProc("GetMessageW")
	procPostThreadMsgW   = hkUser32.NewProc("PostThreadMessageW")
	procGetCurrentTID    = hkKernel32.NewProc("GetCurrentThreadId")
)

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
}

// Manager 管理单个全局快捷键的注册与动态切换。
type Manager struct {
	mu      sync.Mutex
	onPress func()
	tid     uint32
	active  bool
	spec    string
}

// New 创建全局快捷键管理器。
func New(onPress func()) *Manager {
	return &Manager{onPress: onPress}
}

// Apply 根据 enabled/spec 注册或注销快捷键。
func (m *Manager) Apply(enabled bool, spec string) error {
	m.Stop()
	if !enabled {
		return nil
	}
	mods, vk, err := Parse(spec)
	if err != nil {
		return err
	}
	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tid, _, _ := procGetCurrentTID.Call()
		r, _, e := procRegisterHotKey.Call(0, uintptr(hkID), uintptr(mods), uintptr(vk))
		if r == 0 {
			errCh <- fmt.Errorf("注册快捷键 %s 失败（可能已被其他程序占用）: %v", spec, e)
			return
		}
		m.mu.Lock()
		m.tid = uint32(tid)
		m.active = true
		m.spec = spec
		m.mu.Unlock()
		errCh <- nil

		var msg winMsg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			if msg.Message == wmHotkey && msg.WParam == uintptr(hkID) {
				if m.onPress != nil {
					go m.onPress()
				}
			}
		}
		_, _, _ = procUnregisterHotKey.Call(0, uintptr(hkID))
		m.mu.Lock()
		m.active = false
		m.tid = 0
		m.mu.Unlock()
	}()
	return <-errCh
}

// Stop 注销当前快捷键并退出监听线程。
func (m *Manager) Stop() {
	m.mu.Lock()
	tid := m.tid
	active := m.active
	m.mu.Unlock()
	if active && tid != 0 {
		_, _, _ = procPostThreadMsgW.Call(uintptr(tid), wmQuit, 0, 0)
	}
}
