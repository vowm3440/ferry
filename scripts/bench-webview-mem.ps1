<#
.SYNOPSIS
    Read-only WebView2 benchmark on a dedicated Windows test session.
.EXAMPLE
    .\scripts\bench-webview-mem.ps1 -TargetPid 1234 -CdpPort 9222
.EXAMPLE
    .\scripts\bench-webview-mem.ps1 -Scenario All -ExpectedExe C:\bench\Ferry-devtools.exe -CdpPort 9222
    Start the observer first, then launch that devtools build with FERRY_DEVTOOLS_PORT
    set to 9222, an isolated config and running test traffic. Follow the prompts.
    A local test traffic source must hold exactly 200 active connections on the
    Connections page. Each scenario can also be run individually with -Scenario.
#>
[CmdletBinding()]
param(
    [string]$Label = 'Snapshot',
    [Alias('Pid')][ValidateRange(0,2147483647)][int]$TargetPid = 0,
    [string]$ExpectedExe = '',
    [ValidateRange(0,65535)][int]$CdpPort = 0,
    [ValidateSet('Snapshot','All','Cold','Unfocused','Connections','Minimized','Tray')][string]$Scenario = 'Snapshot',
    [ValidateRange(1,3600)][int]$SetupTimeoutSec = 180
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'webview-sample.ps1')

if ($Scenario -ne 'Snapshot' -and !$CdpPort) { throw 'Timed scenarios need -CdpPort on the dedicated Ferry-devtools.exe to verify actual page state.' }
if ($Scenario -in 'Cold','All' -and !$TargetPid -and !$ExpectedExe) {throw 'Supply -ExpectedExe for a fresh launch, or -TargetPid for a just-launched GUI.'}
$clock = [Diagnostics.Stopwatch]::StartNew()
do {
    $rows = @(Get-BenchProcesses)
    $candidate = @($rows | Where-Object {
        $_.Name -in 'Ferry.exe','Ferry-devtools.exe' -and (!$TargetPid -or $_.ProcessId -eq $TargetPid) -and
        (!$ExpectedExe -or $_.ExecutablePath -ieq $ExpectedExe)
    })
    if ($candidate.Count -or $Scenario -notin 'Cold','All') { break }
    Start-Sleep -Milliseconds 200
} while ($clock.Elapsed.TotalSeconds -lt $SetupTimeoutSec)
$target = Select-BenchTarget $rows $TargetPid $ExpectedExe
$owner = Invoke-CimMethod -InputObject $target -MethodName GetOwnerSid
if ($owner.ReturnValue -ne 0) {throw 'Cannot verify GUI owner.'}
Assert-BenchOwner ([Security.Principal.WindowsIdentity]::GetCurrent().User.Value) $owner.Sid
if ($Scenario -eq 'Snapshot') {
    Write-BenchSnapshot $target $Label $CdpPort
    return
}
if ($target.Name -ine 'Ferry-devtools.exe') { throw 'Timed scenarios require the dedicated devtools build.' }
. (Join-Path $PSScriptRoot 'webview-scenarios.ps1')
$names = if ($Scenario -eq 'All') {@('Cold','Unfocused','Connections','Minimized','Tray')} else {@($Scenario)}
foreach ($name in $names) { Invoke-BenchScenario $target $CdpPort $name $SetupTimeoutSec }
