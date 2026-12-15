package policy

import (
	"encoding/json"
	"strings"
)

// NodeBridge identifies the auxiliary core for a sanitized outbound without
// decoding the password, obfuscation settings, or other credentials.
func NodeBridge(raw json.RawMessage) string {
	info, _ := OutboundDisplay(raw)
	return info.Bridge
}

// OutboundBridge classifies a node when the validated fields are already available.
func OutboundBridge(fields map[string]any) string {
	transport, _ := fields["transport"].(map[string]any)
	encryption, _ := fields["encryption"].(string)
	return bridgeFor(fields["type"], transport["type"], encryption)
}

func bridgeFor(kind, transport any, encryption string) string {
	switch {
	case kind == "oh-my-hysteria":
		return "omhy"
	case transport == "xhttp" || (kind == "vless" && encryption != "" && !strings.EqualFold(encryption, "none")):
		return "xray"
	}
	return ""
}
