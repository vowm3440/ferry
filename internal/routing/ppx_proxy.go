package routing

import (
	"encoding/json"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"unicode"

	"ferry/internal/spec"
	"ferry/internal/spec/policy"
)

type ppxProxyCandidate struct {
	node    spec.Node
	summary string
	status  string
	hasAuth bool
}

func (c *ppxCompiler) parseProxy(id string, node *ppxElement) (ppxProxyCandidate, string) {
	kind := strings.ToUpper(node.attrs["type"])
	if !ppxProxyAttrs(node.attrs) || kind != "SOCKS5" && kind != "HTTP" && kind != "HTTPS" {
		return ppxProxyCandidate{}, "unsupported_protocol"
	}
	fields, reason := parsePPXProxyFields(node)
	if reason != "" {
		return ppxProxyCandidate{}, reason
	}
	address, port := fields.address, fields.port
	if !validPPXEndpoint(address, port) {
		return ppxProxyCandidate{}, "invalid_proxy_endpoint"
	}
	if privatePPXEndpoint(address) {
		return ppxProxyCandidate{}, "private_proxy_endpoint"
	}
	name := c.proxyName(node)
	outbound := map[string]any{"type": "http", "server": address, "server_port": port}
	if kind == "SOCKS5" {
		outbound["type"], outbound["version"] = "socks", "5"
	}
	if kind == "HTTPS" {
		outbound["tls"] = map[string]any{"enabled": true}
	}
	if fields.hasAuth {
		outbound["username"], outbound["password"] = fields.username, fields.password
	}
	encoded, err := json.Marshal(outbound)
	if err != nil {
		return ppxProxyCandidate{}, "unsupported_auth"
	}
	if _, err := policy.SanitizeOutbound(encoded); err != nil {
		return ppxProxyCandidate{}, "unsupported_auth"
	}
	status := "preserved"
	if kind == "HTTPS" || fields.adapted {
		status = "adapted"
	}
	nodeID := c.candidateNodeID("ppx-proxy-" + id)
	proxy := spec.Node{ID: nodeID, Tag: name, Outbound: encoded}
	if spec.ValidateSourceObjects([]spec.Node{proxy}, nil, nil) != nil {
		return ppxProxyCandidate{}, "invalid_proxy_endpoint"
	}
	return ppxProxyCandidate{node: proxy, summary: c.redact(kind + " " + net.JoinHostPort(address, strconv.Itoa(port))), status: status, hasAuth: fields.hasAuth}, ""
}

type ppxProxyFields struct {
	address  string
	port     int
	username string
	password string
	hasAuth  bool
	adapted  bool
}

func ppxProxyAttrs(attrs map[string]string) bool {
	return len(attrs) == 2 && attrs["id"] != "" && attrs["type"] != ""
}

func parsePPXProxyFields(node *ppxElement) (ppxProxyFields, string) {
	if !ppxWhitespace(node.text.String()) {
		return ppxProxyFields{}, "invalid_proxy_endpoint"
	}
	fields := ppxProxyFields{}
	seen := map[string]bool{}
	for _, child := range node.children {
		if seen[child.name] {
			if child.name == "Authentication" {
				return fields, "unsupported_auth"
			}
			return fields, "invalid_proxy_endpoint"
		}
		seen[child.name] = true
		switch child.name {
		case "Address":
			if !ppxLeaf(child) {
				return fields, "invalid_proxy_endpoint"
			}
			fields.address = strings.TrimSpace(child.text.String())
		case "Port":
			if !ppxLeaf(child) {
				return fields, "invalid_proxy_endpoint"
			}
			port, err := strconv.Atoi(strings.TrimSpace(child.text.String()))
			if err != nil {
				return fields, "invalid_proxy_endpoint"
			}
			fields.port = port
		case "Label":
			if !ppxLeaf(child) || strings.ContainsFunc(child.text.String(), unicode.IsControl) {
				return fields, "invalid_proxy_endpoint"
			}
		case "Options":
			fields.adapted = true
		case "Authentication":
			if !ppxWhitespace(child.text.String()) {
				return fields, "unsupported_auth"
			}
			var reason string
			fields.username, fields.password, fields.hasAuth, reason = parsePPXAuth(child)
			if reason != "" {
				return fields, reason
			}
		default:
			return fields, "unsupported_protocol"
		}
	}
	return fields, ""
}

func ppxLeaf(node *ppxElement) bool {
	return len(node.attrs) == 0 && len(node.children) == 0
}

func parsePPXAuth(node *ppxElement) (string, string, bool, string) {
	enabled, ok := node.attrs["enabled"]
	if !ok || enabled != "true" && enabled != "false" || len(node.attrs) != 1 {
		return "", "", false, "unsupported_auth"
	}
	values := map[string]string{}
	for _, child := range node.children {
		if child.name != "Username" && child.name != "Password" || !ppxLeafValue(child) {
			return "", "", false, "unsupported_auth"
		}
		if _, exists := values[child.name]; exists {
			return "", "", false, "unsupported_auth"
		}
		values[child.name] = strings.TrimSpace(child.text.String())
	}
	if enabled == "false" {
		return "", "", false, ""
	}
	username, userOK := values["Username"]
	password, passOK := values["Password"]
	if !userOK || !passOK || username == "" || password == "" || len(username) > 8192 || len(password) > 8192 {
		return "", "", false, "unsupported_auth"
	}
	if strings.ContainsFunc(username, unicode.IsControl) || strings.ContainsFunc(password, unicode.IsControl) {
		return "", "", false, "unsupported_auth"
	}
	return username, password, true, ""
}

func ppxLeafValue(node *ppxElement) bool {
	if len(node.children) != 0 {
		return false
	}
	if node.name == "Username" {
		return len(node.attrs) == 0
	}
	if len(node.attrs) == 0 {
		return true
	}
	return len(node.attrs) == 1 && node.attrs["encrypted"] == "false"
}

func validPPXEndpoint(host string, port int) bool {
	return port >= 1 && port <= 65535 && policy.Host(host) && !strings.Contains(host, "%")
}

func privatePPXEndpoint(host string) bool {
	address, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	address = address.Unmap()
	if address.IsLoopback() || address.IsPrivate() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsUnspecified() {
		return true
	}
	shared := netip.MustParsePrefix("100.64.0.0/10")
	return shared.Contains(address)
}
