package app

import (
	"bytes"
	"encoding/json"
	"testing"

	"ferry/internal/spec"
)

func TestSameRunSpecJSONPreservesMarshalEquality(t *testing.T) {
	cases := []struct {
		name string
		a, b spec.RunSpec
	}{
		{name: "nil and empty omitempty slices", a: spec.RunSpec{DNS: spec.DNS{Servers: nil}}, b: spec.RunSpec{DNS: spec.DNS{Servers: []spec.DNSServer{}}}},
		{name: "nil and empty required slices", a: spec.RunSpec{Nodes: nil}, b: spec.RunSpec{Nodes: []spec.Node{}}},
		{name: "raw message whitespace", a: spec.RunSpec{Nodes: []spec.Node{{Outbound: json.RawMessage(`{"type": "socks"}`)}}}, b: spec.RunSpec{Nodes: []spec.Node{{Outbound: json.RawMessage(`{"type":"socks"}`)}}}},
		{name: "changed scalar", a: spec.RunSpec{Mode: "rule"}, b: spec.RunSpec{Mode: "global"}},
		{name: "changed OMHY executable", a: spec.RunSpec{}, b: spec.RunSpec{OMHYBridge: spec.XrayBridgeConfig{BinaryPath: "C:/Tools/oh-my-hysteria.exe"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := json.Marshal(tc.a)
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(tc.b)
			if err != nil {
				t.Fatal(err)
			}
			want := bytes.Equal(a, b)
			if got := sameRunSpecJSON(tc.a, tc.b); got != want {
				t.Fatalf("sameRunSpecJSON() = %v, JSON equality = %v", got, want)
			}
		})
	}
}
