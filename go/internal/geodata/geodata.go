// Package geodata 在线更新 mihomo 的 geosite.dat / geoip.dat / Country.mmdb。
package geodata

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Asset 描述一个 GeoData 资源文件及其官方下载源。
type Asset struct {
	Name string
	URL  string
}

// DefaultAssets 使用 MetaCubeX 官方 meta-rules-dat 仓库发布产物。
var DefaultAssets = []Asset{
	{Name: "geosite.dat", URL: "https://github.com/MetaCubeX/meta-rules-dat/releases/latest/download/geosite.dat"},
	{Name: "geoip.dat", URL: "https://github.com/MetaCubeX/meta-rules-dat/releases/latest/download/geoip.dat"},
	{Name: "Country.mmdb", URL: "https://github.com/MetaCubeX/meta-rules-dat/releases/latest/download/country.mmdb"},
}

// Result 记录单个文件的更新结果。
type Result struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Size  int64  `json:"size"`
	Via   string `json:"via"`
	Error string `json:"error,omitempty"`
}

// UpdateAll 下载全部 GeoData 到 runtimeDir（并同步一份到 geoDir 若可写），ports 依次尝试（0=直连，>0=本地代理端口）。
func UpdateAll(runtimeDir, geoDir string, ports []int, timeout time.Duration) []Result {
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	if len(ports) == 0 {
		ports = []int{0}
	}
	_ = os.MkdirAll(runtimeDir, 0o755)
	results := make([]Result, 0, len(DefaultAssets))
	for _, a := range DefaultAssets {
		res := downloadAsset(a, runtimeDir, geoDir, ports, timeout)
		results = append(results, res)
	}
	return results
}

func downloadAsset(a Asset, runtimeDir, geoDir string, ports []int, timeout time.Duration) Result {
	var lastErr error
	for _, p := range ports {
		via := "直连"
		tr := &http.Transport{Proxy: nil}
		if p > 0 {
			via = fmt.Sprintf("127.0.0.1:%d", p)
			pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", p))
			tr.Proxy = http.ProxyURL(pu)
		}
		client := &http.Client{Transport: tr, Timeout: timeout}
		req, err := http.NewRequest("GET", a.URL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "ladder-geodata-updater")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		dst := filepath.Join(runtimeDir, a.Name)
		tmp := dst + ".part"
		f, err := os.Create(tmp)
		if err != nil {
			resp.Body.Close()
			lastErr = err
			continue
		}
		n, copyErr := io.Copy(f, io.LimitReader(resp.Body, 80*1024*1024))
		resp.Body.Close()
		closeErr := f.Close()
		if copyErr != nil || closeErr != nil || n < 10*1024 {
			_ = os.Remove(tmp)
			if copyErr != nil {
				lastErr = copyErr
			} else {
				lastErr = fmt.Errorf("文件过小（%d 字节），疑似下载不完整", n)
			}
			continue
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			lastErr = err
			continue
		}
		if geoDir != "" {
			_ = os.MkdirAll(geoDir, 0o755)
			if data, err := os.ReadFile(dst); err == nil {
				_ = os.WriteFile(filepath.Join(geoDir, a.Name), data, 0o644)
			}
		}
		return Result{Name: a.Name, OK: true, Size: n, Via: via}
	}
	errMsg := "下载失败"
	if lastErr != nil {
		errMsg = lastErr.Error()
	}
	return Result{Name: a.Name, OK: false, Error: errMsg}
}
