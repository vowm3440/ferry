// Package omhybridge runs one pinned oh-my-hysteria client per selected node.
package omhybridge

import (
	"errors"
	"net"
	"strconv"
	"strings"

	"ferry/internal/core/auxbridge"
	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"gopkg.in/yaml.v3"
)

type Endpoint = auxbridge.Endpoint

// BuildClientConfig translates the validated outbound, never copying client
// sections wholesale. Only Ferry may supply listeners and local paths.
func BuildClientConfig(node spec.Node, ep Endpoint) ([]byte, error) {
	o, err := policy.DecodeOutbound(node.Outbound)
	if err != nil {
		return nil, err
	}
	return buildClientConfig(node.ID, node.Detour, o, ep)
}

func buildClientConfig(id, detour string, o map[string]any, ep Endpoint) ([]byte, error) {
	if policy.OutboundBridge(o) != "omhy" || detour != "" {
		return nil, errors.New("oh-my-hysteria 节点配置无效或包含不支持的选项")
	}
	if ep.Port == 0 || ep.Username == "" || ep.Password == "" || (ep.NodeID != "" && id != ep.NodeID) {
		return nil, errors.New("oh-my-hysteria 本机桥接端口或凭据无效")
	}
	cfg := map[string]any{
		"server": serverAddress(o), "auth": o["password"], "lazy": true,
		"socks5": map[string]any{"listen": net.JoinHostPort("127.0.0.1", strconv.Itoa(int(ep.Port))), "username": ep.Username, "password": ep.Password, "disableUDP": false},
	}
	if v, ok := o["fast_open"]; ok {
		cfg["fastOpen"] = v
	}
	if obfs, ok := o["obfs"].(map[string]any); ok {
		kind := obfs["type"].(string)
		cfg["obfs"] = map[string]any{"type": kind, kind: mapFields(obfs, obfsFields)}
	}
	addClientSections(cfg, o)
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, errors.New("无法生成 oh-my-hysteria 客户端配置")
	}
	return data, nil
}

func serverAddress(o map[string]any) string {
	host := o["server"].(string)
	if ranges, ok := o["server_ports"].([]any); ok {
		ports := make([]string, len(ranges))
		for i, v := range ranges {
			ports[i] = strings.Replace(v.(string), ":", "-", 1)
		}
		return net.JoinHostPort(host, strings.Join(ports, ","))
	}
	return net.JoinHostPort(host, strconv.Itoa(int(o["server_port"].(float64))))
}

var obfsFields = map[string]string{
	"password": "password", "min_packet_size": "minPacketSize", "max_packet_size": "maxPacketSize",
	"fragmentation": "fragmentation", "padding_max": "paddingMax", "junk_packets": "junkPackets",
	"target_entropy": "targetEntropy", "extra_ports": "extraPorts",
}

func mapFields(src map[string]any, fields map[string]string) map[string]any {
	out := make(map[string]any)
	for key, name := range fields {
		if v, ok := src[key]; ok {
			out[name] = v
		}
	}
	return out
}

func addClientSections(cfg, o map[string]any) {
	if interval, ok := o["hop_interval"]; ok {
		udp := map[string]any{"hopInterval": interval}
		if maxHop, ok := o["hop_interval_max"]; ok {
			udp = map[string]any{"minHopInterval": interval, "maxHopInterval": maxHop}
		}
		cfg["transport"] = map[string]any{"type": "udp", "udp": udp}
	}
	tls := mapFields(o["tls"].(map[string]any), map[string]string{
		"server_name": "sni", "insecure": "insecure", "pin_sha256": "pinSHA256",
		"mldsa_ca": "mldsaCA", "require_mldsa": "requireMLDSA", "ech": "ech",
	})
	quic := mapFields(o, map[string]string{
		"require_pqc": "requirePQC", "pqc_group": "pqcGroup", "disable_chrome_parrot": "disableChromeParrot", "disable_path_mtu_discovery": "disablePathMTUDiscovery",
	})
	congestion := mapFields(o, map[string]string{"congestion": "type", "bbr_profile": "bbrProfile", "slow_start": "slowStart"})
	bandwidth := mapFields(o, map[string]string{"disable_loss_compensation": "disableLossCompensation"})
	for _, key := range []string{"up", "down"} {
		if v, ok := o[key+"_mbps"].(float64); ok {
			bandwidth[key] = strconv.Itoa(int(v)) + " mbps"
		}
	}
	for name, section := range map[string]map[string]any{"tls": tls, "quic": quic, "congestion": congestion, "bandwidth": bandwidth} {
		if len(section) != 0 {
			cfg[name] = section
		}
	}
}
