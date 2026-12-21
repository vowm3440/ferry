package app

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"ferry/internal/winapps"
)

func TestListRunningAppsForwardsQueryAndResults(t *testing.T) {
	previous := runningAppsLister
	t.Cleanup(func() { runningAppsLister = previous })
	want := []winapps.RunningApp{{Name: "browser.exe", Path: "C:/Apps/browser.exe", PIDCount: 1}}
	querySeen := ""
	runningAppsLister = func(query string) ([]winapps.RunningApp, error) {
		querySeen = query
		return want, nil
	}
	got, err := (&System{}).ListRunningApps(context.Background(), "browser")
	if err != nil || querySeen != "browser" || !reflect.DeepEqual(got, want) {
		t.Fatalf("ListRunningApps = (%+v, %v), query=%q", got, err, querySeen)
	}
}

func TestListRunningAppsReturnsNonNilEmptySlice(t *testing.T) {
	previous := runningAppsLister
	t.Cleanup(func() { runningAppsLister = previous })
	runningAppsLister = func(string) ([]winapps.RunningApp, error) { return nil, nil }
	got, err := (&System{}).ListRunningApps(context.Background(), "")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("ListRunningApps empty result = (%v, %v)", got, err)
	}
}

func TestListRunningAppsReturnsSafeEmptyResultOnError(t *testing.T) {
	previous := runningAppsLister
	t.Cleanup(func() { runningAppsLister = previous })
	wantErr := errors.New("enumeration failed")
	runningAppsLister = func(string) ([]winapps.RunningApp, error) { return nil, wantErr }
	got, err := (&System{}).ListRunningApps(context.Background(), "")
	if got == nil || len(got) != 0 || !errors.Is(err, wantErr) {
		t.Fatalf("ListRunningApps error result = (%v, %v)", got, err)
	}
}
