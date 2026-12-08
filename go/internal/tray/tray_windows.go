//go:build windows

package tray

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"image/png"
	"runtime"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

//go:embed icon_base.png
var trayBasePNG []byte

const (
	wmNull          = 0x0000
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmTimer         = 0x0113
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205
	wmApp           = 0x8000
	wmTrayCallback  = wmApp + 1
	wmTrayRefresh   = wmApp + 2

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100

	cmdShow      = 1001
	cmdToggle    = 1002
	cmdArmRule   = 1003
	cmdArmGlobal = 1004
	cmdArmTun    = 1005
	cmdQuit      = 1009

	timerRefreshID = 1
)

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")

	procGetModuleHandleW        = modKernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW        = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW         = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow           = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW          = modUser32.NewProc("DefWindowProcW")
	procGetMessageW             = modUser32.NewProc("GetMessageW")
	procTranslateMessage        = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW        = modUser32.NewProc("DispatchMessageW")
	procPostMessageW            = modUser32.NewProc("PostMessageW")
	procPostQuitMessage         = modUser32.NewProc("PostQuitMessage")
	procSetTimer                = modUser32.NewProc("SetTimer")
	procKillTimer               = modUser32.NewProc("KillTimer")
	procCreatePopupMenu         = modUser32.NewProc("CreatePopupMenu")
	procDestroyMenu             = modUser32.NewProc("DestroyMenu")
	procAppendMenuW             = modUser32.NewProc("AppendMenuW")
	procSetMenuDefaultItem      = modUser32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu          = modUser32.NewProc("TrackPopupMenu")
	procGetCursorPos            = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow     = modUser32.NewProc("SetForegroundWindow")
	procCreateIconFromResEx     = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon             = modUser32.NewProc("DestroyIcon")
	procShellNotifyIconW        = modShell32.NewProc("Shell_NotifyIconW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type msg struct {
	hWnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

// Tray 管理 Windows 系统托盘图标与右键菜单。
type Tray struct {
	cb      Callbacks
	mu      sync.Mutex
	hwnd    uintptr
	iconOn  uintptr
	iconOff uintptr
	stopped bool
	done    chan struct{}
}

var (
	activeMu   sync.RWMutex
	activeTray *Tray
)

// Start 在独立锁定线程中启动 Windows 托盘消息循环。
func Start(cb Callbacks) *Tray {
	t := &Tray{
		cb:   cb,
		done: make(chan struct{}),
	}
	activeMu.Lock()
	activeTray = t
	activeMu.Unlock()
	go t.run()
	return t
}

// Refresh 异步通知托盘刷新图标与提示文本。
func (t *Tray) Refresh() {
	if t == nil {
		return
	}
	t.mu.Lock()
	h := t.hwnd
	stopped := t.stopped
	t.mu.Unlock()
	if !stopped && h != 0 {
		procPostMessageW.Call(h, wmTrayRefresh, 0, 0)
	}
}

// Stop 移除托盘图标并退出消息循环。
func (t *Tray) Stop() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	t.stopped = true
	h := t.hwnd
	t.mu.Unlock()
	if h != 0 {
		procPostMessageW.Call(h, wmClose, 0, 0)
		<-t.done
	}
}

func (t *Tray) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("LadderTrayMsgWindow")

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInst,
		lpszClassName: clsName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(clsName)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}

	t.iconOn = makeTrayIcon(true)
	t.iconOff = makeTrayIcon(false)

	t.mu.Lock()
	t.hwnd = hwnd
	alreadyStopped := t.stopped
	t.mu.Unlock()

	if alreadyStopped {
		procDestroyWindow.Call(hwnd)
		t.cleanupIcons()
		return
	}

	t.updateIcon(nimAdd)
	procSetTimer.Call(hwnd, timerRefreshID, 2500, 0)

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	procKillTimer.Call(hwnd, timerRefreshID)
	t.removeIcon()
	t.cleanupIcons()
}

func (t *Tray) cleanupIcons() {
	if t.iconOn != 0 {
		procDestroyIcon.Call(t.iconOn)
		t.iconOn = 0
	}
	if t.iconOff != 0 {
		procDestroyIcon.Call(t.iconOff)
		t.iconOff = 0
	}
}

func (t *Tray) curState() State {
	if t.cb.GetState != nil {
		return t.cb.GetState()
	}
	return State{Tooltip: "ladder 代理控制台"}
}

func (t *Tray) updateIcon(action uint32) {
	st := t.curState()
	hIcon := t.iconOff
	if st.ProxyOn {
		hIcon = t.iconOn
	}
	tip := st.Tooltip
	if tip == "" {
		if st.ProxyOn {
			tip = "ladder · 代理运行中"
		} else {
			tip = "ladder · 直连（代理关闭）"
		}
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = hIcon
	u16 := utf16.Encode([]rune(tip))
	if len(u16) >= len(nid.szTip) {
		u16 = u16[:len(nid.szTip)-1]
	}
	copy(nid.szTip[:], u16)
	procShellNotifyIconW.Call(uintptr(action), uintptr(unsafe.Pointer(&nid)))
}

func (t *Tray) removeIcon() {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = t.hwnd
	nid.uID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (t *Tray) showContextMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	st := t.curState()
	appendItem := func(flags uintptr, id uintptr, label string) {
		if label == "" {
			procAppendMenuW.Call(hMenu, flags, id, 0)
			return
		}
		p, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(p)))
	}

	appendItem(mfString, cmdShow, "显示主窗口")
	procSetMenuDefaultItem.Call(hMenu, cmdShow, 0)
	appendItem(mfSeparator, 0, "")
	if st.ProxyOn {
		appendItem(mfString|mfChecked, cmdToggle, "代理已开启（点击关闭）")
	} else {
		appendItem(mfString, cmdToggle, "开启代理")
	}
	appendItem(mfSeparator, 0, "")
	fRule := uintptr(mfString)
	if st.Arm == "rule" || st.Arm == "" {
		fRule |= mfChecked
	}
	fGlobal := uintptr(mfString)
	if st.Arm == "global" {
		fGlobal |= mfChecked
	}
	fTun := uintptr(mfString)
	if st.Arm == "tun" {
		fTun |= mfChecked
	}
	appendItem(fRule, cmdArmRule, "规则分流")
	appendItem(fGlobal, cmdArmGlobal, "全局代理")
	appendItem(fTun, cmdArmTun, "TUN 透明")
	appendItem(mfSeparator, 0, "")
	appendItem(mfString, cmdQuit, "退出 ladder")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(t.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmRightButton|tpmNoNotify|tpmReturnCmd,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		t.hwnd,
		0,
	)
	procPostMessageW.Call(t.hwnd, wmNull, 0, 0)

	switch cmd {
	case cmdShow:
		if t.cb.OnShow != nil {
			go t.cb.OnShow()
		}
	case cmdToggle:
		if t.cb.OnToggleProxy != nil {
			next := !st.ProxyOn
			go func() {
				t.cb.OnToggleProxy(next)
				t.Refresh()
			}()
		}
	case cmdArmRule:
		if t.cb.OnSetArm != nil {
			go func() {
				t.cb.OnSetArm("rule")
				t.Refresh()
			}()
		}
	case cmdArmGlobal:
		if t.cb.OnSetArm != nil {
			go func() {
				t.cb.OnSetArm("global")
				t.Refresh()
			}()
		}
	case cmdArmTun:
		if t.cb.OnSetArm != nil {
			go func() {
				t.cb.OnSetArm("tun")
				t.Refresh()
			}()
		}
	case cmdQuit:
		if t.cb.OnQuit != nil {
			go t.cb.OnQuit()
		}
	}
}

func trayWndProc(hwnd uintptr, msgID uint32, wParam, lParam uintptr) uintptr {
	activeMu.RLock()
	t := activeTray
	activeMu.RUnlock()

	switch msgID {
	case wmTrayCallback:
		if t != nil {
			switch uint32(lParam) {
			case wmLButtonUp, wmLButtonDblClk:
				if t.cb.OnShow != nil {
					go t.cb.OnShow()
				}
			case wmRButtonUp:
				t.showContextMenu()
			}
		}
		return 0
	case wmTrayRefresh, wmTimer:
		if t != nil {
			t.updateIcon(nimModify)
		}
		return 0
	case wmClose:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msgID), wParam, lParam)
	return r
}

// makeTrayIcon 基于内嵌的 32x32 品牌 logo 构造 Win32 托盘 HICON：
// 开启时全彩高亮并叠加右下角绿点，关闭（直连）时微降饱和度并叠加灰点。
func makeTrayIcon(active bool) uintptr {
	const w, h = 32, 32
	const hdrSize = 40
	const xorSize = w * h * 4
	const andSize = (w / 8) * h
	buf := make([]byte, hdrSize+xorSize+andSize)

	binary.LittleEndian.PutUint32(buf[0:4], hdrSize)
	binary.LittleEndian.PutUint32(buf[4:8], w)
	binary.LittleEndian.PutUint32(buf[8:12], h*2) // XOR + AND 高度之和
	binary.LittleEndian.PutUint16(buf[12:14], 1)  // planes
	binary.LittleEndian.PutUint16(buf[14:16], 32) // 32bpp BGRA
	binary.LittleEndian.PutUint32(buf[20:24], xorSize+andSize)

	setPx := func(x, y int, r, g, b, a byte) {
		if x < 0 || x >= w || y < 0 || y >= h {
			return
		}
		row := h - 1 - y // DIB 自底向上
		off := hdrSize + (row*w+x)*4
		buf[off+0] = b
		buf[off+1] = g
		buf[off+2] = r
		buf[off+3] = a
	}

	if img, err := png.Decode(bytes.NewReader(trayBasePNG)); err == nil {
		b := img.Bounds()
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				sx := b.Min.X + x*b.Dx()/w
				sy := b.Min.Y + y*b.Dy()/h
				rr, gg, bb, aa := img.At(sx, sy).RGBA()
				r, g, bl, a := byte(rr>>8), byte(gg>>8), byte(bb>>8), byte(aa>>8)
				if !active && a > 0 {
					// 代理关闭时降低饱和度与亮度，一眼区分状态
					luma := byte((int(r)*30 + int(g)*59 + int(bl)*11) / 100)
					r = byte((int(r)*3 + int(luma)*7) / 10 * 78 / 100)
					g = byte((int(g)*3 + int(luma)*7) / 10 * 78 / 100)
					bl = byte((int(bl)*3 + int(luma)*7) / 10 * 78 / 100)
				}
				setPx(x, y, r, g, bl, a)
			}
		}
	}

	// 右下角状态指示点（绿=代理开启，灰=直连关闭）
	dotR, dotG, dotB := byte(148), byte(163), byte(184)
	if active {
		dotR, dotG, dotB = 34, 211, 138
	}
	cx, cy := 25, 25
	for dy := -5; dy <= 5; dy++ {
		for dx := -5; dx <= 5; dx++ {
			d2 := dx*dx + dy*dy
			if d2 <= 25 {
				if d2 > 16 {
					setPx(cx+dx, cy+dy, 11, 18, 32, 255) // 深色描边增强辨识度
				} else {
					setPx(cx+dx, cy+dy, dotR, dotG, dotB, 255)
				}
			}
		}
	}

	hIcon, _, _ := procCreateIconFromResEx.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		1,          // fIcon = TRUE
		0x00030000, // dwVer
		w, h, 0,
	)
	return hIcon
}
