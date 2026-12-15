package policy

import (
	"encoding/base64"
	"encoding/pem"
	"net/netip"
	"strings"

	"golang.org/x/crypto/cryptobyte"
)

// ParseECHConfigList accepts standard Base64 or a single inline ECH CONFIGS
// PEM block. It validates the RFC 9849 wire structure without reading files.
func ParseECHConfigList(text string) ([]byte, bool) {
	if len(text) == 0 || len(text) > 128<<10 {
		return nil, false
	}
	var data []byte
	if strings.HasPrefix(text, "-----BEGIN ECH CONFIGS-----") {
		block, rest := pem.Decode([]byte(text))
		if block == nil || block.Type != "ECH CONFIGS" || len(block.Headers) != 0 || len(rest) != 0 || strings.Count(text, "-----BEGIN ") != 1 {
			return nil, false
		}
		data = block.Bytes
	} else {
		if strings.ContainsAny(text, "\r\n") {
			return nil, false
		}
		var err error
		data, err = base64.StdEncoding.Strict().DecodeString(text)
		if err != nil {
			return nil, false
		}
	}
	return validateECHConfigList(data)
}

func validateECHConfigList(data []byte) ([]byte, bool) {
	raw := cryptobyte.String(data)
	var list cryptobyte.String
	if !raw.ReadUint16LengthPrefixed(&list) || !raw.Empty() || list.Empty() {
		return nil, false
	}
	for !list.Empty() {
		var version uint16
		var contents cryptobyte.String
		if !list.ReadUint16(&version) || version != 0xfe0d || !list.ReadUint16LengthPrefixed(&contents) || !validECHContents(contents) {
			return nil, false
		}
	}
	return data, true
}

func validECHContents(s cryptobyte.String) bool {
	var key, suites, name, extensions cryptobyte.String
	// config_id, kem_id, public_key, cipher_suites, maximum_name_length,
	// public_name, extensions. Each cipher suite is a pair of uint16 IDs.
	if !s.Skip(3) || !s.ReadUint16LengthPrefixed(&key) || key.Empty() ||
		!s.ReadUint16LengthPrefixed(&suites) || suites.Empty() || len(suites)%4 != 0 ||
		!s.Skip(1) || !s.ReadUint8LengthPrefixed(&name) || !validECHPublicName(string(name)) ||
		!s.ReadUint16LengthPrefixed(&extensions) || !s.Empty() {
		return false
	}
	seen := map[uint16]bool{}
	for !extensions.Empty() {
		var id uint16
		var data cryptobyte.String
		if !extensions.ReadUint16(&id) || seen[id] || !extensions.ReadUint16LengthPrefixed(&data) {
			return false
		}
		seen[id] = true
	}
	return true
}

func validECHPublicName(name string) bool {
	// Go TLS skips single labels and absolute names. ECH public_name must be DNS.
	_, err := netip.ParseAddr(name)
	return err != nil && strings.Contains(name, ".") && !strings.HasSuffix(name, ".") && Host(name)
}

// DecodeECHConfig accepts a single config or the PEM lines in a JSON or YAML list.
func DecodeECHConfig(value any) ([]byte, bool) {
	text, _ := value.(string)
	if lines, ok := value.([]any); ok {
		if len(lines) == 0 || len(lines) > 2048 {
			return nil, false
		}
		parts := make([]string, len(lines))
		for i, line := range lines {
			part, ok := line.(string)
			if !ok {
				return nil, false
			}
			parts[i] = part
		}
		text = strings.Join(parts, "\n")
	}
	return ParseECHConfigList(text)
}

// InlineECHConfig normalizes an ECH config to one native PEM block.
func InlineECHConfig(value any) (string, bool) {
	data, ok := DecodeECHConfig(value)
	if !ok {
		return "", false
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "ECH CONFIGS", Bytes: data})
	return strings.TrimSuffix(string(block), "\n"), true
}
