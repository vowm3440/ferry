//go:build windows

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"ferry/internal/telemetry"
	"net/url"
	"time"
)

func (r *Router) Close() error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var stopErr error
	if r.startUnsettled {
		stopErr = r.cancelClaim(ctx)
	} else if r.hasServiceOwner() {
		stopErr = r.stopService(ctx, false)
	}
	r.dropServiceClient()
	return errors.Join(stopErr, r.process.Close())
}

func (r *Router) Exited() bool {
	if r.maintaining.Load() {
		return false
	}
	svc := r.serviceClient(false)
	if r.consumeServiceReplaced() {
		return true
	}
	if svc != nil || r.hasServiceOwner() {
		return false
	}
	return r.process.Exited()
}

func (r *Router) consumeServiceReplaced() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	replaced := r.svcReplaced
	r.svcReplaced = false
	return replaced
}

func (r *Router) Start(ctx context.Context, config json.RawMessage) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	return r.start(ctx, config, nil)
}

// StartInMode is used by a service transaction after SCM has settled. An
// unreachable requested mode must never silently start a different core.
func (r *Router) StartInMode(ctx context.Context, config json.RawMessage, service bool) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	return r.start(ctx, config, &service)
}

func (r *Router) start(ctx context.Context, config json.RawMessage, service *bool) error {
	if r.maintaining.Load() || r.startUnsettled {
		return errUnconfirmedService
	}
	if service != nil {
		r.startedID, r.startClaim, r.claimPID = "", "", 0
	}
	var svc *Client
	if service == nil || *service {
		svc = r.serviceClient(service == nil)
	}
	if svc != nil {
		return r.startService(ctx, svc, config, service != nil)
	}
	if r.hasServiceOwner() || service != nil && *service {
		return errUnconfirmedService
	}
	if err := r.process.Start(ctx, config); err != nil {
		return err
	}
	r.mu.Lock()
	r.userActive = true
	r.svcReplaced = false
	r.mu.Unlock()
	return nil
}

func (r *Router) startService(ctx context.Context, svc *Client, config json.RawMessage, exclusive bool) error {
	path := "/v1/start-instance"
	if exclusive {
		var claim instanceIdentity
		if err := svc.call(ctx, "POST", "/v1/reserve-start", struct{}{}, &claim); err != nil {
			return err
		}
		if claim.ID == "" {
			return errUnconfirmedService
		}
		r.startClaim, r.claimPID = claim.ID, svc.servicePID
		path = "/v1/start-if-idle/" + url.PathEscape(claim.ID)
	}
	var reply instanceIdentity
	if err := svc.call(ctx, "POST", path, config, &reply); err != nil {
		r.startUnsettled = exclusive
		r.invalidateServiceCheck()
		return err
	}
	if reply.ID == "" {
		r.startClaim, r.claimPID = "", 0
		return errUnconfirmedService
	}
	r.mu.Lock()
	r.svcActive, r.svcOwned, r.svcReplaced = true, true, false
	r.ownerPID, r.ownerID, r.startedID = svc.servicePID, reply.ID, reply.ID
	r.mu.Unlock()
	return r.process.Close()
}

// The replacement GUI was launched and the service transaction committed.
// Keep the validated service instance available for adoption by that GUI.
func (r *Router) HandOffService() {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	r.SetMaintenance(true)
	r.forgetServiceOwner()
}

func (r *Router) forgetServiceOwner() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.svcOwned, r.svcActive, r.svcReplaced = false, false, false
	r.ownerID, r.ownerPID = "", 0
	r.startedID, r.startUnsettled = "", false
	r.startClaim, r.claimPID = "", 0
}

func (r *Router) Stop(ctx context.Context) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if r.startUnsettled {
		return r.cancelClaim(ctx)
	}
	return r.stopService(ctx, true)
}

// Roll back only a start attempted by this GUI. A failed launch must not
// adopt and stop a replacement discovered during compensation.
func (r *Router) StopStarted(ctx context.Context) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if r.maintaining.Load() {
		return errUnconfirmedService
	}
	if r.startClaim != "" {
		return r.cancelClaim(ctx)
	}
	if r.startedID == "" {
		return r.stopUser(ctx)
	}
	return r.stopService(ctx, false)
}

func (r *Router) cancelClaim(ctx context.Context) error {
	if r.maintaining.Load() {
		return errUnconfirmedService
	}
	svc := r.freshService()
	if svc == nil || svc.servicePID != r.claimPID {
		return errUnconfirmedService
	}
	var ack instanceIdentity
	if err := svc.call(ctx, "POST", "/v1/cancel-start", instanceIdentity{r.startClaim}, &ack); err != nil {
		return err
	}
	if ack.ID != r.startClaim {
		return errUnconfirmedService
	}
	r.forgetServiceOwner()
	return nil
}

func (r *Router) freshService() *Client {
	r.mu.Lock()
	r.lastSvcCheck = time.Time{}
	r.badPID = 0
	r.mu.Unlock()
	return r.serviceClient(false)
}

func (r *Router) stopService(ctx context.Context, adopt bool) error {
	// Recheck SCM on every destructive request, including Close and retries.
	if r.maintaining.Load() || r.startUnsettled {
		return errUnconfirmedService
	}
	svc := r.freshService()
	if !r.hasServiceOwner() && svc != nil && adopt {
		st, err := svc.Status(ctx)
		if err != nil {
			return err
		}
		if err := r.observeService(svc.servicePID, st); err != nil {
			return err
		}
		if st.Status == "stopped" {
			return nil
		}
		if st.Status != "running" {
			return errUnconfirmedService
		}
	}
	if !r.hasServiceOwner() {
		r.mu.Lock()
		uncertain := adopt && !r.userActive && svc == nil && r.probeUncertain
		r.mu.Unlock()
		if uncertain {
			return errUnconfirmedService
		}
		return r.stopUser(ctx)
	}
	if svc == nil || svc.servicePID != r.ownerPID || r.ownerID == "" {
		return errUnconfirmedService
	}
	var stopped instanceIdentity
	if err := svc.call(ctx, "POST", "/v1/stop", instanceIdentity{r.ownerID}, &stopped); err != nil {
		return err
	}
	if stopped.ID != r.ownerID {
		return errUnconfirmedService
	}
	r.forgetServiceOwner()
	return nil
}

func (r *Router) stopUser(ctx context.Context) error {
	if err := r.process.Stop(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	r.userActive = false
	r.mu.Unlock()
	return nil
}

var errUnconfirmedService = errors.New("无法确认原服务内核实例，请重试或重新连接")

func (r *Router) hasServiceOwner() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.svcActive || r.svcOwned
}

// Called after the elevated transaction confirmed rollback. A timed-out GUI
// may still remember the retired candidate. Require an absent/stopped SCM
// registration, or a verified idle host, before relinquishing its ownership.
func (r *Router) ConfirmServiceRetired(ctx context.Context) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if !r.hasServiceOwner() && !r.startUnsettled {
		return nil
	}
	find := r.findService
	if find == nil {
		find = r.loadMatchedService
	}
	info, _, _, matched := find()
	if info.unconfirmed || (!info.Installed && !info.knownAbsent) || (info.Running && !matched) {
		return errUnconfirmedService
	}
	if info.Running {
		r.clearCachedService()
		svc := r.serviceClient(false)
		if svc == nil {
			return errUnconfirmedService
		}
		st, err := svc.Status(ctx)
		if err != nil || st.Status != "stopped" || !st.ServiceMode {
			return errUnconfirmedService
		}
	}
	r.forgetServiceOwner()
	return nil
}

func (r *Router) observeService(pid uint32, st State) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.svcOwned && (pid != r.ownerPID || st.Status == "running" && st.CoreInstanceID != r.ownerID) {
		return errUnconfirmedService
	}
	if st.Status != "running" {
		return nil
	}
	if !st.ServiceMode || pid == 0 || st.CoreInstanceID == "" {
		return errUnconfirmedService
	}
	r.svcActive, r.svcOwned = true, true
	r.ownerPID, r.ownerID = pid, st.CoreInstanceID
	return nil
}

func (r *Router) SetMode(ctx context.Context, mode string) error {
	if svc := r.serviceClient(false); svc != nil {
		return svc.SetMode(ctx, mode)
	}
	return r.process.SetMode(ctx, mode)
}

func (r *Router) SelectNode(ctx context.Context, group, node string) error {
	if svc := r.serviceClient(false); svc != nil {
		return svc.SelectNode(ctx, group, node)
	}
	return r.process.SelectNode(ctx, group, node)
}

func (r *Router) LatencyTest(ctx context.Context, ids []string) (map[string]int, error) {
	if svc := r.serviceClient(false); svc != nil {
		return svc.LatencyTest(ctx, ids)
	}
	return r.process.LatencyTest(ctx, ids)
}

func (r *Router) Logs(ctx context.Context, after int64, limit int) ([]telemetry.LogEntry, error) {
	page, err := r.LogPage(ctx, telemetry.LogPageRequest{After: after, Limit: limit})
	return page.Entries, err
}
