package compile

import (
	"encoding/json"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing/service"
)

func TestCompileAdFilteringPlacesLocalRejectorsAfterDirectMode(t *testing.T) {
	s := fixture()
	s.AdFiltering = &spec.AdFilteringConfig{Mode: "optimal", Categories: []string{}, AllowDomains: []string{"allowed.example"}, CustomBlockDomains: []string{"ads.example"}}
	rules, options := compiledRouteMaps(t, s)
	if len(options.DNS.Servers) == 0 {
		t.Fatal("missing DNS servers")
	}
	foundDNS := false
	direct, adIndex, global := -1, -1, -1
	for index, rule := range rules {
		if rule["clash_mode"] == "direct" {
			direct = index
		}
		if rule["outbound"] == "__adblock_reject" {
			adIndex = index
		}
		if rule["clash_mode"] == "global" {
			global = index
		}
	}
	raw, err := json.Marshal(options.DNS.Rules)
	if err != nil {
		t.Fatal(err)
	}
	var dnsRules []map[string]any
	if err := json.Unmarshal(raw, &dnsRules); err != nil {
		t.Fatal(err)
	}
	for _, rule := range dnsRules {
		if rule["server"] == "__dns_adblock" {
			foundDNS = true
		}
	}
	if !foundDNS || direct < 0 || !(direct < adIndex && adIndex < global) {
		t.Fatalf("adblock rule order/transport missing: dns=%t direct=%d ad=%d global=%d", foundDNS, direct, adIndex, global)
	}
	instance, err := box.New(box.Options{Context: service.ExtendContext(include.Context(t.Context())), Options: options})
	if err != nil {
		t.Fatalf("box rejected custom ad-filter transports: %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
}
