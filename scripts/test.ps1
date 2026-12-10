param([string]$Version = '1.1.0-alpha.1', [string]$BinDir = 'bin', [switch]$SkipFrontend, [switch]$SkipSmoke, [switch]$Isolated)
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$resolvedBin = if ([System.IO.Path]::IsPathRooted($BinDir)) { $BinDir } else { Join-Path $projectRoot $BinDir }
. (Join-Path $PSScriptRoot 'gate-isolation.ps1')
$ownedConfig = $null
$previous = @{}
foreach ($name in 'TEMP','TMP','CGO_ENABLED','FERRY_TEST_CORE','FERRY_CONFIG_DIR','FERRY_SMOKE_DIST') {
    $previous[$name] = [Environment]::GetEnvironmentVariable($name)
}
Push-Location -LiteralPath $projectRoot
try {
    if ($Isolated) {
        $external = if ($PSBoundParameters.ContainsKey('BinDir')) { $resolvedBin } else { '' }
        Invoke-IsolatedGate $projectRoot $Version $external -SkipFrontend:$SkipFrontend -SkipSmoke:$SkipSmoke
        return
    }
    $configParent = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())
    $ownedConfig = Join-Path $configParent ('ferry-test-config-' + [guid]::NewGuid().ToString('N'))
    $env:FERRY_CONFIG_DIR = [IO.Directory]::CreateDirectory($ownedConfig).FullName
    & (Join-Path $PSScriptRoot 'build.ps1') -Version $Version -BinDir $resolvedBin -SkipFrontend:$SkipFrontend
    if (-not $SkipFrontend) {
        Push-Location -LiteralPath (Join-Path $projectRoot 'frontend')
        try {
            & pnpm test
            if ($LASTEXITCODE -ne 0) { throw 'Frontend unit tests failed.' }
            if (-not $SkipSmoke) {
                $env:FERRY_SMOKE_DIST = Join-Path $projectRoot 'frontend\dist'
                try {
                    & pnpm test:smoke
                    if ($LASTEXITCODE -ne 0) { throw 'Frontend smoke tests failed.' }
                } finally {
                    Remove-Item Env:\FERRY_SMOKE_DIST -ErrorAction SilentlyContinue
                }
            }
        } finally { Pop-Location }
    }
    $env:CGO_ENABLED = '0'
    $env:FERRY_TEST_CORE = Join-Path $resolvedBin 'ferry-core.exe'
    & go run ./scripts/check-source.go
    if ($LASTEXITCODE -ne 0) { throw 'Go source size limits failed.' }
    & go vet -tags 'with_gvisor,with_quic,with_utls,with_clash_api,with_wireguard' ./...
    if ($LASTEXITCODE -ne 0) { throw 'Go vet failed.' }
    $coverFile = Join-Path ([System.IO.Path]::GetTempPath()) ("ferry-cover-" + [guid]::NewGuid().ToString('N') + ".out")
    try {
        # Quoted: Windows PowerShell 5.1 splits an unquoted -name=a.b argument at the dot.
        & go test -tags 'with_gvisor,with_quic,with_utls,with_clash_api,with_wireguard' -count=1 "-coverprofile=$coverFile" ./...
        if ($LASTEXITCODE -ne 0) { throw 'Go tests failed.' }
        & go tool cover "-func=$coverFile" | Select-Object -Last 1
    } finally {
        Remove-Item -LiteralPath $coverFile -Force -ErrorAction SilentlyContinue
    }
    & go test -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw 'Default-tag tests failed.' }
    & go test -tags with_quic -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw 'Standalone QUIC tag tests failed.' }
    & go test -tags with_utls -count=1 ./internal/core/compile -run TestImportedRealityConstructsWithUTLS
    if ($LASTEXITCODE -ne 0) { throw 'Standalone uTLS Reality constructor failed.' }
    foreach ($fixture in Get-ChildItem -Path (Join-Path $PSScriptRoot 'tests/*.ps1') -File) {
        & $fixture.FullName
    }
    & (Join-Path $PSScriptRoot 'verify-machine.ps1') -ArtifactOnly -ExpectedVersion $Version -BinDir $resolvedBin
    $guiDependencies = & go list -deps ./cmd/ferry
    if ($LASTEXITCODE -ne 0) { throw 'GUI dependency inspection failed.' }
    $forbidden = $guiDependencies | Where-Object { $_ -match '^github.com/sagernet/sing-box' -or $_ -match '^ferry/internal/core/' }
    if ($forbidden) { throw ('GUI imports the core: ' + ($forbidden -join ', ')) }
    Write-Host 'Tests passed; GUI does not link the sing-box core.'
} finally {
    foreach ($name in $previous.Keys) {
        if ($null -eq $previous[$name]) { Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue }
        else { [Environment]::SetEnvironmentVariable($name, $previous[$name]) }
    }
    Pop-Location
    if ($ownedConfig) { Remove-OwnedGateDirectory $ownedConfig $configParent }
}
