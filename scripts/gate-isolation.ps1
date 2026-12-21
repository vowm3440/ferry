# Private working-tree copies for test.ps1, including local source edits.
function Test-UnderDirectory([string]$Path, [string]$Directory) {
    $prefix = [IO.Path]::GetFullPath($Directory).TrimEnd('\','/') + [IO.Path]::DirectorySeparatorChar
    return [IO.Path]::GetFullPath($Path).StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)
}

# Verify the immediate parent before handing an extended-length path to the no-follow remover.
function Remove-OwnedGateDirectory([string]$Path, [string]$ParentDirectory) {
    $full = [IO.Path]::GetFullPath($Path).TrimEnd('\','/')
    $parent = [IO.Path]::GetFullPath($ParentDirectory).TrimEnd('\','/')
    if ([IO.Path]::GetDirectoryName($full) -ine $parent -or !(Test-UnderDirectory $full $parent)) {
        throw 'Unexpected private gate cleanup path.'
    }
    $native = if ($full.StartsWith('\\')) { '\\?\UNC\' + $full.Substring(2) } else { '\\?\' + $full }
    try { $attributes = [IO.File]::GetAttributes($native) }
    catch [IO.FileNotFoundException] { return }
    catch [IO.DirectoryNotFoundException] { return }
    if (($attributes -band [IO.FileAttributes]::ReparsePoint) -or !($attributes -band [IO.FileAttributes]::Directory)) {
        throw 'Unexpected private gate cleanup root type.'
    }
    if (-not ('FerryGateCleanup' -as [type])) { Add-Type -Path (Join-Path $PSScriptRoot 'gate-cleanup.cs') }
    [FerryGateCleanup]::RemoveTree($native)
}

function Copy-GateFile([string]$Root, [string]$Source, [string]$Destination, [switch]$CreateNew) {
    if (-not (Test-UnderDirectory $Source $Root)) { throw 'Source path escaped the working tree.' }
    $item = Get-Item -LiteralPath $Source -Force
    if ($item.PSIsContainer) { return }
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Unexpected source reparse point: $Source" }
    for ($dir = $item.Directory; $dir -and $dir.FullName -ne $Root; $dir = $dir.Parent) {
        if ($dir.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Unexpected source reparse point: $Source" }
    }
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($Destination)) | Out-Null
    [IO.File]::Copy($Source, $Destination, !$CreateNew)
}

function Get-GateSourceFiles([string]$Root) {
    $info = [Diagnostics.ProcessStartInfo]::new()
    $info.FileName = 'git'
    $info.Arguments = 'ls-files -z -co --exclude-standard'
    $info.WorkingDirectory = $Root
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardOutput = $true
    $info.StandardOutputEncoding = [Text.Encoding]::UTF8
    $git = [Diagnostics.Process]::Start($info)
    try {
        $names = $git.StandardOutput.ReadToEnd()
        $git.WaitForExit()
        if ($git.ExitCode -ne 0) { throw 'Cannot enumerate isolated working-tree sources.' }
        return $names.Split([char]0, [StringSplitOptions]::RemoveEmptyEntries)
    } finally { $git.Dispose() }
}

function Copy-GateSource([string]$Root, [string]$Destination, [switch]$SkipFrontend) {
    $extensions = '.go','.cs','.mod','.sum','.svelte','.ts','.mjs','.js','.css','.html','.svg','.json','.txt','.md','.ico','.png','.manifest','.nsi','.yml','.yaml','.ps1','.ppx'
    foreach ($name in (Get-GateSourceFiles $Root)) {
        if ($name -match '(?:^|/)(?:\.git|\.keys|\.spike|bin|dist|node_modules|coverage[^/]*)(?:/|$)') { continue }
        if ($name -notmatch '^(?:(?:build|cmd|docs|frontend|internal|scripts|testdata|\.github)/|[^/]+$)') { continue }
        $bundledRuleSet = $name -cmatch '^internal/core/rulesets/bundled/[a-z0-9-]+.srs$'
        if (!$bundledRuleSet -and [IO.Path]::GetExtension($name) -notin $extensions -and $name -notin @('LICENSE','NOTICE','.gitignore','frontend/.npmrc')) { continue }
        $source = Join-Path $Root $name
        if (Test-Path -LiteralPath $source -PathType Leaf) { Copy-GateFile $Root $source (Join-Path $Destination $name) }
    }
    if ($SkipFrontend) { Copy-GateFrontend $Root $Destination }
}

function Copy-GateFrontend([string]$Root, [string]$Destination) {
    $dist = Join-Path $Root 'frontend/dist'
    if (-not (Test-Path -LiteralPath (Join-Path $dist 'index.html') -PathType Leaf)) {
        throw '-SkipFrontend requires a previously built frontend/dist/index.html.'
    }
    $pending = [Collections.Generic.Queue[string]]::new()
    $pending.Enqueue($dist)
    while ($pending.Count) {
        $dir = $pending.Dequeue()
        if ((Get-Item -LiteralPath $dir -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Unexpected frontend reparse point: $dir" }
        foreach ($item in Get-ChildItem -LiteralPath $dir -Force) {
            if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Unexpected frontend reparse point: $($item.Name)" }
            if ($item.PSIsContainer) { $pending.Enqueue($item.FullName); continue }
            if ($item.Extension -in @('.html','.js','.css','.svg','.woff','.woff2','.ttf','.png','.jpg','.jpeg','.webp','.ico','.json','.wasm')) {
                Copy-GateFile $Root $item.FullName (Join-Path $Destination $item.FullName.Substring($Root.Length + 1))
            }
        }
    }
}

# Pin each ancestor against renaming while publishing. Canonical NT paths also
# cover short file names and alternate drive letters pointing at the source.
function Initialize-GatePublication {
    if ('FerryGateOutput' -as [type]) { return }
    Add-Type -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using Microsoft.Win32.SafeHandles;

public static class FerryGateOutput {
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern SafeFileHandle CreateFile(string path, uint access, uint share, IntPtr sa, uint open, uint flags, IntPtr template);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern uint GetFinalPathNameByHandle(SafeFileHandle handle, StringBuilder path, uint size, uint flags);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool CreateDirectory(string path, IntPtr sa);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool MoveFileEx(string source, string destination, uint flags);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern bool CreateHardLink(string link, string existing, IntPtr sa);

    private static SafeFileHandle OpenDirectory(string path, bool follow) {
        const uint readAttributes = 0x80, backupSemantics = 0x02000000, openReparsePoint = 0x00200000;
        return CreateFile(path, readAttributes, 3, IntPtr.Zero, 3, backupSemantics | (follow ? 0 : openReparsePoint), IntPtr.Zero);
    }

    private static string FinalPath(SafeFileHandle directory) {
        var buffer = new StringBuilder(32768);
        uint size = GetFinalPathNameByHandle(directory, buffer, (uint)buffer.Capacity, 2); // VOLUME_NAME_NT
        if (size == 0 || size >= buffer.Capacity) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
        return buffer.ToString().TrimEnd('\\');
    }

    private static void RequireDirectory(string path) {
        var attributes = File.GetAttributes(path);
        if ((attributes & (FileAttributes.Directory | FileAttributes.ReparsePoint)) != FileAttributes.Directory) {
            throw new IOException("Expected a directory without reparse points: " + path);
        }
    }

    public static string PinOutside(string directory, string repository, bool create, List<SafeFileHandle> handles) {
        string source;
        using (var repo = OpenDirectory(repository, true)) {
            if (repo.IsInvalid) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
            source = FinalPath(repo);
        }
        var chain = new Stack<DirectoryInfo>();
        for (var info = new DirectoryInfo(directory); info != null; info = info.Parent) { chain.Push(info); }
        string final = "";
        foreach (var info in chain) {
            string path = info.FullName;
            var handle = OpenDirectory(path, false);
            if (handle.IsInvalid) {
                int error = Marshal.GetLastWin32Error();
                handle.Dispose();
                if (!create || (error != 2 && error != 3)) { throw new Win32Exception(error); }
                if (!CreateDirectory(path, IntPtr.Zero) && Marshal.GetLastWin32Error() != 183) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
                handle = OpenDirectory(path, false);
                if (handle.IsInvalid) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
            }
            handles.Add(handle);
            RequireDirectory(path);
            final = FinalPath(handle);
            if (final.Equals(source, StringComparison.OrdinalIgnoreCase) || final.StartsWith(source + "\\", StringComparison.OrdinalIgnoreCase)) {
                throw new IOException("Isolated test directories must be outside the source tree.");
            }
        }
        return final;
    }

    public static string MutexName(string canonicalPath) {
        using (var sha = SHA256.Create()) {
            return @"Global\FerryGatePublish-" + BitConverter.ToString(sha.ComputeHash(Encoding.UTF8.GetBytes(canonicalPath.ToUpperInvariant())));
        }
    }

    public static SafeFileHandle CreateStage(string path) {
        if (!CreateDirectory(path, IntPtr.Zero)) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
        var handle = OpenDirectory(path, false);
        if (handle.IsInvalid) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
        try { RequireDirectory(path); return handle; }
        catch { handle.Dispose(); throw; }
    }

    public static void BackUp(string path, string backup) {
        // Preserve file identity on NTFS. Volumes without hard links can still
        // publish a complete verified build and roll back its previous contents.
        if (!CreateHardLink(backup, path, IntPtr.Zero)) { File.Copy(path, backup); }
    }

    public static void PublishFile(string source, string destination, bool replace) {
        // Same-volume rename replaces the directory entry, never the contents of
        // another hard link. Omitting REPLACE_EXISTING also protects new entries.
        if (!MoveFileEx(source, destination, replace ? 9u : 8u)) { throw new Win32Exception(Marshal.GetLastWin32Error()); }
    }
}
'@
}

function Publish-GateArtifacts([string]$Bin, [string]$OutputDir, [string]$Root) {
    $handles = [Collections.Generic.List[Microsoft.Win32.SafeHandles.SafeFileHandle]]::new()
    $mutex = $null
    $locked = $false
    $stage = $null
    $stageHandle = $null
    $keepBackup = $false
    try {
        $canonical = [FerryGateOutput]::PinOutside($OutputDir, $Root, $true, $handles)
        $mutex = [Threading.Mutex]::new($false, [FerryGateOutput]::MutexName($canonical))
        try { $locked = $mutex.WaitOne(60000) } catch [Threading.AbandonedMutexException] { $locked = $true }
        if (!$locked) { throw 'Timed out waiting for the isolated artifact output directory.' }
        $candidate = Join-Path $OutputDir ('.ferry-publish-' + [guid]::NewGuid().ToString('N'))
        $stageHandle = [FerryGateOutput]::CreateStage($candidate)
        $stage = $candidate
        $names = 'Ferry.exe','ferry-core.exe','LICENSE','NOTICE'
        $existing = @{}
        foreach ($name in $names) {
            $source = Join-Path $Bin $name
            if (!(Test-Path -LiteralPath $source -PathType Leaf)) { throw "Missing private build artifact: $name" }
            Copy-GateFile $Bin $source (Join-Path $stage $name) -CreateNew
            $dest = Join-Path $OutputDir $name
            try { $attributes = [IO.File]::GetAttributes($dest) } catch [IO.FileNotFoundException] { continue }
            if ($attributes -band ([IO.FileAttributes]::Directory -bor [IO.FileAttributes]::ReparsePoint -bor [IO.FileAttributes]::Device)) {
                throw "Expected a regular artifact file: $dest"
            }
            [FerryGateOutput]::BackUp($dest, (Join-Path $stage ($name + '.previous')))
            $existing[$name] = $true
        }
        $published = [Collections.Generic.List[string]]::new()
        try {
            foreach ($name in $names) {
                [FerryGateOutput]::PublishFile((Join-Path $stage $name), (Join-Path $OutputDir $name), $existing.ContainsKey($name))
                $published.Add($name)
            }
        } catch {
            $original = $_
            try {
                foreach ($name in $published) {
                    $dest = Join-Path $OutputDir $name
                    if ($existing[$name]) { [FerryGateOutput]::PublishFile((Join-Path $stage ($name + '.previous')), $dest, $true) }
                    else { [IO.File]::Delete($dest) }
                }
            } catch { $keepBackup = $true; throw "Could not restore previous artifacts; retained recoverable files in $stage. $_" }
            throw $original
        }
    } finally {
        if ($stageHandle) { $stageHandle.Dispose() }
        try { if ($stage -and !$keepBackup) { Remove-OwnedGateDirectory $stage $OutputDir } }
        finally {
            if ($locked) { $mutex.ReleaseMutex() }
            if ($mutex) { $mutex.Dispose() }
            foreach ($handle in $handles) { $handle.Dispose() }
        }
    }
}

function Invoke-IsolatedGate([string]$Root, [string]$Version, [string]$OutputDir, [switch]$SkipFrontend, [switch]$SkipSmoke) {
    $savedGateTemp = [Environment]::GetEnvironmentVariable('TEMP')
    $savedGateTmp = [Environment]::GetEnvironmentVariable('TMP')
    $tempParent = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())
    $scratch = Join-Path $tempParent ('ferry-gate-' + [guid]::NewGuid().ToString('N'))
    if (Test-UnderDirectory $scratch $Root) { throw 'Point TEMP at a directory outside the source tree for -Isolated.' }
    if ($OutputDir) {
        $OutputDir = [IO.Path]::GetFullPath($OutputDir)
        if ($OutputDir -eq $Root -or (Test-UnderDirectory $OutputDir $Root)) { throw '-Isolated requires an external -BinDir.' }
    }
    Initialize-GatePublication
    $tempHandles = [Collections.Generic.List[Microsoft.Win32.SafeHandles.SafeFileHandle]]::new()
    $scratchHandle = $null
    try {
        [void][FerryGateOutput]::PinOutside($tempParent, $Root, $false, $tempHandles)
        $scratchHandle = [FerryGateOutput]::CreateStage($scratch)
        $src = Join-Path $scratch 'src'
        $bin = Join-Path $scratch 'bin'
        Copy-GateSource $Root $src -SkipFrontend:$SkipFrontend
        $env:TEMP = [IO.Directory]::CreateDirectory((Join-Path $scratch 'tmp')).FullName
        $env:TMP = $env:TEMP
        $env:FERRY_CONFIG_DIR = [IO.Directory]::CreateDirectory((Join-Path $scratch 'config')).FullName
        & (Join-Path $src 'scripts/test.ps1') -Version $Version -BinDir $bin -SkipFrontend:$SkipFrontend -SkipSmoke:$SkipSmoke
        if ($OutputDir) { Publish-GateArtifacts $bin $OutputDir $Root }
    } finally {
        if ($null -eq $savedGateTemp) { Remove-Item -LiteralPath Env:TEMP -ErrorAction SilentlyContinue } else { [Environment]::SetEnvironmentVariable('TEMP', $savedGateTemp) }
        if ($null -eq $savedGateTmp) { Remove-Item -LiteralPath Env:TMP -ErrorAction SilentlyContinue } else { [Environment]::SetEnvironmentVariable('TMP', $savedGateTmp) }
        try { if ($scratchHandle) { $scratchHandle.Dispose(); Remove-OwnedGateDirectory $scratch $tempParent } }
        finally { foreach ($handle in $tempHandles) { $handle.Dispose() } }
    }
}
