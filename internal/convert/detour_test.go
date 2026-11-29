package convert

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClashAndSingboxDetourRoundTrip(t *testing.T) {
	clashYAML := `
proxies:
  - name: Relay-HK
    type: socks5
    server: 198.51.100.1
    port: 1080
  - name: Exit-JP
    type: socks5
    server: 198.51.100.2
    port: 1081
    dialer-proxy: Relay-HK
  - name: Broken-Chain
    type: socks5
    server: 198.51.100.3
    port: 1082
    dialer-proxy: DoesNotExist
proxy-groups:
  - name: Main
    type: select
    proxies:
      - Exit-JP
      - Relay-HK
`
	res, err := ParseText(clashYAML)
	if err != nil {
		t.Fatalf("解析 Clash YAML 失败: %v", err)
	}
	if len(res.Nodes) != 2 {
		t.Fatalf("期望导入 2 个节点，实际 %d", len(res.Nodes))
	}
	if len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Reason, "前置代理目标不存在") {
		t.Fatalf("缺失前置代理未附带清晰跳过原因: %+v", res.Skipped)
	}
	var relayID, exitDetour string
	for _, n := range res.Nodes {
		if n.Tag == "Relay-HK" {
			relayID = n.ID
		}
		if n.Tag == "Exit-JP" {
			exitDetour = n.Detour
		}
	}
	if relayID == "" || exitDetour != relayID {
		t.Fatalf("Exit-JP detour=%q, 期望 %q", exitDetour, relayID)
	}

	// Export back to Clash YAML and verify dialer-proxy preserved
	exportedClash, err := Export(res.Nodes, res.Groups, "clash")
	if err != nil {
		t.Fatalf("导出 Clash YAML 失败: %v", err)
	}
	if !strings.Contains(exportedClash, "dialer-proxy: Relay-HK") {
		t.Fatalf("导出的 Clash YAML 缺少 dialer-proxy:\n%s", exportedClash)
	}

	// Export to sing-box JSON and re-import
	exportedSB, err := Export(res.Nodes, res.Groups, "singbox")
	if err != nil {
		t.Fatalf("导出 sing-box JSON 失败: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(exportedSB), &doc); err != nil {
		t.Fatalf("sing-box JSON 解析失败: %v", err)
	}
	if !strings.Contains(exportedSB, `"detour": "Relay-HK"`) {
		t.Fatalf("导出的 sing-box JSON 缺少 detour:\n%s", exportedSB)
	}
	reimported, err := ParseText(exportedSB)
	if err != nil {
		t.Fatalf("重导 sing-box JSON 失败: %v", err)
	}
	if len(reimported.Nodes) != 2 {
		t.Fatalf("重导期望 2 个节点，实际 %d", len(reimported.Nodes))
	}
	var reRelayID, reExitDetour string
	for _, n := range reimported.Nodes {
		if n.Tag == "Relay-HK" {
			reRelayID = n.ID
		}
		if n.Tag == "Exit-JP" {
			reExitDetour = n.Detour
		}
	}
	if reExitDetour != reRelayID {
		t.Fatalf("重导后 detour 不一致: got %q want %q", reExitDetour, reRelayID)
	}
}

func TestDetourImportCycleSkipped(t *testing.T) {
	singboxJSON := `{
		"outbounds": [
			{"type":"socks","tag":"A","server":"198.51.100.1","server_port":1080,"detour":"B"},
			{"type":"socks","tag":"B","server":"198.51.100.2","server_port":1081,"detour":"A"}
		]
	}`
	res, err := ParseText(singboxJSON)
	if err != nil {
		t.Fatalf("解析含环 sing-box JSON 失败: %v", err)
	}
	if len(res.Skipped) == 0 {
		t.Fatal("含环链式节点应产生跳过告警")
	}
}
