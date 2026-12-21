package boxinclude

import (
	"context"
	"errors"

	"ferry/internal/safefetch"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
)

// ProbeURLTest measures a public URL through the same guarded leaf dialer used
// by registered URL-test groups.
func ProbeURLTest(ctx context.Context, resolvers ProbeResolvers, outbound adapter.Outbound, target string) (uint16, error) {
	if !safefetch.ValidProbeURL(target) {
		return 0, safefetch.ErrPolicy
	}
	leaf := SelectedLeaf(outbound)
	if leaf == nil {
		return 0, errors.New("outbound has no selected probe leaf")
	}
	return urltest.URLTest(ctx, target, &probeLeaf{Outbound: leaf, endpoint: resolvers.probeEndpoint})
}
