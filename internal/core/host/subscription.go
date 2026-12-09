package host

import (
	"context"
	"net/http"
	"time"

	"ferry/internal/core/boxinclude"
	"ferry/internal/safefetch"
)

func (h *Host) FetchPublicSubscription(request context.Context, raw, ua string) (body []byte, headers http.Header, err error) {
	u, err := safefetch.PublicSubscriptionURL(raw, ua)
	if err != nil {
		return nil, nil, err
	}
	running, lease, err := h.acquireSubscription()
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		if !h.releaseSubscription(lease) {
			body, headers, err = nil, nil, errSubscriptionChanged
		} else if request.Err() != nil {
			body, headers, err = nil, nil, request.Err()
		}
	}()
	// Leave room for the authenticated error or body inside the GUI's 12s attempt.
	ctx, cancel := context.WithTimeout(lease.ctx, 9*time.Second)
	defer cancel()
	stop := context.AfterFunc(request, cancel)
	defer stop()
	if request.Err() != nil {
		return nil, nil, request.Err()
	}
	if running.box == nil || running.box.Outbound() == nil {
		return nil, nil, safefetch.ErrPolicy
	}
	out, ok := running.box.Outbound().Outbound(running.defaultProxyTag)
	if !ok {
		return nil, nil, safefetch.ErrPolicy
	}
	leaf := boxinclude.SelectedLeaf(out)
	if leaf == nil || !running.nodes[leaf.Tag()] {
		return nil, nil, safefetch.ErrPolicy
	}
	endpoint, err := running.resolvers.ProxyEndpoint(leaf)
	if err != nil {
		return nil, nil, err
	}
	return endpoint.Fetch(ctx, u.String(), ua, false)
}
