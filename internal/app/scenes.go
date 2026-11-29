package app

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"unicode"

	"ferry/internal/netmon"
	"ferry/internal/spec"
)

const maxNetworkScenes = 32

func cloneScenes(scenes []NetworkScene) []NetworkScene {
	if len(scenes) == 0 {
		return []NetworkScene{}
	}
	out := make([]NetworkScene, len(scenes))
	for i, sc := range scenes {
		sc.SSIDs = nonNilStrings(sc.SSIDs)
		sc.Subnets = nonNilStrings(sc.Subnets)
		sc.Gateways = nonNilStrings(sc.Gateways)
		sc.ToggleRuleSetIDs = nonNilStrings(sc.ToggleRuleSetIDs)
		if sc.EnableIntranetDNS != nil {
			v := *sc.EnableIntranetDNS
			sc.EnableIntranetDNS = &v
		}
		out[i] = sc
	}
	return out
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return slices.Clone(in)
}

func validateScenes(scenes []NetworkScene) error {
	if len(scenes) > maxNetworkScenes {
		return errors.New("网络场景数量超过限制（最多 32 条）")
	}
	seenID := make(map[string]bool, len(scenes))
	defaultCount := 0
	for _, sc := range scenes {
		if !spec.ValidID(sc.ID) || seenID[sc.ID] {
			return errors.New("网络场景标识无效或重复")
		}
		seenID[sc.ID] = true
		if err := validateOneScene(sc); err != nil {
			return err
		}
		if sc.IsDefault {
			defaultCount++
		}
	}
	if defaultCount > 1 {
		return errors.New("最多只能设置一个默认兜底网络场景")
	}
	return nil
}

func validateOneScene(sc NetworkScene) error {
	name := strings.TrimSpace(sc.Name)
	if name == "" || len(name) > 128 || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("网络场景名称无效")
	}
	if sc.ProxyMode != "" && sc.ProxyMode != "system" && sc.ProxyMode != "tun" && sc.ProxyMode != "direct" {
		return errors.New("网络场景代理模式无效")
	}
	if len(sc.SSIDs) > 32 || len(sc.Subnets) > 32 || len(sc.Gateways) > 32 || len(sc.ToggleRuleSetIDs) > 64 {
		return errors.New("网络场景条件或规则集数量超过限制")
	}
	for _, ssid := range sc.SSIDs {
		if strings.TrimSpace(ssid) == "" || len(ssid) > 64 || strings.ContainsFunc(ssid, unicode.IsControl) {
			return errors.New("网络场景 Wi-Fi SSID 条件无效")
		}
	}
	for _, cidr := range sc.Subnets {
		p, err := netip.ParsePrefix(strings.TrimSpace(cidr))
		if err != nil || p.Addr().Zone() != "" {
			return errors.New("网络场景网段条件必须是有效 CIDR")
		}
	}
	for _, gw := range sc.Gateways {
		a, err := netip.ParseAddr(strings.TrimSpace(gw))
		if err != nil || a.Zone() != "" {
			return errors.New("网络场景网关条件必须是有效 IP 地址")
		}
	}
	return nil
}

// MatchNetworkScene evaluates enabled scenes top-down against the network fingerprint.
func MatchNetworkScene(scenes []NetworkScene, fp netmon.NetworkFingerprint) *NetworkScene {
	var fallback *NetworkScene
	for i := range scenes {
		sc := &scenes[i]
		if !sc.Enabled {
			continue
		}
		if sc.IsDefault {
			if fallback == nil {
				fallback = sc
			}
			continue
		}
		if sceneMatches(sc, fp) {
			return sc
		}
	}
	return fallback
}

func sceneMatches(sc *NetworkScene, fp netmon.NetworkFingerprint) bool {
	if len(sc.SSIDs) == 0 && len(sc.Subnets) == 0 && len(sc.Gateways) == 0 {
		return false
	}
	if len(sc.SSIDs) > 0 && !matchAnySSID(sc.SSIDs, fp.SSID) {
		return false
	}
	if len(sc.Subnets) > 0 && !matchAnySubnet(sc.Subnets, fp.Subnets) {
		return false
	}
	if len(sc.Gateways) > 0 && !matchAnyGateway(sc.Gateways, fp.Gateways) {
		return false
	}
	return true
}

func matchAnySSID(patterns []string, ssid string) bool {
	if ssid == "" {
		return false
	}
	for _, pat := range patterns {
		if matchWildcardFold(strings.TrimSpace(pat), ssid) {
			return true
		}
	}
	return false
}

func matchWildcardFold(pattern, text string) bool {
	p, s := strings.ToLower(pattern), strings.ToLower(text)
	if !strings.Contains(p, "*") {
		return p == s
	}
	parts := strings.Split(p, "*")
	if parts[0] != "" && !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = strings.TrimPrefix(s, parts[0])
	last := parts[len(parts)-1]
	if last != "" && !strings.HasSuffix(s, last) {
		return false
	}
	s = strings.TrimSuffix(s, last)
	for _, mid := range parts[1 : len(parts)-1] {
		if mid == "" {
			continue
		}
		idx := strings.Index(s, mid)
		if idx < 0 {
			return false
		}
		s = s[idx+len(mid):]
	}
	return true
}

func matchAnySubnet(patterns, active []string) bool {
	for _, pat := range patterns {
		want, err := netip.ParsePrefix(strings.TrimSpace(pat))
		if err != nil {
			continue
		}
		for _, cur := range active {
			have, err := netip.ParsePrefix(strings.TrimSpace(cur))
			if err != nil {
				continue
			}
			if want.Masked() == have.Masked() || (want.Addr().BitLen() == have.Addr().BitLen() && want.Contains(have.Addr())) {
				return true
			}
		}
	}
	return false
}

func matchAnyGateway(patterns, active []string) bool {
	for _, pat := range patterns {
		want, err := netip.ParseAddr(strings.TrimSpace(pat))
		if err != nil {
			continue
		}
		for _, cur := range active {
			have, err := netip.ParseAddr(strings.TrimSpace(cur))
			if err == nil && want.Unmap() == have.Unmap() {
				return true
			}
		}
	}
	return false
}
