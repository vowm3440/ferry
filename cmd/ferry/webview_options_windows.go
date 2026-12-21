//go:build windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

var leanDisabledFeatures = []string{
	"Translate",
	"msHubApps",
	"msEdgeSidebarV2",
	"msWebOOUI",
	"msPdfOOUI",
	"SpareRendererForSitePerProcess",
	"BackForwardCache",
	"MediaRouter",
	"OptimizationHints",
	"AudioServiceOutOfProcess",
	"AutofillServerCommunication",
	"StorageServiceOutOfProcess",
	"Spellcheck",
	"WebPayments",
	"PasswordManager",
	"msEdgeCollections",
	"msEdgeShopping",
	"msEdgeWallet",
	"msEdgeWorkspaces",
	"PaintHolding",
}

var leanBrowserArgs = []string{
	"--renderer-process-limit=1",
	"--num-raster-threads=1",
	"--disk-cache-size=1048576",
	"--media-cache-size=1048576",
	"--disable-background-networking",
	"--disable-component-update",
	"--disable-sync",
	"--disable-domain-reliability",
	"--no-pings",
	"--disable-webgl",
	"--disable-webgl2",
	"--disable-3d-apis",
	"--disable-gpu-shader-disk-cache",
	"--disable-extensions",
	"--disable-speech-api",
	`--js-flags="--optimize-for-size --max-semi-space-size=2"`,
}

func baseWebviewOptions(userDataPath string) application.WindowsOptions {
	args := make([]string, len(leanBrowserArgs))
	copy(args, leanBrowserArgs)
	disabled := make([]string, len(leanDisabledFeatures))
	copy(disabled, leanDisabledFeatures)
	return application.WindowsOptions{
		DisableQuitOnLastWindowClosed: true,
		WebviewUserDataPath:           userDataPath,
		DisabledFeatures:              disabled,
		AdditionalBrowserArgs:         args,
	}
}
