//go:build with_clash_api

package boxinclude

import (
	"testing"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

func TestClashControlServicesWithoutExternalController(t *testing.T) {
	ctx := Context(t.Context())
	core, err := box.New(box.Options{
		Context: ctx,
		Options: option.Options{Experimental: &option.ExperimentalOptions{
			ClashAPI: &option.ClashAPIOptions{DefaultMode: "Rule"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.Close() })

	if service.PtrFromContext[trafficcontrol.Manager](ctx) == nil {
		t.Fatal("Clash API did not register its traffic manager")
	}
	if service.PtrFromContext[clashmode.Manager](ctx) == nil {
		t.Fatal("Clash API did not register its mode manager")
	}
	if service.PtrFromContext[urltest.HistoryStorage](ctx) == nil {
		t.Fatal("box did not register URL-test history storage")
	}
	if err := core.Start(); err != nil {
		t.Fatal(err)
	}
}
