package convert

import (
	"encoding/json"
	"testing"
)

func TestCompatibilitySS2022UoTAndPlugin(t *testing.T) {
	// SS2022 + UoT + obfs-local via SIP002 URI
	uri := "ss://MjAyMi1ibGFrZTMtYWVzLTEyOC1nY206MDEyMzQ1Njc4OWFiY2RlZg==@example.com:8388?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dcdn.example.com&uot=1#SS2022"
	res, err := ParseText(uri)
	if err != nil || len(res.Nodes) != 1 {
		t.Fatalf("failed to parse SS2022 URI: err=%v skipped=%+v", err, res.Skipped)
	}
	var ob map[string]any
	_ = json.Unmarshal(res.Nodes[0].Outbound, &ob)
	if ob["method"] != "2022-blake3-aes-128-gcm" || ob["udp_over_tcp"] != true || ob["plugin"] != "obfs-local" {
		t.Fatalf("unexpected SS2022 outbound: %+v", ob)
	}

	// Clash SS with plugin-opts map & udp-over-tcp
	clashYAML := `
proxies:
  - name: SS-Clash
    type: ss
    server: ss.example.com
    port: 443
    cipher: 2022-blake3-aes-256-gcm
    password: secret-password
    udp-over-tcp: true
    plugin: obfs
    plugin-opts:
      mode: tls
      host: cdn.example.com
`
	res2, err := ParseText(clashYAML)
	if err != nil || len(res2.Nodes) != 1 {
		t.Fatalf("failed to parse Clash SS2022: err=%v skipped=%+v", err, res2.Skipped)
	}
}

func TestCompatibilityHysteria2PortsBandwidthAndClashALPN(t *testing.T) {
	uri := "hysteria2://pass123@hy2.example.com:443?sni=hy2.example.com&mport=20000-50000&hop_interval=30&upmbps=50Mbps&downmbps=100Mbps&alpn=h3#HY2"
	res, err := ParseText(uri)
	if err != nil || len(res.Nodes) != 1 {
		t.Fatalf("failed to parse Hysteria2 mport URI: err=%v skipped=%+v", err, res.Skipped)
	}
	var ob map[string]any
	_ = json.Unmarshal(res.Nodes[0].Outbound, &ob)
	ports, _ := ob["server_ports"].([]any)
	if len(ports) != 1 || ports[0] != "20000:50000" || ob["hop_interval"] != "30s" || ob["up_mbps"] != float64(50) {
		t.Fatalf("unexpected Hysteria2 outbound: %+v", ob)
	}

	clashYAML := `
proxies:
  - name: HY2-Clash
    type: hysteria2
    server: hy2.example.com
    port: 443
    ports: 20000-50000
    hop-interval: 30
    password: pass
    up: "50 Mbps"
    down: "200 Mbps"
    alpn:
      - h3
    tfo: true
    ip-version: ipv4-prefer
  - name: Plain-VMess-Residual
    type: vmess
    server: v.example.com
    port: 80
    uuid: 11111111-1111-1111-1111-111111111111
    alterId: 0
    cipher: auto
    tls: false
    skip-cert-verify: true
    client-fingerprint: chrome
`
	res2, err := ParseText(clashYAML)
	if err != nil || len(res2.Nodes) != 2 {
		t.Fatalf("expected 2 Clash nodes, got %d err=%v skipped=%+v", len(res2.Nodes), err, res2.Skipped)
	}
}

func TestCompatibilityWSEarlyDataTransportsTrojanRealityAndDuplicateParams(t *testing.T) {
	wsURI := "vless://11111111-1111-1111-1111-111111111111@cf.example.com:443?security=tls&type=ws&host=cf.example.com&path=%2Fws%3Fed%3D2048&fp=chrome&fp=chrome&packetEncoding=xudp#CF-WS"
	res, err := ParseText(wsURI)
	if err != nil || len(res.Nodes) != 1 {
		t.Fatalf("failed to parse VLESS WS ?ed=2048: err=%v skipped=%+v", err, res.Skipped)
	}
	var ob map[string]any
	_ = json.Unmarshal(res.Nodes[0].Outbound, &ob)
	tr := ob["transport"].(map[string]any)
	if tr["path"] != "/ws" || tr["max_early_data"] != float64(2048) || tr["early_data_header_name"] != "Sec-WebSocket-Protocol" || ob["packet_encoding"] != "xudp" {
		t.Fatalf("unexpected WS early data / packet_encoding: %+v", ob)
	}

	httpUpgrade := "vless://11111111-1111-1111-1111-111111111111@hu.example.com:443?security=tls&type=httpupgrade&host=hu.example.com&path=%2Fhu#HU"
	if res, err := ParseText(httpUpgrade); err != nil || len(res.Nodes) != 1 {
		t.Fatalf("httpupgrade failed: err=%v skipped=%+v", err, res.Skipped)
	}

	trojanReality := "trojan://secret@tr.example.com:443?security=reality&sni=sni.example.com&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=1a2b&type=grpc&mode=multi&serviceName=svc#Trojan-Reality"
	if res, err := ParseText(trojanReality); err != nil || len(res.Nodes) != 1 {
		t.Fatalf("Trojan Reality + gRPC multi failed: err=%v skipped=%+v", err, res.Skipped)
	}

	xhttp := "vless://11111111-1111-1111-1111-111111111111@xh.example.com:443?security=tls&type=xhttp&host=cdn.example.com&path=%2Fxh&mode=packet-up#XH"
	resXH, err := ParseText(xhttp)
	if err != nil || len(resXH.Nodes) != 1 || len(resXH.Skipped) != 0 {
		t.Fatalf("expected XHTTP import for xray bridge, got nodes=%d skipped=%+v err=%v", len(resXH.Nodes), resXH.Skipped, err)
	}
	var xhOb map[string]any
	_ = json.Unmarshal(resXH.Nodes[0].Outbound, &xhOb)
	xhTr := xhOb["transport"].(map[string]any)
	if xhTr["type"] != "xhttp" || xhTr["path"] != "/xh" || xhTr["host"] != "cdn.example.com" || xhTr["mode"] != "packet-up" {
		t.Fatalf("unexpected xhttp outbound: %+v", xhOb)
	}
}

func TestCompatibilityMultiplexECHAndWireGuardBase64Reserved(t *testing.T) {
	clashYAML := `
proxies:
  - name: VLESS-Mux-Frag
    type: vless
    server: mux.example.com
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    tls: true
    tls-fragment: true
    smux:
      enabled: true
      protocol: h2mux
      max-connections: 4
      padding: true
  - name: WG-WARP
    type: wireguard
    server: 203.0.113.1
    port: 2408
    ip: 172.16.0.2/32
    private-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
    public-key: BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=
    reserved: "AAAA"
    persistent-keepalive: 25
    workers: 2
`
	res, err := ParseText(clashYAML)
	if err != nil || len(res.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d err=%v skipped=%+v", len(res.Nodes), err, res.Skipped)
	}
}
