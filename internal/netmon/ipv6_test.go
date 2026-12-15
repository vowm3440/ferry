package netmon

import (
	"net"
	"testing"
)

func TestHasPublicIPv6AddrFiltersPrivateAndLinkLocal(t *testing.T) {
	parse := func(cidr string) net.Addr {
		ip, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		return &net.IPNet{IP: ip, Mask: n.Mask}
	}
	nonPublic := []net.Addr{
		parse("192.168.137.194/24"),
		parse("fe80::1/64"),
		parse("fdfe:dcba:9876::1/126"),
		parse("::1/128"),
	}
	if hasPublicIPv6Addr(nonPublic) {
		t.Fatal("non-public IPv6 addresses falsely detected as global IPv6")
	}
	withPublic := append(nonPublic, parse("240e:e9:6002::1/64"))
	if !hasPublicIPv6Addr(withPublic) {
		t.Fatal("global IPv6 address not detected")
	}
}
