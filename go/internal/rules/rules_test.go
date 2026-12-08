package rules

import "testing"

func TestNormalizeValid(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"domain-suffix, example.com, direct", "DOMAIN-SUFFIX,example.com,DIRECT"},
		{"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve", "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve"},
		{"AND,((DOMAIN,a.com),(NETWORK,tcp)),PROXY", "AND,((DOMAIN,a.com),(NETWORK,tcp)),PROXY"},
		{"PROCESS-NAME,curl,REJECT", "PROCESS-NAME,curl,REJECT"},
	}
	for _, tc := range valid {
		got, err := NormalizeStr(tc.in)
		if err != nil {
			t.Errorf("NormalizeStr(%q) unexpected err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("NormalizeStr(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestNormalizeInvalid(t *testing.T) {
	invalid := []string{
		"",
		"MATCH,PROXY",
		"DOMAIN,a.com,REGION-US",
		"DOMAIN,a.com,DIRECT,PROXY",
		"IP-CIDR,1.2.3.4/32,DIRECT,badparam",
		"AND,(DOMAIN,a.com),DIRECT",
		"DOMAIN,a.com,DIRECT\nMATCH,DIRECT",
		"DOMAIN,a.com,DIRECT # comment",
		"UNKNOWN-TYPE,abc,DIRECT",
	}
	for _, in := range invalid {
		if _, err := NormalizeStr(in); err == nil {
			t.Errorf("NormalizeStr(%q) expected error, got nil", in)
		}
	}
}
