package release

import "strings"

// Version is injected at build time via -ldflags "-X ferry/internal/release.Version=...".
var Version = "1.1.0-alpha.1"

// ChannelForVersion derives the default update channel from a SemVer string.
// Alpha prereleases map to "alpha", beta/rc prereleases map to "beta", and
// stable or non-release dev/ci builds default to "stable".
func ChannelForVersion(version string) string {
	_, pre, hasPre := strings.Cut(strings.TrimSpace(version), "-")
	if !hasPre || pre == "" {
		return "stable"
	}
	lower := strings.ToLower(pre)
	if hasPrereleasePrefix(lower, "alpha") {
		return "alpha"
	}
	if hasPrereleasePrefix(lower, "beta") || hasPrereleasePrefix(lower, "rc") {
		return "beta"
	}
	return "stable"
}

// DefaultUpdateChannel returns the default update channel for the running build.
func DefaultUpdateChannel() string {
	return ChannelForVersion(Version)
}

func hasPrereleasePrefix(pre, token string) bool {
	return pre == token || strings.HasPrefix(pre, token+".") || strings.HasPrefix(pre, token+"-")
}
