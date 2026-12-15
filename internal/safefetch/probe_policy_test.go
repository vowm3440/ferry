package safefetch

import "testing"

func TestNormalizeImportedProbeAcceptsKnownConnectivityEndpoints(t *testing.T) {
	urls := []string{
		"http://www.gstatic.com/generate_204",
		"https://www.gstatic.com/generate_204",
		"http://connectivitycheck.gstatic.com/generate_204",
		"https://connectivitycheck.gstatic.com/generate_204",
		"http://cp.cloudflare.com/generate_204",
		"https://cp.cloudflare.com/generate_204",
		"http://www.apple.com/library/test/success.html",
		"https://www.apple.com/library/test/success.html",
	}
	for _, raw := range urls {
		t.Run(raw, func(t *testing.T) {
			got := raw
			if NormalizeImportedProbe(&got) {
				t.Fatalf("trusted probe was reported as replaced: %q", got)
			}
			if got != raw {
				t.Fatalf("trusted probe changed to %q", got)
			}
		})
	}
}

func TestNormalizeImportedProbeStillReplacesUnknownAndTrackedURLs(t *testing.T) {
	for _, raw := range []string{"https://status.example/ping", "https://www.gstatic.com/generate_204?utm_source=client"} {
		got := raw
		if !NormalizeImportedProbe(&got) || got != DefaultProbeURL {
			t.Fatalf("NormalizeImportedProbe(%q) = %q, want replacement", raw, got)
		}
	}
}
