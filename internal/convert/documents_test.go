package convert

import (
	"testing"

	"ferry/internal/spec"
)

func TestClashDocumentPreservesGroupsAndTLS(t *testing.T) {
	input := `proxies:
  - name: vless-node
    type: vless
    server: edge.example.com
    port: 443
    uuid: 11111111-2222-4333-8444-555555555555
    tls: true
    servername: edge.example.com
    network: ws
    ws-opts:
      path: /ws
      headers:
        Host: cdn.example.com
proxy-groups:
  - name: Proxy
    type: select
    proxies: [vless-node, DIRECT]
`
	result, err := ParseText(input)
	if err != nil || len(result.Nodes) != 1 || len(result.Groups) != 1 {
		t.Fatalf("document: %v", err)
	}
	if result.Groups[0].Members[0] != result.Nodes[0].ID || result.Groups[0].Members[1] != "__direct" {
		t.Fatal("group references not preserved")
	}
	o := outbound(t, result.Nodes[0])
	if o["tls"].(map[string]any)["server_name"] != "edge.example.com" {
		t.Fatal("TLS server name lost")
	}
}

func TestSingboxAndSIP008Documents(t *testing.T) {
	for _, input := range []string{
		`{"outbounds":[{"tag":"node","type":"socks","server":"127.0.0.1","server_port":1080},{"type":"selector","tag":"Proxy","outbounds":["node","direct"]},{"type":"direct","tag":"direct"}]}`,
		`{"version":1,"servers":[{"remarks":"node","server":"edge.example.com","server_port":8388,"method":"aes-128-gcm","password":"synthetic"}]}`,
	} {
		result, err := ParseText(input)
		if err != nil || len(result.Nodes) != 1 {
			t.Fatalf("document import: %v", err)
		}
	}
}

func TestRejectsYAMLAliasesAndUnknownNodeFields(t *testing.T) {
	if _, err := ParseText("proxies: &all [*all]"); err == nil {
		t.Fatal("recursive YAML alias accepted")
	}
	result, err := ParseText(`{"outbounds":[{"type":"socks","tag":"unsafe","server":"127.0.0.1","server_port":1080,"detour":"foreign"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Nodes) != 0 || len(result.Skipped) != 1 {
		t.Fatal("unsupported outbound field silently discarded")
	}
}

func TestClashRealWorldAirportProxyGroupsToleranceAndGracefulSkip(t *testing.T) {
	input := `proxies:
  - name: HK-01
    type: socks5
    server: 198.51.100.1
    port: 1080
  - name: JP-01
    type: socks5
    server: 198.51.100.2
    port: 1081
  - name: Legacy-SSR
    type: ssr
    server: 198.51.100.3
    port: 8388
proxy-groups:
  - name: Proxy
    type: select
    icon: https://cp.example.com/proxy.png
    hidden: false
    disable-udp: false
    proxies: [Auto, Fallback, LoadBalance, HK-01, Legacy-SSR, DIRECT, PASS]
  - name: Auto
    type: url-test
    url: https://cp.example.com/generate_204
    interval: 300
    tolerance: 50
    lazy: true
    proxies: [HK-01, JP-01, Legacy-SSR]
  - name: Fallback
    type: fallback
    url: https://cp.example.com/generate_204
    interval: 300
    proxies: [HK-01, JP-01]
  - name: AdBlock
    type: select
    proxies: [REJECT, REJECT-DROP, DIRECT]
  - name: LoadBalance
    type: load-balance
    strategy: round-robin
    proxies: [HK-01, JP-01]
  - name: OnlySkipped
    type: select
    proxies: [Legacy-SSR]
rules:
  - MATCH,Proxy
`
	result, err := ParseText(input)
	if err != nil {
		t.Fatalf("real-world Clash YAML must not fail: %v", err)
	}
	if len(result.Nodes) != 2 {
		t.Fatalf("expected 2 valid nodes, got %d", len(result.Nodes))
	}
	if len(result.Warnings) == 0 {
		t.Fatal("expected document rules warning in Warnings")
	}
	byName := map[string]int{}
	for i, g := range result.Groups {
		byName[g.Name] = i
	}
	for _, want := range []string{"Proxy", "Auto", "Fallback", "AdBlock"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("missing expected group %q; got groups=%+v", want, result.Groups)
		}
	}
	if _, ok := byName["LoadBalance"]; ok {
		t.Fatal("unsupported load-balance group should be skipped")
	}
	if _, ok := byName["OnlySkipped"]; ok {
		t.Fatal("empty group after pruning skipped nodes should be skipped")
	}
	auto := result.Groups[byName["Auto"]]
	if auto.Type != "urltest" || auto.Tolerance != 50 || len(auto.Members) != 2 {
		t.Fatalf("unexpected Auto group: %+v", auto)
	}
	fb := result.Groups[byName["Fallback"]]
	if fb.Type != "fallback" || fb.Tolerance < 1000 || len(fb.Members) != 2 {
		t.Fatalf("unexpected Fallback group: %+v", fb)
	}
	ad := result.Groups[byName["AdBlock"]]
	if len(ad.Members) != 2 || ad.Members[0] != "__block" || ad.Members[1] != "__direct" {
		t.Fatalf("unexpected AdBlock members (deduped __block + __direct): %+v", ad.Members)
	}
	// Validate the resulting RunSpec passes spec.Validate and round-trips through Export!
	if len(result.Skipped) < 3 {
		t.Fatalf("expected skipped entries for Legacy-SSR, LoadBalance, OnlySkipped; got %+v", result.Skipped)
	}
	cfg := spec.Default()
	cfg.Nodes, cfg.Groups = result.Nodes, result.Groups
	if err := cfg.Validate(); err != nil {
		t.Fatalf("parsed real-world Clash YAML failed spec.Validate: %v", err)
	}
	for _, format := range []string{"clash", "singbox"} {
		if _, err := Export(result.Nodes, result.Groups, format); err != nil {
			t.Fatalf("Export(%s) failed for real-world Clash groups: %v", format, err)
		}
	}
}
