//go:build windows && !devtools

package main

import "github.com/wailsapp/wails/v3/pkg/application"

var leanBrowserArgs = []string{
	"--renderer-process-limit=1",
	"--disable-features=Translate,msHubApps,msEdgeSidebarV2,msWebOOUI,msPdfOOUI,SpareRendererForSitePerProcess",
}

// 正式构建：不读取 FERRY_DEVTOOLS_PORT，永远不打开 WebView2 调试端口。
func devToolsOptions() application.WindowsOptions {
	return application.WindowsOptions{
		DisableQuitOnLastWindowClosed: true,
		AdditionalBrowserArgs:         leanBrowserArgs,
	}
}
