package convert

import (
	"strings"
	"testing"
)

func TestSubscriptionReplacesCustomProbeAndKeepsGroup(t *testing.T) {
	for _, raw := range []string{"https://status.example/secret?token=PRIVATE", "http://127.0.0.1/PRIVATE", "https://user:PRIVATE@example.com"} {
		document := `{"outbounds":[{"type":"socks","tag":"node","server":"example.com","server_port":1080},{"type":"urltest","tag":"auto","outbounds":["node"],"url":"` + raw + `","interval":"4m","tolerance":71}]}`
		got, err := ParseText(document)
		if err != nil || len(got.Groups) != 1 {
			t.Fatalf("lost imported group: %v", err)
		}
		g := got.Groups[0]
		if g.TestURL != "https://www.gstatic.com/generate_204" || g.Interval != "4m" || g.Tolerance != 71 || len(g.Members) != 1 {
			t.Fatalf("unexpected probe settings: %+v", g)
		}
		if len(got.Warnings) == 0 || strings.Contains(strings.Join(got.Warnings, " "), "PRIVATE") {
			t.Fatal("expected a redacted warning")
		}
	}
}

func TestImportKeepsKnownProbeEndpointsWithoutWarning(t *testing.T) {
	for _, raw := range []string{
		"http://www.gstatic.com/generate_204",
		"https://connectivitycheck.gstatic.com/generate_204",
		"http://cp.cloudflare.com/generate_204",
		"https://www.apple.com/library/test/success.html",
	} {
		document := `{"outbounds":[{"type":"socks","tag":"node","server":"example.com","server_port":1080},{"type":"urltest","tag":"auto","outbounds":["node"],"url":"` + raw + `","interval":"4m"}]}`
		got, err := ParseText(document)
		if err != nil || len(got.Groups) != 1 {
			t.Fatalf("ParseText(%q) returned %v", raw, err)
		}
		if got.Groups[0].TestURL != raw || len(got.Warnings) != 0 {
			t.Fatalf("trusted probe import = %+v, warnings %v", got.Groups[0], got.Warnings)
		}
	}
}

func TestImportClampsShortClashGroupIntervals(t *testing.T) {
	for _, tc := range []struct{ kind string }{{"url-test"}, {"fallback"}} {
		document := "proxies:\n  - name: node\n    type: socks5\n    server: example.com\n    port: 1080\nproxy-groups:\n  - name: auto\n    type: " + tc.kind + "\n    proxies: [node]\n    url: https://www.gstatic.com/generate_204\n    interval: 15\n"
		got, err := ParseText(document)
		if err != nil || len(got.Groups) != 1 {
			t.Fatalf("ParseText(%s) returned %v, groups=%+v skipped=%+v", tc.kind, err, got.Groups, got.Skipped)
		}
		if got.Groups[0].Interval != "1m" {
			t.Fatalf("%s interval = %q, want 1m", tc.kind, got.Groups[0].Interval)
		}
	}
}
