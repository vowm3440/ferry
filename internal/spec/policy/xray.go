package policy

import (
	"encoding/json"
	"strings"
)

// NeedsXrayBridge reports whether a sanitized outbound JSON requires the
// optional local xray-core bridge (e.g., XHTTP/SplitHTTP or VLESS encryption).
func NeedsXrayBridge(data json.RawMessage) bool {
	if len(data) == 0 {
		return false
	}
	var o map[string]any
	if json.Unmarshal(data, &o) != nil {
		return false
	}
	return OutboundNeedsXrayBridge(o)
}

// OutboundNeedsXrayBridge checks a parsed outbound map for Xray-only features.
func OutboundNeedsXrayBridge(o map[string]any) bool {
	if o == nil {
		return false
	}
	if tr, ok := o["transport"].(map[string]any); ok {
		if kind, _ := tr["type"].(string); kind == "xhttp" {
			return true
		}
	}
	if kind, _ := o["type"].(string); kind == "vless" {
		if enc, _ := o["encryption"].(string); enc != "" && !strings.EqualFold(enc, "none") {
			return true
		}
	}
	return false
}

func validXHTTPTransport(o map[string]any) bool {
	if !allowed(o, "type host path mode no_grpc_header sc_max_each_post_bytes sc_min_posts_interval_ms headers") {
		return false
	}
	if !optionalStrings(o, "host path mode sc_max_each_post_bytes sc_min_posts_interval_ms", 2048) {
		return false
	}
	if host, exists := o["host"]; exists && host != "" && !Host(host.(string)) {
		return false
	}
	if !validTransportPath(o["path"]) {
		return false
	}
	if !optionalChoice(o, "mode", "", "auto", "packet-up", "stream-up", "stream-one") {
		return false
	}
	if v, exists := o["no_grpc_header"]; exists {
		if _, ok := v.(bool); !ok {
			return false
		}
	}
	if value, exists := o["headers"]; exists {
		return validHeaders(value)
	}
	return true
}
