package release

import (
	"runtime/debug"
	"strings"
	"sync"
)

// CoreVersionFallback is used by binaries that do not link the core (including the GUI).
const CoreVersionFallback = "1.14.9"

// CoreVersion reports the linked sing-box version without importing the core.
var CoreVersion = sync.OnceValue(func() string {
	info, _ := debug.ReadBuildInfo()
	return coreVersion(info)
})

func coreVersion(info *debug.BuildInfo) string {
	if info != nil {
		for _, dep := range info.Deps {
			if dep.Path != "github.com/sagernet/sing-box" {
				continue
			}
			if dep.Replace != nil {
				dep = dep.Replace
			}
			if version := strings.TrimPrefix(dep.Version, "v"); version != "" && version != "(devel)" {
				return version
			}
		}
	}
	return CoreVersionFallback
}
