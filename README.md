# ladder-tool

> 仓库：<https://github.com/harryMind/always-ladder>（私有）· 安装包见 [Releases](https://github.com/harryMind/always-ladder/releases)

跨平台本地代理编排工具（Windows / macOS）：**订阅导入 → 节点画像 → 地区粘性选节点 → 国内外透明分流（TUN）→ 后台守护**。
自持 `mihomo` 内核，后端为纯 **Go** 实现（`go/`），前端为单文件 Web 控制台（`ui/index.html`）。

## 构建与运行（Go 跨平台版）

- **在 Windows 上一键测试并交叉编译 Windows + macOS 双架构发行包**：
  ```powershell
  powershell -ExecutionPolicy Bypass -File scripts\build-go.ps1
  ```
  产物位于 `dist\go\`：
  - `ladder-<ver>-windows-amd64.exe`
  - `ladder-<ver>-darwin-arm64.tar.gz`（含 `ladder.app`）
  - `ladder-<ver>-darwin-amd64.tar.gz`（含 `ladder.app`）
- **在 macOS 本机构建 `.app` 与 `.dmg`**（可自动内嵌 `mihomo` 内核）：
  ```bash
  DOWNLOAD_MIHOMO=1 bash scripts/build-mac.sh
  ```
- **源码直接运行**：
  ```powershell
  cd go
  go run ./cmd/ladder --root ..
  # 后台无浏览器模式：
  go run ./cmd/ladder --root .. --headless
  # 强制结束旧实例并重启：
  go run ./cmd/ladder --root .. --force
  ```
- **权限说明**：规则/全局模式无需管理员权限；仅开启 TUN 透明分流时按需提权（Windows 弹 UAC，macOS 弹系统授权弹窗），取消提权则回退关闭 TUN。发行包不含 `data/`（个人订阅与配置不会随包分发）。详情见 [`docs/MACOS.md`](docs/MACOS.md)。

## 订阅、流量与分流

- **订阅流量与到期**：添加或刷新订阅时读取机场的 `subscription-userinfo` 响应头，订阅页显示已用/总量、百分比进度条与到期剩余天数（接近用尽或已过期会变色）。机场不给这个头时整行隐藏，不影响使用。
- **订阅自动更新**：订阅页可开定时刷新（1/6/12/24 小时），后台线程按间隔重新拉取订阅并更新账本；也可「立即刷新全部」。间隔限制在 15 分钟 ~ 7 天。
- **实时流量与速率**：状态页展示下行/上行速率（对内核 `/connections` 的累计字节做差分）、峰值、累计流量、活跃连接数与内核内存，每秒刷新。
- **延迟历史趋势**：每次探测（含超时）写入滚动历史（`data/latency_history.json`，每节点约 24 小时），节点页「趋势」列画折线，超时画成断点而不是 0。
- **节点能力筛选**：节点页第二排 chips 可按 Google / Codex / Claude 可用、家宽、纯净、低延迟、带宽达标组合筛选；只筛不改策略，与「必须放行」那排不同。
- **节点测速**：按需测带宽（经探测口限时下载样本，默认 8 秒封顶），结果并入画像；可单测或「测速全部」，后台排队执行，界面显示进度。
- **自定义分流规则**：设置页可增删规则，校验后注入到内置规则之后、`MATCH,PROXY` 之前（内核自上而下首次命中，放错位置会永不生效）。策略仅限 `DIRECT / PROXY / REJECT`，禁止自定义 `MATCH`；改完立即重载内核。
- **规则命中可视化**：「连接」页列出每条活跃连接命中的规则类型与载荷、实际链路、进程与上下行流量，按流量降序。
- **API**：`GET /api/traffic`、`GET /api/connections`、`GET /api/history?shell=`、`GET|POST /api/speed`、`GET|POST /api/rules`、`POST /api/subscription/refresh`；`/api/settings` 支持 `subAuto` 段。

## 版本检查与更新（推送更新）

- **更新源**：GitHub Releases，默认 `harryMind/always-ladder`（私有库，**必须填访问令牌**才能查到 Release；令牌只存本机 `data\settings.json`，不入库）。设置页「版本与更新」可改 `owner / repo`；清单即 `GET https://api.github.com/repos/{owner}/{repo}/releases/latest`，资产优先取名字含 `ladder-setup` 的 `.exe`。
- **时机**：启动 8 秒后后台检查一次（可关），不做定时轮询；设置页「检查更新」可手动触发。
- **行为**：发现新版本只在顶部横幅提示（版本号 + 发布说明），**点「立即更新」才下载**；下载完成后点「立即更新」静默安装并自动拉起新版本。不点就不动，不打断正在跑的代理。
- **安装**：`ladder-setup-x.y.z.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART`，由独立进程等安装结束后拉起新 exe；旧进程先停内核再退出（内核随 Job Object 退出，TUN 不悬空）。`data\` 不入安装包，订阅 / 设置 / 画像保留。
- **校验**：只接受 https 的 `github.com` / `api.github.com` / `*.githubusercontent.com`，跨主机跳转丢弃 Authorization；资产带 `digest`（sha256）时强制校验，不过不安装；下载先写 `.part`，失败即清理。
- **出口**：直连优先，失败依次走内核规则口 7899、兼容口 10090。
- **API**：`GET /api/update`、`POST /api/update/check`、`POST /api/update/download`、`POST /api/update/install`。
- **发新版**：把 `go/internal/version/version.go` 的 `Version` 与 `installer/ladder.iss` 的 `MyAppVersion` 一起改（`scripts/build-go.ps1` 会校验不一致并中止），构建后把 `dist\go\` 产物上传到 GitHub Release，tag 用 `v<版本>`。

## 快速开始

1. 启动 `ladder` 后打开控制台 → 「订阅」→ 粘贴机场订阅链接 → 添加（支持多订阅；也可选"本地文件"导入 YAML）。
2. 状态页顶部开关簇：模式段 **规则分流 / 全局代理 / TUN 透明** 三选一预选，**代理未开启时也可先选**；开关组件控制启停（关=直连，开=按预选模式接通）。TUN 透明=整机流量透明接管，开启时按需弹 UAC 提权（取消则回退关 TUN）；规则/全局热切换不重启内核；预选与开关状态重启后保持。关闭期间守护只检查国内连通、探测暂停。API：`POST /api/arm {arm}`、`POST /api/proxy {on}`。
2. 新节点会立即被全量画像（延迟 / 出口 / Google / Codex / Claude / 纯净度）。
3. 「状态」页点地区卡片选定地区（或保持 `auto`：自动选健康节点最多的地区）。
4. 「节点」页按 **地区 / Google / Codex / Claude / 机房 IP** 任意组合筛选；策略可切 **稳定优先 / 延迟优先**。
5. **选择模式**：`自动选` = 固定地区 + 策略排序，地区 fallback 内自动取健康节点；`手动选` = 在节点行「选用」列指定任意节点（**含被淘汰但延迟低的节点**），PROXY 组直指该节点壳组，守护不再自动换地区；手动节点消失时回退自动并告警。API：`POST /api/select {mode, node}`。

## 它如何保证 agy 一直能跑

| 机制 | 说明 |
|---|---|
| TUN 全局透明 | 所有进程无感分流：`GEOSITE,cn` / `GEOIP,CN` 直连，其余走代理；DNS 用 `fake-ip` + `nameserver-policy`，境外域名经代理解析 |
| 地区粘性 | 每个地区一个 `fallback` 组，成员按策略排序；节点挂了内核秒级切到同地区下一个健康节点，**出口国家不变** |
| 硬过滤 | Google / Codex / Claude 任一被风控（`400 location not supported` / `403`）即淘汰；机房 IP（`hosting=true`）默认淘汰 |
| 守护（每 30s） | 内核存活 / API 可达 / TUN 一致性 / 透明探针 / 出口 IP 变化重判 / 当前地区全挂自动换地区 |
| 熔断 | 国内直连与代理**同时**失败 → 判定 TUN 路由异常 → 立即停内核恢复直连；90s 后重试，10 分钟 3 次则锁定 |
| 兼容口 10090 | 猫猫云退出后自动接管 `127.0.0.1:10090`，已启动的 agy 进程（环境变量 `HTTP_PROXY=127.0.0.1:10090`）不断线 |
| 随父退出 | 内核绑在 Job Object 上，控制面进程崩溃时内核随之退出，TUN 不会"悬空" |

## 出口纯净度五维体检

「状态」页的 **出口纯净度体检** 面板（`GET /api/audit` 服务端视角 + 浏览器实测，结果经 `POST /api/audit-report` 回写当前节点画像）：

| 维度 | 测法 | 判定 |
|---|---|---|
| WebRTC 泄露 | 浏览器 STUN（`stun.l.google.com:19302`）收集 srflx 候选，与 HTTP 出口 IP 对比 | 候选出现非出口地址 = **严重**（网站可绕过代理看到真实地址） |
| 机房 / 数据中心 IP | ip-api `hosting`（限流/混合内容受限时回退服务端画像） | `hosting=true` = 警告（托管/云网络，非家庭宽带） |
| 代理 / VPN 标记 | ip-api `proxy` | 被公开情报库标记 = 警告 |
| IP 时区 ↔ 系统时区 | 出口 IP 时区（ip-api `timezone` / Cloudflare meta）与本机 UTC 偏移对比 | 不一致 = 警告（异地出口特征） |
| 中转延迟特征 | 优先浏览器全程往返 − Cloudflare meta `clientTcpRtt`（出口→边缘）；meta 不可达时回退**本机↔节点服务器 TCP 握手**（server/port 从订阅缓存读，mihomo API 不返回地址） | 差值 / 握手 > 120ms = 警告（设备与出口之间隔着较远中转） |

- 体检经**当前浏览器出口**执行：代理开启时即代理出口，直连时即本机真实出口；服务端视角在代理开启时经探测口 7898 复核。
- `speed.cloudflare.com/meta` 对部分机房出口返回 403，此时中转维自动降级为 TCP 握手法，面板与节点详情会注明测法（`relayVia`）。
- 风险分 `riskScore` 扣分：机房 −60、代理标记 −30、时区错位 −10、中转 > 120ms −10（下限 10）。
- 直连模式下周期探测跳过，画像新字段（时区/中转）在代理重新开启后的全量探测补齐；浏览器体检随时可跑并回写。
- **节点出口视角**：浏览器出口≠节点出口时（如直连模式），面板下方单独报告节点出口结论——ip-api **按 IP 直查**（`geo_of_ip`，直连即可、10 分钟缓存），不依赖代理开启。
- **DNS 解析器国家 ↔ IP 国家**：优先 bash.ws 活体测试（随机子域触发系统解析器 → 取解析器列表）；国内直连 bash.ws 子域探针不可达时，降级为**内核 DNS 配置静态分析**（`dns_config_audit`：境外域名 fallback 是否全经国内 DoH），标"配置级潜在泄漏"。
- **大陆分流双出口**：服务端同时取大陆 echo（myip.ipip.net）与境外 echo（ip-api）：规则分流下两 IP 不同=设计预期；全局模式下不同=警告（存在绕过代理的流量）；直连/单一出口=通过。

## 外部纯净度情报（proxycheck.io）

- 源：`https://proxycheck.io/v2/{ip}?vpn=1&risk=1&asn=1`，**无键**（100 次/天；免费注册键 1000 次/天）。国内直连实测可达。
- 缓存：按**出口 IP** 缓存 24h（`data/rep_cache.json`），失败结果缓存 60 秒防重试风暴；64 节点日常消耗仅几十次/天。
- 字段：`proxy=yes/no`、`type`（VPN/TOR/DCH/…）、`risk` 0–100（>66 高危、34–66 高风险）、provider/国家/时区。
- 作用：① `riskScore` 追加扣分（proxy 命中且 ip-api 未计 −30、TOR −40、risk>66 −20、34–66 −10）；② 排序降权（stable/fast 均在 tier 后插入情报坏标志位）；③ 面板「代理/VPN 标记」「机房」两行与节点视角块、节点详情显示情报来源与 risk；④ **硬淘汰开关** `policy.extHard`（节点页 chip「外部情报硬淘汰」，**默认关**）：打开后命中 proxy/VPN/TOR 或 risk>66 直接淘汰（reason `extrep`）。机场出口几乎全被标记 VPN/代理，默认开会在开开关瞬间清空节点池，故默认关。
- 情报是第三方数据库结论，存在误报与滞后：只作输入之一，与 ip-api、浏览器实测并列展示，不单独作为唯一真理。

## 模型连通（侧栏「模型连通」页）

- **被动会话捕获**：每秒轮询 mihomo controller `/connections`，命中 LLM 域名（OpenAI/ChatGPT、Gemini/AI Studio、Anthropic/Claude、DeepSeek、xAI/Grok）的连接记为会话；连接消失即结算：时长、上行/下行字节、出口链路（节点名或直连）、结果（有数据流=接通 / 零字节=无数据）。保留最近 400 条。
- **厂商主动探针**：经探测口请求厂商 endpoint（`api.openai.com/v1/models`、Gemini discovery、`api.anthropic.com/v1/models` 等）：200/401/404/405=接通（401 只是没带 key，说明 TLS+HTTP 已到达），400/403=风控/地区限制，超时/其余=不通。厂商卡显示最近一次探针结论与耗时。
- 筛选：按厂商 chip 过滤会话；「全部探针」一键测五家。直连模式下会话链路显示「直连」，探针结论即本机直连连通性。
- API：`GET /api/capture`、`POST /api/capture/probe {provider?}`。

## 目录

```
ladder-tool/
├─ go/                                  Go 跨平台后端（标准库，零外部依赖）
│  ├─ cmd/ladder/main.go               入口（单实例锁、孤儿内核清理、按需提权）
│  └─ internal/
│     ├─ app/        编排：重计划（replan）、状态视图、用户操作
│     ├─ kernel/     自持 mihomo：YAML 渲染、启停、热重载、REST、Job Object
│     ├─ policy/     硬过滤 → 排序（stable/fast）→ 地区分组 → plan
│     ├─ probe/      延迟 / 出口画像 / AI 三探针，后台周期
│     ├─ guard/      守护：存活、透明探针、熔断、自动换地区、legacy 接管
│     ├─ platform/   Windows / macOS 平台抽象（单实例锁、提权、开机自启、TUN）
│     ├─ regions/    节点名 → 地区（国旗 emoji / 中英文关键词）
│     ├─ subcheck/   订阅链接预检：经代理拉取，带回机场服务端真实报错
│     ├─ subinfo/    订阅流量账本（subscription-userinfo 解析）
│     ├─ server/     本地 HTTP 控制面（仅 127.0.0.1:18080）
│     ├─ traffic/    实时流量差分 + 连接规则命中整理
│     ├─ history/    延迟历史滚动存储
│     ├─ speedtest/  节点带宽测速
│     ├─ rules/      自定义分流规则校验与渲染
│     ├─ rulestats/  规则命中与流量统计
│     ├─ capture/    LLM 模型连通会话捕获与主动探针
│     ├─ update/     版本检查与更新（GitHub Releases）
│     ├─ config/     data/settings.json 读写
│     └─ yaml/       mihomo 配置 YAML 渲染器
├─ ui/index.html                        Web 控制台（单文件，无构建）
├─ scripts/                             build-go.ps1 / build-mac.sh 跨平台构建脚本
├─ installer/                           Windows Inno Setup 模板
├─ bin/                                 mihomo 内核（v1.19.34）+ geodata/
├─ examples/upstream-local.yaml         示例：本地文件订阅
├─ data/                                运行时：settings / profiles / 节点缓存 / runtime / logs
├─ docs/                                REQUIREMENTS.md、ARCHITECTURE.md、MACOS.md
└─ guard/                               v0 寄生式守护（参考实现，已被取代）
```

## 运行现状（2026-12-05 起：ladder 是唯一的代理控制面）

- 猫猫云与 Clash Verge 已关闭；两者在本机都**没有**开机自启项（计划任务 / Run 键 / 服务 / 启动文件夹均无），无需额外处理。
- ladder 已接管 `127.0.0.1:10090`：用户级环境变量 `HTTP_PROXY/HTTPS_PROXY=127.0.0.1:10090` 保留，已启动的 agy 进程和任何读这两个变量的 CLI 继续可用；其余流量走 TUN 透明分流。
- 系统代理保持关闭（`ProxyEnable=0`），不需要设置——TUN 已覆盖全部进程。
- 开机：桌面产品由用户手动启动（关窗收托盘，可选开机自启）；源码服务模式的计划任务 `ladder-tool` 已停用（`install.ps1` 可重建）；v0 任务 `DoubaoProxyGuard` 保持 Disabled。
- 示例订阅 `examples/upstream-local.yaml`（转发到猫猫云 10090）已从设置移除，猫猫云退出后它会变成指向 ladder 自身的回环，不要再加回来。

## 订阅添加不了怎么办

添加时会先做**预检**（`go/internal/subcheck`）：依次经内核规则口 7899 → 兼容口 10090（若猫猫云在监听）→ 直连 拉取链接；拿不到订阅内容就返回 400，**不写入设置**，并把机场服务端的原话显示在弹窗里。常见原因：

| 弹窗内容 | 含义 | 处理 |
|---|---|---|
| `HTTP 403：token is error` | 链接里的 token 在机场服务端无效（复制不完整 / 已重置订阅） | 去机场面板重新复制订阅链接，或重置订阅 |
| `HTTP 403/404` 其他文案 | 流量到期、套餐失效、路径错 | 按文案对应处理 |
| `无法建立连接（…）` 且经直连 | 订阅域名被墙，且当前没有任何可用出口 | 先让一个出口可用（猫猫云开着），或把订阅内容存为本地 YAML 用「本地文件」导入 |
| `返回的是网页而非订阅内容` | 链接是面板页面而不是订阅接口 | 复制"订阅链接"而非面板地址 |

机场订阅域名多数被墙，内核后续刷新通过 `proxy: PROXY` 经节点拉取，不再依赖直连。

## 文档

- [`docs/REQUIREMENTS.md`](docs/REQUIREMENTS.md) —— 需求、三维筛选、分流三层、决策记录
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) —— 落地架构、内核配置要点、关键实测结论
- [`docs/MACOS.md`](docs/MACOS.md) —— Go 跨平台版与 macOS（Apple Silicon / Intel）安装、构建与使用指南

## Go 重写版与 macOS 支持

`go/` 目录已提供纯 Go 标准库（零外部依赖、`CGO_ENABLED=0`）完整后端实现，与现有 `ui/index.html` 和 `data/` 磁盘格式 100% 兼容，支持 **Windows (`amd64`)**、**macOS Apple Silicon (`darwin/arm64`)** 与 **macOS Intel (`darwin/amd64`)**：

```powershell
# 在 Windows 上一键运行单测并交叉编译 Windows + macOS 双架构发行包（含 ladder.app）：
powershell -ExecutionPolicy Bypass -File scripts\build-go.ps1
```

在 macOS 本机运行 `DOWNLOAD_MIHOMO=1 bash scripts/build-mac.sh` 可同时打包内嵌 `mihomo` 内核的 `.app` 与 `.dmg`。详情见 [`docs/MACOS.md`](docs/MACOS.md)。

## 本次实测结论（2026-12-05）

1. 代理组引用订阅节点**只能用 `use + filter`**，`proxies:` 显式名在 provider 加载前解析会 `not found`；因此每个节点一个壳组（`N-xxxxxxxx`），地区 fallback 按策略顺序引用壳组。
2. 热重载用 `PUT /configs?force=true {"payload": <yaml>}`（204）；`{"path"}` 要求绝对路径。
3. TUN 适配器在内核快速重启后约 **15s** 才能重建（wintun `file already exists` 重试）；`start()` 必须等到 `/configs tun.enable=true` 才算就绪。
4. 官方 amd64 发行包内嵌 wintun，无需单独 `wintun.dll`。
5. mihomo http provider 的 `header` 值必须是**列表**（`User-Agent: ["clash.meta"]`），写成字符串会让内核启动即 fatal：`'header[User-Agent]' is not a slice`。
6. 新订阅节点必须在首个周期被全量画像：不能只在 `profiles` 为空时全量（旧缓存会让它跳过），auto 模式又只画像"已生效地区"，而地区选择依赖画像。现在"从未做过 AI 探针"的节点在 auto 周期里也会全量。
7. ip-api 限流回退到 Cloudflare trace 时没有 `hosting` 标志，纯净度必须显示"未判定"而不是"纯净"。
8. **Windows 自带 curl（schannel）在 TLS 1.3 + HTTP/2 下对部分节点会假阴性**（`failed to receive handshake`，0.2s 内失败），加 `--http1.1` 或 `--tlsv1.2 --tls-max 1.2` 即 200。验证分流请以浏览器或 Python(OpenSSL) 为准，不要只信 curl。
