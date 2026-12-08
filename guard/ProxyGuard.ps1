<#
  ProxyGuard.ps1 —— 代理 / agy 守护
  单次执行一次巡检（由计划任务每分钟调用）。也可手动运行看结果。

  它做四件事：
    1. 确保代理内核在跑、10090 在监听（挂了就拉客户端）
    2. 确保 Windows 系统代理指向 10090、字节系域名走直连白名单
    3. 探测"真能连 Google"（不是只看端口），失败就换节点；
       出口 IP 是机房段/黑名单/不受支持国家，也换节点
    4. 检查 agy 进程是否活着、步骤是否停滞，异常写日志（可选自动拉起）
#>
[CmdletBinding()]
param(
  [switch]$Status,        # 只打印当前状态，不做任何变更
  [switch]$ForceRotate    # 强制换一个节点
)

$ErrorActionPreference = 'Continue'
$root       = $PSScriptRoot
$cfgPath    = Join-Path $root 'config.json'
$statusPath = Join-Path $root 'status.json'
$logDir     = Join-Path $root 'logs'
if (-not (Test-Path $logDir)) { New-Item -ItemType Directory -Path $logDir -Force | Out-Null }

$cfg        = Get-Content $cfgPath -Raw -Encoding UTF8 | ConvertFrom-Json
$proxyPort  = [int]$cfg.proxyPort
$ctlPort    = [int]$cfg.controllerPort
$logFile    = Join-Path $logDir ("guard-{0}.log" -f (Get-Date -Format 'yyyyMMdd'))

$script:actions = New-Object System.Collections.ArrayList

function Write-Log {
  param([string]$Msg, [string]$Level = 'INFO')
  $line = "[{0}] [{1,-5}] {2}" -f (Get-Date -Format 'MM-dd HH:mm:ss'), $Level, $Msg
  Add-Content -Path $logFile -Value $line -Encoding UTF8
  if (-not $Status) { Write-Host $line }
}

function Add-Action([string]$a) { [void]$script:actions.Add($a) }

# ---------- 基础探测 ----------

function Test-Listening([int]$port) {
  $c = Get-NetTCPConnection -State Listen -LocalPort $port -ErrorAction SilentlyContinue
  return [bool]($c | Select-Object -First 1)
}

function Get-CoreProcess {
  Get-Process -Name $cfg.coreProcessName -ErrorAction SilentlyContinue | Select-Object -First 1
}

function Get-CoreSecret {
  $p = Get-CoreProcess
  if (-not $p) { return $null }
  $cl = (Get-CimInstance Win32_Process -Filter "ProcessId=$($p.Id)" -ErrorAction SilentlyContinue).CommandLine
  if ($cl -and $cl -match '-secret\s+(\S+)') { return $Matches[1] }
  return $null
}

function Invoke-Probe {
  param([string]$Url, [int[]]$Accept, [int]$Timeout = 8, [string]$Method = 'GET', [string]$Body = $null)
  $proxy = "http://127.0.0.1:$proxyPort"
  $cargs = @('-x', $proxy, '-sS', '-o', 'NUL', '-w', '%{http_code}', '--max-time', "$Timeout")
  if ($Method -eq 'POST') {
    $cargs += @('-X', 'POST', '-H', 'Content-Type: application/json', '-d', $Body)
  }
  $code = & curl.exe @cargs $Url 2>$null
  $n = 0
  if ($code) { [void][int]::TryParse(("$code").Trim(), [ref]$n) }
  return [pscustomobject]@{ Code = $n; Ok = ($Accept -contains $n) }
}

function Get-ExitInfo {
  $proxy = "http://127.0.0.1:$proxyPort"
  $json = & curl.exe -x $proxy -sS --max-time 10 'http://ip-api.com/json/?fields=status,country,city,isp,proxy,hosting,query' 2>$null
  if (-not $json) { return $null }
  try { return ($json | ConvertFrom-Json) } catch { return $null }
}

function Get-SelectorState([string]$secret) {
  if (-not $secret) { return $null }
  try {
    $r = Invoke-WebRequest "http://127.0.0.1:$ctlPort/proxies" -Headers @{ Authorization = "Bearer $secret" } -UseBasicParsing -TimeoutSec 6
    $txt = [Text.Encoding]::UTF8.GetString($r.RawContentStream.ToArray())
    return ($txt | ConvertFrom-Json)
  } catch { return $null }
}

function Set-Node([string]$secret, [string]$name) {
  $body = @{ name = $name } | ConvertTo-Json -Compress
  $uri  = "http://127.0.0.1:$ctlPort/proxies/{0}" -f [uri]::EscapeDataString($cfg.selectorGroup)
  Invoke-RestMethod -Uri $uri -Method Put -Headers @{ Authorization = "Bearer $secret" } `
    -ContentType 'application/json' -Body ([Text.Encoding]::UTF8.GetBytes($body)) -TimeoutSec 8 | Out-Null
}

# ---------- 恢复动作 ----------

function Start-Core {
  if (-not (Test-Path $cfg.clientExe)) { Write-Log "找不到客户端: $($cfg.clientExe)" 'ERROR'; return $false }
  Write-Log "启动客户端: $($cfg.clientExe)"
  Start-Process -FilePath $cfg.clientExe -WorkingDirectory (Split-Path $cfg.clientExe) | Out-Null
  for ($i = 0; $i -lt 20; $i++) {
    Start-Sleep -Seconds 1
    if ((Get-CoreProcess) -and (Test-Listening $proxyPort)) { return $true }
  }
  return $false
}

function Ensure-SystemProxy {
  $k = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
  $cur = Get-ItemProperty $k
  $need = $false
  if ($cur.ProxyEnable -ne 1) { $need = $true }
  if ($cur.ProxyServer -ne "127.0.0.1:$proxyPort") { $need = $true }
  $ov = "$($cur.ProxyOverride)"
  foreach ($d in $cfg.bypassDomains) { if (-not $ov.Contains($d)) { $need = $true } }
  if (-not $need) { return $false }

  Set-ItemProperty $k -Name ProxyEnable -Value 1 -Type DWord
  Set-ItemProperty $k -Name ProxyServer -Value "127.0.0.1:$proxyPort" -Type String
  $add = @()
  foreach ($d in $cfg.bypassDomains) { if (-not $ov.Contains($d)) { $add += $d } }
  if ($add.Count -gt 0) {
    $newOv = if ([string]::IsNullOrWhiteSpace($ov)) { ($add -join ';') } else { "$ov;$($add -join ';')" }
    Set-ItemProperty $k -Name ProxyOverride -Value $newOv -Type String
  }
  $sig = '[DllImport("wininet.dll", SetLastError=true)] public static extern bool InternetSetOption(IntPtr h,int o,IntPtr b,int l);'
  if (-not ('ProxyGuard.WinInetRefresh' -as [type])) {
    Add-Type -MemberDefinition $sig -Name WinInetRefresh -Namespace ProxyGuard -ErrorAction SilentlyContinue
  }
  [void][ProxyGuard.WinInetRefresh]::InternetSetOption([IntPtr]::Zero, 39, [IntPtr]::Zero, 0)
  [void][ProxyGuard.WinInetRefresh]::InternetSetOption([IntPtr]::Zero, 37, [IntPtr]::Zero, 0)
  Write-Log "系统代理已复位 → 127.0.0.1:$proxyPort（补白名单 $($add.Count) 项）" 'FIX'
  Add-Action 'system-proxy-restored'
  return $true
}

# 选出当前节点之外的候选项（按配置里的顺序，用子串匹配真实节点名）
function Get-CandidateNodes([string]$secret, [string]$current) {
  $state = Get-SelectorState $secret
  if (-not $state) { return @() }
  $grp = $state.proxies.($cfg.selectorGroup)
  if (-not $grp) { return @() }
  $all = @($grp.all)
  $out = @()
  foreach ($want in $cfg.nodeCandidates) {
    $hit = $all | Where-Object { $_ -like "*$want*" -and $_ -ne $current } | Select-Object -First 1
    if ($hit) { $out += $hit }
  }
  return $out
}

# ---------- 主流程 ----------

$state = [ordered]@{
  time        = (Get-Date).ToString('yyyy-MM-dd HH:mm:ss')
  healthy     = $false
  core        = $false
  listen      = $false
  systemProxy = $false
  probeCode   = 0
  probeOk     = $false
  cnOk        = $false
  node        = $null
  exitIp      = $null
  exitCountry = $null
  exitHosting = $null
  agy         = $false
  agyStepAge  = $null
  actions     = @()
  message     = ''
}

$core = Get-CoreProcess
$state.core = [bool]$core
$state.listen = Test-Listening $proxyPort
if (-not $core) { Write-Log "代理内核未运行" 'WARN' } 

if ($Status) {
  $secret = Get-CoreSecret
  $st = Get-SelectorState $secret
  if ($st) { $state.node = $st.proxies.($cfg.selectorGroup).now }
  $ei = Get-ExitInfo
  if ($ei) { $state.exitIp = $ei.query; $state.exitCountry = $ei.country; $state.exitHosting = $ei.hosting }
  $p = Invoke-Probe -Url $cfg.probeUrl -Accept $cfg.acceptStatus -Timeout $cfg.probeTimeoutSec -Method $cfg.probeMethod -Body $cfg.probeBody
  $state.probeCode = $p.Code; $state.probeOk = $p.Ok
  $cn0 = Invoke-Probe -Url $cfg.cnProbeUrl -Accept $cfg.cnAcceptStatus -Timeout 6
  $state.cnOk = $cn0.Ok
  $sp0 = Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
  $state.systemProxy = ($sp0.ProxyEnable -eq 1 -and $sp0.ProxyServer -eq "127.0.0.1:$proxyPort")
  $state.healthy = ($state.core -and $state.listen -and $state.systemProxy -and $state.probeOk)
  $state.agy = [bool](Get-Process -Name $cfg.agyProcessName -ErrorAction SilentlyContinue)
  $state | ConvertTo-Json -Depth 5 | Write-Host
  return
}

# 1) 内核
if (-not $state.core -or -not $state.listen) {
  Write-Log "内核或端口异常（core=$($state.core) listen=$($state.listen)），尝试拉起客户端" 'WARN'
  if (Start-Core) {
    Write-Log "客户端已拉起，10090 恢复监听" 'FIX'
    Add-Action 'core-started'
    $state.core = $true; $state.listen = $true
  } else {
    Write-Log "拉起失败，本次跳过" 'ERROR'
  }
}

# 2) 系统代理
if ($state.listen) {
  [void](Ensure-SystemProxy)
  $sp = Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Internet Settings'
  $state.systemProxy = ($sp.ProxyEnable -eq 1 -and $sp.ProxyServer -eq "127.0.0.1:$proxyPort")
}

$secret = Get-CoreSecret
if ($secret) {
  $stInit = Get-SelectorState $secret
  if ($stInit) { $state.node = $stInit.proxies.($cfg.selectorGroup).now }
}

if ($ForceRotate -and $secret -and $state.listen) {
  $cands0 = Get-CandidateNodes $secret $state.node
  if ($cands0.Count -gt 0) {
    try {
      Set-Node $secret $cands0[0]
      Start-Sleep -Milliseconds 1500
      Write-Log "手动换节点: $($state.node) → $($cands0[0])" 'FIX'
      Add-Action "manual-rotate:$($cands0[0])"
      $state.node = $cands0[0]
    } catch { Write-Log "手动换节点失败: $($_.Exception.Message)" 'ERROR' }
  }
}

if ($state.listen) {
  # 3) 真实连通性（不是只看端口）
  $p = Invoke-Probe -Url $cfg.probeUrl -Accept $cfg.acceptStatus -Timeout $cfg.probeTimeoutSec -Method $cfg.probeMethod -Body $cfg.probeBody
  $state.probeCode = $p.Code; $state.probeOk = $p.Ok

  $cn = Invoke-Probe -Url $cfg.cnProbeUrl -Accept $cfg.cnAcceptStatus -Timeout 6
  $state.cnOk = $cn.Ok

  if (-not $p.Ok) {
    Write-Log "代理探测失败（HTTP $($p.Code)），准备换节点" 'WARN'
    $st0 = Get-SelectorState $secret
    if ($st0) { $state.node = $st0.proxies.($cfg.selectorGroup).now }
    $cands = Get-CandidateNodes $secret $state.node
    $rot = 0
    foreach ($n in $cands) {
      if ($rot -ge [int]$cfg.maxRotationsPerRun) { break }
      $rot++
      try {
        Set-Node $secret $n
        Start-Sleep -Milliseconds 1500
        $p2 = Invoke-Probe -Url $cfg.probeUrl -Accept $cfg.acceptStatus -Timeout $cfg.probeTimeoutSec -Method $cfg.probeMethod -Body $cfg.probeBody
        if ($p2.Ok) {
          Write-Log "换节点成功: $($state.node) → $n（HTTP $($p2.Code)）" 'FIX'
          Add-Action "node-switched:$n"
          $state.node = $n; $state.probeCode = $p2.Code; $state.probeOk = $true
          break
        }
        Write-Log "换到 $n 仍不通（HTTP $($p2.Code)）" 'WARN'
      } catch {
        Write-Log "切换 $n 失败: $($_.Exception.Message)" 'WARN'
      }
    }
    if (-not $state.probeOk) {
      Write-Log "所有候选节点都不通，代理处于不可用状态" 'ERROR'
      if ([bool]$cfg.restartCoreOnFailure) {
        Write-Log "按配置重启内核（只重启 mihomo 子进程，客户端会自动拉起）" 'FIX'
        $cp = Get-CoreProcess
        if ($cp) { Stop-Process -Id $cp.Id -Force -ErrorAction SilentlyContinue }
        Start-Sleep -Seconds 3
        if (-not (Get-CoreProcess) -or -not (Test-Listening $proxyPort)) { [void](Start-Core) }
        else { Start-Sleep -Seconds 3 }
        $p3 = Invoke-Probe -Url $cfg.probeUrl -Accept $cfg.acceptStatus -Timeout $cfg.probeTimeoutSec -Method $cfg.probeMethod -Body $cfg.probeBody
        $state.probeCode = $p3.Code
        $state.probeOk = $p3.Ok
        Add-Action 'core-restarted'
        if ($p3.Ok) { Write-Log "内核重启后恢复（HTTP $($p3.Code)）" 'FIX' } else { Write-Log "内核重启后仍不通（HTTP $($p3.Code)）" 'ERROR' }
      }
    }
  }

  # 4) 出口 IP 信誉（按间隔检查，避免频繁调用）
  $doGeo = $true
  if (Test-Path $statusPath) {
    try {
      $old = Get-Content $statusPath -Raw -Encoding UTF8 | ConvertFrom-Json
      if ($old.time) {
        $age = ((Get-Date) - [datetime]$old.time).TotalMinutes
        if ($age -lt [int]$cfg.geoCheckMinutes) { $doGeo = $false; $state.exitIp = $old.exitIp; $state.exitCountry = $old.exitCountry; $state.exitHosting = $old.exitHosting; $state.node = $old.node }
      }
    } catch { }
  }

  if ($doGeo -and $state.probeOk) {
    $ei = Get-ExitInfo
    if ($ei) {
      $state.exitIp = $ei.query; $state.exitCountry = $ei.country; $state.exitHosting = $ei.hosting
      $bad = $false; $why = ''
      if ($cfg.blockedExitIps -contains $ei.query) { $bad = $true; $why = "黑名单 IP $($ei.query)" }
      elseif ([bool]$cfg.blockedIfHosting -and [bool]$ei.hosting) { $bad = $true; $why = "机房 IP（hosting=true）" }
      elseif ($cfg.allowedCountries -notcontains $ei.country) { $bad = $true; $why = "国家不受支持（$($ei.country)）" }

      if ($bad -and [bool]$cfg.rotateOnGeoFail) {
        Write-Log "出口不合格：$why，准备换节点" 'WARN'
        $st = Get-SelectorState $secret
        $cur = $st.proxies.($cfg.selectorGroup).now
        $cands = Get-CandidateNodes $secret $cur
        $rot = 0
        foreach ($n in $cands) {
          if ($rot -ge [int]$cfg.maxRotationsPerRun) { break }
          $rot++
          try {
            Set-Node $secret $n
            Start-Sleep -Milliseconds 1500
            $ei2 = Get-ExitInfo
            if ($ei2) {
              $bad2 = ($cfg.blockedExitIps -contains $ei2.query) -or ([bool]$cfg.blockedIfHosting -and [bool]$ei2.hosting) -or ($cfg.allowedCountries -notcontains $ei2.country)
              if (-not $bad2) {
                Write-Log "已换到合格出口: $n → $($ei2.query) / $($ei2.country) / hosting=$($ei2.hosting)" 'FIX'
                Add-Action "geo-node-switched:$n"
                $state.node = $n; $state.exitIp = $ei2.query; $state.exitCountry = $ei2.country; $state.exitHosting = $ei2.hosting
                break
              }
              Write-Log "候选 $n 出口也不合格（$($ei2.query) / $($ei2.country) / hosting=$($ei2.hosting)）" 'WARN'
            }
          } catch { Write-Log "切换 $n 失败: $($_.Exception.Message)" 'WARN' }
        }
      }
    }
  } elseif (-not $state.node -and $secret) {
    $st = Get-SelectorState $secret
    if ($st) { $state.node = $st.proxies.($cfg.selectorGroup).now }
  }
}

# 5) agy 守护
$agy = Get-Process -Name $cfg.agyProcessName -ErrorAction SilentlyContinue
$state.agy = [bool]$agy
if (-not $agy) {
  Write-Log "agy 进程不存在" 'ERROR'
  Add-Action 'agy-missing'
  if ([bool]$cfg.agyAutoRestart) {
    Write-Log "按配置自动拉起 agy" 'FIX'
    Start-Process -FilePath 'powershell.exe' -ArgumentList @('-NoProfile', '-Command', "Start-Process cmd -ArgumentList '/k $($cfg.agyCommandLine)'") | Out-Null
    Add-Action 'agy-restarted'
  }
} elseif ($cfg.agyStepDir -and (Test-Path $cfg.agyStepDir)) {
  $newest = Get-ChildItem $cfg.agyStepDir -Recurse -File -ErrorAction SilentlyContinue | Sort-Object LastWriteTime -Descending | Select-Object -First 1
  if ($newest) {
    $age = [int]((Get-Date) - $newest.LastWriteTime).TotalMinutes
    $state.agyStepAge = $age
    if ($age -gt [int]$cfg.agyStaleWarnMinutes) {
      Write-Log "agy 已 $age 分钟没有新步骤，可能卡住（定时器通常 30~50 分钟一跳）" 'WARN'
      Add-Action 'agy-stalled'
    }
  }
}

# 6) 收敛状态 + 落盘
$state.healthy = ($state.core -and $state.listen -and $state.systemProxy -and $state.probeOk)
if ($state.healthy) {
  $state.message = "OK  node=$($state.node) exit=$($state.exitIp)/$($state.exitCountry) probe=$($state.probeCode) cn=$($state.cnOk)"
  Write-Log $state.message
} else {
  $state.message = "DEGRADED core=$($state.core) listen=$($state.listen) sysproxy=$($state.systemProxy) probe=$($state.probeCode) cn=$($state.cnOk)"
  Write-Log $state.message 'WARN'
}
$state.actions = @($script:actions)
$state | ConvertTo-Json -Depth 5 | Set-Content -Path $statusPath -Encoding UTF8

# 7) 日志清理
Get-ChildItem $logDir -Filter 'guard-*.log' -ErrorAction SilentlyContinue |
  Where-Object { $_.LastWriteTime -lt (Get-Date).AddDays(-1 * [int]$cfg.logRetentionDays) } |
  Remove-Item -Force -ErrorAction SilentlyContinue
