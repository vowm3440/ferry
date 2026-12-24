//go:build windows

package host

import "golang.org/x/sys/windows"

func flushDNSResolverCache() {
	proc := windows.NewLazySystemDLL("dnsapi.dll").NewProc("DnsFlushResolverCache")
	_, _, _ = proc.Call()
}
