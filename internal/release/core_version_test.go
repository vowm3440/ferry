package release

import (
	"runtime/debug"
	"testing"
)

func TestCoreVersionFromBuildInfo(t *testing.T) {
	const path = "github.com/sagernet/sing-box"
	for _, tc := range []struct {
		name string
		dep  *debug.Module
		want string
	}{
		{"GUI", &debug.Module{Path: "example.org/other", Version: "v1.2.3"}, CoreVersionFallback},
		{"core", &debug.Module{Path: path, Version: "v1.2.3"}, "1.2.3"},
		{"replacement", &debug.Module{Path: path, Version: "v1.2.3", Replace: &debug.Module{Version: "v1.3.0"}}, "1.3.0"},
		{"local", &debug.Module{Path: path, Version: "(devel)"}, CoreVersionFallback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := coreVersion(&debug.BuildInfo{Deps: []*debug.Module{tc.dep}}); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	if got := coreVersion(nil); got != CoreVersionFallback {
		t.Fatalf("no build info: %q", got)
	}
}
