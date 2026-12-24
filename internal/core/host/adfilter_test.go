package host

import (
	"context"
	"strconv"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

func TestAdFilterTelemetryIsBounded(t *testing.T) {
	c := newAdFilterTelemetry("optimal", []string{"ads"})
	c.RecordAdBlock(telemetry.AdBlockEvent{Domain: "first.example", Layer: "dns"})
	for i := 0; i < adFilterRecentCapacity+32; i++ {
		c.RecordAdBlock(telemetry.AdBlockEvent{Domain: "recent.example", Layer: "dns", Category: "ads"})
	}
	for i := 0; i < adFilterDomainCapacity+32; i++ {
		c.RecordAdBlock(telemetry.AdBlockEvent{Domain: "random-" + strconv.Itoa(i) + ".example", Layer: "route", Category: "ads"})
	}
	snapshot := c.Snapshot(context.Background())
	if len(snapshot.Recent) != adFilterRecentCapacity || len(snapshot.TopDomains) > adFilterDomainCapacity || snapshot.OverflowEvents == 0 {
		t.Fatalf("snapshot bounds = %+v", snapshot)
	}
	category := newAdFilterTelemetry("basic", []string{"ads"})
	category.RecordAdBlock(telemetry.AdBlockEvent{Domain: "single.example", Layer: "dns"})
	if got := category.Snapshot(context.Background()).Recent[0].Category; got != "ads" {
		t.Fatalf("category not attributed: %q", got)
	}
}

func TestTestRuleAdFilterHonorsModesAndAllowFallback(t *testing.T) {
	base := spec.Default()
	base.AdFiltering = &spec.AdFilteringConfig{Mode: "optimal", Categories: []string{}, AllowDomains: []string{"allowed.ads.example"}, CustomBlockDomains: []string{"ads.example"}}
	h := New()
	for _, mode := range []string{"rule", "global"} {
		config := base.Clone()
		config.Mode = mode
		result, err := h.TestRule(context.Background(), telemetry.RuleTestRequest{Config: config, Host: "tracker.ads.example", Port: 443, Network: "tcp"})
		if err != nil || result.MatchedRuleID != "adfilter" {
			t.Fatalf("%s mode block result = %+v, err=%v", mode, result, err)
		}
	}
	direct := base.Clone()
	direct.Mode = "direct"
	result, err := h.TestRule(context.Background(), telemetry.RuleTestRequest{Config: direct, Host: "tracker.ads.example", Port: 443, Network: "tcp"})
	if err != nil || result.MatchedRuleID == "adfilter" {
		t.Fatalf("direct mode applied ad filter: %+v, err=%v", result, err)
	}
	base.Rules = []spec.Rule{{ID: "fallback", Name: "fallback", Enabled: true, Hosts: []string{"allowed.ads.example"}, Network: "any", Action: "direct"}}
	result, err = h.TestRule(context.Background(), telemetry.RuleTestRequest{Config: base, Host: "allowed.ads.example", Port: 443, Network: "tcp"})
	if err != nil || result.MatchedRuleID != "fallback" || result.Action != "direct" {
		t.Fatalf("allow list did not fall through to user route: %+v, err=%v", result, err)
	}
}
