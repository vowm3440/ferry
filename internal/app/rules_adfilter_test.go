package app

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

type adFilteringRemote struct {
	remoteFixture
	synced      []spec.RuleSet
	syncErr     error
	snapshot    telemetry.AdFilterSnapshot
	snapshotErr error
}

func (r *adFilteringRemote) RuleSetSync(_ context.Context, sets []spec.RuleSet) error {
	r.synced = append([]spec.RuleSet(nil), sets...)
	return r.syncErr
}

func (*adFilteringRemote) RuleSetDelete(context.Context, string) error { return nil }

func (r *adFilteringRemote) AdFilterSnapshot(context.Context) (telemetry.AdFilterSnapshot, error) {
	return r.snapshot, r.snapshotErr
}

func TestGetAdFilteringNormalizesLegacyAndClonesValues(t *testing.T) {
	session, _ := emptySession()
	got, err := session.Rules().GetAdFiltering(context.Background())
	if err != nil || got.Mode != "off" || got.Categories == nil {
		t.Fatalf("unconfigured result = %+v, err=%v", got, err)
	}
	session.config.AdFiltering = &spec.AdFilteringConfig{Mode: "basic", AllowDomains: []string{"ADS.Example."}}
	got, err = session.Rules().GetAdFiltering(context.Background())
	if err != nil || !reflect.DeepEqual(got.Categories, []string{"ads"}) || got.AllowDomains[0] != "ads.example" {
		t.Fatalf("normalized result = %+v, err=%v", got, err)
	}
	got.AllowDomains[0] = "mutated.example"
	if session.config.AdFiltering.AllowDomains[0] != "ADS.Example." {
		t.Fatal("returned config aliases session state")
	}
}

func TestSaveAdFilteringPreservesRunSpecSyncsListsAndEmitsApplied(t *testing.T) {
	session, base := configured(t)
	remote := &adFilteringRemote{remoteFixture: *base}
	session.remote = remote
	session.config.Route.BlockQUIC = true
	session.config.DNS.Hosts = []spec.HostEntry{{Domain: "keep.example", IPs: []string{"192.0.2.1"}}}
	session.config.Inbound.Tun.Enabled = true
	var events []string
	session.SetEmitter(func(name string, _ any) { events = append(events, name) })
	input := spec.AdFilteringConfig{Mode: "basic", CustomLists: []spec.AdFilterList{{ID: "private-ads", Name: "Private ads", URL: "https://example.com/ads.txt", Enabled: true}}}
	got, err := session.Rules().SaveAdFiltering(context.Background(), input)
	if err != nil || got.Mode != "basic" || !reflect.DeepEqual(got.Categories, []string{"ads"}) {
		t.Fatalf("saved config = %+v, err=%v", got, err)
	}
	if !session.config.Route.BlockQUIC || !session.config.Inbound.Tun.Enabled || session.config.DNS.Hosts[0].Domain != "keep.example" {
		t.Fatal("saving ad filtering replaced unrelated RunSpec fields")
	}
	if len(remote.synced) != 1 || remote.synced[0].ID != "private-ads" || remote.synced[0].URL != input.CustomLists[0].URL {
		t.Fatalf("custom lists not synchronized: saved=%+v synced=%+v definitions=%+v", session.config.AdFiltering, remote.synced, session.config.RuleSetDefinitions())
	}
	if !reflect.DeepEqual(events, []string{"rules:applied"}) {
		t.Fatalf("events = %v", events)
	}
}

func TestAllowAndRemoveAdDomainNormalizeDeduplicateAndApply(t *testing.T) {
	session, _ := emptySession()
	rules := session.Rules()
	for range 2 {
		if _, err := rules.AllowAdDomain(context.Background(), " Ads.Example. "); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := rules.GetAdFiltering(context.Background())
	if !reflect.DeepEqual(got.AllowDomains, []string{"ads.example"}) {
		t.Fatalf("allow list = %v", got.AllowDomains)
	}
	got, err := rules.RemoveAllowAdDomain(context.Background(), "ADS.EXAMPLE")
	if err != nil || len(got.AllowDomains) != 0 {
		t.Fatalf("removed config = %+v err=%v", got, err)
	}
	if _, err := rules.AllowAdDomain(context.Background(), "127.0.0.1"); err == nil {
		t.Fatal("IP address accepted as an allow domain")
	}
}

func TestPreviewAndImportAdListMergeOrReplaceDomains(t *testing.T) {
	session, _ := emptySession()
	session.config.AdFiltering = &spec.AdFilteringConfig{Mode: "optimal", AllowDomains: []string{"old-allow.example"}, CustomBlockDomains: []string{"old-block.example"}}
	text := "||ads.example^\n@@||safe.ads.example^$document\n##.banner\n||path.example/file.js\n"
	preview, err := session.Rules().PreviewAdList(context.Background(), text)
	if err != nil || preview.BlockImported != 1 || preview.AllowImported != 1 || preview.Ignored != 2 || !reflect.DeepEqual(preview.BlockDomains, []string{"ads.example"}) || !reflect.DeepEqual(preview.AllowDomains, []string{"safe.ads.example"}) {
		t.Fatalf("preview = %+v, err=%v", preview, err)
	}
	result, err := session.Rules().ImportAdList(context.Background(), text, false)
	if err != nil || result.BlockImported != 1 || result.AllowImported != 1 {
		t.Fatalf("merge result = %+v, err=%v", result, err)
	}
	got, _ := session.Rules().GetAdFiltering(context.Background())
	if !reflect.DeepEqual(got.CustomBlockDomains, []string{"old-block.example", "ads.example"}) || !reflect.DeepEqual(got.AllowDomains, []string{"old-allow.example", "safe.ads.example"}) {
		t.Fatalf("merged config = %+v", got)
	}
	if _, err := session.Rules().ImportAdList(context.Background(), text, true); err != nil {
		t.Fatal(err)
	}
	got, _ = session.Rules().GetAdFiltering(context.Background())
	if !reflect.DeepEqual(got.CustomBlockDomains, []string{"ads.example"}) || !reflect.DeepEqual(got.AllowDomains, []string{"safe.ads.example"}) {
		t.Fatalf("replacement config = %+v", got)
	}
}

func TestSaveAdFilteringRejectsInvalidAndOverLimitDomainsAtomically(t *testing.T) {
	session, _ := emptySession()
	if _, err := session.Rules().SaveAdFiltering(context.Background(), spec.AdFilteringConfig{Mode: "basic", AllowDomains: []string{"bad*.example"}}); err == nil {
		t.Fatal("invalid domain accepted")
	}
	tooMany := make([]string, spec.MaxAdBlockDomains+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("ad-%d.example", i)
	}
	if _, err := session.Rules().SaveAdFiltering(context.Background(), spec.AdFilteringConfig{Mode: "basic", CustomBlockDomains: tooMany}); err == nil {
		t.Fatal("over-limit block list accepted")
	}
	got, _ := session.Rules().GetAdFiltering(context.Background())
	if got.Mode != "off" {
		t.Fatalf("rejected update changed saved config: %+v", got)
	}
}

func TestAdFilterSnapshotUsesConfigWhenCoreIsStopped(t *testing.T) {
	session, _ := emptySession()
	session.config.AdFiltering = &spec.AdFilteringConfig{Mode: "optimal"}
	snapshot, err := (&Core{session}).AdFilterSnapshot(context.Background())
	if err != nil || snapshot.Mode != "optimal" || !reflect.DeepEqual(snapshot.Categories, []string{"ads", "privacy", "malware"}) || snapshot.TotalBlocked != 0 {
		t.Fatalf("stopped snapshot = %+v, err=%v", snapshot, err)
	}
}
