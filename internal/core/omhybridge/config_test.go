package omhybridge

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"ferry/internal/spec"
	"gopkg.in/yaml.v3"
)

const testECH = "AEX+DQBBWQAgACCSoBIz2yIYUYzLu7wk3yBoavQXs3OI3mRg6UARl0d3CQAEAAEAAQASY2xvdWRmbGFyZS1lY2guY29tAAA="
const obfsSecret = "0123456789abcdefghijklmnopqrstuv"

var testEndpoint = Endpoint{NodeID: "one", Port: 12345, Username: "local-user", Password: "local-pass"}

func clientNode(id, auth string, extra map[string]any) spec.Node {
	o := map[string]any{"type": "oh-my-hysteria", "server": "edge.example", "server_port": 443, "password": auth, "tls": map[string]any{"enabled": true}}
	for key, v := range extra {
		o[key] = v
	}
	if o["server_ports"] != nil {
		delete(o, "server_port")
	}
	raw, err := json.Marshal(o)
	if err != nil {
		panic(err)
	}
	return spec.Node{ID: id, Tag: id, Outbound: raw}
}

func clientMap(t *testing.T, node spec.Node) map[string]any {
	t.Helper()
	raw, err := BuildClientConfig(node, testEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if yaml.Unmarshal(raw, &cfg) != nil {
		t.Fatal("invalid generated YAML")
	}
	return cfg
}

func TestServerAddressPrefersHoppingRange(t *testing.T) {
	o := map[string]any{"server": "edge.example", "server_port": float64(57043), "server_ports": []any{"50000:60000"}}
	if got := serverAddress(o); got != "edge.example:50000-60000" {
		t.Fatalf("unexpected hopping address %s", got)
	}
}

func TestBuildClientConfigUpstreamFields(t *testing.T) {
	node := clientNode("one", "true: a#b", map[string]any{
		"server": "2001:db8::1", "server_ports": []string{"1000:2000", "3000:4000"}, "hop_interval": "10s", "hop_interval_max": "30s",
		"obfs":                       map[string]any{"type": "gecko", "password": obfsSecret, "min_packet_size": 560, "max_packet_size": 1300},
		"tls":                        map[string]any{"enabled": true, "insecure": false, "server_name": "example.net", "pin_sha256": strings.Repeat("AA:", 31) + "AA", "mldsa_ca": "MAMCAQE=", "require_mldsa": true, "ech": testECH},
		"disable_path_mtu_discovery": true, "disable_chrome_parrot": false, "require_pqc": true, "pqc_group": "X25519MLKEM768",
		"congestion": "cubic", "slow_start": "hystart++", "up_mbps": 15, "down_mbps": 35, "disable_loss_compensation": true, "fast_open": true})
	got := clientMap(t, node)
	want := map[string]any{
		"server": "[2001:db8::1]:1000-2000,3000-4000", "auth": "true: a#b", "lazy": true, "fastOpen": true,
		"socks5":     map[string]any{"listen": "127.0.0.1:12345", "username": "local-user", "password": "local-pass", "disableUDP": false},
		"transport":  map[string]any{"type": "udp", "udp": map[string]any{"minHopInterval": "10s", "maxHopInterval": "30s"}},
		"obfs":       map[string]any{"type": "gecko", "gecko": map[string]any{"password": obfsSecret, "minPacketSize": 560, "maxPacketSize": 1300}},
		"tls":        map[string]any{"sni": "example.net", "insecure": false, "pinSHA256": strings.Repeat("a", 64), "mldsaCA": "MAMCAQE", "requireMLDSA": true, "ech": testECH},
		"quic":       map[string]any{"disablePathMTUDiscovery": true, "disableChromeParrot": false, "requirePQC": true, "pqcGroup": "X25519MLKEM768"},
		"congestion": map[string]any{"type": "cubic", "slowStart": "hystart++"}, "bandwidth": map[string]any{"up": "15 mbps", "down": "35 mbps", "disableLossCompensation": true},
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected key count %d", len(got))
	}
	for key, v := range want {
		if !reflect.DeepEqual(got[key], v) {
			t.Errorf("wrong YAML field %s", key)
		}
	}
}

func TestBuildClientConfigFixedIntervalAndObfuscation(t *testing.T) {
	cfg := clientMap(t, clientNode("one", "12345", map[string]any{"server_ports": []string{"1000:2000"}, "hop_interval": "10s", "bbr_profile": "aggressive", "congestion": "bbr3"}))
	if !reflect.DeepEqual(cfg["transport"].(map[string]any)["udp"], map[string]any{"hopInterval": "10s"}) || cfg["auth"] != "12345" || cfg["congestion"].(map[string]any)["bbrProfile"] != "aggressive" {
		t.Fatal("fixed hopping, bbr or string auth lost")
	}
	for _, kind := range strings.Fields("salamander gecko goanna blink presto prestolite prestokmac prestolitekmac prestoaegis prestoliteaegis prestoaegiskmac prestoliteaegiskmac netfront netfrontlite trident carakan servo tasman mariner") {
		t.Run(kind, func(t *testing.T) {
			o := map[string]any{"type": kind, "password": obfsSecret}
			want := map[string]any{"password": obfsSecret}
			switch kind {
			case "blink":
				o["max_packet_size"], o["fragmentation"], o["padding_max"], o["junk_packets"] = 1200, true, 0, 2
				want["maxPacketSize"], want["fragmentation"], want["paddingMax"], want["junkPackets"] = 1200, true, 0, 2
			case "carakan":
				o["target_entropy"], want["targetEntropy"] = 5.25, 5.25
			case "netfront", "netfrontlite":
				o["extra_ports"] = []int{444, 445}
				want["extraPorts"] = []any{444, 445}
			}
			cfg := clientMap(t, clientNode("one", "false", map[string]any{"obfs": o}))
			if cfg["server"] != "edge.example:443" || cfg["auth"] != "false" || !reflect.DeepEqual(cfg["obfs"], map[string]any{"type": kind, kind: want}) {
				t.Fatal("obfs or scalar mismatch")
			}
		})
	}
}

func TestBuildClientConfigRejectsUnsafeInputs(t *testing.T) {
	valid := clientNode("one", "private-auth", nil)
	for _, ep := range []Endpoint{{Port: 42, Username: "u"}, {Port: 42, Password: "p"}, {Username: "u", Password: "p"}} {
		if _, err := BuildClientConfig(valid, ep); err == nil {
			t.Fatal("unauthenticated listener")
		}
	}
	detour := valid
	detour.Detour = "relay"
	for _, n := range []spec.Node{detour, clientNode("one", "private-auth", map[string]any{"tls": map[string]any{"enabled": true, "ech": "secret-file"}}), clientNode("one", "private-auth", map[string]any{"type": "hysteria2"})} {
		if data, err := BuildClientConfig(n, testEndpoint); err == nil || data != nil || strings.Contains(err.Error(), "private-auth") || strings.Contains(err.Error(), "secret-file") {
			t.Fatal("unsafe config accepted or error disclosed credentials")
		}
	}
}
