# 跨平台 Go 构建脚本：一次产出 Windows (amd64) 与 macOS (arm64 / amd64) 发行包
# 用法：powershell -ExecutionPolicy Bypass -File scripts\build-go.ps1
param(
    [switch]$SkipTests
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$goDir = Join-Path $root 'go'
$outDir = Join-Path $root 'dist\go'

# 版本一致性守卫
$goVer = (Select-String -Path (Join-Path $goDir 'internal\version\version.go') -Pattern 'Version\s*=\s*"([^"]+)"').Matches[0].Groups[1].Value
$issPath = Join-Path $root 'installer\ladder.iss'
if (Test-Path $issPath) {
    $issVer = (Select-String -Path $issPath -Pattern '#define MyAppVersion "([^"]+)"').Matches[0].Groups[1].Value
    if ($goVer -ne $issVer) {
        throw "版本不一致：go/internal/version/version.go=${goVer}，installer/ladder.iss=$issVer"
    }
}
Write-Host "==> 构建 ladder Go 版 v$goVer"

Push-Location $goDir
try {
    if (-not $SkipTests) {
        Write-Host "==> 运行单元测试..."
        & go test ./...
        if ($LASTEXITCODE -ne 0) { throw "go test 失败" }
    }

    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
    $env:CGO_ENABLED = '0'
    $ldflags = '-s -w'

    # 1. Windows amd64
    Write-Host "==> 编译 windows/amd64..."
    $env:GOOS = 'windows'; $env:GOARCH = 'amd64'
    $winBin = Join-Path $outDir "ladder-$goVer-windows-amd64.exe"
    & go build -trimpath -ldflags $ldflags -o $winBin ./cmd/ladder
    if ($LASTEXITCODE -ne 0) { throw "windows/amd64 编译失败" }

    # 2. macOS arm64 & amd64 (.app bundle + tar.gz)
    foreach ($arch in @('arm64', 'amd64')) {
        Write-Host "==> 编译 darwin/$arch 并组装 ladder.app..."
        $env:GOOS = 'darwin'; $env:GOARCH = $arch
        $stage = Join-Path $outDir "darwin-$arch"
        if (Test-Path $stage) { Remove-Item $stage -Recurse -Force }
        $appDir = Join-Path $stage 'ladder.app'
        $macOSDir = Join-Path $appDir 'Contents\MacOS'
        $resDir = Join-Path $appDir 'Contents\Resources'
        New-Item -ItemType Directory -Force -Path $macOSDir, (Join-Path $resDir 'ui'), (Join-Path $resDir 'bin\geodata') | Out-Null

        $macBin = Join-Path $macOSDir 'ladder'
        & go build -trimpath -ldflags $ldflags -o $macBin ./cmd/ladder
        if ($LASTEXITCODE -ne 0) { throw "darwin/$arch 编译失败" }

        # 复制 UI 与 geodata
        Copy-Item (Join-Path $root 'ui\*') (Join-Path $resDir 'ui') -Recurse -Force
        $geoSrc = Join-Path $root 'bin\geodata'
        if (Test-Path $geoSrc) {
            Copy-Item (Join-Path $geoSrc '*') (Join-Path $resDir 'bin\geodata') -Recurse -Force
        }

        # 写入 Info.plist
        $plist = @"
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>ladder</string>
  <key>CFBundleDisplayName</key>
  <string>ladder 代理控制台</string>
  <key>CFBundleIdentifier</key>
  <string>com.ladder-tool.ladder</string>
  <key>CFBundleVersion</key>
  <string>$goVer</string>
  <key>CFBundleShortVersionString</key>
  <string>$goVer</string>
  <key>CFBundleExecutable</key>
  <string>ladder</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
"@
        [System.IO.File]::WriteAllText((Join-Path $appDir 'Contents\Info.plist'), $plist, [System.Text.UTF8Encoding]::new($false))

        # 写入 macOS 端一键安装 mihomo 内核脚本
        $setupSh = @"
#!/usr/bin/env bash
set -euo pipefail
SCRIPT_DIR="`$(cd "`$(dirname "`$0")" && pwd)"
BIN_DIR="`$SCRIPT_DIR/bin"
mkdir -p "`$BIN_DIR"
ARCH="`$(uname -m)"
if [ "`$ARCH" = "arm64" ]; then
  MIHOMO_ARCH="arm64"
else
  MIHOMO_ARCH="amd64"
fi
VER="v1.19.34"
URL="https://github.com/MetaCubeX/mihomo/releases/download/`${VER}/mihomo-darwin-`${MIHOMO_ARCH}-`${VER}.gz"
echo "正在下载 mihomo (`$MIHOMO_ARCH `$VER)..."
curl -fL "`$URL" -o "`$BIN_DIR/mihomo.gz"
gunzip -f "`$BIN_DIR/mihomo.gz"
chmod +x "`$BIN_DIR/mihomo"
echo "完成：`$BIN_DIR/mihomo"
"@
        [System.IO.File]::WriteAllText((Join-Path $resDir 'setup-mihomo.sh'), $setupSh.Replace("`r`n", "`n"), [System.Text.UTF8Encoding]::new($false))

        # 打包 tar.gz（Windows 10/11 自带 bsdtar）
        $tarPath = Join-Path $outDir "ladder-$goVer-darwin-$arch.tar.gz"
        if (Test-Path $tarPath) { Remove-Item $tarPath -Force }
        & tar -czf $tarPath -C $stage ladder.app
        if ($LASTEXITCODE -ne 0) { throw "打包 $tarPath 失败" }
    }
} finally {
    Pop-Location
}

Write-Host "==> 构建完成，产物目录：$outDir"
Get-ChildItem $outDir -File | Format-Table Name, Length, LastWriteTime -AutoSize
