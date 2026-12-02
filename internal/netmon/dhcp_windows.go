//go:build windows

package netmon

import (
	"net/netip"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
)

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

// DiscoverDHCPIntranet inspects active non-Ferry Windows adapters and returns
// private DHCP/VPN DNS servers paired with their adapter DNS suffixes.
func DiscoverDHCPIntranet() ([]DHCPIntranetInfo, error) {
	adapters, err := fetchAdapterAddresses()
	if err != nil {
		return []DHCPIntranetInfo{}, err
	}
	out := []DHCPIntranetInfo{}
	seenServer := map[string]bool{}
	for aa := adapters; aa != nil; aa = aa.Next {
		if aa.OperStatus != windows.IfOperStatusUp || aa.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			continue
		}
		name := windows.UTF16PtrToString(aa.FriendlyName)
		desc := windows.UTF16PtrToString(aa.Description)
		if strings.Contains(strings.ToLower(name+" "+desc), "ferrytun") {
			continue
		}
		suffixes := adapterDNSSuffixes(aa)
		if len(suffixes) == 0 {
			continue
		}
		serverIP := adapterPrivateDNS(aa)
		if serverIP == "" || seenServer[serverIP] {
			continue
		}
		seenServer[serverIP] = true
		out = append(out, DHCPIntranetInfo{
			Interface: name,
			ServerIP:  serverIP,
			Suffixes:  suffixes,
		})
		if len(out) >= 16 {
			break
		}
	}
	return out, nil
}

func adapterDNSSuffixes(aa *windows.IpAdapterAddresses) []string {
	out := []string{}
	if aa.DnsSuffix != nil {
		if s := normalizeDNSSuffix(windows.UTF16PtrToString(aa.DnsSuffix)); s != "" {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func normalizeDNSSuffix(raw string) string {
	s := strings.Trim(strings.ToLower(strings.TrimSpace(raw)), ".")
	if s == "" || len(s) > 253 || strings.ContainsAny(s, " \t\r\n/\\") {
		return ""
	}
	return s
}

func adapterPrivateDNS(aa *windows.IpAdapterAddresses) string {
	for dns := aa.FirstDnsServerAddress; dns != nil; dns = dns.Next {
		addr, ok := sockaddrToAddr(dns.Address.Sockaddr)
		if !ok || addr.IsLoopback() || addr.IsUnspecified() || addr.Zone() != "" || addr.Is4In6() {
			continue
		}
		if addr.IsPrivate() || cgnatPrefix.Contains(addr) {
			return addr.String()
		}
	}
	return ""
}
