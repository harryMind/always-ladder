// Package update 版本检查与更新：GitHub Releases → 下载校验 → 平台化安装并拉起新版本。
package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"ladder/internal/config"
	"ladder/internal/util"
	"ladder/internal/version"
)

const (
	githubAPI = "https://api.github.com/repos/%s/%s/releases/latest"
	ua        = "ladder-updater/" + version.Version
)

var nonDigitRe = regexp.MustCompile(`\D`)

// ParsedVersion 用于语义化版本比较。
type ParsedVersion struct {
	Nums     [3]int
	IsStable int // 1 = 正式版，0 = 预发布
	Pre      string
}

func ParseVersion(v string) ParsedVersion {
	s := strings.TrimLeft(strings.TrimSpace(v), "vV")
	core, pre, hasPre := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	var nums [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		d := nonDigitRe.ReplaceAllString(parts[i], "")
		if d != "" {
			nums[i], _ = strconv.Atoi(d)
		}
	}
	stable := 1
	if hasPre && pre != "" {
		stable = 0
	}
	return ParsedVersion{Nums: nums, IsStable: stable, Pre: pre}
}

func IsNewer(latest, current string) bool {
	a, b := ParseVersion(latest), ParseVersion(current)
	for i := 0; i < 3; i++ {
		if a.Nums[i] != b.Nums[i] {
			return a.Nums[i] > b.Nums[i]
		}
	}
	if a.IsStable != b.IsStable {
		return a.IsStable > b.IsStable
	}
	return a.Pre > b.Pre
}

func HostOK(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com")
}

func makeClient(port int, timeout time.Duration) *http.Client {
	tr := &http.Transport{Proxy: nil}
	if port > 0 {
		pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
		tr.Proxy = http.ProxyURL(pu)
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("重定向次数过多")
			}
			if !HostOK(req.URL.String()) {
				return fmt.Errorf("跳转目标不是 GitHub 官方主机：%s", req.URL.String())
			}
			if len(via) > 0 && req.URL.Host != via[len(via)-1].URL.Host {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
}

func reqHeaders(token, accept string) http.Header {
	h := http.Header{}
	h.Set("User-Agent", ua)
	h.Set("Accept", accept)
	h.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
	return h
}

// PickAsset 按当前操作系统与架构挑选 Release 资产。
func PickAsset(rel map[string]any) map[string]any {
	assets := util.Maps(rel, "assets")
	if len(assets) == 0 {
		return nil
	}
	if runtime.GOOS == "darwin" {
		arch := runtime.GOARCH
		var fallback map[string]any
		for _, a := range assets {
			n := strings.ToLower(util.Str(a, "name"))
			isMac := strings.Contains(n, "darwin") || strings.Contains(n, "macos") || strings.HasSuffix(n, ".dmg")
			if !isMac {
				continue
			}
			if strings.Contains(n, arch) {
				return a
			}
			if fallback == nil {
				fallback = a
			}
		}
		return fallback
	}
	// Windows 默认逻辑
	var exes []map[string]any
	for _, a := range assets {
		if strings.HasSuffix(strings.ToLower(util.Str(a, "name")), ".exe") {
			exes = append(exes, a)
		}
	}
	for _, a := range exes {
		if strings.Contains(strings.ToLower(util.Str(a, "name")), "ladder-setup") {
			return a
		}
	}
	if len(exes) > 0 {
		return exes[0]
	}
	return nil
}

func LatestRelease(owner, repo, token string, ports []int, timeout time.Duration) map[string]any {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if owner == "" || repo == "" {
		return map[string]any{"ok": false, "error": "未配置更新源（owner / repo）"}
	}
	if len(ports) == 0 {
		ports = []int{0}
	}
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	target := fmt.Sprintf(githubAPI, url.PathEscape(owner), url.PathEscape(repo))
	var status int
	var body []byte
	var via, lastErr string
	got := false
	for _, port := range ports {
		via = "直连"
		if port > 0 {
			via = fmt.Sprintf("127.0.0.1:%d", port)
		}
		req, err := http.NewRequest("GET", target, nil)
		if err != nil {
			lastErr = err.Error()
			continue
		}
		req.Header = reqHeaders(token, "application/vnd.github+json")
		resp, err := makeClient(port, timeout).Do(req)
		if err != nil {
			lastErr = fmt.Sprintf("%s（%v）", via, err)
			continue
		}
		status = resp.StatusCode
		body, _ = io.ReadAll(resp.Body)
		resp.Body.Close()
		got = true
		break
	}
	if !got {
		return map[string]any{"ok": false, "error": fmt.Sprintf("无法连接（%s）", lastErr)}
	}
	var j map[string]any
	_ = json.Unmarshal(body, &j)
	if status == 404 {
		return map[string]any{"ok": false, "error": fmt.Sprintf("仓库 %s/%s 不存在或无访问权限（404）", owner, repo)}
	}
	if status == 401 || status == 403 {
		msg := util.Str(j, "message")
		if msg != "" {
			msg = "：" + msg
		}
		return map[string]any{"ok": false, "error": fmt.Sprintf("GitHub 拒绝访问（HTTP %d）%s", status, msg)}
	}
	if status != 200 {
		return map[string]any{"ok": false, "error": fmt.Sprintf("GitHub 返回 HTTP %d", status)}
	}
	asset := PickAsset(j)
	var assetOut any
	if asset != nil {
		assetOut = map[string]any{
			"name":   util.Str(asset, "name"),
			"url":    util.Str(asset, "browser_download_url"),
			"apiUrl": util.Str(asset, "url"),
			"size":   util.IntOr(asset, "size", 0),
			"digest": util.Str(asset, "digest"),
		}
	}
	notes := util.Str(j, "body")
	if len(notes) > 4000 {
		notes = notes[:4000]
	}
	return map[string]any{
		"ok":          true,
		"via":         via,
		"version":     strings.TrimSpace(util.Str(j, "tag_name")),
		"name":        util.Str(j, "name"),
		"notes":       notes,
		"htmlUrl":     util.Str(j, "html_url"),
		"publishedAt": util.Str(j, "published_at"),
		"prerelease":  util.BoolOr(j, "prerelease", false),
		"asset":       assetOut,
	}
}

func sha256Of(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func Download(rawURL, dest string, ports []int, token, digest string, progress func(done, total int64)) error {
	if !HostOK(rawURL) {
		return fmt.Errorf("下载地址不在白名单：%s", rawURL)
	}
	if len(ports) == 0 {
		ports = []int{0}
	}
	want := ""
	if digest != "" {
		if _, after, ok := strings.Cut(digest, ":"); ok {
			want = strings.ToLower(strings.TrimSpace(after))
		} else {
			want = strings.ToLower(strings.TrimSpace(digest))
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	var lastErr error
	for _, port := range ports {
		part := dest + ".part"
		err := func() error {
			defer os.Remove(part)
			req, err := http.NewRequest("GET", rawURL, nil)
			if err != nil {
				return err
			}
			req.Header = reqHeaders(token, "application/octet-stream")
			resp, err := makeClient(port, 5*time.Minute).Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != 200 {
				return fmt.Errorf("HTTP %d", resp.StatusCode)
			}
			f, err := os.Create(part)
			if err != nil {
				return err
			}
			total := resp.ContentLength
			var done int64
			buf := make([]byte, 256*1024)
			for {
				n, rerr := resp.Body.Read(buf)
				if n > 0 {
					if _, werr := f.Write(buf[:n]); werr != nil {
						f.Close()
						return werr
					}
					done += int64(n)
					if progress != nil {
						progress(done, total)
					}
				}
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					f.Close()
					return rerr
				}
			}
			f.Close()
			if total > 0 && done != total {
				return fmt.Errorf("下载不完整（%d / %d 字节）", done, total)
			}
			if want != "" {
				got, err := sha256Of(part)
				if err != nil {
					return err
				}
				if got != want {
					return fmt.Errorf("sha256 不匹配（期望 %s…，实际 %s…）", want[:minInt(12, len(want))], got[:minInt(12, len(got))])
				}
			}
			return os.Rename(part, dest)
		}()
		if err == nil {
			return nil
		}
		lastErr = err
		if strings.Contains(err.Error(), "sha256") || strings.Contains(err.Error(), "不完整") {
			break
		}
	}
	return fmt.Errorf("下载失败：%v", lastErr)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Updater 管理版本检查、下载与安装状态机。
type Updater struct {
	settings    *config.Settings
	dataDir     string
	portsGetter func() []int
	onExit      func()

	mu        sync.Mutex
	state     string
	message   string
	latest    map[string]any
	done      int64
	total     int64
	installer string
	checkedAt int64
	busy      bool
}

func New(settings *config.Settings, dataDir string, portsGetter func() []int, onExit func()) *Updater {
	return &Updater{
		settings:    settings,
		dataDir:     dataDir,
		portsGetter: portsGetter,
		onExit:      onExit,
		state:       "idle",
	}
}

func (u *Updater) ConfigView() map[string]any {
	c := u.settings.UpdateCfg()
	owner := util.Str(c, "owner")
	repo := util.Str(c, "repo")
	return map[string]any{
		"owner":      owner,
		"repo":       repo,
		"autoCheck":  util.BoolOr(c, "autoCheck", true),
		"tokenSet":   util.Str(c, "token") != "",
		"configured": owner != "" && repo != "",
	}
}

func (u *Updater) ApplyConfig(patch map[string]any) map[string]any {
	p := map[string]any{}
	for _, k := range []string{"owner", "repo", "autoCheck"} {
		if v, ok := patch[k]; ok {
			p[k] = v
		}
	}
	if v, ok := patch["token"]; ok {
		s, _ := v.(string)
		p["token"] = s
	}
	if len(p) > 0 {
		u.settings.Update(map[string]any{"update": p})
	}
	return u.ConfigView()
}

func (u *Updater) View() map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	var inst any
	if u.installer != "" {
		inst = filepath.Base(u.installer)
	}
	var checked any
	if u.checkedAt > 0 {
		checked = u.checkedAt
	}
	return map[string]any{
		"state":     u.state,
		"current":   version.Version,
		"message":   u.message,
		"latest":    u.latest,
		"progress":  map[string]any{"done": u.done, "total": u.total},
		"installer": inst,
		"checkedAt": checked,
		"config":    u.ConfigView(),
	}
}

func (u *Updater) Check() map[string]any {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return map[string]any{"started": false, "reason": "busy"}
	}
	u.busy = true
	u.state = "checking"
	u.message = "正在检查更新…"
	u.mu.Unlock()

	go u.doCheck()
	return map[string]any{"started": true}
}

func (u *Updater) doCheck() {
	c := u.settings.UpdateCfg()
	ports := []int{0}
	if u.portsGetter != nil {
		ports = u.portsGetter()
	}
	res := LatestRelease(util.Str(c, "owner"), util.Str(c, "repo"), util.Str(c, "token"), ports, 12*time.Second)
	now := time.Now().Unix()
	u.settings.Update(map[string]any{"update": map[string]any{"lastCheckAt": now}})

	u.mu.Lock()
	u.checkedAt = now
	u.busy = false
	if !util.BoolOr(res, "ok", false) {
		u.state = "error"
		u.message = util.StrOr(res, "error", "检查失败")
		u.mu.Unlock()
		return
	}
	ver := util.Str(res, "version")
	if ver == "" || !IsNewer(ver, version.Version) {
		u.latest = nil
		u.state = "up-to-date"
		u.message = "已是最新版本 " + version.Version
		u.mu.Unlock()
		return
	}
	asset := util.Map(res, "asset")
	if asset == nil || (util.Str(asset, "url") == "" && util.Str(asset, "apiUrl") == "") {
		u.state = "error"
		u.message = fmt.Sprintf("新版本 %s 没有适配当前平台（%s/%s）的安装包", ver, runtime.GOOS, runtime.GOARCH)
		u.mu.Unlock()
		return
	}
	u.latest = map[string]any{
		"version":     ver,
		"name":        res["name"],
		"notes":       res["notes"],
		"htmlUrl":     res["htmlUrl"],
		"publishedAt": res["publishedAt"],
		"prerelease":  res["prerelease"],
		"asset":       asset,
	}
	u.installer = ""
	u.done = 0
	u.total = int64(util.IntOr(asset, "size", 0))
	u.state = "available"
	u.message = "发现新版本 " + ver
	msg := u.message
	u.mu.Unlock()
	log.Printf("INFO ladder.update: 更新检查：%s", msg)
}

func (u *Updater) StartAutoCheck(delay time.Duration) bool {
	c := u.settings.UpdateCfg()
	if !util.BoolOr(c, "autoCheck", true) || util.Str(c, "owner") == "" || util.Str(c, "repo") == "" {
		return false
	}
	go func() {
		time.Sleep(delay)
		u.Check()
	}()
	return true
}

func (u *Updater) Download() map[string]any {
	u.mu.Lock()
	if u.busy {
		u.mu.Unlock()
		return map[string]any{"started": false, "reason": "busy"}
	}
	if u.latest == nil || (u.state != "available" && u.state != "error") {
		u.mu.Unlock()
		return map[string]any{"started": false, "reason": "no-update"}
	}
	u.busy = true
	u.state = "downloading"
	u.message = "正在下载 " + util.Str(u.latest, "version") + "…"
	u.done = 0
	u.total = int64(util.IntOr(util.Map(u.latest, "asset"), "size", 0))
	u.mu.Unlock()

	go u.doDownload()
	return map[string]any{"started": true}
}

func (u *Updater) doDownload() {
	u.mu.Lock()
	asset := util.Map(u.latest, "asset")
	u.mu.Unlock()

	c := u.settings.UpdateCfg()
	token := util.Str(c, "token")
	dlURL := util.Str(asset, "url")
	if token != "" && util.Str(asset, "apiUrl") != "" {
		dlURL = util.Str(asset, "apiUrl")
	}
	name := util.StrOr(asset, "name", "ladder-update")
	dest := filepath.Join(u.dataDir, "update", name)
	ports := []int{0}
	if u.portsGetter != nil {
		ports = u.portsGetter()
	}
	err := Download(dlURL, dest, ports, token, util.Str(asset, "digest"), func(done, total int64) {
		u.mu.Lock()
		u.done = done
		if total > 0 {
			u.total = total
		}
		u.mu.Unlock()
	})
	u.mu.Lock()
	u.busy = false
	if err != nil {
		u.state = "error"
		u.message = err.Error()
		u.mu.Unlock()
		log.Printf("WARNING ladder.update: 更新包下载失败：%v", err)
		return
	}
	u.installer = dest
	u.state = "ready"
	u.message = "已下载 " + filepath.Base(dest) + "，可安装"
	u.mu.Unlock()
	log.Printf("INFO ladder.update: 更新包已就绪：%s", dest)
}

func (u *Updater) Install() map[string]any {
	u.mu.Lock()
	if u.state != "ready" || u.installer == "" {
		u.mu.Unlock()
		return map[string]any{"ok": false, "error": "安装包尚未就绪"}
	}
	if _, err := os.Stat(u.installer); err != nil {
		u.mu.Unlock()
		return map[string]any{"ok": false, "error": "安装包文件不存在"}
	}
	installer := u.installer
	u.state = "installing"
	u.message = "正在安装并重启…"
	u.mu.Unlock()

	if runtime.GOOS == "darwin" {
		// macOS：打开下载的 dmg/压缩包所在目录或直接 open，提示用户替换
		_ = exec.Command("open", installer).Start()
		return map[string]any{"ok": true, "message": "已在 Finder 中打开安装包"}
	}
	if runtime.GOOS == "windows" {
		exe, _ := os.Executable()
		logPath := filepath.Join(u.dataDir, "logs", "install.log")
		chain := fmt.Sprintf(`start "" /wait "%s" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART /LOG="%s" & start "" "%s" --relaunch-wait`,
			installer, logPath, exe)
		cmd := exec.Command("cmd", "/c", chain)
		cmd.Dir = filepath.Dir(installer)
		if err := cmd.Start(); err != nil {
			u.mu.Lock()
			u.state = "error"
			u.message = "启动安装程序失败：" + err.Error()
			u.mu.Unlock()
			return map[string]any{"ok": false, "error": err.Error()}
		}
		if u.onExit != nil {
			go func() {
				time.Sleep(500 * time.Millisecond)
				u.onExit()
			}()
		}
		return map[string]any{"ok": true}
	}
	return map[string]any{"ok": false, "error": "当前平台请手动解压安装：" + installer}
}
