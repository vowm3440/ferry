param(
    [switch]$CheckTunExitClean,
    [string]$BaselineJson = '',
    [string]$AfterJson = '',
    [switch]$IsolatedVmConfirmed,
    [switch]$TestOwnedRuntime,
    [switch]$ReadOnlyHostCheck
)
$ErrorActionPreference = 'Stop'
$script:TunExitRoutePrefixes = @('0.0.0.0/1','128.0.0.0/1','::/1','8000::/1','172.19.0.0/30','fdfe:dcba:9876::/126')

function Test-FerryTunAdapter($Adapter) {
    return ([string]$Adapter.Name -ieq 'FerryTun' -or [string]$Adapter.InterfaceDescription -match '(?i)FerryTun')
}

function Get-TunStateSnapshot {
    $adapters = @()
    $indexes = @{}
    try {
        foreach ($adapter in @(Get-NetAdapter -IncludeHidden -ErrorAction SilentlyContinue | Where-Object { Test-FerryTunAdapter $_ })) {
            $guid = [string]$adapter.InterfaceGuid
            $index = [int]$adapter.ifIndex
            $adapters += [pscustomobject]@{
                Name = [string]$adapter.Name
                InterfaceGuid = $guid
                InterfaceIndex = $index
                InterfaceDescription = [string]$adapter.InterfaceDescription
                Status = [string]$adapter.Status
                MacAddress = [string]$adapter.MacAddress
            }
            $indexes[[string]$index] = $true
        }
    } catch { }

    $addresses = @()
    foreach ($address in @(Get-NetIPAddress -ErrorAction SilentlyContinue)) {
        if (-not $indexes.ContainsKey([string]$address.InterfaceIndex)) { continue }
        $addresses += [pscustomobject]@{
            InterfaceIndex = [int]$address.InterfaceIndex
            InterfaceAlias = [string]$address.InterfaceAlias
            AddressFamily = [string]$address.AddressFamily
            IPAddress = [string]$address.IPAddress
            PrefixLength = [int]$address.PrefixLength
            AddressState = [string]$address.AddressState
            PrefixOrigin = [string]$address.PrefixOrigin
        }
    }

    $routes = @()
    foreach ($family in @('IPv4','IPv6')) {
        foreach ($route in @(Get-NetRoute -AddressFamily $family -ErrorAction SilentlyContinue)) {
            $associated = $indexes.ContainsKey([string]$route.InterfaceIndex)
            $managed = $script:TunExitRoutePrefixes -contains [string]$route.DestinationPrefix
            if (-not $associated -and -not $managed) { continue }
            $routes += [pscustomobject]@{
                InterfaceIndex = [int]$route.InterfaceIndex
                InterfaceAlias = [string]$route.InterfaceAlias
                AddressFamily = [string]$route.AddressFamily
                DestinationPrefix = [string]$route.DestinationPrefix
                NextHop = [string]$route.NextHop
                RouteMetric = [int]$route.RouteMetric
                PolicyStore = [string]$route.PolicyStore
            }
        }
    }

    $dns = @()
    foreach ($entry in @(Get-DnsClientServerAddress -ErrorAction SilentlyContinue)) {
        if (-not $indexes.ContainsKey([string]$entry.InterfaceIndex)) { continue }
        foreach ($server in @($entry.ServerAddresses)) {
            if ([string]::IsNullOrWhiteSpace([string]$server)) { continue }
            $dns += [pscustomobject]@{
                InterfaceIndex = [int]$entry.InterfaceIndex
                InterfaceAlias = [string]$entry.InterfaceAlias
                AddressFamily = [string]$entry.AddressFamily
                ServerAddress = [string]$server
            }
        }
    }

    return [pscustomobject]@{
        SchemaVersion = 1
        CapturedAt = [DateTime]::UtcNow.ToString('o')
        Adapters = @($adapters)
        Addresses = @($addresses)
        Routes = @($routes)
        Dns = @($dns)
    }
}

function Get-TunItemKey([string]$Kind, $Item) {
    switch ($Kind) {
        'adapter' { return ('{0}|{1}|{2}' -f $Item.InterfaceGuid, $Item.InterfaceIndex, $Item.Name).ToLowerInvariant() }
        'address' { return ('{0}|{1}|{2}|{3}|{4}' -f $Item.InterfaceIndex, $Item.AddressFamily, $Item.IPAddress, $Item.PrefixLength, $Item.PrefixOrigin).ToLowerInvariant() }
        'route' { return ('{0}|{1}|{2}|{3}|{4}|{5}' -f $Item.InterfaceIndex, $Item.AddressFamily, $Item.DestinationPrefix, $Item.NextHop, $Item.RouteMetric, $Item.PolicyStore).ToLowerInvariant() }
        'dns' { return ('{0}|{1}|{2}' -f $Item.InterfaceIndex, $Item.AddressFamily, $Item.ServerAddress).ToLowerInvariant() }
    }
}

function Compare-TunExitClean($Baseline, $After) {
    if ($null -eq $Baseline -or $null -eq $After -or $Baseline.SchemaVersion -ne 1 -or $After.SchemaVersion -ne 1) {
        throw 'TUN snapshot schema must be version 1.'
    }
    $findings = [Collections.Generic.List[string]]::new()
    foreach ($adapter in @($After.Adapters | Where-Object { (Test-FerryTunAdapter $_) -and [string]$_.Status -ieq 'Up' })) {
        $findings.Add(('Up FerryTun adapter remains: {0} (ifIndex={1}, guid={2})' -f $adapter.Name, $adapter.InterfaceIndex, $adapter.InterfaceGuid))
    }
    foreach ($kind in @('Addresses','Routes','Dns')) {
        $collectionName = $kind
        $keyKind = switch ($kind) { 'Addresses' {'address'} 'Routes' {'route'} 'Dns' {'dns'} }
        $beforeKeys = @{}
        foreach ($item in @($Baseline.$collectionName)) { $beforeKeys[(Get-TunItemKey $keyKind $item)] = $true }
        foreach ($item in @($After.$collectionName)) {
            $key = Get-TunItemKey $keyKind $item
            if ($beforeKeys.ContainsKey($key)) { continue }
            if ($kind -eq 'Routes' -and $script:TunExitRoutePrefixes -notcontains [string]$item.DestinationPrefix -and [string]$item.InterfaceAlias -notmatch '(?i)FerryTun') { continue }
            if ($kind -eq 'Addresses' -and [string]$item.InterfaceAlias -notmatch '(?i)FerryTun') { continue }
            if ($kind -eq 'Dns' -and [string]$item.InterfaceAlias -notmatch '(?i)FerryTun') { continue }
            switch ($kind) {
                'Addresses' { $findings.Add(('New FerryTun address remains: {0}/{1} on ifIndex={2}' -f $item.IPAddress, $item.PrefixLength, $item.InterfaceIndex)) }
                'Routes' { $findings.Add(('New TUN route remains: {0} via {1} on ifIndex={2}' -f $item.DestinationPrefix, $item.NextHop, $item.InterfaceIndex)) }
                'Dns' { $findings.Add(('New FerryTun DNS server remains: {0} on ifIndex={1}' -f $item.ServerAddress, $item.InterfaceIndex)) }
            }
        }
    }
    return [pscustomobject]@{ Status = $(if ($findings.Count) { 'FAIL' } else { 'PASS' }); Findings = @($findings.ToArray()) }
}

function Assert-TunExitCleanExecutionAllowed(
    [bool]$IsolatedVmConfirmed,
    [string]$EnvironmentValue,
    [bool]$RequiresDestructiveAction,
    [bool]$ExternalCoreRunning,
    [bool]$ExternalFerryTunUp,
    [bool]$TestOwnedRuntime
) {
    if (-not $RequiresDestructiveAction) { return }
    if (-not $IsolatedVmConfirmed -or $EnvironmentValue -ne '1') {
        throw 'Refusing TUN start/stop: confirm a rollback-capable isolated VM with -IsolatedVmConfirmed and FERRY_ISOLATED_VM=1.'
    }
    if (($ExternalCoreRunning -or $ExternalFerryTunUp) -and -not $TestOwnedRuntime) {
        throw 'Refusing TUN start/stop: an external FerryCore service or FerryTun adapter is active.'
    }
}

function Assert-TunExitCleanVmContext([bool]$IsolatedVmConfirmed, [string]$EnvironmentValue, [bool]$TestOwnedRuntime) {
    Assert-TunExitCleanExecutionAllowed -IsolatedVmConfirmed $IsolatedVmConfirmed -EnvironmentValue $EnvironmentValue -RequiresDestructiveAction $true -ExternalCoreRunning $false -ExternalFerryTunUp $false -TestOwnedRuntime $TestOwnedRuntime
    $service = Get-CimInstance Win32_Service -Filter "Name='FerryCore'" -ErrorAction SilentlyContinue
    $coreRunning = $service -and [string]$service.State -eq 'Running'
    $tunUp = @(Get-NetAdapter -Name 'FerryTun' -IncludeHidden -ErrorAction SilentlyContinue | Where-Object { [string]$_.Status -ieq 'Up' }).Count -gt 0
    Assert-TunExitCleanExecutionAllowed -IsolatedVmConfirmed $IsolatedVmConfirmed -EnvironmentValue $EnvironmentValue -RequiresDestructiveAction $true -ExternalCoreRunning ([bool]$coreRunning) -ExternalFerryTunUp ([bool]$tunUp) -TestOwnedRuntime $TestOwnedRuntime
}

function Read-TunSnapshot([string]$Path) {
    return (Get-Content -LiteralPath $Path -Raw -ErrorAction Stop | ConvertFrom-Json -ErrorAction Stop)
}

function Write-TunSnapshotNew([string]$Path, $Snapshot) {
    $full = [IO.Path]::GetFullPath($Path)
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($full)) | Out-Null
    $json = ConvertTo-Json -InputObject $Snapshot -Depth 30
    $stream = [IO.File]::Open($full, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::Read)
    try {
        $bytes = [Text.UTF8Encoding]::new($false).GetBytes($json)
        $stream.Write($bytes, 0, $bytes.Length)
        $stream.Flush()
    } finally { $stream.Dispose() }
}

if ($CheckTunExitClean) {
    if ($ReadOnlyHostCheck) {
        $snapshot = Get-TunStateSnapshot
        $service = Get-Service -Name 'FerryCore' -ErrorAction SilentlyContinue
        $serviceState = if ($service) { [string]$service.Status } else { 'NotInstalled' }
        Write-Output ([pscustomobject]@{ Status = 'SKIP'; ServiceState = $serviceState; Snapshot = $snapshot; Notes = 'Read-only host sample; no baseline comparison or system changes were performed.' })
        return
    }
    $hasBaseline = -not [string]::IsNullOrWhiteSpace($BaselineJson)
    $hasAfter = -not [string]::IsNullOrWhiteSpace($AfterJson)
    if ($hasAfter -and -not $hasBaseline) { throw 'Supply -BaselineJson as well as -AfterJson; a baseline must precede the test-owned VM run.' }
    if (-not $hasBaseline -and -not $hasAfter) {
        Assert-TunExitCleanVmContext ([bool]$IsolatedVmConfirmed) ([string]$env:FERRY_ISOLATED_VM) ([bool]$TestOwnedRuntime)
        throw 'No automated start/stop is performed. Capture VM-owned baseline/after snapshots and compare both existing JSON files.'
    }
    $baselineExists = $hasBaseline -and (Test-Path -LiteralPath $BaselineJson -PathType Leaf)
    $afterExists = $hasAfter -and (Test-Path -LiteralPath $AfterJson -PathType Leaf)
    if ($hasBaseline -and $hasAfter -and $baselineExists -and $afterExists) {
        $result = Compare-TunExitClean (Read-TunSnapshot $BaselineJson) (Read-TunSnapshot $AfterJson)
        foreach ($finding in $result.Findings) { Write-Host ('[FAIL] ' + $finding) }
        if ($result.Status -eq 'FAIL') { throw 'TUN exit-clean comparison failed; no routes or adapters were changed.' }
        Write-Host '[PASS] TUN exit-clean comparison found no new residual state.'
        Write-Output $result
        return
    }
    if ($hasBaseline -and $hasAfter -and -not $baselineExists -and -not $afterExists) {
        throw 'Both snapshot paths are new; capture a baseline first, then capture the after snapshot after exiting TUN.'
    }
    if ($hasBaseline -and -not $hasAfter -and $baselineExists) { throw 'The baseline file already exists; also supply a new -AfterJson path to compare.' }
    Assert-TunExitCleanVmContext ([bool]$IsolatedVmConfirmed) ([string]$env:FERRY_ISOLATED_VM) ([bool]$TestOwnedRuntime)
    if ($baselineExists) {
        $capturePath = $AfterJson
        $captureKind = 'after'
    } else {
        $capturePath = $BaselineJson
        $captureKind = 'baseline'
    }
    Write-TunSnapshotNew $capturePath (Get-TunStateSnapshot)
    Write-Host (('[CAPTURED] {0} snapshot: {1}' -f $captureKind, [IO.Path]::GetFullPath($capturePath)))
    if ($baselineExists -or $afterExists) {
        $result = Compare-TunExitClean (Read-TunSnapshot $BaselineJson) (Read-TunSnapshot $AfterJson)
        foreach ($finding in $result.Findings) { Write-Host ('[FAIL] ' + $finding) }
        if ($result.Status -eq 'FAIL') { throw 'TUN exit-clean comparison failed; no routes or adapters were changed.' }
        Write-Host '[PASS] TUN exit-clean comparison found no new residual state.'
        Write-Output $result
        return
    }
    Write-Output ([pscustomobject]@{ Status = 'CAPTURED'; Snapshot = [IO.Path]::GetFullPath($capturePath); Notes = 'Capture only; run the comparison after the VM-owned TUN process exits.' })
}
