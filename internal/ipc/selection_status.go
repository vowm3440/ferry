package ipc

import (
	"context"
	"net/http"
)

type SelectionInspector interface {
	CurrentSelections(context.Context) (map[string]string, error)
}

func registerSelectionStatus(mux *http.ServeMux, backend Backend) {
	reader, ok := backend.(SelectionInspector)
	if !ok {
		return
	}
	mux.HandleFunc("GET /v1/selections", func(w http.ResponseWriter, r *http.Request) {
		selected, err := reader.CurrentSelections(r.Context())
		if err != nil {
			failureErr(w, err)
			return
		}
		writeJSON(w, 200, selected)
	})
}

func (c *Client) CurrentSelections(ctx context.Context) (map[string]string, error) {
	var selected map[string]string
	err := c.call(ctx, "GET", "/v1/selections", nil, &selected)
	return selected, err
}
