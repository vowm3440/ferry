//go:build windows

package ipc

import (
	"context"
	"errors"
)

type ServiceDiagnostic struct {
	ServicePID     uint32 `json:"servicePid"`
	CoreInstanceID string `json:"coreInstanceId"`
	RestartCount   int    `json:"restartCount"`
}

// ReadServiceDiagnostic observes the already-running authenticated service. It has
// no router, child-process fallback, service wake, or stop-on-close ownership.
func ReadServiceDiagnostic(ctx context.Context) (ServiceDiagnostic, error) {
	info, err := QueryServiceStatus(ServiceName)
	if err != nil {
		return ServiceDiagnostic{}, err
	}
	if !info.Running || info.PID == 0 {
		return ServiceDiagnostic{}, errors.New("FerryCore is not running")
	}
	paths, err := ServicePaths()
	if err != nil {
		return ServiceDiagnostic{}, err
	}
	auth, err := ReadClientAuth(paths.ClientAuthPath)
	if err != nil {
		return ServiceDiagnostic{}, err
	}
	guiPath, guiHash, ok := currentGUIFingerprint()
	if !ok {
		return ServiceDiagnostic{}, errors.New("cannot verify diagnostic GUI identity")
	}
	return readServiceDiagnostic(ctx, info, paths, auth, guiPath, guiHash, newVerifiedServiceClient)
}

func readServiceDiagnostic(ctx context.Context, info ServiceInfo, paths InstallPaths, auth ClientAuth, guiPath, guiHash string, open func(uint32, InstallPaths, ClientAuth) (*Client, error)) (ServiceDiagnostic, error) {
	if !info.Installed || !info.Running || info.PID == 0 || !ServiceBinaryMatches(info.BinaryPath, paths.ServiceCorePath) {
		return ServiceDiagnostic{}, errors.New("running FerryCore service identity is unavailable")
	}
	if auth.Validate() != nil || auth.GUIExePath == "" || auth.GUIExeSHA256 == "" || !authMatchesGUI(auth, guiPath, guiHash) {
		return ServiceDiagnostic{}, errors.New("diagnostics require the authorized Ferry GUI")
	}
	client, err := open(info.PID, paths, auth)
	if err != nil {
		return ServiceDiagnostic{}, err
	}
	defer client.Close()
	// Decode presence before converting to State, where a missing counter reads as zero.
	var wire struct {
		Status         string `json:"status"`
		ServiceMode    bool   `json:"serviceMode"`
		CoreInstanceID string `json:"coreInstanceId"`
		RestartCount   *int   `json:"restartCount"`
	}
	if err := client.call(ctx, "GET", "/v1/status", nil, &wire); err != nil {
		return ServiceDiagnostic{}, err
	}
	if wire.Status != "running" || !wire.ServiceMode || wire.CoreInstanceID == "" || wire.RestartCount == nil || *wire.RestartCount < 0 {
		return ServiceDiagnostic{}, errors.New("running service lacks a valid core instance ID or restart count")
	}
	return ServiceDiagnostic{ServicePID: info.PID, CoreInstanceID: wire.CoreInstanceID, RestartCount: *wire.RestartCount}, nil
}
