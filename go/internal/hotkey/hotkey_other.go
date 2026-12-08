//go:build !windows

package hotkey

// Manager 非 Windows 平台占位实现。
type Manager struct{}

func New(_ func()) *Manager            { return &Manager{} }
func (m *Manager) Apply(_ bool, _ string) error { return nil }
func (m *Manager) Stop()               {}
