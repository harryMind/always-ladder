package platform

import (
	"net"
	"strings"
	"testing"
)

func TestLocalLANIPsOnlyPrivateV4(t *testing.T) {
	ips := LocalLANIPs()
	for _, s := range ips {
		ip := net.ParseIP(s)
		if ip == nil || ip.To4() == nil {
			t.Fatalf("expected valid IPv4, got %q", s)
		}
		if ip.IsLoopback() || strings.HasPrefix(s, "198.18.") || strings.HasPrefix(s, "169.254.") {
			t.Fatalf("unexpected non-LAN address: %q", s)
		}
	}
}
