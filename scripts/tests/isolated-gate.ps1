# Exercise the public switch using a miniature repository and fake build tools.
$ErrorActionPreference = 'Stop'
$scripts = Split-Path -Parent $PSScriptRoot
. (Join-Path $scripts 'gate-isolation.ps1')
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('ferry-isolation-fixture-' + [guid]::NewGuid().ToString('N'))
$base = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\') + '\'
try {
    $repo = Join-Path $fixture 'repo'
    $outDir = Join-Path $fixture 'output'
    foreach ($rel in @('scripts','scripts/tests','.keys','bin','cmd/ferry','frontend/dist','frontend/src','internal/core/rulesets/bundled')) {
        [IO.Directory]::CreateDirectory((Join-Path $repo $rel)) | Out-Null
    }
    Copy-Item -LiteralPath (Join-Path $scripts 'test.ps1') -Destination (Join-Path $repo 'scripts')
    Copy-Item -LiteralPath (Join-Path $scripts 'gate-cleanup.cs') -Destination (Join-Path $repo 'scripts')
    $helper = Join-Path $scripts 'gate-isolation.ps1'
    $artifact = @'
param($BinDir,$ExpectedVersion,[switch]$ArtifactOnly)
if (!$ArtifactOnly -or $ExpectedVersion -ne '1.2.0') {throw 'Incorrect artifact-only verification inputs.'}
$verifiedBins.Add($BinDir)
if ($failVerification) { throw 'Simulated failing gate.' }
'@
    [IO.File]::WriteAllText((Join-Path $repo 'scripts/verify-machine.ps1'), $artifact)
    if (Test-Path -LiteralPath $helper) { Copy-Item -LiteralPath $helper -Destination (Join-Path $repo 'scripts') }
    [IO.File]::WriteAllText((Join-Path $repo 'scripts/tests/fixture.ps1'), '# fixture')
    $build = @'
param($Version,$BinDir,[switch]$SkipFrontend)
if (-not $SkipFrontend) {throw 'SkipFrontend was lost.'}
if ($checkOrdinary) {
    if (!$env:FERRY_CONFIG_DIR -or $env:FERRY_CONFIG_DIR -eq $callerConfig -or !(Test-Path -LiteralPath $env:FERRY_CONFIG_DIR -PathType Container)) {throw 'Ordinary gate inherited caller config.'}
    [IO.File]::WriteAllText((Join-Path $BinDir 'ordinary-config'),$env:FERRY_CONFIG_DIR)
    return
}
if ((Get-Location).Path -eq $repo) {throw 'Build used original source.'}
if ($env:TEMP -eq $callerTemp -or $env:TMP -ne $env:TEMP -or $env:FERRY_CONFIG_DIR -eq $callerConfig) {throw 'Unisolated temp/config.'}
foreach ($rel in 'frontend/src/tracked.ts','frontend/src/new.ts','frontend/dist/index.html','internal/core/rulesets/bundled/fixture.srs') {
    if (-not (Test-Path $rel -PathType Leaf)) {throw "Missing fixture $rel"}
}
foreach ($rel in '.keys','bin','cmd/ferry/ferry_windows_amd64.syso','frontend/dist/fake.exe','internal/local.srs') {
    if (Test-Path $rel) {throw "Copied excluded input $rel"}
}
if ([IO.File]::ReadAllText((Join-Path (Get-Location) 'frontend/src/tracked.ts')) -ne 'modified') {throw 'Copied index instead of working file bytes.'}
[IO.Directory]::CreateDirectory($BinDir) | Out-Null
$buildRoots.Add((Get-Location).Path)
Get-ChildItem -LiteralPath $BinDir -Filter '*.old' -File | Remove-Item -Force
foreach ($name in 'Ferry.exe','ferry-core.exe','LICENSE','NOTICE','scratch-only') {
    [IO.File]::WriteAllText((Join-Path $BinDir $name), "$buildLabel-$name")
}
'@
    [IO.File]::WriteAllText((Join-Path $repo 'scripts/build.ps1'), $build)
    foreach ($rel in '.keys/no.ts','bin/old.exe','cmd/ferry/ferry_windows_amd64.syso','frontend/dist/fake.exe','frontend/dist/index.html','frontend/src/tracked.ts','internal/core/rulesets/bundled/fixture.srs','internal/local.srs') {
        [IO.File]::WriteAllText((Join-Path $repo $rel), 'fixture')
    }
    Push-Location -LiteralPath $repo
    try {
        & git init --quiet
        if ($LASTEXITCODE -ne 0) {throw 'Cannot initialize fixture repo.'}
        & git add -f -- frontend/src/tracked.ts
        if ($LASTEXITCODE -ne 0) {throw 'Cannot stage fixture file.'}
        [IO.File]::WriteAllText((Join-Path $repo 'frontend/src/tracked.ts'),'modified')
        [IO.File]::WriteAllText((Join-Path $repo 'frontend/src/new.ts'),'untracked')
        $checkOrdinary = $false
        $callerTemp = $env:TEMP
        $callerConfig = $env:FERRY_CONFIG_DIR
        $before = @{}
        foreach ($name in 'TEMP','TMP','CGO_ENABLED','FERRY_TEST_CORE','FERRY_CONFIG_DIR','FERRY_SMOKE_DIST') {
            $before[$name] = [Environment]::GetEnvironmentVariable($name)
        }
        $commands = [Collections.Generic.List[string]]::new()
        $verifiedBins = [Collections.Generic.List[string]]::new()
        $buildRoots = [Collections.Generic.List[string]]::new()
        $failVerification = $false
        $buildLabel = 'first'
        function go { $commands.Add(($args -join ' ')); $global:LASTEXITCODE = 0 }
        [IO.Directory]::CreateDirectory($outDir) | Out-Null
        $userFile = Join-Path $outDir 'unrelated.old'
        [IO.File]::WriteAllText($userFile, 'keep')
        & .\scripts\test.ps1 -Isolated -SkipFrontend -BinDir $outDir
        foreach ($name in $before.Keys) {
            if ([Environment]::GetEnvironmentVariable($name) -cne $before[$name]) {throw "Leaked environment $name"}
        }
        if (!(Test-Path -LiteralPath $userFile) -or [IO.File]::ReadAllText($userFile) -cne 'keep') {throw 'Isolated build removed an unrelated caller file.'}
        if ($verifiedBins.Count -ne 1 -or $verifiedBins[0] -eq $outDir -or (Test-Path -LiteralPath $verifiedBins[0])) {throw 'Artifact verification did not use private binaries.'}
        $outputs = 'Ferry.exe','ferry-core.exe','LICENSE','NOTICE'
        function Assert-Outputs([string]$Dir,[string]$Label) {
            foreach ($name in $outputs) {
                if ([IO.File]::ReadAllText((Join-Path $Dir $name)) -cne "$Label-$name") {throw "Incorrect published $name"}
            }
        }
        function Assert-GateFailure([scriptblock]$Action) {
            try { & $Action | Out-Null } catch { return }
            throw 'Gate unexpectedly succeeded.'
        }
        Assert-Outputs $outDir 'first'
        if (Test-Path -LiteralPath (Join-Path $outDir 'scratch-only')) {throw 'Published unrequested build files.'}
        $buildLabel = 'second'
        $failVerification = $true
        Assert-GateFailure { & .\scripts\test.ps1 -Isolated -SkipFrontend -BinDir $outDir }
        $failVerification = $false
        Assert-Outputs $outDir 'first'
        $locked = [IO.File]::Open((Join-Path $outDir 'NOTICE'), 'Open', 'Read', 'Read')
        try { Assert-GateFailure { & .\scripts\test.ps1 -Isolated -SkipFrontend -BinDir $outDir } } finally { $locked.Dispose() }
        Assert-Outputs $outDir 'first'
        $marker = Join-Path $fixture 'owner-license'
        New-Item -ItemType HardLink -Path $marker -Target (Join-Path $outDir 'LICENSE') | Out-Null
        & .\scripts\test.ps1 -Isolated -SkipFrontend -BinDir $outDir
        Assert-Outputs $outDir 'second'
        if ([IO.File]::ReadAllText($marker) -cne 'first-LICENSE') {throw 'Publishing modified a file through its hard link.'}
        $junction = Join-Path $fixture 'link-to-repo'
        New-Item -ItemType Junction -Path $junction -Target (Join-Path $repo 'bin') | Out-Null
        Assert-GateFailure { & .\scripts\test.ps1 -Isolated -SkipFrontend -BinDir (Join-Path $junction 'nested') }
        if (Test-Path -LiteralPath (Join-Path $repo 'bin/nested')) {throw 'Publishing created files through a directory junction.'}
        $leafDir = Join-Path $fixture 'linked-output'
        [IO.Directory]::CreateDirectory($leafDir) | Out-Null
        New-Item -ItemType Junction -Path (Join-Path $leafDir 'NOTICE') -Target (Join-Path $repo 'bin') | Out-Null
        Assert-GateFailure { & .\scripts\test.ps1 -Isolated -SkipFrontend -BinDir $leafDir }
        if (@(Get-ChildItem -LiteralPath $leafDir -Force).Count -ne 1) {throw 'Bad output left a partially published release.'}
        $nested = Join-Path $fixture 'new/new/output'
        & .\scripts\test.ps1 -Isolated -SkipFrontend -BinDir $nested
        Assert-Outputs $nested 'second'
        $checkOrdinary = $true
        & .\scripts\test.ps1 -SkipFrontend -BinDir $outDir
        $config = [IO.File]::ReadAllText((Join-Path $outDir 'ordinary-config'))
        if ((Test-Path -LiteralPath $config) -or $env:FERRY_CONFIG_DIR -cne $callerConfig) {throw 'Ordinary gate leaked test config.'}
        foreach ($copiedRoot in $buildRoots) { if (Test-Path -LiteralPath $copiedRoot) {throw 'Private source tree leaked.'} }
        if (-not ($commands -match '^test -tags with_quic -count=1 \./\.\.\.$') -or -not ($commands -match 'with_utls .*TestImportedReality')) {throw 'Missing tag matrix gates.'}
    } finally {Pop-Location}
    Write-Output 'Isolated gate fixture passed.'
} finally {
    if (Test-Path -LiteralPath $fixture) {
        $resolved = (Resolve-Path -LiteralPath $fixture).Path
        if ($resolved.StartsWith($base,[StringComparison]::OrdinalIgnoreCase) -and (Split-Path -Leaf $resolved) -like 'ferry-isolation-fixture-*') {
            Remove-OwnedGateDirectory $resolved $base
        }
    }
}
