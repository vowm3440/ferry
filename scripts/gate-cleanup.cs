using System;
using System.ComponentModel;
using System.IO;
using System.Runtime.InteropServices;
using System.Threading;
using Microsoft.Win32.SafeHandles;

// Use extended-length paths throughout. File-system enumeration is restricted
// to one directory at a time so junctions are always treated as leaf entries.
public static class FerryGateCleanup {
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true, ExactSpelling = true)]
    private static extern bool RemoveDirectoryW(string path);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true, ExactSpelling = true)]
    private static extern bool DeleteFileW(string path);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true, ExactSpelling = true)]
    private static extern SafeFileHandle CreateFileW(string path, uint access, uint share, IntPtr security, uint creation, uint flags, IntPtr template);
    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool SetFileInformationByHandle(SafeFileHandle handle, int kind, ref uint value, uint size);

    public static void RemoveTree(string directory) {
        foreach (string child in Directory.EnumerateFileSystemEntries(directory)) {
            FileAttributes attributes;
            try { attributes = File.GetAttributes(child); }
            catch (FileNotFoundException) { continue; }
            catch (DirectoryNotFoundException) { continue; }

            bool isDirectory = (attributes & FileAttributes.Directory) != 0;
            bool isLink = (attributes & FileAttributes.ReparsePoint) != 0;
            if (isDirectory && !isLink) {
                RemoveTree(child);
            } else {
                RemoveLeaf(child, isDirectory);
            }
        }
        RemoveLeaf(directory, true);
    }

    private static void RemoveLeaf(string path, bool directory) {
        for (int attempt = 0; ; attempt++) {
            if (directory ? RemoveDirectoryW(path) : DeleteFileW(path)) { return; }
            int error = Marshal.GetLastWin32Error();
            if (error == 2 || error == 3) { return; }
            if (error == 5 && TryUnlinkReadOnly(path)) { return; }
            if (attempt == 4 || (error != 5 && error != 32 && error != 145)) {
                throw new IOException("Cannot remove private test entry: " + path, new Win32Exception(error));
            }
            Thread.Sleep(50 * (attempt + 1));
        }
    }

    // pnpm can hard-link a read-only package-store file into this tree. Remove
    // this link without making the shared file writable or opening a link target.
    private static bool TryUnlinkReadOnly(string path) {
        const uint deleteAccess = 0x10000, shareAll = 7, openExisting = 3;
        const uint openReparsePoint = 0x00200000, backupSemantics = 0x02000000;
        const int dispositionInfoEx = 21;
        uint disposition = 1 | 2 | 0x10; // DELETE | POSIX_SEMANTICS | IGNORE_READONLY_ATTRIBUTE
        using (SafeFileHandle handle = CreateFileW(path, deleteAccess, shareAll, IntPtr.Zero,
                openExisting, openReparsePoint | backupSemantics, IntPtr.Zero)) {
            return !handle.IsInvalid && SetFileInformationByHandle(handle, dispositionInfoEx, ref disposition, 4);
        }
    }
}
