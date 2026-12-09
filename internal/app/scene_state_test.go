package app

import (
	"context"
	"testing"
	"time"

	"ferry/internal/netmon"
)

func TestSceneUnavailableActionsKeepPriorScene(t *testing.T) {
	for _, cause := range []string{"hidden target", "no proxy", "system while stopped", "TUN service unavailable", "unknown core"} {
		t.Run(cause, func(t *testing.T) {
			f := newSceneFixture(t, false)
			switch cause {
			case "hidden target":
				f.s.settings.Scenes[1].PrimaryOutbound = "temporarily-filtered"
			case "no proxy":
				f.s.SetProxyController(nil)
			case "system while stopped":
				f.remote.state.Status = "stopped"
			case "TUN service unavailable":
				f.s.settings.Scenes[1].ProxyMode = "tun"
				f.s.SetServiceController(&fakeServiceController{})
			case "unknown core":
				f.s.remote = &unavailableRemote{}
			}
			revision := f.s.revision
			st, err := f.s.EvaluateScene(context.Background(), sceneNetwork("work"), false)
			if err == nil || st.ActiveSceneID != "old" || len(f.events) != 1 || f.s.revision != revision || f.remote.state.Mode != "global" || f.proxy.port != 7988 {
				t.Fatalf("unavailable action changed state: %+v %v", st, err)
			}
		})
	}
}

func TestSceneManualProxyOffForceAndResume(t *testing.T) {
	ctx := context.Background()
	f := newSceneFixture(t, false)
	work := sceneNetwork("work")
	f.s.sceneRT.fingerprintFn = func() netmon.NetworkFingerprint { return work }
	if _, err := f.s.EvaluateScene(ctx, work, false); err != nil {
		t.Fatal(err)
	}
	if err := f.s.System().SetSysProxy(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st, err := f.s.EvaluateScene(ctx, work, false); err != nil || !st.ManualOverride || f.proxy.port != 0 || f.s.recovery.proxyWanted {
		t.Fatalf("manual disable did not hold: %+v %v", st, err)
	}
	if st, err := f.s.Scenes().EvaluateNow(ctx); err != nil || st.ManualOverride || f.proxy.port != 7890 {
		t.Fatalf("forced evaluation did not take effect: %+v %v", st, err)
	}
	_, _ = f.s.Scenes().SetPaused(ctx, true)
	if err := f.s.System().SetSysProxy(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st, err := f.s.Scenes().SetPaused(ctx, false); err != nil || st.Paused || st.ManualOverride || f.proxy.port != 7890 {
		t.Fatalf("resume on same network did not apply: %+v %v", st, err)
	}
}

func TestSceneReturningFromManuallyEditedObservedNetwork(t *testing.T) {
	ctx := context.Background()
	f := newSceneFixture(t, false)
	work := sceneNetwork("work")
	if _, err := f.s.EvaluateScene(ctx, work, false); err != nil {
		t.Fatal(err)
	}
	f.s.sceneRT.fingerprintFn = func() netmon.NetworkFingerprint { return sceneNetwork("new-network") }
	if _, err := f.s.Scenes().CurrentNetwork(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.s.System().SetSysProxy(ctx, false); err != nil {
		t.Fatal(err)
	}
	st, err := f.s.EvaluateScene(ctx, work, false)
	if err != nil || st.ManualOverride || st.ActiveSceneID != "work" || f.proxy.port != 7890 {
		t.Fatalf("past success suppressed reapplication after manual edit: %+v %v", st, err)
	}
}

func TestSceneResumeFailureRetriesAfterExplicitManualOverrideRelease(t *testing.T) {
	ctx := context.Background()
	f := newSceneFixture(t, false)
	work := sceneNetwork("work")
	f.s.sceneRT.fingerprintFn = func() netmon.NetworkFingerprint { return work }
	if _, err := f.s.EvaluateScene(ctx, work, false); err != nil {
		t.Fatal(err)
	}
	if err := f.s.System().SetSysProxy(ctx, false); err != nil {
		t.Fatal(err)
	}
	_, _ = f.s.Scenes().SetPaused(ctx, true)
	f.proxy.fail = true
	st, err := f.s.Scenes().SetPaused(ctx, false)
	if err == nil || st.Paused || st.ManualOverride || f.proxy.port != 0 {
		t.Fatalf("explicit resume did not release the override: %+v %v", st, err)
	}
	f.proxy.fail = false
	if _, err := f.s.EvaluateScene(ctx, work, false); err != nil || f.proxy.port != 7890 {
		t.Fatalf("resume failure consumed unchanged network: %v", err)
	}
}

type delayedSceneService struct {
	fakeServiceController
	entered chan struct{}
	release chan struct{}
}

func (c *delayedSceneService) Status() (ServiceStatus, error) {
	close(c.entered)
	<-c.release
	return ServiceStatus{Installed: true, Running: true}, nil
}

func TestSceneSlowServiceQueryCannotOverwriteNewerEvaluation(t *testing.T) {
	ctx := context.Background()
	f := newSceneFixture(t, false)
	f.s.settings.Scenes = append(f.s.settings.Scenes, NetworkScene{ID: "vpn", Name: "VPN", Enabled: true, SSIDs: []string{"vpn"}, ProxyMode: "tun"})
	ctrl := &delayedSceneService{entered: make(chan struct{}), release: make(chan struct{})}
	f.s.SetServiceController(ctrl)
	oldDone := make(chan struct{})
	go func() {
		defer close(oldDone)
		_, _ = f.s.EvaluateScene(ctx, sceneNetwork("vpn"), false)
	}()
	<-ctrl.entered
	newDone := make(chan error, 1)
	go func() {
		_, err := f.s.EvaluateScene(ctx, sceneNetwork("work"), false)
		newDone <- err
	}()
	select {
	case err := <-newDone:
		close(ctrl.release)
		<-oldDone
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		close(ctrl.release)
		<-oldDone
		<-newDone
		t.Fatal("platform query held the session lock")
	}
	st, _ := f.s.Scenes().Status(ctx)
	if st.Network.Hash != "hash-work" || st.ActiveSceneID != "work" || f.s.config.Inbound.Tun.Enabled || len(f.events) != 2 {
		t.Fatalf("a stale query applied or published VPN: %+v events=%v", st, f.events)
	}
}
