package policy

import (
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"unicode"
)

var errOutbound = errors.New("节点出站配置无效或包含当前阶段不支持的字段")
var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var detourIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

// DetourSupported reports whether the embedded sing-box supports DialerOptions.detour for kind.
func DetourSupported(kind string) bool {
	_, ok := protocolFields[kind]
	return ok && kind != "oh-my-hysteria"
}

// SanitizeOutbound returns validated, native JSON with inline ECH and safe hopping defaults.
// Unsupported features are rejected, never silently removed.
func SanitizeOutbound(data json.RawMessage) (json.RawMessage, error) {
	_, encoded, err := ParseSanitizedOutbound(data)
	return encoded, err
}

// DecodeOutbound validates and normalizes the outbound for native consumers.
func DecodeOutbound(data json.RawMessage) (map[string]any, error) {
	object, _, err := ParseSanitizedOutbound(data)
	return object, err
}

func ParseSanitizedOutbound(data json.RawMessage) (map[string]any, json.RawMessage, error) {
	if len(data) > 64<<10 || CheckJSON(data, 12) != nil {
		return nil, nil, errOutbound
	}
	var object map[string]any
	if json.Unmarshal(data, &object) != nil || !validOutbound(object) {
		return nil, nil, errOutbound
	}
	if object["type"] == "hysteria2" || object["type"] == "oh-my-hysteria" {
		normalizeHysteriaBounds(object)
	}
	encoded, err := json.Marshal(object)
	if err != nil || len(encoded) > 64<<10 {
		return nil, nil, errOutbound
	}
	return object, encoded, nil
}

func validOutbound(o map[string]any) bool {
	kind, _ := o["type"].(string)
	fields, ok := protocolFields[kind]
	base := "type server server_port detour "
	if kind != "oh-my-hysteria" {
		base += "tcp_fast_open tcp_multi_path domain_strategy "
	}
	if !ok || !allowed(o, base+fields) {
		return false
	}
	server, ok := o["server"].(string)
	if !ok || !Host(server) || !validPortSpec(kind, o) {
		return false
	}
	if !validDetourField(o) || !validDialerFlags(o) {
		return false
	}
	if !optionalStrings(o, "username password method uuid flow encryption network security congestion_control udp_relay_mode packet_encoding plugin plugin_opts psk userkey obfs_mode obfs_host", 8192) {
		return false
	}
	if network, ok := o["network"]; ok && network != "tcp" && network != "udp" {
		return false
	}
	if tls, ok := o["tls"]; ok && kind != "oh-my-hysteria" && !validTLS(tls) {
		return false
	}
	if transport, ok := o["transport"]; ok && !validTransport(transport) {
		return false
	}
	if mux, ok := o["multiplex"]; ok && !validMultiplex(mux) {
		return false
	}
	return validProtocol(kind, o)
}

func validPortSpec(kind string, o map[string]any) bool {
	if _, hasPort := o["server_port"]; hasPort {
		return integer(o["server_port"], 1, 65535)
	}
	return (kind == "hysteria2" || kind == "oh-my-hysteria") && o["server_ports"] != nil
}

func validDialerFlags(o map[string]any) bool {
	return optionalBools(o, "tcp_fast_open tcp_multi_path") &&
		optionalChoice(o, "domain_strategy", "", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only")
}

func validDetourField(o map[string]any) bool {
	raw, exists := o["detour"]
	if !exists {
		return true
	}
	if OutboundBridge(o) != "" {
		return false
	}
	text, ok := raw.(string)
	if !ok || !detourIDPattern.MatchString(text) {
		return false
	}
	switch strings.ToLower(text) {
	case "direct", "__direct", "block", "__block", "reject":
		return false
	}
	return true
}

var protocolFields = map[string]string{
	"socks":       "version username password network",
	"http":        "username password tls",
	"shadowsocks": "method password network udp_over_tcp plugin plugin_opts multiplex",
	"trojan":      "password tls transport network multiplex",
	"vless":       "uuid flow encryption packet_encoding tls transport network multiplex",
	"vmess":       "uuid security alter_id packet_encoding tls transport network multiplex",
	"hysteria2":   "password tls obfs up_mbps down_mbps server_ports hop_interval hop_interval_max bbr_profile disable_chrome_parrot disable_path_mtu_discovery network",
	"oh-my-hysteria": "password tls obfs up_mbps down_mbps server_ports hop_interval hop_interval_max congestion bbr_profile slow_start " +
		"require_pqc pqc_group disable_chrome_parrot disable_path_mtu_discovery disable_loss_compensation fast_open",
	"tuic":      "uuid password tls congestion_control udp_relay_mode zero_rtt_handshake heartbeat network",
	"anytls":    "password tls idle_session_check_interval idle_session_timeout min_idle_session client_metadata",
	"shadowtls": "version password tls",
	"snell":     "version psk userkey reuse obfs_mode obfs_host network",
	"wireguard": "local_address private_key peer_public_key pre_shared_key reserved mtu persistent_keepalive_interval workers peers network",
}

var allowedShadowsocksMethods = []string{
	"aes-128-gcm", "aes-192-gcm", "aes-256-gcm",
	"chacha20-ietf-poly1305", "xchacha20-ietf-poly1305",
	"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305",
}

func validProtocol(kind string, o map[string]any) bool {
	switch kind {
	case "socks":
		v, exists := o["version"]
		return !exists || v == "4" || v == "4a" || v == "5"
	case "shadowsocks":
		return validShadowsocks(o)
	case "trojan":
		tls, _ := o["tls"].(map[string]any)
		return requiredString(o, "password") && tls["enabled"] == true
	case "vless":
		uuid, _ := o["uuid"].(string)
		flow, _ := o["flow"].(string)
		enc, _ := o["encryption"].(string)
		return uuidPattern.MatchString(uuid) &&
			(flow == "" || flow == "xtls-rprx-vision") &&
			len(enc) <= 512 &&
			optionalChoice(o, "packet_encoding", "", "packetaddr", "xudp")
	case "vmess", "hysteria2", "tuic", "anytls", "shadowtls", "snell":
		return validModernProtocol(kind, o)
	case "wireguard":
		return validWireGuard(o)
	case "oh-my-hysteria":
		return validOMHY(o)
	default:
		return true
	}
}

func validShadowsocks(o map[string]any) bool {
	if !requiredString(o, "password") || !contains(allowedShadowsocksMethods, o["method"]) {
		return false
	}
	if uot, exists := o["udp_over_tcp"]; exists && !validUoT(uot) {
		return false
	}
	if plugin, exists := o["plugin"]; exists {
		if !contains([]string{"obfs-local", "v2ray-plugin"}, plugin) {
			return false
		}
	} else if _, hasOpts := o["plugin_opts"]; hasOpts {
		return false
	}
	return true
}

// Host accepts only a literal IP or DNS host, with no path, port or scope ID.
func Host(value string) bool {
	if len(value) == 0 || len(value) > 253 {
		return false
	}
	if addr, err := netip.ParseAddr(value); err == nil {
		return addr.Zone() == ""
	}
	for _, label := range strings.Split(strings.TrimSuffix(value, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if c != '-' && !(c >= 'a' && c <= 'z') && !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
				return false
			}
		}
	}
	return true
}

func allowed(o map[string]any, fields string) bool {
	set := strings.Fields(fields)
	for key := range o {
		if !contains(set, key) {
			return false
		}
	}
	return true
}

func contains(values []string, value any) bool {
	for _, item := range values {
		if value == item {
			return true
		}
	}
	return false
}

func integer(value any, min, max float64) bool {
	number, ok := value.(float64)
	return ok && number >= min && number <= max && number == float64(int64(number))
}

func optionalStrings(o map[string]any, keys string, limit int) bool {
	for _, key := range strings.Fields(keys) {
		value, exists := o[key]
		if !exists {
			continue
		}
		text, ok := value.(string)
		if !ok || len(text) > limit || strings.ContainsFunc(text, unicode.IsControl) {
			return false
		}
	}
	return true
}

func requiredString(o map[string]any, key string) bool {
	value, ok := o[key].(string)
	return ok && value != ""
}

func optionalBools(o map[string]any, keys string) bool {
	for key := range strings.FieldsSeq(keys) {
		if v, exists := o[key]; exists {
			if _, ok := v.(bool); !ok {
				return false
			}
		}
	}
	return true
}
