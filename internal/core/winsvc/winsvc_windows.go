//go:build windows

// Package winsvc manages the privileged FerryCore Windows service lifecycle
// using Clash Verge Rev's UAC elevation + protected ProgramData + SHA-256/token
// IPC authentication model (no Authenticode SPKI certificate required).
package winsvc

import (
	"context"
	"errors"
	"ferry/internal/core/host"
	"ferry/internal/ipc"
	"ferry/internal/memctl"
	"log"
	"net/http"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func configureServiceRecovery(s *mgr.Service) error {
	actions := []mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 2 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
	}
	if err := s.SetRecoveryActions(actions, 300); err != nil {
		return err
	}
	return s.SetRecoveryActionsOnNonCrashFailures(true)
}

func grantUserServiceStart(handle windows.Handle, authorizedUserSID string) error {
	if _, err := ipc.ServicePipeSDDL(authorizedUserSID); err != nil {
		return err
	}
	// Grant SYSTEM and Administrators SERVICE_ALL_ACCESS (0x000F01FF), and the
	// authorized GUI user READ_CONTROL|SERVICE_QUERY_CONFIG|SERVICE_QUERY_STATUS|SERVICE_START (0x00020095).
	sddl := "D:(A;;0x000F01FF;;;SY)(A;;0x000F01FF;;;BA)(A;;0x00020095;;;" + authorizedUserSID + ")"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("无法提取服务权限")
	}
	return windows.SetSecurityInfo(handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// RunService executes FerryCore under the Windows Service Control Manager.
func RunService(buildHandler func(*host.Host) http.Handler) error {
	paths, err := ipc.ServicePaths()
	if err != nil {
		return err
	}
	if err := ipc.VerifyInstallTree(paths.ServiceDir); err != nil {
		return err
	}
	meta, err := ipc.ReadServiceMeta(paths.ServiceMetaPath)
	if err != nil {
		return err
	}
	verifier, err := ipc.NewHashPeerVerifier(meta, paths.ServiceCorePath)
	if err != nil {
		return err
	}
	return svc.Run(ipc.ServiceName, &serviceRunner{
		meta:         meta,
		paths:        paths,
		verifier:     verifier,
		buildHandler: buildHandler,
	})
}

type serviceRunner struct {
	meta         ipc.ServiceMeta
	paths        ipc.InstallPaths
	verifier     ipc.PeerVerifier
	buildHandler func(*host.Host) http.Handler
}

const serviceShutdownStepTimeout = 5 * time.Second
const serviceStopWaitHint = 10 * time.Second

func (r *serviceRunner) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}
	listener, err := ipc.ListenServicePipe(ipc.ServicePipeName, r.meta.AuthorizedUserSID, r.verifier)
	if err != nil {
		return false, 1
	}
	coreHost := host.NewService(r.paths.RuleSetsDir)
	memctl.ReclaimAsync()
	trimCtx, trimCancel := context.WithCancel(context.Background())
	defer trimCancel()
	go memctl.StartBackgroundTrimmer(trimCtx, 30*time.Second)
	server := newServiceHTTPServer(ipc.RequireVerifiedPeerWithToken(r.meta.Token, r.buildHandler(coreHost)))
	errCh := make(chan error, 1)
	go func() { errCh <- server.Serve(listener) }()
	status <- svc.Status{State: svc.Running, Accepts: accepted}
	plannedStop, serveErr := waitControl(requests, status, errCh)
	status <- svc.Status{State: svc.StopPending, WaitHint: uint32(serviceStopWaitHint / time.Millisecond)}
	return shutdownService(plannedStop, serveErr, server.Shutdown, coreHost.Stop)
}

func newServiceHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ConnContext:       ipc.ServiceConnContext,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       ipc.IPCIdleTimeout,
		MaxHeaderBytes:    8 << 10,
	}
}

// Service-specific failure bits preserve simultaneous failures in the SCM exit code.
const (
	serveFailed uint32 = 1 << iota
	shutdownFailed
	stopFailed
)

func shutdownService(plannedStop bool, serveErr error, shutdown, stop func(context.Context) error) (bool, uint32) {
	var code uint32
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		log.Printf("FerryCore IPC server failed: %v", serveErr)
		code |= serveFailed
	}
	if err := runShutdownStep(shutdown); err != nil {
		log.Printf("FerryCore IPC shutdown failed: %v", err)
		code |= shutdownFailed
	}
	if err := runShutdownStep(stop); err != nil {
		log.Printf("FerryCore core stop failed: %v", err)
		code |= stopFailed
	}
	// A nonzero SCM exit would schedule recovery during an intentional stop.
	if plannedStop {
		return false, 0
	}
	return code != 0, code
}

func runShutdownStep(step func(context.Context) error) (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), serviceShutdownStepTimeout)
	defer cancel()
	defer func() {
		if recover() != nil {
			err = errors.New("service shutdown step panicked")
		}
	}()
	return step(ctx)
}

func waitControl(requests <-chan svc.ChangeRequest, status chan<- svc.Status, errCh <-chan error) (plannedStop bool, serveErr error) {
	for {
		select {
		case err, ok := <-errCh:
			if !ok {
				return false, errors.New("service IPC error channel closed")
			}
			return false, err
		case req, ok := <-requests:
			if !ok {
				return false, errors.New("service control channel closed")
			}
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				return true, nil
			}
		}
	}
}
