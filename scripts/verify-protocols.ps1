param(
    [string]$BinDir = 'bin'
)
$ErrorActionPreference = 'Stop'

$expectedSHA256 = '00a61698ce8227aea6f6c0174ce3afbe9ab0ac4adead14968e32e170ede7d6bf'
$projectRoot = Split-Path -Parent $PSScriptRoot
$resolvedBin = if ([System.IO.Path]::IsPathRooted($BinDir)) { $BinDir } else { Join-Path $projectRoot $BinDir }
$omhyPath = Join-Path $resolvedBin 'oh-my-hysteria.exe'
$corePath = Join-Path $resolvedBin 'ferry-core.exe'

$previous = @{}
foreach ($name in 'FERRY_TEST_OMHY', 'FERRY_TEST_CORE', 'FERRY_REQUIRE_REAL_E2E', 'CGO_ENABLED') {
    $previous[$name] = [Environment]::GetEnvironmentVariable($name)
}

Push-Location -LiteralPath $projectRoot
try {
    if (-not (Test-Path -LiteralPath $omhyPath -PathType Leaf)) {
        throw "Missing oh-my-hysteria binary: $omhyPath"
    }
    $actualSHA256 = (Get-FileHash -LiteralPath $omhyPath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualSHA256 -ne $expectedSHA256) {
        throw "SHA-256 mismatch for ${omhyPath}: got $actualSHA256, expected $expectedSHA256"
    }
    Write-Host ("[PASS] Verified oh-my-hysteria.exe SHA-256: {0}" -f $actualSHA256)
    if (-not (Test-Path -LiteralPath $corePath -PathType Leaf)) {
        throw "Missing ferry-core binary: $corePath (build ferry-core.exe first)"
    }

    $env:FERRY_TEST_OMHY = $omhyPath
    $env:FERRY_TEST_CORE = $corePath
    $env:FERRY_REQUIRE_REAL_E2E = '1'
    $env:CGO_ENABLED = '0'

    $prevEAP = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    try {
        $lines = & go test -v -tags 'with_gvisor,with_quic,with_utls,with_clash_api,with_wireguard' -count=1 ./internal/core/host -run 'TestHysteria2RealE2E|TestOMHYRealE2E' 2>&1 | ForEach-Object {
            $text = $_.ToString()
            Write-Host $text
            $text
        }
        $exitCode = $LASTEXITCODE
    } finally {
        $ErrorActionPreference = $prevEAP
    }

    if ($exitCode -ne 0) {
        throw "Real protocol E2E tests failed with exit code $exitCode."
    }
    $joined = ($lines -join "`n")
    if ($joined -match '---\s+SKIP:' -or $joined -match '\[no test files\]' -or $joined -match 'no tests to run') {
        throw 'Real protocol E2E tests skipped or did not run.'
    }
    foreach ($suite in 'TestHysteria2RealE2E', 'TestOMHYRealE2E') {
        if ($joined -notmatch ('---\s+PASS:\s+' + [regex]::Escape($suite) + '\b')) {
            throw "Expected passing test suite not found in output: $suite"
        }
    }
    Write-Host '[PASS] All isolated native Hysteria2 and real oh-my-hysteria.exe E2E protocol tests passed.'
} finally {
    foreach ($name in $previous.Keys) {
        if ($null -eq $previous[$name]) {
            Remove-Item -LiteralPath "Env:$name" -ErrorAction SilentlyContinue
        } else {
            [Environment]::SetEnvironmentVariable($name, $previous[$name])
        }
    }
    Pop-Location
}
