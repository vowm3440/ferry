package convert

import (
	"errors"
	"net"
	"net/url"
	"strings"

	"ferry/internal/spec"
)

// Only emit options understood by the upstream share URI parser. In particular,
// mport, Gecko packet sizes, hop timing, and bandwidth are not share parameters.
func exportOMHYURI(node spec.ParsedNode) (string, error) {
	o := node.Fields
	if node.Detour != "" {
		return "", errors.New("oh-my-hysteria does not support detour chains in URI exports")
	}
	tls, _ := o["tls"].(map[string]any)
	obfs, _ := o["obfs"].(map[string]any)
	if !onlyKeys(o, "type server server_port server_ports password tls obfs require_pqc pqc_group") ||
		!onlyKeys(tls, "enabled server_name insecure pin_sha256 mldsa_ca require_mldsa ech") ||
		!onlyKeys(obfs, "type password max_packet_size fragmentation padding_max junk_packets extra_ports target_entropy") ||
		(obfs["type"] == "gecko" && obfs["max_packet_size"] != nil) {
		return "", errors.New("oh-my-hysteria 参数无法完整表示为 URI，请使用 JSON 导出")
	}
	q := url.Values{}
	for field, key := range map[string]string{"server_name": "sni", "insecure": "insecure", "pin_sha256": "pinSHA256", "mldsa_ca": "mldsa-ca", "require_mldsa": "require-mldsa", "ech": "ech"} {
		if v, ok := tls[field]; ok {
			q.Set(key, omhyQueryValue(v))
		}
	}
	for _, field := range []string{"require_pqc", "pqc_group"} {
		if v, ok := o[field]; ok {
			q.Set(strings.ReplaceAll(field, "_", "-"), omhyQueryValue(v))
		}
	}
	if obfs != nil {
		exportOMHYObfs(q, obfs)
	}
	if !omhyQuery(q) {
		// Distinguish an otherwise native-looking link on reimport.
		q.Set("require-pqc", omhyMarker)
	}
	port := scalar(o["server_port"])
	if o["server_ports"] != nil {
		port = scalar(hysteriaShareFields(o)["ports"])
		if !strings.ContainsAny(port, ",-") {
			port += "-" + port // Retain single-element hopping lists.
		}
	}
	u := url.URL{Scheme: "hysteria2", User: url.User(scalar(o["password"])), Host: net.JoinHostPort(scalar(o["server"]), port), Path: "/", RawQuery: q.Encode(), Fragment: node.Tag}
	return u.String(), nil
}

func omhyQueryValue(value any) string {
	if value == true {
		return "1"
	}
	return scalar(value)
}

func exportOMHYObfs(q url.Values, obfs map[string]any) {
	kind := scalar(obfs["type"])
	q.Set("obfs", kind)
	q.Set("obfs-password", scalar(obfs["password"]))
	for _, field := range []string{"max_packet_size", "fragmentation", "padding_max", "junk_packets", "target_entropy"} {
		if v, ok := obfs[field]; ok {
			value := omhyQueryValue(v)
			if v == false {
				value = "0" // Blink only accepts 0 and 1.
			}
			q.Set(kind+"-"+strings.ReplaceAll(field, "_", "-"), value)
		}
	}
	if ports, ok := obfs["extra_ports"].([]any); ok {
		parts := make([]string, len(ports))
		for i, port := range ports {
			parts[i] = scalar(port)
		}
		q.Set(kind+"-extra-ports", strings.Join(parts, ","))
	}
}
