// Package netmon provides pure-Go, zero-CGO Windows network monitoring,
// virtual adapter CIDR discovery, and Wi-Fi/default-route fingerprinting.
package netmon

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"time"
)

const (
	ReasonPowerResume     = "power_resume"
	ReasonInterfaceChange = "interface_change"
	ReasonRouteChange     = "route_change"
)

type Event struct {
	Reason string
	At     time.Time
}

type VirtualAdapter struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Category    string   `json:"category"`
	CIDRs       []string `json:"cidrs"`
}

type ExcludePreset struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	NameEn string   `json:"nameEn"`
	CIDRs  []string `json:"cidrs"`
}

type NetworkFingerprint struct {
	SSID     string   `json:"ssid"`
	Subnets  []string `json:"subnets"`
	Gateways []string `json:"gateways"`
	Hash     string   `json:"hash"`
}

type LANInterface struct {
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Primary bool   `json:"primary"`
}

// DHCPIntranetInfo describes a private DNS server and DHCP DNS search suffix(es)
// discovered on an active non-Ferry interface (corporate Wi-Fi or enterprise VPN).
type DHCPIntranetInfo struct {
	Interface string   `json:"interface"`
	ServerIP  string   `json:"serverIp"`
	Suffixes  []string `json:"suffixes"`
}

type physicalRouteCandidate struct {
	IfIndex         uint32
	EffectiveMetric uint64
	HasDefaultRoute bool
}

func selectBestPhysicalIfIndex(candidates []physicalRouteCandidate) uint32 {
	bestIdx := uint32(0)
	var best physicalRouteCandidate
	for _, c := range candidates {
		if bestIdx == 0 {
			best, bestIdx = c, c.IfIndex
			continue
		}
		if c.HasDefaultRoute != best.HasDefaultRoute {
			if c.HasDefaultRoute {
				best, bestIdx = c, c.IfIndex
			}
			continue
		}
		if c.EffectiveMetric < best.EffectiveMetric || (c.EffectiveMetric == best.EffectiveMetric && c.IfIndex < best.IfIndex) {
			best, bestIdx = c, c.IfIndex
		}
	}
	return bestIdx
}

// ExcludePresets returns built-in categorized TUN route-exclude CIDR presets.
func ExcludePresets() []ExcludePreset {
	return []ExcludePreset{
		{
			ID:     "lan",
			Name:   "局域网与保留网段",
			NameEn: "LAN & Reserved (RFC1918 / Link-Local)",
			CIDRs: []string{
				"10.0.0.0/8",
				"172.16.0.0/12",
				"192.168.0.0/16",
				"169.254.0.0/16",
				"100.64.0.0/10",
				"fc00::/7",
				"fe80::/10",
			},
		},
		{
			ID:     "docker",
			Name:   "Docker Desktop 常用网段",
			NameEn: "Docker Desktop Common Subnets",
			CIDRs: []string{
				"172.17.0.0/16",
				"192.168.65.0/24",
			},
		},
	}
}

// ComputeFingerprintHash produces a deterministic fingerprint hash for SSID + subnets + gateways.
func ComputeFingerprintHash(ssid string, subnets, gateways []string) string {
	s := slices.Clone(subnets)
	g := slices.Clone(gateways)
	slices.Sort(s)
	slices.Sort(g)
	s = slices.Compact(s)
	g = slices.Compact(g)
	payload := ssid + "|" + strings.Join(s, ",") + "|" + strings.Join(g, ",")
	sum := sha256.Sum256([]byte(payload))
	return hex.EncodeToString(sum[:8])
}

// ClassifyVirtualAdapter identifies known virtual/overlay adapters by name or description.
func ClassifyVirtualAdapter(name, description string) string {
	combined := strings.ToLower(name + " " + description)
	if strings.Contains(combined, "ferrytun") {
		return ""
	}
	switch {
	case strings.Contains(combined, "wsl"):
		return "WSL"
	case strings.Contains(combined, "docker"):
		return "Docker"
	case strings.Contains(combined, "tailscale"):
		return "Tailscale"
	case strings.Contains(combined, "zerotier"):
		return "ZeroTier"
	case strings.Contains(combined, "vethernet") || strings.Contains(combined, "hyper-v"):
		return "Hyper-V"
	case strings.Contains(combined, "anyconnect") || strings.Contains(combined, "sangfor") || strings.Contains(combined, "easyconnect") || strings.Contains(combined, "atrust") || strings.Contains(combined, "globalprotect") || strings.Contains(combined, "pangp") || strings.Contains(combined, "fortinet") || strings.Contains(combined, "forticlient") || strings.Contains(combined, "fortissl"):
		return "VPN"
	case strings.Contains(combined, "vmware") || strings.Contains(combined, "virtualbox") || strings.Contains(combined, "vbox") || strings.Contains(combined, "wireguard") || strings.Contains(combined, "wintun") || strings.Contains(combined, "tap-windows"):
		return "Virtual"
	default:
		return ""
	}
}
