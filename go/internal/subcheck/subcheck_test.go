package subcheck

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckParsesUserinfoInSingleRequest(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Subscription-Userinfo", "upload=100; download=200; total=1000; expire=1900000000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxies:\n  - {name: US-1, type: ss, server: 1.1.1.1, port: 443}\n  - {name: JP-1, type: ss, server: 2.2.2.2, port: 443}\n"))
	}))
	defer srv.Close()

	res := Check(srv.URL, []int{0}, 5*time.Second)
	if res["ok"] != true {
		t.Fatalf("expected ok=true, got %#v", res)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("expected exactly 1 HTTP request, got %d", hits)
	}
	if res["count"] != 2 {
		t.Fatalf("expected count=2, got %#v", res["count"])
	}
	info, ok := res["info"].(map[string]any)
	if !ok || info == nil {
		t.Fatalf("expected parsed userinfo in Check response, got %#v", res["info"])
	}
	if info["total"] != float64(1000) || info["download"] != float64(200) || info["via"] != "直连" {
		t.Fatalf("unexpected userinfo: %#v", info)
	}
}

func TestCheckRejectsHTMLAndAuthErrors(t *testing.T) {
	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<!DOCTYPE html><html><body>login</body></html>"))
	}))
	defer htmlSrv.Close()

	res := Check(htmlSrv.URL, []int{0}, 5*time.Second)
	if res["ok"] != false || res["message"] != "返回的是网页而非订阅内容" {
		t.Fatalf("expected HTML rejection, got %#v", res)
	}

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"token is error"}`))
	}))
	defer errSrv.Close()

	res2 := Check(errSrv.URL, []int{0}, 5*time.Second)
	if res2["ok"] != false || res2["status"] != 403 || res2["message"] != "HTTP 403：token is error" {
		t.Fatalf("expected 403 error message, got %#v", res2)
	}
}
