package compile

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
	corejson "github.com/sagernet/sing/common/json"
)

func TestTypedControlOptionsMatchContextDecoder(t *testing.T) {
	for _, strategy := range []string{"ipv4_only", "prefer_ipv6"} {
		for _, mode := range []string{"fakeip", "redirhost"} {
			s := fixture()
			s.DNS.Strategy, s.DNS.Mode = strategy, mode
			s.Inbound.Tun.Enabled = true
			s.Inbound.Tun.Excludes = []string{"192.0.2.0/24"}
			s.DNS.Hosts = []spec.HostEntry{{Domain: "host.example", IPs: []string{"192.0.2.1", "2001:db8::1"}}}
			for i, address := range []string{"udp://8.8.8.8", "tcp://8.8.4.4:5353", "tls://1.1.1.1", "https://1.1.1.1/custom"} {
				s.DNS.Servers = append(s.DNS.Servers, spec.DNSServer{ID: string(rune('a' + i)), Name: "DNS", Address: address, Detour: "proxy"})
			}
			plan, err := Prepare(s)
			if err != nil {
				t.Fatal(err)
			}
			outbounds, endpoints := compileOutbounds(plan.Nodes, s.Groups, nil)
			config := map[string]any{"log": map[string]any{"level": "info"}, "inbounds": compileInbounds(s), "outbounds": outbounds, "dns": compileDNS(s, plan.Nodes)}
			if len(endpoints) > 0 {
				config["endpoints"] = endpoints
			}
			ctx := include.Context(context.Background())
			got, err := typedControlOptions(ctx, config)
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(config)
			var want option.Options
			if err := corejson.UnmarshalContext(ctx, data, &want); err != nil {
				t.Fatal(err)
			}
			want.RawMessage = nil
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s/%s typed options differ\ngot: %#v\nwant: %#v", strategy, mode, got, want)
			}
		}
	}
}
