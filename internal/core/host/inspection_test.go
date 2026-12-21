package host

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"

	"ferry/internal/spec"
	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/log"
)

type testNetworkReset struct{ calls int }

func (f *testNetworkReset) ResetNetwork(context.Context) { f.calls++ }

func TestInspectionUsesInProcessServicesAndKnownNodes(t *testing.T) {
	metadata := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 12, 34)
	tracker := &testTrafficTracker{metadata: metadata}
	traffic := &testTrafficController{metadata: []*trafficcontrol.TrackerMetadata{metadata}, trackers: map[uuid.UUID]trafficcontrol.Tracker{metadata.ID: tracker}}
	network, history := &testNetworkReset{}, urltest.NewHistoryStorage()
	running := &instance{traffic: traffic, network: network, history: history, nodes: map[string]bool{"test": true}, probeLatency: func(context.Context, string) (uint16, error) { return 42, nil }}
	h := New()
	h.current = running
	ctx := context.Background()
	delays, err := h.LatencyTest(ctx, []string{"test"})
	if err != nil || delays["test"] != 42 {
		t.Fatalf("latency: %v %v", delays, err)
	}
	if saved := history.LoadURLTestHistory("test"); saved == nil || saved.Delay != 42 {
		t.Fatalf("latency history was not recorded: %+v", saved)
	}
	if _, err := h.LatencyTest(ctx, []string{"../configs"}); err == nil {
		t.Fatal("unknown proxy identifier accepted")
	}
	connections, err := h.Connections(ctx)
	if err != nil || len(connections) != 1 || connections[0].Port != 443 || connections[0].Up != 12 || connections[0].Process != "test.exe" {
		t.Fatalf("connections: %+v %v", connections, err)
	}
	if err := h.CloseConnection(ctx, connections[0].ID); err != nil {
		t.Fatal("connection was not closed")
	}
	if err := h.CloseConnection(ctx, "../configs"); err == nil {
		t.Fatal("unsafe connection identifier accepted")
	}
	if tracker.closed.Load() != 1 {
		t.Fatalf("single tracker closed %d times", tracker.closed.Load())
	}
	if err := h.CloseConnection(ctx, ""); err != nil || traffic.closed != 1 || network.calls != 1 {
		t.Fatalf("close all did not reset network: closes=%d resets=%d err=%v", traffic.closed, network.calls, err)
	}
}

func TestLogCaptureDoesNotEnablePersistentCoreCache(t *testing.T) {
	if !hasClashAPI {
		t.Skip("full build tags required")
	}
	t.Chdir(t.TempDir())
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "test", Tag: "test", Outbound: []byte("{\"type\":\"socks\",\"server\":\"127.0.0.1\",\"server_port\":1080}")}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Inbound.MixedPort = uint16(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	h := New()
	if err := h.Start(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if err := h.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("cache.db"); !os.IsNotExist(err) {
		t.Fatal("log capture enabled an implicit core cache file")
	}
}

func TestLogBufferRedactsCredentialsAndBoundsHistory(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "test", Tag: "test", Outbound: []byte("{\"type\":\"trojan\",\"server\":\"example.com\",\"server_port\":443,\"password\":\"synthetic-password\",\"tls\":{\"enabled\":true}}")}}
	buffer := newLogBuffer()
	parsed, err := s.ValidateAndParse()
	if err != nil {
		t.Fatal(err)
	}
	buffer.configure(s.Log.Level, parsed.Nodes)
	for range 5010 {
		buffer.WriteMessage(log.LevelInfo, "request synthetic-password https://example.com/private-token")
	}
	entries := buffer.snapshot(0, 200)
	if len(entries) != 200 || entries[0].Seq != 11 || strings.Contains(entries[0].Message, "synthetic-password") || strings.Contains(entries[0].Message, "private-token") {
		t.Fatal("log retention or redaction failed")
	}
	if tail := buffer.snapshot(entries[199].Seq, 200); len(tail) != 200 || tail[0].Seq != 211 {
		t.Fatal("incremental log cursor failed")
	}
}
