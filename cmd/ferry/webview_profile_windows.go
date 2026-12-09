//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"

	"ferry/internal/app"
)

type webViewProfile struct {
	path   string
	legacy bool
}

func desktopProfile(s *app.Session, exe string) webViewProfile {
	overridden := os.Getenv("FERRY_CONFIG_DIR") != "" || os.Getenv("FRONTEND_DEVSERVER_URL") != "" || os.Getenv("WEBVIEW2_USER_DATA_FOLDER") != "" || os.Getenv("FERRY_DEVTOOLS_PORT") != ""
	return selectWebViewProfile(s.ConfigDir(), os.Getenv("APPDATA"), filepath.Base(exe), overridden, s.LegacyBootPrefsRead())
}

func selectWebViewProfile(config, roaming, exe string, overridden, done bool) webViewProfile {
	next := webViewProfile{path: filepath.Join(config, "webview2")}
	if overridden || done || !filepath.IsAbs(roaming) || !strings.EqualFold(exe, "Ferry.exe") {
		return next
	}
	// Wails' historical default is AppData plus the executable basename; EBWebView is created
	// *under* that directory by the runtime. The virtual host remains http://wails.localhost.
	root := filepath.Join(roaming, exe)
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return next
	}
	if info, err := os.Lstat(filepath.Join(root, "EBWebView")); err != nil || !info.IsDir() {
		return next
	}
	return webViewProfile{path: root, legacy: true}
}
