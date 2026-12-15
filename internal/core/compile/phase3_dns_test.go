package compile

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/option"
	corejson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"
)

func TestFakeIPHTTPSRulesFollowModeFakeIPAndPreserveRuleModeBypasses(t *testing.T) {
	s := fixture()
	s.DNS.Mode = "fakeip"
	s.DNS.FakeIPFilter = []string{"*.corp.example"}
	s.DNS.Rules = []spec.DNSRule{{ID: "intranet", Name: "Intranet", Enabled: true, Domains: []string{"*.office.example"}, Server: "direct"}}
	s.Inbound.Tun.Enabled = true
	rules, options := phase3DNSRules(t, s)
	globalFakeIP := findDNSRule(rules, func(rule map[string]any) bool {
		return rule["clash_mode"] == "global" && rule["server"] == "__dns_fakeip"
	})
	globalNoData := findDNSRule(rules, func(rule map[string]any) bool {
		return rule["clash_mode"] == "global" && rule["action"] == "predefined" && hasDNSStrings(rule, "query_type", "HTTPS", "SVCB")
	})
	globalRemote := findDNSRule(rules, func(rule map[string]any) bool {
		return rule["clash_mode"] == "global" && rule["server"] == "__dns_remote"
	})
	if globalFakeIP < 0 || globalNoData != globalFakeIP+1 || globalRemote != globalNoData+1 {
		t.Fatalf("global FakeIP / HTTPS / remote order = %d / %d / %d", globalFakeIP, globalNoData, globalRemote)
	}
	assertPhase3NoDataRule(t, rules[globalNoData], "__tun")
	filter := findDNSRule(rules, func(rule map[string]any) bool { return dnsRuleContains(rule, "corp.example") })
	userDirect := findDNSRule(rules, func(rule map[string]any) bool { return dnsRuleContains(rule, "office.example") })
	fallbackFakeIP := findDNSRule(rules, func(rule map[string]any) bool {
		return rule["server"] == "__dns_fakeip" && rule["clash_mode"] == nil
	})
	ordinaryNoData := findDNSRule(rules, func(rule map[string]any) bool {
		return rule["action"] == "predefined" && rule["clash_mode"] == nil && hasDNSStrings(rule, "query_type", "HTTPS", "SVCB")
	})
	if filter < 0 || userDirect < 0 || fallbackFakeIP <= filter || fallbackFakeIP <= userDirect || ordinaryNoData != fallbackFakeIP+1 {
		t.Fatalf("rule-mode DNS bypass order filter=%d user=%d fakeip=%d no-data=%d", filter, userDirect, fallbackFakeIP, ordinaryNoData)
	}
	assertPhase3BoxAccepts(t, options)
}

func TestIPv4OnlyRedirhostSuppressesTUNHTTPSAndSVCB(t *testing.T) {
	s := fixture()
	s.DNS.Mode = "redirhost"
	s.DNS.Strategy = "ipv4_only"
	s.Inbound.Tun.Enabled = true
	rules, options := phase3DNSRules(t, s)
	index := findDNSRule(rules, func(rule map[string]any) bool {
		return rule["action"] == "predefined" && hasDNSStrings(rule, "query_type", "HTTPS", "SVCB")
	})
	if index < 0 {
		t.Fatal("missing IPv4-only TUN HTTPS/SVCB NODATA rule")
	}
	assertPhase3NoDataRule(t, rules[index], "__tun")
	assertPhase3BoxAccepts(t, options)
}

func TestIPv4OnlyWithoutTUNDoesNotAddHTTPSSuppression(t *testing.T) {
	s := fixture()
	s.DNS.Mode = "redirhost"
	s.DNS.Strategy = "ipv4_only"
	rules, options := phase3DNSRules(t, s)
	if findDNSRule(rules, func(rule map[string]any) bool { return rule["action"] == "predefined" }) >= 0 {
		t.Fatal("added HTTPS/SVCB suppression without a TUN inbound")
	}
	assertPhase3BoxAccepts(t, options)
}

func phase3DNSRules(t *testing.T, s spec.RunSpec) ([]map[string]any, option.Options) {
	t.Helper()
	options, err := Compile(s)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := corejson.Marshal(options.DNS.Rules)
	if err != nil {
		t.Fatal(err)
	}
	var rules []map[string]any
	if err := json.Unmarshal(raw, &rules); err != nil {
		t.Fatal(err)
	}
	return rules, options
}

func findDNSRule(rules []map[string]any, match func(map[string]any) bool) int {
	for index, rule := range rules {
		if match(rule) {
			return index
		}
	}
	return -1
}

func hasDNSStrings(rule map[string]any, key string, want ...string) bool {
	values, ok := dnsStrings(rule[key])
	if !ok || len(values) != len(want) {
		return false
	}
	for index, value := range want {
		if values[index] != value {
			return false
		}
	}
	return true
}

func hasDNSString(rule map[string]any, key, want string) bool {
	values, ok := dnsStrings(rule[key])
	if !ok {
		return false
	}
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func dnsStrings(value any) ([]string, bool) {
	switch values := value.(type) {
	case string:
		return []string{values}, true
	case []string:
		return values, true
	case []any:
		result := make([]string, 0, len(values))
		for _, value := range values {
			item, ok := value.(string)
			if !ok {
				return nil, false
			}
			result = append(result, item)
		}
		return result, true
	default:
		return nil, false
	}
}

func dnsRuleContains(rule map[string]any, fragment string) bool {
	raw, _ := json.Marshal(rule)
	return strings.Contains(string(raw), fragment)
}

func assertPhase3NoDataRule(t *testing.T, rule map[string]any, inbound string) {
	t.Helper()
	if rule["rcode"] != "NOERROR" || rule["action"] != "predefined" || !hasDNSString(rule, "inbound", inbound) || !hasDNSStrings(rule, "query_type", "HTTPS", "SVCB") {
		t.Fatalf("invalid HTTPS/SVCB NODATA rule for %s: %v", inbound, rule)
	}
}

func assertPhase3BoxAccepts(t *testing.T, options option.Options) {
	t.Helper()
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("box.New rejected Phase 3 config: %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
}
