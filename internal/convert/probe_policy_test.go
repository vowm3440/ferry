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
