//go:build windows

package winsvc

import (
	"errors"
	"syscall"
	"time"
	"unsafe"

	"ferry/internal/ipc"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

type windowsRegistration struct {
	manager                                  *mgr.Mgr
	service                                  *mgr.Service
	prior                                    mgr.Config
	priorACL                                 *windows.ACL
	priorSD                                  string
	priorState                               svc.Status
	existed, created, changed, stopRequested bool
}

// This refusal precedes every file operation and Stop control request.
var errOriginalChanged = errors.Join(ipc.ErrServiceOutcomeUnknown, errors.New("已有服务在维护准备期间改变"))
var errRegistrationClaimed = errors.Join(ipc.ErrServiceOutcomeUnknown, errors.New("同名服务已由其他操作注册"))

func snapshotRegistration(path string) (*windowsRegistration, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, err
	}
	r := &windowsRegistration{manager: m}
	s, err := m.OpenService(ipc.ServiceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return r, nil
	}
	if err != nil {
		r.close()
		return nil, err
	}
	r.service, r.existed = s, true
	if err := r.readOriginal(path); err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

func (r *windowsRegistration) readOriginal(path string) error {
	cfg, err := r.service.Config()
	if err != nil {
		return err
	}
	if !ipc.ServiceBinaryMatches(cfg.BinaryPathName, path) {
		return errors.New("已注册服务指向其他程序，无法确认原服务")
	}
	st, err := stableStatus(r.service)
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(r.service.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("无法备份已有服务权限")
	}
	r.prior, r.priorState, r.priorACL = cfg, st, dacl
	r.priorSD = sd.String()
	if r.priorSD == "" {
		return errors.New("无法备份已有服务权限")
	}
	return nil
}

type registrationImage struct {
	Exists, Running bool
	StartType       uint32
	Command, DACL   string
}

type journalRegistration interface {
	registration
	original() registrationImage
	rewind(registrationImage) error
}

func (r *windowsRegistration) original() registrationImage {
	return registrationImage{r.existed, r.priorState.State == svc.Running, r.prior.StartType, r.prior.BinaryPathName, r.priorSD}
}

func (r *windowsRegistration) rewind(old registrationImage) error {
	if !old.Exists {
		r.created = r.existed
		return nil
	}
	if !r.existed {
		return errors.New("无法确认原系统服务注册项")
	}
	sd, err := windows.SecurityDescriptorFromString(old.DACL)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("无法恢复已有服务权限")
	}
	r.changed = old.StartType != r.prior.StartType || old.Command != r.prior.BinaryPathName || old.DACL != r.priorSD
	r.prior.StartType, r.prior.BinaryPathName, r.priorACL = old.StartType, old.Command, dacl
	r.stopRequested = old.Running
	r.priorState.State = svc.Stopped
	if old.Running {
		r.priorState.State = svc.Running
	}
	return nil
}

func (r *windowsRegistration) close() {
	if r.service != nil {
		_ = r.service.Close()
	}
	_ = r.manager.Disconnect()
}

func (r *windowsRegistration) stopOriginal() error {
	if !r.existed {
		s, err := r.manager.OpenService(ipc.ServiceName)
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		if s != nil {
			_ = s.Close()
		}
		return errors.Join(errOriginalChanged, err)
	}
	cfg, err := r.service.Config()
	if err != nil {
		return errors.Join(errOriginalChanged, err)
	}
	sd, err := windows.GetSecurityInfo(r.service.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return errors.Join(errOriginalChanged, err)
	}
	if cfg.BinaryPathName != r.prior.BinaryPathName || cfg.StartType != r.prior.StartType || sd.String() != r.priorSD {
		return errOriginalChanged
	}
	st, err := stableStatus(r.service)
	if err != nil {
		return errors.Join(errOriginalChanged, err)
	}
	if st.State == svc.Stopped {
		return nil
	}
	r.stopRequested = true
	return stopRegistration(r.service)
}

func (r *windowsRegistration) activate(path, sid string, refresh bool) error {
	if !r.existed {
		cfg := mgr.Config{StartType: mgr.StartAutomatic, DisplayName: "Ferry Core Service"}
		s, err := r.manager.CreateService(ipc.ServiceName, path, cfg, "service")
		if err != nil {
			if errors.Is(err, windows.ERROR_SERVICE_EXISTS) || errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
				return errors.Join(errRegistrationClaimed, err)
			}
			return err
		}
		r.service, r.created = s, true
		// mgr.CreateService tries to delete its handle internally on a failed
		// description write. Keep that handle until our own rollback confirms deletion.
		description, _ := windows.UTF16PtrFromString("Ferry privileged sing-box TUN host service")
		d := windows.SERVICE_DESCRIPTION{Description: description}
		if err := windows.ChangeServiceConfig2(s.Handle, windows.SERVICE_CONFIG_DESCRIPTION, (*byte)(unsafe.Pointer(&d))); err != nil {
			return err
		}
		if err := configureServiceRecovery(s); err != nil {
			return err
		}
	} else if !refresh {
		r.changed = true
		if err := setServiceCommand(r.service, mgr.StartAutomatic, syscall.EscapeArg(path)+" service"); err != nil {
			return err
		}
	}
	if !refresh {
		if err := grantUserServiceStart(r.service.Handle, sid); err != nil {
			return err
		}
	}
	if refresh && r.priorState.State == svc.Stopped {
		return nil
	}
	if refresh && r.prior.StartType == mgr.StartDisabled {
		return startDisabled(r.service)
	}
	return startRegistration(r.service)
}

// Only the two fields changed by repair are written. Account credentials,
// dependencies, recovery actions and the other registration settings survive.
func setServiceCommand(s *mgr.Service, start uint32, path string) error {
	binary, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, start, windows.SERVICE_NO_CHANGE,
		binary, nil, nil, nil, nil, nil, nil)
}

func (r *windowsRegistration) stopCandidate() error {
	if r.service == nil {
		return nil
	}
	return stopRegistration(r.service)
}

func (r *windowsRegistration) restore(activated bool) error {
	if r.created {
		return r.remove()
	}
	if !r.existed {
		return nil
	}
	if activated && r.changed {
		if err := setServiceCommand(r.service, r.prior.StartType, r.prior.BinaryPathName); err != nil {
			return err
		}
		if err := windows.SetSecurityInfo(r.service.Handle, windows.SE_SERVICE, windows.DACL_SECURITY_INFORMATION, nil, nil, r.priorACL, nil); err != nil {
			return err
		}
	}
	if r.stopRequested && r.priorState.State == svc.Running {
		if r.prior.StartType == mgr.StartDisabled {
			return startDisabled(r.service)
		}
		return startRegistration(r.service)
	}
	return nil
}

// A running service may have been disabled by an administrator after launch.
func startDisabled(s *mgr.Service) error {
	change := func(start uint32) error {
		return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, start, windows.SERVICE_NO_CHANGE, nil, nil, nil, nil, nil, nil, nil)
	}
	if err := change(mgr.StartManual); err != nil {
		return err
	}
	return errors.Join(startRegistration(s), change(mgr.StartDisabled))
}

func (r *windowsRegistration) remove() error {
	if r.service == nil {
		return nil
	}
	if err := r.service.Delete(); err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return ipc.ErrServiceOutcomeUnknown
		}
		return err
	}
	if err := r.service.Close(); err != nil {
		return ipc.ErrServiceOutcomeUnknown
	}
	r.service = nil
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		s, err := r.manager.OpenService(ipc.ServiceName)
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		if s != nil {
			_ = s.Close()
		}
		if !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			return ipc.ErrServiceOutcomeUnknown
		}
		time.Sleep(100 * time.Millisecond)
	}
	return ipc.ErrServiceOutcomeUnknown
}

type serviceControl interface {
	Query() (svc.Status, error)
	Control(svc.Cmd) (svc.Status, error)
}

func stableStatus(s serviceControl) (svc.Status, error) {
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil {
			return st, err
		}
		if st.State == svc.Stopped || st.State == svc.Running && st.ProcessId != 0 {
			return st, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return svc.Status{}, errors.New("无法确认服务已完成状态切换")
}

func stopRegistration(s serviceControl) error {
	st, err := stableStatus(s)
	if err != nil || st.State == svc.Stopped {
		return err
	}
	// Only a running service has a reliable PID. Pin it before Stop because
	// SCM can report Stopped before the process releases its image.
	proc, openErr := windows.OpenProcess(windows.SYNCHRONIZE, false, st.ProcessId)
	if openErr == nil {
		defer windows.CloseHandle(proc)
	}
	if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	if err := waitForState(s, svc.Stopped); err != nil || openErr != nil {
		return err
	}
	state, err := windows.WaitForSingleObject(proc, 5000)
	if err != nil {
		return err
	}
	if state != windows.WAIT_OBJECT_0 {
		return errors.New("等待原系统服务进程退出超时")
	}
	return nil
}

func startRegistration(s *mgr.Service) error {
	st, err := stableStatus(s)
	if err != nil || st.State == svc.Running {
		return err
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return err
	}
	return waitForState(s, svc.Running)
}

func waitForState(s serviceControl, want svc.State) error {
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == want && (want != svc.Running || st.ProcessId != 0) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("等待系统服务状态切换超时")
}
