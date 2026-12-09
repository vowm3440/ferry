//go:build !windows

package app

import (
	"context"
	"errors"
	"ferry/internal/update"
	"ferry/internal/wintrust"
)

func launchGuardedInstaller(context.Context, *wintrust.VerifiedFile, update.Manifest) error {
	return errors.New("更新安装程序仅支持 Windows")
}
