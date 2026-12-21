package convert

import (
	"reflect"
	"strings"
	"testing"
)

func TestOMHYClientYAML(t *testing.T) {
	doc := "# upstream client\n" + "server: '[2001:db8::1]:9000-9010,443'\n" +
		"auth: 'p@ss: #example'\n" +
		"transport: {type: udp, udp: {minHopInterval: 10s, maxHopInterval: 40s}}\n" +
		"obfs: {type: gecko, gecko: {password: '001234', minPacketSize: 512, maxPacketSize: 1220}}\n" +
		"tls: {sni: edge.example.com, insecure: false, pinSHA256: '" + strings.Repeat("AB", 32) + "', mldsaCA: MAMCAQE=, requireMLDSA: true, ech: '" + hyECH + "'}\n" +
		"quic: {disableChromeParrot: true, disablePathMTUDiscovery: false, requirePQC: true, pqcGroup: X25519MLKEM768}\n" +
		"congestion: {type: bbr3, bbrProfile: conservative}\n" +
		"bandwidth: {up: 100 Mbps, down: 1 Gbps, disableLossCompensation: true}\n" +
		"fastOpen: false\nlazy: true\n"
	node, o := one(t, doc)
	want := map[string]any{
		"type": "oh-my-hysteria", "server": "2001:db8::1", "server_ports": []any{"9000:9010", "443:443"}, "password": "p@ss: #example",
		"hop_interval": "10s", "hop_interval_max": "40s",
		"obfs":                  map[string]any{"type": "gecko", "password": "001234", "min_packet_size": float64(512), "max_packet_size": float64(1220)},
		"tls":                   map[string]any{"enabled": true, "server_name": "edge.example.com", "insecure": false, "pin_sha256": strings.Repeat("ab", 32), "mldsa_ca": "MAMCAQE", "require_mldsa": true, "ech": hyECH},
		"disable_chrome_parrot": true, "disable_path_mtu_discovery": false, "require_pqc": true, "pqc_group": "X25519MLKEM768",
		"congestion": "bbr3", "bbr_profile": "conservative", "up_mbps": float64(100), "down_mbps": float64(1000), "disable_loss_compensation": true, "fast_open": false,
	}
	if !reflect.DeepEqual(o, want) || node.Tag != "[2001:db8::1]:9000" {
		t.Errorf("client options changed: %v", o)
	}
	checkOMHYRoundTrip(t, node, "singbox")
}

func TestOMHYClientYAMLVariants(t *testing.T) {
	for _, auth := range []string{"true", "False", "001234", "0xdead", "2026-12-15", "1e10", "foo:bar@edge#secret"} {
		_, o := one(t, "auth: "+auth+"\nserver: edge\nobfs: {type: gecko, gecko: {password: 000123}}")
		if o["server_port"] != float64(443) || o["password"] != auth || o["obfs"].(map[string]any)["password"] != "000123" {
			t.Error("scalar credentials changed")
		}
	}
	for _, tc := range []struct{ kind, options, query string }{
		{"blink", "fragmentation: false, maxPacketSize: 1300, paddingMax: 0, junkPackets: 0", "blink-fragmentation=0&blink-max-packet-size=1300&blink-padding-max=0&blink-junk-packets=0"},
		{"netfrontlite", "extraPorts: [8443,9443]", "netfrontlite-extra-ports=8443,9443"},
		{"carakan", "targetEntropy: 4.5", "carakan-target-entropy=4.5"},
	} {
		node, _ := one(t, "server: edge:443\nauth: pw\nobfs: {type: "+tc.kind+", "+tc.kind+": {password: "+omhySecret+", "+tc.options+"}}")
		fromURI, _ := one(t, "hy2://pw@edge:443?obfs="+tc.kind+"&obfs-password="+omhySecret+"&"+tc.query)
		if node.ID != fromURI.ID {
			t.Errorf("%s mapping differs between YAML and URI", tc.kind)
		}
		checkOMHYRoundTrip(t, node, "uri")
	}
	r, err := ParseText("server: edge:3000-4000\nauth: secret\ntransport: {udp: {hopInterval: 10s}}\ncongestion: {type: cubic, slowStart: hystart++}\nbandwidth: {up: 2000 kbps, down: 1 tbps}\nlazy: false")
	if err != nil || len(r.Nodes) != 1 || len(r.Warnings) == 0 {
		t.Fatal("lazy override should produce a warning", err)
	}
	o := outbound(t, r.Nodes[0])
	if o["hop_interval"] != "10s" || o["hop_interval_max"] != nil || o["slow_start"] != "hystart++" || o["up_mbps"] != float64(2) || o["down_mbps"] != float64(1000000) {
		t.Fatal("lost native config")
	}
}

func TestOMHYClientYAMLRejectsUnsafeOrAmbiguousSettings(t *testing.T) {
	for _, field := range []string{
		"ca: path", "tls: {ca: path}", "tls: {clientCertificate: path}", "tls: {clientKey: path}", "tls: {ech: /tmp/ech}", "tls: {ech: AAAA}", "tls: {insecure: true, mldsaCA: MAMCAQE}", "tls: {sni: one, sni: two}", "tls: {<<: {sni: ignored}, sni: override}", "tls: {pinSHA256: 1234}", "tls: null", "tls: {insecure: 'true'}", "quic: {sockopts: {bindInterface: eth0}}", "quic: {unknown: true}", "quic: {requirePQC: 'false'}", "mimic: {}", "realm: {}", "sockopts: {}", "tun: {}", "tcpForwarding: []", "udpForwarding: []", "tcpTProxy: {}", "udpTProxy: {}", "tcpRedirect: {}", "socks5: {}", "http: {}", "transport: {type: tcp}", "transport: {udp: {hopInterval: 10s, minHopInterval: 5s, maxHopInterval: 20s}}", "transport: {udp: {minHopInterval: 10s}}", "transport: {udp: {maxHopInterval: 10s}}", "transport: {udp: {hopInterval: 30s, unknown: true}}", "congestion: {type: bbr, slowStart: hystart++}", "bandwidth: {up: 256 kbps}", "bandwidth: {down: 18446744073709551615 gbps}", "lazy: 1", "unknown: true", "obfs: {type: gecko, gecko: {password: secret}, blink: {password: ignored}}", "obfs: {type: gecko, gecko: {password: secret, ignored: 1}}", "obfs: {type: gecko, gecko: {password: secret, minPacketSize: 1}}", "auth: repeated", "---\nserver: another\nauth: pw", "tls: {sni: &hostname edge}\nquic: {pqcGroup: *hostname}",
	} {
		res, err := ParseText("server: edge:1000-2000\nauth: PRIVATE-AUTH\n" + field + "\n")
		if err == nil || len(res.Nodes) > 0 || strings.Contains(err.Error(), "PRIVATE-AUTH") {
			t.Errorf("did not safely reject %s", field)
		}
	}
	for _, server := range []string{"hy2://pw@edge", "https://edge", "edge:443/", "edge:0", "edge:443#name", "edge:65536", "edge:443,443", "[::1]:", "edge:200-100"} {
		if _, err := ParseText("server: '" + server + "'\nauth: pw"); err == nil {
			t.Errorf("accepted invalid server %q", server)
		}
	}
}

func TestOMHYDocumentPrecedence(t *testing.T) {
	for _, source := range []string{"proxies: [{type: socks5, server: relay, port: 1080}]", "outbounds: [{type: socks, server: relay, server_port: 1080}]"} {
		_, o := one(t, "server: edge\nauth: pw\n"+source)
		if o["type"] != "socks" || o["server"] != "relay" {
			t.Fatal("client YAML overrode subscription")
		}
	}
}
