function Assert-TunEndpoint($Service, $Adapter) {
    if ($Service.State -ne 'Running' -or [long]$Service.ProcessId -le 0) { throw 'FerryCore must already be running.' }
    $guid = [guid]::Empty
    if ($Adapter.Status -ne 'Up' -or [long]$Adapter.InterfaceIndex -le 0 -or
        -not [guid]::TryParse([string]$Adapter.InterfaceGuid, [ref]$guid) -or $guid -eq [guid]::Empty) {
        throw 'A live, identifiable FerryTun adapter is required.'
    }
}

function Assert-TunSample($Sample) {
    Assert-TunEndpoint $Sample.Service $Sample.Adapter
    $diagnostic = $Sample.Diagnostic
    $count = $diagnostic.restartCount
    if (($count -isnot [long] -and $count -isnot [int]) -or $count -lt 0 -or
        $diagnostic.coreInstanceId -isnot [string] -or [string]::IsNullOrWhiteSpace($diagnostic.coreInstanceId) -or
        [long]$diagnostic.servicePid -ne [long]$Sample.Service.ProcessId) {
        throw 'Missing or invalid service diagnostic, core instance ID, or explicit restart count.'
    }
}

function Assert-TunIdle($Before, $After) {
    Assert-TunSample $Before
    Assert-TunSample $After
    if ($Before.Service.ProcessId -ne $After.Service.ProcessId -or
        ([guid]$Before.Adapter.InterfaceGuid) -ne ([guid]$After.Adapter.InterfaceGuid) -or
        $Before.Adapter.InterfaceIndex -ne $After.Adapter.InterfaceIndex -or
        $Before.Diagnostic.coreInstanceId -cne $After.Diagnostic.coreInstanceId -or
        $Before.Diagnostic.restartCount -ne $After.Diagnostic.restartCount) {
        throw 'Service PID, active adapter identity, core instance or restart count changed during idle observation.'
    }
}

function Test-DiagnosticFlag([IO.Stream]$Stream, [string]$Flag) {
    $buffer = New-Object byte[] 65536
    $tail = ''
    $Stream.Position = 0
    while (($count = $Stream.Read($buffer, 0, $buffer.Length)) -gt 0) {
        $text = $tail + [Text.Encoding]::ASCII.GetString($buffer,0,$count)
        if ($text.Contains($Flag)) { return $true }
        $tail = $text.Substring([Math]::Max(0,$text.Length - $Flag.Length + 1))
    }
    return $false
}

function Read-TunDiagnostic([string]$Gui, [string]$Flag) {
    $info = [Diagnostics.ProcessStartInfo]::new($Gui, $Flag)
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.WindowStyle = 'Hidden'
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $proc = [Diagnostics.Process]::Start($info)
    try {
        $stdout = $proc.StandardOutput.ReadToEndAsync()
        $stderr = $proc.StandardError.ReadToEndAsync()
        if (-not $proc.WaitForExit(10000)) { throw 'Authorized GUI diagnostic timed out.' }
        if ($proc.ExitCode -ne 0) { throw ('Authorized GUI diagnostic failed. ' + $stderr.GetAwaiter().GetResult().Trim()) }
        return ($stdout.GetAwaiter().GetResult() | ConvertFrom-Json -ErrorAction Stop)
    } finally { $proc.Dispose() }
}

function Get-TunIdleSample([string]$Gui, [string]$Flag) {
    $service = Get-CimInstance Win32_Service -Filter "Name='FerryCore'"
    $adapter = @(Get-NetAdapter -Name 'FerryTun' -ErrorAction SilentlyContinue)
    if ($adapter.Count -ne 1) { throw 'Expected one active FerryTun adapter.' }
    Assert-TunEndpoint $service $adapter[0]
    $sample = [pscustomobject]@{
        Service = $service
        Adapter = $adapter[0]
        Diagnostic = Read-TunDiagnostic $Gui $Flag
    }
    Assert-TunSample $sample
    return $sample
}

function Invoke-TunIdleGate {
    $authFile = Join-Path ([Environment]::GetFolderPath('CommonApplicationData')) 'Ferry\service-client\auth.json'
    if (-not (Test-Path -LiteralPath $authFile -PathType Leaf)) {
        throw "Service auth file not found: $authFile. Launch Ferry and install/repair the FerryCore service first."
    }
    $auth = Get-Content -LiteralPath $authFile -Raw -ErrorAction Stop | ConvertFrom-Json
    $gui = [string]$auth.guiExePath
    if (-not [IO.Path]::IsPathRooted($gui) -or [IO.Path]::GetFileName($gui) -ine 'Ferry.exe' -or
        $auth.guiExeSha256 -notmatch '^[0-9a-fA-F]{64}$') { throw 'Missing authorized GUI identity.' }
    $flag = '--ferry-service-diagnostic-v1'
    $file = [IO.File]::Open($gui,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
    try {
        if ((Get-FileHash -InputStream $file -Algorithm SHA256).Hash -ine $auth.guiExeSha256) {
            throw "Installed service GUI hash mismatch for '$gui'. Launch the new Ferry.exe and click '修复服务' first."
        }
        if (-not (Test-DiagnosticFlag $file $flag)) {
            throw "Installed service GUI '$gui' is an older build without diagnostic capability ($flag). Launch the new Ferry.exe and click '修复服务' first."
        }
        $before = Get-TunIdleSample $gui $flag
        Start-Sleep -Seconds 10
        $after = Get-TunIdleSample $gui $flag
        Assert-TunIdle $before $after
        Write-Output ('[PASS] FerryCore PID {0}, FerryTun {1} ({2}), core instance {3}, restartCount {4} -> {5}, delta 0 over 10s.' -f
            $before.Service.ProcessId,$before.Adapter.InterfaceGuid,$before.Adapter.InterfaceIndex,$before.Diagnostic.coreInstanceId,
            $before.Diagnostic.restartCount,$after.Diagnostic.restartCount)
    } finally { $file.Dispose() }
}
