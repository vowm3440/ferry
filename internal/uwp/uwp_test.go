package uwp

import (
	"runtime"
	"testing"
)

func TestCommonSystemAppClassificationAndSorting(t *testing.T) {
	if !IsCommonSystemApp("Microsoft.WindowsStore_8wekyb3d8bbwe", "Microsoft Store") {
		t.Fatal("expected WindowsStore to be classified as common")
	}
	if !IsCommonSystemApp("Microsoft.Copilot_8wekyb3d8bbwe", "Copilot") {
		t.Fatal("expected Copilot to be classified as common")
	}
	if IsCommonSystemApp("Contoso.CustomTool_1234", "Custom Tool") {
		t.Fatal("unexpected common classification for third-party app")
	}
	apps := []App{
		{SID: "S-1-15-2-3", Name: "Zebra", DisplayName: "Zebra"},
		{SID: "S-1-15-2-2", Name: "Alpha", DisplayName: "Alpha", Exempt: true},
		{SID: "S-1-15-2-1", Name: "Microsoft.WindowsStore", DisplayName: "Microsoft Store", Common: true},
	}
	SortApps(apps)
	if apps[0].Name != "Microsoft.WindowsStore" || apps[1].Name != "Alpha" || apps[2].Name != "Zebra" {
		t.Fatalf("unexpected sort order: %+v", apps)
	}
}

func TestListAppsOnWindowsDoesNotCrash(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows only")
	}
	apps, err := ListApps()
	if err != nil {
		t.Fatalf("ListApps failed on Windows: %v", err)
	}
	// On real Windows machines, UWP enumeration succeeds cleanly with valid SIDs.
	for _, app := range apps {
		if app.SID == "" {
			t.Fatalf("empty SID returned in UWP app entry: %+v", app)
		}
	}
}
