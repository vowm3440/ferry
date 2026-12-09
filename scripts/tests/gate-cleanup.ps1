$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '..\gate-isolation.ps1')

$parentDir = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\')
$box = Join-Path $parentDir ('ferry-cleanup-fixture-' + [guid]::NewGuid().ToString('N'))
$tree = Join-Path $box 'ferry-gate-tree'
$outside = Join-Path $box 'outside'
$marker = Join-Path $outside 'sentinel.txt'
try {
    [IO.Directory]::CreateDirectory($outside) | Out-Null
    [IO.File]::WriteAllText($marker,'keep')
    $deep = Join-Path $tree (('package-with-long-name\' * 18) + 'bin')
    $setup = "const fs=require('node:fs'),p=require('node:path');const [dir,root,out]=process.argv.slice(1);fs.mkdirSync(dir,{recursive:true});fs.writeFileSync(p.join(dir,'vite.CMD'),'deep');fs.symlinkSync(out,p.join(root,'dependency'),'junction');const marker=p.join(out,'sentinel.txt');fs.chmodSync(marker,0o444);fs.linkSync(marker,p.join(dir,'store-file'));"
    & node -e $setup $deep $tree $outside
    if ($LASTEXITCODE -ne 0) {throw 'Cannot construct deep npm tree fixture.'}
    if ($deep.Length -le 260) {throw 'Fixture did not cross MAX_PATH.'}
    # A failed prior delete can leave only a subset of the original tree.
    [IO.File]::WriteAllText((Join-Path $tree 'removed.txt'),'partial')
    [IO.File]::Delete((Join-Path $tree 'removed.txt'))
    Remove-OwnedGateDirectory $tree $box
    if ((Test-Path -LiteralPath $tree) -or [IO.File]::ReadAllText($marker) -cne 'keep') {throw 'Cleanup followed a junction or left a deep tree.'}
    if (!([IO.File]::GetAttributes($marker) -band [IO.FileAttributes]::ReadOnly)) {throw 'Cleanup modified attributes of an external hard link.'}
    Remove-OwnedGateDirectory $tree $box
    try { Remove-OwnedGateDirectory $outside $tree; throw 'Uncontained target accepted.' } catch {
        if ($_.Exception.Message -eq 'Uncontained target accepted.') {throw}
    }
    Write-Output 'Deep-path and out-of-tree junction cleanup fixture passed.'
} finally {
    if ([IO.Directory]::Exists($box)) { Remove-OwnedGateDirectory $box $parentDir }
}
