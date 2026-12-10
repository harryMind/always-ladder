<div align="center">

<img src="assets/logo.png" alt="ladder logo" width="96" height="96" />

# ladder

**跨平台原生桌面代理编排与出口纯净度工作台**

[![Go](https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Wails](https://img.shields.io/badge/Wails-v2-DF0000)](https://wails.io/)
[![Kernel](https://img.shields.io/badge/Kernel-mihomo-5865F2)](https://github.com/MetaCubeX/mihomo)
[![Platform](https://img.shields.io/badge/Platform-Windows%20%7C%20macOS-lightgrey)](#从源码构建)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](#开源协议)

纯 **Go 后端 + Wails v2 原生前端 + 自持 `mihomo` 内核**，零 Python / Node 运行时依赖。<br/>
专注 **多格式订阅导入 → 延迟/纯净度实测画像 → 近 1 小时稳定性智能选节点 → 分场景多出口分流 → 后台熔断守护**。

<br/>

<img src="assets/poster.jpg" alt="ladder promotional poster" width="100%" />

</div>

---

## 核心特性

### 1. 原生桌面架构（Wails v2 + Go 后端）
- **原生 Wails Bind IPC**：前端直接通过 `window.go.bridge.WailsBridge` 调用 Go 后端，无需暴露本地 Web 服务端口。
- **WebSocket 实时事件推送**：后端直连 `mihomo` WebSocket `/traffic` 接口，经 Wails `EventsEmit` 实时推送上下行速率、连接数与状态变更，告别前端高频轮询，空闲 CPU 占用极低。
- **原生系统集成**：
  - **系统托盘 & 关窗收托盘**（Windows 零 CGO 原生 Win32 托盘）：关闭窗口内核继续运行不断网，右键托盘一键开关代理 / 切模式 / 退出。
  - **系统代理自动接管**：开启规则或全局模式时自动配置 Windows / macOS 系统代理；切换至直连、TUN 或退出程序时自动还原，不留死代理。
  - **按需提权 TUN 透明分流**：常规规则/全局模式普通权限直接运行；仅启用 TUN 整机接管时按需申请管理员权限。
  - **局域网共享 & 终端代理一键复制**：一键开启 `Allow LAN` 显示本机局域网地址，支持 PowerShell / CMD / Bash 代理环境变量一键复制（原生剪贴板）。
  - **全局快捷键 & 主题切换**：支持自定义全局快捷键（默认 `Ctrl+Alt+P`）随时开关代理，支持深色 / 浅色 / 跟随系统主题与原生窗口标题栏同步。

### 2. 智能选节点与出口纯净度体检
- **双模式互斥选节点**：
  - **按地区自动选择**：按实测出口国家自动分组并生成 `fallback` 策略组，同地区节点故障时秒级无缝切换、出口国家不变。
  - **手动选节点**：支持星标收藏置顶、按地区/关键字筛选，点击任意节点延迟数字即可单独实测该节点延迟与纯净度。
- **近 1 小时稳定性智能排序**：每次延迟探测写入滚动历史（`data/latency_history.json`），中途超时按 `10000 ms` 计入近 1 小时均值，叠加纯净度权重驱动地区 `fallback` 排序，偶发抽风或低纯净度节点自动沉底。
- **出口纯净度体检面板**：直观展示综合评分（满分 100）与逐项扣分明细，综合检测 IP 属地（国家/省州/城市）、ISP/Org/ASN、机房/家宽属性、代理标记、WebRTC 泄露、IP/设备时区一致性、中转延迟与 DNS 泄露状态。

### 3. 精细分流与连接管理
- **连接页一键加规则 & 断开连接**：在活跃连接列表中查看每条连接命中的规则与链路，一键将域名/IP 加入 `DIRECT / PROXY / REJECT` 并断开重连，支持单条或一键断开全部连接。
- **分场景多出口分流（策略组）**：内置 `AI`（OpenAI / Claude / Gemini / Perplexity / xAI）、`STREAMING`（Netflix / Disney+ / YouTube / Spotify / TikTok）、`DEV`（GitHub / Docker / npm / PyPI / Go）三个可选场景组，可独立绑定地区或手动节点。
- **常用规则集一键开关 & `rule-providers`**：内置去广告、国内直连、局域网直连、AI 代理等预设开关，支持导入外部 Clash `rule-providers` 规则集；自定义规则支持命中次数与流量明细统计。
- **模型连通监测**：被动捕获本地应用的 LLM API 调用会话，支持一键主动探针检测主流大模型厂商连通性与风控状态。

### 4. 多格式订阅、过滤与数据维护
- **多格式导入**：支持 Clash YAML 订阅链接（含预检与 `subscription-userinfo` 流量/到期解析）、Base64 订阅自动转换、单条/批量节点 URI 粘贴导入（`vless://`、`vmess://`、`trojan://`、`ss://`、`hysteria2://` / `hy2://`）及本地 YAML 文件。
- **伪节点与高倍率自动过滤**：自动过滤机场信息伪节点（如「剩余流量」「套餐到期」「官网」等），支持自定义排除正则与倍率上限。
- **GeoData 一键在线更新**：查看当前 `geosite.dat` / `geoip.dat` / `Country.mmdb` 版本与体积，一键从 MetaCubeX 官方仓库拉取新版并热重载内核。
- **DNS 防泄漏与端口自愈**：界面化配置 `fake-ip` / `redir-host`、国内外 DoH 与境外代理防泄漏策略，支持一键清空 Fake-IP / DNS 缓存；支持自定义端口，启动时检测端口冲突并自动顺延避让。
- **配置备份与迁移**：通过系统原生文件对话框一键导出（支持完整导出或隐藏订阅链接/令牌的脱敏导出）与导入配置备份。

### 5. 稳定性守护与熔断保护
- **后台守护**：周期检查内核存活、控制面可达性、TUN 一致性、透明连通性与出口变化，当前地区全挂时可自动切换备用地区。
- **双通道熔断**：国内直连与境外代理同时不可达时判定路由异常，自动停止内核恢复本机直连；90 秒后自动尝试恢复。
- **随父退出**：内核进程绑定 Windows Job Object / 进程组，主程序异常退出时内核同步清理，避免残留孤儿内核或悬空网卡。

---

## 系统架构

```mermaid
flowchart LR
    UI["Wails v2 原生前端 (WebView2 / WKWebView)<br/>ui/index.html · Fluent UI · 深浅主题"]
    IPC["Wails Bind IPC<br/>WailsBridge.Invoke / Native Dialogs"]
    EVT["Wails Runtime Events<br/>ladder:traffic · ladder:changed"]

    subgraph GO["纯 Go 核心后端 (go/internal)"]
        APP["app 编排层<br/>状态视图 / 重计划 / 备份迁移"]
        POL["policy 策略引擎<br/>伪节点&倍率过滤 · 1h均值+纯净度排序"]
        PRB["probe 探测 & history<br/>单测/全测 · 出口画像 · 1h 均值"]
        GRD["guard 守护与熔断"]
        URI["uri & subcheck<br/>多协议 URI/Base64 转 YAML"]
        SYS["platform / tray / hotkey<br/>系统代理 · 托盘 · 全局快捷键 · 提权"]
        TRF["traffic WebSocket 流"]
    end

    KRN["自持 mihomo 内核<br/>混合口(7899) · 探测口(7898) · REST/WS(9791) · TUN"]

    UI <--> IPC <--> APP
    EVT --> UI
    TRF --> EVT
    APP --> POL & PRB & GRD & URI & SYS
    APP <--> KRN
    TRF <-- "WS /traffic" --> KRN
```

---

## 快速开始

### 1. 安装运行
- **Windows**：从 [Releases](https://github.com/harryMind/always-ladder/releases) 下载 `ladder-setup-<version>.exe` 安装包，按向导安装并启动（无需管理员权限，自带 `mihomo` 内核与 GeoData）。
- **macOS**：下载对应架构（Apple Silicon `arm64` / Intel `amd64`）的 `.dmg` 或 `.tar.gz`，拖入「应用程序」运行。

**Windows 旧版升级提示**　如果下载完成后提示「启动安装器失败：`'method' object is not iterable`」，请从托盘退出旧版，手动运行 [v0.4.0 完整安装包 `ladder-setup-0.4.0.exe`](https://github.com/harryMind/always-ladder/releases/download/v0.4.0/ladder-setup-0.4.0.exe)。选择原安装目录即可保留 `data/` 中的订阅和设置。安装完成后，从该目录启动 `ladder.exe` 并确认版本为 0.4.0。如果任务栏固定的是旧版 `ladder-desktop.exe`，请重新固定新版。

### 2. 导入订阅与连接
1. 打开侧栏 **「订阅」**，选择导入方式：
   - **链接订阅**：粘贴 Clash YAML 或 Base64 订阅链接（自动预检并读取流量/到期信息）；
   - **节点链接 / Base64**：直接粘贴单条或多条 `vless/vmess/trojan/ss/hysteria2` 链接或 Base64 文本；
   - **本地文件**：选择本机 Clash YAML 配置文件。
2. 回到 **「状态」** 页：
   - 顶部选择代理模式（**规则分流** / **全局代理** / **TUN 透明**）并打开代理开关；
   - 左侧 **「按地区选择」** 交由策略组按 1h 稳定性与纯净度自动择优，或右侧 **「手动选节点」** 直接指定/星标置顶任意节点；
   - 点击节点延迟数字可随时单独测延迟与纯净度，点击 **「运行体检」** 查看完整出口评分与扣分详情。

---

## 从源码构建

### 环境要求
- **Go 1.22+**
- **Windows**：无需 CGO / MinGW（`CGO_ENABLED=0`），系统自带 Edge WebView2 Runtime；打包安装包可选安装 [Inno Setup 6](https://jrsoftware.org/isinfo.php)
- **macOS**：Xcode Command Line Tools（Wails WKWebView 需要 `CGO_ENABLED=1`）

### Windows 一键测试、编译与打包
```powershell
powershell -ExecutionPolicy Bypass -File scripts\build-go.ps1
```
产物输出：
- `dist\ladder-windows\ladder.exe`（绿色免安装目录，含 `ui/` 与 `bin/`）
- `dist\go\ladder-<version>-windows-amd64.exe`
- `dist\ladder-setup-<version>.exe`（安装 Inno Setup 6 时自动生成）

### macOS 本机编译 `.app` 与 `.dmg`
```bash
# 自动下载对应架构 mihomo 内核并打包 .app / .tar.gz / .dmg
DOWNLOAD_MIHOMO=1 bash scripts/build-mac.sh
```

### 开发调试运行
```powershell
cd go
go test -count=1 ./...
go run -tags desktop ./cmd/ladder --root ..
```
常用命令行参数：
- `--root <dir>`：指定资源与数据根目录（含 `ui/`、`bin/`、`data/`）
- `--force`：强制结束已运行的旧实例并重启
- `--version`：输出版本号与平台架构

---

## 目录结构

```text
ladder-tool/
├─ go/
│  ├─ wails.json                    # Wails v2 项目配置
│  ├─ cmd/ladder/main.go            # 桌面端入口（Wails Bind / Events / 托盘 / 快捷键 / 单实例锁）
│  └─ internal/
│     ├─ app/                       # 核心编排器（重计划、状态视图、P1/P2 业务能力）
│     ├─ bridge/                    # Wails 原生 IPC 绑定（WailsBridge）与统一路由分发
│     ├─ kernel/                    # 自持 mihomo 内核（YAML 渲染、场景组、DNS、端口自愈、热重载）
│     ├─ policy/                    # 策略引擎（伪节点/正则/倍率过滤、1h 均值+纯净度智能排序）
│     ├─ probe/                     # 节点延迟/纯净度探测、评分扣分拆解与出口体检
│     ├─ history/                   # 延迟滚动历史与近 1h 均值计算（超时=10000ms）
│     ├─ traffic/                   # mihomo WebSocket /traffic 实时推流与连接解析
│     ├─ uri/                       # 多协议 URI (vless/vmess/trojan/ss/hy2) 与 Base64 转 YAML
│     ├─ geodata/                   # GeoData（geosite/geoip/Country.mmdb）在线更新器
│     ├─ rules/ & rulestats/        # 自定义规则校验、快捷生成与规则流量统计
│     ├─ guard/                     # 后台守护与双通道熔断保护
│     ├─ capture/                   # LLM 模型调用会话被动捕获与主动探针
│     ├─ subcheck/ & subinfo/       # 订阅预检与流量/到期账本解析
│     ├─ tray/ & hotkey/            # 零 CGO 原生系统托盘与全局快捷键
│     ├─ platform/                  # Windows / macOS 平台适配（系统代理、自启、提权、单实例）
│     ├─ config/ & yaml/            # data/settings.json 深合并原子写 & 有序 YAML 渲染器
│     └─ update/                    # GitHub Releases 版本检查与静默更新
├─ ui/
│  ├─ index.html                    # Fluent 桌面控制台纯 HTML 骨架（零构建）
│  ├─ styles.css                    # Fluent 设计系统与深浅色主题样式
│  └─ js/                           # 原生 ES Modules 模块（core/api/status/nodes/audit/conns/subs/settings/capture/main）
├─ scripts/                         # build-go.ps1 / build-mac.sh 跨平台构建脚本
├─ installer/ladder.iss             # Windows Inno Setup 安装包脚本
├─ .github/workflows/release.yml    # GitHub Actions 双平台自动构建工作流
├─ bin/                             # mihomo 内核与默认 geodata/（不入 git 的运行文件在 data/）
└─ docs/                            # 架构与跨平台文档
```

---

## 隐私与安全设计

- **数据完全本地化**：订阅链接、节点画像、规则统计与运行日志全部保存在本地 `data/` 目录，不上传任何第三方统计或遥测数据。
- **零外部控制面暴露**：前端通过 Wails 进程内 IPC 与 Go 后端通信；`mihomo` 控制面仅绑定 `127.0.0.1` 并使用随机生成的 48 位 Bearer Secret 鉴权。
- **脱敏分享**：配置导出提供「脱敏导出」模式，自动擦除订阅 URL 路径与 GitHub Token，方便安全分享分流策略与设置。
- **安全更新**：应用更新仅接受 `github.com` / `*.githubusercontent.com` HTTPS 源，校验 SHA-256 摘要，跨主机跳转自动剥离鉴权头。

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。内置代理内核基于开源项目 [MetaCubeX/mihomo](https://github.com/MetaCubeX/mihomo)。
