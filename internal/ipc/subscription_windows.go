//go:build windows

package ipc

import (
	"context"
	"net/http"

	"errors"
)

func (p *Process) FetchPublicSubscription(ctx context.Context, url, ua string) ([]byte, http.Header, error) {
	client := p.currentClient()
	if client == nil {
		return nil, nil, errors.New("下载前内核连接已变化，请重新更新订阅")
	}
	return client.FetchPublicSubscription(ctx, url, ua)
}

func (r *Router) FetchPublicSubscription(ctx context.Context, url, ua string) ([]byte, http.Header, error) {
	if client := r.serviceClient(false); client != nil {
		return client.FetchPublicSubscription(ctx, url, ua)
	}
	return r.process.FetchPublicSubscription(ctx, url, ua)
}
