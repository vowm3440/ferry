//go:build windows

package memctl

import "golang.org/x/sys/windows"

var procSetProcessWorkingSetSizeEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetProcessWorkingSetSizeEx")

func trimProcessWorkingSet() {
	const minusOne = ^uintptr(0)
	_, _, _ = procSetProcessWorkingSetSizeEx.Call(uintptr(windows.CurrentProcess()), minusOne, minusOne, 0)
}
