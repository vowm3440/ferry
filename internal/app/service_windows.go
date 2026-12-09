//go:build windows

package app

import (
	"context"
	"errors"
	"ferry/internal/ipc"
	"ferry/internal/release"
	"path/filepath"
)

// WindowsServiceController uses Clash Verge Rev's UAC ("runas") elevation flow
// to install, repair, and uninstall FerryCore without Authenticode SPKI pins.
type WindowsServiceController struct {
	guiExe  string
	coreExe string
}

func NewWindowsServiceController(guiExe, coreExe string) *WindowsServiceController {
	return &WindowsServiceController{
		guiExe:  filepath.Clean(guiExe),
		coreExe: filepath.Clean(coreExe),
	}
}

func (c *WindowsServiceController) Status() (ServiceStatus, error) {
	installed, running, needsRepair, startType, err := ipc.InspectService(c.guiExe)
	if err != nil {
		return ServiceStatus{StartType: "disabled"}, err
	}
	return ServiceStatus{
		Installed:   installed,
		Running:     running,
		NeedsRepair: needsRepair,
		StartType:   startType,
		Version:     release.Version,
	}, nil
}

func (c *WindowsServiceController) EnsureRunning() error {
	if err := ipc.StartWindowsService(ipc.ServiceName); err != nil {
		return err
	}
	installed, running, needsRepair, _, err := ipc.InspectService(c.guiExe)
	if err != nil || !installed || !running || needsRepair {
		return errors.New("系统服务异常或需要更新，请修复服务")
	}
	return nil
}

func (c *WindowsServiceController) Begin(ctx context.Context, action string) (ipc.ServiceTransaction, error) {
	// Older helpers reject this command before performing any service action.
	args := []string{"maintain-service", action}
	switch action {
	case "install-service", "repair-service":
		sid, err := ipc.CurrentUserSID()
		if err != nil {
			return nil, err
		}
		args = append(args, "--user-sid", sid, "--gui-exe", c.guiExe)
	case "uninstall-service":
	default:
		return nil, errors.New("不支持的服务操作")
	}
	return ipc.BeginElevatedMaintenance(ctx, c.coreExe, args)
}
