package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

type syncCatalogue struct {
	customRuleSetRemote
	lists        int
	err          error
	items        []telemetry.RuleSetInfo
	duringList   func()
	duringUpdate func()
}

func (r *syncCatalogue) RuleSetUpdate(ctx context.Context, id string) error {
	if r.duringUpdate != nil {
		r.duringUpdate()
	}
	return r.catalogueRemote.RuleSetUpdate(ctx, id)
}

func TestFailedManualUpdatePreservesBackgroundBackoff(t *testing.T) {
	r := &failingCatalogueRemote{err: errors.New("offline")}
	s := NewSession(r)
	s.settings.RuleSetAutoUpdate = true
	now := time.Now()
	s.syncRuleSetsIfDue(t.Context(), now)
	if err := s.RuleSets().Update(t.Context(), []string{"geosite-cn"}); err == nil {
		t.Fatal("unexpected manual update success")
	}
	s.syncRuleSetsIfDue(t.Context(), now.Add(time.Minute))
	if len(r.updated) != 2 {
		t.Fatalf("failed manual attempt caused an early background retry: %v", r.updated)
	}
}

func TestChangedRuleSetDefinitionDoesNotInheritBackoff(t *testing.T) {
	r := &failingCatalogueRemote{err: errors.New("offline")}
	s := NewSession(r)
	s.settings.RuleSetAutoUpdate = false
	rs := spec.RuleSet{ID: "custom", Name: "Custom", URL: "https://example.com/one.srs", AutoUpdate: true}
	if _, err := s.RuleSets().Save(t.Context(), rs); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.syncRuleSetsIfDue(t.Context(), now)
	rs.URL = "https://example.com/two.srs"
	if _, err := s.RuleSets().Save(t.Context(), rs); err != nil {
		t.Fatal(err)
	}
	r.err = nil
	s.syncRuleSetsIfDue(t.Context(), now.Add(time.Minute))
	if len(r.updated) != 2 || r.updated[1] != rs.ID {
		t.Fatalf("new source was held back by old failure: %v", r.updated)
	}
}

func TestRuleSetRefreshDuringUpdateKeepsCooldown(t *testing.T) {
	r := &syncCatalogue{}
	s := NewSession(r)
	s.settings.RuleSetAutoUpdate = true
	r.duringUpdate = func() {
		r.duringUpdate = nil
		r.items = []telemetry.RuleSetInfo{{ID: "geosite-cn", Status: "updating"}}
		if _, err := s.RuleSets().List(t.Context(), true); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	s.syncRuleSetsIfDue(t.Context(), now)
	s.syncRuleSetsIfDue(t.Context(), now.Add(time.Minute))
	if len(r.updated) != len(spec.RuleSetCatalogIDs()) {
		t.Fatalf("successful batch repeated: %v", r.updated)
	}
}

func (r *syncCatalogue) RuleSetList(context.Context) ([]telemetry.RuleSetInfo, error) {
	r.lists++
	if r.duringList != nil {
		r.duringList()
	}
	return r.items, r.err
}

func TestRuleSetSyncSeedsOnlyOnceAfterSuccessfulScan(t *testing.T) {
	r := &syncCatalogue{err: errors.New("not ready")}
	s := NewSession(r)
	s.settings.RuleSetAutoUpdate = false
	now := time.Now()
	s.syncRuleSetsIfDue(t.Context(), now)
	r.err = nil
	for i := 1; i <= 4; i++ {
		s.syncRuleSetsIfDue(t.Context(), now.Add(time.Duration(i)*time.Minute))
	}
	if r.lists != 2 {
		t.Fatalf("empty catalogue scanned %d times, want 2 including retry", r.lists)
	}
	rs := spec.RuleSet{ID: "private-feed", Name: "Private", URL: "https://example.com/private.srs", AutoUpdate: true}
	if _, err := s.RuleSets().Save(t.Context(), rs); err != nil {
		t.Fatal(err)
	}
	r.items = []telemetry.RuleSetInfo{{ID: rs.ID, Custom: true, Status: "ready", UpdatedAt: now.UnixMilli()}}
	s.syncRuleSetsIfDue(t.Context(), now.Add(time.Hour))
	if r.lists != 3 || len(r.updated) != 0 {
		t.Fatalf("saved definition: %d scans, updates %v", r.lists, r.updated)
	}
	if err := s.RuleSets().Remove(t.Context(), rs.ID); err != nil {
		t.Fatal(err)
	}
	r.items = nil
	s.syncRuleSetsIfDue(t.Context(), now.Add(2*time.Hour))
	s.syncRuleSetsIfDue(t.Context(), now.Add(3*time.Hour))
	if r.lists != 4 || len(s.customSetSync) != 0 {
		t.Fatalf("removed definition: %d scans, timestamps %v", r.lists, s.customSetSync)
	}
}

func TestRuleSetRefreshAndManualUpdateReuseDiskTimestamps(t *testing.T) {
	now := time.Now()
	r := &syncCatalogue{}
	s := NewSession(r)
	s.settings.RuleSetAutoUpdate = true
	for _, id := range spec.RuleSetCatalogIDs() {
		r.items = append(r.items, telemetry.RuleSetInfo{ID: id, Status: "ready", UpdatedAt: now.UnixMilli()})
	}
	if _, err := s.RuleSets().List(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	s.syncRuleSetsIfDue(t.Context(), now.Add(time.Hour))
	if r.lists != 1 || len(r.updated) != 0 {
		t.Fatalf("refresh repeated: scans=%d updates=%v", r.lists, r.updated)
	}
	if err := s.RuleSets().Update(t.Context(), spec.RuleSetCatalogIDs()); err != nil {
		t.Fatal(err)
	}
	for i := range r.items {
		r.items[i].UpdatedAt = now.Add(23 * time.Hour).UnixMilli()
	}
	s.syncRuleSetsIfDue(t.Context(), now.Add(25*time.Hour))
	s.syncRuleSetsIfDue(t.Context(), now.Add(26*time.Hour))
	if r.lists != 2 || len(r.updated) != len(r.items) {
		t.Fatalf("manual update: scans=%d updates=%v", r.lists, r.updated)
	}
}

func TestRuleSetSyncRescansOnceAfterServiceUninstall(t *testing.T) {
	now := time.Now()
	r := &syncCatalogue{}
	s := NewSession(r)
	s.SetServiceController(&fakeServiceController{installed: true, running: true})
	s.settings.RuleSetAutoUpdate = true
	ids := spec.RuleSetCatalogIDs()
	for _, id := range ids {
		r.items = append(r.items, telemetry.RuleSetInfo{ID: id, Status: "ready", UpdatedAt: now.UnixMilli()})
	}
	s.syncRuleSetsIfDue(t.Context(), now)
	if r.lists != 1 || len(r.updated) != 0 {
		t.Fatalf("service catalogue: scans=%d updates=%v", r.lists, r.updated)
	}
	if err := s.System().UninstallService(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.items = nil // The user directory is empty.
	s.syncRuleSetsIfDue(t.Context(), now.Add(time.Minute))
	s.syncRuleSetsIfDue(t.Context(), now.Add(2*time.Minute))
	if r.lists != 2 || len(r.updated) != len(ids) {
		t.Fatalf("user catalogue: scans=%d updates=%v", r.lists, r.updated)
	}
}

func TestRuleSetScanDiscardedIfDefinitionsChange(t *testing.T) {
	r := &syncCatalogue{}
	s := NewSession(r)
	s.settings.RuleSetAutoUpdate = false
	r.duringList = func() {
		r.duringList = nil
		_, err := s.RuleSets().Save(t.Context(), spec.RuleSet{ID: "custom", Name: "Custom", URL: "https://example.com/rules.srs"})
		if err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		s.syncRuleSetsIfDue(t.Context(), time.Now())
	}
	if r.lists != 2 {
		t.Fatalf("scans=%d, want one extra scan after a concurrent change", r.lists)
	}
}
