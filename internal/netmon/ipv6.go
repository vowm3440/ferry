package netmon

import (
	"net"
	"net/netip"
	"strings"
)

// HasGlobalIPv6 checks active interfaces other than Ferry's own TUN adapter.
func HasGlobalIPv6() bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if strings.EqualFold(iface.Name, "FerryTun") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		if hasPublicIPv6Addr(addrs) {
			return true
		}
	}
	return false
}

func hasPublicIPv6Addr(addrs []net.Addr) bool {
	for _, raw := range addrs {
		ipNet, ok := raw.(*net.IPNet)
		if !ok {
			continue
		}
		addr, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		if addr.Is6() && addr.IsGlobalUnicast() && !addr.IsPrivate() {
			return true
		}
	}
	return false
}
