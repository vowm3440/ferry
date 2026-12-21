//go:build !windows

package app

import (
	"context"

	"ferry/internal/winapps"
)

type RunningApp = winapps.RunningApp

var runningAppsLister = winapps.ListRunning

func (s *System) ListRunningApps(_ context.Context, query string) ([]winapps.RunningApp, error) {
	apps, err := runningAppsLister(query)
	if err != nil {
		return []winapps.RunningApp{}, err
	}
	if apps == nil {
		return []winapps.RunningApp{}, nil
	}
	return apps, nil
}
