//go:build windows

package winapps

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const versionPathSeparator = "\\"

var (
	versionDLL              = windows.NewLazySystemDLL("version.dll")
	procGetFileVersionSizeW = versionDLL.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionW     = versionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValueW      = versionDLL.NewProc("VerQueryValueW")
)

type versionTranslation struct {
	language uint16
	codePage uint16
}

func readProductName(path string) string {
	filename, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	size, _, _ := procGetFileVersionSizeW.Call(uintptr(unsafe.Pointer(filename)), 0)
	if size == 0 {
		return ""
	}
	data := make([]byte, int(size))
	loaded, _, _ := procGetFileVersionW.Call(uintptr(unsafe.Pointer(filename)), 0, size, uintptr(unsafe.Pointer(&data[0])))
	if loaded == 0 {
		return ""
	}
	for _, translation := range versionTranslations(data) {
		if name := translatedProductName(data, translation); name != "" {
			runtime.KeepAlive(data)
			return name
		}
	}
	runtime.KeepAlive(data)
	return ""
}

func versionTranslations(data []byte) []versionTranslation {
	key := versionPathSeparator + "VarFileInfo" + versionPathSeparator + "Translation"
	translations := queryVersionValue(data, key)
	result := make([]versionTranslation, 0, 4)
	if translations.ok && translations.length >= 4 {
		values := unsafe.Slice((*uint16)(translations.pointer), int(translations.length/2))
		for i := 0; i+1 < len(values); i += 2 {
			result = appendTranslation(result, versionTranslation{language: values[i], codePage: values[i+1]})
		}
	}
	result = appendTranslation(result, versionTranslation{language: 0x0409, codePage: 0x04b0})
	result = appendTranslation(result, versionTranslation{language: 0x0804, codePage: 0x04b0})
	return result
}

func appendTranslation(list []versionTranslation, translation versionTranslation) []versionTranslation {
	if slices.Contains(list, translation) {
		return list
	}
	return append(list, translation)
}

func translatedProductName(data []byte, translation versionTranslation) string {
	for _, key := range []string{"ProductName", "FileDescription"} {
		path := fmt.Sprintf(versionPathSeparator+"StringFileInfo"+versionPathSeparator+"%04x%04x"+versionPathSeparator+"%s", translation.language, translation.codePage, key)
		if value := queryVersionString(data, path); value != "" {
			return value
		}
	}
	return ""
}

type versionValue struct {
	pointer unsafe.Pointer
	length  uint32
	ok      bool
}

func queryVersionValue(data []byte, key string) versionValue {
	query, err := windows.UTF16PtrFromString(key)
	if err != nil {
		return versionValue{}
	}
	var pointer unsafe.Pointer
	var length uint32
	result, _, _ := procVerQueryValueW.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(query)), uintptr(unsafe.Pointer(&pointer)), uintptr(unsafe.Pointer(&length)))
	runtime.KeepAlive(data)
	return versionValue{pointer: pointer, length: length, ok: result != 0 && pointer != nil}
}

func queryVersionString(data []byte, key string) string {
	value := queryVersionValue(data, key)
	if !value.ok || value.length == 0 {
		return ""
	}
	text := strings.TrimSpace(windows.UTF16PtrToString((*uint16)(value.pointer)))
	runtime.KeepAlive(data)
	return text
}
