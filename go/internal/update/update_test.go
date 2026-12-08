package update

import "testing"

func TestVersionCompareAndHostWhitelist(t *testing.T) {
	if !IsNewer("v0.3.0", "0.2.2") {
		t.Error("expected 0.3.0 > 0.2.2")
	}
	if IsNewer("0.2.2", "0.2.2") {
		t.Error("same version should not be newer")
	}
	if !IsNewer("0.2.2", "0.2.2-beta.1") {
		t.Error("stable should be newer than prerelease")
	}
	if !HostOK("https://api.github.com/repos/a/b/releases/latest") {
		t.Error("api.github.com should be allowed")
	}
	if !HostOK("https://objects.githubusercontent.com/foo") {
		t.Error("githubusercontent.com should be allowed")
	}
	if HostOK("http://github.com/a/b") || HostOK("https://evil.example.com/x") {
		t.Error("non-https or non-github host must be rejected")
	}
}
