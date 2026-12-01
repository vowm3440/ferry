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

	modIphlpAPI           = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetIpForwardTable = modIphlpAPI.NewProc("GetIpForwardTable")
)

// mibIPForwardRow matches the Win32 MIB_IPFORWARDROW layout (56 bytes on 32/64-bit).
type mibIPForwardRow struct {
	ForwardDest      uint32
	ForwardMask      uint32
	ForwardPolicy    uint32
	ForwardNextHop   uint32
	ForwardIfIndex   uint32
	ForwardType      uint32
	ForwardProto     uint32
	ForwardAge       uint32
	ForwardNextHopAS uint32
	ForwardMetric1   uint32
	ForwardMetric2   uint32
	ForwardMetric3   uint32
	ForwardMetric4   uint32
	ForwardMetric5   uint32
}

const (
	wlanIfaceStateConnected    = 1
	wlanIntfOpcodeCurrentConn  = 7
	wlanInterfaceInfoEntrySize = 532 // GUID (16) + Description[256] UTF-16 (512) + State (4)
	wlanInterfaceStateOffset   = 16 + 512
	wlanConnAttrSSIDLenOffset  = 520
	wlanConnAttrSSIDDataOffset = 524
	wlanMaxSSIDLen             = 32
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
		state := *(*uint32)(unsafe.Add(entry, wlanInterfaceStateOffset))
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
	if primary := bestPhysicalAdapter(adapters); primary != nil {
		return adapterUnicastCIDRs(primary), adapterGateways(primary)
	}
	return collectAllActiveSubnets(adapters), nil
}

func bestPhysicalAdapter(adapters *windows.IpAdapterAddresses) *windows.IpAdapterAddresses {
	routeMetrics := defaultIPv4RouteMetrics()
	byIndex := map[uint32]*windows.IpAdapterAddresses{}
	var candidates []physicalRouteCandidate
	for aa := adapters; aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp || isFerryTunAdapter(aa) {
			continue
		}
		if ClassifyVirtualAdapter(windows.UTF16PtrToString(aa.FriendlyName), windows.UTF16PtrToString(aa.Description)) != "" {
			continue
		}
		gws := adapterGateways(aa)
		routeMetric, hasRoute := routeMetrics[aa.IfIndex]
		if !hasRoute && len(gws) == 0 {
			continue
		}
		byIndex[aa.IfIndex] = aa
		candidates = append(candidates, physicalRouteCandidate{
			IfIndex:         aa.IfIndex,
			EffectiveMetric: uint64(routeMetric) + uint64(aa.Ipv4Metric),
			HasDefaultRoute: hasRoute,
		})
	}
	bestIdx := selectBestPhysicalIfIndex(candidates)
	if bestIdx == 0 {
		return nil
	}
	return byIndex[bestIdx]
}

func defaultIPv4RouteMetrics() map[uint32]uint32 {
	out := map[uint32]uint32{}
	var size uint32 = 4096
	for attempt := 0; attempt < 3; attempt++ {
		buf := make([]byte, size)
		r1, _, _ := procGetIpForwardTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0)
		if r1 == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if r1 != 0 || size < 4 {
			return out
		}
		count := *(*uint32)(unsafe.Pointer(&buf[0]))
		maxRows := (len(buf) - 4) / int(unsafe.Sizeof(mibIPForwardRow{}))
		if int(count) > maxRows {
			count = uint32(maxRows)
		}
		base := unsafe.Add(unsafe.Pointer(&buf[0]), 4)
		for i := uint32(0); i < count; i++ {
			row := (*mibIPForwardRow)(unsafe.Add(base, int(i)*int(unsafe.Sizeof(mibIPForwardRow{}))))
			if row.ForwardDest != 0 || row.ForwardMask != 0 {
				continue
			}
			if prev, exists := out[row.ForwardIfIndex]; !exists || row.ForwardMetric1 < prev {
				out[row.ForwardIfIndex] = row.ForwardMetric1
			}
		}
		return out
	}
	return out
}

// ListPhysicalLANInterfaces returns active non-virtual IPv4 interfaces ordered with
// the default physical route adapter first.
func ListPhysicalLANInterfaces() ([]LANInterface, error) {
	adapters, err := fetchAdapterAddresses()
	if err != nil {
		return []LANInterface{}, err
	}
	primary := bestPhysicalAdapter(adapters)
	out := []LANInterface{}
	for aa := adapters; aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp || isFerryTunAdapter(aa) {
			continue
		}
		name := windows.UTF16PtrToString(aa.FriendlyName)
		desc := windows.UTF16PtrToString(aa.Description)
		if ClassifyVirtualAdapter(name, desc) != "" {
			continue
		}
		for _, ip := range adapterIPv4Strings(aa) {
			out = append(out, LANInterface{Name: name, IP: ip, Primary: aa == primary})
		}
	}
	slices.SortFunc(out, compareLANInterfaces)
	return out, nil
}

func adapterIPv4Strings(aa *windows.IpAdapterAddresses) []string {
	var ips []string
	for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
		addr, ok := sockaddrToAddr(ua.Address.Sockaddr)
		if !ok || !addr.Is4() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() {
			continue
		}
		ips = append(ips, addr.String())
	}
	return ips
}

func compareLANInterfaces(a, b LANInterface) int {
	if a.Primary != b.Primary {
		if a.Primary {
			return -1
		}
		return 1
	}
	if pa, pb := lanIPPriority(a.IP), lanIPPriority(b.IP); pa != pb {
		return pa - pb
	}
	return strings.Compare(a.IP, b.IP)
}

func lanIPPriority(raw string) int {
	switch {
	case strings.HasPrefix(raw, "192.168."):
		return 0
	case strings.HasPrefix(raw, "10."):
		return 1
	case strings.HasPrefix(raw, "172."):
		return 2
	case strings.HasPrefix(raw, "100."):
		return 4
	default:
		return 3
	}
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
