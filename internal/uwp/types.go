// Package uwp provides pure-Go, zero-CGO Windows AppContainer (UWP) loopback
// exemption discovery and configuration via firewallapi.dll.
package uwp

import (
	"slices"
	"strings"
)

// App represents a Windows UWP AppContainer and its loopback exemption state.
type App struct {
	SID         string `json:"sid"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Exempt      bool   `json:"exempt"`
	Common      bool   `json:"common,omitempty"`
}

var commonAppKeywords = []string{
	"windowsstore",
	"microsoft.copilot",
	"windows.copilot",
	"xbox",
	"gamingapp",
	"bingweather",
	"windowscommunicationsapps",
	"microsoft.todos",
	"microsoft.outlookforwindows",
	"desktopappinstaller",
}

// IsCommonSystemApp reports whether an AppContainer is a high-frequency
// Microsoft Store / Copilot / Xbox / Windows system UWP package.
func IsCommonSystemApp(name, displayName string) bool {
	hay := strings.ToLower(name + " " + displayName)
	for _, kw := range commonAppKeywords {
		if strings.Contains(hay, kw) {
			return true
		}
	}
	return false
}

// SortApps orders common and exempt UWP apps first, then alphabetically.
func SortApps(apps []App) {
	slices.SortFunc(apps, func(a, b App) int {
		if a.Common != b.Common {
			if a.Common {
				return -1
			}
			return 1
		}
		if a.Exempt != b.Exempt {
			if a.Exempt {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.DisplayName+a.Name), strings.ToLower(b.DisplayName+b.Name))
	})
}
