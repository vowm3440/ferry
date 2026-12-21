package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ferry/internal/ipc"
	"ferry/internal/routing"
	"ferry/internal/spec"
)

const ppxAppFixture = "<ProxifierProfile version=\"102\"><ProxyList>" +
	"<Proxy id=\"100\" type=\"SOCKS5\"><Address>first.example.com</Address><Port>1080</Port><Authentication enabled=\"true\"><Username>placeholder-user</Username><Password>placeholder-password</Password></Authentication></Proxy>" +
	"<Proxy id=\"101\" type=\"HTTPS\"><Address>second.example.net</Address><Port>443</Port></Proxy>" +
	"</ProxyList><ChainList><Chain id=\"200\" type=\"simple\"><Proxy>100</Proxy><Proxy>101</Proxy></Chain></ChainList>" +
	"<RuleList><Rule><Name>Chain rule</Name><Targets>service.example.org</Targets><Action type=\"Chain\">200</Action></Rule>" +
	"<Rule><Name>Single rule</Name><Targets>single.example.com</Targets><Action type=\"Proxy\">101</Action></Rule></RuleList></ProxifierProfile>"

func ppxAppPreview(t *testing.T, s *Session) routing.ImportPreview {
	t.Helper()
	preview, err := s.Rules().Import(context.Background(), "ppx", ppxAppFixture)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Profile == nil || len(preview.Rules) != 0 || preview.Rules == nil {
		t.Fatal("PPX must expose only a token-backed profile, never SaveMany rules")
	}
	if data, err := hex.DecodeString(preview.Profile.Token); err != nil || len(data) != 32 {
		t.Fatal("token must contain 256 random bits")
	}
	data, _ := json.Marshal(preview)
	if strings.Contains(string(data), "placeholder-user") || strings.Contains(string(data), "placeholder-password") {
		t.Fatal("preview leaked credentials")
	}
	return preview
}

func ppxAppIDs(preview routing.ImportPreview) []string {
	ids := []string{}
	for _, item := range preview.Profile.Items {
		if item.Selected {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

func TestPPXCommitAtomicOnceAndTokenConsumed(t *testing.T) {
	s, remote := configured(t)
	s.storage = &rulesStorage{}
	ctx := context.Background()
	if err := (&Core{s}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	preview := ppxAppPreview(t, s)
	beforeRevision, beforeStarts := s.revision, remote.starts
	events := []string{}
	s.SetEmitter(func(name string, _ any) { events = append(events, name) })
	result, err := s.Rules().CommitPPXImport(ctx, preview.Profile.Token, ppxAppIDs(preview))
	if err != nil || result != (PPXCommitResult{AddedNodes: 4, AddedChains: 1, AddedRules: 2}) {
		t.Fatalf("commit: %+v %v", result, err)
	}
	if s.revision != beforeRevision+1 || remote.starts != beforeStarts+1 || !reflect.DeepEqual(events, []string{"nodes:updated", "rules:applied"}) {
		t.Fatal("PPX did not apply exactly one transaction/restart with both events")
	}
	if _, err := spec.Decode(remote.data); err != nil {
		t.Fatalf("atomic result cannot compile across core wire: %v", err)
	}
	list, err := (&Nodes{s}).List(ctx)
	if err != nil || len(list.Nodes) != 5 {
		t.Fatal("imported nodes not visible")
	}
	rules, _ := s.Rules().List(ctx)
	if len(rules) != 4 || rules[3].ID != "builtin-default" || rules[1].Name != "Chain rule" || rules[2].Name != "Single rule" {
		t.Fatal("source rule order or fixed default changed")
	}
	nodes := map[string]spec.Node{}
	for _, n := range s.config.Nodes {
		nodes[n.ID] = n
	}
	exit := nodes[rules[1].TargetID]
	if exit.Detour == "" || nodes[exit.Detour].Detour != "" || nodes[rules[2].TargetID].Detour != "" || rules[1].TargetID == rules[2].TargetID {
		t.Fatal("chain detour corrupted standalone proxy")
	}
	if _, err = s.Rules().CommitPPXImport(ctx, preview.Profile.Token, ppxAppIDs(preview)); err == nil || s.revision != beforeRevision+1 {
		t.Fatal("token replay committed twice")
	}
}

func TestPPXCommitRejectsMissingDependenciesAndUnknownSelections(t *testing.T) {
	s, _ := configured(t)
	preview := ppxAppPreview(t, s)
	before := s.snapshot()
	for _, ids := range [][]string{nil, {"chain:200"}, {"rule:1"}, {"rule:2"}, {"proxy:100", "proxy:100"}, {"placeholder-password"}} {
		_, err := s.Rules().CommitPPXImport(context.Background(), preview.Profile.Token, ids)
		if err == nil || !reflect.DeepEqual(before, s.snapshot()) || strings.Contains(err.Error(), "placeholder-password") {
			t.Fatalf("invalid selection wrote state or leaked input: %v", err)
		}
		if len(ids) == 1 && ids[0] == "chain:200" && (!strings.Contains(err.Error(), "chain:200") || !strings.Contains(err.Error(), "proxy:100")) {
			t.Fatal("dependency error is not locatable")
		}
	}
	if _, err := s.Rules().CommitPPXImport(context.Background(), preview.Profile.Token, ppxAppIDs(preview)); err != nil {
		t.Fatalf("rejected selection consumed token: %v", err)
	}
}

func TestPPXCommitRejectsExpiredAndStalePreviews(t *testing.T) {
	for _, change := range []string{"expired", "revision", "inflight"} {
		t.Run(change, func(t *testing.T) {
			s, _ := configured(t)
			preview := ppxAppPreview(t, s)
			cached := s.ppxPreviews.entries[preview.Profile.Token]
			switch change {
			case "expired":
				cached.expires = time.Now().Add(-time.Second)
			case "revision":
				s.revision++
			case "inflight":
				cached.committing = true
			}
			before := s.snapshot()
			_, err := s.Rules().CommitPPXImport(context.Background(), preview.Profile.Token, ppxAppIDs(preview))
			if err == nil || !reflect.DeepEqual(before, s.snapshot()) {
				t.Fatal("invalid preview changed configuration")
			}
			if change == "revision" && !strings.Contains(err.Error(), "配置已变更，请重新解析预览") {
				t.Fatalf("missing revision feedback: %v", err)
			}
		})
	}
}

func TestPPXPreviewBoundedCacheAndNoCallerAliasing(t *testing.T) {
	s, _ := configured(t)
	first := ppxAppPreview(t, s)
	for range 8 {
		ppxAppPreview(t, s)
	}
	if len(s.ppxPreviews.entries) != 8 || s.ppxPreviews.entries[first.Profile.Token] != nil {
		t.Fatal("cache is not limited to 8 recent entries")
	}
	preview := ppxAppPreview(t, s)
	for i := range preview.Profile.Items {
		if preview.Profile.Items[i].ID == "chain:200" {
			preview.Profile.Items[i].DependsOn[0] = "caller-tampered"
		}
	}
	if _, err := s.Rules().CommitPPXImport(context.Background(), preview.Profile.Token, ppxAppIDs(preview)); err != nil {
		t.Fatalf("caller mutated cached dependency graph: %v", err)
	}
}

func TestPPXPreviewReadRemovesExpiredEntries(t *testing.T) {
	store := &ppxPreviewStore{entries: map[string]*ppxPreviewEntry{}}
	now := time.Now()
	store.add("valid", &ppxPreviewEntry{expires: now.Add(time.Minute)})
	store.entries["expired"] = &ppxPreviewEntry{expires: now.Add(-time.Second)}
	store.order = append(store.order, "expired")
	if _, err := store.lockEntry("valid", 0); err != nil {
		t.Fatal(err)
	}
	if _, exists := store.entries["expired"]; exists || len(store.order) != 1 || store.order[0] != "valid" {
		t.Fatal("read did not prune expired preview entries")
	}
}

func TestPPXCommit1000Rules(t *testing.T) {
	s, _ := configured(t)
	preview, err := s.Rules().Import(context.Background(), "ppx", ppxRulesFixture(1000))
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.Rules().CommitPPXImport(context.Background(), preview.Profile.Token, ppxAppIDs(preview))
	if err != nil || result.AddedRules != 1000 || len(s.config.Rules) != 1002 {
		t.Fatalf("1000-rule import failed: result=%+v total=%d err=%v", result, len(s.config.Rules), err)
	}
}

func BenchmarkPPXPreviewCommit1000Rules(b *testing.B) {
	content := ppxRulesFixture(1000)
	configData, err := json.Marshal(ppxBenchmarkConfig(1000))
	if err != nil {
		b.Fatal(err)
	}
	if _, err := spec.Decode(configData); err != nil {
		b.Fatalf("benchmark source config invalid: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		remote := &remoteFixture{state: ipc.State{Status: "stopped", Mode: "rule"}}
		s := NewSession(remote)
		if err := (&Core{s}).Configure(context.Background(), string(configData)); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		preview, err := s.Rules().Import(context.Background(), "ppx", content)
		if err != nil {
			b.Fatal(err)
		}
		ids := ppxAppIDs(preview)
		if _, err := s.Rules().CommitPPXImport(context.Background(), preview.Profile.Token, ids); err != nil {
			b.Fatal(err)
		}
	}
}

func ppxBenchmarkConfig(ruleCount int) spec.RunSpec {
	config := spec.Default()
	config.Nodes = []spec.Node{{ID: "base", Tag: "Base", Outbound: json.RawMessage("{\"type\":\"socks\",\"server\":\"127.0.0.1\",\"server_port\":1080}")}}
	defaults := spec.DefaultRules()
	config.Rules = make([]spec.Rule, 0, ruleCount+len(defaults))
	config.Rules = append(config.Rules, defaults[0])
	for index := 0; index < ruleCount; index++ {
		config.Rules = append(config.Rules, spec.Rule{ID: fmt.Sprintf("existing-%04d", index), Name: "Existing", Enabled: true, Apps: []string{}, Hosts: []string{}, Ports: []string{}, Network: "any", Action: "direct"})
	}
	config.Rules = append(config.Rules, defaults[1])
	return config
}

func ppxRulesFixture(count int) string {
	var content strings.Builder
	content.WriteString("<RuleList>")
	for i := 0; i < count; i++ {
		content.WriteString("<Rule><Targets>service.example.com</Targets><Action type=\"Direct\"/></Rule>")
	}
	content.WriteString("</RuleList>")
	return content.String()
}

func TestPPXCommitFailureRollsBackAndRetainsToken(t *testing.T) {
	for _, failure := range []string{"storage", "validation", "remote", "cancelled"} {
		t.Run(failure, func(t *testing.T) {
			s, remote := configured(t)
			storage := &rulesStorage{}
			s.storage = storage
			preview := ppxAppPreview(t, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch failure {
			case "storage":
				storage.saveErr = errors.New("placeholder-password")
			case "validation":
				candidate := s.ppxPreviews.entries[preview.Profile.Token].bundle.Nodes["proxy:100"]
				candidate.Outbound = json.RawMessage("{}")
				s.ppxPreviews.entries[preview.Profile.Token].bundle.Nodes["proxy:100"] = candidate
			case "remote":
				s.remote = &ppxFailRemote{remoteFixture: remote}
			case "cancelled":
				cancel()
			}
			before, revision := s.snapshot(), s.revision
			_, err := s.Rules().CommitPPXImport(ctx, preview.Profile.Token, ppxAppIDs(preview))
			if err == nil || strings.Contains(err.Error(), "placeholder-password") || !reflect.DeepEqual(before, s.snapshot()) || s.revision != revision || len(storage.data) != 0 {
				t.Fatalf("failed transaction wrote state or exposed credentials: %v", err)
			}
			if cached := s.ppxPreviews.entries[preview.Profile.Token]; cached == nil || cached.committing {
				t.Fatal("failure consumed or wedged preview token")
			}
		})
	}
}

type ppxFailRemote struct{ *remoteFixture }

func (r *ppxFailRemote) Status(context.Context) (ipc.State, error) {
	return ipc.State{}, errors.New("placeholder-password")
}

func TestPPXCommitConcurrentReplayCommitsExactlyOnce(t *testing.T) {
	s, _ := configured(t)
	preview := ppxAppPreview(t, s)
	ids, revision := ppxAppIDs(preview), s.revision
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			<-start
			_, err := s.Rules().CommitPPXImport(context.Background(), preview.Profile.Token, ids)
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 || s.revision != revision+1 || len(s.config.Nodes) != 5 {
		t.Fatal("concurrent replay caused a duplicate transaction")
	}
}
