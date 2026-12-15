package routing

import (
	"testing"

	"ferry/internal/spec"
)

func TestBuildResolveUsesRemoteDNSForGeoIPDirectPrecheck(t *testing.T) {
	rule := spec.Rule{
		ID: "geo-cn", Name: "China direct", Enabled: true, Network: "any",
		Action: "direct", Hosts: []string{"geoip:cn"}, ResolveBefore: true,
	}
	resolved, err := BuildResolve(spec.Default(), rule)
	if err != nil {
		t.Fatal(err)
	}
	if resolved == nil || resolved["action"] != "resolve" || resolved["server"] != "__dns_remote" {
		t.Fatalf("GeoIP direct precheck must use remote DNS to avoid domestic resolver poisoning, got %v", resolved)
	}
}
