//go:build windows

package memctl

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const processPowerThrottling = 4

var (
	kernelPower = windows.NewLazySystemDLL("kernel32.dll")
	getPower    = kernelPower.NewProc("GetProcessInformation")
	setPower    = kernelPower.NewProc("SetProcessInformation")
)

type windowsProcesses struct{}

func NewWebViewTree() *webViewTree { return &webViewTree{os: windowsProcesses{}} }

func (windowsProcesses) tree() (ProcessEntry, []ProcessEntry) {
	root, _ := creationTime(windows.CurrentProcess())
	return ProcessEntry{PID: uint32(os.Getpid()), Created: root}, snapshotProcesses()
}

// Toolhelp's process entries omit creation times. Take a single kernel snapshot with both parent
// PID and creation time, then verify every opened process against that exact process incarnation.
func snapshotProcesses() []ProcessEntry {
	for size := uint32(256 << 10); size <= 64<<20; {
		buf := make([]byte, size)
		var used uint32
		err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), size, &used)
		if err == nil {
			return processEntries(buf[:min(used, size)])
		}
		if err != windows.STATUS_INFO_LENGTH_MISMATCH && err != windows.STATUS_BUFFER_TOO_SMALL {
			break
		}
		size = max(2*size, used)
	}
	return nil
}

func processEntries(buf []byte) []ProcessEntry {
	var result []ProcessEntry
	for len(buf) >= int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{})) {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[0]))
		result = append(result, ProcessEntry{uint32(p.UniqueProcessID), uint32(p.InheritedFromUniqueProcessID), p.ImageName.String(), p.CreateTime})
		if p.NextEntryOffset == 0 || uint64(p.NextEntryOffset) >= uint64(len(buf)) {
			break
		}
		buf = buf[p.NextEntryOffset:]
	}
	return result
}

type windowsProcess windows.Handle

func (windowsProcesses) open(pid uint32, power bool) webViewProcess {
	access := uint32(windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.PROCESS_SET_QUOTA)
	if power {
		access = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.PROCESS_SET_INFORMATION
	}
	h, err := windows.OpenProcess(access, false, pid)
	if err != nil {
		return nil
	}
	return windowsProcess(h)
}

func creationTime(h windows.Handle) (int64, bool) {
	var created, exit, kernel, user windows.Filetime
	err := windows.GetProcessTimes(h, &created, &exit, &kernel, &user)
	return int64(created.HighDateTime)<<32 | int64(created.LowDateTime), err == nil && exit == (windows.Filetime{})
}

func (p windowsProcess) identity() (ProcessEntry, bool) {
	h := windows.Handle(p)
	when, ok := creationTime(h)
	if !ok {
		return ProcessEntry{}, false
	}
	var info windows.PROCESS_BASIC_INFORMATION
	err := windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil)
	if err != nil {
		return ProcessEntry{}, false
	}
	var name [32768]uint16
	size := uint32(len(name))
	if windows.QueryFullProcessImageName(h, 0, &name[0], &size) != nil {
		return ProcessEntry{}, false
	}
	return ProcessEntry{uint32(info.UniqueProcessId), uint32(info.InheritedFromUniqueProcessId), filepath.Base(windows.UTF16ToString(name[:size])), when}, true
}

func (p windowsProcess) close() { _ = windows.CloseHandle(windows.Handle(p)) }
func (p windowsProcess) exited() bool {
	var created, exit, kernel, user windows.Filetime
	return windows.GetProcessTimes(windows.Handle(p), &created, &exit, &kernel, &user) == nil && exit != (windows.Filetime{})
}

func (p windowsProcess) trim() {
	const minusOne = ^uintptr(0)
	_, _, _ = procSetProcessWorkingSetSizeEx.Call(uintptr(p), minusOne, minusOne, 0)
}

func (p windowsProcess) readPower() (powerState, bool) {
	state := powerState{Version: 1}
	if getPower.Find() != nil {
		return state, false
	}
	ok, _, _ := getPower.Call(uintptr(p), processPowerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
	return state, ok != 0
}

func (p windowsProcess) writePower(state powerState) bool {
	if setPower.Find() != nil {
		return false
	}
	ok, _, _ := setPower.Call(uintptr(p), processPowerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
	return ok != 0
}
