package compile

import "ferry/internal/spec"

type PrivacyGuard struct {
	Name string
	Rule map[string]any
}

// PrivacyGuards exposes the exact matchers used by the running router to the offline rule tester.
func PrivacyGuards(s spec.RunSpec) []PrivacyGuard {
	guards := append(ipv6Guards(s), udpGuards(s)...)
	if guard, ok := youtubeQUICGuard(s); ok {
		guards = append(guards, guard)
	}
	return guards
}

var youtubeMediaDomains = []string{
	"googlevideo.com", "youtube.com", "ytimg.com", "ggpht.com",
	"youtu.be", "youtubei.googleapis.com", "youtube-nocookie.com",
}

func ipv6Guards(s spec.RunSpec) []PrivacyGuard {
	if !s.Inbound.Tun.Enabled || s.DNS.Strategy != "ipv4_only" {
		return nil
	}
	return []PrivacyGuard{rejectOutsideLAN("阻止 IPv6 泄漏", map[string]any{"ip_version": 6})}
}

func udpGuards(s spec.RunSpec) []PrivacyGuard {
	var guards []PrivacyGuard
	if s.Route.BlockQUIC {
		guards = append(guards, rejectOutsideLAN("屏蔽代理 QUIC (UDP 443)", map[string]any{"network": "udp", "port": []uint16{443}}))
	}
	if s.Route.BlockWebRTC {
		guards = append(guards, rejectOutsideLAN("屏蔽 WebRTC STUN 泄漏", map[string]any{"network": "udp", "port": []uint16{3478, 5349, 19302}}))
	}
	return guards
}

// The exemption is a matcher, so a private destination retains its mode or bound outbound.
func rejectOutsideLAN(name string, condition map[string]any) PrivacyGuard {
	nonLAN := map[string]any{"ip_cidr": spec.DefaultRules()[0].Hosts, "invert": true}
	return PrivacyGuard{Name: name, Rule: map[string]any{"type": "logical", "mode": "and", "rules": []map[string]any{condition, nonLAN}, "action": "reject"}}
}
