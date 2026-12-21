//go:build windows

package winapps

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ListRunning(query string) ([]RunningApp, error) {
	sessionID, err := currentSessionID()
	if err != nil {
		return []RunningApp{}, fmt.Errorf("get current Windows session: %w", err)
	}
	processes, err := enumerateProcesses(sessionID)
	if err != nil {
		return []RunningApp{}, fmt.Errorf("enumerate Windows processes: %w", err)
	}
	windows, err := collectWindowInfo()
	if err != nil {
		return []RunningApp{}, fmt.Errorf("enumerate visible windows: %w", err)
	}
	return buildRunningApps(processes, windows, query, readProductName), nil
}

func currentSessionID() (uint32, error) {
	var sessionID uint32
	err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &sessionID)
	return sessionID, err
}

func enumerateProcesses(sessionID uint32) ([]processRecord, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return []processRecord{}, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return []processRecord{}, nil
		}
		return []processRecord{}, err
	}
	return readProcessEntries(snapshot, entry, sessionID)
}

func readProcessEntries(snapshot windows.Handle, entry windows.ProcessEntry32, sessionID uint32) ([]processRecord, error) {
	processes := make([]processRecord, 0, 64)
	for {
		name := windows.UTF16ToString(entry.ExeFile[:])
		if process, ok := readProcessImage(entry.ProcessID, name, sessionID); ok {
			processes = append(processes, process)
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return processes, nil
			}
			return processes, err
		}
	}
}

func readProcessImage(pid uint32, name string, sessionID uint32) (processRecord, bool) {
	if pid == 0 || !belongsToSession(pid, sessionID) {
		return processRecord{}, false
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return processRecord{}, false
	}
	defer windows.CloseHandle(handle)
	path, err := queryProcessImage(handle)
	if err != nil || path == "" {
		return processRecord{}, false
	}
	return processRecord{PID: pid, Name: name, Path: path}, true
}

func belongsToSession(pid, expected uint32) bool {
	var sessionID uint32
	return windows.ProcessIdToSessionId(pid, &sessionID) == nil && sessionID == expected
}

func queryProcessImage(handle windows.Handle) (string, error) {
	path, err := processImageName(func(buffer []uint16, length *uint32) error {
		return windows.QueryFullProcessImageName(handle, 0, &buffer[0], length)
	})
	return strings.TrimSpace(path), err
}

type imageNameQuery func([]uint16, *uint32) error

func processImageName(query imageNameQuery) (name string, err error) {
	var initial [512]uint16
	name, err = queryImageNameBuffer(query, initial[:])
	if err == nil || err != windows.ERROR_INSUFFICIENT_BUFFER {
		return
	}
	for size := len(initial) * 2; size <= windows.MAX_LONG_PATH; size = min(size*2, windows.MAX_LONG_PATH) {
		buffer := make([]uint16, size)
		name, err = queryImageNameBuffer(query, buffer)
		if err == nil || err != windows.ERROR_INSUFFICIENT_BUFFER || size == windows.MAX_LONG_PATH {
			return
		}
	}
	return
}

func queryImageNameBuffer(query imageNameQuery, buffer []uint16) (name string, err error) {
	size := uint32(len(buffer))
	if err = query(buffer, &size); err != nil {
		return
	}
	if size > uint32(len(buffer)) {
		err = windows.ERROR_INSUFFICIENT_BUFFER
		return
	}
	name = windows.UTF16ToString(buffer[:size])
	return
}
