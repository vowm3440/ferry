package policy

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

func TestOMHYBridgeDetection(t *testing.T) {
	raw := []byte(`{"type":"oh-my-hysteria","server":"edge.example","server_ports":["22000:22100"],"password":"secret","tls":{"enabled":true}}`)
	if NodeBridge(raw) != "omhy" || OutboundBridge(map[string]any{"type": "oh-my-hysteria"}) != "omhy" || DetourSupported("oh-my-hysteria") {
		t.Error("bridge detection failed")
	}
	for _, s := range []string{"", "{", "null", `{"type":"hysteria2"}`, `{"type":"vless"}`} {
		if NodeBridge([]byte(s)) != "" {
			t.Errorf("unrelated node %q requires OMHY", s)
		}
	}
	if info, err := OutboundDisplay(raw); err != nil || info.Port != 22000 || info.Bridge != "omhy" {
		t.Errorf("hopping display port=%d, bridge=%q, err=%v", info.Port, info.Bridge, err)
	}
	assertOutboundPreserved(t, string(raw))
}

func TestBridgeDetectionMatchesParsedNodes(t *testing.T) {
	for input, want := range map[string]string{
		`{"type":"vless","encryption":"None"}`:          "",
		`{"type":"vless","encryption":"encrypted"}`:     "xray",
		`{"type":"vless","transport":{"type":"xhttp"}}`: "xray",
		`{"type":"hysteria2","password":"xhttp"}`:       "",
	} {
		var fields map[string]any
		if err := json.Unmarshal([]byte(input), &fields); err != nil {
			t.Fatal(err)
		}
		if NodeBridge([]byte(input)) != want || OutboundBridge(fields) != want {
			t.Errorf("wrong bridge for %s, want %q", input, want)
		}
	}
}

func omhyRaw(t *testing.T, overrides map[string]any) string {
	t.Helper()
	o := map[string]any{"type": "oh-my-hysteria", "server": "edge.example", "server_port": 443, "password": "PRIVATE-SENTINEL", "tls": map[string]any{"enabled": true}}
	maps.Copy(o, overrides)
	for key, v := range overrides {
		if v == nil {
			delete(o, key)
		}
	}
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const omhySecret = "0123456789ABCDEF0123456789ABCDEF"

func TestOMHYObfuscationAndHopping(t *testing.T) {
	for _, kind := range strings.Fields("salamander gecko goanna blink presto prestolite prestokmac prestolitekmac prestoaegis prestoliteaegis prestoaegiskmac prestoliteaegiskmac netfront netfrontlite trident carakan servo tasman mariner") {
		t.Run(kind, func(t *testing.T) {
			obfs := map[string]any{"type": kind, "password": omhySecret}
			switch kind {
			case "gecko":
				obfs["min_packet_size"], obfs["max_packet_size"] = 64, 2048
			case "blink":
				obfs["max_packet_size"], obfs["fragmentation"], obfs["padding_max"], obfs["junk_packets"] = 512, true, 128, 4
			case "carakan":
				obfs["target_entropy"] = 7.5
			case "netfront", "netfrontlite":
				obfs["extra_ports"] = []int{1, 444, 65535}
			}
			o := map[string]any{"obfs": obfs}
			assertOutboundPreserved(t, omhyRaw(t, o))
			obfs["unrecognized"] = true
			assertOutboundRejected(t, omhyRaw(t, o))
			delete(obfs, "unrecognized")
			obfs["password"] = "x"
			assertOutboundRejected(t, omhyRaw(t, o))
			obfs["password"] = omhySecret
			o["server_port"], o["server_ports"] = nil, []string{"1000:1001", "443:443"}
			o["hop_interval"], o["hop_interval_max"] = "5s", "24h"
			if kind == "salamander" || kind == "gecko" {
				assertOutboundPreserved(t, omhyRaw(t, o))
			} else {
				assertOutboundRejected(t, omhyRaw(t, o))
			}
		})
	}
}

func TestOMHYObfuscationBounds(t *testing.T) {
	obfs := func(kind string, fields map[string]any) string {
		cfg := map[string]any{"type": kind, "password": omhySecret}
		maps.Copy(cfg, fields)
		return omhyRaw(t, map[string]any{"obfs": cfg})
	}
	for _, kind := range []string{"netfront", "netfrontlite"} {
		assertOutboundPreserved(t, obfs(kind, map[string]any{"extra_ports": []int{1, 65535}}))
		assertOutboundRejected(t, obfs(kind, nil))
		for _, ports := range []any{[]int{1}, []int{1, 2, 3, 4}, []int{2, 2}, []int{1, 443}, []int{0, 1}, []int{1, 65536}, []any{1, 1.2}, []any{1, "2"}, "1,2"} {
			assertOutboundRejected(t, obfs(kind, map[string]any{"extra_ports": ports}))
		}
	}
	for _, valid := range []map[string]any{{"max_packet_size": 1272}, {"max_packet_size": 1400, "padding_max": 0, "junk_packets": 0, "password": omhySecret[:16]}} {
		assertOutboundPreserved(t, obfs("blink", valid))
	}
	for _, bad := range []map[string]any{{"max_packet_size": 1271}, {"max_packet_size": 511, "fragmentation": true}, {"max_packet_size": 1401}, {"padding_max": 129}, {"padding_max": -1}, {"junk_packets": 5}, {"junk_packets": -1}, {"fragmentation": 1}, {"password": omhySecret[:15]}} {
		assertOutboundRejected(t, obfs("blink", bad))
	}
	for _, entropy := range []any{0.99, 7.51, 3.141, "4.05", false} {
		assertOutboundRejected(t, obfs("carakan", map[string]any{"target_entropy": entropy}))
	}
	assertOutboundPreserved(t, obfs("carakan", map[string]any{"target_entropy": 1}))
	assertOutboundRejected(t, obfs("unknown", nil))
	assertOutboundRejected(t, obfs("presto", map[string]any{"password": omhySecret[:31]}))
	assertOutboundRejected(t, obfs("tasman", map[string]any{"password": strings.Repeat("x", 1025)}))
	assertOutboundRejected(t, obfs("salamander", map[string]any{"max_packet_size": 512}))
	assertOutboundRejected(t, obfs("gecko", map[string]any{"min_packet_size": 99, "max_packet_size": 98}))
	assertOutboundRejected(t, obfs("gecko", map[string]any{"min_packet_size": 63}))
	assertOutboundRejected(t, obfs("gecko", map[string]any{"max_packet_size": 2049}))
}

func TestOMHYCongestionAndQUIC(t *testing.T) {
	for _, kind := range []string{"bbr", "bbr3", "reno", "cubic", "copa", "geodesic"} {
		o := map[string]any{"congestion": kind, "up_mbps": 0, "down_mbps": 1000000, "disable_loss_compensation": true, "fast_open": false, "disable_path_mtu_discovery": true, "disable_chrome_parrot": true, "require_pqc": true, "pqc_group": "SecP384r1MLKEM1024"}
		assertOutboundPreserved(t, omhyRaw(t, o))
		for _, profile := range []string{"standard", "conservative", "aggressive"} {
			o["bbr_profile"] = profile
			if kind == "bbr" || kind == "bbr3" {
				assertOutboundPreserved(t, omhyRaw(t, o))
			} else {
				assertOutboundRejected(t, omhyRaw(t, o))
			}
		}
		delete(o, "bbr_profile")
		o["slow_start"] = "hystart++"
		if kind == "reno" || kind == "cubic" {
			assertOutboundPreserved(t, omhyRaw(t, o))
		} else {
			assertOutboundRejected(t, omhyRaw(t, o))
		}
	}
	assertOutboundPreserved(t, omhyRaw(t, map[string]any{"bbr_profile": "standard", "pqc_group": "X25519MLKEM768"}))
	for k, v := range map[string]any{"congestion": "invalid", "bbr_profile": "fast", "pqc_group": "X25519", "slow_start": "hystart++", "up_mbps": 1.5, "down_mbps": 1000001, "disable_loss_compensation": 1, "fast_open": "true", "require_pqc": "1", "disable_path_mtu_discovery": 0, "disable_chrome_parrot": "false"} {
		assertOutboundRejected(t, omhyRaw(t, map[string]any{k: v}))
	}
}

func TestOMHYInlineTLS(t *testing.T) {
	data, _ := base64.StdEncoding.DecodeString(echSample)
	pem, _ := InlineECHConfig(echSample)
	for _, ech := range []string{echSample, pem, base64.RawURLEncoding.EncodeToString(data)} {
		tls := map[string]any{"enabled": true, "server_name": "edge.example", "insecure": false, "pin_sha256": strings.Repeat("aB:", 30) + "AB-ab", "mldsa_ca": "MAMCAQE=", "require_mldsa": true, "ech": ech}
		raw := omhyRaw(t, map[string]any{"tls": tls})
		node, err := DecodeOutbound([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		got := node["tls"].(map[string]any)
		if got["pin_sha256"] != strings.Repeat("ab", 32) || got["mldsa_ca"] != "MAMCAQE" || got["ech"] != echSample {
			t.Fatal("TLS did not canonicalize to lowercase hex, unpadded Base64URL and standard Base64")
		}
	}
	for _, bad := range []map[string]any{
		{"enabled": false}, {"server_name": "bad/host"}, {"insecure": 1}, {"pin_sha256": "abc"}, {"pin_sha256": strings.Repeat("z", 64)},
		{"mldsa_ca": ""}, {"mldsa_ca": "!!"}, {"mldsa_ca": "AQID"}, {"mldsa_ca": "MAMCAQE=" + "\n"}, {"mldsa_ca": strings.Repeat("A", 24000)},
		{"mldsa_ca": "MAMCAQE", "insecure": true}, {"require_mldsa": true, "insecure": true}, {"require_mldsa": 1},
		{"ech": "/tmp/PRIVATE-SENTINEL"}, {"ech": "C:\\PRIVATE-SENTINEL.pem"}, {"ech": base64.StdEncoding.EncodeToString([]byte("PRIVATE-SENTINEL"))}, {"ech": echSample[4:]}, {"ech": map[string]any{"config": echSample}},
		{"ca": "PRIVATE-SENTINEL"}, {"client_certificate": "PRIVATE-SENTINEL"}, {"client_key": "PRIVATE-SENTINEL"}, {"alpn": []string{"h3"}},
	} {
		tls := map[string]any{"enabled": true}
		maps.Copy(tls, bad)
		assertOutboundRejected(t, omhyRaw(t, map[string]any{"tls": tls}))
	}
}

func TestOMHYRejectsUnsupportedFieldsAndInvalidPorts(t *testing.T) {
	for _, k := range strings.Fields("ca client_certificate client_key mimic realm sockopts tun socks5 http tcp_forwarding udp_forwarding tcp_fast_open tcp_multi_path domain_strategy detour network lazy") {
		assertOutboundRejected(t, omhyRaw(t, map[string]any{k: "PRIVATE-SENTINEL"}))
	}
	for _, bad := range []map[string]any{
		{"server": "hy2://edge.example"}, {"password": ""}, {"password": nil}, {"tls": nil}, {"tls": map[string]any{}}, {"obfs": "salamander"},
		{"server_port": nil}, {"server_port": 0}, {"server_ports": []string{"443:444"}}, {"hop_interval": "20s"},
		{"server_port": nil, "server_ports": []string{"2000:3000"}, "hop_interval_max": "20s"},
		{"server_port": nil, "server_ports": []string{"2000:3000"}, "hop_interval": "4s"},
		{"server_port": nil, "server_ports": []string{"2000:3000"}, "hop_interval": "30s", "hop_interval_max": "20s"},
		{"server_port": nil, "server_ports": []string{"2000-3000"}}, {"server_port": nil, "server_ports": []string{"2000:3000", "3000:4000"}},
	} {
		assertOutboundRejected(t, omhyRaw(t, bad))
	}
}
