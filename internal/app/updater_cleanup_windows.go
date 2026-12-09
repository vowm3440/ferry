//go:build windows

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"ferry/internal/wintrust"
	"golang.org/x/sys/windows"
)

// CleanupUpdateGuards reclaims staging copies whose GUI already exited.
// Windows denies DeleteFile on an executing image until its guard exits.
func CleanupUpdateGuards(ctx context.Context, stage string) {
	lock, err := wintrust.PrivateStageDirectory(stage, false)
	if err != nil {
		return
	}
	defer lock.Close()
	entries, err := os.ReadDir(stage)
	if err != nil {
		return
	}
	var pending []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && isGuardName(entry.Name()) {
			pending = append(pending, filepath.Join(stage, entry.Name()))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for len(pending) > 0 {
		retry := pending[:0]
		for _, path := range pending {
			name, err := windows.UTF16PtrFromString(path)
			if err != nil {
				continue
			}
			err = windows.DeleteFile(name)
			if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				retry = append(retry, path)
			}
		}
		if len(retry) == 0 {
			return
		}
		pending = retry
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
