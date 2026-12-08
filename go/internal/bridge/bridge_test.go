package bridge

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"ladder/internal/app"
)

func TestBridgeInProcessEndpoints(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "ui", "js"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "ui", "index.html"), []byte("<html>ladder</html>"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "ui", "styles.css"), []byte("body{margin:0}"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "ui", "js", "main.js"), []byte("export const ok = 1;"), 0o644)

	a := app.New(root)
	defer a.Shutdown()
	h := NewHandler(a)

	// GET static index, css & ES module js
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || w.Body.String() != "<html>ladder</html>" {
		t.Fatalf("GET / = %d %q", w.Code, w.Body.String())
	}
	wCSS := httptest.NewRecorder()
	h.ServeHTTP(wCSS, httptest.NewRequest("GET", "/styles.css", nil))
	if wCSS.Code != 200 || wCSS.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("GET /styles.css = %d ct=%q", wCSS.Code, wCSS.Header().Get("Content-Type"))
	}
	wJS := httptest.NewRecorder()
	h.ServeHTTP(wJS, httptest.NewRequest("GET", "/js/main.js", nil))
	if wJS.Code != 200 || wJS.Header().Get("Content-Type") != "application/javascript; charset=utf-8" {
		t.Fatalf("GET /js/main.js = %d ct=%q", wJS.Code, wJS.Header().Get("Content-Type"))
	}

	// GET core APIs
	for _, ep := range []string{"/api/status", "/api/settings", "/api/nodes", "/api/regions", "/api/traffic", "/api/rules", "/api/rulestats", "/api/history", "/api/update", "/api/capture", "/api/logs"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", ep, nil))
		if w.Code != 200 {
			t.Errorf("GET %s = %d body=%s", ep, w.Code, w.Body.String())
		}
		var env map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil || env["ok"] != true {
			t.Errorf("GET %s invalid json: %s", ep, w.Body.String())
		}
	}

	post := func(ep string, payload any) *httptest.ResponseRecorder {
		b, _ := json.Marshal(payload)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", ep, bytes.NewReader(b)))
		return w
	}
	if w := post("/api/rules", map[string]any{"action": "add", "rule": "DOMAIN-SUFFIX,example.com,DIRECT"}); w.Code != 200 {
		t.Errorf("POST /api/rules valid = %d %s", w.Code, w.Body.String())
	}
	if w := post("/api/rules", map[string]any{"action": "add", "rule": "MATCH,DIRECT"}); w.Code != 400 {
		t.Errorf("POST /api/rules MATCH expected 400, got %d", w.Code)
	}
	if w := post("/api/arm", map[string]any{"arm": "global"}); w.Code != 200 {
		t.Errorf("POST /api/arm = %d %s", w.Code, w.Body.String())
	}
	if w := post("/api/mode", map[string]any{"mode": "direct"}); w.Code != 200 {
		t.Errorf("POST /api/mode = %d %s", w.Code, w.Body.String())
	}
	if w := post("/api/mode", map[string]any{"mode": "invalid"}); w.Code != 400 {
		t.Errorf("POST /api/mode invalid expected 400, got %d", w.Code)
	}

	// Test WailsBridge native Invoke for P1 & P2 endpoints
	wb := NewWailsBridge(a)
	if r := wb.Invoke("GET", "/geodata", nil); r["ok"] != true {
		t.Errorf("WailsBridge GET /geodata failed: %v", r)
	}
	if r := wb.Invoke("POST", "/rules/quick", map[string]any{"host": "openai.com", "target": "PROXY"}); r["ok"] != true {
		t.Errorf("WailsBridge POST /rules/quick failed: %v", r)
	}
	if r := wb.Invoke("POST", "/rules/presets", map[string]any{"adBlock": true}); r["ok"] != true {
		t.Errorf("WailsBridge POST /rules/presets failed: %v", r)
	}
	if r := wb.Invoke("POST", "/scenarios", map[string]any{"ai": map[string]any{"enabled": true, "mode": "region", "region": "US"}}); r["ok"] != true {
		t.Errorf("WailsBridge POST /scenarios failed: %v", r)
	}
	if r := wb.Invoke("POST", "/nodes/favorite", map[string]any{"shell": "N-12345678"}); r["ok"] != true {
		t.Errorf("WailsBridge POST /nodes/favorite failed: %v", r)
	}
	if r := wb.Invoke("POST", "/dns", map[string]any{"enhancedMode": "redir-host", "leakProtect": true}); r["ok"] != true {
		t.Errorf("WailsBridge POST /dns failed: %v", r)
	}
	bak := wb.Invoke("GET", "/backup?redact=1", nil)
	if bak["ok"] != true {
		t.Errorf("WailsBridge GET /backup failed: %v", bak)
	}
	if data, ok := bak["data"].(map[string]any); ok {
		if r := wb.Invoke("POST", "/backup/import", data); r["ok"] != true {
			t.Errorf("WailsBridge POST /backup/import failed: %v", r)
		}
	}
}
