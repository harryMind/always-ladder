// Package bridge 桌面端 WebView 进程内请求桥接（Wails Bind IPC + AssetServer Handler）。
// 所有 /api/* 路由通过统一 Dispatch 分发：
//   - Wails 前端优先经 window.go.bridge.WailsBridge.Invoke(...) 走原生 Wails IPC；
//   - AssetServer.Handler 提供静态页面与 HTTP 兼容回退（便于单测与预览）。
package bridge

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"ladder/internal/app"
	"ladder/internal/util"
)

const faviconSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#0f1419"/><path d="M6 24 L26 8 M12 8 H26 V22" stroke="#58a6ff" stroke-width="3.5" fill="none" stroke-linecap="round"/></svg>`

// NewHandler 创建进程内 WebView Handler（用于 Wails AssetServer.Handler 及 httptest 单元测试）。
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
				if _, err := os.Stat(filepath.Join(uiDir, "logo.png")); err == nil {
					serveStatic(w, uiDir, "logo.png")
					return
				}
				w.Header().Set("Content-Type", "image/svg+xml")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(faviconSVG))
				return
			}
			if strings.HasPrefix(path, "/api/") {
				q := map[string]string{}
				for k, vs := range r.URL.Query() {
					if len(vs) > 0 {
						q[k] = vs[0]
					}
				}
				code, payload := Dispatch(a, "GET", path[4:], q, nil)
				writeJSON(w, code, payload)
				return
			}
			serveStatic(w, uiDir, strings.TrimPrefix(path, "/"))
			return
		}
		if r.Method == http.MethodPost {
			if strings.HasPrefix(path, "/api/") {
				body := readBody(r)
				code, payload := Dispatch(a, "POST", path[4:], nil, body)
				writeJSON(w, code, payload)
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
			return
		}
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
	})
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
	lower := strings.ToLower(absTarget)
	switch {
	case strings.HasSuffix(lower, ".html"):
		ctype = "text/html; charset=utf-8"
	case strings.HasSuffix(lower, ".css"):
		ctype = "text/css; charset=utf-8"
	case strings.HasSuffix(lower, ".js"):
		ctype = "application/javascript; charset=utf-8"
	case strings.HasSuffix(lower, ".png"):
		ctype = "image/png"
	case strings.HasSuffix(lower, ".svg"):
		ctype = "image/svg+xml"
	case strings.HasSuffix(lower, ".ico"):
		ctype = "image/x-icon"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}

func qInt(q map[string]string, key string, def int) int {
	if q == nil {
		return def
	}
	v := q[key]
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func okResp(data any) (int, map[string]any) {
	return http.StatusOK, map[string]any{"ok": true, "data": data}
}

func errResp(code int, msg string) (int, map[string]any) {
	return code, map[string]any{"ok": false, "error": msg}
}

// Dispatch 统一分发全部控制面 API（Wails IPC 与 HTTP Handler 共用）。
func Dispatch(a *app.App, method, rawPath string, query map[string]string, body map[string]any) (int, map[string]any) {
	method = strings.ToUpper(strings.TrimSpace(method))
	path := rawPath
	if idx := strings.Index(rawPath, "?"); idx >= 0 {
		path = rawPath[:idx]
		if query == nil {
			query = map[string]string{}
		}
		if vals, err := url.ParseQuery(rawPath[idx+1:]); err == nil {
			for k, vs := range vals {
				if len(vs) > 0 {
					query[k] = vs[0]
				}
			}
		}
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if body == nil {
		body = map[string]any{}
	}

	if method == "GET" {
		switch path {
		case "/status":
			return okResp(a.Status())
		case "/nodes":
			return okResp(a.NodesView())
		case "/regions":
			return okResp(a.RegionsView())
		case "/settings":
			kClean := map[string]any{}
			for kk, vv := range a.Settings().Kernel() {
				if kk != "secret" {
					kClean[kk] = vv
				}
			}
			return okResp(map[string]any{
				"kernel":    kClean,
				"policy":    a.Settings().Policy(),
				"scenarios": a.Settings().Scenarios(),
				"ui":        a.Settings().UI(),
				"update":    a.Updater().ConfigView(),
				"subAuto":   a.Settings().SubAuto(),
				"rules":     a.RulesView(),
				"geodata":   a.GeoDataView(),
			})
		case "/scenarios":
			return okResp(a.ScenariosView())
		case "/geodata":
			return okResp(a.GeoDataView())
		case "/backup":
			redact := query != nil && (query["redact"] == "1" || query["redact"] == "true")
			return okResp(a.ExportBackup(redact))
		case "/logs":
			return okResp(a.Logs(qInt(query, "n", 200)))
		case "/audit":
			return okResp(a.AuditView())
		case "/rep":
			return okResp(a.RepView(query["ip"]))
		case "/kernel-log":
			return okResp(a.Kernel().KernelLogTail(qInt(query, "n", 80)))
		case "/capture":
			return okResp(a.CaptureView())
		case "/update":
			return okResp(a.UpdateView())
		case "/traffic":
			return okResp(a.TrafficView())
		case "/connections":
			return okResp(a.ConnectionsView(qInt(query, "limit", 200)))
		case "/history":
			return okResp(a.HistoryView(query["shell"]))
		case "/speed":
			return okResp(a.SpeedView())
		case "/rules":
			return okResp(a.RulesView())
		case "/rulestats":
			return okResp(a.RuleStatsView())
		}
		return errResp(404, "unknown endpoint")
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
					return errResp(400, err.Error())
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
				if dv, ok := cp["dns"]; ok {
					delete(cp, "dns")
					if dm, ok2 := dv.(map[string]any); ok2 {
						a.SetDNS(dm)
					}
				}
				if len(cp) > 0 {
					a.Settings().Update(map[string]any{"kernel": cp})
				}
			}
		}
		if pm := util.Map(body, "policy"); len(pm) > 0 {
			a.SetPolicy(pm)
		}
		if sm := util.Map(body, "scenarios"); len(sm) > 0 {
			a.SetScenarios(sm)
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
		return okResp(a.Settings().Policy())
	case "/proxy":
		res, err := a.SetProxy(util.BoolOr(body, "on", true))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/arm":
		res, err := a.SetArm(util.StrOr(body, "arm", "rule"))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/mode":
		res, err := a.SetMode(util.StrOr(body, "mode", "rule"))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/region":
		a.SetRegion(util.StrOr(body, "region", "auto"))
		return okResp(nil)
	case "/strategy":
		st := "stable"
		if util.Str(body, "strategy") == "fast" {
			st = "fast"
		}
		a.SetPolicy(map[string]any{"strategy": st})
		a.Event("策略切换为 " + st)
		return okResp(nil)
	case "/select":
		res, err := a.SetSelection(util.Str(body, "mode"), util.Str(body, "node"))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/nodes/favorite":
		res, err := a.ToggleFavorite(util.Str(body, "shell"))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/scenarios":
		return okResp(a.SetScenarios(body))
	case "/connections/close":
		if util.BoolOr(body, "all", false) {
			if err := a.CloseAllConnections(); err != nil {
				return errResp(400, err.Error())
			}
			return okResp(map[string]any{"closed": "all"})
		}
		if err := a.CloseConnection(util.Str(body, "id")); err != nil {
			return errResp(400, err.Error())
		}
		return okResp(map[string]any{"closed": util.Str(body, "id")})
	case "/rules/quick":
		res, err := a.QuickAddRule(util.Str(body, "host"), util.Str(body, "target"), util.Str(body, "closeConnId"))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/rules/presets":
		return okResp(a.SetRulePresets(body))
	case "/rules/providers":
		res, err := a.RuleProviderOp(util.StrOr(body, "action", "add"), body)
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/geodata/update":
		return okResp(a.UpdateGeoData())
	case "/ports":
		res, err := a.SetPorts(
			util.IntOr(body, "mixedPort", a.Settings().KernelInt("mixedPort", 7899)),
			util.IntOr(body, "probePort", a.Settings().KernelInt("probePort", 7898)),
			util.Str(body, "controller"),
		)
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/dns":
		return okResp(a.SetDNS(body))
	case "/dns/flush":
		return okResp(a.FlushDNS())
	case "/backup/import":
		res, err := a.ImportBackup(body)
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/probe":
		if sh := util.Str(body, "shell"); sh != "" {
			res, err := a.ProbeNode(sh)
			if err != nil {
				return errResp(400, err.Error())
			}
			return okResp(res)
		}
		scope := util.StrOr(body, "scope", "all")
		a.RequestProbe(scope)
		a.Event(fmt.Sprintf("手动触发探测（%s）", scope))
		return okResp(nil)
	case "/kernel":
		act := util.Str(body, "action")
		go a.KernelAction(act)
		return okResp(nil)
	case "/audit-report":
		return okResp(a.BrowserAuditReport(body))
	case "/capture/probe":
		return okResp(a.CaptureProbe(util.Str(body, "provider")))
	case "/update/check":
		return okResp(a.UpdateCheck())
	case "/update/download":
		return okResp(a.UpdateDownload())
	case "/update/install":
		res := a.UpdateInstall()
		code := 200
		if !util.BoolOr(res, "ok", false) {
			code = 400
		}
		return code, map[string]any{"ok": util.BoolOr(res, "ok", false), "data": res, "error": res["error"]}
	case "/subscription/refresh":
		res := a.RefreshSubscriptions(util.Str(body, "id"), "手动刷新")
		code := 200
		if !util.BoolOr(res, "ok", false) {
			code = 400
		}
		return code, map[string]any{"ok": util.BoolOr(res, "ok", false), "data": res, "error": res["message"]}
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
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/rules":
		var enPtr *bool
		if v, ok := body["enabled"]; ok {
			b, _ := v.(bool)
			enPtr = &b
		}
		res, err := a.RulesSet(util.StrOr(body, "action", "add"), util.Str(body, "rule"), util.Str(body, "id"), enPtr, util.Str(body, "note"))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/rulestats/reset":
		return okResp(a.RuleStatsReset())
	case "/subscription":
		res, err := a.AddSubscription(util.Str(body, "name"), util.StrOr(body, "type", "url"), util.Str(body, "value"))
		if err != nil {
			return errResp(400, err.Error())
		}
		return okResp(res)
	case "/subscription/delete":
		a.RemoveSubscription(util.Str(body, "id"))
		return okResp(nil)
	case "/subscription/toggle":
		var enPtr *bool
		if v, ok := body["enabled"]; ok && v != nil {
			b, _ := v.(bool)
			enPtr = &b
		}
		a.ToggleSubscription(util.Str(body, "id"), enPtr)
		return okResp(nil)
	}
	return errResp(404, "unknown endpoint")
}
