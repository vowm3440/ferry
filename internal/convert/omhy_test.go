package convert

import (
	"bytes"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"ferry/internal/spec"
)

const omhySecret = "fixture-long-obfs-password-0123456789"

func TestOMHYRejectsBridgeDetoursWithoutDroppingValidChains(t *testing.T) {
	doc := `{"outbounds":[
		{"type":"socks","server":"relay","server_port":8080,"tag":"relay"},
		{"type":"socks","server":"exit","server_port":8081,"tag":"exit","detour":"relay"},
		{"type":"oh-my-hysteria","server":"edge","server_port":443,"password":"secret","tls":{"enabled":true},"detour":"relay"}
	]}`
	result, err := ParseText(doc)
	if err != nil || len(result.Nodes) != 2 || result.Nodes[1].Detour != result.Nodes[0].ID || len(result.Skipped) != 1 || !strings.Contains(result.Skipped[0].Reason, "桥接") {
		t.Errorf("bridge detour must be rejected explicitly, got %v %v", err, result.Skipped)
	}
	relay, _ := one(t, "socks5://relay:8080")
	for _, embedded := range []bool{false, true} {
		node, o := one(t, "omhy://pw@edge")
		if embedded {
			o["detour"] = relay.ID
			node.Outbound, _ = json.Marshal(o)
		} else {
			node.Detour = relay.ID
		}
		for _, format := range []string{"uri", "base64"} {
			text, err := Export([]spec.Node{node, relay}, nil, format)
			if err == nil || text != "" || !strings.Contains(err.Error(), "JSON") || !strings.Contains(err.Error(), "前置代理") {
				t.Errorf("missing detour guidance for %s: %v", format, err)
			}
		}
	}
}

func TestOMHYEngineSelection(t *testing.T) {
	for _, scheme := range []string{"hy2", "hysteria2", "omhy"} {
		for _, query := range []string{"", "obfs=salamander&obfs-password=secret", "obfs=gecko&obfs-password=secret", "ech=" + hyECH, "bbr-profile=aggressive&disable-chrome-parrot=1", "disable-path-mtu-discovery=false", "disable_path_mtu_discovery=1"} {
			_, o := one(t, scheme+"://pw@edge?"+query)
			want := "hysteria2"
			if scheme == "omhy" {
				want = "oh-my-hysteria"
			}
			if o["type"] != want {
				t.Errorf("%s %s selected %v", scheme, query, o["type"])
			}
		}
	}
	for _, query := range []string{"pinSHA256=" + strings.Repeat("af", 32), "require-pqc=true", "require-pqc=0", "pqc-group=X25519MLKEM768", "mldsa-ca=MAMCAQE=", "require-mldsa=false", "fast-open=0", "disable-loss-compensation=1"} {
		_, o := one(t, "hy2://pw@edge?"+query)
		if o["type"] != "oh-my-hysteria" {
			t.Errorf("silently downgraded %s", query)
		}
	}
}

func TestOMHYExplicitValuesAndAliases(t *testing.T) {
	for _, scheme := range []string{"hy2", "omhy", "hysteria2"} {
		for _, value := range []string{"0", "false"} {
			node, o := one(t, scheme+"://pw@edge:443/?require-pqc="+value)
			if o["require_pqc"] != false {
				t.Errorf("explicit %s lost for %s", value, scheme)
			}
			checkOMHYRoundTrip(t, node, "uri")
		}
	}
	for _, link := range []string{"omhy://pw@edge:443/?require-pqc=F", "hy2://pw@edge:443/?require-pqc=F", "hysteria2://pw@edge:443/?require-pqc=F&require-mldsa=0"} {
		_, o := one(t, link)
		if o["require_pqc"] != false {
			t.Errorf("unexpected engine marker in %s", link)
		}
	}
	_, o := one(t, "hy2://pw@edge?congestion=cubic&slow-start=hystart++&disable-chrome-parrot=0&disable-path-mtu-discovery=1&fast-open=false&disable-loss-compensation=true&upmbps=10&down=1G")
	for key, want := range map[string]any{
		"congestion": "cubic", "slow_start": "hystart++", "disable_chrome_parrot": false,
		"disable_path_mtu_discovery": true, "fast_open": false, "disable_loss_compensation": true,
		"up_mbps": float64(10), "down_mbps": float64(1000),
	} {
		if o[key] != want {
			t.Errorf("lost %s: %v", key, o[key])
		}
	}
}

func TestOMHYObfsRoundTrip(t *testing.T) {
	for _, kind := range strings.Fields("salamander gecko goanna blink presto prestolite prestokmac prestolitekmac prestoaegis prestoliteaegis prestoaegiskmac prestoliteaegiskmac netfront netfrontlite trident carakan servo tasman mariner") {
		t.Run(kind, func(t *testing.T) {
			query := "obfs=" + kind + "&obfs-password=" + omhySecret
			want := map[string]any{"type": kind, "password": omhySecret}
			switch kind {
			case "salamander", "gecko":
				query += "&require-pqc=1"
			case "netfront", "netfrontlite":
				query += "&" + kind + "-extra-ports=8443,9443,6443"
				want["extra_ports"] = []any{float64(8443), float64(9443), float64(6443)}
			case "blink":
				query += "&blink-max-packet-size=1200&blink-fragmentation=1&blink-padding-max=0&blink-junk-packets=2"
				want["max_packet_size"], want["fragmentation"], want["padding_max"], want["junk_packets"] = float64(1200), true, float64(0), float64(2)
			case "carakan":
				query += "&carakan-target-entropy=4.55"
				want["target_entropy"] = 4.55
			}
			node, o := one(t, "hysteria2://pw@edge:443/?"+query)
			if o["type"] != "oh-my-hysteria" || !reflect.DeepEqual(o["obfs"], want) {
				t.Fatalf("wrong obfs mapping: %v", o)
			}
			text := checkOMHYRoundTrip(t, node, "uri")
			u, err := url.Parse(text)
			if err != nil || u.Scheme != "hysteria2" {
				t.Fatal("invalid upstream URI")
			}
			if kind == "blink" && u.Query().Get("blink-fragmentation") != "1" {
				t.Fatal("upstream requires numeric fragmentation")
			}
			if strings.HasPrefix(kind, "netfront") && u.Query().Get(kind+"-extra-ports") != "8443,9443,6443" {
				t.Fatal("wrong extra-ports encoding")
			}
		})
	}
}

func checkOMHYRoundTrip(t *testing.T, node spec.Node, format string) string {
	t.Helper()
	text, err := Export([]spec.Node{node}, nil, format)
	if err != nil {
		t.Fatal(err)
	}
	restored, _ := one(t, text)
	if restored.Tag != node.Tag || restored.ID != node.ID || !bytes.Equal(restored.Outbound, node.Outbound) {
		t.Errorf("%s roundtrip changed %s to %s", format, node.Outbound, restored.Outbound)
	}
	return text
}

func TestOMHYSecurityAndURI(t *testing.T) {
	pin := strings.Repeat("AB:cd-", 15) + "AB:CD"
	node, o := one(t, "hy2://user:p%40ss%3A%2B@[2001:db8::1]:9443/?pinSHA256="+pin+"&require-pqc=1&pqc-group=SecP384r1MLKEM1024&mldsa-ca=MAMCAQE=&require-mldsa=1&ech="+hyECH+"&insecure=false&sni=edge.example#%E9%A6%99%E6%B8%AF")
	wantTLS := map[string]any{"enabled": true, "pin_sha256": strings.Repeat("abcd", 16), "require_mldsa": true, "mldsa_ca": "MAMCAQE", "ech": hyECH, "insecure": false, "server_name": "edge.example"}
	if o["type"] != "oh-my-hysteria" || o["password"] != "user:p@ss:+" || o["require_pqc"] != true || o["pqc_group"] != "SecP384r1MLKEM1024" || !reflect.DeepEqual(o["tls"], wantTLS) {
		t.Fatalf("lost security settings: %v", o)
	}
	text := checkOMHYRoundTrip(t, node, "uri")
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "hysteria2" || u.Query().Get("pinSHA256") != wantTLS["pin_sha256"] || u.Query().Get("ech") != hyECH || u.Query().Get("mldsa-ca") != "MAMCAQE" || u.Query().Get("require-mldsa") != "1" || u.Query().Get("require-pqc") != "1" {
		t.Fatal("bad upstream representation")
	}
	checkOMHYRoundTrip(t, node, "base64")
	checkOMHYRoundTrip(t, node, "singbox")
	o["tls"].(map[string]any)["pin_sha256"] = pin
	node.Outbound, _ = json.Marshal(o)
	text, err = Export([]spec.Node{node}, nil, "uri")
	if err != nil || !strings.Contains(text, "pinSHA256="+strings.Repeat("abcd", 16)) {
		t.Fatal("pin was not normalized on export")
	}
}

func TestOMHYUnmarkedAndHoppingRoundTrip(t *testing.T) {
	for _, link := range []string{"omhy://pw@edge", "omhy://pw@edge?sni=example.org&insecure=0", "omhy://pw@edge?require-pqc=false", "omhy://pw@edge?obfs=gecko&obfs-password=secret", "omhy://pw@[::1]:3000-3010,443", "omhy://pw@edge?mport=8443", "hy2://pw@edge:1000-2000?require-mldsa=1&require-pqc=0"} {
		node, o := one(t, link)
		text := checkOMHYRoundTrip(t, node, "uri")
		if !strings.HasPrefix(text, "hysteria2://") || strings.Contains(text, "mport=") {
			t.Fatal("unexpected upstream format")
		}
		if !strings.Contains(link, "require-") && !strings.Contains(text, "require-pqc=F") {
			t.Error("missing engine discriminator")
		}
		if strings.Contains(link, "[::1]") && (node.Tag != "[::1]:3000" || !strings.Contains(text, "@[::1]:3000-3010,443/") || o["server_port"] != nil) {
			t.Fatal("hopping authority changed")
		}
	}
}

func TestOMHYHoppingAuthority(t *testing.T) {
	for _, tc := range []struct {
		link        string
		port, ports any
	}{
		{"omhy://pw@edge:57043", float64(57043), nil},
		{"omhy://pw@edge:50000-60000", nil, []any{"50000:60000"}},
		{"omhy://pw@edge?mport=50000-60000", nil, []any{"50000:60000"}},
		{"omhy://pw@edge:50000-60000?mport=50000:60000", nil, []any{"50000:60000"}},
		{"omhy://pw@edge:57043?mport=57043", nil, []any{"57043:57043"}},
		{"hy2://pw@edge:57043?mport=50000-60000&require-pqc=1", nil, []any{"50000:60000"}},
		{"omhy://pw@edge:443?mport=50000-60000&obfs=salamander&obfs-password=secret", nil, []any{"50000:60000"}},
		{"omhy://pw@edge:57043?mport=50000-60000&obfs=gecko&obfs-password=secret", nil, []any{"50000:60000"}},
	} {
		t.Run(tc.link, func(t *testing.T) {
			node, o := one(t, tc.link)
			if o["type"] != "oh-my-hysteria" || o["server_port"] != tc.port || !reflect.DeepEqual(o["server_ports"], tc.ports) {
				t.Fatalf("wrong ports: %v, %v", o["server_port"], o["server_ports"])
			}
			checkOMHYRoundTrip(t, node, "uri")
		})
	}
}

func TestOMHYRejectsConflictingHoppingPorts(t *testing.T) {
	for _, suffix := range []string{
		":50000-60000?mport=50000-59999", ":0?mport=50000-60000", ":65536?mport=50000-60000",
	} {
		r, err := ParseText("omhy://PRIVATE-AUTH@edge" + suffix)
		if err != nil || len(r.Nodes) != 0 || len(r.Skipped) != 1 || r.Skipped[0].Reason == "" || strings.Contains(r.Skipped[0].Reason, "PRIVATE-AUTH") || strings.Contains(r.Skipped[0].Reason, omhySecret) {
			t.Errorf("expected sanitized rejection for %s", suffix)
		}
	}
}

func TestOMHYFixedPortObfsExplainsHoppingConflict(t *testing.T) {
	for _, obfs := range []string{"presto", "blink", "netfront&netfront-extra-ports=843,844"} {
		for _, addr := range []string{"omhy://PRIVATE-AUTH@edge:57043?mport=50000-60000&", "hy2://PRIVATE-AUTH@edge:50000-60000?", "hy2://PRIVATE-AUTH@edge?mport=57043&"} {
			link := addr + "obfs=" + obfs + "&obfs-password=" + omhySecret
			r, err := ParseText(link)
			if err != nil || len(r.Nodes) != 0 || len(r.Skipped) != 1 {
				t.Fatalf("expected a skipped %s node with %s", obfs, addr)
			}
			reason := r.Skipped[0].Reason
			if !strings.Contains(reason, "固定端口") || strings.Contains(reason, "PRIVATE-AUTH") || strings.Contains(reason, omhySecret) {
				t.Errorf("missing safe fixed-port guidance for %s with %s", obfs, addr)
			}
		}
	}
}

func TestOMHYImportRejectsLossAndConflicts(t *testing.T) {
	for _, query := range []string{
		"pinSHA256=abc", "require-pqc=1&require-pqc=1", "require-mldsa=0&require-mldsa=1", "pqc-group=unknown", "ech=/tmp/ech", "ech=AAAA", "ech=%zz", "require-pqc=maybe", "require-pqc=", "insecure=1&mldsa-ca=MAMCAQE", "mldsa-ca=/tmp/ca", "mldsa-ca=MAMCAQE&mldsa-ca=MAMCAQE", "alpn=h3", "ca=x", "unknown=1", "security=none", "fast-open=yes", "congestion=bbr&slow-start=hystart%2B%2B", "congestion=copa&bbr-profile=standard", "hop-interval=30s", "mport=3000-4000&obfs=presto", "blink-fragmentation=1", "obfs=gecko&blink-max-packet-size=1320", "obfs=blink&gecko-max-packet-size=1400", "obfs=blink&blink-fragmentation=true", "obfs=blink&blink-padding-max=1.5", "obfs=carakan&carakan-target-entropy=NaN", "obfs=goanna&carakan-target-entropy=4", "obfs=netfront&netfront-extra-ports=443,8443", "obfs=netfront&netfrontlite-extra-ports=8443,9443", "obfs=netfront&netfront-extra-ports=8443,9443&netfront-extra-ports=8443,9443", "obfs=netfront&netfront-extra-ports=8443,8443", "obfs=netfront&netfront-extra-ports=8443,9443&netfrontlite-extra-ports=6443,5443", "obfs=netfront&netfront-extra-ports=8443,65536",
	} {
		if strings.Contains(query, "obfs=") {
			query += "&obfs-password=" + omhySecret
		}
		r, err := ParseText("omhy://PRIVATE-AUTH@edge:443?" + query)
		if err != nil || len(r.Nodes) != 0 || len(r.Skipped) != 1 || r.Skipped[0].Reason == "" || strings.Contains(r.Skipped[0].Reason, "PRIVATE-AUTH") || strings.Contains(r.Skipped[0].Reason, omhySecret) {
			t.Errorf("unsafe handling of %s", query)
		}
	}
}

func TestOMHYExtensionOptionsAndExportGuards(t *testing.T) {
	for _, kind := range []string{"bbr", "bbr3", "reno", "cubic", "copa", "geodesic"} {
		query := "congestion=" + kind
		if kind == "reno" || kind == "cubic" {
			query += "&slow-start=hystart%2B%2B"
		}
		_, o := one(t, "hy2://pw@edge?"+query)
		if o["type"] != "oh-my-hysteria" || o["congestion"] != kind || strings.Contains(query, "slow-start") && o["slow_start"] != "hystart++" {
			t.Fatalf("lost congestion: %v", o)
		}
	}
	for _, suffix := range []string{"?congestion=bbr3", "?fast-open=false", "?disable-path-mtu-discovery=1", "?disable-loss-compensation=0", "?disable-chrome-parrot=false", "?upmbps=100", "?down=200", "?bbr-profile=standard", ":3000-3010?hop-interval=5s&hop-interval-max=10s", "?obfs=gecko&obfs-password=secret&gecko-max-packet-size=1200"} {
		node, _ := one(t, "omhy://pw@edge"+suffix)
		checkOMHYRoundTrip(t, node, "singbox")
		for _, format := range []string{"uri", "base64", "clash"} {
			if text, err := Export([]spec.Node{node}, nil, format); err == nil || text != "" || !strings.Contains(err.Error(), "JSON") {
				t.Errorf("%s: did not give JSON guidance for %s", format, suffix)
			}
		}
	}
}

func TestOMHYFastOpenAliasesObfsNoneAndUserShape(t *testing.T) {
	for _, tc := range []struct {
		link string
		want bool
	}{
		{"hy2://pw@edge?fastopen=1", true},
		{"hy2://pw@edge?fast_open=0", false},
		{"omhy://pw@edge?fastopen=true", true},
		{"omhy://pw@edge?fast_open=false", false},
		{"omhy://pw@edge?fast-open=1&fastopen=true&fast_open=1", true},
	} {
		_, o := one(t, tc.link)
		if o["type"] != "oh-my-hysteria" || o["fast_open"] != tc.want {
			t.Fatalf("%s: got %+v", tc.link, o)
		}
	}
	for _, bad := range []string{
		"omhy://PRIVATE-AUTH@edge?fast-open=1&fastopen=0",
		"omhy://PRIVATE-AUTH@edge?fast_open=1&fastopen=false",
		"hy2://PRIVATE-AUTH@edge?fastopen=yes",
		"omhy://PRIVATE-AUTH@edge?obfs=plain&obfs-password=secret",
		"omhy://PRIVATE-AUTH@edge?obfs=none&blink-fragmentation=1",
	} {
		r, err := ParseText(bad)
		if err != nil || len(r.Nodes) != 0 || len(r.Skipped) != 1 || strings.Contains(r.Skipped[0].Reason, "PRIVATE-AUTH") {
			t.Fatalf("expected safe rejection for %s, got err=%v skipped=%+v", bad, err, r.Skipped)
		}
	}
	for _, link := range []string{
		"omhy://pw@edge?obfs=none",
		"omhy://pw@edge?obfs=plain",
		"hy2://pw@edge:57043?mport=50000-60000&obfs=plain&hop-interval=30s&hop-interval-max=60s&require-pqc=1",
	} {
		_, o := one(t, link)
		if o["type"] != "oh-my-hysteria" || o["obfs"] != nil {
			t.Fatalf("%s: unexpected mapping %+v", link, o)
		}
	}
	prestoKey := strings.Repeat("p", 43)
	pin := strings.Repeat("ab", 32)
	userNode, o := one(t, "hy2://pw@198.51.100.1:33787?obfs=presto&obfs-password="+prestoKey+"&sni=198.51.100.1&insecure=1&pinSHA256="+pin+"#UserOMH")
	if o["type"] != "oh-my-hysteria" || o["server"] != "198.51.100.1" || o["server_port"] != float64(33787) {
		t.Fatalf("user shape mismatch: %+v", o)
	}
	checkOMHYRoundTrip(t, userNode, "uri")
	checkOMHYRoundTrip(t, userNode, "singbox")
}
