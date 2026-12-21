$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\tun-exit-clean.ps1')

function New-TunFixture {
    [pscustomobject]@{
        SchemaVersion = 1
        Adapters = @()
        Addresses = @()
        Routes = @()
        Dns = @()
    }
}

function Assert-TunFixtureFails($Baseline, $After, [string]$Label) {
    $result = Compare-TunExitClean $Baseline $After
    if ($result.Status -ne 'FAIL') { throw "Expected TUN exit-clean failure for $Label." }
}

$baseline = New-TunFixture
$after = New-TunFixture
$result = Compare-TunExitClean $baseline $after
if ($result.Status -ne 'PASS' -or $result.Findings.Count -ne 0) { throw 'Clean TUN exit did not pass.' }

$after = New-TunFixture
$after.Adapters = @([pscustomobject]@{Name='FerryTun'; InterfaceGuid='aaaaaaaa-1111-4111-8111-222222222222'; InterfaceIndex=17; Status='Up'; InterfaceDescription='Wintun Tunnel'})
Assert-TunFixtureFails $baseline $after 'up FerryTun adapter'

foreach ($prefix in @('0.0.0.0/1','128.0.0.0/1','::/1','8000::/1','172.19.0.0/30','fdfe:dcba:9876::/126')) {
    $after = New-TunFixture
    $family = if ($prefix.Contains(':')) { 'IPv6' } else { 'IPv4' }
    $nextHop = if ($family -eq 'IPv6') { '::' } else { '0.0.0.0' }
    $after.Routes = @([pscustomobject]@{InterfaceIndex=17; InterfaceAlias='FerryTun'; AddressFamily=$family; DestinationPrefix=$prefix; NextHop=$nextHop; RouteMetric=5; PolicyStore='ActiveStore'})
    Assert-TunFixtureFails $baseline $after ("route " + $prefix)
}

$after = New-TunFixture
$after.Dns = @([pscustomobject]@{InterfaceIndex=17; InterfaceAlias='FerryTun'; AddressFamily='IPv4'; ServerAddress='192.0.2.53'})
Assert-TunFixtureFails $baseline $after 'DNS server'

$persistent = New-TunFixture
$persistent.Adapters = @([pscustomobject]@{Name='FerryTun'; InterfaceGuid='aaaaaaaa-1111-4111-8111-222222222222'; InterfaceIndex=17; Status='Down'; InterfaceDescription='Wintun Userspace Tunnel'})
$persistentAfter = New-TunFixture
$persistentAfter.Adapters = @([pscustomobject]@{Name='FerryTun'; InterfaceGuid='aaaaaaaa-1111-4111-8111-222222222222'; InterfaceIndex=17; Status='Down'; InterfaceDescription='Wintun Userspace Tunnel'})
$result = Compare-TunExitClean $persistent $persistentAfter
if ($result.Status -ne 'PASS') { throw 'Persistent installed Wintun device was incorrectly classified as runtime residue.' }
$existingUp = New-TunFixture
$existingUp.Adapters = @([pscustomobject]@{Name='FerryTun'; InterfaceGuid='bbbbbbbb-1111-4111-8111-222222222222'; InterfaceIndex=19; Status='Up'; InterfaceDescription='Existing FerryTun'})
$releasedUp = New-TunFixture
$result = Compare-TunExitClean $existingUp $releasedUp
if ($result.Status -ne 'PASS') { throw 'A FerryTun adapter released after the test run was misreported as residual.' }
$result = Compare-TunExitClean $existingUp $existingUp
if ($result.Status -ne 'FAIL') { throw 'A FerryTun adapter still Up after the test run was not reported as residual.' }

$rejected = $false
try { Assert-TunExitCleanExecutionAllowed $false '' $true $false $false $false } catch { $rejected = $true }
if (-not $rejected) { throw 'Unconfirmed non-isolated host was allowed to start or stop TUN.' }
$rejected = $false
try { Assert-TunExitCleanExecutionAllowed $true '1' $true $true $false $false } catch { $rejected = $true }
if (-not $rejected) { throw 'External FerryCore service was allowed to enter destructive TUN mode.' }
$rejected = $false
try { Assert-TunExitCleanExecutionAllowed $true '1' $true $false $true $false } catch { $rejected = $true }
if (-not $rejected) { throw 'External Up FerryTun adapter was allowed to enter destructive TUN mode.' }
Assert-TunExitCleanExecutionAllowed $true '1' $true $true $true $true
$savedIsolation = $env:FERRY_ISOLATED_VM
Remove-Item Env:FERRY_ISOLATED_VM -ErrorAction SilentlyContinue
$rejected = $false
try {
    & (Join-Path $PSScriptRoot '..\tun-exit-clean.ps1') -CheckTunExitClean
} catch { $rejected = $_.Exception.Message -match 'rollback-capable isolated VM' }
finally {
    if ($null -eq $savedIsolation) { Remove-Item Env:FERRY_ISOLATED_VM -ErrorAction SilentlyContinue }
    else { [Environment]::SetEnvironmentVariable('FERRY_ISOLATED_VM', $savedIsolation) }
}
if (-not $rejected) { throw 'Non-isolated live TUN verification was not rejected before host inspection.' }

$baselineFile = [IO.Path]::GetTempFileName()
$afterFile = [IO.Path]::GetTempFileName()
try {
    $cleanAfter = New-TunFixture
    [IO.File]::WriteAllText($baselineFile, (ConvertTo-Json -InputObject $baseline -Depth 10))
    [IO.File]::WriteAllText($afterFile, (ConvertTo-Json -InputObject $cleanAfter -Depth 10))
    $offlineResult = & (Join-Path $PSScriptRoot '..\tun-exit-clean.ps1') -CheckTunExitClean -BaselineJson $baselineFile -AfterJson $afterFile
    if ($offlineResult.Status -ne 'PASS') { throw 'Offline baseline/after snapshot comparison failed.' }
} finally {
    Remove-Item -LiteralPath $baselineFile,$afterFile -Force -ErrorAction SilentlyContinue
}

Write-Output 'TUN exit-clean fixtures passed; no host networking state was queried or changed.'
