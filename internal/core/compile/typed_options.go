package compile

import (
	"context"
	"encoding/json"
	"net/netip"
	"time"

	"github.com/sagernet/sing-box/option"
	corejson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/json/badoption"
)

// Only heterogeneous node and endpoint options use the context-aware decoder.
func typedControlOptions(ctx context.Context, config map[string]any) (option.Options, error) {
	logConfig := config["log"].(map[string]any)
	result := option.Options{Log: &option.LogOptions{Level: routeString(logConfig["level"])}}
	for _, value := range config["inbounds"].([]any) {
		result.Inbounds = append(result.Inbounds, typedInbound(value.(map[string]any)))
	}
	for _, value := range config["outbounds"].([]any) {
		outbound, err := typedOutbound(ctx, value.(map[string]any))
		if err != nil {
			return option.Options{}, err
		}
		result.Outbounds = append(result.Outbounds, outbound)
	}
	if endpoints, ok := config["endpoints"]; ok {
		data, err := json.Marshal(endpoints)
		if err != nil {
			return option.Options{}, err
		}
		if err = corejson.UnmarshalContext(ctx, data, &result.Endpoints); err != nil {
			return option.Options{}, err
		}
	}
	var err error
	result.DNS, err = typedDNSOptions(config["dns"].(map[string]any))
	return result, err
}

func typedInbound(source map[string]any) option.Inbound {
	result := option.Inbound{Type: routeString(source["type"]), Tag: routeString(source["tag"])}
	if result.Type == "mixed" {
		listen := badoption.Addr(netip.MustParseAddr(routeString(source["listen"])))
		result.Options = &option.HTTPMixedInboundOptions{ListenOptions: option.ListenOptions{
			Listen: &listen, ListenPort: source["listen_port"].(uint16),
		}}
	} else {
		result.Options = &option.TunInboundOptions{
			InterfaceName: routeString(source["interface_name"]), MTU: source["mtu"].(uint32),
			Address: typedPrefixes(routeStrings(source["address"])), DNSMode: routeString(source["dns_mode"]),
			AutoRoute: routeBool(source["auto_route"]), StrictRoute: routeBool(source["strict_route"]),
			Stack: routeString(source["stack"]), RouteExcludeAddress: typedPrefixes(routeStrings(source["route_exclude_address"])),
		}
	}
	return result
}

func typedPrefixes(source []string) []netip.Prefix {
	if source == nil {
		return nil
	}
	result := make([]netip.Prefix, len(source))
	for i, value := range source {
		result[i] = netip.MustParsePrefix(value)
	}
	return result
}

func typedOutbound(ctx context.Context, source map[string]any) (option.Outbound, error) {
	result := option.Outbound{Type: routeString(source["type"]), Tag: routeString(source["tag"])}
	switch result.Type {
	case "selector":
		result.Options = &option.SelectorOutboundOptions{Outbounds: routeStrings(source["outbounds"]), Default: routeString(source["default"]), InterruptExistConnections: routeBool(source["interrupt_exist_connections"])}
	case "urltest":
		interval, err := time.ParseDuration(routeString(source["interval"]))
		if source["interval"] != nil && err != nil {
			return result, err
		}
		tolerance, _ := source["tolerance"].(uint16)
		result.Options = &option.URLTestOutboundOptions{Outbounds: routeStrings(source["outbounds"]), URL: routeString(source["url"]), Interval: badoption.Duration(interval), Tolerance: tolerance, InterruptExistConnections: routeBool(source["interrupt_exist_connections"])}
	case "direct":
		if result.Tag == "__direct" {
			result.Options = &option.DirectOutboundOptions{}
			return result, nil
		}
		fallthrough
	default:
		data, err := json.Marshal(source)
		if err != nil {
			return result, err
		}
		if err = corejson.UnmarshalContext(ctx, data, &result); err != nil {
			return result, err
		}
	case "block":
		result.Options = &option.StubOptions{}
	}
	return result, nil
}
