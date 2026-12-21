# Read-only WebView2 process and performance inventory.
function Get-BenchProcesses {
    Get-CimInstance Win32_Process -Property ProcessId,ParentProcessId,Name,ExecutablePath,CreationDate,CommandLine
}

function Select-BenchTarget($Processes, [int]$Requested, [string]$ExpectedExe) {
    $candidates = @($Processes | Where-Object {
        (!$Requested -or $_.ProcessId -eq $Requested) -and $_.Name -in 'Ferry.exe','Ferry-devtools.exe'
    })
    $matches = @($candidates | Where-Object {
        $_.ExecutablePath -and [IO.Path]::IsPathRooted($_.ExecutablePath) -and
        [IO.Path]::GetFileName($_.ExecutablePath) -ieq $_.Name -and $_.CreationDate -is [datetime] -and
        (!$ExpectedExe -or [IO.Path]::GetFullPath($ExpectedExe) -ieq [IO.Path]::GetFullPath($_.ExecutablePath))
    })
    if ($matches.Count -eq 1) { return $matches[0] }
    if ($candidates.Count -eq 1 -and !$candidates[0].ExecutablePath) {
        throw ("Found $($candidates[0].Name) (PID $($candidates[0].ProcessId)) but cannot read ExecutablePath. " +
               'If Ferry is running as Administrator, run PowerShell as Administrator or restart Ferry as a standard user.')
    }
    if ($candidates.Count -eq 0) {
        throw 'No running Ferry.exe / Ferry-devtools.exe process found. Launch Ferry first, or check -TargetPid / -ExpectedExe.'
    }
    throw 'Specify one identifiable Ferry GUI using -TargetPid and/or -ExpectedExe.'
}

function Assert-BenchOwner([string]$ExpectedSid, [string]$ReportedSid) {
    if ([string]::IsNullOrEmpty($ExpectedSid) -or $ExpectedSid -ne $ReportedSid) { throw 'Target GUI does not belong to the benchmark user.' }
}

function Assert-BenchIdentity($Target, $Current) {
    if (!$Current -or $Current.ProcessId -ne $Target.ProcessId -or $Current.CreationDate -ne $Target.CreationDate -or
        $Current.Name -ine $Target.Name -or $Current.ExecutablePath -ine $Target.ExecutablePath) { throw 'Ferry process identity changed.' }
}

function Get-OwnedWebViews($Processes, $Target) {
    $current = Select-BenchTarget $Processes $Target.ProcessId $Target.ExecutablePath
    Assert-BenchIdentity $Target $current
    $children = @{}
    foreach ($processRow in $Processes) { $children[[int]$processRow.ParentProcessId] += @($processRow) }
    $queue = [Collections.Generic.Queue[object]]::new()
    $seen = [Collections.Generic.HashSet[int]]::new()
    $queue.Enqueue($Target)
    [void]$seen.Add([int]$Target.ProcessId)
    while ($queue.Count) {
        $parent = $queue.Dequeue()
        foreach ($child in $children[[int]$parent.ProcessId]) {
            if ($child.Name -ine 'msedgewebview2.exe' -or $child.CreationDate -isnot [datetime] -or
                $child.CreationDate -lt $parent.CreationDate -or -not $seen.Add([int]$child.ProcessId)) { continue }
            if (!$child.ExecutablePath -or ![IO.Path]::IsPathRooted($child.ExecutablePath) -or [IO.Path]::GetFileName($child.ExecutablePath) -ine $child.Name) {
                throw 'Cannot identify WebView2 descendant image.'
            }
            # Renderer/utility children belong to the same runtime as their browser.
            if ($parent.ProcessId -ne $Target.ProcessId -and $child.ExecutablePath -ine $parent.ExecutablePath) { continue }
            $queue.Enqueue($child)
            $child
        }
    }
}

function Get-WebViewRole([string]$Command) {
    if ($Command -match '--type=renderer') {return 'Renderer'}
    if ($Command -match '--type=gpu-process') {return 'GPU'}
    if ($Command -match 'network\.mojom') {return 'Network service'}
    if ($Command -match 'storage\.mojom') {return 'Storage service'}
    if ($Command -match '--type=(\S+)') {return $Matches[1]}
    return 'Browser'
}

function Get-BenchMemory($Before, $After, $Counters) {
    $perf = @{}
    $ending = @{}
    foreach ($row in $Counters) { $perf[[int]$row.IDProcess] = $row }
    foreach ($row in $After) { $ending[[int]$row.ProcessId] = $row }
    $metrics = 'WorkingSetPrivate','WorkingSet','PrivateBytes'
    $result = [ordered]@{Count=@($Before).Count; Rows=@(); WorkingSetPrivate=[long]0; WorkingSet=[long]0; PrivateBytes=[long]0}
    foreach ($processRow in $Before) {
        $number = [int]$processRow.ProcessId
        $record = [ordered]@{ProcessId=$number; Role=Get-WebViewRole $processRow.CommandLine}
        $survivor = $ending[$number]
        $trusted = $survivor -and $survivor.CreationDate -eq $processRow.CreationDate -and $survivor.ExecutablePath -ieq $processRow.ExecutablePath
        foreach ($name in $metrics) {
            $row = $perf[$number]
            if ($trusted -and $row -and $null -ne $row.$name) {
                $record[$name] = [long]$row.$name
                if ($null -ne $result[$name]) { $result[$name] += $record[$name] }
            } else { $record[$name] = $null; $result[$name] = $null }
        }
        $result.Rows += [pscustomobject]$record
    }
    # A new renderer between snapshots also invalidates an aggregate.
    if (@($After | Where-Object { $_.ProcessId -notin @($Before | ForEach-Object ProcessId) }).Count) {
        foreach ($name in $metrics) { $result[$name] = $null }
    }
    return [pscustomobject]$result
}

function Get-BenchProcessMemory($ProcessRow, $Before, $After, $Counters) {
    $number = [int]$ProcessRow.ProcessId
    $starting = @($Before | Where-Object ProcessId -eq $number)
    $ending = @($After | Where-Object ProcessId -eq $number)
    $trusted = $false
    if ($starting.Count -eq 1 -and $ending.Count -eq 1) {
        $first = $starting[0]
        $last = $ending[0]
        $trusted = $first.CreationDate -eq $ProcessRow.CreationDate -and
            $last.CreationDate -eq $ProcessRow.CreationDate -and
            $first.Name -ieq $ProcessRow.Name -and $last.Name -ieq $ProcessRow.Name -and
            $first.ExecutablePath -ieq $ProcessRow.ExecutablePath -and $last.ExecutablePath -ieq $ProcessRow.ExecutablePath
    }
    $counterRows = @($Counters | Where-Object IDProcess -eq $number)
    $record = [ordered]@{ProcessId=$number; Name=$ProcessRow.Name; WorkingSetPrivate=$null; WorkingSet=$null; PrivateBytes=$null}
    if ($trusted -and $counterRows.Count -eq 1) {
        foreach ($name in 'WorkingSetPrivate','WorkingSet','PrivateBytes') {
            if ($null -ne $counterRows[0].$name) { $record[$name] = [long]$counterRows[0].$name }
        }
    }
    return [pscustomobject]$record
}

function Test-OwnedCdpListener($Listeners, $Tree) {
    $local = @($Listeners)
    if (!$local.Count) { return $false }
    $ids = @($Tree | ForEach-Object ProcessId)
    foreach ($binding in $local) {
        if ($binding.LocalAddress -notin '127.0.0.1','::1' -or $binding.OwningProcess -notin $ids) { return $false }
    }
    return @($local | Where-Object LocalAddress -eq '127.0.0.1').Count -gt 0
}

function Get-BenchPage($Target, [int]$Port, $Tree) {
    if (!$Port) { return $null }
    $before = @(Get-NetTCPConnection -State Listen -LocalPort $Port -ErrorAction SilentlyContinue)
    if (-not (Test-OwnedCdpListener $before $Tree)) { return $null }
    $response = & node (Join-Path $PSScriptRoot 'webview-cdp.mjs') $Port
    if ($LASTEXITCODE -ne 0 -or !$response) { return $null }
    $fresh = @(Get-OwnedWebViews @(Get-BenchProcesses) $Target)
    $after = @(Get-NetTCPConnection -State Listen -LocalPort $Port -ErrorAction SilentlyContinue)
    if (-not (Test-OwnedCdpListener $after $fresh)) { return $null }
    foreach ($listener in $before) {
        $old = $Tree | Where-Object ProcessId -eq $listener.OwningProcess
        $new = $fresh | Where-Object ProcessId -eq $listener.OwningProcess
        if (!$new -or $old.CreationDate -ne $new.CreationDate -or $listener.OwningProcess -notin $after.OwningProcess) { return $null }
    }
    return ($response | ConvertFrom-Json)
}

function Format-BenchMiB($Value) {
    if ($null -eq $Value) {return 'N/A'}
    return ([double]$Value / 1MB).ToString('0.00',[Globalization.CultureInfo]::InvariantCulture)
}

function Write-BenchSnapshot($Target, [string]$Label, [int]$Port, [string]$Condition = '') {
    if ($Condition) { $windowBefore = Get-BenchWindow $Target }
    if ($Condition -eq 'Cold') {
        $age = ([datetime]::UtcNow - $Target.CreationDate.ToUniversalTime()).TotalSeconds
        if ($age -lt 6 -or $age -gt 8) {throw 'Cold sample missed its T+6s window.'}
        $Label += (' at T+{0:N1}s' -f $age)
    }
    $processesBefore = @(Get-BenchProcesses)
    $tree = @(Get-OwnedWebViews $processesBefore $Target)
    $counters = @(Get-CimInstance Win32_PerfFormattedData_PerfProc_Process -ErrorAction SilentlyContinue)
    $processesAfter = @(Get-BenchProcesses)
    $after = @(Get-OwnedWebViews $processesAfter $Target)
    $mem = Get-BenchMemory $tree $after $counters
    $hostMemory = Get-BenchProcessMemory $Target $processesBefore $processesAfter $counters
    $coreProcesses = @($processesAfter | Where-Object {
        $_.ParentProcessId -eq $Target.ProcessId -and $_.Name -ieq 'ferry-core.exe' -and
        $_.CreationDate -is [datetime] -and $_.CreationDate -ge $Target.CreationDate -and
        $_.ExecutablePath -and [IO.Path]::IsPathRooted($_.ExecutablePath) -and
        [IO.Path]::GetFileName($_.ExecutablePath) -ieq $_.Name
    })
    $coreMemory = @($coreProcesses | ForEach-Object {
        Get-BenchProcessMemory $_ $processesBefore $processesAfter $counters
    })
    $webViewRoots = @($after | Where-Object ParentProcessId -eq $Target.ProcessId)
    $page = Get-BenchPage $Target $Port $after
    if ($Condition) {
        $windowAfter = Get-BenchWindow $Target
        if (!(Test-BenchCondition $Condition $windowBefore $page) -or !(Test-BenchCondition $Condition $windowAfter $page)) {
            throw "Cannot verify $Condition at sample time."
        }
    }
    "### $Label (GUI PID $($Target.ProcessId), $($mem.Count) WebView2 processes)"
    ''
    '| Role | PID | WorkingSetPrivate MiB | WorkingSet MiB | PrivateBytes MiB |'
    '|---|---:|---:|---:|---:|'
    foreach ($row in $mem.Rows) {
        '| {0} | {1} | {2} | {3} | {4} |' -f $row.Role,$row.ProcessId,(Format-BenchMiB $row.WorkingSetPrivate),(Format-BenchMiB $row.WorkingSet),(Format-BenchMiB $row.PrivateBytes)
    }
    $coverage = if ($null -in @($mem.WorkingSetPrivate,$mem.WorkingSet,$mem.PrivateBytes)) { 'Total (incomplete)' } else {'Total'}
    '| {0} | | {1} | {2} | {3} |' -f $coverage,(Format-BenchMiB $mem.WorkingSetPrivate),(Format-BenchMiB $mem.WorkingSet),(Format-BenchMiB $mem.PrivateBytes)
    'JSHeapUsedSize MiB: {0}' -f (Format-BenchMiB $page.heap)
    ''
    'Host process memory:'
    '| Process | PID | WorkingSetPrivate MiB | WorkingSet MiB | PrivateBytes MiB |'
    '|---|---:|---:|---:|---:|'
    '| {0} | {1} | {2} | {3} | {4} |' -f $hostMemory.Name,$hostMemory.ProcessId,(Format-BenchMiB $hostMemory.WorkingSetPrivate),(Format-BenchMiB $hostMemory.WorkingSet),(Format-BenchMiB $hostMemory.PrivateBytes)
    if ($coreMemory.Count) {
        foreach ($row in $coreMemory) {
            '| {0} | {1} | {2} | {3} | {4} |' -f $row.Name,$row.ProcessId,(Format-BenchMiB $row.WorkingSetPrivate),(Format-BenchMiB $row.WorkingSet),(Format-BenchMiB $row.PrivateBytes)
        }
    } else {
        'ferry-core.exe: not present as a direct child'
    }
    ''
    'WebView2 root process arguments:'
    if ($webViewRoots.Count) {
        foreach ($root in $webViewRoots) {
            $command = [string]$root.CommandLine
            $hasJsFlags = $command -match '(?i)(?:^|[\s"])--js-flags(?:=|\s|$)'
            $runtimeVersion = [IO.Path]::GetFileName([IO.Path]::GetDirectoryName([string]$root.ExecutablePath))
            if ($runtimeVersion -notmatch '^\d+\.\d+\.\d+\.\d+$') { $runtimeVersion = 'Unknown' }
            $userDataDir = 'N/A'
            if ($command -match '(?i)(?:^|\s)"--user-data-dir=([^"]*)"') {
                $userDataDir = $Matches[1]
            } elseif ($command -match '(?i)(?:^|\s)--user-data-dir=(?:"([^"]*)"|(\S+))') {
                if ($Matches[1]) { $userDataDir = $Matches[1] } else { $userDataDir = $Matches[2] }
            }
            'PID {0}: --js-flags present={1}; EdgeWebView Runtime={2}; UDF={3}' -f $root.ProcessId,$hasJsFlags,$runtimeVersion,$userDataDir
        }
    } else {
        'No WebView2 root process found.'
    }
    ''
}
