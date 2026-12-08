# ladder-tool 架构设计（v1 已落地）

> 对应 `docs/REQUIREMENTS.md`。核心：**自持 mihomo 内核 + TUN 透明分流 + 策略层只维护代理组成员，切换交给内核 fallback**。

## 一、分层与数据流

```
L6 控制面   ui/index.html ──JSON──▶ server.py（127.0.0.1:18080）
                                        │ 用户操作：选地区 / 切策略 / 改过滤 / 加订阅 / 探测 / 重启
L4 策略     policy.build_plan(nodes, profiles, policy)  ──▶  plan{nodes, regions, order, selected, excluded}
                   ▲                              │
L3 探测     probe.py ──profiles.json──▶ app.replan() ─┤ kernel.reload(plan)  PUT /configs?force=true {payload}
                   ▲                              │ kernel.apply_selection(PROXY → REGION-XX)
L5 守护     guard.py（30s）──────────────────────┘ 存活 / 透明探针 / 熔断 / 自动换地区 / legacy 接管
L2 内核     kernel.py ──▶ bin/mihomo.exe（Job Object）──▶ TUN "Ladder" + mixed 7899 + probe 7898 + legacy 10090
L1 接入     mihomo proxy-providers（sub_<id>：http 订阅 / file 本地）──▶ /providers/proxies 发现节点
```

关键不变量：**策略层从不 `PUT /proxies/REGION-*` 去切节点**。它只决定"组里有谁、顺序如何"，运行期的切换由内核 `fallback` 完成。

## 二、内核配置（渲染结果）

### 代理组三层

```yaml
proxy-groups:
  - {name: PROXY,     type: select,   proxies: [REGION-US, REGION-JP, …, DIRECT]}   # 顺序 = 地区优先级
  - {name: PROBE,     type: select,   proxies: [N-…, N-…]}                           # 探测口 7898 绑定此组
  - {name: REGION-US, type: fallback, proxies: [N-…, N-…], url: gstatic/204, interval: 60, lazy: false, max-failed-times: 3}
  - {name: N-1a2b3c4d, type: select, use: [sub_A, sub_B], filter: "^<节点全名>$"}      # 壳组：精确命中一个订阅节点
```

为什么要"壳组"：实测代理组 `proxies:` 显式引用订阅节点会在 provider 加载前解析而报 `not found`，**只有 `use + filter` 能引用订阅节点**。壳组名是 ASCII 安全的（`delay` API 对含中文/emoji 的路径返回 404），且 fallback 的顺序完全由我们控制。

### TUN 与 DNS

```yaml
tun: {enable: true, stack: mixed, device: Ladder, auto-route: true, auto-detect-interface: true,
      strict-route: false, dns-hijack: [any:53, tcp://any:53], mtu: 1500}
dns: {enhanced-mode: fake-ip, nameserver-policy: {geosite:cn: [223.5.5.5, 119.29.29.29],
      geosite:geolocation-!cn: ["https://dns.google/dns-query#PROXY"]}, proxy-server-nameserver: [alidns DoH]}
```

### 规则

```yaml
rules:
  - PROCESS-NAME,mihomo-windows-386.exe,DIRECT   # 防环：猫猫云内核出站不进 TUN
  - PROCESS-NAME,mihomo.exe,DIRECT
  - DOMAIN-SUFFIX,{googleapis,anthropic,openai}.com / claude.ai → PROXY
  - GEOSITE,private,DIRECT ; GEOSITE,cn,DIRECT ; GEOIP,private,DIRECT,no-resolve ; GEOIP,CN,DIRECT
  - MATCH,PROXY
```

### 监听器

| 名称 | 端口 | 作用 |
|---|---|---|
| mixed | 7899 | 规则口（无 TUN 时的分流口、调试） |
| probe-in | 7898 | `proxy: PROBE` —— 探测专用，切换 PROBE 即可让任意节点承载探测流量，不走规则 |
| legacy-in | 10090 | 空闲时才绑定：接管猫猫云的端口，让已启动的 agy 进程不断线 |

## 三、探测（probe.py）

逐节点、串行（避免 ip-api 45 次/分钟限流）：

| 步骤 | 接口 | 判定 |
|---|---|---|
| 延迟 | `GET /proxies/{shell}/delay` (gstatic 204) | 无返回 → `alive=false`，跳过后续 |
| 出口画像 | 经 7898 → `ip-api.com`（失败回退 Cloudflare trace） | exitIp / country / isp / hosting / proxy / mobile |
| Google | `POST cloudcode-pa.googleapis.com/v1internal:loadCodeAssist` | 401/404/200 放行；400/403 风控 |
| Codex | `GET api.openai.com/v1/models` | 401 放行；403 风控 |
| Claude | `GET api.anthropic.com/v1/models` | 401 放行；403 风控 |
| 纯净度 | `risk = 100 − 60·hosting − 30·proxy` | 标签：纯净 / 代理标记 / 机房 |

画像字段：`alive, latencyMs, okStreak, failCount, exitIp, countryCode, isp, hosting, proxy, riskScore, google, codex, claude, checkedAt`。
地区**以实测出口为准**（`regionSource=exit`），无画像时回退节点名（`name`）。

周期：`probeIntervalSec`（默认 300s）一轮；当前地区节点每轮全量，其余节点每 3 轮全量（中间只测延迟）；首次运行全量。分类结果变化 → `on_change` → `replan`（防抖 4s）。

## 四、策略（policy.py）

```
hard_filter: alive=false → down; google/codex/claude == blocked（按开关）→ 淘汰; hosting（默认淘汰）; proxy 标志（默认允许）
sort_key:    stable → (tier, -okStreak, failCount, latency)   tier 0=有连续成功 1=已测但 0 连续 2=未测
             fast   → (tier, latency, failCount, -okStreak)
build_plan:  regions[iso] = 排序后的壳组；order = 健康数降序 → 中位延迟升序；selected = policy.region 或 order[0]
```

## 五、守护（guard.py，每 30s）

```
熔断锁定？ → 停手
熔断冷却 90s 内？ → 等待；到期 → 重新拉起内核
进程不存在 → 拉起；API 不可达 → restart
设置要 TUN 但 /configs 报 false（连续 3 次）→ restart
透明探针（无代理直连）：国外 gstatic 204 ?  国内 baidu 200 ?
   都失败 → _trip()：停内核（路由立即恢复直连），记一次；10 分钟 3 次 → 锁定
   国外失败、国内正常 → 请求地区重探；连续 3 次 → 自动切到 order 的下一个地区
观测 PROXY→REGION→N-xx 的 now 变化 → 事件时间线
每 geoCheckMinutes 直连查 ip-api → 出口 IP 变化 → 触发重判
legacyPort 空闲且未绑定 → replan（接管）
```

## 六、已验证的运行特性

| 现象 | 处理 |
|---|---|
| wintun 适配器在快速重启后 ~15s 才能重建 | `Kernel.start()` 在 TUN 启用时轮询 `/configs tun.enable` 最长 35s |
| 探测首轮与热重载撞车误判 down | 守护 10s 内发现代理失败 → 触发重探 → 自愈（已实测） |
| `/connections` 空闲时为 `null` | 读取时 `or []` |
| 猫猫云内核 DoH（cloudflare）直连超时 | 与 ladder 无关（其流量按防环规则直连），不影响节点 |

## 七、目录

见 `README.md`。`data/`：`settings.json`（含内核 secret）、`profiles.json`、`geoip_cache.json`、`nodes.json`、`status.json`、`runtime/`（mihomo home）、`logs/`。
