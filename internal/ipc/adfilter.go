package ipc

import (
	"context"
	"net/http"

	"ferry/internal/telemetry"
)

type AdFilterSnapshotter interface {
	AdFilterSnapshot(context.Context) (telemetry.AdFilterSnapshot, error)
}

type AdListPreviewer interface {
	PreviewAdList(context.Context, string) (telemetry.AdListImportPreview, error)
}

func registerAdFilter(mux *http.ServeMux, backend Backend) {
	registerAdFilterSnapshot(mux, backend)
	registerAdListPreview(mux, backend)
}

func registerAdFilterSnapshot(mux *http.ServeMux, backend Backend) {
	reader, ok := backend.(AdFilterSnapshotter)
	if !ok {
		return
	}
	mux.HandleFunc("GET /v1/adfilter", func(w http.ResponseWriter, r *http.Request) {
		value, err := reader.AdFilterSnapshot(r.Context())
		if err != nil {
			failureErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})
}

func registerAdListPreview(mux *http.ServeMux, backend Backend) {
	previewer, ok := backend.(AdListPreviewer)
	if !ok {
		return
	}
	mux.HandleFunc("POST /v1/adfilter/preview", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Content string `json:"content"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		value, err := previewer.PreviewAdList(r.Context(), input.Content)
		if err != nil {
			failureErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})
}

func (c *Client) AdFilterSnapshot(ctx context.Context) (telemetry.AdFilterSnapshot, error) {
	var value telemetry.AdFilterSnapshot
	err := c.call(ctx, http.MethodGet, "/v1/adfilter", nil, &value)
	return value, err
}

func (c *Client) PreviewAdList(ctx context.Context, content string) (telemetry.AdListImportPreview, error) {
	var value telemetry.AdListImportPreview
	err := c.call(ctx, http.MethodPost, "/v1/adfilter/preview", struct {
		Content string `json:"content"`
	}{content}, &value)
	return value, err
}
