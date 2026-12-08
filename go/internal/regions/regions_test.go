package regions

import "testing"

func TestClassifyAndMeta(t *testing.T) {
	cases := []struct {
		name string
		iso  string
	}{
		{"🇺🇸 美国 01", "US"},
		{"🇯🇵 东京节点", "JP"},
		{"香港 IPLC 02", "HK"},
		{"Singapore Fast", "SG"},
		{"俄罗斯莫斯科", "RU"},
		{"剩余流量：88GB", ""},
	}
	for _, tc := range cases {
		got, _ := Classify(tc.name)
		if got != tc.iso {
			t.Errorf("Classify(%q) = %q, want %q", tc.name, got, tc.iso)
		}
	}
	if !IsMetaNode("剩余流量：120GB") {
		t.Error("expected meta node for traffic info")
	}
	if m, ok := Multiplier("2.5x 美国高速"); !ok || m != 2.5 {
		t.Errorf("Multiplier = (%v, %v), want (2.5, true)", m, ok)
	}
}
