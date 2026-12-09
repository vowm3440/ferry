$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\tun-idle.ps1')

function New-Sample {
    [pscustomobject]@{
        Service = [pscustomobject]@{ State='Running'; ProcessId=37 }
        Adapter = [pscustomobject]@{ Status='Up'; InterfaceIndex=7; InterfaceGuid='aaaaaaaa-1111-4111-8111-222222222222' }
        Diagnostic = [pscustomobject]@{ servicePid=37; coreInstanceId='first'; restartCount=4 }
    }
}
function Expect-Rejected([scriptblock]$Mutation, [switch]$Before) {
    $a = New-Sample
    $b = New-Sample
    if ($Before) { & $Mutation $a } else { & $Mutation $b }
    try { Assert-TunIdle $a $b } catch { return }
    throw 'Accepted a changed, incomplete or non-running TUN idle sample.'
}
Assert-TunIdle (New-Sample) (New-Sample)
foreach ($side in $true, $false) {
    Expect-Rejected {param($s) $s.Adapter = $null} -Before:$side
    Expect-Rejected {param($s) $s.Adapter.Status = 'Down'} -Before:$side
    Expect-Rejected {param($s) $s.Adapter.InterfaceGuid = ''} -Before:$side
    Expect-Rejected {param($s) $s.Service.State = 'Stopped'} -Before:$side
    Expect-Rejected {param($s) $s.Diagnostic.PSObject.Properties.Remove('restartCount')} -Before:$side
    Expect-Rejected {param($s) $s.Diagnostic.restartCount = $null} -Before:$side
    Expect-Rejected {param($s) $s.Diagnostic.restartCount = '0'} -Before:$side
    Expect-Rejected {param($s) $s.Diagnostic.coreInstanceId = ''} -Before:$side
    Expect-Rejected {param($s) $s.Diagnostic.servicePid = 12} -Before:$side
}
Expect-Rejected {param($s) $s.Diagnostic.restartCount = 5}
Expect-Rejected {param($s) $s.Diagnostic.restartCount = 0}
Expect-Rejected {param($s) $s.Diagnostic.coreInstanceId = 'second'}
Expect-Rejected {param($s) $s.Adapter.InterfaceIndex = 5}
Expect-Rejected {param($s) $s.Adapter.InterfaceGuid = 'bbbbbbbb-1111-4111-8111-222222222222'}
Expect-Rejected {param($s) $s.Service.ProcessId = 38; $s.Diagnostic.servicePid = 38}
# A matching capability string may cross a file-read boundary.
$flag = '--ferry-service-diagnostic-v1'
$bytes = [Text.Encoding]::ASCII.GetBytes(('x' * 65525) + $flag)
$stream = [IO.MemoryStream]::new($bytes)
try {
    if (-not (Test-DiagnosticFlag $stream $flag) -or (Test-DiagnosticFlag $stream ($flag + 'wrong'))) {throw 'Diagnostic binary compatibility check failed.'}
} finally {$stream.Dispose()}
Write-Output 'TUN idle fixtures passed.'
