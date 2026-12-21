package convert

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestNEWP06HTTPArrayHeadersMultiPeerWireGuardAnyTLSAndDuplicateNames(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	clashYAML := strings.Join([]string{
		"proxies:",
		"  - name: HTTP-Arr",
		"    type: vmess",
		"    server: cdn.example.com",
		"    port: 80",
		"    uuid: 11111111-1111-1111-1111-111111111111",
		"    alterId: 0",
		"    cipher: auto",
		"    network: http",
		"    http-opts:",
		"      path: [\"/v2\"]",
		"      headers:",
		"        Host: [\"a.example.com\", \"b.example.com\"]",
		"  - name: WG-Multi",
		"    type: wireguard",
		"    ip: 10.0.0.2/32",
		"    private-key: " + key,
		"    peers:",
		"      - server: wg1.example.com",
		"        port: 51820",
		"        public-key: " + key,
		"        allowed-ips: [\"0.0.0.0/0\"]",
		"      - server: wg2.example.com",
		"        port: 51821",
		"        public-key: " + key,
		"        allowed-ips: [\"::/0\"]",
		"  - name: AnyTLS-Pool",
		"    type: anytls",
		"    server: any.example.com",
		"    port: 443",
		"    password: secret",
		"    sni: any.example.com",
		"    idle-session-check-interval: 30",
		"    idle-session-timeout: 60s",
		"    min-idle-session: 2",
		"  - name: 剩余流量提示",
		"    type: socks5",
		"    server: 198.51.100.1",
		"    port: 1080",
		"  - name: 剩余流量提示",
		"    type: socks5",
		"    server: 198.51.100.2",
		"    port: 1080",
	}, "\n")

	res, err := ParseText(clashYAML)
	if err != nil {
		t.Fatalf("ParseText failed: %v", err)
	}
	if len(res.Nodes) != 5 || len(res.Skipped) != 0 {
		t.Fatalf("expected 5 nodes with 0 skipped, got %d nodes, skipped=%+v", len(res.Nodes), res.Skipped)
	}
	// Verify WireGuard peers preserved in outbound JSON & re-exported.
	var wg map[string]any
	if err := json.Unmarshal(res.Nodes[1].Outbound, &wg); err != nil {
		t.Fatal(err)
	}
	peers, ok := wg["peers"].([]any)
	if !ok || len(peers) != 2 {
		t.Fatalf("expected 2 WireGuard peers preserved, got %#v", wg["peers"])
	}
	// Verify AnyTLS session pool fields preserved.
	var anytls map[string]any
	if err := json.Unmarshal(res.Nodes[2].Outbound, &anytls); err != nil {
		t.Fatal(err)
	}
	if anytls["idle_session_check_interval"] != "30s" || anytls["idle_session_timeout"] != "60s" {
		t.Fatalf("expected AnyTLS session pool fields, got %#v", anytls)
	}
	// Verify duplicate node names deduplicated instead of rejecting whole sub.
	if res.Nodes[3].Tag != "剩余流量提示" || res.Nodes[4].Tag != "剩余流量提示 (2)" {
		t.Fatalf("expected deduplicated tags, got %q and %q", res.Nodes[3].Tag, res.Nodes[4].Tag)
	}
}

func TestClashXHTTPWithOptsImportsForXrayBridge(t *testing.T) {
	yamlText := strings.Join([]string{
		"proxies:",
		"  - name: XHTTP-Node",
		"    type: vless",
		"    server: cdn.example.com",
		"    port: 443",
		"    uuid: 11111111-1111-1111-1111-111111111111",
		"    encryption: mlkem768x25519plus.native.0rtt.example.com",
		"    tls: true",
		"    network: xhttp",
		"    xhttp-opts:",
		"      path: /xhttp",
		"      host: edge.example.com",
		"      mode: auto",
		"  - name: Good-Socks",
		"    type: socks5",
		"    server: 198.51.100.1",
		"    port: 1080",
	}, "\n")
	res, err := ParseText(yamlText)
	if err != nil {
		t.Fatalf("ParseText failed: %v", err)
	}
	if len(res.Nodes) != 2 || len(res.Skipped) != 0 {
		t.Fatalf("expected 2 imported + 0 skipped, got nodes=%d skipped=%+v", len(res.Nodes), res.Skipped)
	}
	var ob map[string]any
	_ = json.Unmarshal(res.Nodes[0].Outbound, &ob)
	tr, _ := ob["transport"].(map[string]any)
	if tr["type"] != "xhttp" || tr["path"] != "/xhttp" || tr["host"] != "edge.example.com" || ob["encryption"] != "mlkem768x25519plus.native.0rtt.example.com" {
		t.Fatalf("unexpected XHTTP outbound: %+v", ob)
	}
	exported, err := Export(res.Nodes[:1], nil, "clash")
	if err != nil || !strings.Contains(exported, "network: xhttp") || !strings.Contains(exported, "xhttp-opts:") {
		t.Fatalf("expected clash export for xhttp, err=%v\n%s", err, exported)
	}
}

func TestV060ShadowTLSAndSnellClashImportAndExport(t *testing.T) {
	yamlText := strings.Join([]string{
		"proxies:",
		"  - name: STLS-v3",
		"    type: shadowtls",
		"    server: stls.example.com",
		"    port: 443",
		"    version: 3",
		"    password: stls-password",
		"    sni: sni.example.com",
		"  - name: Snell-v4",
		"    type: snell",
		"    server: snell.example.com",
		"    port: 8443",
		"    version: 4",
		"    psk: snell-psk",
		"    obfs-opts:",
		"      mode: http",
		"      host: cdn.example.com",
	}, "\n")
	res, err := ParseText(yamlText)
	if err != nil {
		t.Fatalf("ParseText failed: %v", err)
	}
	if len(res.Nodes) != 2 || len(res.Skipped) != 0 {
		t.Fatalf("expected 2 nodes (shadowtls + snell) with 0 skipped, got nodes=%d skipped=%+v", len(res.Nodes), res.Skipped)
	}
	var stls, snell map[string]any
	_ = json.Unmarshal(res.Nodes[0].Outbound, &stls)
	_ = json.Unmarshal(res.Nodes[1].Outbound, &snell)
	if stls["type"] != "shadowtls" || stls["version"] != float64(3) {
		t.Fatalf("unexpected shadowtls outbound: %#v", stls)
	}
	if snell["type"] != "snell" || snell["version"] != float64(4) || snell["psk"] != "snell-psk" || snell["obfs_mode"] != "http" {
		t.Fatalf("unexpected snell outbound: %#v", snell)
	}
	// Verify Clash YAML export succeeds for both.
	exported, err := Export(res.Nodes, nil, "clash")
	if err != nil || !strings.Contains(exported, "type: shadowtls") || !strings.Contains(exported, "type: snell") {
		t.Fatalf("Export clash failed: err=%v\n%s", err, exported)
	}
}
