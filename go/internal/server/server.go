// Package server 本地 Web API + 静态页（仅监听 127.0.0.1）。
package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ladder/internal/app"
	"ladder/internal/util"
)

const faviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#0f1419"/><path d="M6 24 L26 8 M12 8 H26 V22" stroke="#58a6ff" stroke-width="3.5" fill="none" stroke-linecap="round"/></svg>`

// NewHandler 创建完整 HTTP 处理器，便于服务启动与 httptest 单元测试。
func NewHandler(a *app.App) http.Handler {
	uiDir := filepath.Join(a.Root, "ui")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if r.Method == http.MethodGet {
			if path == "/" || path == "/index.html" {
				serveStatic(w, uiDir, "index.html")
				return
			}
			if path == "/favicon.ico" {
				w.Header().Set("Content-Type", "image/svg+xml")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(faviconSVG))
				return
			}
			if strings.HasPrefix(path, "/api/") {
				handleAPI(w, r, a, "GET", path[4:], nil)
				return
			}
			serveStatic(w, uiDir, strings.TrimPrefix(path, "/"))
			return
		}
		if r.Method == http.MethodPost {
			if strings.HasPrefix(path, "/api/") {
				body := readBody(r)
				handleAPI(w, r, a, "POST", path[4:], body)
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
			return
		}
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
	})
}

func NewServer(a *app.App) *http.Server {
	return &http.Server{
		Addr:    fmt.Sprintf("127.0.0.1:%d", a.WebPort),
		Handler: NewHandler(a),
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(`{"ok":false,"error":"marshal failed"}`)
		code = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(code)
	_, _ = w.Write(b)
}

func readBody(r *http.Request) map[string]any {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4*1024*1024))
	if err != nil || len(raw) == 0 {
		return map[string]any{}
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func serveStatic(w http.ResponseWriter, uiDir, rel string) {
	clean := filepath.Clean(filepath.Join(uiDir, filepath.FromSlash(rel)))
	absUI, _ := filepath.Abs(uiDir)
	absTarget, _ := filepath.Abs(clean)
	if !strings.HasPrefix(absTarget, absUI) {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	info, err := os.Stat(absTarget)
	if err != nil || info.IsDir() {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	b, err := os.ReadFile(absTarget)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ctype := "application/octet-stream"
	if strings.HasSuffix(strings.ToLower(absTarget), ".html") {
		ctype = "text/html; charset=utf-8"
	} else if strings.HasSuffix(strings.ToLower(absTarget), ".css") {
		ctype = "text/css; charset=utf-8"
	} else if strings.HasSuffix(strings.ToLower(absTarget), ".js") {
		ctype = "application/javascript; charset=utf-8"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func queryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func handleAPI(w http.ResponseWriter, r *http.Request, a *app.App, method, path string, body map[string]any) {
	if method == "GET" {
		switch path {
		case "/status":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.Status()})
			return
		case "/nodes":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.NodesView()})
			return
		case "/regions":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.RegionsView()})
			return
		case "/settings":
			kClean := map[string]any{}
			for kk, vv := range a.Settings().Kernel() {
				if kk != "secret" {
					kClean[kk] = vv
				}
			}
			writeJSON(w, 200, map[string]any{"ok": true, "data": map[string]any{
				"kernel":  kClean,
				"policy":  a.Settings().Policy(),
				"ui":      a.Settings().UI(),
				"update":  a.Updater().ConfigView(),
				"subAuto": a.Settings().SubAuto(),
				"rules":   a.RulesView(),
			}})
			return
		case "/logs":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.Logs(queryInt(r, "n", 200))})
			return
		case "/audit":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.AuditView()})
			return
		case "/rep":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.RepView(r.URL.Query().Get("ip"))})
			return
		case "/kernel-log":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.Kernel().KernelLogTail(queryInt(r, "n", 80))})
			return
		case "/capture":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.CaptureView()})
			return
		case "/update":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.UpdateView()})
			return
		case "/traffic":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.TrafficView()})
			return
		case "/connections":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.ConnectionsView(queryInt(r, "limit", 200))})
			return
		case "/history":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.HistoryView(r.URL.Query().Get("shell"))})
			return
		case "/speed":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.SpeedView()})
			return
		case "/rules":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.RulesView()})
			return
		case "/rulestats":
			writeJSON(w, 200, map[string]any{"ok": true, "data": a.RuleStatsView()})
			return
		}
		writeJSON(w, 404, map[string]any{"ok": false, "error": "unknown endpoint"})
		return
	}

	// POST
	switch path {
	case "/settings":
		if km := util.Map(body, "kernel"); len(km) > 0 {
			cp := map[string]any{}
			for kk, vv := range km {
				cp[kk] = vv
			}
			if m, ok := cp["mode"]; ok {
				delete(cp, "mode")
				if _, err := a.SetMode(fmt.Sprint(m)); err != nil {
					writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
					return
				}
			}
			if len(cp) > 0 {
				if tv, ok := cp["tun"]; ok {
					delete(cp, "tun")
					b, _ := tv.(bool)
					a.SetTun(b)
				}
				if sv, ok := cp["sysProxy"]; ok {
					delete(cp, "sysProxy")
					b, _ := sv.(bool)
					a.SetSysProxy(b)
				}
				if lv, ok := cp["allowLan"]; ok {
					delete(cp, "allowLan")
					b, _ := lv.(bool)
					a.SetAllowLan(b)
				}
				if len(cp) > 0 {
					a.Settings().Update(map[string]any{"kernel": cp})
				}
			}
		}
		if pm := util.Map(body, "policy"); len(pm) > 0 {
			a.SetPolicy(pm)
		}
		if um := util.Map(body, "ui"); len(um) > 0 {
			a.SetUI(um)
		}
		if up := util.Map(body, "update"); len(up) > 0 {
			a.SetUpdate(up)
		}
		if sa := util.Map(body, "subAuto"); len(sa) > 0 {
			a.SetSubAuto(sa)
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": a.Settings().Policy()})
		return
	case "/proxy":
		res, err := a.SetProxy(util.BoolOr(body, "on", true))
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": res})
		return
	case "/arm":
		res, err := a.SetArm(util.StrOr(body, "arm", "rule"))
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": res})
		return
	case "/mode":
		res, err := a.SetMode(util.StrOr(body, "mode", "rule"))
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": res})
		return
	case "/region":
		a.SetRegion(util.StrOr(body, "region", "auto"))
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/strategy":
		st := "stable"
		if util.Str(body, "strategy") == "fast" {
			st = "fast"
		}
		a.SetPolicy(map[string]any{"strategy": st})
		a.Event("策略切换为 " + st)
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/select":
		res, err := a.SetSelection(util.Str(body, "mode"), util.Str(body, "node"))
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": res})
		return
	case "/probe":
		if sh := util.Str(body, "shell"); sh != "" {
			res, err := a.ProbeNode(sh)
			if err != nil {
				writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "data": res})
			return
		}
		scope := util.StrOr(body, "scope", "all")
		a.RequestProbe(scope)
		a.Event(fmt.Sprintf("手动触发探测（%s）", scope))
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/kernel":
		act := util.Str(body, "action")
		go a.KernelAction(act)
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/audit-report":
		writeJSON(w, 200, map[string]any{"ok": true, "data": a.BrowserAuditReport(body)})
		return
	case "/capture/probe":
		writeJSON(w, 200, map[string]any{"ok": true, "data": a.CaptureProbe(util.Str(body, "provider"))})
		return
	case "/update/check":
		writeJSON(w, 200, map[string]any{"ok": true, "data": a.UpdateCheck()})
		return
	case "/update/download":
		writeJSON(w, 200, map[string]any{"ok": true, "data": a.UpdateDownload()})
		return
	case "/update/install":
		res := a.UpdateInstall()
		code := 200
		if !util.BoolOr(res, "ok", false) {
			code = 400
		}
		writeJSON(w, code, map[string]any{"ok": util.BoolOr(res, "ok", false), "data": res, "error": res["error"]})
		return
	case "/subscription/refresh":
		res := a.RefreshSubscriptions(util.Str(body, "id"), "手动刷新")
		code := 200
		if !util.BoolOr(res, "ok", false) {
			code = 400
		}
		writeJSON(w, code, map[string]any{"ok": util.BoolOr(res, "ok", false), "data": res, "error": res["message"]})
		return
	case "/speed":
		var shells []string
		switch sv := body["shells"].(type) {
		case string:
			if sv != "" {
				shells = []string{sv}
			}
		case []any:
			for _, it := range sv {
				if s, ok := it.(string); ok && s != "" {
					shells = append(shells, s)
				}
			}
		}
		res, err := a.SpeedRun(shells)
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": res})
		return
	case "/rules":
		var enPtr *bool
		if v, ok := body["enabled"]; ok {
			b, _ := v.(bool)
			enPtr = &b
		}
		res, err := a.RulesSet(util.StrOr(body, "action", "add"), util.Str(body, "rule"), util.Str(body, "id"), enPtr, util.Str(body, "note"))
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": res})
		return
	case "/rulestats/reset":
		writeJSON(w, 200, map[string]any{"ok": true, "data": a.RuleStatsReset()})
		return
	case "/subscription":
		res, err := a.AddSubscription(util.Str(body, "name"), util.StrOr(body, "type", "url"), util.Str(body, "value"))
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "data": res})
		return
	case "/subscription/delete":
		a.RemoveSubscription(util.Str(body, "id"))
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/subscription/toggle":
		var enPtr *bool
		if v, ok := body["enabled"]; ok && v != nil {
			b, _ := v.(bool)
			enPtr = &b
		}
		a.ToggleSubscription(util.Str(body, "id"), enPtr)
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	writeJSON(w, 404, map[string]any{"ok": false, "error": "unknown endpoint"})
}
