//go:build windows

package netmon

import (
	"slices"
	"strings"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modWlanAPI         = windows.NewLazySystemDLL("wlanapi.dll")
	procWlanOpen       = modWlanAPI.NewProc("WlanOpenHandle")
	procWlanClose      = modWlanAPI.NewProc("WlanCloseHandle")
	procWlanEnumIfaces = modWlanAPI.NewProc("WlanEnumInterfaces")
	procWlanQueryIface = modWlanAPI.NewProc("WlanQueryInterface")
	procWlanFreeMemory = modWlanAPI.NewProc("WlanFreeMemory")

	modIphlpAPI          = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetBestInterface = modIphlpAPI.NewProc("GetBestInterface")
)

const (
	wlanIfaceStateConnected        = 1
	wlanIntfOpcodeCurrentConn      = 7
	wlanInterfaceInfoEntrySize     = 532
	wlanConnAttrSSIDLenOffset      = 520
	wlanConnAttrSSIDDataOffset     = 524
	wlanMaxSSIDLen                 = 32
	probeIPv4AddrNetworkByteOrder  = 0x08080808 // 8.8.8.8
)

// CurrentFingerprint reads the active Wi-Fi SSID (if connected) and default-route
// adapter subnets + gateways without sending any network packets.
func CurrentFingerprint() NetworkFingerprint {
	ssid := currentWifiSSID()
	subnets, gateways := defaultRouteNetwork()
	if subnets == nil {
		subnets = []string{}
	}
	if gateways == nil {
		gateways = []string{}
	}
	return NetworkFingerprint{
		SSID:     ssid,
		Subnets:  subnets,
		Gateways: gateways,
		Hash:     ComputeFingerprintHash(ssid, subnets, gateways),
	}
}

func currentWifiSSID() string {
	if err := modWlanAPI.Load(); err != nil {
		return ""
	}
	var negotiated uint32
	var handle windows.Handle
	r1, _, _ := procWlanOpen.Call(2, 0, uintptr(unsafe.Pointer(&negotiated)), uintptr(unsafe.Pointer(&handle)))
	if r1 != 0 || handle == 0 {
		return ""
	}
	defer procWlanClose.Call(uintptr(handle), 0)

	var listPtr unsafe.Pointer
	r1, _, _ = procWlanEnumIfaces.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&listPtr)))
	if r1 != 0 || listPtr == nil {
		return ""
	}
	defer procWlanFreeMemory.Call(uintptr(listPtr))

	count := *(*uint32)(listPtr)
	if count > 64 {
		count = 64
	}
	base := unsafe.Add(listPtr, 8)
	for i := uint32(0); i < count; i++ {
		entry := unsafe.Add(base, int(i)*wlanInterfaceInfoEntrySize)
		state := *(*uint32)(unsafe.Add(entry, 16+512))
		if state != wlanIfaceStateConnected {
			continue
		}
		if ssid := queryInterfaceSSID(handle, entry); ssid != "" {
			return ssid
		}
	}
	return ""
}

func queryInterfaceSSID(handle windows.Handle, guidPtr unsafe.Pointer) string {
	var dataSize uint32
	var dataPtr unsafe.Pointer
	r1, _, _ := procWlanQueryIface.Call(
		uintptr(handle), uintptr(guidPtr), wlanIntfOpcodeCurrentConn, 0,
		uintptr(unsafe.Pointer(&dataSize)), uintptr(unsafe.Pointer(&dataPtr)), 0,
	)
	if r1 != 0 || dataPtr == nil {
		return ""
	}
	defer procWlanFreeMemory.Call(uintptr(dataPtr))
	if dataSize < wlanConnAttrSSIDDataOffset+wlanMaxSSIDLen {
		return ""
	}
	ssidLen := *(*uint32)(unsafe.Add(dataPtr, wlanConnAttrSSIDLenOffset))
	if ssidLen == 0 || ssidLen > wlanMaxSSIDLen {
		return ""
	}
	raw := unsafe.Slice((*byte)(unsafe.Add(dataPtr, wlanConnAttrSSIDDataOffset)), int(ssidLen))
	text := strings.TrimSpace(string(raw))
	if !utf8.ValidString(text) {
		return ""
	}
	return text
}

func defaultRouteNetwork() ([]string, []string) {
	adapters, err := fetchAdapterAddresses()
	if err != nil {
		return nil, nil
	}
	bestIdx := bestIPv4InterfaceIndex()
	var fallback *windows.IpAdapterAddresses
	for aa := adapters; aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp || isFerryTunAdapter(aa) {
			continue
		}
		gws := adapterGateways(aa)
		if bestIdx != 0 && aa.IfIndex == bestIdx && len(gws) > 0 {
			return adapterUnicastCIDRs(aa), gws
		}
		if fallback == nil && len(gws) > 0 && ClassifyVirtualAdapter(windows.UTF16PtrToString(aa.FriendlyName), windows.UTF16PtrToString(aa.Description)) == "" {
			fallback = aa
		}
	}
	if fallback != nil {
		return adapterUnicastCIDRs(fallback), adapterGateways(fallback)
	}
	return collectAllActiveSubnets(adapters), nil
}

func bestIPv4InterfaceIndex() uint32 {
	var idx uint32
	r1, _, _ := procGetBestInterface.Call(uintptr(probeIPv4AddrNetworkByteOrder), uintptr(unsafe.Pointer(&idx)))
	if r1 != 0 {
		return 0
	}
	return idx
}

func collectAllActiveSubnets(adapters *windows.IpAdapterAddresses) []string {
	out := []string{}
	for aa := adapters; aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp || isFerryTunAdapter(aa) {
			continue
		}
		out = append(out, adapterUnicastCIDRs(aa)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
