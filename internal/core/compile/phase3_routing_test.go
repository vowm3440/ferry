package compile

import (
	"testing"

	"ferry/internal/spec"
)

func TestTUNYouTubeQUICRejectIsScopedAndModeAware(t *testing.T) {
	s := fixture()
	s.Inbound.Tun.Enabled = true
	s.Route.BlockQUIC = false
	for _, mode := range []string{"rule", "global"} {
		action, _ := firstTerminal(t, s, mode, "__tun", "rr1---sn-abc.googlevideo.com", "udp", "", 443)
		if action != "reject" {
			t.Errorf("%s YouTube UDP/443 = %q, want reject", mode, action)
		}
		action, outbound := firstTerminal(t, s, mode, "__tun", "rr1---sn-abc.googlevideo.com", "tcp", "", 443)
		if action != "route" || outbound != DefaultProxy(s) {
			t.Errorf("%s YouTube TCP/443 = %q/%q", mode, action, outbound)
		}
		action, _ = firstTerminal(t, s, mode, "__tun", "cloudflare.com", "udp", "", 443)
		if action != "route" {
			t.Errorf("%s unrelated UDP/443 = %q, want route", mode, action)
		}
	}
	action, outbound := firstTerminal(t, s, "direct", "__tun", "rr1---sn-abc.googlevideo.com", "udp", "", 443)
	if action != "route" || outbound != "__direct" {
		t.Fatalf("direct mode YouTube UDP/443 = %q/%q", action, outbound)
	}
	assertYouTubeGuardMetadata(t, s)
}

func TestTUNDNSHijackFallsBackToPort53OnlyOnTUN(t *testing.T) {
	s := fixture()
	s.Inbound.Tun.Enabled = true
	s.Inbound.ExtraInbounds = []spec.PortBinding{{ID: "office", Name: "Office", Enabled: true, Port: 18801, Target: "direct"}}
	for _, network := range []string{"tcp", "udp"} {
		action, _ := firstTerminal(t, s, "rule", "__tun", "8.8.8.8", network, "", 53)
		if action != "hijack-dns" {
			t.Errorf("TUN %s/53 without protocol sniff = %q", network, action)
		}
	}
	action, _ := firstTerminal(t, s, "rule", "__mixed", "8.8.8.8", "udp", "dns", 5353)
	if action != "hijack-dns" {
		t.Errorf("recognized DNS on mixed inbound = %q", action)
	}
	action, outbound := firstTerminal(t, s, "rule", "in-bind-office", "8.8.8.8", "udp", "", 53)
	if action != "route" || outbound != "__direct" {
		t.Fatalf("unknown protocol on office binding port 53 = %q/%q", action, outbound)
	}
}

func assertYouTubeGuardMetadata(t *testing.T, s spec.RunSpec) {
	t.Helper()
	rules, options := compiledRouteMaps(t, s)
	meta := CompiledRuleMeta(s)
	if len(meta) != len(options.Route.Rules) {
		t.Fatalf("RuleMeta count %d differs from compiled route rules %d", len(meta), len(options.Route.Rules))
	}
	index := -1
	for i, rule := range rules {
		if rule["action"] == "reject" && hasDNSStrings(rule, "domain_suffix", "googlevideo.com", "youtube.com", "ytimg.com", "ggpht.com", "youtu.be", "youtubei.googleapis.com", "youtube-nocookie.com") {
			index = i
			break
		}
	}
	if index < 0 || meta[index].Kind != "guard" || meta[index].RuleName != "YouTube QUIC TCP Fallback" {
		t.Fatalf("YouTube QUIC guard metadata = index %d, meta %+v", index, meta)
	}
	for _, guard := range PrivacyGuards(s) {
		if guard.Name == "YouTube QUIC TCP Fallback" && hasDNSStrings(guard.Rule, "domain_suffix", "googlevideo.com", "youtube.com", "ytimg.com", "ggpht.com", "youtu.be", "youtubei.googleapis.com", "youtube-nocookie.com") {
			return
		}
	}
	t.Fatal("offline rule tester does not expose the Phase 3 guard")
}
