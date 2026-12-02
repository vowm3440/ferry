package compile

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/experimental/deprecated"
	corejson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"
)

func TestV070CompileBlockQUICWebRTCFakeIPFilterDNSModeAndDefaultInterface(t *testing.T) {
	s := fixture()
	s.DNS.Mode = "fakeip"
	s.DNS.FakeIPFilter = []string{"*.weixin.qq.com", "time.windows.com"}
	s.Route = spec.RouteOptions{
		BlockQUIC:        true,
		BlockWebRTC:      true,
		DefaultInterface: "WLAN",
	}
	s.Inbound.Tun = spec.Tun{
		Enabled:     false,
		Stack:       "mixed",
		StrictRoute: true,
		DNSMode:     "native",
		MTU:         1500,
	}
	defaults := spec.DefaultRules()
	s.Rules = []spec.Rule{
		defaults[0],
		{ID: "r-folder", Name: "SteamDir", Enabled: true, Apps: []string{`D:\SteamLibrary\`}, Network: "any", Action: "direct"},
		defaults[1],
	}

	opts, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	raw, err := corejson.Marshal(opts)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, needle := range []string{
		`"default_interface":"WLAN"`,
		`"port":443`,
		`"port":[3478,5349,19302]`,
		`".weixin.qq.com"`,
		`"time.windows.com"`,
		`D:\\\\SteamLibrary\\\\.*$`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("compiled JSON missing %s:\n%s", needle, text)
		}
	}
	if strings.Contains(text, `"auto_detect_interface":true`) {
		t.Fatalf("auto_detect_interface must be omitted when default_interface is explicitly bound:\n%s", text)
	}

	// Verify real sing-box construction with zero deprecation warnings.
	mgr := &recordingDeprecatedManager{}
	ctx := service.ContextWith[deprecated.Manager](service.ExtendContext(include.Context(context.Background())), mgr)
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatalf("box.New rejected v0.7.0 config: %v", err)
	}
	defer instance.Close()
	if len(instance.Router().Rules()) != len(CompiledRuleMeta(s)) {
		t.Fatalf("router rule count %d != CompiledRuleMeta count %d", len(instance.Router().Rules()), len(CompiledRuleMeta(s)))
	}
	if len(mgr.notes) > 0 {
		t.Fatalf("v0.7.0 config triggered sing-box deprecation warnings: %+v", mgr.notes)
	}

	// Also verify Tun.DNSMode compiles cleanly into tun inbound.
	s.Inbound.Tun.Enabled = true
	s.Route.DefaultInterface = ""
	tunOpts, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile TUN with dns_mode failed: %v", err)
	}
	tunRaw, _ := corejson.Marshal(tunOpts)
	if !strings.Contains(string(tunRaw), `"dns_mode":"native"`) {
		t.Fatalf("expected dns_mode=native in TUN inbound:\n%s", string(tunRaw))
	}
	var parsed map[string]any
	_ = json.Unmarshal(tunRaw, &parsed)
	if parsed["route"].(map[string]any)["auto_detect_interface"] != true {
		t.Fatalf("expected auto_detect_interface=true when default_interface is empty")
	}
}
