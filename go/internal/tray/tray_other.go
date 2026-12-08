//go:build !windows

package tray

// Tray 在非 Windows 平台为安全空实现。
type Tray struct{}

func Start(_ Callbacks) *Tray { return &Tray{} }
func (*Tray) Refresh()        {}
func (*Tray) Stop()           {}
