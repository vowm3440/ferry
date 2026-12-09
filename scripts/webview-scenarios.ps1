# The operator supplies test traffic and performs the requested window transitions.
function Get-BenchWindow($Target) {
    if (-not ('FerryBenchWindow' -as [type])) {
        Add-Type @'
using System;
using System.Runtime.InteropServices;
public static class FerryBenchWindow {
    [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint pid);
}
'@
    }
    $p = [Diagnostics.Process]::GetProcessById([int]$Target.ProcessId)
    try {
        if ($p.Path -ine $Target.ExecutablePath -or
            [Math]::Abs(($p.StartTime.ToUniversalTime() - $Target.CreationDate.ToUniversalTime()).TotalMilliseconds) -gt 1) {
            throw 'Window process identity changed.'
        }
        $hwnd = $p.MainWindowHandle
        if ($hwnd -eq [IntPtr]::Zero -or -not [FerryBenchWindow]::IsWindowVisible($hwnd)) {return 'Tray'}
        if ([FerryBenchWindow]::IsIconic($hwnd)) {return 'Minimized'}
        $foregroundOwner = [uint32]0
        [void][FerryBenchWindow]::GetWindowThreadProcessId([FerryBenchWindow]::GetForegroundWindow(), [ref]$foregroundOwner)
        if ($foregroundOwner -eq $Target.ProcessId) {return 'Focused'}
        return 'Unfocused'
    } finally { $p.Dispose() }
}

function Test-BenchCondition([string]$Condition, [string]$Window, $Page) {
    switch ($Condition) {
        'Cold' {return $Window -eq 'Focused' -and $Page.ready -and $Page.page -eq 'overview' -and $Page.running -and $Page.connections -gt 0}
        'Unfocused' {return $Window -eq 'Unfocused' -and $Page.ready -and $Page.page -eq 'overview' -and $Page.running}
        'UnfocusedWindow' {return $Window -eq 'Unfocused'}
        'Connections' {return $Window -eq 'Focused' -and $Page.ready -and $Page.page -eq 'connections' -and $Page.running -and $Page.refreshing -and $Page.connections -eq 200}
        'Minimized' {return $Window -eq 'Minimized'}
        'Tray' {return $Window -eq 'Tray'}
        'Visible' {return $Window -in 'Focused','Unfocused'}
        'Restored' {return $Window -in 'Focused','Unfocused' -and $Page.ready}
        default {throw "Unknown scenario condition $Condition"}
    }
}

function Read-BenchCondition($Target, [int]$Port, [string]$Condition) {
    $window = Get-BenchWindow $Target
    $page = $null
    if ($Condition -in 'Cold','Unfocused','Connections','Restored' -and $window -in 'Focused','Unfocused') {
        $tree = @(Get-OwnedWebViews @(Get-BenchProcesses) $Target)
        $page = Get-BenchPage $Target $Port $tree
    }
    Test-BenchCondition $Condition $window $page
}

function Wait-BenchCondition($Target, [int]$Port, [string]$Condition, [double]$TimeoutSeconds) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    do {
        if (Read-BenchCondition $Target $Port $Condition) { return }
        Start-Sleep -Milliseconds 250
    } while ($clock.Elapsed.TotalSeconds -lt $TimeoutSeconds)
    throw "Timed out waiting for verified state $Condition."
}

function Confirm-BenchHold($Target, [int]$Port, [string]$Condition, [int]$Seconds) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    do {
        if (-not (Read-BenchCondition $Target $Port $Condition)) { throw "$Condition changed during the $($Seconds)s observation." }
        if ($clock.Elapsed.TotalSeconds -ge $Seconds) { return }
        Start-Sleep -Milliseconds 400
    } while ($true)
}

function Invoke-BenchScenario($Target, [int]$Port, [string]$Name, [int]$SetupSeconds) {
    if ($Name -eq 'Cold') {
        $age = ([datetime]::UtcNow - $Target.CreationDate.ToUniversalTime()).TotalSeconds
        if ($age -gt 8) { throw 'Cold sample missed T+6s. Start the observer before launching the isolated devtools GUI.' }
        if ($age -lt 6) { Start-Sleep -Milliseconds ([int][Math]::Ceiling(1000 * (6 - $age))) }
        Write-BenchSnapshot $Target 'Cold foreground overview' $Port 'Cold'
        return
    }
    $instruction = @{
        Unfocused='Leave the overview open and focus another window for 120 seconds.'
        Connections='Open Connections, resume updates, focus Ferry and keep exactly 200 test connections active for 60 seconds.'
        Minimized='Minimize Ferry to the taskbar and leave it there for five seconds.'
        Tray='Close the visible Ferry window to the tray.'
    }
    if ($Name -in 'Minimized','Tray') {
        Write-Host 'Start with the Ferry window visible.'
        Wait-BenchCondition $Target $Port 'Restored' $SetupSeconds
    }
    Write-Host $instruction[$Name]
    Wait-BenchCondition $Target $Port $Name $SetupSeconds
    $seconds = @{ Unfocused=120; Connections=60; Minimized=5; Tray=1 }[$Name]
    # During idle, polling the DOM itself would distort the observation. Verify
    # the overview at both endpoints and monitor native focus throughout.
    $hold = if ($Name -eq 'Unfocused') {'UnfocusedWindow'} else {$Name}
    Confirm-BenchHold $Target $Port $hold $seconds
    Write-BenchSnapshot $Target "$Name +$($seconds)s" $Port $Name
    if ($Name -in 'Minimized','Tray') {
        Write-Host 'Restore or reopen the Ferry window now.'
        Wait-BenchCondition $Target $Port 'Visible' $SetupSeconds
        $watch = [Diagnostics.Stopwatch]::StartNew()
        Wait-BenchCondition $Target $Port 'Restored' $SetupSeconds
        $elapsed = $watch.ElapsedMilliseconds
        Write-BenchSnapshot $Target "$Name reopened, visible window to verified page response $($elapsed)ms" $Port 'Restored'
    }
}
