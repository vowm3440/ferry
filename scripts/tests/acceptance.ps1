$ErrorActionPreference = 'Stop'
$scripts = Split-Path -Parent $PSScriptRoot
$projectRoot = Split-Path -Parent $scripts
. (Join-Path $scripts 'gate-isolation.ps1')
$tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\')
$fixture = Join-Path $tempRoot ('ferry-acceptance-fixture-' + [guid]::NewGuid().ToString('N'))
$runner = (Get-Process -Id $PID).Path
$acceptance = Join-Path $scripts 'acceptance.ps1'
$stdout = Join-Path $fixture 'stdout.txt'
$stderr = Join-Path $fixture 'stderr.txt'
$protectedBefore = @{}

function Invoke-AcceptanceProcess([string[]]$ExtraArguments, [string]$OutFile, [string]$ErrFile) {
    $launchArgs = @('-NoProfile','-ExecutionPolicy','Bypass','-File',('"' + $acceptance + '"')) + $ExtraArguments
    return Start-Process -FilePath $runner -ArgumentList $launchArgs -Wait -PassThru -NoNewWindow -RedirectStandardOutput $OutFile -RedirectStandardError $ErrFile
}

function Get-ProtectedTreeSnapshot {
    $snapshot = @{}
    foreach ($name in @('bin','dist')) {
        $directory = Join-Path $projectRoot $name
        if (-not (Test-Path -LiteralPath $directory -PathType Container)) {
            $snapshot[$directory] = '<missing-directory>'
            continue
        }
        $snapshot[$directory] = '<directory>'
        foreach ($item in Get-ChildItem -LiteralPath $directory -Force -Recurse -ErrorAction SilentlyContinue) {
            if ($item.PSIsContainer) { $snapshot[$item.FullName] = '<directory>' }
            elseif ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { $snapshot[$item.FullName] = '<reparse-point>' }
            else { $snapshot[$item.FullName] = (Get-FileHash -LiteralPath $item.FullName -Algorithm SHA256).Hash }
        }
    }
    return $snapshot
}

function Assert-ProtectedTreeUnchanged($Before) {
    $after = Get-ProtectedTreeSnapshot
    if ($after.Count -ne $Before.Count) { throw 'Default acceptance run changed the repository bin/ or dist/ entries.' }
    foreach ($path in $Before.Keys) {
        if (-not $after.ContainsKey($path) -or $after[$path] -cne $Before[$path]) {
            throw "Default acceptance run modified protected artifact $path."
        }
    }
}

function Assert-ReportSchema($Report) {
    if ($Report.schemaVersion -ne 1 -or -not $Report.generatedAt -or -not $Report.gitCommit -or -not $Report.windowsBuild -or $Report.version -ne '1.3.0') {
        throw 'Acceptance report metadata schema is incomplete.'
    }
    if ($null -eq $Report.artifacts -or @($Report.gates).Count -ne 3) { throw 'Acceptance report must include artifacts and all three gates.' }
    $expectedGates = @('gate-1-zero-config-loss','gate-2-proxy-fault-recovery','gate-3-zero-residual-tun-state')
    foreach ($id in $expectedGates) { if (@($Report.gates | Where-Object { $_.id -eq $id }).Count -ne 1) { throw "Missing release gate $id." } }
    $expectedDimensions = @('clean-install','upgrade','portable','service-mode','tun','sleep-wake','network-switch')
    $actualDimensions = @($Report.dimensions | Select-Object -ExpandProperty dimension -Unique)
    foreach ($dimension in $expectedDimensions) { if ($actualDimensions -notcontains $dimension) { throw "Missing acceptance dimension $dimension." } }
    foreach ($item in $Report.dimensions) {
        foreach ($property in @('id','dimension','title','mode','status','evidence','notes')) {
            if ($null -eq $item.PSObject.Properties[$property]) { throw "Dimension item is missing '$property'." }
        }
        $validModes = @('automated','readonly-host','vm','manual-hardware')
        $validStatuses = @('PASS','FAIL','SKIP','NOT_RUN')
        if (-not ($validModes -contains [string]$item.mode) -or -not ($validStatuses -contains [string]$item.status)) {
            throw "Invalid acceptance mode/status on $($item.id)."
        }
    }
}

function Remove-PrivateReport([string]$Path) {
    if (-not (Test-Path -LiteralPath $Path -PathType Container)) { return }
    $full = [IO.Path]::GetFullPath($Path).TrimEnd('\')
    if ([IO.Path]::GetDirectoryName($full) -ine $tempRoot -or (Split-Path -Leaf $full) -notlike 'ferry-acceptance-*') {
        throw "Refusing acceptance fixture cleanup outside a private temp report: $full"
    }
    Remove-OwnedGateDirectory $full $tempRoot
}

try {
    [IO.Directory]::CreateDirectory($fixture) | Out-Null
    $protectedBefore = Get-ProtectedTreeSnapshot
    $successful = Invoke-AcceptanceProcess @('-MatrixOnly') $stdout $stderr
    $out = [IO.File]::ReadAllText($stdout)
    $reportLine = $out -split "`r?`n" | Where-Object { $_ -match '^REPORT_JSON=' } | Select-Object -Last 1
    if (-not $reportLine) { throw 'Acceptance runner did not print its JSON report path.' }
    $reportPath = $reportLine.Substring('REPORT_JSON='.Length).Trim()
    $report = Get-Content -LiteralPath $reportPath -Raw | ConvertFrom-Json
    Assert-ReportSchema $report
    $hasAutomatedFailure = @($report.gates | Where-Object { $_.status -ne 'PASS' }).Count -gt 0 -or @($report.dimensions | Where-Object { $_.mode -eq 'automated' -and $_.status -eq 'FAIL' }).Count -gt 0
    if ($hasAutomatedFailure -and $successful.ExitCode -eq 0) { throw 'Acceptance runner returned success with a failed or skipped release gate.' }
    if (-not $hasAutomatedFailure -and $successful.ExitCode -ne 0) { throw ('Acceptance runner failed without an automated failure: ' + [IO.File]::ReadAllText($stderr)) }
    foreach ($path in @($report.execution.outReportDir,$report.execution.binDir)) {
        $full = [IO.Path]::GetFullPath($path)
        if ($full.StartsWith([IO.Path]::GetFullPath($projectRoot).TrimEnd('\') + '\',[StringComparison]::OrdinalIgnoreCase)) {
            throw "Default acceptance path entered the repository: $full"
        }
        if ($full -match '(?i)[\\/](bin|dist)$') { throw "Default acceptance path aliases bin/dist: $full" }
    }
    Assert-ProtectedTreeUnchanged $protectedBefore

    $fakeBin = Join-Path $fixture 'package-bin'
    $privatePackageDir = Join-Path $fixture 'package-output'
    [IO.Directory]::CreateDirectory($fakeBin) | Out-Null
    [IO.File]::WriteAllText((Join-Path $fakeBin 'Ferry.exe'), 'private fixture')
    [IO.File]::WriteAllText((Join-Path $fakeBin 'ferry-core.exe'), 'private fixture')
    & (Join-Path $scripts 'package.ps1') -Version '9.8.7-test' -BinDir $fakeBin -OutDir $privatePackageDir -SkipBuild -Force
    $zip = Join-Path $privatePackageDir 'Ferry-9.8.7-test-windows-amd64.zip'
    if (-not (Test-Path -LiteralPath $zip -PathType Leaf)) { throw 'package.ps1 did not write the portable zip into its private -OutDir.' }
    $extract = Join-Path $fixture 'package-extract'
    Expand-Archive -LiteralPath $zip -DestinationPath $extract
    if (-not (Test-Path -LiteralPath (Join-Path $extract '.portable') -PathType Leaf)) { throw 'Portable package is missing its .portable marker.' }
    if (Test-Path -LiteralPath (Join-Path $projectRoot 'dist/Ferry-9.8.7-test-windows-amd64.zip')) { throw 'Private package output leaked into repository dist/.' }
    Assert-ProtectedTreeUnchanged $protectedBefore

    $failOut = Join-Path $fixture 'failure-stdout.txt'
    $failErr = Join-Path $fixture 'failure-stderr.txt'
    $failure = Invoke-AcceptanceProcess @('-MatrixOnly','-TestForceFail','-OutReportDir',(Join-Path $fixture 'failure-report'),'-BinDir',(Join-Path $fixture 'failure-bin')) $failOut $failErr
    if ($failure.ExitCode -eq 0) { throw 'An injected automated gate failure returned exit code 0.' }
    $failureText = [IO.File]::ReadAllText($failOut)
    $failedReportLine = $failureText -split "`r?`n" | Where-Object { $_ -match '^REPORT_JSON=' } | Select-Object -Last 1
    if (-not $failedReportLine) { throw 'Failure path did not preserve a report.' }
    $failedReport = Get-Content -LiteralPath $failedReportLine.Substring('REPORT_JSON='.Length).Trim() -Raw | ConvertFrom-Json
    Assert-ReportSchema $failedReport
    if (@($failedReport.gates | Where-Object { $_.status -eq 'FAIL' }).Count -eq 0) { throw 'Failure report did not mark its failed gate.' }

    Write-Output 'Acceptance report schema, failure exit, and private default paths passed.'
} finally {
    $protectedChanged = $false
    if ($null -ne $protectedBefore) {
        try { Assert-ProtectedTreeUnchanged $protectedBefore } catch { $protectedChanged = $true }
    }
    $stdoutText = if (Test-Path -LiteralPath $stdout) { [IO.File]::ReadAllText($stdout) } else { '' }
    $privatePaths = [Collections.Generic.List[string]]::new()
    foreach ($line in ($stdoutText -split "`r?`n")) {
        if ($line -match '^REPORT_DIR=(.+)$' -or $line -match '^BIN_DIR=(.+)$') {
            $path = [IO.Path]::GetFullPath($Matches[1].Trim())
            if ([IO.Path]::GetDirectoryName($path) -ieq $tempRoot -and (Split-Path -Leaf $path) -like 'ferry-acceptance-*') {
                $privatePaths.Add($path)
            }
        }
    }
    if ([IO.Directory]::Exists($fixture)) { Remove-OwnedGateDirectory $fixture $tempRoot }
    foreach ($path in $privatePaths) {
        Remove-PrivateReport $path
    }
    if ($protectedChanged) { throw 'Repository bin/ or dist/ changed during the acceptance fixture.' }
}
