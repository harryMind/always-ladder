package uri

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestConvertMultiProtocolAndBase64(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"US VMess","add":"1.2.3.4","port":"443","id":"11111111-1111-1111-1111-111111111111","aid":"0","net":"ws","type":"none","host":"cdn.example.com","path":"/ws","tls":"tls"}`
	vmessURI := "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON))
	ssURI := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:secret123")) + "@2.3.4.5:8388#JP%20SS"
	vlessURI := "vless://22222222-2222-2222-2222-222222222222@3.4.5.6:443?security=reality&sni=www.microsoft.com&pbk=PUBKEY&sid=abcd&fp=chrome#SG%20Reality"
	trojanURI := "trojan://pass123@4.5.6.7:443?sni=example.com#HK%20Trojan"
	hy2URI := "hy2://hy2pass@5.6.7.8:443?sni=hy2.example.com&insecure=1#TW%20Hy2"

	joined := strings.Join([]string{vmessURI, ssURI, vlessURI, trojanURI, hy2URI}, "\n")
	// 测试明文多行
	y, n, err := ConvertToClashYAML(joined)
	if err != nil || n != 5 {
		t.Fatalf("ConvertToClashYAML plain = (%d, %v)\n%s", n, err, y)
	}
	for _, want := range []string{"US VMess", "JP SS", "SG Reality", "HK Trojan", "TW Hy2", "reality-opts:", `type: "hysteria2"`} {
		if !strings.Contains(y, want) {
			t.Errorf("missing %q in YAML:\n%s", want, y)
		}
	}

	// 测试整段 Base64 订阅
	b64 := base64.StdEncoding.EncodeToString([]byte(joined))
	y2, n2, err2 := ConvertToClashYAML(b64)
	if err2 != nil || n2 != 5 || !strings.Contains(y2, "proxies:") {
		t.Fatalf("ConvertToClashYAML base64 = (%d, %v)", n2, err2)
	}
}
