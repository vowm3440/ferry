package main

import (
	"context"
	"net/http"
)

func (a *adapter) FetchPublicSubscription(ctx context.Context, rawURL, userAgent string) ([]byte, http.Header, error) {
	return a.core.FetchPublicSubscription(ctx, rawURL, userAgent)
}
