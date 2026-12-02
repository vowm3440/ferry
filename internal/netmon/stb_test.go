package netmon

import "testing"

func TestSelectBestPhysicalIfIndexPrefersLowestDefaultRouteMetric(t *testing.T) {
	candidates := []physicalRouteCandidate{
		{IfIndex: 12, EffectiveMetric: 55, HasDefaultRoute: true},
		{IfIndex: 7, EffectiveMetric: 25, HasDefaultRoute: true},
		{IfIndex: 3, EffectiveMetric: 5, HasDefaultRoute: false},
	}
	if got := selectBestPhysicalIfIndex(candidates); got != 7 {
		t.Fatalf("expected ifIndex 7, got %d", got)
	}
}

func TestClassifyVirtualAdapterIncludesEnterpriseVPNs(t *testing.T) {
	cases := []struct {
		name string
		desc string
		want string
	}{
		{"Ethernet 4", "Cisco AnyConnect Secure Mobility Client Virtual Miniport Adapter", "VPN"},
		{"Sangfor VPN", "Sangfor SSL VPN CSClient VNIC", "VPN"},
		{"EasyConnect", "EasyConnect Virtual Adapter", "VPN"},
		{"aTrust", "Sangfor aTrust Virtual NIC", "VPN"},
		{"Ethernet 5", "PANGP Virtual Ethernet Adapter #2", "VPN"},
		{"GlobalProtect", "Palo Alto GlobalProtect Adapter", "VPN"},
		{"FortiSSL", "Fortinet Virtual Ethernet Adapter (NDIS 6.30)", "VPN"},
		{"WLAN", "Intel(R) Wi-Fi 6E AX211 160MHz", ""},
		{"FerryTun", "FerryTun Wintun Adapter", ""},
	}
	for _, tc := range cases {
		if got := ClassifyVirtualAdapter(tc.name, tc.desc); got != tc.want {
			t.Fatalf("ClassifyVirtualAdapter(%q, %q) = %q, want %q", tc.name, tc.desc, got, tc.want)
		}
	}
}
