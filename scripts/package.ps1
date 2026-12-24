param([string]$Version = '1.3.0', [string]$BinDir = 'bin', [string]$OutDir = 'dist', [switch]$SkipBuild, [switch]$SkipSmoke, [switch]$Force)
$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^\d+\.\d+\.\d+(?:-[A-Za-z0-9.-]+)?$') { throw 'Invalid package version.' }
$projectRoot = Split-Path -Parent $PSScriptRoot
$resolvedBin = if ([System.IO.Path]::IsPathRooted($BinDir)) { $BinDir } else { Join-Path $projectRoot $BinDir }
$resolvedOut = if ([System.IO.Path]::IsPathRooted($OutDir)) { [System.IO.Path]::GetFullPath($OutDir) } else { [System.IO.Path]::GetFullPath((Join-Path $projectRoot $OutDir)) }
$portableMarker = $null
function Assert-NoReparseAncestor([string]$Path) {
    $cursor = [IO.Path]::GetFullPath($Path)
    while (-not [string]::IsNullOrWhiteSpace($cursor)) {
        if (Test-Path -LiteralPath $cursor) {
            $item = Get-Item -LiteralPath $cursor -Force
            if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Package output crosses a reparse point: $cursor" }
        }
        $parent = [IO.Path]::GetDirectoryName($cursor)
        if ([string]::IsNullOrEmpty($parent) -or $parent -ieq $cursor) { break }
        $cursor = $parent
    }
}
Assert-NoReparseAncestor $resolvedOut
Push-Location -LiteralPath $projectRoot
try {
    if (-not $SkipBuild) {
        & (Join-Path $PSScriptRoot 'test.ps1') -Version $Version -BinDir $resolvedBin -SkipSmoke:$SkipSmoke
    }
    $guiExe = Join-Path $resolvedBin 'Ferry.exe'
    $coreExe = Join-Path $resolvedBin 'ferry-core.exe'
    $ruleSetTarget = Join-Path $resolvedBin 'rulesets'
    $bundledRuleSets = Join-Path $projectRoot 'internal\core\rulesets\bundled'
    $manifestPath = Join-Path $bundledRuleSets 'manifest.json'
    $manifest = Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json
    $expectedRuleSetIDs = @($manifest.ruleSets | ForEach-Object { [string]$_.id })
    if ($expectedRuleSetIDs.Count -eq 0 -or @($expectedRuleSetIDs | Sort-Object -Unique).Count -ne $expectedRuleSetIDs.Count) {
        throw 'Bundled rule-set manifest must contain unique IDs.'
    }
    function Test-RuleSetFilesMatchManifest($files, $expectedIDs) {
        $actualIDs = @($files | ForEach-Object { $_.BaseName })
        return $actualIDs.Count -eq $expectedIDs.Count -and @($expectedIDs | Where-Object { $_ -notin $actualIDs }).Count -eq 0
    }
    $packagedRuleSets = @(Get-ChildItem -LiteralPath $ruleSetTarget -Filter '*.srs' -File -ErrorAction SilentlyContinue)
    if (-not (Test-RuleSetFilesMatchManifest $packagedRuleSets $expectedRuleSetIDs)) {
        $sourceRuleSets = @(Get-ChildItem -LiteralPath $bundledRuleSets -Filter '*.srs' -File -ErrorAction SilentlyContinue)
        if (Test-RuleSetFilesMatchManifest $sourceRuleSets $expectedRuleSetIDs) {
            New-Item -ItemType Directory -Path $ruleSetTarget -Force | Out-Null
            foreach ($ruleSetFile in $sourceRuleSets) {
                Copy-Item -LiteralPath $ruleSetFile.FullName -Destination $ruleSetTarget -Force
            }
            $packagedRuleSets = @(Get-ChildItem -LiteralPath $ruleSetTarget -Filter '*.srs' -File -ErrorAction SilentlyContinue)
        }
    }
    if (-not (Test-RuleSetFilesMatchManifest $packagedRuleSets $expectedRuleSetIDs)) {
        throw "Packaged rule-set files do not match the manifest in $resolvedBin\rulesets."
    }
    foreach ($required in @($guiExe,$coreExe,'LICENSE','NOTICE','README.md')) {
        if (-not (Test-Path -LiteralPath $required -PathType Leaf)) { throw "Missing package input: $required" }
    }
    Add-Type -AssemblyName System.IO.Compression
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $outputDirectory = $resolvedOut
    New-Item -ItemType Directory -Path $outputDirectory -Force | Out-Null
    $binaryPath = Join-Path $outputDirectory "Ferry-$Version-windows-amd64.zip"
    $sourcePath = Join-Path $outputDirectory "Ferry-$Version-source.zip"
    $installerPath = Join-Path $outputDirectory "Ferry-$Version-windows-amd64-setup.exe"
    $sumsPath = Join-Path $outputDirectory "Ferry-$Version-SHA256SUMS.txt"
    foreach ($target in @($binaryPath,$sourcePath,$installerPath,$sumsPath)) {
        if (Test-Path -LiteralPath $target) {
            if ($Force) { Remove-Item -LiteralPath $target -Force }
            else { throw "Archive already exists; choose a new version or pass -Force: $target" }
        }
    }
    function Write-Archive([string]$destination, $entries) {
        $stream = [System.IO.File]::Open($destination, [System.IO.FileMode]::CreateNew)
        $archive = [System.IO.Compression.ZipArchive]::new($stream, [System.IO.Compression.ZipArchiveMode]::Create)
        try {
            foreach ($entry in $entries) {
                [System.IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, $entry.Path, $entry.Name, [System.IO.Compression.CompressionLevel]::Optimal) | Out-Null
            }
        } finally { $archive.Dispose(); $stream.Dispose() }
    }
    $binaryEntries = @(
        @{ Path = $guiExe; Name = 'Ferry.exe' },
        @{ Path = $coreExe; Name = 'ferry-core.exe' },
        @{ Path = (Join-Path $projectRoot 'LICENSE'); Name = 'LICENSE' },
        @{ Path = (Join-Path $projectRoot 'NOTICE'); Name = 'NOTICE' },
        @{ Path = (Join-Path $projectRoot 'README.md'); Name = 'README.md' }
    )
    $portableMarker = Join-Path ([System.IO.Path]::GetTempPath()) ('ferry-portable-marker-' + [guid]::NewGuid().ToString('N'))
    [System.IO.File]::WriteAllText($portableMarker, '', [System.Text.Encoding]::ASCII)
    $binaryEntries += @{ Path = $portableMarker; Name = '.portable' }
    $omhyExe = Join-Path $resolvedBin 'oh-my-hysteria.exe'
    if (Test-Path -LiteralPath $omhyExe -PathType Leaf) {
        $binaryEntries += @{ Path = $omhyExe; Name = 'oh-my-hysteria.exe' }
    }
    foreach ($ruleSetFile in $packagedRuleSets) {
        $binaryEntries += @{ Path = $ruleSetFile.FullName; Name = 'rulesets/' + $ruleSetFile.Name }
    }
    Write-Archive $binaryPath $binaryEntries
    $sourceEntries = [System.Collections.Generic.List[object]]::new()
    $sourceFiles = @('go.mod','go.sum','LICENSE','NOTICE','README.md','.gitignore','docs\ENGINEERING_RULES.md')
    $sourceRoots = @('build','cmd','internal','scripts','testdata','docs\plan','docs\presets','docs\research','docs\testing','frontend\src','frontend\tests','frontend\public')
    if (Test-Path -LiteralPath '.github') { $sourceRoots += '.github' }
    $sourceFiles += Get-ChildItem -LiteralPath frontend -File -Force | Select-Object -ExpandProperty FullName
    foreach ($sourceRoot in $sourceRoots) {
        $sourceFiles += Get-ChildItem -LiteralPath $sourceRoot -File -Recurse | Where-Object {
            $_.FullName -notmatch '[\\/](?:dist|\.keys)[\\/]' -and $_.Extension -notin @('.db','.exe','.tmp','.dat','.out','.key','.pem','.old','.syso')
        } | Select-Object -ExpandProperty FullName
    }
    foreach ($file in ($sourceFiles | Select-Object -Unique)) {
        $absolutePath = (Resolve-Path -LiteralPath $file).Path
        $relativePath = $absolutePath.Substring($projectRoot.Length + 1).Replace('\','/')
        $sourceEntries.Add(@{Path=$absolutePath;Name=$relativePath})
    }
    Write-Archive $sourcePath $sourceEntries
    $hashTargets = [System.Collections.Generic.List[string]]::new()
    $hashTargets.Add($binaryPath)
    $hashTargets.Add($sourcePath)

    $makensisExe = (Get-Command makensis -ErrorAction SilentlyContinue).Source
    if (-not $makensisExe) {
        $regDirs = @('HKLM:\SOFTWARE\NSIS','HKLM:\SOFTWARE\WOW6432Node\NSIS','HKCU:\Software\NSIS') |
            ForEach-Object { if (Test-Path $_) { (Get-ItemProperty $_).'(default)' } } |
            Where-Object { $_ }
        $candidates = @(
            "$env:ProgramFiles\NSIS\makensis.exe",
            "${env:ProgramFiles(x86)}\NSIS\makensis.exe",
            "D:\Program Files (x86)\NSIS\makensis.exe",
            "D:\Program Files\NSIS\makensis.exe",
            "$env:LOCALAPPDATA\Programs\NSIS\makensis.exe",
            "C:\ProgramData\chocolatey\bin\makensis.exe"
        ) + ($regDirs | ForEach-Object { Join-Path $_ 'makensis.exe' })
        $makensisExe = $candidates | Where-Object { Test-Path -LiteralPath $_ -PathType Leaf } | Select-Object -First 1
    }
    $installerScript = Join-Path $projectRoot 'build\installer.nsi'
    if ($makensisExe -and (Test-Path -LiteralPath $installerScript -PathType Leaf)) {
        & $makensisExe "/DVERSION=$Version" "/DBINDIR=$resolvedBin" "/DOUTFILE=$installerPath" $installerScript
        if ($LASTEXITCODE -ne 0) { throw 'NSIS installer build failed.' }
        $hashTargets.Add($installerPath)
    } else {
        Write-Host 'Note: makensis not found; skipped NSIS installer (portable zip and source zip generated).'
    }
    $hashLines = foreach ($file in $hashTargets) {
        $hash = Get-FileHash -LiteralPath $file -Algorithm SHA256
        '{0}  {1}' -f $hash.Hash.ToLowerInvariant(), [System.IO.Path]::GetFileName($file)
    }
    $hashLines | Set-Content -LiteralPath $sumsPath -Encoding ASCII
    Get-Item -LiteralPath $hashTargets | Select-Object Name,Length
} finally {
    if ($portableMarker) { Remove-Item -LiteralPath $portableMarker -Force -ErrorAction SilentlyContinue }
    Pop-Location
}
