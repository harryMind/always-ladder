# ProxyGuard —— 代理 / agy 守护

一个跑在本机的巡检工具，每分钟检查一次，保证：

1. **代理内核活着**：`mihomo` 进程在、`127.0.0.1:10090` 在监听；掉了就拉客户端。
2. **系统代理指向正确**：`ProxyEnable=1`、`127.0.0.1:10090`，并把字节系域名写进直连白名单（否则 Clash Verge 之类一启动就会把它改回去）。
3. **真的能连 Google**：不是只看端口，而是打一次 `cloudcode-pa` 探针（401/404 都算通）。
   不通就按候选列表自动换节点；最多换 4 个，全不通就重启内核。
4. **出口 IP 合格**：每 10 分钟查一次出口归属，命中下面任一条件就换节点：
   - 在黑名单里（默认 `103.127.218.202`，就是那个被 Google 判“地区不支持”的台湾机房 IP）
   - `hosting=true`（机房段，Google 风控优先拦这种）
   - 国家不在允许列表里（默认 US / JP / SG / TW / KR / UK / DE / CA / FR / AU / NL）
5. **agy 活着**：进程不在就记 `ERROR`；步骤目录超过 90 分钟没更新记 `WARN`（定时器正常是 30~50 分钟一跳）。

> 国内直连不用额外处理：内核是规则模式，CN 域名本来就直连（工具会顺带用 `baidu.com` 验证这条路径）。

## 文件

| 文件 | 作用 |
|---|---|
| `ProxyGuard.ps1` | 主脚本，跑一次 = 一次巡检 |
| `config.json` | 全部可调参数 |
| `install.ps1` | 注册/卸载计划任务 |
| `run-hidden.vbs` | 隐藏启动器（必须保持 ANSI/ASCII，否则 WSH 报错） |
| `logs/guard-YYYYMMDD.log` | 巡检日志 |
| `status.json` | 最近一次巡检的结构化结果 |

## 安装

```powershell
powershell -ExecutionPolicy Bypass -File "C:\Users\Administrator\Doubao\chats\2026-12-05\new-chat\proxy-guard\install.ps1"
```

装完是一个计划任务 `DoubaoProxyGuard`：登录时启动 + 每 1 分钟跑一次，通过 `run-hidden.vbs` 完全隐藏启动（不闪黑框），多实例不并发。

## 日常用法

```powershell
$d = "C:\Users\Administrator\Doubao\chats\2026-12-05\new-chat\proxy-guard"

# 看当前状态（只读，不改任何东西）
powershell -File "$d\ProxyGuard.ps1" -Status

# 立刻巡检一次
powershell -File "$d\ProxyGuard.ps1"

# 手动换一个节点
powershell -File "$d\ProxyGuard.ps1" -ForceRotate

# 看日志
Get-Content "$d\logs\guard-$(Get-Date -Format yyyyMMdd).log" -Tail 30

# 卸载
powershell -File "$d\install.ps1" -Uninstall
```

## 配置要点（config.json）

| 键 | 说明 |
|---|---|
| `proxyPort` / `controllerPort` | 代理端口 `10090`、内核 API 端口 `9790` |
| `clientExe` | 内核挂了时用来拉起的客户端路径 |
| `selectorGroup` | 实际生效的节点组，`猫猫云` |
| `nodeCandidates` | 自动切换的候选节点（子串匹配，按顺序尝试） |
| `blockedExitIps` | 出口黑名单 |
| `allowedCountries` | 允许的出口国家 |
| `restartCoreOnFailure` | 全节点不通时是否重启内核 |
| `agyAutoRestart` | agy 挂了是否自动拉起（默认 `false`，避免重复起会话） |
| `agyStaleWarnMinutes` | 多久没新步骤算“可能卡住” |

## 注意

- 工具**不会**杀别人的进程，也不会改动节点选择，除非探测或出口判定失败。
- 它只改 `HKCU` 的系统代理，属于当前管理员用户，不涉及全局。
- 如果同时开 Clash Verge，两边会抢系统代理；守护会把代理改回 `10090`，但建议只保留一个客户端。
