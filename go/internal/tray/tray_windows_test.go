//go:build windows

package tray

import "testing"

func TestMakeTrayIconValidHandles(t *testing.T) {
	hOn := makeTrayIcon(true)
	if hOn == 0 {
		t.Fatalf("makeTrayIcon(true) returned 0")
	}
	procDestroyIcon.Call(hOn)

	hOff := makeTrayIcon(false)
	if hOff == 0 {
		t.Fatalf("makeTrayIcon(false) returned 0")
	}
	procDestroyIcon.Call(hOff)
}
