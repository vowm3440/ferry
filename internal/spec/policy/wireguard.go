package policy

import (
	"encoding/base64"
	"net/netip"
)

func validWireGuard(o map[string]any) bool {
	if !validWGKey(o["private_key"], true) || !validWGKey(o["peer_public_key"], true) {
		return false
	}
	if !validWGKey(o["pre_shared_key"], false) || !optionalInteger(o, "mtu", 1280, 65535) {
		return false
	}
	if !optionalInteger(o, "persistent_keepalive_interval", 0, 65535) || !optionalInteger(o, "workers", 1, 64) {
		return false
	}
	if !validWGAddresses(o["local_address"]) || !validWGReserved(o["reserved"]) {
		return false
	}
	if peers, exists := o["peers"]; exists {
		return validWGPeers(peers)
	}
	return true
}

func validWGPeers(value any) bool {
	list, ok := value.([]any)
	if !ok || len(list) == 0 || len(list) > 16 {
		return false
	}
	for _, item := range list {
		peer, ok := item.(map[string]any)
		if !ok || !allowed(peer, "address port public_key pre_shared_key allowed_ips reserved persistent_keepalive_interval") {
			return false
		}
		addr, _ := peer["address"].(string)
		if !Host(addr) || !integer(peer["port"], 1, 65535) || !validWGKey(peer["public_key"], true) || !validWGKey(peer["pre_shared_key"], false) {
			return false
		}
		if !validWGReserved(peer["reserved"]) || !optionalInteger(peer, "persistent_keepalive_interval", 0, 65535) {
			return false
		}
		if allowedIPs, exists := peer["allowed_ips"]; exists && !validWGAddresses(allowedIPs) {
			return false
		}
	}
	return true
}

func validWGKey(value any, required bool) bool {
	if value == nil {
		return !required
	}
	text, ok := value.(string)
	if !ok || text == "" {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(text)
	return err == nil && len(decoded) == 32
}

func validWGAddresses(value any) bool {
	items, ok := value.([]any)
	if !ok || len(items) == 0 || len(items) > 4 {
		return false
	}
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return false
		}
		prefix, err := netip.ParsePrefix(text)
		if err != nil || prefix.Addr().Zone() != "" {
			return false
		}
	}
	return true
}

func validWGReserved(value any) bool {
	if value == nil {
		return true
	}
	items, ok := value.([]any)
	if !ok || len(items) != 3 {
		return false
	}
	for _, item := range items {
		if !integer(item, 0, 255) {
			return false
		}
	}
	return true
}
