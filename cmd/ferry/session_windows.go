//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"ferry/internal/app"
	"ferry/internal/instance"
	"ferry/internal/store"
	"ferry/internal/sysproxy"
	"ferry/internal/userpaths"

	"golang.org/x/sys/windows"
)

func loadSession(remote app.Remote, handoff bool, configuredDir ...string) (*app.Session, error) {
	directory := ""
	if len(configuredDir) > 0 {
		directory = configuredDir[0]
	} else {
		var err error
		directory, err = resolveConfigDirectory()
		if err != nil {
			return nil, err
		}
	}
	proxy := sysproxy.NewWindows(store.New(filepath.Join(directory, "proxy-restore.dat")))
	var session *app.Session
	var err error
	storage := store.New(filepath.Join(directory, "state.dat"))
	if handoff {
		err = proxy.LoadForHandoff()
		if err == nil {
			session, err = app.NewPersistentSession(remote, storage)
		}
		if err == nil {
			session.SetProxyController(proxy)
		}
	} else {
		session, err = app.NewRecoveredSession(remote, storage, proxy)
	}
	if err != nil {
		return nil, err
	}
	session.SetDataDirs(directory, filepath.Join(directory, "logs"), nil)
	if exe, err := os.Executable(); err == nil {
		session.SetAutoStartController(app.NewWindowsAutoStart(exe))
		session.SetDeepLinkRegistrar(app.NewWindowsDeepLinkRegistrar(exe))
	}
	return session, nil
}

func resolveConfigDirectory() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", errors.New("无法确定应用安装位置")
	}
	knownFolder, _ := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, windows.KF_FLAG_DEFAULT)
	cacheDir, _ := os.UserCacheDir()
	homeDir, _ := os.UserHomeDir()
	local := userpaths.SelectLocalAppData(os.Getenv("LOCALAPPDATA"), knownFolder, cacheDir, homeDir)
	directory, err := userpaths.ResolveConfigDir(os.Getenv("FERRY_CONFIG_DIR"), executable, local, "")
	if err != nil {
		return "", errors.New("无法确定用户配置目录")
	}
	return directory, nil
}

func startupError(err error) {
	titleText := "Ferry — 无法加载配置"
	flags := uintptr(0x10)
	if errors.Is(err, instance.ErrRunning) {
		titleText = "Ferry"
		flags = 0x40
	}
	message, _ := windows.UTF16PtrFromString(err.Error())
	title, _ := windows.UTF16PtrFromString(titleText)
	messageBox := windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")
	messageBox.Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), flags)
}
