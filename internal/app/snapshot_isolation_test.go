package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"ferry/internal/convert"
	"ferry/internal/spec"
)

func savedBytes(t *testing.T, s *Session) []byte {
	t.Helper()
	raw, err := json.Marshal(s.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSnapshotDetachesMutableBranches(t *testing.T) {
	s, _ := configured(t)
	s.config.Groups = []spec.Group{{ID: "g", Members: []string{"test"}, SourceSubIDs: []string{"sub"}}}
	s.config.Rules = []spec.Rule{{Apps: []string{"app"}, Hosts: []string{"test.example"}, Ports: []string{"80"}}}
	s.config.AppGroups = []spec.AppGroup{{Apps: []string{"app"}}}
	s.config.DNS.FakeIPFilter = []string{"*.example"}
	s.config.DNS.DHCPIntranet = []spec.DHCPIntranetRule{{Suffixes: []string{"example"}}}
	s.config.Inbound.Tun.Excludes = []string{"10.0.0.0/8"}
	flag := true
	s.settings.Scenes = []NetworkScene{{SSIDs: []string{"ssid"}, EnableIntranetDNS: &flag}}
	s.settings.DNS.FakeIPFilter = []string{"example"}
	s.subs = []subscription{{view: Subscription{Warnings: []string{"w"}, Skipped: []convert.Skipped{{Reason: "skip"}}}, rawNodes: []spec.Node{{Outbound: json.RawMessage("10")}}, nodeIDs: []string{"n"}}}
	before := savedBytes(t, s)
	d := s.snapshot()
	d.Config.Nodes[0].Tag = "changed"
	d.Config.Nodes[0].Outbound[bytes.IndexByte(d.Config.Nodes[0].Outbound, '1')] = '2'
	d.Config.Groups[0].Members[0] = "x"
	d.Config.Groups[0].SourceSubIDs[0] = "x"
	d.Config.Rules[0].Apps[0] = "x"
	d.Config.Rules[0].Hosts[0] = "x"
	d.Config.Rules[0].Ports[0] = "x"
	d.Config.AppGroups[0].Apps[0] = "x"
	d.Config.DNS.FakeIPFilter[0] = "x"
	d.Config.DNS.DHCPIntranet[0].Suffixes[0] = "x"
	d.Config.Inbound.Tun.Excludes[0] = "x"
	d.Settings.DNS.FakeIPFilter[0] = "x"
	*d.Settings.Scenes[0].EnableIntranetDNS = false
	d.Settings.Scenes[0].SSIDs[0] = "x"
	d.Subs[0].View.Warnings[0] = "x"
	d.Subs[0].View.Skipped[0].Reason = "x"
	d.Subs[0].RawNodes[0].Outbound[0] = '2'
	d.Subs[0].NodeIDs[0] = "x"
	if got := savedBytes(t, s); !bytes.Equal(before, got) {
		t.Fatal("mutating detached snapshot changed live session")
	}
}

type ambiguousStopRemote struct {
	candidateFaultRemote
	replacement bool
	failStop    bool
}

func (r *ambiguousStopRemote) Stop(ctx context.Context) error {
	if r.failStop {
		r.failStop = false
		if r.replacement {
			r.state.CoreInstanceID = "different"
		}
		return context.DeadlineExceeded
	}
	return r.remoteFixture.Stop(ctx)
}
func TestFailedLastNodeStopDoesNotResumeProxyOntoReplacement(t *testing.T) {
	s, f := configured(t)
	r := &ambiguousStopRemote{candidateFaultRemote: candidateFaultRemote{remoteFixture: *f}}
	s.remote = r
	ctx := context.Background()
	if e := (&Core{s}).Start(ctx); e != nil {
		t.Fatal(e)
	}
	r.state.CoreInstanceID = "original"
	r.failStop = true
	r.replacement = true
	p := &fakeProxyForService{enabled: true}
	s.SetProxyController(p)
	next := s.snapshot()
	next.Config.Nodes = []spec.Node{}
	next.DeveloperAssets = developerAssets{}
	if err := s.reconfigure(ctx, next); err == nil || p.enabled || r.starts != 1 {
		t.Fatal("unconfirmed stop resumed owned proxy or restarted a replacement")
	}
}

func TestStartAndManualSelectFailuresRetainPreferenceAndOriginalMember(t *testing.T) {
	s, fixture := configured(t)
	s.config.Nodes = append(s.config.Nodes, spec.Node{ID: "second", Tag: "Second", Outbound: json.RawMessage(`{"type":"socks","server":"192.0.2.2","server_port":1080}`)})
	remote := &candidateFaultRemote{remoteFixture: *fixture}
	s.remote = remote
	c := &Core{s}
	ctx := context.Background()
	s.selected["proxy"] = "second"
	before := savedBytes(t, s)
	remote.fail = "select"
	if err := c.Start(ctx); err == nil || remote.state.Status == "running" || s.recovery.desired || !bytes.Equal(before, savedBytes(t, s)) {
		t.Fatal("failed initial selection accepted or preference lost")
	}
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	// The live selector can differ from the saved member on an adopted core.
	remote.selections["proxy"] = "test"
	remote.selected = "test"
	s.storage = failingStorage{}
	if err := c.SelectNode(ctx, "proxy", "second"); err == nil || remote.selected != "test" || !bytes.Equal(before, savedBytes(t, s)) {
		t.Fatal("failed selection did not restore original running member")
	}
}

func TestSnapshotPreservesWireShape(t *testing.T) {
	s, _ := emptySession()
	s.config.Inbound.ExtraInbounds = nil
	s.config.DNS.Rules = []spec.DNSRule{{Domains: nil}}
	s.config.DNS.Hosts = []spec.HostEntry{}
	s.config.Groups = []spec.Group{}
	s.settings.Scenes = []NetworkScene{{SSIDs: nil, Subnets: []string{}}}
	s.settings.DNS.Rules = nil
	s.settings.DNS.Servers = []spec.DNSServer{}
	d := s.snapshot()
	if !reflect.DeepEqual(s.config, d.Config) || !reflect.DeepEqual(s.settings, d.Settings) {
		t.Fatal("snapshot normalized nil versus empty")
	}
}

type candidateFaultRemote struct {
	remoteFixture
	fail     string
	selected string
}

func (r *candidateFaultRemote) Start(ctx context.Context, b json.RawMessage) error {
	if r.fail == "start" {
		r.fail = ""
		return errors.New("test start failure")
	}
	return r.remoteFixture.Start(ctx, b)
}
func (r *candidateFaultRemote) SelectNode(_ context.Context, _, id string) error {
	if r.fail == "select" {
		r.fail = ""
		return errors.New("test selection failure")
	}
	r.selected = id
	return nil
}

func TestCandidateFailuresPreserveCommittedGraphAndRunningCore(t *testing.T) {
	for _, cause := range []string{"invalid", "start", "select", "save"} {
		t.Run(cause, func(t *testing.T) {
			s, f := configured(t)
			r := &candidateFaultRemote{remoteFixture: *f}
			s.remote = r
			ctx := context.Background()
			s.config.Groups = []spec.Group{{ID: "g", Name: "Test", Type: "select", Members: []string{"test"}}}
			s.selected = map[string]string{"g": "test"}
			mem := &inMemoryStore{}
			s.storage = mem
			if e := s.commit(s.snapshot()); e != nil {
				t.Fatal(e)
			}
			if e := (&Core{s}).Start(ctx); e != nil {
				t.Fatal(e)
			}
			disk := bytes.Clone(mem.data)
			live := savedBytes(t, s)
			runtime := bytes.Clone(r.data)
			rev := s.revision
			next := s.snapshot()
			next.Config.Groups[0].Name = "candidate"
			var err error
			if cause == "invalid" {
				next.Config.Groups[0].Members[0] = "missing"
				err = validateImportedConfig(next.Config)
			} else {
				r.fail = cause
				if cause == "save" {
					s.storage = failingStorage{}
				}
				err = s.reconfigure(ctx, next)
			}
			if err == nil {
				t.Fatal("injected failure accepted")
			}
			if !bytes.Equal(live, savedBytes(t, s)) || s.revision != rev || !bytes.Equal(disk, mem.data) || !bytes.Equal(runtime, r.data) || r.state.Status != "running" || r.selected != "test" {
				t.Fatalf("failure altered state, revision or running config/selection")
			}
		})
	}
}

func TestDroppingLastNodeRollsBackOnSaveFailure(t *testing.T) {
	ctx := context.Background()
	s, r := configured(t)
	c, _, _ := s.Services()
	if e := c.Start(ctx); e != nil {
		t.Fatal(e)
	}
	p := &fakeProxyForService{enabled: true}
	s.SetProxyController(p)
	s.recovery.proxyWanted = true
	old := savedBytes(t, s)
	s.storage = failingStorage{}
	rev := s.revision
	next := s.snapshot()
	next.Config.Nodes = []spec.Node{}
	next.Config.Groups = []spec.Group{}
	next.DeveloperAssets = developerAssets{}
	if e := s.reconfigure(ctx, next); e == nil {
		t.Fatal("save failure ignored")
	}
	if !bytes.Equal(old, savedBytes(t, s)) || r.state.Status != "running" || !s.recovery.desired || !s.recovery.proxyWanted || !p.enabled || s.revision != rev {
		t.Fatal("failed empty configuration lost runtime, recovery intent or proxy")
	}
}
