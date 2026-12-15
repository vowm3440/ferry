//go:build windows

package ipc

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/telemetry"
)

type localBackend struct{ *fakeSvcBackend }

func (b localBackend) Status() State {
	st := b.fakeSvcBackend.Status()
	st.ServiceMode = false
	return st
}

// Reuse the real HTTP process routes without starting a child or touching SCM.
func withLocalHost(t *testing.T, r *Router) *fakeSvcBackend {
	t.Helper()
	b := newFakeSvcBackend()
	r.process.client = logTestClient(t, newRoutes(localBackend{b}, false))
	r.process.cmd = &exec.Cmd{}
	r.process.done = make(chan struct{})
	return b
}

func TestRouterRejectsFallbackOnUnconfirmedService(t *testing.T) {
	for _, pid := range []uint32{0, 37} {
		r := ownershipRouter(t, newFakeSvcBackend(), &pid)
		b := withLocalHost(t, r)
		dials := 0
		r.dialService = func(uint32, InstallPaths, ClientAuth) (*Client, error) {
			dials++
			return nil, errors.New("pipe unavailable")
		}
		if _, err := r.Status(t.Context()); !errors.Is(err, errUnconfirmedService) {
			t.Fatalf("status error=%v", err)
		}
		for range 2 {
			if err := r.Start(t.Context(), json.RawMessage("{}")); !errors.Is(err, errUnconfirmedService) || b.starts.Load() != 0 || !r.probeUncertain {
				t.Fatalf("pid=%d start=%v user starts=%d uncertain=%t", pid, err, b.starts.Load(), r.probeUncertain)
			}
		}
		if pid != 0 && dials != 1 {
			t.Fatalf("cooldown ignored, dials=%d", dials)
		}
	}
}

func TestMaintenanceDiscardsInflightServiceDial(t *testing.T) {
	pid := uint32(37)
	r := ownershipRouter(t, newFakeSvcBackend(), &pid)
	client, err := r.dialService(pid, InstallPaths{}, ClientAuth{})
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	r.dialService = func(uint32, InstallPaths, ClientAuth) (*Client, error) { close(entered); <-resume; return client, nil }
	done := make(chan *Client, 1)
	go func() { done <- r.serviceClient(false) }()
	<-entered
	r.SetMaintenance(true)
	close(resume)
	if got := <-done; got != nil || r.service != nil || r.svcPID != 0 {
		t.Fatal("published a service connection during maintenance")
	}
}

func TestRouterCannotStartTunInUserMode(t *testing.T) {
	pid := uint32(37)
	r := ownershipRouter(t, newFakeSvcBackend(), &pid)
	b := withLocalHost(t, r)
	cfg := json.RawMessage(`{"inbound":{"tun":{"enabled":true}}}`)
	if err := r.StartInMode(t.Context(), cfg, false); err == nil || b.starts.Load() != 0 {
		t.Fatalf("started TUN locally: %v", err)
	}
}

func probeFixture(t *testing.T) (ServiceInfo, InstallPaths, ClientAuth) {
	t.Helper()
	dir := t.TempDir()
	paths := InstallPaths{ServiceCorePath: filepath.Join(dir, "ferry-core.exe"), ClientAuthPath: filepath.Join(dir, "auth.json")}
	info := ServiceInfo{Installed: true, Running: true, StartType: "auto", PID: 71, BinaryPath: paths.ServiceCorePath}
	auth := ClientAuth{GUIExePath: filepath.Join(dir, "Ferry.exe"), GUIExeSHA256: strings.Repeat("a", 64), Token: strings.Repeat("b", 64), CoreExeSHA256: strings.Repeat("c", 64)}
	saveProbeAuth(t, paths, auth)
	return info, paths, auth
}

func saveProbeAuth(t *testing.T, paths InstallPaths, auth ClientAuth) {
	t.Helper()
	data, err := json.Marshal(auth)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(paths.ClientAuthPath, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRouterForeignBindingUsesOnlyLocalHost(t *testing.T) {
	for _, scenario := range []string{"different path and hash", "hash only", "path only", "deleted parent", "stopped"} {
		t.Run(scenario, func(t *testing.T) {
			info, paths, auth := probeFixture(t)
			gui, hash := auth.GUIExePath, auth.GUIExeSHA256
			if scenario != "path only" {
				auth.GUIExeSHA256 = strings.Repeat("f", 64)
			}
			if scenario != "hash only" {
				auth.GUIExePath = filepath.Join(t.TempDir(), "Ferry.exe")
			}
			if scenario == "deleted parent" {
				auth.GUIExePath = filepath.Join(t.TempDir(), "gone", "Ferry.exe")
			}
			if scenario == "stopped" {
				info.Running = false
				info.PID = 0
			}
			saveProbeAuth(t, paths, auth)
			r := NewRouter("")
			r.findService = func() serviceProbe {
				return probeRegistration(info, nil, func() (InstallPaths, error) { return paths, nil }, func() (string, string, bool) { return gui, hash, true })
			}
			r.dialService = func(uint32, InstallPaths, ClientAuth) (*Client, error) {
				t.Fatal("dialed unrelated service")
				return nil, nil
			}
			r.wakeService = func(string) error { t.Fatal("woke unrelated service"); return nil }
			b := withLocalHost(t, r)
			ctx := t.Context()
			b.status = "error"
			if st, err := r.Status(ctx); err != nil || st.Status != "error" || st.ServiceMode || r.probeUncertain || !r.foreignService {
				t.Fatalf("local status=%+v err=%v", st, err)
			}
			if err := r.StopLocalError(ctx); err != nil {
				t.Fatal(err)
			}
			if err := r.Start(ctx, json.RawMessage("{}")); err != nil {
				t.Fatal(err)
			}
			if err := r.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			page, err := r.LogPage(ctx, telemetry.LogPageRequest{Limit: 10})
			if err != nil || len(page.Entries) != 1 || page.Entries[0].Message != "started-1" || b.stops.Load() != 2 || r.hasServiceOwner() {
				t.Fatalf("page=%+v stops=%d err=%v", page, b.stops.Load(), err)
			}
			if st, err := r.Status(ctx); err != nil || st.Status != "stopped" {
				t.Fatalf("%+v %v", st, err)
			}
		})
	}
}

func TestProbeRejectsInconclusiveEvidence(t *testing.T) {
	for _, scenario := range []string{"SCM error", "unknown absence", "transition", "path error", "missing auth", "malformed auth", "invalid auth", "missing fingerprint", "unresolved parent", "zero pid"} {
		t.Run(scenario, func(t *testing.T) {
			info, paths, auth := probeFixture(t)
			gui, hash := auth.GUIExePath, auth.GUIExeSHA256
			var queryErr, pathErr error
			switch scenario {
			case "SCM error":
				queryErr = os.ErrPermission
			case "unknown absence":
				info = ServiceInfo{}
			case "transition":
				info.Running = false
				info.unconfirmed = true
			case "path error":
				pathErr = os.ErrPermission
			case "missing auth":
				paths.ClientAuthPath += ".missing"
				info.Running = false
			case "malformed auth":
				if err := os.WriteFile(paths.ClientAuthPath, []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			case "invalid auth":
				auth.Token = "invalid"
				auth.GUIExeSHA256 = strings.Repeat("d", 64)
				saveProbeAuth(t, paths, auth)
			case "unresolved parent":
				auth.GUIExePath = filepath.Join(t.TempDir(), "deleted", "Ferry.exe")
				saveProbeAuth(t, paths, auth)
			case "zero pid":
				info.PID = 0
			}
			r := NewRouter("")
			b := withLocalHost(t, r)
			r.findService = func() serviceProbe {
				return probeRegistration(info, queryErr, func() (InstallPaths, error) { return paths, pathErr }, func() (string, string, bool) { return gui, hash, scenario != "missing fingerprint" })
			}
			r.wakeService = func(string) error { t.Fatal("unexpected wake"); return nil }
			r.dialService = func(uint32, InstallPaths, ClientAuth) (*Client, error) { t.Fatal("unexpected dial"); return nil, nil }
			if _, err := r.Status(t.Context()); !errors.Is(err, errUnconfirmedService) || !r.probeUncertain || r.foreignService {
				t.Fatalf("unconfirmed status err=%v", err)
			}
			if err := r.Start(t.Context(), json.RawMessage("{}")); !errors.Is(err, errUnconfirmedService) || b.starts.Load() != 0 {
				t.Fatalf("unconfirmed start err=%v", err)
			}
			if _, err := r.LogPage(t.Context(), telemetry.LogPageRequest{Limit: 5}); err == nil {
				t.Fatal("reported local log page")
			}
		})
	}
}

func TestProbeRetriesFingerprintAndMatchesDirectoryAlias(t *testing.T) {
	info, paths, auth := probeFixture(t)
	var cache guiFingerprintCache
	executable := func() (string, error) { return auth.GUIExePath, nil }
	load := func() (string, string, bool) { return cache.load(executable) }
	probe := func() serviceProbe {
		return probeRegistration(info, nil, func() (InstallPaths, error) { return paths, nil }, load)
	}
	if probe().kind != probeUncertain {
		t.Fatal("missing GUI was accepted")
	}
	if err := os.WriteFile(auth.GUIExePath, []byte("Ferry test"), 0600); err != nil {
		t.Fatal(err)
	}
	_, digest, ok := load()
	if !ok {
		t.Fatal("first failure poisoned fingerprint cache")
	}
	auth.GUIExeSHA256 = digest
	saveProbeAuth(t, paths, auth)
	if probe().kind != probeMatched {
		t.Fatal("retry did not match")
	}
	link := filepath.Join(t.TempDir(), "alias")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Dir(auth.GUIExePath)).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v %s", err, out)
	}
	auth.GUIExePath = filepath.Join(link, "Ferry.exe")
	saveProbeAuth(t, paths, auth)
	if probe().kind != probeMatched {
		t.Fatal("rejected alias of current GUI directory")
	}
	info.Running = false
	if probe().kind != probeStopped {
		t.Fatal("matching stopped service not recognized")
	}
	info.BinaryPath = filepath.Join(t.TempDir(), "other.exe")
	if probe().kind != probeForeignBinary {
		t.Fatal("foreign executable accepted")
	}
	info = ServiceInfo{knownAbsent: true}
	if probe().kind != probeAbsent {
		t.Fatal("explicit absence was lost")
	}
}

func TestWakeUsesNewRegistrationAndCredentials(t *testing.T) {
	for _, updated := range []serviceProbeKind{probeMatched, probeForeignGUI, probeUncertain, probeStopped} {
		pid := uint32(41)
		r := ownershipRouter(t, newFakeSvcBackend(), &pid)
		var woke bool
		r.wakeService = func(string) error { woke = true; return nil }
		r.findService = func() serviceProbe {
			if !woke {
				return serviceProbe{kind: probeStopped, info: ServiceInfo{Installed: true, StartType: "auto"}}
			}
			return serviceProbe{kind: updated, info: ServiceInfo{Installed: true, Running: updated != probeStopped, PID: pid}, paths: InstallPaths{ServiceCorePath: "current"}, auth: ClientAuth{Token: "renewed"}}
		}
		dial := r.dialService
		r.dialService = func(p uint32, paths InstallPaths, a ClientAuth) (*Client, error) {
			if p != pid || paths.ServiceCorePath != "current" || a.Token != "renewed" || updated != probeMatched {
				t.Fatal("stale wake credentials")
			}
			return dial(p, paths, a)
		}
		err := r.Start(t.Context(), json.RawMessage("{}"))
		if !woke || (err == nil) != (updated == probeMatched) || r.probeUncertain != (updated != probeMatched) {
			t.Fatalf("kind=%v wake=%v err=%v uncertain=%t", updated, woke, err, r.probeUncertain)
		}
	}
}

func TestRetireCandidateRequiresConfirmedDifferentProcess(t *testing.T) {
	for _, tc := range []struct {
		kind serviceProbeKind
		pid  uint32
		ok   bool
	}{
		{probeForeignGUI, 31, true}, {probeForeignGUI, 0, false}, {probeForeignGUI, 11, false}, {probeForeignGUI, 21, false}, {probeUncertain, 31, false}, {probeForeignBinary, 31, false}, {probeMatched, 11, false},
	} {
		r := NewRouter("")
		r.svcOwned, r.svcActive, r.ownerPID, r.claimPID, r.startUnsettled = true, true, 11, 21, true
		r.findService = func() serviceProbe {
			return serviceProbe{kind: tc.kind, info: ServiceInfo{Installed: true, Running: true, PID: tc.pid}}
		}
		r.dialService = func(uint32, InstallPaths, ClientAuth) (*Client, error) { t.Fatal("unexpected dial"); return nil, nil }
		if err := r.StopLocalError(t.Context()); !errors.Is(err, errUnconfirmedService) {
			t.Fatal("local cleanup touched owner")
		}
		if err := r.ConfirmServiceRetired(t.Context()); (err == nil) != tc.ok || r.hasServiceOwner() == tc.ok || r.startUnsettled == tc.ok {
			t.Fatalf("%+v err=%v owned=%t", tc, err, r.hasServiceOwner())
		}
	}
}

func TestRestoreLocalAfterUnconfirmedCandidateStop(t *testing.T) {
	pid := uint32(73)
	r := ownershipRouter(t, newFakeSvcBackend(), &pid)
	ctx := t.Context()
	if err := r.StartInMode(ctx, json.RawMessage("{}"), true); err != nil {
		t.Fatal(err)
	}
	pid = 0
	if err := r.StopStarted(ctx); !errors.Is(err, errUnconfirmedService) || !r.probeUncertain {
		t.Fatalf("unconfirmed stop: %v", err)
	}
	r.SetMaintenance(true)
	r.findService = func() serviceProbe {
		return serviceProbe{kind: probeForeignGUI, info: ServiceInfo{Installed: true, Running: true, PID: 17}}
	}
	r.SetMaintenance(false)
	if err := r.ConfirmServiceRetired(ctx); err != nil {
		t.Fatal(err)
	}
	b := withLocalHost(t, r)
	if err := r.StartInMode(ctx, json.RawMessage("{}"), false); err != nil || b.starts.Load() != 1 || !r.foreignService || r.probeUncertain {
		t.Fatalf("local restore: %v foreign=%v uncertain=%v", err, r.foreignService, r.probeUncertain)
	}
}

func TestExplicitUserRestoreRechecksAfterCandidateDialFailure(t *testing.T) {
	for _, kind := range []serviceProbeKind{probeForeignGUI, probeAbsent, probeUncertain} {
		pid := uint32(18)
		r := ownershipRouter(t, newFakeSvcBackend(), &pid)
		b := withLocalHost(t, r)
		ctx := t.Context()
		r.dialService = func(uint32, InstallPaths, ClientAuth) (*Client, error) { return nil, errors.New("candidate offline") }
		if err := r.StartInMode(ctx, json.RawMessage("{}"), true); err == nil || !r.probeUncertain {
			t.Fatal("unverified candidate accepted")
		}
		if err := r.StopStarted(ctx); err != nil {
			t.Fatal(err)
		}
		r.SetMaintenance(true)
		r.findService = func() serviceProbe {
			return serviceProbe{kind: kind, info: ServiceInfo{Installed: kind == probeForeignGUI, knownAbsent: kind == probeAbsent}}
		}
		r.SetMaintenance(false)
		err := r.StartInMode(ctx, json.RawMessage("{}"), false)
		want := kind != probeUncertain
		if (err == nil) != want || (b.starts.Load() == 1) != want {
			t.Fatalf("kind=%d restore err=%v starts=%d", kind, err, b.starts.Load())
		}
	}
}

func TestStartupAcrossMaintenanceNeverFallsBack(t *testing.T) {
	pid := uint32(29)
	r := ownershipRouter(t, newFakeSvcBackend(), &pid)
	b := withLocalHost(t, r)
	dial := r.dialService
	r.dialService = func(pid uint32, paths InstallPaths, auth ClientAuth) (*Client, error) {
		r.SetMaintenance(true)
		r.SetMaintenance(false)
		return dial(pid, paths, auth)
	}
	if err := r.Start(t.Context(), json.RawMessage("{}")); !errors.Is(err, errUnconfirmedService) || b.starts.Load() != 0 || r.service != nil {
		t.Fatalf("stale probe: err=%v starts=%d", err, b.starts.Load())
	}
}

func TestLogPageRejectsUnsettledStartEvenWithLocalHost(t *testing.T) {
	r := NewRouter("")
	r.startUnsettled = true
	r.findService = func() serviceProbe {
		return serviceProbe{kind: probeForeignGUI, info: ServiceInfo{Installed: true, Running: true, PID: 10}}
	}
	withLocalHost(t, r)
	if _, err := r.LogPage(t.Context(), telemetry.LogPageRequest{Limit: 5}); err == nil {
		t.Fatal("unsettled start returned local logs")
	}
}

func TestInspectionDoesNotOfferRepairOnUnconfirmedIdentity(t *testing.T) {
	for _, kind := range []serviceProbeKind{probeUncertain, probeForeignBinary, probeMatched, probeStopped, probeForeignGUI, probeAbsent} {
		p := serviceProbe{kind: kind, info: ServiceInfo{Installed: kind != probeAbsent, Running: kind != probeStopped && kind != probeAbsent, PID: 18}}
		repair, err := p.inspect(func(uint32, InstallPaths, ClientAuth) (*Client, error) {
			if kind != probeMatched {
				t.Fatal("dialed unauthenticated service")
			}
			return nil, errors.New("pipe unavailable")
		})
		retry := kind == probeUncertain || kind == probeForeignBinary || kind == probeMatched
		if repair != (kind == probeForeignGUI) || (err != nil) != retry {
			t.Fatalf("kind=%v repair=%v err=%v", kind, repair, err)
		}
	}
}
