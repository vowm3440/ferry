package spec

import "testing"

func TestGroupRequiresPublicProbeTarget(t *testing.T) {
	g := Group{ID: "g", Name: "test", Type: "urltest", Members: []string{"n"}}
	for _, target := range []string{"https://x.localhost./health", "http://[::ffff:192.168.1.2]/", "http://198.18.0.1/", "https://[fd00::1]/", "https://u:secret@public.example/"} {
		g.TestURL = target
		if err := validateGroup(g); err == nil {
			t.Fatalf("accepted non-public probe")
		}
	}
	g.TestURL = "https://status.example/custom"
	if err := validateGroup(g); err != nil {
		t.Fatalf("rejected manual public probe: %v", err)
	}
}
