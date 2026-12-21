package winapps

import (
	"path/filepath"
	"sort"
	"strings"
)

const maxRunningApps = 200

type processRecord struct {
	PID  uint32
	Name string
	Path string
}

type windowInfo struct {
	HasWindow bool
	Title     string
}

func buildRunningApps(processes []processRecord, windows map[uint32]windowInfo, query string, readProductName func(string) string) []RunningApp {
	merged := mergeProcesses(processes, windows)
	apps := make([]RunningApp, 0, len(merged))
	for _, app := range merged {
		if readProductName != nil {
			app.ProductName = readProductName(app.Path)
		}
		if matchesQuery(app, query) {
			apps = append(apps, app)
		}
	}
	sort.SliceStable(apps, func(i, j int) bool { return lessRunningApp(apps[i], apps[j]) })
	if len(apps) > maxRunningApps {
		apps = apps[:maxRunningApps]
	}
	return apps
}

func mergeProcesses(processes []processRecord, windows map[uint32]windowInfo) map[string]RunningApp {
	merged := make(map[string]RunningApp)
	for _, process := range processes {
		app, key, ok := appForProcess(process, windows[process.PID])
		if !ok {
			continue
		}
		current, exists := merged[key]
		if exists {
			current = mergeApp(current, app)
		} else {
			current = app
		}
		merged[key] = current
	}
	return merged
}

func appForProcess(process processRecord, window windowInfo) (RunningApp, string, bool) {
	path := filepath.Clean(strings.TrimSpace(process.Path))
	if path == "." {
		return RunningApp{}, "", false
	}
	name := strings.TrimSpace(process.Name)
	if name == "" {
		name = filepath.Base(path)
	}
	if isSystemNoise(name) && !window.HasWindow {
		return RunningApp{}, "", false
	}
	app := RunningApp{Name: name, Path: path, Title: window.Title, PIDCount: 1, HasWindow: window.HasWindow}
	return app, strings.ToLower(path), true
}

func mergeApp(current, next RunningApp) RunningApp {
	current.PIDCount += next.PIDCount
	current.Path = preferredText(current.Path, next.Path)
	current.Name = preferredText(current.Name, next.Name)
	current.HasWindow = current.HasWindow || next.HasWindow
	current.Title = preferredTitle(current.Title, next.Title)
	return current
}

func preferredText(a, b string) string {
	if strings.ToLower(b) < strings.ToLower(a) || (strings.EqualFold(a, b) && b < a) {
		return b
	}
	return a
}

func preferredTitle(a, b string) string {
	if len(b) > len(a) || (len(b) == len(a) && preferredText(a, b) == b) {
		return b
	}
	return a
}

func isSystemNoise(name string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(name)))
	base = strings.TrimSuffix(base, ".exe")
	switch base {
	case "svchost", "conhost", "csrss", "dwm", "fontdrvhost", "sihost", "taskhostw", "ctfmon", "runtimebroker", "searchhost", "shellexperiencehost", "startmenuexperiencehost", "dllhost", "backgroundtaskhost", "wmiprvse", "registry", "idle", "system":
		return true
	default:
		return false
	}
}

func matchesQuery(app RunningApp, query string) bool {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return true
	}
	for _, value := range []string{app.Name, app.Path, app.Title, app.ProductName} {
		if strings.Contains(strings.ToLower(value), query) {
			return true
		}
	}
	return false
}

func lessRunningApp(a, b RunningApp) bool {
	if a.HasWindow != b.HasWindow {
		return a.HasWindow
	}
	if left, right := sortLabel(a), sortLabel(b); left != right {
		return left < right
	}
	if left, right := strings.ToLower(a.Name), strings.ToLower(b.Name); left != right {
		return left < right
	}
	return strings.ToLower(a.Path) < strings.ToLower(b.Path)
}

func sortLabel(app RunningApp) string {
	label := strings.TrimSpace(app.ProductName)
	if label == "" {
		label = app.Name
	}
	return strings.ToLower(label)
}
