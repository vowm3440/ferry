package spec

import (
	"encoding/json"
	"strconv"
	"testing"
)

func testSocksNode(id, tag, detour string) Node {
	return Node{
		ID: id, Tag: tag, Detour: detour,
		Outbound: json.RawMessage(`{"type":"socks","server":"127.0.0.1","server_port":1080,"version":"5"}`),
	}
}

func TestDetourValidation(t *testing.T) {
	// Valid 4-hop chain: n5 -> n4 -> n3 -> n2 -> n1
	s := Default()
	s.Nodes = []Node{
		testSocksNode("n1", "N1", ""),
		testSocksNode("n2", "N2", "n1"),
		testSocksNode("n3", "N3", "n2"),
		testSocksNode("n4", "N4", "n3"),
		testSocksNode("n5", "N5", "n4"),
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("合法 4 跳链式代理被拒绝: %v", err)
	}

	// 5-hop chain must be rejected
	s.Nodes = append(s.Nodes, testSocksNode("n6", "N6", "n5"))
	if err := s.Validate(); err == nil {
		t.Fatal("5 跳链式代理应被拒绝")
	}

	// Node -> Group -> Node (valid)
	s = Default()
	s.Nodes = []Node{
		testSocksNode("n1", "Relay", ""),
		testSocksNode("n2", "Exit", "g1"),
	}
	s.Groups = []Group{{ID: "g1", Name: "Relays", Type: "select", Members: []string{"n1"}}}
	if err := s.Validate(); err != nil {
		t.Fatalf("合法节点->分组链式代理被拒绝: %v", err)
	}

	// Indirect cycle: n1 -> g1 -> n2 -> g2 -> n1
	s.Nodes = []Node{
		testSocksNode("n1", "N1", "g1"),
		testSocksNode("n2", "N2", "g2"),
	}
	s.Groups = []Group{
		{ID: "g1", Name: "G1", Type: "select", Members: []string{"n2"}},
		{ID: "g2", Name: "G2", Type: "select", Members: []string{"n1"}},
	}
	if err := s.Validate(); err == nil {
		t.Fatal("节点->分组间接环应被拒绝")
	}

	// Forbidden targets: direct, __direct, block, self, missing
	for _, badTarget := range []string{"direct", "__direct", "block", "reject", "n1", "missing"} {
		bad := Default()
		bad.Nodes = []Node{testSocksNode("n1", "N1", badTarget)}
		if err := bad.Validate(); err == nil {
			t.Errorf("非法 detour 目标 %q 应被拒绝", badTarget)
		}
	}

	// Conflicting Node.Detour vs outbound.detour
	conflict := Default()
	conflict.Nodes = []Node{
		testSocksNode("n1", "N1", ""),
		testSocksNode("n2", "N2", ""),
		{
			ID: "n3", Tag: "N3", Detour: "n1",
			Outbound: json.RawMessage(`{"type":"socks","server":"127.0.0.1","server_port":1080,"detour":"n2"}`),
		},
	}
	if err := conflict.Validate(); err == nil {
		t.Fatal("冲突的 Node.Detour 与 outbound.detour 应被拒绝")
	}
}

func TestExtraInboundsValidation(t *testing.T) {
	s := Default()
	s.Nodes = []Node{testSocksNode("n1", "JP", "")}
	s.Groups = []Group{{ID: "g1", Name: "Auto", Type: "select", Members: []string{"n1"}}}
	s.Inbound.ExtraInbounds = []PortBinding{
		{ID: "jp", Name: "日本出口", Port: 7891, Target: "n1", Enabled: true},
		{ID: "grp", Name: "分组出口", Port: 7892, AllowLAN: true, Target: "g1", Enabled: true},
		{ID: "dir", Name: "直连口", Port: 7893, Target: "direct", Enabled: true},
		{ID: "blk", Name: "拦截口", Port: 7894, Target: "block", Enabled: true},
		{ID: "off", Name: "停用重复端口", Port: 7891, Target: "n1", Enabled: false},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("合法额外入站配置被拒绝: %v", err)
	}

	// Duplicate port with MixedPort
	dupMain := s
	dupMain.Inbound.ExtraInbounds = []PortBinding{{ID: "b1", Name: "冲突", Port: s.Inbound.MixedPort, Target: "n1", Enabled: true}}
	if err := dupMain.Validate(); err == nil {
		t.Fatal("与主 MixedPort 冲突应被拒绝")
	}

	// Duplicate port between two enabled bindings
	dupPeer := s
	dupPeer.Inbound.ExtraInbounds = []PortBinding{
		{ID: "b1", Name: "A", Port: 8001, Target: "n1", Enabled: true},
		{ID: "b2", Name: "B", Port: 8001, Target: "direct", Enabled: true},
	}
	if err := dupPeer.Validate(); err == nil {
		t.Fatal("已启用的额外入站端口冲突应被拒绝")
	}

	// Port < 1024
	lowPort := s
	lowPort.Inbound.ExtraInbounds = []PortBinding{{ID: "b1", Name: "低端口", Port: 80, Target: "n1", Enabled: true}}
	if err := lowPort.Validate(); err == nil {
		t.Fatal("小于 1024 的额外入站端口应被拒绝")
	}

	// Missing target
	badTarget := s
	badTarget.Inbound.ExtraInbounds = []PortBinding{{ID: "b1", Name: "孤儿", Port: 8080, Target: "nope", Enabled: true}}
	if err := badTarget.Validate(); err == nil {
		t.Fatal("不存在的额外入站目标应被拒绝")
	}

	// Exceeds MaxExtraInbounds (17)
	tooMany := s
	tooMany.Inbound.ExtraInbounds = make([]PortBinding, 0, MaxExtraInbounds+1)
	for i := 0; i < MaxExtraInbounds+1; i++ {
		tooMany.Inbound.ExtraInbounds = append(tooMany.Inbound.ExtraInbounds, PortBinding{
			ID: "b" + strconv.Itoa(i), Name: "P" + strconv.Itoa(i), Port: uint16(10000 + i), Target: "direct", Enabled: true,
		})
	}
	if err := tooMany.Validate(); err == nil {
		t.Fatal("超过 16 条额外入站应被拒绝")
	}
}
