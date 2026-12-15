package xraybridge

import (
	"encoding/json"
	"net"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"ferry/internal/spec"
	"ferry/internal/xraypin"
)

func TestMain(m *testing.M) {
	if slices.Equal(os.Args[1:], []string{"run", "-c", "stdin:"}) {
		os.Exit(fakeXray())
	}
	os.Exit(m.Run())
}

// The fake only serves the first inbound. With two inbounds it quits after
// accepting the first readiness probe, before opening the second port.
func fakeXray() int {
	var cfg struct {
		Inbounds []struct {
			Listen string
			Port   int
		}
	}
	if err := json.NewDecoder(os.Stdin).Decode(&cfg); err != nil || len(cfg.Inbounds) == 0 || os.Getenv("XRAY_LOCATION_ASSET") == "" {
		return 1
	}
	first := cfg.Inbounds[0]
	ln, err := net.Listen("tcp4", net.JoinHostPort(first.Listen, strconv.Itoa(first.Port)))
	if err != nil {
		return 2
	}
	defer ln.Close()
	conn, err := ln.Accept()
	if err != nil {
		return 3
	}
	conn.Close()
	if len(cfg.Inbounds) > 1 {
		time.Sleep(100 * time.Millisecond)
		return 4
	}
	time.Sleep(10 * time.Second)
	return 0
}

func xrayNodes(t *testing.T, ids ...string) []spec.ParsedNode {
	t.Helper()
	s := spec.Default()
	raw := json.RawMessage(`{"type":"vless","server":"example.com","server_port":443,"uuid":"11111111-1111-1111-1111-111111111111","transport":{"type":"xhttp"}}`)
	for _, id := range ids {
		s.Nodes = append(s.Nodes, spec.Node{ID: id, Tag: id, Outbound: raw})
	}
	parsed, err := s.ValidateAndParse()
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Nodes
}

func TestStartPipesConfigAndRequiresEveryInbound(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := xraypin.InspectBinary(exe)
	if err != nil {
		t.Fatal(err)
	}
	cfg := spec.XrayBridgeConfig{Enabled: true, BinaryPath: info.Path, SHA256: info.SHA256}
	nodes := xrayNodes(t, "one", "two")
	proc, endpoints, err := Start(t.Context(), cfg, nodes[:1], false)
	if err != nil {
		t.Fatal(err)
	}
	if err := proc.Close(); err != nil {
		t.Fatal(err)
	}
	if len(endpoints) != 1 || endpoints["one"].Port == 0 {
		t.Fatal("missing authenticated Xray endpoint")
	}
	proc, endpoints, err = Start(t.Context(), cfg, nodes, false)
	if err == nil || proc != nil || endpoints != nil {
		proc.Close()
		t.Fatal("accepted a child that only served the first of two ports")
	}
}
