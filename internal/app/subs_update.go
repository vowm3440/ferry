package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"ferry/internal/convert"
	"ferry/internal/ipc"
	"ferry/internal/spec"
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
	proxyURL := s.session.runningProxyURL(ctx)
	body, headers, err := fetchSubscriptionWithOptions(ctx, state.Subs[i].URL, ua, proxyURL, state.Settings.GitHubMirror)
	if err != nil {
		return err
	}
	s.progress(id, "parse", "")
	parsed, err := convert.ParseText(string(body))
	if err != nil {
		return err
	}
	s.progress(id, "apply", "")
	if err = s.applyUpdate(ctx, id, revision, string(body), parsed, headers); err != nil {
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
	next := s.session.snapshot()
	i := savedSubIndex(next, id)
	if i < 0 {
		return errors.New("订阅已删除")
	}
	sub := next.Subs[i]
	oldNodes := slices.Clone(next.Config.Nodes)
	other := slices.DeleteFunc(slices.Clone(next.Config.Nodes), func(node spec.Node) bool { return slices.Contains(sub.NodeIDs, node.ID) })
	rawFresh, baseSkipped := withoutExisting(parsed, other)
	fresh, filterSkipped, err := applySubFilter(rawFresh, sub.Filter)
	if err != nil {
		return err
	}
	skipped := append(baseSkipped, filterSkipped...)
	if len(fresh) == 0 {
		return noNodesError(skipped)
	}
	idMap, carried := buildNodeMigrationMap(oldNodes, sub.RawNodes, sub.NodeIDs, rawFresh, fresh)
	next.Config.Nodes = append(other, fresh...)
	next.Config.Groups = slices.DeleteFunc(slices.Clone(next.Config.Groups), func(group spec.Group) bool { return slices.Contains(sub.GroupIDs, group.ID) })
	groupIDs := mergeImportedGroups(&next.Config, parsed.Groups)
	healWarnings := migrateSubscriptionRefs(&next, sub.NodeIDs, fresh, idMap, carried)
	ua := effectiveSubUA(sub.CustomUA, next.Settings.SubscriptionUA)
	view := subscriptionMetadata(headers, sub.URL, ua, sub.View.AutoUpdate, sub.View.IntervalHours)
	applyDetectedUsage(&view, rawBody, rawFresh)
	view.ID, view.Name, view.NodeCount, view.GroupCount = id, sub.View.Name, len(fresh), len(groupIDs)
	view.Warnings = mergeSubWarnings(mergeSubWarnings(view.Warnings, parsed.Warnings), healWarnings)
	view.Skipped, view.Filter = skipped, sub.Filter
	view.LastUpdatedAt, view.Status = time.Now().UnixMilli(), "ok"
	next.Subs[i] = savedSubscription{
		View: view, NodeIDs: nodeIDs(fresh), RawNodes: cloneSpecNodes(rawFresh),
		GroupIDs: groupIDs, URL: sub.URL, CustomUA: sub.CustomUA, Filter: sub.Filter,
	}
	syncDynamicGroups(&next)
	if err := validateImportedConfig(next.Config); err != nil {
		return err
	}
	return s.session.reconfigure(ctx, next)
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
	s.seedRuleSetSyncFromDisk(ctx)
	dueIDs, prevBuiltin, prevCustom := s.collectDueRuleSets(now)
	if len(dueIDs) == 0 {
		return
	}
	if err := s.RuleSets().Update(ctx, dueIDs); err != nil {
		s.mu.Lock()
		s.lastRuleSetSync = prevBuiltin
		s.customSetSync = prevCustom
		s.mu.Unlock()
	}
}

func (s *Session) seedRuleSetSyncFromDisk(ctx context.Context) {
	s.mu.Lock()
	needsSeed := s.lastRuleSetSync == 0 || len(s.customSetSync) == 0
	manager, ok := s.remote.(ipc.RuleSetManager)
	s.mu.Unlock()
	if !needsSeed || !ok {
		return
	}
	items, err := manager.RuleSetList(ctx)
	if err != nil {
		return
	}
	var oldestBuiltin int64
	builtinReady := 0
	builtinTotal := len(spec.RuleSetCatalogIDs())
	customUpdated := map[string]int64{}
	for _, it := range items {
		if it.Status != "ready" || it.UpdatedAt <= 0 {
			continue
		}
		if it.Custom {
			customUpdated[it.ID] = it.UpdatedAt
			continue
		}
		builtinReady++
		if oldestBuiltin == 0 || it.UpdatedAt < oldestBuiltin {
			oldestBuiltin = it.UpdatedAt
		}
	}
	s.mu.Lock()
	if s.lastRuleSetSync == 0 && builtinReady == builtinTotal && oldestBuiltin > 0 {
		s.lastRuleSetSync = oldestBuiltin
	}
	if s.customSetSync == nil {
		s.customSetSync = map[string]int64{}
	}
	for id, ts := range customUpdated {
		if s.customSetSync[id] == 0 {
			s.customSetSync[id] = ts
		}
	}
	s.mu.Unlock()
}

func (s *Session) collectDueRuleSets(now time.Time) ([]string, int64, map[string]int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.remote.(ipc.RuleSetManager); !ok {
		return nil, 0, nil
	}
	prevBuiltin := s.lastRuleSetSync
	prevCustom := cloneSyncMap(s.customSetSync)
	globalHours := s.settings.RuleSetUpdateHours
	if globalHours <= 0 {
		globalHours = 24
	}
	var due []string
	if s.settings.RuleSetAutoUpdate && isDue(s.lastRuleSetSync, globalHours, now) {
		s.lastRuleSetSync = now.UnixMilli()
		due = append(due, spec.RuleSetCatalogIDs()...)
	}
	if s.customSetSync == nil {
		s.customSetSync = map[string]int64{}
	}
	for _, rs := range s.config.RuleSets {
		if !rs.AutoUpdate {
			continue
		}
		hours := rs.UpdateHours
		if hours <= 0 {
			hours = globalHours
		}
		if isDue(s.customSetSync[rs.ID], hours, now) {
			s.customSetSync[rs.ID] = now.UnixMilli()
			due = append(due, rs.ID)
		}
	}
	return due, prevBuiltin, prevCustom
}

func isDue(lastMs int64, hours int, now time.Time) bool {
	return lastMs == 0 || now.Sub(time.UnixMilli(lastMs)) >= time.Duration(hours)*time.Hour
}

func cloneSyncMap(src map[string]int64) map[string]int64 {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]int64, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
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
