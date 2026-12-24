package rulesets

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"ferry/internal/spec"
	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

func TestCatalogReturnsIndependentFixedDefinitions(t *testing.T) {
	definitions := Catalog()
	if len(definitions) != 9 {
		t.Fatalf("catalog size = %d", len(definitions))
	}
	if definitions[1].ID != "geosite-non-cn" || definitions[1].URL != "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-geolocation-!cn.srs" {
		t.Fatalf("wrong non-cn mapping: %+v", definitions[1])
	}
	definitions[0].URL = "https://attacker.invalid/file"
	if Catalog()[0].URL != "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs" {
		t.Fatal("caller mutated trusted catalog")
	}
}

func TestMissingCacheListsWithoutNetworkOrCreatingRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	m := NewWithClient(root, offlineClient(t))
	list := m.List()
	if len(list) != 9 || list[0].Status != "missing" || list[0].SizeBytes != 0 {
		t.Fatalf("unexpected missing metadata: %+v", list)
	}
	if _, err := m.Resolve("geosite-cn"); err == nil {
		t.Fatal("resolved a missing cache")
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("read-only operation created cache: %v", err)
	}
}

func TestResolveUsesValidatedOfflineFile(t *testing.T) {
	root := t.TempDir()
	data := fixtureSRS(t, "example.cn")
	path := filepath.Join(root, "geosite-cn.srs")
	writeFixture(t, path, data)
	m := NewWithClient(root, offlineClient(t))
	resolved, err := m.Resolve("geosite-cn")
	if err != nil || resolved != path {
		t.Fatalf("Resolve = %q, %v", resolved, err)
	}
	info := m.List()[0]
	if info.Status != "ready" || info.SizeBytes != int64(len(data)) || info.UpdatedAt <= 0 {
		t.Fatalf("unexpected cached metadata: %+v", info)
	}
	raw, err := json.Marshal(info)
	if err != nil || !bytes.Contains(raw, []byte(`"updatedAt":`)) || bytes.Contains(raw, []byte(root)) {
		t.Fatalf("metadata must expose camelCase without local paths: %s, %v", raw, err)
	}
}

func TestLoadRetainsSnapshotAfterSuccessfulUpdate(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "geosite-cn.srs"), fixtureSRS(t, "old.example.cn"))
	data := fixtureSRS(t, "new.example.cn")
	client := tlsClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	m := NewWithClient(root, client)
	old, err := m.Load("geosite-cn")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Update(context.Background(), "geosite-cn"); err != nil {
		t.Fatal(err)
	}
	current, err := m.Load("geosite-cn")
	if err != nil {
		t.Fatal(err)
	}
	if !old.Rules[0].DefaultOptions.DomainMatcher.Match("old.example.cn") || old.Rules[0].DefaultOptions.DomainMatcher.Match("new.example.cn") {
		t.Fatal("update changed a running snapshot")
	}
	if !current.Rules[0].DefaultOptions.DomainMatcher.Match("new.example.cn") {
		t.Fatal("new snapshot did not load update")
	}
}

func TestDigestReturnsExactValidatedFileBytes(t *testing.T) {
	root := t.TempDir()
	first := fixtureSRS(t, "first.example")
	path := filepath.Join(root, "geosite-cn.srs")
	writeFixture(t, path, first)
	manager := New(root)
	digest, err := manager.Digest("geosite-cn")
	if err != nil || digest != sha256.Sum256(first) {
		t.Fatalf("first digest = %x, %v", digest, err)
	}
	second := fixtureSRS(t, "second.example")
	writeFixture(t, path, second)
	digest, err = manager.Digest("geosite-cn")
	if err != nil || digest != sha256.Sum256(second) {
		t.Fatalf("updated digest = %x, %v", digest, err)
	}
	writeFixture(t, path, []byte("invalid"))
	if _, err := manager.Digest("geosite-cn"); err == nil {
		t.Fatal("invalid file returned a digest")
	}
}

func TestDecodedRuleSetSnapshotsAreBoundedAndIndependent(t *testing.T) {
	manager := New(t.TempDir())
	data := fixtureSRS(t, "example.cn")
	for index := range 12 {
		if _, err := manager.checkedContents(fmt.Sprintf("snapshot-%d", index), data, true); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(manager.snapshotCache); got > 8 {
		t.Fatalf("decoded snapshot cache has %d entries, limit is 8", got)
	}
	if _, ok := manager.snapshotCache["snapshot-0"]; ok {
		t.Fatal("oldest decoded snapshot was not evicted")
	}

	first, err := manager.checkedContents("independent", data, true)
	if err != nil {
		t.Fatal(err)
	}
	first.Rules[0].DefaultOptions.Invert = true
	second, err := manager.checkedContents("independent", data, true)
	if err != nil {
		t.Fatal(err)
	}
	if second.Rules[0].DefaultOptions.Invert || !second.Rules[0].DefaultOptions.DomainMatcher.Match("example.cn") {
		t.Fatalf("caller mutation changed cached snapshot: %+v", second.Rules[0].DefaultOptions)
	}
}

func TestDecodedRuleSetSnapshotsSupportConcurrentLoads(t *testing.T) {
	manager := New(t.TempDir())
	data := fixtureSRS(t, "example.cn")
	const workers = 12
	var group sync.WaitGroup
	errors := make(chan error, workers)
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			for range 20 {
				rules, err := manager.checkedContents("shared", data, true)
				if err != nil {
					errors <- err
					return
				}
				if !rules.Rules[0].DefaultOptions.DomainMatcher.Match("example.cn") {
					errors <- fmt.Errorf("snapshot matcher lost its domain")
					return
				}
				rules.Rules[0].DefaultOptions.Invert = true
			}
		}()
	}
	group.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
}

func TestDecodedSnapshotCacheEnforcesMemoryBudget(t *testing.T) {
	manager := New(t.TempDir())
	rules := option.PlainRuleSet{Rules: []option.HeadlessRule{{Type: "default", DefaultOptions: option.DefaultHeadlessRule{Domain: []string{"example.cn"}}}}}
	digest := sha256.Sum256([]byte("cache-entry"))
	manager.rememberSnapshotLocked("too-large", digest, rules, maxDecodedSRSCacheBytes+1)
	if len(manager.snapshotCache) != 0 {
		t.Fatal("oversized decoded snapshot was retained")
	}
	manager.rememberSnapshotLocked("first", digest, rules, maxDecodedSRSCacheBytes/2)
	manager.rememberSnapshotLocked("second", digest, rules, maxDecodedSRSCacheBytes/2)
	manager.rememberSnapshotLocked("third", digest, rules, maxDecodedSRSCacheBytes/2)
	if manager.snapshotBytes > maxDecodedSRSCacheBytes || len(manager.snapshotCache) != 2 {
		t.Fatalf("snapshot memory exceeded budget: bytes=%d entries=%d", manager.snapshotBytes, len(manager.snapshotCache))
	}
	if _, ok := manager.snapshotCache["first"]; ok {
		t.Fatal("byte-budget eviction did not remove the oldest snapshot")
	}
}

func TestDecodedSnapshotWeightIncludesRuleStructures(t *testing.T) {
	rules := option.PlainRuleSet{Rules: make([]option.HeadlessRule, 16384)}
	for i := range rules.Rules {
		rules.Rules[i] = option.HeadlessRule{Type: "default", DefaultOptions: option.DefaultHeadlessRule{DomainKeyword: []string{"x"}}}
	}
	if got, floor := DecodedSize(rules), uint64(len(rules.Rules))*uint64(unsafe.Sizeof(option.HeadlessRule{})); got < floor {
		t.Fatalf("decoded weight %d is below rule backing arrays %d", got, floor)
	}
}

func TestDecodedSnapshotsExpireWhenIdle(t *testing.T) {
	m := New(t.TempDir())
	digest := sha256.Sum256([]byte("idle"))
	m.rememberSnapshotLocked("idle", digest, option.PlainRuleSet{}, 1024)
	m.pruneSnapshotsLocked(time.Now().Add(decodedSRSIdleTTL + time.Second))
	if len(m.snapshotCache) != 0 || m.snapshotBytes != 0 {
		t.Fatal("idle snapshots were retained")
	}
}

func TestConcurrentRuleSetReadsOverlapUpdatesAndDeletes(t *testing.T) {
	root := t.TempDir()
	initial := fixtureSRS(t, "initial.example")
	writeFixture(t, filepath.Join(root, "custom-test.srs"), initial)
	first, second := fixtureSRS(t, "first.example"), fixtureSRS(t, "second.example")
	var response atomic.Uint32
	client := tlsClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		data := first
		if response.Add(1)%2 == 0 {
			data = second
		}
		_, _ = w.Write(data)
	}))
	manager := NewWithClient(root, client)
	if err := manager.SyncCustom([]spec.RuleSet{{ID: "custom-test", Name: "Custom", URL: "https://raw.githubusercontent.com/owner/repo/custom.srs"}}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	errors := make(chan error, 4)
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			for range 40 {
				rules, _, err := manager.LoadSnapshot("custom-test")
				if err == nil && len(rules.Rules) != 1 {
					errors <- fmt.Errorf("incomplete snapshot: %+v", rules)
					return
				}
			}
		}()
	}
	workers.Add(2)
	go func() {
		defer workers.Done()
		<-start
		for range 8 {
			if err := manager.Update(context.Background(), "custom-test"); err != nil {
				errors <- err
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		<-start
		for range 8 {
			if err := manager.Delete("custom-test"); err != nil {
				errors <- err
				return
			}
		}
	}()
	close(start)
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	if err := manager.Delete("custom-test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := manager.LoadSnapshot("custom-test"); err == nil {
		t.Fatal("deleted rule set returned a cached snapshot")
	}
}

func TestPrivateIPCatalogUsesExistingFixedSource(t *testing.T) {
	if Catalog()[3].URL != "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geoip/private.srs" {
		t.Fatal("private IP catalog must use the verified existing resource")
	}
}

func TestUnknownIDsRejectBeforeNetwork(t *testing.T) {
	m := NewWithClient(t.TempDir(), offlineClient(t))
	for _, id := range []string{"", "../geosite-cn", `..\geoip-cn`, "geosite-cn.srs", "geosite-cn:ads", "GEOSITE-CN", "https://example.com/a.srs", `C:\a.srs`, "ruleset://geosite-cn"} {
		if _, err := m.Resolve(id); err == nil {
			t.Errorf("Resolve accepted %q", id)
		}
		if err := m.Update(context.Background(), id); err == nil {
			t.Errorf("Update accepted %q", id)
		}
	}
}

func fixtureSRS(t *testing.T, domain string) []byte {
	t.Helper()
	return writeSRS(t, option.PlainRuleSet{Rules: []option.HeadlessRule{{
		Type: C.RuleTypeDefault, DefaultOptions: option.DefaultHeadlessRule{Domain: []string{domain}},
	}}})
}

func writeSRS(t *testing.T, rules option.PlainRuleSet) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := srs.Write(&data, rules, C.RuleSetVersionCurrent); err != nil {
		t.Fatal(err)
	}
	if _, err := srs.Read(bytes.NewReader(data.Bytes()), false); err != nil {
		t.Fatalf("invalid test fixture: %v", err)
	}
	return data.Bytes()
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func offlineClient(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("offline operation attempted network")
		return nil, context.Canceled
	})}
}
