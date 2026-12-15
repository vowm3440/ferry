package compile

import (
	"context"
	"testing"

	"ferry/internal/spec"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing-box/log"
	sbrule "github.com/sagernet/sing-box/route/rule"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

func TestPrivacyGuardsAcrossModesAndIngress(t *testing.T) {
	s := fixture()
	s.DNS.Strategy = "ipv4_only"
	s.Inbound.Tun.Enabled = true
	s.Route.BlockQUIC = true
	s.Route.BlockWebRTC = true
	s.Inbound.ExtraInbounds = []spec.PortBinding{
		{ID: "office", Name: "Office", Enabled: true, Port: 18801, Target: "direct"},
		{ID: "locked", Name: "Closed", Enabled: true, Port: 18802, Target: "block"},
		{ID: "upstream", Name: "Upstream", Enabled: true, Port: 18803, Target: s.Nodes[0].ID},
	}
	for _, mode := range []string{"rule", "global", "direct"} {
		for _, in := range []string{"__tun", "__mixed", "in-bind-office", "in-bind-upstream"} {
			for _, tc := range []struct {
				addr, network string
				port          uint16
			}{
				{"2001:db8::1", "tcp", 80}, {"198.51.100.3", "udp", 443}, {"198.51.100.3", "udp", 3478}, {"198.51.100.3", "udp", 5349}, {"198.51.100.3", "udp", 19302},
			} {
				action, _ := firstTerminal(t, s, mode, in, tc.addr, tc.network, "", tc.port)
				if action != "reject" {
					t.Fatalf("%s %s %s/%d -> %s", mode, in, tc.addr, tc.port, action)
				}
			}
		}
		if a, _ := firstTerminal(t, s, mode, "in-bind-locked", "192.168.3.12", "udp", "dns", 53); a != "reject" {
			t.Fatalf("blocked DNS -> %s", a)
		}
	}
	for _, tc := range []struct{ mode, in, ip, out string }{
		{"global", "__mixed", "192.168.1.1", "proxy"}, {"rule", "__mixed", "fd00::1", "__direct"},
		{"global", "in-bind-office", "192.168.1.1", "__direct"}, {"direct", "in-bind-upstream", "fd00::1", s.Nodes[0].ID},
	} {
		if action, out := firstTerminal(t, s, tc.mode, tc.in, tc.ip, "udp", "", 443); action != "route" || out != tc.out {
			t.Errorf("LAN %+v -> %s/%s", tc, action, out)
		}
	}
	s.Route.BlockQUIC = false
	s.Route.BlockWebRTC = false
	s.DNS.Strategy = "prefer_ipv4"
	if a, _ := firstTerminal(t, s, "direct", "__mixed", "2001:db8::1", "udp", "", 443); a != "route" {
		t.Fatalf("disabled switches -> %s", a)
	}
}

func firstTerminal(t *testing.T, s spec.RunSpec, mode, in, host, network, protocol string, port uint16) (string, string) {
	t.Helper()
	return firstTerminalForProcess(t, s, mode, in, host, network, protocol, port, "")
}

func firstTerminalForProcess(t *testing.T, s spec.RunSpec, mode, in, host, network, protocol string, port uint16, path string) (string, string) {
	t.Helper()
	_, opts := compiledRouteMaps(t, s)
	ctx := service.ExtendContext(context.Background())
	logger := log.NewNOPFactory().NewLogger("test")
	ctx = service.ContextWithPtr(ctx, clashmode.NewManager(ctx, logger, mode, []string{"rule", "global", "direct"}))
	md := &adapter.InboundContext{Inbound: in, Network: network, Protocol: protocol, Destination: M.ParseSocksaddrHostPort(host, port)}
	if path != "" {
		md.ProcessInfo = &adapter.ConnectionOwner{ProcessPath: path}
	}
	if md.Destination.IsDomain() {
		md.Domain = md.Destination.Fqdn
	}
	md.IPVersion = 4
	if md.Destination.Addr.Is6() {
		md.IPVersion = 6
	}
	for _, opt := range opts.Route.Rules {
		rule, err := sbrule.NewRule(ctx, logger, opt, false)
		if err != nil {
			t.Fatal(err)
		}
		if err = rule.Start(); err != nil {
			t.Fatal(err)
		}
		md.ResetRuleCache()
		match := rule.Match(md)
		a := rule.Action()
		_ = rule.Close()
		if !match {
			continue
		}
		if route, ok := a.(*sbrule.RuleActionRoute); ok {
			return "route", route.Outbound
		}
		if a.Type() == "reject" || a.Type() == "hijack-dns" {
			return a.Type(), ""
		}
	}
	return "", ""
}
