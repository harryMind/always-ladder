# ladder-tool macOS 版本使用与构建指南

`ladder-tool` 的 Go 重写版（纯 Go 标准库，零外部依赖）原生支持 **macOS Apple Silicon (`darwin/arm64`)** 与 **macOS Intel (`darwin/amd64`)**，与 Windows 版共用同一套 Web 控制台（`ui/index.html`）与 `data/` 数据格式。

## 一、在 macOS 上安装与运行

### 1. 解压并放置应用
从 Release 下载对应架构的压缩包（M 系列芯片选 `darwin-arm64`，Intel 芯片选 `darwin-amd64`）：

```bash
tar -xzf ladder-0.3.0-darwin-arm64.tar.gz
mv ladder.app /Applications/
# 如遇 macOS 首次拦截未签名应用：
xattr -dr com.apple.quarantine /Applications/ladder.app
```

### 2. 安装 mihomo 内核（首次）
若发行包未内嵌 `mihomo`，运行内置脚本一键下载官方 mihomo 内核（`v1.19.34`）：

```bash
bash /Applications/ladder.app/Contents/Resources/setup-mihomo.sh
```

内核会被放置到 `/Applications/ladder.app/Contents/Resources/bin/mihomo` 并赋予可执行权限。

### 3. 启动
- **图形方式**：双击 `/Applications/ladder.app`，程序会自动在 `http://127.0.0.1:18080` 启动控制面并打开默认浏览器。
- **命令行方式**：
  ```bash
  /Applications/ladder.app/Contents/MacOS/ladder
  # 后台无浏览器模式：
  /Applications/ladder.app/Contents/MacOS/ladder --headless
  # 强制结束旧实例并重启：
  /Applications/ladder.app/Contents/MacOS/ladder --force
  ```

## 二、macOS 平台特性说明

| 能力 | macOS 实现 |
|---|---|
| 单实例锁 | `flock` 文件锁（`data/ladder.lock`），异常崩溃时内核自动释放，不会留下死锁 |
| TUN 透明代理 | 设备名 `utun198`；普通规则/全局模式无需 root，开启 TUN 时自动通过 macOS 系统弹窗（`osascript`）按需提权，或以 `sudo` 启动 |
| 开机自启 | 设置页开启「开机自启」后自动写入 `~/Library/LaunchAgents/com.ladder-tool.ladder.plist` 并 `launchctl load` |
| 端口与分流 | 规则口 `127.0.0.1:7899`、探测口 `127.0.0.1:7898`、兼容口 `127.0.0.1:10090`；内置 `PROCESS-NAME,mihomo,DIRECT` 防环规则 |
| 数据迁移 | 直接将 Windows 的 `data/settings.json` 与 `data/profiles.json` 复制到 `ladder.app/Contents/Resources/data/` 即可无缝迁移 |

## 三、开发者构建

### 在 Windows 上一键交叉编译（Windows + macOS 双架构）
```powershell
powershell -ExecutionPolicy Bypass -File scripts\build-go.ps1
```
产物位于 `dist\go\`：
- `ladder-<ver>-windows-amd64.exe`
- `ladder-<ver>-darwin-arm64.tar.gz`（含 `ladder.app`）
- `ladder-<ver>-darwin-amd64.tar.gz`（含 `ladder.app`）

### 在 macOS 本机构建 `.app` 与 `.dmg`
```bash
DOWNLOAD_MIHOMO=1 bash scripts/build-mac.sh arm64
# 或 Intel：
DOWNLOAD_MIHOMO=1 bash scripts/build-mac.sh amd64
```
