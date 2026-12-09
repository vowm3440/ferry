$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\webview-sample.ps1')
$start = [datetime]'2026-01-01T00:00:00Z'
function Row($Number,$Parent,$Name,$Seconds) {
    [pscustomobject]@{ProcessId=$Number; ParentProcessId=$Parent; Name=$Name; ExecutablePath="C:\fixture\$Name"; CreationDate=$start.AddSeconds($Seconds); CommandLine=''}
}
$target = Row 10 0 'Ferry-devtools.exe' 5
$browser = Row 11 10 'msedgewebview2.exe' 6
$renderer = Row 12 11 'msedgewebview2.exe' 7
$foreignRuntime = Row 20 11 'msedgewebview2.exe' 7
$foreignRuntime.ExecutablePath = 'C:\another-runtime\msedgewebview2.exe'
$rows = @($target, $browser, $renderer, (Row 13 10 'msedgewebview2.exe' 1), (Row 14 0 'other.exe' 0),
          (Row 15 14 'msedgewebview2.exe' 7), (Row 16 10 'host.exe' 6), (Row 17 16 'msedgewebview2.exe' 7), $foreignRuntime)
$id = Select-BenchTarget $rows 10 'C:\fixture\Ferry-devtools.exe'
$tree = @(Get-OwnedWebViews $rows $id)
if (($tree.ProcessId -join ',') -ne '11,12') { throw 'PID reuse or unrelated tree included.' }
function Reject([scriptblock]$Action) { try { & $Action | Out-Null } catch { return }; throw 'Accepted a mismatched benchmark identity.' }
Reject { Select-BenchTarget $rows 14 '' }
Reject { Select-BenchTarget $rows 10 'C:\other\Ferry-devtools.exe' }
Reject { Select-BenchTarget @($target,(Row 17 0 'Ferry.exe' 3)) 0 '' }
$elevatedGui = Row 44 0 'Ferry.exe' 5
$elevatedGui.ExecutablePath = $null
try {
    Select-BenchTarget @($elevatedGui) 44 '' | Out-Null
    throw 'Accepted elevated GUI with unreadable ExecutablePath.'
} catch {
    if ($_.Exception.Message -notlike '*Administrator*') { throw ('Missing elevation hint: ' + $_.Exception.Message) }
}
try {
    Select-BenchTarget @() 0 '' | Out-Null
    throw 'Accepted empty process list.'
} catch {
    if ($_.Exception.Message -notlike '*No running Ferry*') { throw ('Missing not-running hint: ' + $_.Exception.Message) }
}
Reject { Assert-BenchIdentity $id (Row 10 0 'Ferry-devtools.exe' 10) }
Reject { Assert-BenchOwner 'S-1-5-21-100' 'S-1-5-21-101' }
Assert-BenchOwner 'S-1-5-21-100' 'S-1-5-21-100'
$perf = @([pscustomobject]@{IDProcess=11; WorkingSetPrivate=0; WorkingSet=2097152; PrivateBytes=0},
          [pscustomobject]@{IDProcess=12; WorkingSetPrivate=$null; WorkingSet=1048576; PrivateBytes=0})
$mem = Get-BenchMemory $tree $tree $perf
if ($null -ne $mem.WorkingSetPrivate -or $mem.WorkingSet -ne 3145728 -or $null -eq $mem.PrivateBytes -or $mem.PrivateBytes -ne 0) { throw 'Missing counters confused with genuine zero or totals incomplete.' }
if ($mem.Rows[0].WorkingSetPrivate -ne 0 -or $null -ne $mem.Rows[1].WorkingSetPrivate) { throw 'Wrong per-process missing counters.' }
$replaced = Get-BenchMemory $tree @($browser,(Row 12 11 'msedgewebview2.exe' 22)) $perf
if ($null -ne $replaced.WorkingSet -or $replaced.Count -ne 2) { throw 'Counter from a recycled PID was attributed to target.' }
$listener = [pscustomobject]@{ LocalAddress='127.0.0.1'; OwningProcess=11 }
if (-not (Test-OwnedCdpListener @($listener) $tree)) { throw 'Owned CDP listener rejected.' }
foreach ($other in @([pscustomobject]@{ LocalAddress='0.0.0.0'; OwningProcess=11 },[pscustomobject]@{ LocalAddress='127.0.0.1'; OwningProcess=15 },
                      [pscustomobject]@{LocalAddress='127.0.0.1'; OwningProcess=17}, [pscustomobject]@{LocalAddress='127.0.0.1'; OwningProcess=20})) {
    if (Test-OwnedCdpListener @($other) $tree) { throw 'Accepted foreign or externally bound CDP endpoint.' }
}
# Exercise -Pid on the actual entry point. The fixture providers cannot contact the host.
function Get-CimInstance($ClassName,$Property) {
    if ($ClassName -eq 'Win32_Process') {return $rows}
    if ($ClassName -eq 'Win32_PerfFormattedData_PerfProc_Process') {return $perf}
    throw "Unexpected provider $ClassName"
}
function Invoke-CimMethod($InputObject,$MethodName) {
    if ($MethodName -ne 'GetOwnerSid') { throw 'Unexpected CIM method.' }
    [pscustomobject]@{ReturnValue=0;Sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value}
}
$output = & (Join-Path $PSScriptRoot '..\bench-webview-mem.ps1') -Pid 10 -Label 'fixture'
if (($output -join " ") -notmatch 'N/A' -or ($output -join " ") -notmatch 'incomplete') { throw 'Snapshot did not report missing counters.' }
# Scenario readings require the actual page, live traffic and window state.
. (Join-Path $PSScriptRoot '..\webview-scenarios.ps1')
$overview = [pscustomobject]@{ready=$true;page='overview';running=$true;connections=1;refreshing=$false}
$connections = [pscustomobject]@{ready=$true;page='connections';running=$true;connections=200;refreshing=$true}
if (-not (Test-BenchCondition Cold Focused $overview) -or (Test-BenchCondition Cold Unfocused $overview)) {throw 'Cold focus detection failed.'}
if (-not (Test-BenchCondition Unfocused Unfocused $overview) -or (Test-BenchCondition Unfocused Unfocused $connections)) {throw 'Idle focus or overview verification failed.'}
if (-not (Test-BenchCondition Connections Focused $connections)) {throw 'Valid live 200-connection page rejected.'}
$connections.connections = 199
if (Test-BenchCondition Connections Focused $connections) {throw '199 connections accepted as 200.'}
$connections.connections = 200
$connections.refreshing = $false
if (Test-BenchCondition Connections Focused $connections) {throw 'Paused connection view accepted.'}
if ((Test-BenchCondition Minimized Tray $null) -or (Test-BenchCondition Tray Minimized $null) -or (Test-BenchCondition Restored Focused $null)) {throw 'Hidden/minimized/unresponsive states conflated.'}
if (-not (Test-BenchCondition Restored Focused $overview)) {throw 'Restored page rejected.'}
& {
    # Verify the sampler and the reopen workflow using only these fixture providers.
    $observed = @{Window='Focused'; ChangeDuringSample=$true; Reopened=$false}
    function Get-BenchWindow($Target) { return $observed.Window }
    function Get-BenchPage($Target,$Port,$Tree) {
        if ($observed.ChangeDuringSample) { $observed.Window = 'Tray' }
        if ($observed.Reopened) { return $null }
        return $overview
    }
    function Wait-BenchCondition($Target,$Port,$Condition,$TimeoutSeconds) {
        if ($Condition -in 'Minimized','Tray') { $observed.Window = $Condition }
        if ($Condition -eq 'Visible') { $observed.Window = 'Focused'; $observed.Reopened = $true }
    }
    function Confirm-BenchHold($Target,$Port,$Condition,$Seconds) {}
    function Refuses-UnverifiedSample([scriptblock]$TakeSample) {
        try { & $TakeSample | Out-Null } catch {
            if ($_.Exception.Message -notlike '*verify Restored at sample time*') { throw }
            return $true
        }
        return $false
    }
    $missed = @()
    if (!(Refuses-UnverifiedSample { Write-BenchSnapshot $target 'changed while sampling' 9222 'Restored' })) {
        $missed += 'window changed during counter/page collection'
    }
    $observed.ChangeDuringSample = $false
    foreach ($name in 'Minimized','Tray') {
        $observed.Window = 'Focused'; $observed.Reopened = $false
        if (!(Refuses-UnverifiedSample { Invoke-BenchScenario $target 9222 $name 1 })) {
            $missed += "$name lost its page after the restore check"
        }
    }
    if ($missed) { throw ('Accepted unverified benchmark readings: ' + ($missed -join ', ')) }
    $observed.Window = 'Focused'; $observed.Reopened = $false
    $verified = Write-BenchSnapshot $target 'confirmed reopen' 9222 'Restored'
    if (($verified -join ' ') -notmatch 'confirmed reopen') { throw 'Valid restored sample did not produce a report.' }
}
$missingImage = Row 99 10 'msedgewebview2.exe' 6
$missingImage.ExecutablePath = $null
Reject { Get-OwnedWebViews @($target,$missingImage) $id }
& node --test (Join-Path $PSScriptRoot 'webview-cdp.test.mjs')
if ($LASTEXITCODE -ne 0) {throw 'CDP fixture tests failed.'}
Write-Output 'WebView benchmark fixtures passed.'
