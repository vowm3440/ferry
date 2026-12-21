package host

import (
	"context"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
)

func TestCachedModeSyncOverridesExpiredRuntimeMode(t *testing.T) {
	mode := &testModeController{mode: "global"}
	ctx, cancel := context.WithCancel(include.Context(t.Context()))
	defer cancel()
	inst := &instance{mode: mode}
	if err := inst.finishStart(ctx, spec.Default()); err != nil {
		t.Fatal(err)
	}
	if mode.Mode() != "rule" {
		t.Fatalf("cached mode was not overridden: %q", mode.Mode())
	}
}

func TestCachedModeSyncClosesPartialInstanceOnRejection(t *testing.T) {
	ctx, cancel := context.WithCancel(include.Context(t.Context()))
	core, err := box.New(box.Options{Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	mode := &testModeController{mode: "global", set: func(string) {}}
	inst := &instance{box: core, cancel: cancel, mode: mode}
	if err := inst.finishStart(ctx, spec.Default()); err == nil {
		t.Fatal("rejected mode synchronization started the partial instance")
	}
	if ctx.Err() == nil {
		t.Fatal("partial instance context remained active")
	}
}
