package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"ferry/internal/ipc"
	"ferry/internal/netmon"
	"ferry/internal/spec"
	"ferry/internal/store"
)

type sceneTestRemote struct {
	remoteFixture
	live            map[string]string
	fail            string
	ignoreSelection bool
}

func (r *sceneTestRemote) CurrentSelections(context.Context) (map[string]string, error) {
	if r.fail == "inspect" {
		return nil, errors.New("selection unavailable")
	}
	return r.live, nil
}

func (r *sceneTestRemote) Start(ctx context.Context, data json.RawMessage) error {
	if err := r.remoteFixture.Start(ctx, data); err != nil {
		return err
	}
	var cfg spec.RunSpec
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	r.state.Mode, r.state.TunEnabled = cfg.Mode, boolPtr(cfg.Inbound.Tun.Enabled)
	r.live = desiredSelections(cfg, nil)
	return nil
}

func (r *sceneTestRemote) SetMode(_ context.Context, mode string) error {
	r.state.Mode = mode
	if r.fail == "mode" && mode == "rule" {
		return errors.New("mode reply lost")
	}
	return nil
}

func (r *sceneTestRemote) SelectNode(_ context.Context, group, node string) error {
	if r.ignoreSelection && node == "work" {
		return nil
	}
	r.live[group] = node
	if r.fail == "selection" && node == "work" {
		return errors.New("selection reply lost")
	}
	return nil
}

func TestSceneVerifiesSelectedNodeBeforePublishing(t *testing.T) {
	f := newSceneFixture(t, false)
	f.remote.ignoreSelection = true
	before, _ := f.disk.Load()
	revision := f.s.revision
	st, err := f.s.EvaluateScene(context.Background(), sceneNetwork("work"), false)
	after, _ := f.disk.Load()
	if err == nil || !bytes.Equal(before, after) || st.ActiveSceneID != "old" || f.s.revision != revision || len(f.events) != 1 {
		t.Fatalf("core acknowledged selection but kept another node: status=%+v err=%v", st, err)
	}
	if f.remote.state.Mode != "global" || f.remote.live["proxy"] != "actual" || f.proxy.port != 7988 {
		t.Fatal("failed verification did not compensate live changes")
	}
}

type sceneTestProxy struct {
	port int
	fail bool
}

func (p *sceneTestProxy) Status() (bool, string, error) {
	if p.port == 7988 {
		return true, "127.0.0.1:7988", nil
	}
	return p.port != 0, "127.0.0.1:7890", nil
}

func (p *sceneTestProxy) Enable(port int) error {
	p.port = port
	if p.fail && port == 7890 {
		return errors.New("proxy notification failed")
	}
	return nil
}

func (p *sceneTestProxy) Disable() error { p.port = 0; return nil }

type sceneFixture struct {
	s      *Session
	remote *sceneTestRemote
	proxy  *sceneTestProxy
	disk   Storage
	events []SceneStatus
}

func newSceneFixture(t *testing.T, tun bool) *sceneFixture {
	t.Helper()
	fixture := &sceneFixture{remote: &sceneTestRemote{}, proxy: &sceneTestProxy{port: 7988}}
	s := NewSession(fixture.remote)
	s.SetProxyController(fixture.proxy)
	s.recovery.proxyWanted = true
	s.storage = store.New(filepath.Join(t.TempDir(), "state.dat"))
	next := s.snapshot()
	for _, id := range []string{"saved", "actual", "work"} {
		next.Config.Nodes = append(next.Config.Nodes, spec.Node{ID: id, Tag: id, Outbound: json.RawMessage(`{"type":"socks","server":"198.51.100.1","server_port":1080}`)})
	}
	next.Selected["proxy"] = "saved"
	next.Config.Mode, next.Config.Inbound.Tun.Enabled = "direct", tun
	next.Settings.AutoSceneEnabled = true
	next.Settings.Scenes = []NetworkScene{
		{ID: "old", Name: "Old", Enabled: true, SSIDs: []string{"old"}},
		{ID: "work", Name: "Work", Enabled: true, SSIDs: []string{"work"}, ProxyMode: "system", PrimaryOutbound: "work"},
	}
	if err := s.commit(next); err != nil {
		t.Fatal(err)
	}
	fixture.s, fixture.disk = s, s.storage
	fixture.remote.state = ipc.State{Status: "running", Mode: "global", TunEnabled: boolPtr(tun)}
	fixture.remote.live = map[string]string{"proxy": "actual"}
	s.SetEmitter(func(name string, payload any) {
		if name == "scene:status" {
			fixture.events = append(fixture.events, payload.(SceneStatus))
		}
	})
	if st, err := s.EvaluateScene(context.Background(), sceneNetwork("old"), false); err != nil || st.ActiveSceneID != "old" {
		t.Fatalf("initial scene: %+v %v", st, err)
	}
	return fixture
}

func sceneNetwork(id string) netmon.NetworkFingerprint {
	return netmon.NetworkFingerprint{SSID: id, Hash: "hash-" + id}
}

func TestSceneFailurePreservesActualStateAndRetriesSameNetwork(t *testing.T) {
	for _, fail := range []string{"mode", "inspect", "selection", "proxy", "save", "reload/selection", "reload/proxy", "reload/save"} {
		t.Run(fail, func(t *testing.T) {
			reload := len(fail) > 7 && fail[:7] == "reload/"
			stage := fail
			if reload {
				stage = fail[7:]
			}
			f := newSceneFixture(t, reload)
			before, _ := f.disk.Load()
			revision := f.s.revision
			f.remote.fail, f.proxy.fail = stage, stage == "proxy"
			if stage == "save" {
				f.s.storage = failingStorage{}
			}
			st, err := f.s.EvaluateScene(context.Background(), sceneNetwork("work"), false)
			if err == nil || st.Network.Hash != "hash-work" || st.ActiveSceneID != "old" || len(f.events) != 1 {
				t.Errorf("failed scene reported success: status=%+v events=%d err=%v", st, len(f.events), err)
			}
			after, _ := f.disk.Load()
			if f.s.revision != revision || !bytes.Equal(before, after) || f.s.config.Mode != "direct" || f.s.selected["proxy"] != "saved" {
				t.Error("failed scene published or persisted desired configuration")
			}
			if f.remote.state.Mode != "global" || f.remote.live["proxy"] != "actual" || f.proxy.port != 7988 || !f.s.recovery.proxyWanted || f.remote.state.TunEnabled == nil || *f.remote.state.TunEnabled != reload {
				t.Errorf("actual state not restored: mode=%s selected=%v port=%d tun=%v", f.remote.state.Mode, f.remote.live, f.proxy.port, f.remote.state.TunEnabled)
			}
			f.remote.fail, f.proxy.fail, f.s.storage = "", false, f.disk
			st, err = f.s.EvaluateScene(context.Background(), sceneNetwork("work"), false)
			if err != nil || st.ActiveSceneID != "work" || f.remote.state.Mode != "rule" || f.remote.live["proxy"] != "work" || f.proxy.port != 7890 || len(f.events) != 2 {
				t.Fatalf("unchanged network did not retry: %+v %v", st, err)
			}
			revision = f.s.revision
			_, _ = f.s.EvaluateScene(context.Background(), sceneNetwork("work"), false)
			if f.s.revision != revision || len(f.events) != 2 {
				t.Error("successful unchanged scene was applied twice")
			}
		})
	}
}
