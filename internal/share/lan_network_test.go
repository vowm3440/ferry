package share

import (
	"net/netip"
	"testing"
)

func TestPickBestFallbackAddressPrefersPrivateLANOverTunAndTailscale(t *testing.T) {
	addrs := []netip.Addr{
		netip.MustParseAddr("100.64.12.3"),
		netip.MustParseAddr("172.19.0.1"),
		netip.MustParseAddr("172.24.16.1"),
		netip.MustParseAddr("192.168.1.42"),
	}
	got, err := pickBestFallbackAddress(addrs)
	if err != nil {
		t.Fatal(err)
	}
	if got != "192.168.1.42" {
		t.Fatalf("expected 192.168.1.42, got %s", got)
	}
}
