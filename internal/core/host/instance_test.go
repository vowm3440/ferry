//go:build with_clash_api

package host

import (
	"encoding/json"
	"net"
	"path/filepath"
	"reflect"
	"testing"

	"ferry/internal/core/compile"
	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
)

func TestStartInstanceOnceReleasesCompiledOptions(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "test", Tag: "test", Outbound: json.RawMessage("{\"type\":\"socks\",\"server\":\"127.0.0.1\",\"server_port\":1080}")}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Inbound.MixedPort = uint16(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	plan, err := compile.Prepare(s)
	if err != nil {
		t.Fatal(err)
	}
	options, meta, err := plan.Build(t.Context(), nil, compile.BridgePaths{})
	if err != nil {
		t.Fatal(err)
	}
	if options.Route == nil {
		options.Route = &option.RouteOptions{}
	}
	options.Route.RuleSet = []option.RuleSet{{Type: "inline"}}
	config := &instanceConfig{options: options, ruleMeta: meta, nodes: plan.Nodes}
	inst, err := startInstanceOnce(config, s, newLogBuffer(), filepath.Join(t.TempDir(), "cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.close() })
	if !reflect.DeepEqual(config.options, option.Options{}) {
		t.Fatalf("compiled options retained after start: %+v", config.options)
	}
}

func TestBuildCacheFileOptionsOnlyStoresFakeIP(t *testing.T) {
	options := buildCacheFileOptions(filepath.Join(t.TempDir(), "cache.db"), true)
	if options == nil || !options.Enabled || options.StoreDNS || !options.StoreFakeIP {
		t.Fatalf("unexpected fakeip cache options: %+v", options)
	}
	if options := buildCacheFileOptions(filepath.Join(t.TempDir(), "cache.db"), false); options != nil {
		t.Fatalf("non-fakeip mode enabled cache: %+v", options)
	}
}

func TestGoMemoryBytesPositive(t *testing.T) {
	if got := goMemoryBytes(); got <= 0 {
		t.Fatalf("go memory bytes = %d", got)
	}
}
