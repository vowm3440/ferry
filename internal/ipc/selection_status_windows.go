//go:build windows

package ipc

import (
	"context"
	"errors"
)

func (r *Router) CurrentSelections(ctx context.Context) (map[string]string, error) {
	if svc := r.serviceClient(false); svc != nil {
		return svc.CurrentSelections(ctx)
	}
	if r.hasServiceOwner() {
		return nil, errUnconfirmedService
	}
	return r.process.CurrentSelections(ctx)
}

func (p *Process) CurrentSelections(ctx context.Context) (map[string]string, error) {
	client := p.currentClient()
	if client == nil {
		return nil, errors.New("内核尚未启动")
	}
	return client.CurrentSelections(ctx)
}
