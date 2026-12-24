package app

import (
	"context"
	"errors"
	"net/http"
	"time"

	"ferry/internal/convert"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

func (s *Subs) Update(ctx context.Context, id string) (err error) {
	s.session.mu.Lock()
	state, revision := s.session.snapshot(), s.session.revision
	i := savedSubIndex(state, id)
	if i < 0 || state.Subs[i].URL == "" {
		s.session.mu.Unlock()
		return errors.New("订阅不存在或没有可更新的地址")
	}
	s.session.subs[i].view.Status = "updating"
	s.session.mu.Unlock()
	defer func() {
		if err != nil {
			s.updateError(id, err)
		}
	}()
	s.progress(id, "fetch", "")
	ua := effectiveSubUA(state.Subs[i].CustomUA, state.Settings.SubscriptionUA)
	body, headers, err := s.session.downloadSubscription(ctx, state.Subs[i].URL, ua, state.Settings.GitHubMirror)
	if err != nil {
		return err
	}
	s.progress(id, "parse", "")
	rawBody := string(body)
	parsed, err := convert.ParseText(rawBody)
	if err != nil {
		return err
	}
	s.progress(id, "apply", "")
	if err = s.applyUpdate(ctx, id, revision, rawBody, parsed, headers); err != nil {
		return err
	}
	s.progress(id, "done", "")
	return nil
}

func (s *Subs) applyUpdate(ctx context.Context, id string, revision uint64, rawBody string, parsed convert.Result, headers http.Header) error {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	if revision != s.session.revision {
		return errors.New("下载期间配置已变更，请重新更新订阅")
	}
	next := s.session.declaredSnapshot()
	i := savedSubIndex(next, id)
	if i < 0 {
		return errors.New("订阅已删除")
	}
	sub := &next.Subs[i]
	reserved := reservedSourceIDs(next, id)
	// An overlapping legacy occurrence stays in this source snapshot. Its
	// shadow marker keeps the active sibling in sole control of that node.
	for _, nodeID := range sub.ShadowedNodeIDs {
		delete(reserved, nodeID)
	}
	fresh, groups, skipped := uniqueSourceObjects(parsed, reserved)
	if len(fresh) == 0 && len(parsed.Nodes) == 0 {
		return noNodesError(skipped)
	}
	_, filtered, err := applySubFilter(fresh, sub.Filter)
	if err != nil {
		return err
	}
	updateSource(&next, sub, fresh, groups)
	if !validSourceFragment(*sub) {
		return errReferences
	}
	ua := effectiveSubUA(sub.CustomUA, next.Settings.SubscriptionUA)
	view := subscriptionMetadata(headers, sub.URL, ua, sub.View.AutoUpdate, sub.View.IntervalHours)
	applyDetectedUsage(&view, rawBody, fresh)
	view.ID, view.Name, view.NodeCount, view.GroupCount = id, sub.View.Name, len(sub.NodeIDs), len(sub.GroupIDs)
	view.Warnings = mergeSubWarnings(view.Warnings, parsed.Warnings)
	view.Skipped, view.Filter = append(skipped, filtered...), sub.Filter
	view.LastUpdatedAt, view.Status = time.Now().UnixMilli(), "ok"
	sub.View = view
	syncDynamicGroups(&next)
	return s.session.reconfigureDeclared(ctx, next)
}

func (s *Subs) updateError(id string, err error) {
	s.session.mu.Lock()
	for i := range s.session.subs {
		if s.session.subs[i].view.ID == id {
			s.session.subs[i].view.Status, s.session.subs[i].view.Error = "error", err.Error()
		}
	}
	s.session.mu.Unlock()
	s.progress(id, "error", err.Error())
}

func (s *Subs) UpdateAll(ctx context.Context) error {
	s.session.mu.Lock()
	var ids []string
	for _, sub := range s.session.subs {
		if sub.url != "" {
			ids = append(ids, sub.view.ID)
		}
	}
	s.session.mu.Unlock()
	var failures []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return errors.New("订阅更新已取消")
		}
		if err := s.Update(ctx, id); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

const initialRuleSetSyncDelay = 45 * time.Second

type ruleSetRetry struct {
	at    time.Time
	delay time.Duration
}

func (s *Session) RunBackground(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	initialRuleSetTimer := time.NewTimer(initialRuleSetSyncDelay)
	defer initialRuleSetTimer.Stop()
	s.Subs().updateDue(ctx, time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case <-initialRuleSetTimer.C:
			s.syncRuleSetsIfDue(ctx, time.Now())
		case <-ticker.C:
			now := time.Now()
			s.Subs().updateDue(ctx, now)
			s.syncRuleSetsIfDue(ctx, now)
		}
	}
}

func (s *Session) syncRuleSetsIfDue(ctx context.Context, now time.Time) {
	s.mu.Lock()
	retrying, seeded := s.ruleSetRetry.at.After(now), s.ruleSetSyncSeeded
	s.mu.Unlock()
	if retrying {
		return
	}
	if !seeded {
		if _, err := s.RuleSets().List(ctx, false); err != nil {
			return
		}
	}
	s.mu.Lock()
	ids, gen := s.dueRuleSetsLocked(now), s.ruleSetSyncGen
	s.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	err := s.RuleSets().update(ctx, ids)
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.ruleSetSyncGen {
		return
	}
	if err != nil {
		s.advanceRuleSetRetry(now)
		return
	}
	s.ruleSetRetry = ruleSetRetry{}
	for _, id := range ids {
		if spec.ValidRuleSetID(id) {
			s.lastRuleSetSync = now.UnixMilli()
		} else {
			s.customSetSync[id] = now.UnixMilli()
		}
	}
	s.ruleSetSyncGen++
}

func (s *Session) advanceRuleSetRetry(now time.Time) {
	if s.ruleSetRetry.delay == 0 {
		s.ruleSetRetry.delay = 2 * time.Minute
	} else {
		s.ruleSetRetry.delay = min(2*s.ruleSetRetry.delay, 30*time.Minute)
	}
	s.ruleSetRetry.at = now.Add(s.ruleSetRetry.delay)
}

func (s *Session) invalidateRuleSetSyncLocked() {
	s.ruleSetSyncGen++
	s.ruleSetSyncSeeded = false
	s.ruleSetRetry = ruleSetRetry{}
	s.lastRuleSetSync, s.customSetSync = 0, nil
}

// A successful scan is authoritative even for an empty or bundled-only catalogue.
func (s *Session) seedRuleSetSync(gen uint64, items []telemetry.RuleSetInfo, refresh bool) {
	var oldest int64
	ready := 0
	custom := make(map[string]int64)
	for _, it := range items {
		if it.Status != "ready" || it.UpdatedAt <= 0 {
			continue
		}
		if it.Custom {
			custom[it.ID] = it.UpdatedAt
			continue
		}
		ready++
		if oldest == 0 || it.UpdatedAt < oldest {
			oldest = it.UpdatedAt
		}
	}
	if ready != len(spec.RuleSetCatalogIDs()) {
		oldest = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.ruleSetSyncGen || (s.ruleSetSyncSeeded && !refresh) {
		return
	}
	s.lastRuleSetSync, s.customSetSync = oldest, custom
	s.ruleSetSyncSeeded = true
	// A refresh may observe a batch in progress. Its completion still owns the
	// final timestamps until definitions change or another update succeeds.
}

func (s *Session) dueRuleSetsLocked(now time.Time) []string {
	if !s.ruleSetSyncSeeded {
		return nil
	}
	globalHours := s.settings.RuleSetUpdateHours
	if globalHours <= 0 {
		globalHours = 24
	}
	var due []string
	if s.settings.RuleSetAutoUpdate && isDue(s.lastRuleSetSync, globalHours, now) {
		due = append(due, spec.RuleSetCatalogIDs()...)
	}
	for _, rs := range s.config.RuleSetDefinitions() {
		if !rs.AutoUpdate {
			continue
		}
		hours := rs.UpdateHours
		if hours <= 0 {
			hours = globalHours
		}
		if isDue(s.customSetSync[rs.ID], hours, now) {
			due = append(due, rs.ID)
		}
	}
	return due
}

func isDue(lastMs int64, hours int, now time.Time) bool {
	return lastMs == 0 || now.Sub(time.UnixMilli(lastMs)) >= time.Duration(hours)*time.Hour
}

func (s *Subs) updateDue(ctx context.Context, now time.Time) {
	s.session.mu.Lock()
	var ids []string
	for _, sub := range s.session.subs {
		if sub.url != "" && sub.view.AutoUpdate && sub.view.IntervalHours > 0 && now.Sub(time.UnixMilli(sub.view.LastUpdatedAt)) >= time.Duration(sub.view.IntervalHours)*time.Hour {
			ids = append(ids, sub.view.ID)
		}
	}
	s.session.mu.Unlock()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		// Update emits a redacted error event and retains the last usable nodes.
		_ = s.Update(ctx, id)
	}
}
