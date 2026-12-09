package compile

import (
	"context"
	"encoding/json"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing/service"
)

func TestCompileDetourAndExtraInbounds(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{
		{
			ID: "n-relay", Tag: "Relay",
			Outbound: json.RawMessage(`{"type":"socks","server":"127.0.0.1","server_port":1080,"version":"5"}`),
		},
		{
			ID: "n-exit", Tag: "Exit", Detour: "n-relay",
			Outbound: json.RawMessage(`{"type":"http","server":"127.0.0.1","server_port":8080}`),
		},
		{
			ID: "n-grp-exit", Tag: "GrpExit", Detour: "g-relay",
			Outbound: json.RawMessage(`{"type":"socks","server":"127.0.0.1","server_port":1082,"version":"5"}`),
		},
	}
	s.Groups = []spec.Group{
		{ID: "g-relay", Name: "Relays", Type: "select", Members: []string{"n-relay"}},
		{ID: "g-main", Name: "Main", Type: "select", Members: []string{"n-exit", "n-grp-exit"}},
	}
	s.Inbound.ExtraInbounds = []spec.PortBinding{
		{ID: "jp", Name: "日本固定", Port: 17891, Target: "n-exit", Enabled: true},
		{ID: "dir", Name: "直连口", Port: 17892, Target: "direct", Enabled: true},
		{ID: "blk", Name: "拦截口", Port: 17893, Target: "block", Enabled: true},
		{ID: "off", Name: "禁用口", Port: 17894, Target: "n-relay", Enabled: false},
	}

	opts, err := Compile(s)
	if err != nil {
		t.Fatalf("编译失败: %v", err)
	}
	if len(opts.Inbounds) != 4 {
		t.Fatalf("期望 4 个入站，实际 %d", len(opts.Inbounds))
	}
	meta := CompiledRuleMeta(s)
	if len(meta) != len(opts.Route.Rules) {
		t.Fatalf("CompiledRuleMeta(%d) 与 Route.Rules(%d) 数量不对齐", len(meta), len(opts.Route.Rules))
	}
	if meta[0].RuleID != "in-bind-blk" || meta[3].Kind != "inbound" || meta[3].RuleID != "in-bind-jp" {
		t.Fatalf("额外入站阻断及绑定规则顺序不正确: %+v", meta)
	}

	ctx, cancel := context.WithCancel(service.ExtendContext(include.Context(context.Background())))
	defer cancel()
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatalf("sing-box box.New 拒绝了编译结果: %v", err)
	}
	_ = instance.Close()
}
