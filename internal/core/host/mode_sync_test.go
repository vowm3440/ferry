package host

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
)

func TestCachedModeSyncClosesPartialInstanceOnRejection(t *testing.T) {
	ctx, cancel := context.WithCancel(include.Context(t.Context()))
	defer cancel()
	core, err := box.New(box.Options{Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	patched := false
	inst := controllerInstance(func(r *http.Request) (*http.Response, error) {
		var body map[string]string
		if r.Method != "PATCH" || r.URL.Path != "/configs" || json.NewDecoder(r.Body).Decode(&body) != nil || body["mode"] != "rule" {
			t.Fatal("incorrect cached mode sync")
		}
		if _, ok := r.Context().Deadline(); !ok {
			t.Fatal("unbounded mode sync")
		}
		patched = true
		return controllerReply(http.StatusForbidden, "")
	})
	inst.box, inst.cancel = core, cancel
	if err := inst.finishStart(ctx, spec.Default(), "cache.db"); err == nil || !patched || ctx.Err() == nil {
		t.Fatalf("mode sync failed to abort startup: patched=%v ctx=%v err=%v", patched, ctx.Err(), err)
	}
}
