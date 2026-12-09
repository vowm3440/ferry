//go:build windows

package main

import (
	"errors"
	"ferry/internal/core/host"
	"ferry/internal/core/winsvc"
	"ferry/internal/ipc"
	"net/http"
	"os"
)

func runServiceCommand(command string, args []string) error {
	switch command {
	case "maintain-service":
		if len(args) == 2 && args[0] == "uninstall-service" && args[1] == "--package" {
			core, err := os.Executable()
			if err != nil {
				return err
			}
			return winsvc.UninstallPackage(core)
		}
		return coordinatedMaintenance(args)
	case "service":
		return winsvc.RunService(func(coreHost *host.Host) http.Handler {
			return ipc.NewServiceHandler(&adapter{core: coreHost})
		})
	case "uninstall-service":
		if len(args) != 0 {
			return errors.New("无效的服务卸载参数")
		}
		return maintainService(command, "", "")
	case "refresh-installed-service":
		coreExe, err := os.Executable()
		if err != nil {
			return errors.New("无法确定内核程序路径")
		}
		if len(args) == 2 && args[0] == "--install-dir" {
			return winsvc.RefreshPackage(coreExe, args[1])
		}
		if len(args) != 0 {
			return errors.New("无效的服务更新参数")
		}
		return winsvc.RefreshIfInstalled(coreExe)
	case "install-service", "repair-service":
		sid, guiExe, err := parseInstallFlags(args)
		if err != nil {
			return err
		}
		return maintainService(command, sid, guiExe)
	default:
		return errors.New("不支持的服务子命令")
	}
}

func coordinatedMaintenance(args []string) (result error) {
	if len(args) < 3 || len(args)%2 == 0 {
		return errors.New("缺少服务维护参数")
	}
	action := args[0]
	switch action {
	case "install-service", "repair-service", "uninstall-service":
	default:
		return errors.New("不支持的服务维护操作")
	}
	var id string
	for i := 1; i < len(args); i += 2 {
		switch args[i] {
		case "--maintenance-id":
			if id != "" {
				return errors.New("维护标识重复")
			}
			id = args[i+1]
		case "--gui-exe", "--user-sid":
		default:
			return errors.New("无效的服务维护参数")
		}
	}
	signals, err := ipc.OpenMaintenanceSignals(id)
	if err != nil {
		return err
	}
	defer signals.Close()
	defer func() { result = signals.ReportOutcome(result) }()
	core, err := os.Executable()
	if err != nil {
		return err
	}
	var sid, gui string
	if action != "uninstall-service" {
		sid, gui, err = parseInstallFlags(args[1:])
		if err != nil {
			return err
		}
	}
	return winsvc.Maintain(action, sid, core, gui, signals)
}

func maintainService(action, sid, gui string) error {
	core, err := os.Executable()
	if err != nil {
		return err
	}
	return winsvc.Maintain(action, sid, core, gui, nil)
}

func parseInstallFlags(args []string) (string, string, error) {
	var sid, guiExe string
	for i := 0; i+1 < len(args); i += 2 {
		switch args[i] {
		case "--user-sid":
			sid = args[i+1]
		case "--gui-exe":
			guiExe = args[i+1]
		}
	}
	if sid == "" || guiExe == "" {
		return "", "", errors.New("缺少服务安装参数（--user-sid 与 --gui-exe）")
	}
	return sid, guiExe, nil
}
