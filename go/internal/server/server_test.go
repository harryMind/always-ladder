package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"ladder/internal/app"
)

func TestAPIEndpoints(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "ui"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "ui", "index.html"), []byte("<html>ladder</html>"), 0o644)

	a := app.New(root)
	defer a.Shutdown()
	h := NewHandler(a)

	// GET static index
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 || w.Body.String() != "<html>ladder</html>" {
		t.Fatalf("GET / = %d %q", w.Code, w.Body.String())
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

	// POST /api/rules add & reject MATCH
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
}
