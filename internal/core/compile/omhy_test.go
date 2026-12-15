package compile

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
	corejson "github.com/sagernet/sing/common/json"
)

func omhyNode() spec.Node {
	return spec.Node{ID: "omhy", Tag: "OMHY", Outbound: []byte(`{"type":"oh-my-hysteria","server":"edge.example","server_ports":["443:450"],"password":"remote-secret","tls":{"enabled":true},"require_pqc":true}`)}
}

func TestOMHYCompilesOnlyToBlockOrLoopback(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{omhyNode()}
	opts, err := Compile(s)
	if err != nil {
		t.Fatal(err)
	}
	if o := opts.Outbounds[0]; o.Type != "block" || o.Tag != "omhy" {
		t.Fatal("unconfigured OMHY must fail closed")
	}
	eps := map[string]BridgeEndpoint{"omhy": {Port: 42346, Username: "loop-user", Password: "loop-pw"}}
	opts, err = CompileWithBridge(s, eps)
	if err != nil {
		t.Fatal(err)
	}
	ob := opts.Outbounds[0]
	ep, ok := ob.Options.(*option.SOCKSOutboundOptions)
	if !ok || ob.Type != "socks" || ob.Tag != "omhy" || ep.Server != "127.0.0.1" || ep.Version != "5" || ep.ServerPort != 42346 || ep.Username != "loop-user" || ep.Password != "loop-pw" {
		t.Fatal("wrong loopback endpoint")
	}
	raw, err := corejson.Marshal(opts)
	if err != nil || strings.Contains(string(raw), "remote-secret") || strings.Contains(string(raw), "edge.example") {
		t.Fatal("remote config reached embedded core")
	}
	s.Nodes = append(s.Nodes, fixture().Nodes[0])
	s.Nodes[0].Detour = "n1"
	if _, err := CompileWithBridge(s, eps); err == nil {
		t.Fatal("bridge detour ignored")
	}
}

func TestPreparedCompilationUsesOnlyValidatedOutbounds(t *testing.T) {
	config := fixture()
	config.Nodes = append(config.Nodes, omhyNode())
	config.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "client.exe"), SHA256: strings.Repeat("b", 64)}
	config.Inbound.Tun.Enabled = true
	plan, err := Prepare(config)
	if err != nil {
		t.Fatal(err)
	}
	config.Nodes[0].Outbound[0] = '!'
	config.Nodes[1].Outbound = nil
	for _, connected := range []bool{false, true} {
		var endpoints map[string]BridgeEndpoint
		want := "block"
		if connected {
			endpoints = map[string]BridgeEndpoint{"omhy": {Port: 42123, Username: "user", Password: "pass"}}
			want = "socks"
		}
		options, meta, err := plan.Build(t.Context(), endpoints, BridgePaths{})
		if err != nil || len(options.Outbounds) < 2 || options.Outbounds[0].Type != "socks" || options.Outbounds[1].Type != want {
			t.Fatalf("invalid prepared outbounds for %s: %v", want, err)
		}
		if len(meta) != len(options.Route.Rules) || len(plan.OMHY) != 1 || len(plan.Xray) != 0 {
			t.Fatal("prepared bridge selection and routing disagree")
		}
	}
}

func TestOMHYTunRouteBeforePort53Hijack(t *testing.T) {
	s := fixture()
	s.Inbound.Tun.Enabled = true
	s.DNS.Strategy = "ipv4_only"
	n := omhyNode()
	n.Outbound = []byte(strings.Replace(string(n.Outbound), "443:450", "53:53", 1))
	s.Nodes = append(s.Nodes, n)
	bin := filepath.Join(t.TempDir(), "client+.exe")
	s.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: bin, SHA256: strings.Repeat("b", 64)}
	for _, tc := range []struct {
		bin, host   string
		port        uint16
		action, out string
	}{
		{bin, "203.0.113.10", 53, "route", "__direct"},
		{bin + ".bak", "203.0.113.10", 53, "hijack-dns", ""},
		{bin, "2001:db8::10", 443, "reject", ""},
	} {
		a, out := firstTerminalForProcess(t, s, "global", "__tun", tc.host, "udp", "", tc.port, tc.bin)
		if a != tc.action || out != tc.out {
			t.Errorf("port %d %s: got %s/%s", tc.port, tc.host, a, out)
		}
	}
}

func TestOMHYBootstrapPrecedesGlobalFakeIPOnlyForTunServer(t *testing.T) {
	s := fixture()
	s.Inbound.Tun.Enabled = true
	s.DNS.Mode = "fakeip"
	s.DNS.Hosts = []spec.HostEntry{{Domain: "custom.example", IPs: []string{"192.0.2.3"}}}
	s.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "client.exe"), SHA256: strings.Repeat("b", 64)}
	dup, ip := omhyNode(), omhyNode()
	dup.ID, dup.Tag, ip.ID, ip.Tag = "dup", "Dup", "ip", "IP"
	ip.Outbound = []byte(strings.Replace(string(ip.Outbound), "edge.example", "2001:db8::10", 1))
	s.Nodes = append(s.Nodes, omhyNode(), dup, ip)
	match := func(r map[string]any) bool {
		return r["server"] == "__dns_direct" && hasDNSStrings(r, "domain", "edge.example")
	}
	rules, options := phase3DNSRules(t, s)
	index := findDNSRule(rules, match)
	global := findDNSRule(rules, func(r map[string]any) bool { return r["clash_mode"] == "global" })
	if index < 1 || index >= global || rules[0]["server"] != "__dns_hosts" || !hasDNSStrings(rules[index], "inbound", "__tun") || !hasDNSStrings(rules[index], "query_type", "A", "AAAA") {
		t.Fatalf("missing exact bridge DNS rule between hosts and global mode: %v", rules)
	}
	assertPhase3BoxAccepts(t, options)
	for _, tc := range []string{"disabled", "no-tun", "ip-only"} {
		copy := s.Clone()
		switch tc {
		case "disabled":
			copy.OMHYBridge.Enabled = false
		case "no-tun":
			copy.Inbound.Tun.Enabled = false
		case "ip-only":
			copy.Nodes = []spec.Node{ip}
			copy.Groups = nil
		}
		rules, _ := phase3DNSRules(t, copy)
		if findDNSRule(rules, match) >= 0 {
			t.Errorf("unnecessary DNS override for %s", tc)
		}
	}
}

func TestOMHYBypassIsExactAndOnlyOnTun(t *testing.T) {
	for _, tc := range []string{"enabled", "disabled", "noTun", "noNodes"} {
		t.Run(tc, func(t *testing.T) {
			s := fixture()
			s.Inbound.Tun.Enabled = tc != "noTun"
			s.Route.BlockQUIC = true
			bin := filepath.Join(t.TempDir(), "Ferry (test)", "client+.exe")
			s.OMHYBridge = spec.XrayBridgeConfig{Enabled: tc != "disabled", BinaryPath: bin, SHA256: strings.Repeat("b", 64)}
			if tc != "noNodes" {
				s.Nodes = append(s.Nodes, omhyNode())
			}
			plan, err := Prepare(s)
			if err != nil {
				t.Fatal(err)
			}
			table, err := buildRouteTable(s, plan.bridgeBypasses(s))
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for i, v := range table.rules {
				rule := v.(map[string]any)
				if tc == "enabled" && count == 0 && (rule["clash_mode"] != nil || table.meta[i].RuleName == udpGuards(s)[0].Name) {
					t.Fatal("missing bypass before UDP or mode rules")
				}
				patterns, ok := rule["process_path_regex"].([]string)
				if !ok {
					continue
				}
				count++
				in, _ := rule["inbound"].([]string)
				if len(patterns) != 1 || !slices.Equal(in, []string{"__tun"}) || rule["action"] != "route" || rule["outbound"] != "__direct" || table.meta[i].Kind != "system" {
					t.Fatal("incorrectly scoped bypass")
				}
				re := regexp.MustCompile(patterns[0])
				if !re.MatchString(strings.ToUpper(bin)) || re.MatchString(bin+".old") || re.MatchString("other"+bin) || re.MatchString(strings.ReplaceAll(bin, "+", "")) {
					t.Fatal("binary matching must be anchored and literal")
				}
			}
			if (tc == "enabled" && count != 1) || (tc != "enabled" && count != 0) {
				t.Fatalf("bypass count %d", count)
			}
		})
	}
}
