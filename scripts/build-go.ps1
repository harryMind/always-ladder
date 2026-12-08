# Windows Wails v2 + Go 桌面端构建脚本（CGO_ENABLED=0 零 CGO）
# 用法：powershell -ExecutionPolicy Bypass -File scripts\build-go.ps1
param(
    [switch]$SkipTests,
    [switch]$SkipInstaller
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$goDir = Join-Path $root 'go'
$winStage = Join-Path $root 'dist\ladder-windows'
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
Write-Host "==> 构建 ladder Wails + Go 桌面端 v$goVer"

Push-Location $goDir
try {
    if (-not $SkipTests) {
        Write-Host "==> 运行单元测试..."
        & go test -count=1 ./...
        if ($LASTEXITCODE -ne 0) { throw "go test 失败" }
    }

    New-Item -ItemType Directory -Force -Path $outDir, $winStage, (Join-Path $winStage 'ui'), (Join-Path $winStage 'bin\geodata') | Out-Null
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'

    Write-Host "==> 编译 Wails Windows GUI (windows/amd64, CGO_ENABLED=0)..."
    $stageExe = Join-Path $winStage 'ladder.exe'
    & go build -tags desktop,production -trimpath -ldflags "-H windowsgui -s -w" -o $stageExe ./cmd/ladder
    if ($LASTEXITCODE -ne 0) { throw "windows/amd64 编译失败" }

    Copy-Item $stageExe (Join-Path $outDir "ladder-$goVer-windows-amd64.exe") -Force
    if (Test-Path (Join-Path $winStage 'ui')) { Remove-Item (Join-Path $winStage 'ui') -Recurse -Force }
    New-Item -ItemType Directory -Force -Path (Join-Path $winStage 'ui') | Out-Null
    Copy-Item (Join-Path $root 'ui\*') (Join-Path $winStage 'ui') -Recurse -Force
    if (Test-Path (Join-Path $root 'bin\mihomo.exe')) {
        Copy-Item (Join-Path $root 'bin\mihomo.exe') (Join-Path $winStage 'bin\mihomo.exe') -Force
    }
    if (Test-Path (Join-Path $root 'bin\geodata')) {
        Copy-Item (Join-Path $root 'bin\geodata\*') (Join-Path $winStage 'bin\geodata') -Recurse -Force
    }

    if (-not $SkipInstaller) {
        $iscc = Get-Command iscc -ErrorAction SilentlyContinue
        if (-not $iscc) {
            foreach ($cand in @(
                "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe",
                "${env:ProgramFiles}\Inno Setup 6\ISCC.exe",
                "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe"
            )) {
                if (Test-Path $cand) { $iscc = $cand; break }
            }
        }
        if ($iscc) {
            Write-Host "==> 打包 Windows 安装包 (Inno Setup)..."
            & $iscc $issPath
            if ($LASTEXITCODE -ne 0) { throw "Inno Setup 打包失败" }
        } else {
            Write-Host "==> 未检测到 Inno Setup (ISCC.exe)，跳过安装包生成"
        }
    }
} finally {
    Pop-Location
}

Write-Host "==> 构建完成："
Get-ChildItem $winStage -File | Format-Table Name, Length, LastWriteTime -AutoSize
