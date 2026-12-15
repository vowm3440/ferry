package host

import (
	"ferry/internal/netmon"
	"ferry/internal/spec"
)

func (h *Host) effectiveSpec(s spec.RunSpec) spec.RunSpec {
	check := h.hasIPv6
	if check == nil {
		check = netmon.HasGlobalIPv6
	}
	s = s.WithTunDNS(check)
	if h.resolveOMHY != nil {
		s.OMHYBridge, _ = h.resolveOMHY(s.OMHYBridge)
		return s
	}
	s.OMHYBridge, _ = spec.ResolveOMHYBridge(s.OMHYBridge)
	return s
}

func startupDigestFor(requested, effective spec.RunSpec, fallback string) string {
	if requested.OMHYBridge == effective.OMHYBridge {
		return fallback
	}
	// Preserve caller's auto-mode OMHYBridge in StartupDigest so GUI and service
	// binary paths do not diverge during live reconfigure comparisons.
	effective.OMHYBridge = requested.OMHYBridge
	return effective.StartupDigest()
}
