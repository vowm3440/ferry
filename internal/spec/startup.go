package spec

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	"ferry/internal/spec/policy"
)

// WithTunDNS avoids routing AAAA answers into an unreachable TUN default route.
// Keep explicit single-stack preferences and the saved configuration intact.
func (s RunSpec) WithTunDNS(hasIPv6 func() bool) RunSpec {
	if s.Inbound.Tun.Enabled && s.DNS.Strategy != "ipv6_only" && s.DNS.Strategy != "ipv4_only" && !hasIPv6() {
		s.DNS.Strategy = "ipv4_only"
	}
	return s
}

// StartupDigest identifies runtime inputs, including discovered DNS settings.
// Mode and log level are compared separately using live status.
func (s RunSpec) StartupDigest() string {
	// RawMessage preserves object key order. Use the same canonical form as
	// the compiler, without modifying the caller's nodes or reordering arrays.
	s.Nodes = slices.Clone(s.Nodes)
	for i, node := range s.Nodes {
		outbound, err := policy.SanitizeOutbound(node.Outbound)
		if err != nil {
			return ""
		}
		// Aliases only affect routing through the resolved group memberships.
		s.Nodes[i].Alias = ""
		s.Nodes[i].Outbound = outbound
	}
	return s.startupDigest()
}

func (validated *ValidatedSpec) StartupDigest() string {
	return validated.canonical.startupDigest()
}

func (s RunSpec) startupDigest() string {
	s.Mode, s.Log.Level = "", ""
	if s.Rules == nil { // Match Decode.
		s.Rules = DefaultRules()
	}
	data, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
