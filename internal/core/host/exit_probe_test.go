package host

import "testing"

func TestParseExitPayloadIPWhoAndIPSB(t *testing.T) {
	ipwho := []byte(`{"ip":"203.0.113.42","success":true,"country":"Japan","country_code":"JP","region":"Tokyo","city":"Shibuya","connection":{"asn":24940,"org":"Hetzner","isp":"Hetzner Online GmbH"}}`)
	info, err := parseExitPayload(ipwho, "n-1", "ipwho.is", 142)
	if err != nil {
		t.Fatalf("parse ipwho.is: %v", err)
	}
	if info.IP != "203.0.113.42" || info.CountryCode != "JP" || info.ASN != "AS24940" || info.Org != "Hetzner Online GmbH" || info.LatencyMs != 142 {
		t.Fatalf("unexpected ipwho info: %+v", info)
	}

	ipsb := []byte(`{"ip":"198.51.100.7","country":"United States","country_code":"US","region":"California","city":"Los Angeles","asn":13335,"organization":"Cloudflare, Inc."}`)
	info2, err := parseExitPayload(ipsb, "n-2", "ip.sb", 88)
	if err != nil {
		t.Fatalf("parse ip.sb: %v", err)
	}
	if info2.IP != "198.51.100.7" || info2.ASN != "AS13335" || info2.Org != "Cloudflare, Inc." {
		t.Fatalf("unexpected ip.sb info: %+v", info2)
	}
}
