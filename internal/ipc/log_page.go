package ipc

import (
	"context"
	"net/http"

	"ferry/internal/telemetry"
)

type LogPager interface {
	LogPage(context.Context, telemetry.LogPageRequest) (telemetry.LogPage, error)
}

func registerLogPages(mux *http.ServeMux, b Backend) {
	reader, ok := b.(LogPager)
	if !ok {
		return
	}
	mux.HandleFunc("POST /v1/logs/page", func(w http.ResponseWriter, r *http.Request) {
		var q telemetry.LogPageRequest
		if !readJSON(w, r, &q) {
			return
		}
		page, err := reader.LogPage(r.Context(), q)
		if err != nil {
			failureErr(w, err)
			return
		}
		writeJSON(w, 200, page)
	})
}

func (c *Client) LogPage(ctx context.Context, q telemetry.LogPageRequest) (telemetry.LogPage, error) {
	var page telemetry.LogPage
	err := c.call(ctx, "POST", "/v1/logs/page", q, &page)
	return page, err
}
