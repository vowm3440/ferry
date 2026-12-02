//go:build windows

package uwp

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modFirewallAPI         = windows.NewLazySystemDLL("firewallapi.dll")
	procEnumAppContainers  = modFirewallAPI.NewProc("NetworkIsolationEnumAppContainers")
	procFreeAppContainers  = modFirewallAPI.NewProc("NetworkIsolationFreeAppContainers")
	procGetACConfig        = modFirewallAPI.NewProc("NetworkIsolationGetAppContainerConfig")
	procSetACConfig        = modFirewallAPI.NewProc("NetworkIsolationSetAppContainerConfig")
	modKernel32UWP         = windows.NewLazySystemDLL("kernel32.dll")
	procGetProcessHeap     = modKernel32UWP.NewProc("GetProcessHeap")
	procHeapFree           = modKernel32UWP.NewProc("HeapFree")
)

type acCapabilities struct {
	Count        uint32
	Capabilities uintptr
}

type acBinaries struct {
	Count    uint32
	Binaries uintptr
}

type inetFirewallAppContainer struct {
	AppContainerSid  *windows.SID
	UserSid          *windows.SID
	AppContainerName *uint16
	DisplayName      *uint16
	Description      *uint16
	Capabilities     acCapabilities
	Binaries         acBinaries
	WorkingDirectory *uint16
	PackageFullName  *uint16
}

// ListApps enumerates installed Windows UWP AppContainers with current loopback status.
func ListApps() ([]App, error) {
	if err := procEnumAppContainers.Find(); err != nil {
		return nil, errors.New("当前 Windows 版本不支持 UWP 回环豁免接口")
	}
	exemptSet, _ := loadExemptSIDs()
	var count uint32
	var rawPtr *inetFirewallAppContainer
	r1, _, _ := procEnumAppContainers.Call(0, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&rawPtr)))
	if r1 != 0 {
		return nil, errors.New("无法枚举系统 UWP 应用列表")
	}
	if rawPtr != nil {
		defer procFreeAppContainers.Call(uintptr(unsafe.Pointer(rawPtr)))
	}
	if count == 0 || rawPtr == nil {
		return []App{}, nil
	}
	items := unsafe.Slice(rawPtr, count)
	apps := make([]App, 0, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		if it.AppContainerSid == nil {
			continue
		}
		sidStr := it.AppContainerSid.String()
		if sidStr == "" || seen[sidStr] {
			continue
		}
		seen[sidStr] = true
		name := utf16PtrToString(it.AppContainerName)
		display := cleanDisplayName(utf16PtrToString(it.DisplayName), name)
		apps = append(apps, App{
			SID:         sidStr,
			Name:        name,
			DisplayName: display,
			Exempt:      exemptSet[sidStr],
			Common:      IsCommonSystemApp(name, display),
		})
	}
	SortApps(apps)
	return apps, nil
}

// SetLoopbackExemptions replaces the Windows UWP loopback exemption SID list.
func SetLoopbackExemptions(sids []string) error {
	if err := procSetACConfig.Find(); err != nil {
		return errors.New("当前 Windows 版本不支持 UWP 回环豁免接口")
	}
	entries := make([]windows.SIDAndAttributes, 0, len(sids))
	seen := map[string]bool{}
	for _, raw := range sids {
		text := strings.TrimSpace(raw)
		if text == "" || seen[text] {
			continue
		}
		sid, err := windows.StringToSid(text)
		if err != nil {
			return errors.New("包含无效的 UWP 应用 SID")
		}
		seen[text] = true
		entries = append(entries, windows.SIDAndAttributes{Sid: sid})
	}
	var ptr uintptr
	if len(entries) > 0 {
		ptr = uintptr(unsafe.Pointer(&entries[0]))
	}
	r1, _, _ := procSetACConfig.Call(uintptr(len(entries)), ptr)
	if r1 != 0 {
		if syscall.Errno(r1) == windows.ERROR_ACCESS_DENIED {
			return errors.New("修改 UWP 回环豁免需要管理员权限，请以管理员身份运行 Ferry 或改用 TUN 模式")
		}
		return errors.New("应用 UWP 回环豁免配置失败")
	}
	return nil
}

func loadExemptSIDs() (map[string]bool, error) {
	out := map[string]bool{}
	if err := procGetACConfig.Find(); err != nil {
		return out, err
	}
	var count uint32
	var rawPtr *windows.SIDAndAttributes
	r1, _, _ := procGetACConfig.Call(uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&rawPtr)))
	if r1 != 0 || rawPtr == nil {
		return out, nil
	}
	defer freeProcessHeap(unsafe.Pointer(rawPtr))
	entries := unsafe.Slice(rawPtr, count)
	for _, entry := range entries {
		if entry.Sid != nil {
			if s := entry.Sid.String(); s != "" {
				out[s] = true
			}
		}
	}
	return out, nil
}

func freeProcessHeap(ptr unsafe.Pointer) {
	if ptr == nil {
		return
	}
	heap, _, _ := procGetProcessHeap.Call()
	if heap != 0 {
		procHeapFree.Call(heap, 0, uintptr(ptr))
	}
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	return windows.UTF16PtrToString(p)
}

func cleanDisplayName(display, fallback string) string {
	display = strings.TrimSpace(display)
	if display == "" || strings.HasPrefix(display, "@{") || strings.HasPrefix(display, "ms-resource:") {
		return fallback
	}
	return display
}
