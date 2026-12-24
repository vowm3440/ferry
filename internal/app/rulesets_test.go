package app

import (
	"context"
	"errors"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"testing"
	"time"
)

type catalogueRemote struct {
	remoteFixture
	updated []string
}

func (r *catalogueRemote) RuleSetList(context.Context) ([]telemetry.RuleSetInfo, error) {
	return []telemetry.RuleSetInfo{{ID: "geosite-cn", Status: "ready"}}, nil
}
func (r *catalogueRemote) RuleSetUpdate(_ context.Context, id string) error {
	r.updated = append(r.updated, id)
	return nil
}

func TestRuleSetBatchValidatesAllIDsBeforeMutations(t *testing.T) {
	s, _ := emptySession()
	r := &catalogueRemote{}
	s.remote = r
	ctx := context.Background()
	if err := s.RuleSets().Update(ctx, []string{"geosite-cn", "../escape"}); err == nil {
		t.Fatal("invalid catalogue ID accepted")
	}
	if len(r.updated) != 0 {
		t.Fatal("valid prefix was updated before full batch validation")
	}
	if err := s.RuleSets().Update(ctx, []string{"geosite-cn", "geosite-cn"}); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := s.RuleSets().Update(ctx, []string{"geosite-cn", "geoip-cn"}); err != nil {
		t.Fatal(err)
	}
	if len(r.updated) != 2 {
		t.Fatal("valid batch not forwarded")
	}
}

func TestSyncRuleSetsIfDueUsesRuleSetManager(t *testing.T) {
	s, _ := emptySession()
	r := &catalogueRemote{}
	s.remote = r
	s.settings.RuleSetAutoUpdate = true
	now := time.Now()
	s.syncRuleSetsIfDue(context.Background(), now)
	if len(r.updated) != len(spec.RuleSetCatalogIDs()) {
		t.Fatalf("expected all catalog rule sets updated, got %d (%v)", len(r.updated), r.updated)
	}
	s.syncRuleSetsIfDue(context.Background(), now.Add(time.Hour))
	if len(r.updated) != len(spec.RuleSetCatalogIDs()) {
		t.Fatalf("expected 24h cooldown to skip duplicate sync, got %d", len(r.updated))
	}
}

type failingCatalogueRemote struct {
	catalogueRemote
	err error
}

func (r *failingCatalogueRemote) RuleSetUpdate(_ context.Context, id string) error {
	r.updated = append(r.updated, id)
	return r.err
}

func TestRuleSetBackgroundSyncUsesExponentialFailureBackoff(t *testing.T) {
	s, _ := emptySession()
	r := &failingCatalogueRemote{err: errors.New("offline")}
	s.remote = r
	s.settings.RuleSetAutoUpdate = true
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.syncRuleSetsIfDue(context.Background(), now)
	if len(r.updated) != 1 {
		t.Fatalf("first failed update count = %d, want 1", len(r.updated))
	}
	retryAt := now
	for _, delay := range []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		retryAt = retryAt.Add(delay)
		before := len(r.updated)
		s.syncRuleSetsIfDue(context.Background(), retryAt.Add(-time.Second))
		if len(r.updated) != before {
			t.Fatalf("retried before backoff %v elapsed", delay)
		}
		s.syncRuleSetsIfDue(context.Background(), retryAt)
		if len(r.updated) != before+1 {
			t.Fatalf("did not retry after backoff %v", delay)
		}
	}
	if s.ruleSetRetry.delay != 30*time.Minute || !s.ruleSetRetry.at.Equal(retryAt.Add(30*time.Minute)) {
		t.Fatalf("next retry state = %v at %v, want 30m at %v", s.ruleSetRetry.delay, s.ruleSetRetry.at, retryAt.Add(30*time.Minute))
	}
}

func TestManualRuleSetUpdateClearsFailureBackoff(t *testing.T) {
	s, _ := emptySession()
	r := &failingCatalogueRemote{err: errors.New("offline")}
	s.remote = r
	s.settings.RuleSetAutoUpdate = true
	now := time.Now()
	s.syncRuleSetsIfDue(context.Background(), now)
	if len(r.updated) != 1 {
		t.Fatalf("initial failure count = %d, want 1", len(r.updated))
	}
	r.err = nil
	if err := s.RuleSets().Update(context.Background(), []string{"geosite-cn"}); err != nil {
		t.Fatal(err)
	}
	s.syncRuleSetsIfDue(context.Background(), now.Add(time.Minute))
	if len(r.updated) != 2+len(spec.RuleSetCatalogIDs()) {
		t.Fatalf("manual update did not clear the background retry delay, calls = %d", len(r.updated))
	}
}
