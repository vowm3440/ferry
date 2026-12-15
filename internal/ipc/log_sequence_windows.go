//go:build windows

package ipc

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"ferry/internal/telemetry"
)

var errLogSource = errors.New("日志来源已更换，请重新读取")

// A ring keeps its native sequence across reconnects. Only a transport switch
// or a new ring receives a fresh range in the GUI's monotonic cursor space.
type logOrigin struct {
	id  string
	ack int64 // last cursor confirmed by the consumer, in the native namespace
}

type logSequence struct {
	mu                sync.Mutex
	origins           [2]logOrigin // user process and service, respectively
	side              int
	source            string
	generation        uint64
	base, floor, high int64
}

func (s *logSequence) read(ctx context.Context, client *Client, side int, q telemetry.LogPageRequest, current func() bool) (telemetry.LogPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	same := side == s.side && (q.Source == s.source || q.Source == "")
	if !current() || q.Through > 0 && (!same || client == nil || q.Through <= s.base || q.Source == "") {
		return telemetry.LogPage{}, errLogSource
	}
	if q.Through == 0 && (q.Source == s.source || q.Source == "") && q.After <= s.high {
		old := &s.origins[s.side]
		old.ack = max(old.ack, q.After-s.base)
	}
	if client == nil {
		return telemetry.LogPage{Entries: []telemetry.LogEntry{}}, nil
	}
	request := q
	request.Source = s.origins[side].id
	request.After = s.origins[side].ack
	if same {
		request.After = max(s.floor, q.After-s.base)
	}
	if q.Through != 0 {
		request.Through -= s.base
	}
	page, err := client.LogPage(ctx, request)
	if err != nil {
		return telemetry.LogPage{}, err
	}
	if !current() || page.Source == "" || q.Through > 0 && page.Source != request.Source {
		return telemetry.LogPage{}, errLogSource
	}
	return s.translate(side, page), nil
}

func (s *logSequence) translate(side int, p telemetry.LogPage) telemetry.LogPage {
	origin := &s.origins[side]
	if origin.id != p.Source || s.side != side {
		if origin.id != p.Source {
			*origin = logOrigin{id: p.Source}
		}
		s.floor = origin.ack
		s.base = s.high - s.floor
		s.side = side
		s.generation++
		s.source = p.Source + "/" + strconv.FormatUint(s.generation, 10)
	}
	p.Source = s.source
	p.Oldest = max(s.floor+1, p.Oldest) + s.base
	p.High += s.base
	s.high = max(s.high, p.High)
	for i := range p.Entries {
		p.Entries[i].Seq += s.base
	}
	return p
}

func (p *Process) LogPage(ctx context.Context, q telemetry.LogPageRequest) (telemetry.LogPage, error) {
	client := p.currentClient()
	return p.logs.read(ctx, client, 0, q, func() bool { return p.currentClient() == client })
}

func (r *Router) LogPage(ctx context.Context, q telemetry.LogPageRequest) (telemetry.LogPage, error) {
	if svc := r.serviceClient(false); svc != nil {
		page, err := r.logs.read(ctx, svc, 1, q, func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.service == svc && !r.userActive && !r.maintaining.Load()
		})
		if err != nil {
			r.invalidateServiceCheck()
		}
		return page, err
	}
	client := r.process.currentClient()
	return r.logs.read(ctx, client, 0, q, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		local := !r.startUnsettled && !r.svcActive && !r.svcOwned && (r.userActive || r.service == nil && !r.probeUncertain)
		return local && !r.maintaining.Load() && r.process.currentClient() == client
	})
}
