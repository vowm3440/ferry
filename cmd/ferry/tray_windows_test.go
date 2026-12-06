//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestV100TrayTooltipAndTerminalProxyCommand(t *testing.T) {
	cmd := terminalProxyPowerShell(7890)
	for _, want := range []string{
		`$env:HTTP_PROXY="http://127.0.0.1:7890"`,
		`$env:HTTPS_PROXY="http://127.0.0.1:7890"`,
		`$env:ALL_PROXY="socks5://127.0.0.1:7890"`,
	} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("expected %s in %q", want, cmd)
		}
	}

	tipZh := trayTooltipText(traySnapshot{running: true, mode: "rule", tunOn: true, sysProxyOn: false, lang: "zh-CN"})
	if !strings.Contains(tipZh, "运行中") || !strings.Contains(tipZh, "TUN") {
		t.Fatalf("unexpected zh tooltip: %q", tipZh)
	}
	tipEn := trayTooltipText(traySnapshot{running: false, mode: "rule", lang: "en-US"})
	if !strings.Contains(tipEn, "Stopped") {
		t.Fatalf("unexpected en tooltip: %q", tipEn)
	}
}
