//go:build windows

package netmon

import (
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// DetectVirtualAdapters performs read-only enumeration of active Windows adapters
// and returns detected virtual adapter CIDRs (WSL, Hyper-V, Docker, Tailscale, ZeroTier, etc.).
func DetectVirtualAdapters() ([]VirtualAdapter, error) {
	adapters, err := fetchAdapterAddresses()
	if err != nil {
		return []VirtualAdapter{}, err
	}
	out := []VirtualAdapter{}
	for aa := adapters; aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp {
			continue
		}
		name := windows.UTF16PtrToString(aa.FriendlyName)
		desc := windows.UTF16PtrToString(aa.Description)
		category := ClassifyVirtualAdapter(name, desc)
		if category == "" {
			continue
		}
		cidrs := adapterUnicastCIDRs(aa)
		if len(cidrs) == 0 {
			continue
		}
		out = append(out, VirtualAdapter{Name: name, Description: desc, Category: category, CIDRs: cidrs})
	}
	return out, nil
}

func fetchAdapterAddresses() (*windows.IpAdapterAddresses, error) {
	flags := uint32(windows.GAA_FLAG_INCLUDE_PREFIX | windows.GAA_FLAG_INCLUDE_GATEWAYS)
	size := uint32(16384)
	for attempt := 0; attempt < 3; attempt++ {
		buf := make([]byte, size)
		ptr := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, ptr, &size)
		if err == nil {
			return ptr, nil
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			return nil, err
		}
	}
	return nil, windows.ERROR_BUFFER_OVERFLOW
}

func adapterUnicastCIDRs(aa *windows.IpAdapterAddresses) []string {
	cidrs := []string{}
	for ua := aa.FirstUnicastAddress; ua != nil; ua = ua.Next {
		addr, ok := sockaddrToAddr(ua.Address.Sockaddr)
		if !ok || addr.IsLoopback() || addr.IsLinkLocalUnicast() {
			continue
		}
		prefixLen := int(ua.OnLinkPrefixLength)
		if prefixLen <= 0 || prefixLen > addr.BitLen() {
			continue
		}
		cidrs = append(cidrs, netip.PrefixFrom(addr, prefixLen).Masked().String())
	}
	slices.Sort(cidrs)
	return slices.Compact(cidrs)
}

func adapterGateways(aa *windows.IpAdapterAddresses) []string {
	gateways := []string{}
	for gw := aa.FirstGatewayAddress; gw != nil; gw = gw.Next {
		addr, ok := sockaddrToAddr(gw.Address.Sockaddr)
		if !ok || addr.IsUnspecified() || addr.IsLoopback() {
			continue
		}
		gateways = append(gateways, addr.String())
	}
	slices.Sort(gateways)
	return slices.Compact(gateways)
}

func sockaddrToAddr(raw *syscall.RawSockaddrAny) (netip.Addr, bool) {
	if raw == nil {
		return netip.Addr{}, false
	}
	switch raw.Addr.Family {
	case windows.AF_INET:
		sa := (*syscall.RawSockaddrInet4)(unsafe.Pointer(raw))
		return netip.AddrFrom4(sa.Addr), true
	case windows.AF_INET6:
		sa := (*syscall.RawSockaddrInet6)(unsafe.Pointer(raw))
		return netip.AddrFrom16(sa.Addr), true
	default:
		return netip.Addr{}, false
	}
}

func isFerryTunAdapter(aa *windows.IpAdapterAddresses) bool {
	name := strings.ToLower(windows.UTF16PtrToString(aa.FriendlyName))
	desc := strings.ToLower(windows.UTF16PtrToString(aa.Description))
	return strings.Contains(name, "ferrytun") || strings.Contains(desc, "ferrytun")
}

// HasActiveTunAdapter reports whether the FerryTun virtual adapter is currently up.
// Returns true on transient enumeration errors to avoid spurious restart storms.
func HasActiveTunAdapter() bool {
	adapters, err := fetchAdapterAddresses()
	if err != nil {
		return true
	}
	for aa := adapters; aa != nil; aa = aa.Next {
		if aa.OperStatus == windows.IfOperStatusUp && isFerryTunAdapter(aa) {
			return true
		}
	}
	return false
}
