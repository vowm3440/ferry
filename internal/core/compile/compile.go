// Package compile maps a validated RunSpec to core options without side effects.
package compile

import (
	"context"
	"encoding/json"
	"errors"

	"ferry/internal/core/auxbridge"
	include "ferry/internal/core/boxinclude"
	"ferry/internal/routing"
	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

const ProxyTag = "proxy"

// BridgeEndpoint identifies an authenticated loopback SOCKS5 bridge port for a
// node handled by an auxiliary core (such as sandboxed xray-core).
type BridgeEndpoint = auxbridge.Endpoint

type BridgePaths struct {
	Xray, OMHY string
}

type Plan struct {
	config       spec.RunSpec
	expandedApps map[string][]string
	*spec.ValidatedSpec
	Xray, OMHY []spec.ParsedNode
}

func Prepare(config spec.RunSpec) (*Plan, error) {
	config = config.Clone()
	config.NormalizeAdFiltering()
	validated, err := config.ValidateAndParse()
	if err != nil {
		return nil, err
	}
	if len(validated.Nodes) == 0 {
		return nil, errors.New("请先配置至少一个代理节点")
	}
	expandedApps := copyExpandedRuleApps(config, validated)
	plan := &Plan{config: config, ValidatedSpec: validated, expandedApps: expandedApps}
	for _, node := range validated.Nodes {
		switch {
		case node.Bridge == "xray" && config.XrayBridge.Enabled:
			plan.Xray = append(plan.Xray, node)
		case node.Bridge == "omhy" && config.OMHYBridge.Enabled:
			plan.OMHY = append(plan.OMHY, node)
		}
	}
	return plan, nil
}

// ExtraInboundTag returns the compiled sing-box inbound tag for a PortBinding.
func ExtraInboundTag(id string) string { return "in-bind-" + id }

func Compile(s spec.RunSpec) (option.Options, error) {
	return CompileWithBridge(s, nil)
}

func CompileWithBridge(s spec.RunSpec, bridges map[string]BridgeEndpoint) (option.Options, error) {
	options, _, err := CompileContext(context.Background(), s, bridges)
	return options, err
}

// CompileContext preserves caller services, including the deprecation reporter,
// while registering the same protocol options used to construct the core.
func CompileContext(ctx context.Context, s spec.RunSpec, bridges map[string]BridgeEndpoint) (option.Options, []RuleMeta, error) {
	plan, err := Prepare(s)
	if err != nil {
		return option.Options{}, nil, err
	}
	return plan.Build(ctx, bridges, BridgePaths{})
}

func (plan *Plan) Build(ctx context.Context, bridges map[string]BridgeEndpoint, paths BridgePaths) (option.Options, []RuleMeta, error) {
	s := plan.config
	if paths.Xray != "" {
		s.XrayBridge.BinaryPath = paths.Xray
		if err := spec.ValidateBridge("Xray", s.XrayBridge); err != nil {
			return option.Options{}, nil, err
		}
	}
	if paths.OMHY != "" {
		s.OMHYBridge.BinaryPath = paths.OMHY
		if err := spec.ValidateBridge("oh-my-hysteria", s.OMHYBridge); err != nil {
			return option.Options{}, nil, err
		}
	}
	outbounds, endpoints := compileOutbounds(plan.Nodes, s.Groups, bridges)
	outbounds = append(outbounds, adFilterOutbounds(s)...)
	route, rawRoute, meta, err := compileRouteWithApps(s, plan.bridgeBypasses(s), plan.expandedApps)
	if err != nil {
		return option.Options{}, nil, err
	}
	inbounds := compileInbounds(s)
	config := map[string]any{
		"log":       map[string]any{"level": s.Log.Level},
		"inbounds":  inbounds,
		"outbounds": outbounds, "dns": compileDNS(s, plan.Nodes),
	}
	if len(endpoints) > 0 {
		config["endpoints"] = endpoints
	}
	data, err := json.Marshal(config)
	if err != nil {
		return option.Options{}, nil, errors.New("无法生成内核配置")
	}
	// Protocol registration writes into the service registry. Keep those writes
	// local while sharing the caller's services, including deprecated.Manager.
	ctx = include.Context(service.ExtendContext(ctx))
	options, err := typedControlOptions(ctx, config)
	if err != nil {
		return option.Options{}, nil, errors.New("当前内核不支持此节点配置")
	}
	options.Route = &route
	options.RawMessage = appendRouteRawMessage(data, rawRoute)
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

// DefaultProxy is the outbound used for the final route and global mode.
func DefaultProxy(s spec.RunSpec) string {
	return routing.OutboundTag(s, "")
}
