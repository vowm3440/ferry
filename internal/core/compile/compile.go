// Package compile maps a validated RunSpec to core options without side effects.
package compile

import (
	"context"
	"encoding/json"
	"errors"
	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
	corejson "github.com/sagernet/sing/common/json"
)

const ProxyTag = "proxy"

// BridgeEndpoint identifies an authenticated loopback SOCKS5 bridge port for a
// node handled by an auxiliary core (such as sandboxed xray-core).
type BridgeEndpoint struct {
	Port     uint16
	Username string
	Password string
}

// ExtraInboundTag returns the compiled sing-box inbound tag for a PortBinding.
func ExtraInboundTag(id string) string { return "in-bind-" + id }

func Compile(s spec.RunSpec) (option.Options, error) {
	return CompileWithBridge(s, nil)
}

func CompileWithBridge(s spec.RunSpec, bridges map[string]BridgeEndpoint) (option.Options, error) {
	options, _, err := CompileWithRuleMeta(s, bridges)
	return options, err
}

// CompileWithRuleMeta builds both products from the same ordered matcher table.
func CompileWithRuleMeta(s spec.RunSpec, bridges map[string]BridgeEndpoint) (option.Options, []RuleMeta, error) {
	if err := s.Validate(); err != nil {
		return option.Options{}, nil, err
	}
	if len(s.Nodes) == 0 {
		return option.Options{}, nil, errors.New("请先配置至少一个代理节点")
	}
	outbounds, endpoints, err := compileOutbounds(s, bridges)
	if err != nil {
		return option.Options{}, nil, err
	}
	route, meta, err := compileRoute(s)
	if err != nil {
		return option.Options{}, nil, err
	}
	inbounds := compileInbounds(s)
	config := map[string]any{
		"log":       map[string]any{"level": s.Log.Level},
		"inbounds":  inbounds,
		"outbounds": outbounds, "route": route, "dns": compileDNS(s),
	}
	if len(endpoints) > 0 {
		config["endpoints"] = endpoints
	}
	data, err := json.Marshal(config)
	if err != nil {
		return option.Options{}, nil, errors.New("无法生成内核配置")
	}
	var options option.Options
	if err := corejson.UnmarshalContext(include.Context(context.Background()), data, &options); err != nil {
		return option.Options{}, nil, errors.New("当前内核不支持此节点配置")
	}
	return options, meta, nil
}

func compileInbounds(s spec.RunSpec) []any {
	listen := "127.0.0.1"
	if s.Inbound.AllowLAN {
		listen = "0.0.0.0"
	}
	inbounds := []any{map[string]any{"type": "mixed", "tag": "__mixed", "listen": listen, "listen_port": s.Inbound.MixedPort}}
	for _, b := range s.Inbound.ExtraInbounds {
		if !b.Enabled {
			continue
		}
		bindListen := "127.0.0.1"
		if b.AllowLAN {
			bindListen = "0.0.0.0"
		}
		inbounds = append(inbounds, map[string]any{
			"type": "mixed", "tag": ExtraInboundTag(b.ID),
			"listen": bindListen, "listen_port": b.Port,
		})
	}
	if s.Inbound.Tun.Enabled {
		inbounds = append(inbounds, compileTunInbound(s.Inbound.Tun))
	}
	return inbounds
}

func compileTunInbound(t spec.Tun) map[string]any {
	stack := t.Stack
	if stack == "" {
		stack = "mixed"
	}
	mtu := t.MTU
	if mtu == 0 {
		mtu = 1500
	}
	// Always capture IPv6 on TUN (combined with ip_version=6 reject under ipv4_only)
	// so dual-stack hosts cannot leak WebRTC/BT literal IPv6 traffic outside TUN.
	address := []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"}
	tun := map[string]any{
		"type":           "tun",
		"tag":            "__tun",
		"interface_name": "FerryTun",
		"address":        address,
		"mtu":            mtu,
		"auto_route":     true,
		"strict_route":   t.StrictRoute,
		"stack":          stack,
	}
	if t.DNSMode != "" {
		tun["dns_mode"] = t.DNSMode
	}
	if len(t.Excludes) > 0 {
		tun["route_exclude_address"] = t.Excludes
	}
	return tun
}

func defaultProxy(s spec.RunSpec) string {
	if len(s.Groups) > 0 {
		return s.Groups[0].ID
	}
	return ProxyTag
}
