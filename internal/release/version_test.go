package release

import (
	"strings"
	"testing"
)

func TestChannelForVersion(t *testing.T) {
	cases := []struct {
		version string
		want    string
	}{
		{"1.0.0", "stable"},
		{"1.1.0", "stable"},
		{"1.1.0-alpha", "alpha"},
		{"1.1.0-alpha.1", "alpha"},
		{"1.1.0-alpha-2", "alpha"},
		{"1.1.0-ALPHA.3", "alpha"},
		{"1.1.0-alpha.1-ci", "alpha"},
		{"1.1.0-beta", "beta"},
		{"1.1.0-beta.1", "beta"},
		{"1.1.0-rc.1", "beta"},
		{"1.0.0-ci", "stable"},
		{"1.0.0-dev", "stable"},
		{"", "stable"},
	}
	for _, tc := range cases {
		if got := ChannelForVersion(tc.version); got != tc.want {
			t.Errorf("ChannelForVersion(%q) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestRequireUpdateFeedIncludesAllChannels(t *testing.T) {
	feed, err := RequireUpdateFeed()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(feed.ManifestURL, "/releases/latest/download/manifest-stable.json") {
		t.Fatalf("unexpected stable feed URL: %s", feed.ManifestURL)
	}
	if !strings.Contains(feed.BetaManifestURL, "/releases/download/manifest-beta/manifest-beta.json") {
		t.Fatalf("unexpected beta feed URL: %s", feed.BetaManifestURL)
	}
	if !strings.Contains(feed.AlphaManifestURL, "/releases/download/manifest-alpha/manifest-alpha.json") {
		t.Fatalf("unexpected alpha feed URL: %s", feed.AlphaManifestURL)
	}
}
