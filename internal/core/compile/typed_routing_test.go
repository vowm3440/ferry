package compile

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/sagernet/sing-box/option"
	corejson "github.com/sagernet/sing/common/json"
)

func TestTypedRouteMatchesContextDecoder(t *testing.T) {
	cases := []map[string]any{
		{"network": "udp", "port": []uint16{443}, "action": "reject"},
		{"ip_version": 6, "action": "reject"},
		{"network": []string{"tcp"}, "action": "route", "outbound": "__direct", "tls_fragment": true, "tls_record_fragment": true},
		{"action": "sniff", "timeout": "100ms"},
		{"action": "resolve", "server": "__dns_direct", "strategy": "ipv4_only"},
		{"type": "logical", "mode": "and", "rules": []map[string]any{{"network": "udp"}, {"ip_is_private": true, "invert": true}}, "action": "reject"},
	}
	for index, source := range cases {
		data, err := json.Marshal(source)
		if err != nil {
			t.Fatal(err)
		}
		var want option.Rule
		if err := corejson.UnmarshalContext(context.Background(), data, &want); err != nil {
			t.Fatal(err)
		}
		got, err := typedRouteRule(source)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("case %d: typed route differs from decoder: err=%v\ngot: %#v\nwant: %#v", index, err, got, want)
		}
	}
}
