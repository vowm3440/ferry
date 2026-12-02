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
	if kind == "tuic" {
		return validTUIC(o, uuid)
	}
	if kind == "hysteria2" {
		return validHysteria2(o)
	}
	if kind == "anytls" {
		return validAnyTLS(o)
	}
	return true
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
	if value, exists := o["hop_interval"]; exists && !validDuration(value, 5*time.Second, 24*time.Hour) {
		return false
	}
	if value, exists := o["hop_interval_max"]; exists && !validDuration(value, 5*time.Second, 24*time.Hour) {
		return false
	}
	if !optionalChoice(o, "bbr_profile", "", "standard", "conservative", "aggressive") {
		return false
	}
	if value, exists := o["disable_chrome_parrot"]; exists {
		if _, ok := value.(bool); !ok {
			return false
		}
	}
	if value, exists := o["obfs"]; exists {
		obfs, ok := value.(map[string]any)
		if !ok || !allowed(obfs, "type password") || obfs["type"] != "salamander" || !requiredString(obfs, "password") || !optionalStrings(obfs, "password", 8192) {
			return false
		}
	}
	return true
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
