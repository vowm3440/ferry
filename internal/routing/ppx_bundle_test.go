package routing

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"ferry/internal/spec"
)

func ppxFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/ppx/" + name + ".ppx")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPPXBundleProtocolsAuthAndMatrix(t *testing.T) {
	bundle, err := ParsePPXBundle(ppxFixture(t, "v3-auth"), spec.Default())
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Profile.Version != "101" || len(bundle.Nodes) != 3 || len(bundle.Profile.Sections) != 4 {
		t.Fatalf("unexpected profile: %+v", bundle.Profile)
	}
	for id, kind := range map[string]string{"proxy:100": "socks", "proxy:101": "http", "proxy:102": "http"} {
		var outbound map[string]any
		if json.Unmarshal(bundle.Nodes[id].Outbound, &outbound) != nil || outbound["type"] != kind || outbound["username"] != "placeholder-user" || outbound["password"] != "placeholder-password==" {
			t.Fatalf("missing backend auth for %s", id)
		}
		if id == "proxy:100" && outbound["version"] != "5" {
			t.Fatal("SOCKS5 version lost")
		}
		if id == "proxy:102" && outbound["tls"].(map[string]any)["enabled"] != true {
			t.Fatal("HTTPS TLS lost")
		}
	}
	reasons := map[string]string{"proxy:103": "unsupported_auth", "proxy:104": "unsupported_auth", "proxy:105": "unsupported_protocol", "proxy:106": "private_proxy_endpoint", "proxy:107": "invalid_proxy_endpoint", "rule:2": "catch_all_adapted", "comment:1": "comment_ignored", "rule:3": "unsupported_rule_semantics", "option:NameResolution": "system_option_skipped"}
	for _, item := range bundle.Profile.Items {
		if reason, ok := reasons[item.ID]; ok && item.ReasonCode != reason {
			t.Fatalf("%s: reason %q, want %q", item.ID, item.ReasonCode, reason)
		}
		delete(reasons, item.ID)
		if item.Selected != (item.Status != "skipped") {
			t.Fatalf("bad selection: %+v", item)
		}
	}
	if len(reasons) != 0 || bundle.Profile.Summary.ImportableNodes != 3 || bundle.Profile.Summary.ImportableRules != 2 {
		t.Fatalf("missing matrix entries: %v / %+v", reasons, bundle.Profile.Summary)
	}
	assertPPXRedacted(t, bundle.Profile, bundle.Warnings)
}

func TestPPXBundleChainsKeepClientOrderAndStandaloneNodes(t *testing.T) {
	bundle, err := ParsePPXBundle(ppxFixture(t, "v4-chains"), spec.Default())
	if err != nil {
		t.Fatal(err)
	}
	for id, count := range map[string]int{"chain:200": 2, "chain:201": 3, "chain:202": 4, "chain:203": 1} {
		chain := bundle.Chains[id]
		if len(chain) != count || chain[0].Detour != "" {
			t.Fatalf("invalid chain %s", id)
		}
		for i := 1; i < len(chain); i++ {
			if chain[i].Detour != chain[i-1].ID || chain[i].ID == bundle.Nodes["proxy:101"].ID {
				t.Fatalf("chain direction/reuse broken: %s hop %d", id, i)
			}
		}
		if spec.ValidateSourceObjects(chain, nil, nil) != nil {
			t.Fatal("chain cannot pass spec validation")
		}
	}
	if bundle.Nodes["proxy:101"].Detour != "" || bundle.Rules["rule:1"].TargetID != bundle.Chains["chain:201"][2].ID || bundle.Rules["rule:2"].TargetID != bundle.Nodes["proxy:101"].ID {
		t.Fatal("standalone rule or chain target was rewritten incorrectly")
	}
	want := map[string]string{"chain:204": "chain_too_deep", "chain:205": "chain_cycle_or_missing_hop", "chain:206": "unsupported_chain_type", "chain:207": "unsupported_chain_type", "chain:208": "chain_cycle_or_missing_hop", "chain:209": "chain_cycle_or_missing_hop", "rule:4": "unresolved_action_target"}
	for _, item := range bundle.Profile.Items {
		if reason, ok := want[item.ID]; ok && (item.ReasonCode != reason || item.Selected) {
			t.Fatalf("invalid matrix entry: %+v", item)
		}
		delete(want, item.ID)
		if item.ID == "chain:201" && !reflect.DeepEqual(item.DependsOn, []string{"proxy:100", "proxy:101", "proxy:102"}) {
			t.Fatalf("missing chain dependencies: %v", item.DependsOn)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing entries: %v", want)
	}
}

func TestPPXImportOneMiBBoundaryAndXMLLimits(t *testing.T) {
	for _, kind := range []string{"ppx", "clash", "singbox"} {
		if _, err := Import(kind, strings.Repeat("x", (1<<20)+1), spec.Default()); err == nil || !strings.Contains(err.Error(), "1 MiB") {
			t.Fatalf("%s does not enforce 1 MiB", kind)
		}
	}
	valid := "<RuleList/>"
	if _, err := ParsePPXBundle(valid+strings.Repeat(" ", (1<<20)-len(valid)), spec.Default()); err == nil || !strings.Contains(err.Error(), "文本超过限制") {
		t.Fatal("XML text limit was not enforced")
	}
	for index, input := range []string{
		"<!DOCTYPE x SYSTEM \"https://example.com/placeholder\"><RuleList/>",
		"<!DOCTYPE x [<!ENTITY x SYSTEM \"file:///placeholder\">]><RuleList>&x;</RuleList>",
		"<?fetch https://example.com?><RuleList/>",
		"<RuleList xmlns=\"urn:placeholder\"/>",
		strings.Repeat("<x>", 21) + strings.Repeat("</x>", 21),
		"<RuleList><Rule><Name>" + strings.Repeat("x", (64<<10)+1) + "</Name></Rule></RuleList>",
		"<RuleList>" + strings.Repeat("<x/>", 25001) + "</RuleList>",
	} {
		if _, err := ParsePPXBundle(input, spec.Default()); err == nil {
			t.Fatalf("unsafe XML accepted at %d", index)
		}
	}
}

func TestPPXPrivateEndpointsDoNotBlockPrivateRuleTargets(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.0.1", "169.254.1.1", "100.64.0.1", "0.0.0.0", "::1", "::", "fc00::1", "fe80::1", "::ffff:127.0.0.1"} {
		input := "<ProxifierProfile version=\"102\"><ProxyList><Proxy id=\"100\" type=\"SOCKS5\"><Address>" + host + "</Address><Port>1080</Port></Proxy></ProxyList><RuleList><Rule><Targets>10.0.0.0/8;127.0.0.1</Targets><Action type=\"Direct\"/></Rule></RuleList></ProxifierProfile>"
		bundle, err := ParsePPXBundle(input, spec.Default())
		if err != nil || len(bundle.Nodes) != 0 || len(bundle.Rules) != 1 || bundle.Profile.Items[0].ReasonCode != "private_proxy_endpoint" {
			t.Fatalf("private boundary %s: %v", host, err)
		}
	}
}

func assertPPXRedacted(t *testing.T, values ...any) {
	t.Helper()
	data, _ := json.Marshal(values)
	for _, secret := range []string{"placeholder-user", "placeholder-password==", "placeholder-encrypted", "placeholder-ntlm"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("credential escaped backend candidates")
		}
	}
}
