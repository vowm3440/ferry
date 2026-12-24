param([switch]$NoDownload, [string]$SourceDirectory = '')
$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$bundleDirectory = Join-Path $projectRoot 'internal\core\rulesets\bundled'
$stageDirectory = Join-Path $bundleDirectory ('.sync-' + [guid]::NewGuid().ToString('N'))
$definitions = @(
    @{ ID = 'ads'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/category-ads-all.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'ads-annoyances'; URL = 'https://raw.githubusercontent.com/hagezi/dns-blocklists/main/adblock/native.winoffice.txt'; Project = 'hagezi/dns-blocklists'; License = 'MIT'; SourceFile = 'ads-annoyances.txt' },
    @{ ID = 'ads-cn'; URL = 'https://raw.githubusercontent.com/AdguardTeam/FiltersRegistry/master/filters/filter_224_Chinese/filter.txt'; Project = 'AdguardTeam/AdGuardFilters'; License = 'GPL-3.0'; SourceFile = 'ads-cn.txt' },
    @{ ID = 'ads-malware'; URL = 'https://raw.githubusercontent.com/uBlockOrigin/uAssets/master/filters/badware.txt'; Project = 'uBlockOrigin/uAssets'; License = 'GPL-3.0'; SourceFile = 'ads-malware.txt' },
    @{ ID = 'ads-privacy'; URL = 'https://raw.githubusercontent.com/uBlockOrigin/uAssets/master/filters/privacy.txt'; Project = 'uBlockOrigin/uAssets'; License = 'GPL-3.0'; SourceFile = 'ads-privacy.txt' },
    @{ ID = 'anthropic'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/anthropic.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'apple-cn'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/apple-cn.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'gemini'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/google-gemini.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'geoip-cn'; URL = 'https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs'; Project = 'SagerNet/sing-geoip'; License = 'GPL-3.0' },
    @{ ID = 'geoip-private'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/private.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'geosite-cn'; URL = 'https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs'; Project = 'SagerNet/sing-geosite'; License = 'GPL-3.0' },
    @{ ID = 'geosite-non-cn'; URL = 'https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-geolocation-!cn.srs'; Project = 'SagerNet/sing-geosite'; License = 'GPL-3.0' },
    @{ ID = 'github'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/github.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'google'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/google.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'openai'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/openai.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'perplexity'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/perplexity.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'steam-cn'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/steam@cn.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' },
    @{ ID = 'xai'; URL = 'https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/xai.srs'; Project = 'MetaCubeX/meta-rules-dat'; License = 'GPL-3.0' }
)
try {
    New-Item -ItemType Directory -Path $stageDirectory -Force | Out-Null
    $entries = [System.Collections.Generic.List[object]]::new()
    foreach ($definition in $definitions) {
        $destination = Join-Path $stageDirectory ($definition.ID + '.srs')
        if ($definition.SourceFile -and $SourceDirectory) {
            $source = Join-Path $SourceDirectory $definition.SourceFile
            Push-Location $projectRoot
            try {
                & go run ./scripts/compile-adlist $source $destination
                if ($LASTEXITCODE -ne 0) { throw "Could not compile $($definition.SourceFile)." }
            } finally { Pop-Location }
        } elseif ($definition.SourceFile -and -not $NoDownload) {
            $source = Join-Path $stageDirectory $definition.SourceFile
            Invoke-WebRequest -Uri $definition.URL -OutFile $source -UseBasicParsing
            Push-Location $projectRoot
            try {
                & go run ./scripts/compile-adlist $source $destination
                if ($LASTEXITCODE -ne 0) { throw "Could not compile $($definition.SourceFile)." }
            } finally { Pop-Location }
        } elseif ($NoDownload) {
            Copy-Item -LiteralPath (Join-Path $bundleDirectory ($definition.ID + '.srs')) -Destination $destination
        } else {
            Invoke-WebRequest -Uri $definition.URL -OutFile $destination -UseBasicParsing
        }
        $bytes = [System.IO.File]::ReadAllBytes($destination)
        if ($bytes.Length -lt 5 -or [System.Text.Encoding]::ASCII.GetString($bytes, 0, 3) -ne 'SRS') {
            throw "Invalid SRS response for $($definition.ID)."
        }
        $hash = (Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash.ToLowerInvariant()
        $entries.Add([pscustomobject]@{
            id = $definition.ID
            url = $definition.URL
            sourceProject = $definition.Project
            sourceLicense = $definition.License
            sha256 = $hash
            sizeBytes = [int64]$bytes.Length
        })
    }
    if (-not $NoDownload -or $SourceDirectory) {
        foreach ($definition in $definitions) {
            Move-Item -LiteralPath (Join-Path $stageDirectory ($definition.ID + '.srs')) -Destination (Join-Path $bundleDirectory ($definition.ID + '.srs')) -Force
        }
    }
    $manifest = [pscustomobject]@{
        schemaVersion = 1
        licenseNotice = 'Rule data is redistributed under the source project license listed per entry. Preserve the corresponding upstream terms and this notice.'
        ruleSets = @($entries)
    } | ConvertTo-Json -Depth 5
    [System.IO.File]::WriteAllText((Join-Path $bundleDirectory 'manifest.json'), $manifest + [Environment]::NewLine, [System.Text.UTF8Encoding]::new($false))
    Write-Host "Updated bundled rule-set manifest for $($entries.Count) assets."
} finally {
    if (Test-Path -LiteralPath $stageDirectory) { Remove-Item -LiteralPath $stageDirectory -Recurse -Force }
}
