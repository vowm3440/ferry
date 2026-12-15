package convert

import (
	"bytes"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"ferry/internal/spec"
	"gopkg.in/yaml.v3"
)

func TestHysteria2RoundTrip(t *testing.T) {
	links := []string{
		"hy2://u:p%40ss@[2001:db8::1]:20000-30000,443?obfs=gecko&obfs-password=s%2Becret&gecko-min-packet-size=512&gecko-max-packet-size=1400&up=50&down=1G&hop_interval=30&hop_interval_max=1m&bbr_profile=conservative&disable_chrome_parrot=true&sni=example.org&alpn=h3,h3-29&insecure=false&ech=" + url.QueryEscape(hyECH) + "#%E9%A6%99%E6%B8%AF%20%23A",
		"hysteria2://pw@host:8443?mport=443,3000-3010&disable-chrome-parrot=false&up=0&down=0&obfs=salamander&obfs-password=p&hop-interval=6s&hop-interval-max=10s&bbr-profile=standard&insecure=1",
		"hy2://pw@hy.example.org:57043?mport=50000-60000&disable-path-mtu-discovery=1&disable_chrome_parrot=true",
		"hy2://pw@host?mport=443&disable_path_mtu_discovery=0&disable-path-mtu-discovery=false",
		"hy2://pw@host?mport=65535&up=1000G&down=1000000",
	}
	for _, link := range links {
		node, o := one(t, link)
		for _, format := range []string{"uri", "base64", "clash", "singbox"} {
			t.Run(format+"_"+node.Tag, func(t *testing.T) {
				text, err := Export([]spec.Node{node}, nil, format)
				if err != nil {
					t.Fatal(err)
				}
				if format == "uri" {
					u, err := url.Parse(text)
					if err != nil || strings.HasSuffix(u.Host, ":") || u.Query().Get("mport") == "" {
						t.Fatalf("invalid URI or missing mport: %v", err)
					}
					if strings.Contains(link, "ech=") && u.Query().Get("ech") != hyECH {
						t.Fatal("wrong ECH encoding")
					}
				}
				if format == "clash" {
					var doc struct{ Proxies []map[string]any }
					if yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Proxies) != 1 {
						t.Fatal("missing proxy")
					}
					proxy := doc.Proxies[0]
					if _, ok := proxy["port"]; ok != (o["server_port"] != nil) || proxy["ports"] == nil {
						t.Fatal("wrong port presence")
					}
				}
				restored, _ := one(t, text)
				if restored.ID != node.ID || restored.Tag != node.Tag || !bytes.Equal(restored.Outbound, node.Outbound) {
					t.Fatalf("roundtrip changed %s to %s", node.Outbound, restored.Outbound)
				}
			})
		}
	}
}

func TestHysteria2NativeDefaultsAndRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		query, key string
		want       any
	}{
		{"gecko-min-packet-size=1400", "max_packet_size", float64(1400)},
		{"gecko-max-packet-size=256", "min_packet_size", float64(256)},
		{"gecko-min-packet-size=512", "max_packet_size", nil},
		{"hop_interval_max=1m", "hop_interval", "30s"},
		{"hop_interval_max=10s", "hop_interval", "10s"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			n, o := one(t, "hy2://pw@host:1000-1010?obfs=gecko&obfs-password=example&"+tc.query)
			fields := o
			if tc.key != "hop_interval" {
				fields = o["obfs"].(map[string]any)
			}
			if fields[tc.key] != tc.want {
				t.Errorf("got %v, expected %v", fields[tc.key], tc.want)
			}
			for _, format := range []string{"uri", "clash", "singbox"} {
				text, err := Export([]spec.Node{n}, nil, format)
				if err != nil {
					t.Fatal(err)
				}
				restored, _ := one(t, text)
				if restored.ID != n.ID {
					t.Errorf("%s changed defaults", format)
				}
			}
		})
	}
}

func TestHysteria2ExportNormalizesNativeECH(t *testing.T) {
	n, o := one(t, "hy2://pw@edge.example.com:443")
	o["tls"].(map[string]any)["ech"] = map[string]any{"enabled": true, "config": []string{hyECH}}
	o["tcp_fast_open"], o["tcp_multi_path"] = false, false
	n.Outbound, _ = json.Marshal(o)
	doc, err := Export([]spec.Node{n}, nil, "singbox")
	if err != nil || !strings.Contains(doc, "-----BEGIN ECH CONFIGS-----") {
		t.Errorf("missing native inline ECH: %v", err)
	}
	doc, err = Export([]spec.Node{n}, nil, "clash")
	if err != nil {
		t.Fatal(err)
	}
	_, got := one(t, doc)
	if got["tcp_fast_open"] != false || got["tcp_multi_path"] != false {
		t.Error("explicit false flags lost")
	}
	assertHyECH(t, got)
}

func TestHysteria2FallbackTag(t *testing.T) {
	for input, want := range map[string]string{
		"hy2://pw@[::1]?mport=3000-4000,443":                                         "[::1]:3000",
		"hy2://pw@host:8443?mport=3000-4000":                                         "host:8443",
		"proxies:\n  - {type: hy2, server: host, ports: [65535, 443], password: pw}": "host:65535",
		`{"outbounds":[{"type":"hysteria2","server":"host","server_ports":["20000:30000"],"tls":{"enabled":true},"password":"x"}]}`: "host:20000",
	} {
		n, _ := one(t, input)
		if n.Tag != want {
			t.Errorf("got %q, want %q", n.Tag, want)
		}
	}
}

func TestHysteria2URIRejectsLoss(t *testing.T) {
	relay, _ := one(t, "socks5://host:1080#relay")
	for _, key := range []string{"detour", "outbound.detour", "tcp_fast_open", "tcp_multi_path", "domain_strategy", "network", "tls.fragment", "tls.engine", "tls.utls", "tls.disable_sni", "tls.ech", "tls.alpn"} {
		t.Run(key, func(t *testing.T) {
			n, o := one(t, "hy2://pw@host:1234#exit")
			tls := o["tls"].(map[string]any)
			switch key {
			case "detour":
				n.Detour = relay.ID
			case "outbound.detour":
				o["detour"] = relay.ID
			case "domain_strategy":
				o[key] = "prefer_ipv4"
			case "network":
				o[key] = "tcp"
			case "tls.engine":
				tls["engine"] = "go"
			case "tls.utls":
				tls["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
			case "tls.ech":
				tls["ech"] = map[string]any{"enabled": true}
			case "tls.alpn":
				tls["alpn"] = []string{"h3,other"}
			case "tls.fragment", "tls.disable_sni":
				tls[strings.TrimPrefix(key, "tls.")] = true
			default:
				o[key] = true
			}
			n.Outbound, _ = json.Marshal(o)
			nodes := []spec.Node{relay, n}
			if _, err := Export(nodes, nil, "singbox"); err != nil {
				t.Fatalf("bad fixture: %v", err)
			}
			for _, format := range []string{"uri", "base64"} {
				if text, err := Export(nodes, nil, format); err == nil || text != "" {
					t.Errorf("%s lost %s", format, key)
				}
			}
		})
	}
}

func TestHysteria2ClashDialerAndECHRoundTrip(t *testing.T) {
	n, _ := one(t, "proxies:\n  - {type: hy2, server: host, password: pw, ports: '9000-9010', tfo: true, mptcp: true, ip-version: ipv6-prefer, disable-sni: true, tls-fragment: true, ech-opts: {enable: false}}")
	text, err := Export([]spec.Node{n}, nil, "clash")
	if err != nil {
		t.Fatal(err)
	}
	restored, _ := one(t, text)
	if !bytes.Equal(n.Outbound, restored.Outbound) {
		t.Fatalf("clash changed %s to %s", n.Outbound, restored.Outbound)
	}
}

func TestHysteria2HoppingMportAndObfsNoneExportRoundTrip(t *testing.T) {
	sources := []string{
		"hy2://pw@hy.example.org:57043?mport=50000-60000&hop-interval=30s&hop-interval-max=60s&sni=hy.example.org&alpn=h3&insecure=1&disable-chrome-parrot=1&disable-path-mtu-discovery=1&obfs=none#Hy2Hop",
		"proxies:\n  - {name: Hy2HopClash, type: hy2, server: hy.example.org, port: 57043, mport: 50000-60000, hop_interval: 30, hop_interval_max: 60s, password: pw, sni: hy.example.org, alpn: [h3], skip-cert-verify: true, obfs: plain, disable-chrome-parrot: true, disable-path-mtu-discovery: true}",
	}
	for _, src := range sources {
		node, o := one(t, src)
		if o["server_port"] != float64(57043) || o["hop_interval"] != "30s" || o["hop_interval_max"] != "60s" || o["obfs"] != nil {
			t.Fatalf("unexpected parsed node: %+v", o)
		}
		for _, format := range []string{"uri", "base64", "clash", "singbox"} {
			text, err := Export([]spec.Node{node}, nil, format)
			if err != nil {
				t.Fatalf("%s export failed: %v", format, err)
			}
			restored, _ := one(t, text)
			if restored.ID != node.ID || restored.Tag != node.Tag || !bytes.Equal(restored.Outbound, node.Outbound) {
				t.Fatalf("%s roundtrip changed %s to %s", format, node.Outbound, restored.Outbound)
			}
		}
	}
}
