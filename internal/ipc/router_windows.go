//go:build windows

package ipc

import (
	"context"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Router directs GUI IPC calls to the running FerryCore Windows service when
// available, and transparently falls back to the unprivileged child process.
type Router struct {
	lifecycle       sync.Mutex
	probeMu         sync.Mutex
	probeGeneration uint64
	mu              sync.Mutex
	process         *Process
	service         *Client
	svcPID          uint32
	svcTok          string
	svcActive       bool
	svcOwned        bool
	ownerPID        uint32
	ownerID         string
	startedID       string
	startUnsettled  bool
	startClaim      string
	claimPID        uint32
	userActive      bool
	probeUncertain  bool
	foreignService  bool
	svcReplaced     bool
	usingSvc        bool
	logs            logSequence
	badPID          uint32
	badUntil        time.Time
	wakeUntil       time.Time
	lastSvcCheck    time.Time
	svcCacheTTL     time.Duration
	maintaining     atomic.Bool
	findService     func() serviceProbe
	dialService     func(pid uint32, paths InstallPaths, auth ClientAuth) (*Client, error)
	wakeService     func(name string) error
}

func NewRouter(coreExecutable string, configDir ...string) *Router {
	return &Router{process: NewProcess(coreExecutable, configDir...), svcCacheTTL: 5 * time.Second}
}

// SetMaintenance pauses service probing and auto-wake while installing, repairing,
// or uninstalling FerryCore so background 1Hz polls never race with SCM changes.
func (r *Router) SetMaintenance(on bool) {
	r.maintaining.Store(on)
	if on {
		r.clearCachedService()
	}
}

func (r *Router) clearCachedService() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.probeGeneration++
	r.badPID = 0
	r.wakeUntil = time.Time{}
	r.dropServiceLocked()
}

func (r *Router) invalidateServiceCheck() {
	r.mu.Lock()
	r.lastSvcCheck = time.Time{}
	r.mu.Unlock()
}

func (r *Router) cacheTTL() time.Duration {
	if r.findService != nil && r.svcCacheTTL == 5*time.Second {
		return 0
	}
	return r.svcCacheTTL
}

func (r *Router) serviceClient(allowWake bool) *Client {
	client, _ := r.serviceRoute(allowWake)
	return client
}

// Read the outcome of this probe before a background poll can replace it.
func (r *Router) serviceRoute(allowWake bool) (*Client, error) {
	r.probeMu.Lock()
	defer r.probeMu.Unlock()
	client := r.lookupService(allowWake)
	if r.maintaining.Load() || client == nil && r.isProbeUncertain() {
		return nil, errUnconfirmedService
	}
	return client, nil
}

func (r *Router) lookupService(allowWake bool) *Client {
	r.mu.Lock()
	if r.maintaining.Load() || r.userActive {
		r.mu.Unlock()
		return nil
	}
	if r.service != nil && time.Since(r.lastSvcCheck) < r.cacheTTL() {
		cached := r.service
		r.mu.Unlock()
		return cached
	}
	generation := r.probeGeneration
	r.mu.Unlock()
	p := r.find()
	if p.kind == probeStopped && allowWake && p.info.StartType != "disabled" {
		p = r.tryWakeService(generation)
	}
	r.mu.Lock()
	if r.discardProbeLocked(generation) {
		r.mu.Unlock()
		return nil
	}
	r.foreignService = p.kind == probeForeignGUI
	r.probeUncertain = p.kind == probeUncertain
	if p.kind != probeMatched {
		if r.svcActive && r.usingSvc && (p.kind == probeAbsent || p.kind == probeStopped) {
			r.svcReplaced = true
		}
		r.dropServiceLocked()
		r.mu.Unlock()
		return nil
	}
	if r.service != nil && r.svcPID == p.info.PID && r.svcTok == p.auth.Token {
		r.lastSvcCheck = time.Now()
		cached := r.service
		r.mu.Unlock()
		return cached
	}
	if p.info.PID == r.badPID && time.Now().Before(r.badUntil) {
		r.probeUncertain = true
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()
	return r.connectAndProbeService(p, generation)
}

func (r *Router) discardProbeLocked(generation uint64) bool {
	if r.userActive {
		return true
	}
	if r.maintaining.Load() || r.probeGeneration != generation {
		r.probeUncertain, r.foreignService = true, false
		return true
	}
	return false
}

func (r *Router) tryWakeService(generation uint64) serviceProbe {
	r.mu.Lock()
	now := time.Now()
	if r.discardProbeLocked(generation) || now.Before(r.wakeUntil) {
		r.mu.Unlock()
		return serviceProbe{}
	}
	r.wakeUntil = now.Add(5 * time.Second)
	r.mu.Unlock()
	wake := r.wakeService
	if wake == nil {
		wake = StartWindowsService
	}
	if wake(ServiceName) != nil {
		return serviceProbe{}
	}
	// The installer may have replaced both the process and its credentials.
	refreshed := r.find()
	if refreshed.kind != probeMatched {
		return serviceProbe{}
	}
	return refreshed
}

func (r *Router) connectAndProbeService(p serviceProbe, generation uint64) *Client {
	dial := r.dialService
	if dial == nil {
		dial = dialAndVerifyService
	}
	pid := p.info.PID
	client, err := dial(pid, p.paths, p.auth)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discardProbeLocked(generation) {
		if client != nil {
			client.Close()
		}
		return nil
	}
	if err != nil {
		r.probeUncertain = true
		r.badPID = pid
		r.badUntil = time.Now().Add(3 * time.Second)
		r.dropServiceLocked()
		return nil
	}
	client.servicePID = pid
	if r.service != nil {
		r.service.Close()
	}
	if r.svcActive && r.ownerPID != 0 && r.ownerPID != pid && r.svcPID != pid {
		r.svcReplaced = true
	}
	r.usingSvc = true
	r.service, r.svcPID, r.svcTok = client, pid, p.auth.Token
	r.lastSvcCheck = time.Now()
	r.badPID = 0
	return client
}

func newVerifiedServiceClient(pid uint32, paths InstallPaths, auth ClientAuth) (*Client, error) {
	verifier, err := NewClientHashPeerVerifier(paths.ServiceCorePath, auth.CoreExeSHA256)
	if err != nil {
		return nil, err
	}
	return NewClientWithDialer(auth.Token, func(ctx context.Context) (net.Conn, error) {
		return DialServicePipe(ctx, ServicePipeName, pid, verifier)
	}), nil
}

func dialAndVerifyService(pid uint32, paths InstallPaths, auth ClientAuth) (*Client, error) {
	client, err := newVerifiedServiceClient(pid, paths, auth)
	if err != nil {
		return nil, err
	}
	probeCtx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	if _, err := client.Status(probeCtx); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

// InspectService checks whether FerryCore is installed, running, and healthy for guiExe.
func InspectService(guiExe string) (installed, running, needsRepair bool, startType string, err error) {
	info, err := QueryServiceStatus(ServiceName)
	if err != nil {
		return false, false, false, "disabled", err
	}
	if !info.Installed {
		return false, false, false, "disabled", nil
	}
	p := probeRegistration(info, nil, ServicePaths, func() (string, string, bool) {
		path, digest, ok := currentGUIFingerprint()
		if ok && compareGUIPath(path, guiExe) == guiSame {
			return path, digest, true
		}
		digest, path, release, err := HashFileLocked(guiExe)
		if err != nil {
			return "", "", false
		}
		_ = release()
		return path, digest, true
	})
	needsRepair, err = p.inspect(dialAndVerifyService)
	return true, info.Running, needsRepair, info.StartType, err
}

func (r *Router) dropServiceClient() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropServiceLocked()
}

func (r *Router) dropServiceLocked() {
	r.usingSvc = false
	if r.service != nil {
		r.service.Close()
		r.service = nil
		r.svcPID = 0
		r.svcTok = ""
	}
	r.lastSvcCheck = time.Time{}
}

func (r *Router) StopUserProcess() error { return r.process.Close() }

func (r *Router) Status(ctx context.Context) (State, error) {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if r.maintaining.Load() || r.startUnsettled {
		return State{}, errUnconfirmedService
	}
	svc, err := r.serviceRoute(false)
	if err != nil {
		return State{}, err
	}
	if svc != nil {
		return r.serviceState(ctx, svc)
	}
	if r.hasServiceOwner() {
		return State{}, errUnconfirmedService
	}
	return r.process.Status(ctx)
}

// Handoff must re-read SCM even if a previous poll cached an authenticated pipe.
func (r *Router) HandoffStatus(ctx context.Context) (State, error) {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	svc := r.freshService()
	if svc == nil || r.startUnsettled {
		return State{}, errUnconfirmedService
	}
	return r.serviceState(ctx, svc)
}

func (r *Router) serviceState(ctx context.Context, svc *Client) (State, error) {
	st, err := svc.Status(ctx)
	if err != nil {
		r.invalidateServiceCheck()
		return st, err
	}
	if err := r.observeService(svc.servicePID, st); err != nil {
		return State{}, err
	}
	return st, nil
}

func (r *Router) Snapshot(ctx context.Context) (Traffic, error) {
	if svc := r.serviceClient(false); svc != nil {
		v, err := svc.Snapshot(ctx)
		if err != nil {
			r.invalidateServiceCheck()
		}
		return v, err
	}
	return r.process.Snapshot(ctx)
}

func (r *Router) Connections(ctx context.Context) ([]telemetry.Connection, error) {
	if svc := r.serviceClient(false); svc != nil {
		v, err := svc.Connections(ctx)
		if err != nil {
			r.invalidateServiceCheck()
		}
		return v, err
	}
	return r.process.Connections(ctx)
}

func (r *Router) ConnectionsJSON(ctx context.Context) ([]byte, error) {
	if svc := r.serviceClient(false); svc != nil {
		v, err := svc.ConnectionsJSON(ctx)
		if err != nil {
			r.invalidateServiceCheck()
		}
		return v, err
	}
	return r.process.ConnectionsJSON(ctx)
}

func (r *Router) CloseConnection(ctx context.Context, id string) error {
	if svc := r.serviceClient(false); svc != nil {
		err := svc.CloseConnection(ctx, id)
		if err != nil {
			r.invalidateServiceCheck()
		}
		return err
	}
	return r.process.CloseConnection(ctx, id)
}

func (r *Router) SetLogLevel(ctx context.Context, level string) error {
	if svc := r.serviceClient(false); svc != nil {
		return svc.SetLogLevel(ctx, level)
	}
	return r.process.SetLogLevel(ctx, level)
}

func (r *Router) InspectExit(ctx context.Context, nodeID string) (telemetry.ExitInfo, error) {
	if svc := r.serviceClient(false); svc != nil {
		return svc.InspectExit(ctx, nodeID)
	}
	return r.process.InspectExit(ctx, nodeID)
}

func (r *Router) TestRule(ctx context.Context, input telemetry.RuleTestRequest) (telemetry.RuleTestResult, error) {
	if svc := r.serviceClient(false); svc != nil {
		return svc.TestRule(ctx, input)
	}
	return r.process.TestRule(ctx, input)
}

func (r *Router) AdFilterSnapshot(ctx context.Context) (telemetry.AdFilterSnapshot, error) {
	if svc := r.serviceClient(false); svc != nil {
		return svc.AdFilterSnapshot(ctx)
	}
	return r.process.AdFilterSnapshot(ctx)
}

func (r *Router) PreviewAdList(ctx context.Context, content string) (telemetry.AdListImportPreview, error) {
	if svc := r.serviceClient(false); svc != nil {
		return svc.PreviewAdList(ctx, content)
	}
	return r.process.PreviewAdList(ctx, content)
}

func (r *Router) RuleSetList(ctx context.Context) ([]telemetry.RuleSetInfo, error) {
	if svc := r.serviceClient(false); svc != nil {
		return svc.RuleSetList(ctx)
	}
	return r.process.RuleSetList(ctx)
}

func (r *Router) RuleSetUpdate(ctx context.Context, id string) error {
	if svc := r.serviceClient(false); svc != nil {
		return svc.RuleSetUpdate(ctx, id)
	}
	return r.process.RuleSetUpdate(ctx, id)
}

func (r *Router) RuleSetSync(ctx context.Context, sets []spec.RuleSet) error {
	if svc := r.serviceClient(false); svc != nil {
		return svc.RuleSetSync(ctx, sets)
	}
	return r.process.RuleSetSync(ctx, sets)
}

func (r *Router) RuleSetDelete(ctx context.Context, id string) error {
	if svc := r.serviceClient(false); svc != nil {
		return svc.RuleSetDelete(ctx, id)
	}
	return r.process.RuleSetDelete(ctx, id)
}

func (r *Router) RuleSetSetMirror(ctx context.Context, prefix string) error {
	if svc := r.serviceClient(false); svc != nil {
		return svc.RuleSetSetMirror(ctx, prefix)
	}
	return r.process.RuleSetSetMirror(ctx, prefix)
}
