package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// The helper has not established the final SCM and protected-file state.
var ErrServiceOutcomeUnknown = errors.New("系统服务操作结果尚未确认，请重新检查服务状态")

type ServiceTransaction interface {
	Apply(context.Context) error
	Finish(commit bool) error
}

type serviceLifecycle interface {
	StartInstance(context.Context, json.RawMessage) (string, error)
	StopInstance(context.Context, string) error
}

type instanceIdentity struct {
	ID string `json:"coreInstanceId"`
}

func registerLifecycle(mux *http.ServeMux, b Backend, service bool) {
	startRoute := "POST /v1/start"
	if service {
		startRoute = "POST /v1/start-instance"
		registerExclusiveStart(mux, b)
	}
	mux.HandleFunc(startRoute, func(w http.ResponseWriter, r *http.Request) {
		var config json.RawMessage
		if !readJSON(w, r, &config) {
			return
		}
		if !service {
			complete(w, b.Start(r.Context(), config))
			return
		}
		backend, ok := b.(serviceLifecycle)
		if !ok {
			writeError(w, 503, "服务不支持实例校验")
			return
		}
		id, err := backend.StartInstance(r.Context(), config)
		if err != nil {
			failureErr(w, err)
			return
		}
		writeJSON(w, 200, instanceIdentity{id})
	})
	registerStop(mux, b, service)
}

func registerStop(mux *http.ServeMux, b Backend, service bool) {
	mux.HandleFunc("POST /v1/stop", func(w http.ResponseWriter, r *http.Request) {
		if !service {
			var empty struct{}
			if readJSON(w, r, &empty) {
				complete(w, b.Stop(r.Context()))
			}
			return
		}
		var expected instanceIdentity
		if !readJSON(w, r, &expected) {
			return
		}
		backend, ok := b.(serviceLifecycle)
		if !ok || expected.ID == "" {
			writeError(w, 409, "需要确认服务内核实例")
			return
		}
		if err := backend.StopInstance(r.Context(), expected.ID); err != nil {
			failureErr(w, err)
			return
		}
		writeJSON(w, 200, expected)
	})
}

func registerExclusiveStart(mux *http.ServeMux, b Backend) {
	backend, ok := b.(interface {
		ReserveStart(context.Context) (string, error)
		StartReserved(context.Context, json.RawMessage, string) (string, error)
		CancelStart(context.Context, string) error
	})
	if !ok {
		return
	}
	mux.HandleFunc("POST /v1/reserve-start", func(w http.ResponseWriter, r *http.Request) {
		var empty struct{}
		if !readJSON(w, r, &empty) {
			return
		}
		id, err := backend.ReserveStart(r.Context())
		replyIdentity(w, id, err)
	})
	mux.HandleFunc("POST /v1/start-if-idle/{claim}", func(w http.ResponseWriter, r *http.Request) {
		var config json.RawMessage
		if !readJSON(w, r, &config) {
			return
		}
		id, err := backend.StartReserved(r.Context(), config, r.PathValue("claim"))
		replyIdentity(w, id, err)
	})
	mux.HandleFunc("POST /v1/cancel-start", func(w http.ResponseWriter, r *http.Request) {
		var claim instanceIdentity
		if !readJSON(w, r, &claim) {
			return
		}
		replyIdentity(w, claim.ID, backend.CancelStart(r.Context(), claim.ID))
	})
}

func replyIdentity(w http.ResponseWriter, id string, err error) {
	if err != nil {
		failureErr(w, err)
		return
	}
	writeJSON(w, 200, instanceIdentity{id})
}
