package policy

import (
	"encoding/base64"
	"encoding/hex"
	"math"
	"strings"

	"golang.org/x/crypto/cryptobyte"
	"golang.org/x/crypto/cryptobyte/asn1"
)

func validOMHY(o map[string]any) bool {
	tls, _ := o["tls"].(map[string]any)
	if !requiredString(o, "password") || !validOMHYTLS(tls) || !validOMHYCongestion(o) {
		return false
	}
	if !optionalInteger(o, "up_mbps", 0, 1000000) || !optionalInteger(o, "down_mbps", 0, 1000000) ||
		!optionalChoice(o, "pqc_group", "X25519MLKEM768", "SecP384r1MLKEM1024") ||
		!optionalBools(o, "require_pqc disable_chrome_parrot disable_path_mtu_discovery disable_loss_compensation fast_open") {
		return false
	}
	if ports, hopping := o["server_ports"]; hopping {
		if o["server_port"] != nil || !validServerPorts(ports) || !validHopIntervals(o) || (o["hop_interval_max"] != nil && o["hop_interval"] == nil) {
			return false
		}
	} else if o["hop_interval"] != nil || o["hop_interval_max"] != nil {
		return false
	}
	if obfs, exists := o["obfs"]; exists {
		return validOMHYObfs(obfs, o["server_port"])
	}
	return true
}

func validOMHYCongestion(o map[string]any) bool {
	if !optionalChoice(o, "congestion", "", "bbr", "bbr3", "reno", "cubic", "copa", "geodesic") {
		return false
	}
	switch o["congestion"] {
	case nil, "", "bbr", "bbr3":
		return o["slow_start"] == nil && optionalChoice(o, "bbr_profile", "standard", "conservative", "aggressive")
	case "reno", "cubic":
		return o["bbr_profile"] == nil && optionalChoice(o, "slow_start", "hystart++")
	default:
		return o["bbr_profile"] == nil && o["slow_start"] == nil
	}
}

func validOMHYObfs(value, primary any) bool {
	obfs, ok := value.(map[string]any)
	if !ok {
		return false
	}
	password, _ := obfs["password"].(string)
	kind, _ := obfs["type"].(string)
	if kind == "salamander" || kind == "gecko" {
		return len(password) >= 4 && validHysteriaObfs(obfs)
	}
	// Every other obfuscator needs a fixed primary UDP port.
	if primary == nil || !optionalStrings(obfs, "password", 1024) {
		return false
	}
	if kind == "blink" {
		return len(password) >= 16 && validBlink(obfs)
	}
	if len(password) < 32 {
		return false
	}
	switch kind {
	case "goanna", "presto", "prestolite", "prestokmac", "prestolitekmac", "prestoaegis", "prestoliteaegis", "prestoaegiskmac", "prestoliteaegiskmac", "trident", "servo", "tasman", "mariner":
		return allowed(obfs, "type password")
	case "carakan":
		if !allowed(obfs, "type password target_entropy") {
			return false
		}
		if v, exists := obfs["target_entropy"]; exists {
			h, ok := v.(float64)
			return ok && h >= 1 && h <= 7.5 && math.Abs(h*100-math.Round(h*100)) <= 1e-8
		}
		return true
	case "netfront", "netfrontlite":
		return validNetFront(obfs, primary)
	default:
		return false
	}
}

func validBlink(o map[string]any) bool {
	// Without fragmentation the envelope must hold a 1200-byte QUIC datagram,
	// a 24-byte nonce, a 32-byte header and the 16-byte authentication tag.
	minPacket := float64(1200 + 24 + 32 + 16)
	if o["fragmentation"] == true {
		minPacket = 512
	}
	return allowed(o, "type password max_packet_size fragmentation padding_max junk_packets") &&
		optionalBools(o, "fragmentation") && optionalInteger(o, "max_packet_size", minPacket, 1400) &&
		optionalInteger(o, "padding_max", 0, 128) && optionalInteger(o, "junk_packets", 0, 4)
}

func validNetFront(o map[string]any, primary any) bool {
	extras, ok := o["extra_ports"].([]any)
	if !allowed(o, "type password extra_ports") || !ok || len(extras) < 2 || len(extras) > 3 {
		return false
	}
	seen := map[any]bool{primary: true}
	for _, p := range extras {
		if !integer(p, 1, 65535) || seen[p] {
			return false
		}
		seen[p] = true
	}
	return true
}

func validOMHYTLS(tls map[string]any) bool {
	if tls["enabled"] != true || !allowed(tls, "enabled server_name insecure pin_sha256 mldsa_ca require_mldsa ech") || !optionalBools(tls, "insecure require_mldsa") {
		return false
	}
	if v, exists := tls["server_name"]; exists {
		if name, ok := v.(string); !ok || !Host(name) {
			return false
		}
	}
	if tls["insecure"] == true && (tls["mldsa_ca"] != nil || tls["require_mldsa"] == true) {
		return false
	}
	if v, exists := tls["pin_sha256"]; exists {
		pin, _ := v.(string)
		pin = strings.ReplaceAll(strings.ReplaceAll(pin, ":", ""), "-", "")
		if len(pin) != 64 {
			return false
		}
		if _, err := hex.DecodeString(pin); err != nil {
			return false
		}
		tls["pin_sha256"] = strings.ToLower(pin)
	}
	if v, exists := tls["mldsa_ca"]; exists {
		raw, _ := v.(string)
		der := cryptobyte.String(decodeOMHYBase64(raw))
		input := der
		var sequence cryptobyte.String
		// The bridge accepts only a single inline DER sequence. The client
		// verifies the ML-DSA signature, issuer and CA constraints itself.
		if len(der) > 16<<10 || !input.ReadASN1(&sequence, asn1.SEQUENCE) || sequence.Empty() || !input.Empty() {
			return false
		}
		tls["mldsa_ca"] = base64.RawURLEncoding.EncodeToString(der)
	}
	if v, exists := tls["ech"]; exists {
		raw, _ := v.(string)
		data, ok := parseOMHYECH(raw)
		if !ok {
			return false
		}
		// A non-Base64 value would make the client interpret ECH as a file path.
		tls["ech"] = base64.StdEncoding.EncodeToString(data)
	}
	return true
}

func parseOMHYECH(raw string) ([]byte, bool) {
	if strings.HasPrefix(raw, "-----BEGIN ") {
		return ParseECHConfigList(raw)
	}
	return validateECHConfigList(decodeOMHYBase64(raw))
}

func decodeOMHYBase64(raw string) []byte {
	if raw == "" || strings.ContainsAny(raw, "\r\n") {
		return nil
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding} {
		if data, err := enc.Strict().DecodeString(raw); err == nil {
			return data
		}
	}
	return nil
}
