package winapps

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestListRunningIncludesCurrentTestProcess(t *testing.T) {
	apps, err := ListRunning("")
	if err != nil {
		t.Fatalf("ListRunning: %v", err)
	}
	if runtime.GOOS != "windows" {
		if apps == nil {
			t.Fatal("non-Windows result must be a non-nil empty slice")
		}
		return
	}
	assertValidList(t, apps)
	assertContainsCurrentProcess(t, apps)
}

func assertValidList(t *testing.T, apps []RunningApp) {
	t.Helper()
	seen := make(map[string]bool, len(apps))
	seenNoWindow := false
	for _, app := range apps {
		key := strings.ToLower(filepath.Clean(app.Path))
		if app.Name == "" || !filepath.IsAbs(app.Path) || seen[key] || app.PIDCount < 1 {
			t.Fatalf("invalid or duplicate app entry: %+v", app)
		}
		seen[key] = true
		if !app.HasWindow {
			seenNoWindow = true
		} else if seenNoWindow {
			t.Fatal("windowed apps must sort before apps without windows")
		}
	}
}

func assertContainsCurrentProcess(t *testing.T, apps []RunningApp) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, app := range apps {
		if strings.EqualFold(filepath.Clean(app.Path), filepath.Clean(executable)) {
			return
		}
	}
	t.Fatalf("current test process %q was not enumerated", executable)
}

func TestListRunningConcurrentCalls(t *testing.T) {
	const callers = 4
	var group sync.WaitGroup
	errorsFound := make(chan error, callers)
	for i := 0; i < callers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			apps, err := ListRunning("")
			if err != nil {
				errorsFound <- err
				return
			}
			if apps == nil {
				errorsFound <- errors.New("ListRunning returned a nil slice")
			}
		}()
	}
	group.Wait()
	close(errorsFound)
	for err := range errorsFound {
		t.Error(err)
	}
}

func TestMergeProcessesDeduplicatesPathsAndChoosesTitle(t *testing.T) {
	processes := []processRecord{
		{PID: 1, Name: "sample.exe", Path: "C:/Apps/Sample.exe"},
		{PID: 2, Name: "SAMPLE.EXE", Path: "c:/apps/sample.EXE"},
	}
	windows := map[uint32]windowInfo{
		1: {HasWindow: true, Title: "Short"},
		2: {HasWindow: true, Title: "Representative Window Title"},
	}
	versionReads := 0
	apps := buildRunningApps(processes, windows, "", func(string) string {
		versionReads++
		return "Sample Product"
	})
	if len(apps) != 1 || apps[0].PIDCount != 2 || !apps[0].HasWindow || apps[0].Title != "Representative Window Title" || versionReads != 1 {
		t.Fatalf("unexpected merged apps: %+v", apps)
	}
}

func TestBuildRunningAppsSortsProductName(t *testing.T) {
	processes := []processRecord{
		{PID: 1, Name: "zeta.exe", Path: "C:/Apps/zeta.exe"},
		{PID: 2, Name: "alpha.exe", Path: "C:/Apps/alpha.exe"},
	}
	apps := buildRunningApps(processes, nil, "", func(path string) string {
		if strings.Contains(strings.ToLower(path), "zeta") {
			return "Zulu"
		}
		return "Alpha"
	})
	if len(apps) != 2 || apps[0].ProductName != "Alpha" {
		t.Fatalf("product-name sort order: %+v", apps)
	}
}

func TestSystemNoiseFilteringAndVisibleWindowException(t *testing.T) {
	processes := []processRecord{
		{PID: 1, Name: "svchost.exe", Path: "C:/Windows/svchost.exe"},
		{PID: 2, Name: "curl.exe", Path: "C:/Tools/curl.exe"},
		{PID: 3, Name: "dwm.exe", Path: "C:/Windows/dwm.exe"},
	}
	apps := buildRunningApps(processes, map[uint32]windowInfo{3: {HasWindow: true}}, "", nil)
	if len(apps) != 2 || !containsName(apps, "curl.exe") || !containsName(apps, "dwm.exe") || containsName(apps, "svchost.exe") {
		t.Fatalf("noise filtering result: %+v", apps)
	}
}

func TestQueryMatchesNamePathTitleAndProductName(t *testing.T) {
	app := RunningApp{Name: "browser.exe", Path: "C:/Apps/browser.exe", Title: "Work Dashboard", ProductName: "Example Suite"}
	for _, query := range []string{"BROWSER", "apps/browser", "dashboard", "suite"} {
		if !matchesQuery(app, query) {
			t.Errorf("query %q did not match", query)
		}
	}
	if matchesQuery(app, "unrelated") {
		t.Fatal("unrelated query matched")
	}
}

func TestVersionReadFailureKeepsApplication(t *testing.T) {
	processes := []processRecord{{PID: 1, Name: "unknown.exe", Path: "C:/Apps/unknown.exe"}}
	apps := buildRunningApps(processes, nil, "", func(string) string { return "" })
	if len(apps) != 1 || apps[0].ProductName != "" {
		t.Fatalf("version failure dropped app: %+v", apps)
	}
}

func TestBuildRunningAppsCapsResultsAndSortsWindowedFirst(t *testing.T) {
	processes := make([]processRecord, maxRunningApps+5)
	windows := make(map[uint32]windowInfo)
	for i := range processes {
		processes[i] = processRecord{PID: uint32(i + 1), Name: "app.exe", Path: filepath.Join("C:/Apps", strings.Repeat("x", i+1)+".exe")}
		if i == maxRunningApps+4 {
			windows[uint32(i+1)] = windowInfo{HasWindow: true}
		}
	}
	apps := buildRunningApps(processes, windows, "", nil)
	if len(apps) != maxRunningApps || !apps[0].HasWindow {
		t.Fatalf("unexpected result length/order: len=%d first=%+v", len(apps), apps[0])
	}
}

func containsName(apps []RunningApp, name string) bool {
	for _, app := range apps {
		if strings.EqualFold(app.Name, name) {
			return true
		}
	}
	return false
}
