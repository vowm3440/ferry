package host

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"time"

	"ferry/internal/safefetch"
	"ferry/internal/spec"
)

const (
	fallbackDefaultInterval = 3 * time.Minute
	fallbackMinInterval     = 30 * time.Second
	fallbackDefaultURL      = safefetch.DefaultProbeURL
	fallbackRecoverStreak   = 2
)

type fallbackProbeFunc func(ctx context.Context, member, testURL string) bool
type fallbackSelectFunc func(ctx context.Context, groupID, member string) error

type fallbackState struct {
	groupID        string
	members        []string
	testURL        string
	interval       time.Duration
	sticky         bool
	activeIdx      int
	recoverStreaks map[int]int
}

func newFallbackState(group spec.Group) *fallbackState {
	interval := fallbackDefaultInterval
	if parsed, err := time.ParseDuration(group.Interval); err == nil && parsed > 0 {
		interval = parsed
	}
	if interval < fallbackMinInterval {
		interval = fallbackMinInterval
	}
	testURL := group.TestURL
	if testURL == "" {
		testURL = fallbackDefaultURL
	}
	return &fallbackState{
		groupID:        group.ID,
		members:        slices.Clone(group.Members),
		testURL:        testURL,
		interval:       interval,
		sticky:         group.StickyFallback,
		recoverStreaks: map[int]int{},
	}
}

func (f *fallbackState) step(ctx context.Context, probe fallbackProbeFunc, selectMember fallbackSelectFunc) {
	if len(f.members) < 2 || ctx.Err() != nil {
		return
	}
	if !probe(ctx, f.members[f.activeIdx], f.testURL) {
		f.failover(ctx, probe, selectMember)
		return
	}
	if f.activeIdx > 0 && !f.sticky {
		f.tryRecoverHigher(ctx, probe, selectMember)
	}
}

func (f *fallbackState) failover(ctx context.Context, probe fallbackProbeFunc, selectMember fallbackSelectFunc) {
	f.recoverStreaks[f.activeIdx] = 0
	for i, member := range f.members {
		if i == f.activeIdx || ctx.Err() != nil {
			continue
		}
		if probe(ctx, member, f.testURL) {
			if selectMember(ctx, f.groupID, member) == nil {
				f.activeIdx = i
				clear(f.recoverStreaks)
			}
			return
		}
	}
}

func (f *fallbackState) tryRecoverHigher(ctx context.Context, probe fallbackProbeFunc, selectMember fallbackSelectFunc) {
	for i := 0; i < f.activeIdx; i++ {
		if ctx.Err() != nil {
			return
		}
		if !probe(ctx, f.members[i], f.testURL) {
			f.recoverStreaks[i] = 0
			continue
		}
		f.recoverStreaks[i]++
		if f.recoverStreaks[i] >= fallbackRecoverStreak {
			if selectMember(ctx, f.groupID, f.members[i]) == nil {
				f.activeIdx = i
				clear(f.recoverStreaks)
			}
		}
		return
	}
}

func startFallbackSupervisors(ctx context.Context, inst *instance, groups []spec.Group) {
	for _, g := range groups {
		if g.Type != "fallback" || len(g.Members) == 0 {
			continue
		}
		// Override any stale cache.db selection so fallback always starts on Members[0].
		syncCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_ = inst.selectGroupMember(syncCtx, g.ID, g.Members[0])
		cancel()
		if len(g.Members) < 2 {
			continue
		}
		ctrl := newFallbackState(g)
		go runFallbackLoop(ctx, inst, ctrl)
	}
}

func runFallbackLoop(ctx context.Context, inst *instance, ctrl *fallbackState) {
	ticker := time.NewTicker(ctrl.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ctrl.step(ctx, inst.probeMemberHealthy, inst.selectGroupMember)
		}
	}
}

func (i *instance) selectGroupMember(ctx context.Context, groupID, member string) error {
	return i.request(ctx, http.MethodPut, "/proxies/"+url.PathEscape(groupID), map[string]string{"name": member}, nil)
}

func (i *instance) probeMemberHealthy(ctx context.Context, member, testURL string) bool {
	// A fallback's explicit DIRECT member remains the always-available
	// terminal choice. It needs no background request.
	if member == "__direct" {
		return safefetch.ValidProbeURL(testURL)
	}
	if i.box == nil || i.box.Outbound() == nil {
		return false
	}
	out, ok := i.box.Outbound().Outbound(member)
	probe, cancel := context.WithTimeout(ctx, latencyProbeMs*time.Millisecond)
	defer cancel()
	return ok && i.resolvers.Probe(probe, out, testURL)
}
