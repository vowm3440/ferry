package convert

import (
	"encoding/base64"
	"encoding/pem"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

const hyECH = "AEX+DQBBWQAgACCSoBIz2yIYUYzLu7wk3yBoavQXs3OI3mRg6UARl0d3CQAEAAEAAQASY2xvdWRmbGFyZS1lY2guY29tAAA="

func TestHysteria2Authority(t *testing.T) {
	for _, tc := range []struct {
		link, host, password string
		port                 any
		ports                any
	}{
		{"hy2://pw@host", "host", "pw", float64(443), nil},
		{"hysteria2://u:p%40ss%3Aword@host:9443/", "host", "u:p@ss:word", float64(9443), nil},
		{"hy2://p%40%2B%3A%23%2F@[::1]:20000-30000", "::1", "p@+:#/", nil, []any{"20000:30000"}},
		{"hy2://pw@host:443,20000-30000", "host", "pw", nil, []any{"443:443", "20000:30000"}},
		{"hy2://pw@host:20000-30000?mport=20000:30000", "host", "pw", nil, []any{"20000:30000"}},
		{"hy2://pw@[::1]?mport=123,1000-1010", "::1", "pw", nil, []any{"123:123", "1000:1010"}},
		{"hy2://pw@host:9443?mport=5000-6000", "host", "pw", float64(9443), []any{"5000:6000"}},
	} {
		t.Run(tc.link, func(t *testing.T) {
			_, o := one(t, tc.link)
			if o["type"] != "hysteria2" || o["server"] != tc.host || o["password"] != tc.password || o["server_port"] != tc.port || !reflect.DeepEqual(o["server_ports"], tc.ports) {
				t.Fatalf("wrong authority: %+v", o)
			}
		})
	}
}

func TestHysteria2PathMTUDiscovery(t *testing.T) {
	for _, key := range []string{"disable-path-mtu-discovery", "disable_path_mtu_discovery"} {
		for _, tc := range []struct {
			input string
			want  bool
		}{
			{"hy2://pw@host?" + key + "=1", true},
			{"hysteria2://pw@host?" + key + "=false", false},
			{"proxies:\n  - {type: hy2, server: host, port: 443, password: pw, " + key + ": true}", true},
		} {
			t.Run(tc.input, func(t *testing.T) {
				_, o := one(t, tc.input)
				if o["type"] != "hysteria2" || o["disable_path_mtu_discovery"] != tc.want {
					t.Fatal("path MTU option lost or changed engine")
				}
			})
		}
	}
}

func TestHysteria2ClashFields(t *testing.T) {
	for _, ports := range []string{"'20000-30000,443'", "['20000-30000',443]", "['20000:30000','443']"} {
		input := "proxies:\n  - type: hy2\n    server: example.org\n    password: pw\n    ports: " + ports + "\n" +
			"    obfs: gecko\n    obfs-password: secret\n    gecko-min-packet-size: 512\n    gecko-max-packet-size: 1400\n" +
			"    hop-interval: 5\n    hop-interval-max: 1m\n    up: 1 Gbps\n    down: 250\n    disable-chrome-parrot: true\n    bbr-profile: aggressive\n" +
			"    ech-opts: {enable: true, config: '" + hyECH + "'}\n"
		_, o := one(t, input)
		if o["type"] != "hysteria2" || o["server_port"] != nil || !reflect.DeepEqual(o["server_ports"], []any{"20000:30000", "443:443"}) {
			t.Fatalf("bad ports: %v", o)
		}
		if o["hop_interval"] != "5s" || o["hop_interval_max"] != "1m" || o["up_mbps"] != float64(1000) || o["down_mbps"] != float64(250) || o["bbr_profile"] != "aggressive" || o["disable_chrome_parrot"] != true {
			t.Fatalf("missing options: %v", o)
		}
		if !reflect.DeepEqual(o["obfs"], map[string]any{"type": "gecko", "password": "secret", "min_packet_size": float64(512), "max_packet_size": float64(1400)}) {
			t.Fatal(o["obfs"])
		}
		assertHyECH(t, o)
	}
}

func TestClashRejectsBrokenHysteriaFields(t *testing.T) {
	for _, fields := range []string{
		"disable-path-mtu-discovery: 'true'", "disable_path_mtu_discovery: false\n    disable-path-mtu-discovery: true",
		"ports: []", "ports: [true]", "ports: [null]", "ports: [1.5]", "ports: ['2-10', 10]", "ports: 2-4,,5", "ports: [1,1]", "ports: [1, {port: 2}]", "ports: [1, 0]",
		"obfs-password: extra", "obfs: salamander\n    obfs-password: x\n    gecko-max-packet-size: 1000", "gecko-min-packet-size: 64", "obfs: gecko\n    obfs-password: x\n    gecko-min-packet-size: '64'",
		"hop-interval: 30s\n    hop_interval: 31s", "up: 2\n    upmbps: 3", "hop-interval: 30\n    hop-interval: 30", "bbr-profile: standard\n    bbr_profile: aggressive", "disable-chrome-parrot: 'false'", "sni: a\n    servername: b", "pinSHA256: xx", "require-pqc: true",
		"ech-opts: {}", "ech-opts: true", "ech-opts: {enable: 1}", "ech-opts: {enable: true, unknown: 1}", "ech-opts: {enable: true, config: 1}", "ech-opts: {enable: true, config: ''}", "ech-opts: {enable: true, config: /tmp/ech}", "ech-opts: {config: ['bad']}", "ech-opts: {enable: true, config: [null]}", "ech-opts: {enable: true, config: 'AAAA'}",
	} {
		t.Run(fields, func(t *testing.T) {
			res, err := ParseText("proxies:\n  - type: hysteria2\n    server: host\n    port: 443\n    password: pw\n    " + fields)
			if len(res.Nodes) > 0 || (err == nil && len(res.Skipped) != 1) {
				t.Errorf("field was silently ignored: %s", fields)
			}
		})
	}
}

func TestClashECHListAndTLS(t *testing.T) {
	base := "proxies:\n  - type: hysteria2\n    server: host\n    port: 443\n    password: pw\n    ech-opts: "
	for _, cfg := range []string{"{config: ['" + hyECH + "']}", "{enable: true, config: ['-----BEGIN ECH CONFIGS-----', '" + hyECH + "', '-----END ECH CONFIGS-----']}"} {
		_, o := one(t, base+cfg)
		assertHyECH(t, o)
	}
	res, err := ParseText("proxies:\n  - {type: socks5, server: host, port: 1080, ech-opts: {enable: true}}")
	if err != nil || len(res.Skipped) != 1 || len(res.Nodes) != 0 {
		t.Fatal("silently discarded ECH without TLS")
	}
}

func TestHysteria2RejectsAmbiguousLinks(t *testing.T) {
	for _, suffix := range []string{
		"host:",
		"host:0",
		"host:65536",
		"host:443,",
		"host:,443",
		"host:1-2,2-3",
		"host:1-65535",
		"host:300-200",
		"host:443:444",
		"host:200-300?mport=1-2",
		"host:443/foo",
		"host/%2F",
		"[::1",
		"[::1]junk:443",
		"::1:443",
		"[host]:443",
		"[fe80::1%25eth0]:443",
		"host@other:443",
		":443",
		"host?mport=",
		"host?mport=1,,3",
		"host?up=3&upmbps=4",
		"host?down=3&downmbps=4",
		"host?up=1&up=2",
		"host?hop_interval=5&hop-interval=6",
		"host?hop_interval_max=10&hop-interval-max=12",
		"host?hop_interval=30&hop_interval_max=29",
		"host?bbr_profile=standard&bbr-profile=aggressive",
		"host?disable-chrome-parrot=1&disable_chrome_parrot=false",
		"host?disable-path-mtu-discovery=1&disable_path_mtu_discovery=false",
		"host?disable_path_mtu_discovery=yes",
		"host?disable_chrome_parrot=yes",
		"host?obfs-password=abc",
		"host?obfs=gecko",
		"host?gecko-min-packet-size=100",
		"host?obfs=salamander&obfs-password=p&gecko-max-packet-size=1000",
		"host?obfs=gecko&obfs-password=p&gecko-min-packet-size=1.5",
		"host?ech=AAAA",
		"host?ech=/tmp/ech",
		"host?pinSHA256=abc",
		"host?require-pqc=invalid",
		"host?unknown=",
		"host?unknown=1",
		"host?up=%zz",
		"host?security=none",
	} {
		t.Run(suffix, func(t *testing.T) {
			res, err := ParseText("hy2://PRIVATE-SENTINEL@" + suffix)
			if err != nil || len(res.Nodes) != 0 || len(res.Skipped) != 1 || res.Skipped[0].Reason == "" || strings.Contains(res.Skipped[0].Reason, "PRIVATE-SENTINEL") {
				t.Fatalf("expected safe rejection, got %v %+v", err, res.Skipped)
			}
		})
	}
}

func TestHysteria2AdvancedLink(t *testing.T) {
	for _, ech := range []string{hyECH, url.QueryEscape(hyECH)} {
		_, o := one(t, "hy2://pw@host:8443?obfs=gecko&obfs-password=x%2By&gecko-min-packet-size=512&gecko-max-packet-size=1400&up=1Gbps&upmbps=1000&down=30Mbps&hop_interval=30&hop-interval=30s&hop-interval-max=2m&bbr-profile=standard&disable_chrome_parrot=0&disable-chrome-parrot=false&ech="+ech)
		if o["up_mbps"] != float64(1000) || o["down_mbps"] != float64(30) || o["hop_interval"] != "30s" || o["hop_interval_max"] != "2m" || o["bbr_profile"] != "standard" || o["disable_chrome_parrot"] != false {
			t.Fatalf("missing fields: %+v", o)
		}
		if !reflect.DeepEqual(o["obfs"], map[string]any{"type": "gecko", "password": "x+y", "min_packet_size": float64(512), "max_packet_size": float64(1400)}) {
			t.Fatalf("obfs: %+v", o["obfs"])
		}
		assertHyECH(t, o)
	}
}

func assertHyECH(t *testing.T, o map[string]any) {
	t.Helper()
	tls, _ := o["tls"].(map[string]any)
	ech, _ := tls["ech"].(map[string]any)
	cfg, _ := ech["config"].([]any)
	if ech["enabled"] != true || len(cfg) != 1 {
		t.Fatalf("missing ECH: %v", tls)
	}
	block, rest := pem.Decode([]byte(cfg[0].(string)))
	if block == nil || block.Type != "ECH CONFIGS" || len(rest) != 0 || base64.StdEncoding.EncodeToString(block.Bytes) != hyECH {
		t.Fatal("ECH bytes changed")
	}
}

func TestHysteria2BandwidthOverflow(t *testing.T) {
	for _, input := range []string{"1001G", "1000001Mbps", "9223372036854775807Gbps", "2305843009213693952G"} {
		if n, ok := parseBandwidthMbps(input); ok {
			t.Errorf("accepted %s as %d", input, n)
		}
	}
	if n, ok := parseBandwidthMbps("1000 Gbps"); !ok || n != 1000000 {
		t.Fatal("rejected bandwidth limit")
	}
}

func TestHysteria2ObfsNoneAndPlainAndClashMport(t *testing.T) {
	for _, input := range []string{
		"hy2://pw@hy.example.org:443?obfs=none",
		"hy2://pw@hy.example.org:443?obfs=plain",
		"hysteria2://pw@hy.example.org:57043?mport=50000-60000&obfs=NONE&hop-interval=30s&hop-interval-max=60s&alpn=h3&insecure=1",
		"proxies:\n  - {type: hy2, server: hy.example.org, port: 443, password: pw, obfs: none}",
		"proxies:\n  - {type: hysteria2, server: hy.example.org, port: 443, password: pw, obfs: plain}",
		"proxies:\n  - {type: hy2, server: hy.example.org, port: 443, password: pw, obfs: none, obfs-password: ''}",
		"proxies:\n  - {type: hy2, server: hy.example.org, port: 57043, mport: 50000-60000, hop_interval: 30, hop_interval_max: 60s, password: pw, obfs: Plain}",
		"proxies:\n  - {type: hy2, server: hy.example.org, port: 57043, ports: 50000-60000, mport: '50000:60000', password: pw}",
		"proxies:\n  - {type: hy2, server: hy.example.org, mport: 50000, password: pw}",
	} {
		t.Run(input, func(t *testing.T) {
			_, o := one(t, input)
			if o["type"] != "hysteria2" || o["obfs"] != nil {
				t.Fatalf("unexpected native hy2 mapping: %+v", o)
			}
		})
	}
	for _, bad := range []string{
		"hy2://PRIVATE-SENTINEL@host:443?obfs=none&obfs-password=secret",
		"hy2://PRIVATE-SENTINEL@host:443?obfs=plain&obfs-password=secret",
		"hy2://PRIVATE-SENTINEL@host:443?obfs=none&gecko-min-packet-size=512",
		"proxies:\n  - {type: hy2, server: host, port: 443, password: PRIVATE-SENTINEL, obfs: none, obfs-password: secret}",
		"proxies:\n  - {type: hy2, server: host, port: 443, password: PRIVATE-SENTINEL, obfs: plain, obfs-password: secret}",
		"proxies:\n  - {type: hy2, server: host, port: 443, password: PRIVATE-SENTINEL, obfs: none, gecko-min-packet-size: 512}",
		"proxies:\n  - {type: hy2, server: host, port: 443, password: PRIVATE-SENTINEL, obfs: 123}",
		"proxies:\n  - {type: hy2, server: host, port: 57043, ports: 50000-60000, mport: 50000-59999, password: PRIVATE-SENTINEL}",
		"proxies:\n  - {type: hy2, server: host, mport: 0, password: PRIVATE-SENTINEL}",
		"proxies:\n  - {type: hy2, server: host, mport: 65536, password: PRIVATE-SENTINEL}",
	} {
		t.Run("reject_"+bad, func(t *testing.T) {
			res, err := ParseText(bad)
			if err != nil || len(res.Nodes) != 0 || len(res.Skipped) != 1 || strings.Contains(res.Skipped[0].Reason, "PRIVATE-SENTINEL") {
				t.Fatalf("expected safe rejection for %s, got err=%v nodes=%d skipped=%+v", bad, err, len(res.Nodes), res.Skipped)
			}
		})
	}
}
