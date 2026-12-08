package hotkey

import "testing"

func TestParseHotkey(t *testing.T) {
	mods, vk, err := Parse("Ctrl+Alt+P")
	if err != nil || mods != (ModCtrl|ModAlt) || vk != 'P' {
		t.Fatalf("Parse Ctrl+Alt+P = (%x, %x, %v)", mods, vk, err)
	}
	mods2, vk2, err2 := Parse("ctrl+shift+f12")
	if err2 != nil || mods2 != (ModCtrl|ModShift) || vk2 != 0x7B {
		t.Fatalf("Parse ctrl+shift+f12 = (%x, %x, %v)", mods2, vk2, err2)
	}
	if _, _, err := Parse("P"); err == nil {
		t.Fatalf("expected error without modifier")
	}
}
