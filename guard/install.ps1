<#
  install.ps1 —— 注册/卸载 ProxyGuard 计划任务
  用法：
    powershell -ExecutionPolicy Bypass -File install.ps1
    powershell -ExecutionPolicy Bypass -File install.ps1 -Uninstall
#>
[CmdletBinding()]
param(
  [switch]$Uninstall,
  [int]$IntervalMinutes = 1
)

$ErrorActionPreference = 'Stop'
$root    = $PSScriptRoot
$script  = Join-Path $root 'ProxyGuard.ps1'
$taskName = 'DoubaoProxyGuard'

if ($Uninstall) {
  $t = Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
  if ($t) { Unregister-ScheduledTask -TaskName $taskName -Confirm:$false; "已卸载计划任务: $taskName" }
  else { "计划任务不存在: $taskName" }
  return
}

if (-not (Test-Path $script)) { throw "找不到 $script" }

$user = "$env:USERDOMAIN\$env:USERNAME"
$arg  = '-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File "{0}"' -f $script

# 用 XML 注册：TimeTrigger(从现在起) + 无 Duration 的 Repetition = 永久每 N 分钟重复
# 注意：LogonTrigger 的 Repetition 是从"登录那一刻"开始计时，任务若在登录后注册就不会重复，
#       所以这里必须用 TimeTrigger + StartWhenAvailable 补跑。
$start = (Get-Date).AddMinutes(1).ToString('yyyy-MM-ddTHH:mm:ss')
$xml = @"
<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>代理健康守护：保证 10090 可用、系统代理指向正确、节点自动切换、agy 存活</Description>
  </RegistrationInfo>
  <Triggers>
    <TimeTrigger>
      <StartBoundary>$start</StartBoundary>
      <Enabled>true</Enabled>
      <Repetition>
        <Interval>PT${IntervalMinutes}M</Interval>
        <StopAtDurationEnd>false</StopAtDurationEnd>
      </Repetition>
    </TimeTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>$user</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <ExecutionTimeLimit>PT5M</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>wscript.exe</Command>
      <Arguments>//B "$root\run-hidden.vbs"</Arguments>
      <WorkingDirectory>$root</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
"@

Register-ScheduledTask -TaskName $taskName -Xml $xml -Force | Out-Null

$t = Get-ScheduledTask -TaskName $taskName
"已注册: $taskName"
"状态:   $($t.State)"
"触发:   每 ${IntervalMinutes} 分钟（TimeTrigger 无限重复）"
"脚本:   $script"
"日志:   $(Join-Path $root 'logs')"
"状态:   $(Join-Path $root 'status.json')"
