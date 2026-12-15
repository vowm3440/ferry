package policy

import (
	"encoding/base64"
	"encoding/hex"
	"time"
)

func validModernProtocol(kind string, o map[string]any) bool {
	uuid, _ := o["uuid"].(string)
	if kind == "vmess" {
		security, _ := o["security"].(string)
		return uuidPattern.MatchString(uuid) &&
			contains([]string{"", "auto", "none", "zero", "aes-128-cfb", "aes-128-gcm", "chacha20-poly1305"}, security) &&
			optionalInteger(o, "alter_id", 0, 65535) &&
			optionalChoice(o, "packet_encoding", "", "packetaddr", "xudp")
	}
	if kind == "snell" {
		return validSnell(o)
	}
	tls, _ := o["tls"].(map[string]any)
	if kind == "shadowtls" {
		return validShadowTLS(o, tls)
	}
	if !requiredString(o, "password") || tls["enabled"] != true {
		return false
	}
	switch kind {
	case "tuic":
		return validTUIC(o, uuid)
	case "hysteria2":
		return validHysteria2(o)
	case "anytls":
		return validAnyTLS(o)
	}
	return false
}

// sing-quic rejects max-only hop intervals at dial time and applies 512/1200
// to omitted Gecko bounds before comparing them. Supply only missing values
// that would otherwise break a valid one-sided configuration.
func normalizeHysteriaBounds(o map[string]any) {
	if maxInterval, ok := o["hop_interval_max"].(string); ok && o["hop_interval"] == nil && o["server_ports"] != nil {
		limit, _ := time.ParseDuration(maxInterval) // checked by validHopIntervals
		o["hop_interval"] = min(30*time.Second, limit).String()
	}
	obfs, _ := o["obfs"].(map[string]any)
	if obfs["type"] != "gecko" {
		return
	}
	lo, hasMin := obfs["min_packet_size"].(float64)
	hi, hasMax := obfs["max_packet_size"].(float64)
	if hasMin && !hasMax && lo > 1200 {
		obfs["max_packet_size"] = lo
	}
	if hasMax && !hasMin && hi < 512 {
		obfs["min_packet_size"] = hi
	}
}

func validShadowTLS(o, tls map[string]any) bool {
	if tls["enabled"] != true || !optionalInteger(o, "version", 1, 3) {
		return false
	}
	if ver, ok := o["version"].(float64); ok && ver >= 2 && !requiredString(o, "password") {
		return false
	}
	return true
}

func validSnell(o map[string]any) bool {
	if !requiredString(o, "psk") {
		return false
	}
	if !integer(o["version"], 4, 4) && !integer(o["version"], 6, 6) {
		return false
	}
	if v, exists := o["reuse"]; exists {
		if _, ok := v.(bool); !ok {
			return false
		}
	}
	return optionalChoice(o, "obfs_mode", "", "none", "http", "tls")
}

func validAnyTLS(o map[string]any) bool {
	if value, exists := o["idle_session_check_interval"]; exists && !validDuration(value, time.Second, 24*time.Hour) {
		return false
	}
	if value, exists := o["idle_session_timeout"]; exists && !validDuration(value, time.Second, 24*time.Hour) {
		return false
	}
	if !optionalInteger(o, "min_idle_session", 0, 1024) {
		return false
	}
	return optionalStrings(o, "client_metadata", 256)
}

func validTUIC(o map[string]any, uuid string) bool {
	if !uuidPattern.MatchString(uuid) || !optionalChoice(o, "congestion_control", "cubic", "new_reno", "bbr") || !optionalChoice(o, "udp_relay_mode", "native", "quic") {
		return false
	}
	if value, exists := o["zero_rtt_handshake"]; exists {
		if _, ok := value.(bool); !ok {
			return false
		}
	}
	if value, exists := o["heartbeat"]; exists && !validDuration(value, time.Second, 24*time.Hour) {
		return false
	}
	return true
}

func validHysteria2(o map[string]any) bool {
	if !optionalInteger(o, "up_mbps", 0, 1000000) || !optionalInteger(o, "down_mbps", 0, 1000000) {
		return false
	}
	if value, exists := o["server_ports"]; exists && !validServerPorts(value) {
		return false
	}
	if !validHopIntervals(o) || !optionalBools(o, "disable_chrome_parrot disable_path_mtu_discovery") ||
		!optionalChoice(o, "bbr_profile", "", "standard", "conservative", "aggressive") {
		return false
	}
	if value, exists := o["obfs"]; exists {
		return validHysteriaObfs(value)
	}
	return true
}

func validHopIntervals(o map[string]any) bool {
	var previous time.Duration
	for _, key := range []string{"hop_interval", "hop_interval_max"} {
		value, exists := o[key]
		if !exists {
			continue
		}
		raw, ok := value.(string)
		if !ok || len(raw) > 32 {
			return false
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d < 5*time.Second || d > 24*time.Hour || d < previous {
			return false
		}
		previous = d
	}
	return true
}

func validHysteriaObfs(value any) bool {
	obfs, ok := value.(map[string]any)
	if !ok || !requiredString(obfs, "password") || !optionalStrings(obfs, "password", 8192) {
		return false
	}
	switch obfs["type"] {
	case "salamander":
		return allowed(obfs, "type password")
	case "gecko":
		if !allowed(obfs, "type password min_packet_size max_packet_size") || !optionalInteger(obfs, "min_packet_size", 64, 2048) || !optionalInteger(obfs, "max_packet_size", 64, 2048) {
			return false
		}
		lo, hasMin := obfs["min_packet_size"].(float64)
		hi, hasMax := obfs["max_packet_size"].(float64)
		return !hasMin || !hasMax || lo <= hi
	}
	return false
}

func optionalInteger(o map[string]any, key string, min, max float64) bool {
	value, exists := o[key]
	return !exists || integer(value, min, max)
}
func optionalChoice(o map[string]any, key string, values ...string) bool {
	value, exists := o[key]
	return !exists || contains(values, value)
}

func validUTLS(value any) bool {
	o, ok := value.(map[string]any)
	return ok && allowed(o, "enabled fingerprint") && o["enabled"] == true && contains([]string{"chrome", "firefox", "edge", "safari", "360", "qq", "ios", "android", "random", "randomized", "chrome_psk", "chrome_psk_shuffle", "chrome_padding_psk_shuffle", "chrome_pq", "chrome_pq_psk"}, o["fingerprint"])
}
func validReality(value any) bool {
	o, ok := value.(map[string]any)
	if !ok || !allowed(o, "enabled public_key short_id") || o["enabled"] != true {
		return false
	}
	key, ok := o["public_key"].(string)
	if !ok {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil || len(decoded) != 32 {
		return false
	}
	if short, exists := o["short_id"]; exists {
		text, ok := short.(string)
		if !ok || len(text) > 16 {
			return false
		}
		if _, err := hex.DecodeString(text); err != nil {
			return false
		}
	}
	return true
}
