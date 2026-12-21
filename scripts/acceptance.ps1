param(
    [string]$Version = '1.2.0',
    [string]$OutReportDir = '',
    [string]$BinDir = '',
    [switch]$SkipBuild,
    [switch]$ReadOnlyHostCheck,
    [switch]$MatrixOnly,
    [switch]$TestForceFail
)
$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^\d+\.\d+\.\d+(?:-[A-Za-z0-9.-]+)?$') { throw "Invalid acceptance version: $Version" }
$projectRoot = [IO.Path]::GetFullPath((Split-Path -Parent $PSScriptRoot))
$tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())

function Test-PathUnder([string]$Path, [string]$Root) {
    $full = [IO.Path]::GetFullPath($Path).TrimEnd('\','/')
    $rootFull = [IO.Path]::GetFullPath($Root).TrimEnd('\','/')
    return $full.Equals($rootFull, [StringComparison]::OrdinalIgnoreCase) -or $full.StartsWith($rootFull + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)
}

function Assert-NoReparseAncestor([string]$Path) {
    $cursor = [IO.Path]::GetFullPath($Path)
    while (-not [string]::IsNullOrWhiteSpace($cursor)) {
        if (Test-Path -LiteralPath $cursor) {
            $item = Get-Item -LiteralPath $cursor -Force
            if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Private output path crosses a reparse point: $cursor" }
        }
        $parent = [IO.Path]::GetDirectoryName($cursor)
        if ([string]::IsNullOrEmpty($parent) -or $parent -ieq $cursor) { break }
        $cursor = $parent
    }
}

function Resolve-PrivateDirectory([string]$Requested, [string]$Kind) {
    if ([string]::IsNullOrWhiteSpace($Requested)) {
        return Join-Path $tempRoot ('ferry-acceptance-' + $Kind + '-' + [guid]::NewGuid().ToString('N'))
    }
    if ([IO.Path]::IsPathRooted($Requested)) { $full = [IO.Path]::GetFullPath($Requested) }
    else { $full = [IO.Path]::GetFullPath((Join-Path $projectRoot $Requested)) }
    if (Test-PathUnder $full $projectRoot) { throw "-$Kind must resolve outside the repository to protect bin/ and dist/: $full" }
    Assert-NoReparseAncestor $full
    return $full
}

function Invoke-NativeStep([string]$Name, [string]$Executable, [string[]]$Arguments) {
    $command = $Executable + ' ' + ($Arguments -join ' ')
    $prevErr = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $output = @(& $Executable @Arguments 2>&1)
        $code = $LASTEXITCODE
        if ($null -eq $code) { $code = 0 }
        $text = (($output | ForEach-Object { [string]$_ }) -join [Environment]::NewLine)
        if ($text.Length -gt 2400) { $text = $text.Substring($text.Length - 2400) }
        $status = if ($code -eq 0) { 'PASS' } else { 'FAIL' }
        Write-Host ("[{0}] {1} (exit={2})" -f $status, $Name, $code)
        return [pscustomobject]@{ Name = $Name; Status = $status; Command = $command; ExitCode = [int]$code; Output = $text }
    } catch {
        Write-Host ("[FAIL] {0}: {1}" -f $Name, $_.Exception.Message)
        return [pscustomobject]@{ Name = $Name; Status = 'FAIL'; Command = $command; ExitCode = 1; Output = $_.Exception.Message }
    } finally {
        $ErrorActionPreference = $prevErr
    }
}

function Invoke-ScriptStep([string]$Name, [string]$Path, [scriptblock]$Action) {
    try {
        if ($Action) { & $Action } else { & $Path }
        Write-Host ("[PASS] {0}" -f $Name)
        return [pscustomobject]@{ Name = $Name; Status = 'PASS'; Command = $Path; ExitCode = 0; Output = '' }
    } catch {
        Write-Host ("[FAIL] {0}: {1}" -f $Name, $_.Exception.Message)
        return [pscustomobject]@{ Name = $Name; Status = 'FAIL'; Command = $Path; ExitCode = 1; Output = $_.Exception.Message }
    }
}

function Add-Dimension([Collections.Generic.List[object]]$List, [string]$Id, [string]$Dimension, [string]$Title, [string]$Mode, [string]$Status, [string[]]$Evidence, [string]$Notes) {
    $List.Add([pscustomobject]@{
        id = $Id
        dimension = $Dimension
        title = $Title
        mode = $Mode
        status = $Status
        evidence = @($Evidence)
        notes = $Notes
    })
}

function Get-Gate([string]$Id, [string]$Title, [string[]]$Tests, [object[]]$Results, [string]$Isolation) {
    if (@($Results | Where-Object { $_.Status -eq 'FAIL' }).Count -gt 0) { $status = 'FAIL' }
    elseif (@($Results | Where-Object { $_.Status -ne 'PASS' }).Count -gt 0) { $status = 'SKIP' }
    else { $status = 'PASS' }
    return [pscustomobject]@{ id = $Id; title = $Title; status = $status; tests = @($Tests); isolation = $Isolation; evidence = @($Results | ForEach-Object { $_.Name + ': ' + $_.Status + ' (' + $_.Command + ')' }) }
}

$reportDir = Resolve-PrivateDirectory $OutReportDir 'reports'
$binDirFull = Resolve-PrivateDirectory $BinDir 'bin'
$artifactDir = Join-Path $reportDir 'artifacts'
[IO.Directory]::CreateDirectory($reportDir) | Out-Null
[IO.Directory]::CreateDirectory($artifactDir) | Out-Null
Write-Output ('REPORT_DIR=' + $reportDir)
Write-Output ('BIN_DIR=' + $binDirFull)

$previousCgo = $env:CGO_ENABLED
$previousCore = $env:FERRY_TEST_CORE
$env:CGO_ENABLED = '0'
$steps = @{}
$buildCompleted = $false
$packageCompleted = $false
$portableExtracted = $false
$installerFound = $false
$portableMarkerFound = $false
$artifacts = @()
$hostEvidence = 'Host state was not queried.'
$dimensions = [Collections.Generic.List[object]]::new()
$started = [DateTime]::UtcNow

Push-Location -LiteralPath $projectRoot
try {
    if ($TestForceFail) {
        $steps.Source = [pscustomobject]@{ Name='source-boundary'; Status='PASS'; Command='not-run (fixture mode)'; ExitCode=0; Output='' }
        $steps.Gate1 = [pscustomobject]@{ Name='TestReleaseGateZeroConfigLoss'; Status='FAIL'; Command='test-only injected failure'; ExitCode=1; Output='fixture' }
        $steps.Gate2Proxy = [pscustomobject]@{ Name='TestReleaseGateProxyFaultRecovery'; Status='SKIP'; Command='fixture mode'; ExitCode=0; Output='' }
        $steps.Gate2SysProxy = [pscustomobject]@{ Name='TestReleaseGateSysProxyJournalRecovery'; Status='SKIP'; Command='fixture mode'; ExitCode=0; Output='' }
        $steps.Gate3Core = [pscustomobject]@{ Name='TestReleaseGateTunExitClean'; Status='SKIP'; Command='fixture mode'; ExitCode=0; Output='' }
        $steps.Gate3Tun = [pscustomobject]@{ Name='tun-exit-clean fixtures'; Status='SKIP'; Command='fixture mode'; ExitCode=0; Output='' }
        $steps.Gate3Heal = [pscustomobject]@{ Name='TUN heal events'; Status='SKIP'; Command='fixture mode'; ExitCode=0; Output='' }
        $steps.Paths = [pscustomobject]@{ Name='portable path tests'; Status='SKIP'; Command='fixture mode'; ExitCode=0; Output='' }
        $steps.Service = [pscustomobject]@{ Name='Service and IPC subprocess lifecycle'; Status='SKIP'; Command='fixture mode'; ExitCode=0; Output='' }
    } else {
        $steps.Source = Invoke-NativeStep 'Go source and GUI boundary' 'go' @('run','./scripts/check-source.go')
        $steps.Gate1 = Invoke-NativeStep 'Gate 1: zero config loss' 'go' @('test','-v','-count=1','./internal/app','-run','^TestReleaseGateZeroConfigLoss$')
        $tags = 'with_gvisor,with_quic,with_utls,with_clash_api,with_wireguard'
        $steps.Gate2Proxy = Invoke-NativeStep 'Gate 2: real proxy fault recovery' 'go' @('test','-tags',$tags,'-v','-count=1','./internal/core/host','-run','^TestReleaseGateProxyFaultRecovery$')
        $steps.Gate2SysProxy = Invoke-NativeStep 'Gate 2: system proxy journal recovery' 'go' @('test','-v','-count=1','./internal/app','-run','^TestReleaseGateSysProxyJournalRecovery$')
        $steps.Gate3Core = Invoke-NativeStep 'Gate 3: core shutdown state' 'go' @('test','-tags',$tags,'-v','-count=1','./internal/core/host','-run','^TestReleaseGateTunExitClean$')
        $steps.Gate3Heal = Invoke-NativeStep 'TUN route chatter and wake recovery' 'go' @('test','-v','-count=1','./internal/app','-run','^(TestTunZeroSpuriousRestartOnRouteChatter|TestNetworkEventsAvoidStartupSelfKillAndDoubleRestart|TestTunSelfHealDebounceCooldownAndBackoff)$')
        $steps.Paths = Invoke-NativeStep 'Portable config path resolution' 'go' @('test','-v','-count=1','./internal/userpaths','-run','^TestResolveConfigDirDetectsPortableDataAndMarker$')
        $steps.Gate3Tun = Invoke-ScriptStep 'TUN exit-clean fixtures' (Join-Path $PSScriptRoot 'tests/tun-exit-clean.ps1') $null
        if ($ReadOnlyHostCheck) {
            $hostSample = & (Join-Path $PSScriptRoot 'tun-exit-clean.ps1') -CheckTunExitClean -ReadOnlyHostCheck
            $hostEvidence = 'Read-only FerryCore service and FerryTun snapshot collected; no host changes performed.'
            Write-Host ('[READ-ONLY HOST] FerryCore={0}; FerryTun adapters={1}' -f $hostSample.ServiceState, @($hostSample.Snapshot.Adapters).Count)
        }

        if (-not $MatrixOnly -and -not $SkipBuild) {
            $steps.Build = Invoke-ScriptStep 'Private isolated build and full test matrix' (Join-Path $PSScriptRoot 'test.ps1') {
                & (Join-Path $PSScriptRoot 'test.ps1') -Isolated -Version $Version -BinDir $binDirFull
            }
            $buildCompleted = $steps.Build.Status -eq 'PASS'
        } elseif ($SkipBuild) {
            Write-Host '[SKIP] Build skipped by -SkipBuild.'
        } else {
            Write-Host '[SKIP] Build skipped by -MatrixOnly.'
        }

        $corePath = Join-Path $binDirFull 'ferry-core.exe'
        if (Test-Path -LiteralPath $corePath -PathType Leaf) {
            $env:FERRY_TEST_CORE = $corePath
            $steps.Service = Invoke-NativeStep 'Service and IPC subprocess lifecycle' 'go' @('test','-v','-count=1','./internal/ipc','-run','^TestRealCoreProcessStressRestartAndCleanShutdown$')
        } else {
            $steps.Service = [pscustomobject]@{ Name='Service and IPC subprocess lifecycle'; Status='SKIP'; Command='private ferry-core.exe unavailable'; ExitCode=0; Output='' }
        }

        $guiPath = Join-Path $binDirFull 'Ferry.exe'
        if (-not $MatrixOnly -and (Test-Path -LiteralPath $guiPath -PathType Leaf) -and (Test-Path -LiteralPath $corePath -PathType Leaf)) {
            $steps.Package = Invoke-ScriptStep 'Private portable and NSIS package' (Join-Path $PSScriptRoot 'package.ps1') {
                & (Join-Path $PSScriptRoot 'package.ps1') -Version $Version -BinDir $binDirFull -OutDir $artifactDir -SkipBuild -Force
            }
            $packageCompleted = $steps.Package.Status -eq 'PASS'
        } else {
            $steps.Package = [pscustomobject]@{ Name='Private portable and NSIS package'; Status='SKIP'; Command='build artifacts unavailable or matrix-only'; ExitCode=0; Output='' }
        }

        if ($packageCompleted) {
            $portableZip = Get-ChildItem -LiteralPath $artifactDir -Filter "Ferry-$Version-windows-amd64.zip" -File -ErrorAction SilentlyContinue | Select-Object -First 1
            $installerFound = Test-Path -LiteralPath (Join-Path $artifactDir "Ferry-$Version-windows-amd64-setup.exe") -PathType Leaf
            if ($portableZip) {
                $extractDir = Join-Path $binDirFull 'portable-extracted'
                [IO.Directory]::CreateDirectory($extractDir) | Out-Null
                Expand-Archive -LiteralPath $portableZip.FullName -DestinationPath $extractDir -Force
                $portableMarkerFound = Test-Path -LiteralPath (Join-Path $extractDir '.portable') -PathType Leaf
                $portableExtracted = $portableMarkerFound -and (Test-Path -LiteralPath (Join-Path $extractDir 'Ferry.exe') -PathType Leaf) -and (Test-Path -LiteralPath (Join-Path $extractDir 'ferry-core.exe') -PathType Leaf)
            }
            foreach ($file in Get-ChildItem -LiteralPath $artifactDir -File) {
                $hash = Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256
                $artifacts += [pscustomobject]@{ name=$file.Name; path=$file.FullName; sha256=$hash.Hash.ToLowerInvariant() }
            }
        }
    }

    $gate1 = Get-Gate 'gate-1-zero-config-loss' 'Zero Config Loss' @('TestReleaseGateZeroConfigLoss') @($steps.Gate1) 'Temporary app stores; atomic file persistence; no user profile or registry access.'
    $gate2 = Get-Gate 'gate-2-proxy-fault-recovery' 'Proxy Fault Recovery' @('TestReleaseGateProxyFaultRecovery','TestReleaseGateSysProxyJournalRecovery') @($steps.Gate2Proxy,$steps.Gate2SysProxy) 'Local loopback HTTP/SOCKS proxies and fake registry/journal; no HKCU WinINet writes.'
    $gate3 = Get-Gate 'gate-3-zero-residual-tun-state' 'Zero Residual TUN State' @('TestReleaseGateTunExitClean','TestTunZeroSpuriousRestartOnRouteChatter','tun-exit-clean snapshot fixtures') @($steps.Gate3Core,$steps.Gate3Tun,$steps.Gate3Heal) 'Non-elevated core lifecycle and offline snapshots only; no route, adapter, or service changes.'
    $gates = @($gate1,$gate2,$gate3)

    $g1Status = if ($steps.Gate1.Status -eq 'PASS' -and $steps.Paths.Status -eq 'PASS') { 'PASS' } elseif ($steps.Gate1.Status -eq 'FAIL' -or $steps.Paths.Status -eq 'FAIL') { 'FAIL' } else { 'SKIP' }
    $g2Status = $gate2.status
    $g3Status = if ($steps.Gate3Core.Status -eq 'FAIL' -or $steps.Gate3Tun.Status -eq 'FAIL' -or $steps.Gate3Heal.Status -eq 'FAIL') { 'FAIL' } elseif ($steps.Gate3Core.Status -eq 'PASS' -and $steps.Gate3Tun.Status -eq 'PASS' -and $steps.Gate3Heal.Status -eq 'PASS') { 'PASS' } else { 'SKIP' }

    Add-Dimension $dimensions 'clean-install-private-config' 'clean-install' 'Clean Install' 'automated' $g1Status @('TestReleaseGateZeroConfigLoss','portable config path resolution') 'Private cold-start config path and persisted state are tested without using HKCU.'
    $nsisStatus = if ($MatrixOnly) { 'SKIP' } elseif (-not $packageCompleted) { 'FAIL' } elseif ($installerFound) { 'PASS' } else { 'FAIL' }
    Add-Dimension $dimensions 'clean-install-nsis-package' 'clean-install' 'Clean Install' 'automated' $nsisStatus @('NSIS setup artifact hash and package output') $(if ($nsisStatus -eq 'FAIL') { 'Required setup.exe was not produced; release is blocked.' } else { 'Installer execution is a VM item.' })
    Add-Dimension $dimensions 'clean-install-vm' 'clean-install' 'Clean Install' 'vm' 'NOT_RUN' @() 'Install and cold-start in a disposable rollback-capable Windows VM; candidate command: .\scripts\verify-machine.ps1 -CheckTunExitClean -IsolatedVmConfirmed.'

    Add-Dimension $dimensions 'upgrade-migration' 'upgrade' 'Upgrade' 'automated' $g1Status @('TestReleaseGateZeroConfigLoss migration snapshot') 'Version-1 fixture is migrated and compared field-by-field after reload.'
    Add-Dimension $dimensions 'upgrade-vm' 'upgrade' 'Upgrade' 'vm' 'NOT_RUN' @() 'Install v1.1.0, upgrade to candidate, and compare pre/post config fields in a disposable VM.'

    $portableStatus = if ($steps.Paths.Status -eq 'FAIL') { 'FAIL' } elseif ($packageCompleted -and $portableExtracted) { 'PASS' } elseif ($packageCompleted) { 'FAIL' } elseif ($MatrixOnly -or $SkipBuild) { 'SKIP' } else { 'FAIL' }
    Add-Dimension $dimensions 'portable-private-path-and-archive' 'portable' 'Portable' 'automated' $portableStatus @('ResolveConfigDir .portable/data tests','portable zip extraction and .portable check') 'Archive is extracted only under the private acceptance bin directory; no Ferry.exe is launched on the host.'

    Add-Dimension $dimensions 'service-lifecycle-ipc' 'service-mode' 'Service Mode' 'automated' $steps.Service.Status @('TestRealCoreProcessStressRestartAndCleanShutdown') 'Uses the private ferry-core.exe subprocess only; does not install or control FerryCore service.'
    $hostStatus = if ($ReadOnlyHostCheck) { 'PASS' } else { 'SKIP' }
    Add-Dimension $dimensions 'service-readonly-host' 'service-mode' 'Service Mode' 'readonly-host' $hostStatus @($hostEvidence) 'Optional service status sample is read-only.'
    Add-Dimension $dimensions 'service-vm' 'service-mode' 'Service Mode' 'vm' 'NOT_RUN' @() 'Install, repair, stop, restart, and uninstall FerryCore only in a disposable VM.'

    Add-Dimension $dimensions 'tun-core-stop-and-fixtures' 'tun' 'TUN' 'automated' $g3Status @('Host stop state','route chatter zero-restart','offline TUN exit-clean fixtures') 'Automated core tests do not claim OS route or adapter cleanup; the VM snapshot gate below is separate.'
    Add-Dimension $dimensions 'tun-readonly-host' 'tun' 'TUN' 'readonly-host' $(if ($ReadOnlyHostCheck) { 'PASS' } else { 'SKIP' }) @($hostEvidence) 'Optional adapter/service observation only; no idle wait or system mutation.'
    Add-Dimension $dimensions 'tun-vm-exit-clean' 'tun' 'TUN' 'vm' 'NOT_RUN' @() 'Capture baseline and after snapshots around an isolated VM TUN run, then compare: .\scripts\verify-machine.ps1 -CheckTunExitClean -BaselineJson <baseline.json> -AfterJson <after.json>.'

    $sleepStatus = if ($steps.Gate3Heal.Status -eq 'PASS') { 'PASS' } else { $steps.Gate3Heal.Status }
    Add-Dimension $dimensions 'sleep-wake-synthetic-recovery' 'sleep-wake' 'Sleep/Wake' 'automated' $sleepStatus @('TestNetworkEventsAvoidStartupSelfKillAndDoubleRestart','TestTunSelfHealDebounceCooldownAndBackoff') 'Synthetic power-resume event tests only.'
    Add-Dimension $dimensions 'sleep-wake-hardware' 'sleep-wake' 'Sleep/Wake' 'manual-hardware' 'NOT_RUN' @() 'Record physical S0ix/S3 laptop lid-close and wake behavior with Ferry logs.'

    $networkStatus = if ($steps.Gate3Heal.Status -eq 'PASS') { 'PASS' } else { $steps.Gate3Heal.Status }
    Add-Dimension $dimensions 'network-switch-debounce' 'network-switch' 'Network Switch' 'automated' $networkStatus @('network event debounce','scene evaluation and route chatter tests') 'Synthetic interface, route, and fingerprint events only.'
    Add-Dimension $dimensions 'network-switch-field' 'network-switch' 'Network Switch' 'manual-hardware' 'NOT_RUN' @() 'Verify Wi-Fi/wired handoff and DHCP address change on physical hardware or a disposable VM.'

    $commit = 'unknown'
    if (Test-Path -LiteralPath (Join-Path $projectRoot '.git')) {
        $prevGitErr = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try {
            $gitOut = (& git -C $projectRoot rev-parse HEAD 2>$null | Out-String).Trim()
            if ($LASTEXITCODE -eq 0 -and $gitOut) { $commit = $gitOut }
        } finally {
            $ErrorActionPreference = $prevGitErr
        }
    }
    $report = [pscustomobject]@{
        schemaVersion = 1
        generatedAt = [DateTime]::UtcNow.ToString('o')
        gitCommit = $commit
        windowsBuild = [Environment]::OSVersion.Version.Build
        version = $Version
        artifacts = @($artifacts)
        gates = @($gates)
        dimensions = @($dimensions.ToArray())
        execution = [pscustomobject]@{ outReportDir=$reportDir; binDir=$binDirFull; matrixOnly=[bool]$MatrixOnly; skipBuild=[bool]$SkipBuild; durationSeconds=[math]::Round(([DateTime]::UtcNow - $started).TotalSeconds, 2) }
    }
    $jsonPath = Join-Path $reportDir 'acceptance-report.json'
    $markdownPath = Join-Path $reportDir 'acceptance-report.md'
    ConvertTo-Json -InputObject $report -Depth 50 | Set-Content -LiteralPath $jsonPath -Encoding UTF8
    $lines = [Collections.Generic.List[string]]::new()
    $lines.Add('# Windows Acceptance Report')
    $lines.Add('')
    $lines.Add(('- Version: `{0}`' -f $Version))
    $lines.Add(('- Generated: `{0}`' -f $report.generatedAt))
    $lines.Add(('- Commit: `{0}`' -f $commit))
    $lines.Add('')
    $lines.Add('## Release Gates')
    foreach ($gate in $gates) { $lines.Add(('- {0}: **{1}**' -f $gate.title, $gate.status)) }
    $lines.Add('')
    $lines.Add('## Seven Dimensions')
    $lines.Add('| Dimension | Mode | Status | Evidence / notes |')
    $lines.Add('| --- | --- | --- | --- |')
    foreach ($item in $report.dimensions) {
        $evidenceText = (@($item.evidence) -join ', ').Replace('|','\|')
        $noteText = ([string]$item.notes).Replace('|','\|')
        $lines.Add(('| {0} | {1} | {2} | {3} {4} |' -f $item.title, $item.mode, $item.status, $evidenceText, $noteText))
    }
    Set-Content -LiteralPath $markdownPath -Value $lines.ToArray() -Encoding UTF8
    Write-Output ('REPORT_JSON=' + $jsonPath)
    Write-Output ('REPORT_MD=' + $markdownPath)

    $failed = $steps.Source.Status -eq 'FAIL' -or @($gates | Where-Object { $_.status -ne 'PASS' }).Count -gt 0 -or @($report.dimensions | Where-Object { $_.mode -eq 'automated' -and $_.status -eq 'FAIL' }).Count -gt 0
    if ($TestForceFail) { $failed = $true }
    if ($failed) { throw 'Windows acceptance failed: one or more automated checks or release gates are FAIL.' }
    Write-Host 'Windows acceptance completed without automated failures.'
} finally {
    if ($null -eq $previousCgo) { Remove-Item -LiteralPath Env:CGO_ENABLED -ErrorAction SilentlyContinue } else { [Environment]::SetEnvironmentVariable('CGO_ENABLED', $previousCgo) }
    if ($null -eq $previousCore) { Remove-Item -LiteralPath Env:FERRY_TEST_CORE -ErrorAction SilentlyContinue } else { [Environment]::SetEnvironmentVariable('FERRY_TEST_CORE', $previousCore) }
    Pop-Location
}
