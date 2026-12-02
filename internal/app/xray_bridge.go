package app

import (
	"context"

	"ferry/internal/netmon"
	"ferry/internal/xraypin"
)

// InspectXrayBinary validates a local xray executable path and computes its
// SHA-256 checksum without executing the binary.
func (s *System) InspectXrayBinary(_ context.Context, path string) (xraypin.BinaryInfo, error) {
	return xraypin.InspectBinary(path)
}

// DHCPIntranetInfo discovers active private DHCP/VPN DNS servers and search
// suffixes on this machine for automatic intranet split-DNS.
func (s *System) DHCPIntranetInfo(_ context.Context) ([]netmon.DHCPIntranetInfo, error) {
	items, err := netmon.DiscoverDHCPIntranet()
	if err != nil {
		return []netmon.DHCPIntranetInfo{}, err
	}
	if items == nil {
		return []netmon.DHCPIntranetInfo{}, nil
	}
	return items, nil
}
