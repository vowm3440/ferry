package host

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sagernet/sing-box/adapter"
)

func TestCompiledRuleCacheEnforcesByteBudget(t *testing.T) {
	c := newCompiledTestRuleCache(10)
	c.maxBytes = 10_000
	first := cacheCloseTrackingRule{closed: new(atomic.Int32)}
	firstData := []byte(strings.Repeat("a", 10))
	lease := c.insert(firstData, first)
	lease.Release()
	second := cacheCloseTrackingRule{closed: new(atomic.Int32)}
	lease = c.insert([]byte(strings.Repeat("b", 1000)), second)
	lease.Release()
	if c.bytes > c.maxBytes || len(c.entries) != 1 {
		t.Fatal("oversized rule evicted a cached matcher before being rejected")
	}
	for _, entry := range c.entries {
		if string(entry.encoded) != string(firstData) {
			t.Fatal("the prior cached matcher was evicted")
		}
	}
	if second.closed.Load() != 1 {
		t.Fatal("uncached rule was not closed on release")
	}
}

type cacheCloseTrackingRule struct{ closed *atomic.Int32 }

func (r cacheCloseTrackingRule) Match(*adapter.InboundContext) bool { return false }
func (r cacheCloseTrackingRule) String() string                     { return "cache-test" }
func (r cacheCloseTrackingRule) Start() error                       { return nil }
func (r cacheCloseTrackingRule) Close() error {
	r.closed.Add(1)
	return nil
}

func TestCompiledRuleCacheSharesConcurrentLeases(t *testing.T) {
	cache := newCompiledTestRuleCache(1)
	const workers = 16
	var duplicateCloses atomic.Int32
	leases := make(chan *compiledTestRuleLease, workers)
	start := make(chan struct{})
	var group sync.WaitGroup
	for index := range workers {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			<-start
			closed := new(atomic.Int32)
			lease := cache.insert([]byte("same matcher"), cacheCloseTrackingRule{closed: closed})
			if closed.Load() == 1 {
				duplicateCloses.Add(1)
			} else if closed.Load() != 0 {
				t.Errorf("worker %d close count = %d", index, closed.Load())
			}
			leases <- lease
		}(index)
	}
	close(start)
	group.Wait()
	close(leases)
	for lease := range leases {
		lease.Release()
	}
	if len(cache.entries) != 1 || duplicateCloses.Load() != workers-1 {
		t.Fatalf("cache entries=%d duplicate closes=%d", len(cache.entries), duplicateCloses.Load())
	}
	final := new(atomic.Int32)
	lease := cache.insert([]byte("next matcher"), cacheCloseTrackingRule{closed: final})
	lease.Release()
	if final.Load() != 0 {
		t.Fatalf("newest matcher closed unexpectedly: %d", final.Load())
	}
}
func (r cacheCloseTrackingRule) Type() string               { return "default" }
func (r cacheCloseTrackingRule) Action() adapter.RuleAction { return nil }

func TestCompiledRuleCacheClosesEvictedMatcherAfterLastLease(t *testing.T) {
	cache := newCompiledTestRuleCache(1)
	firstClosed, duplicateClosed, secondClosed, thirdClosed := new(atomic.Int32), new(atomic.Int32), new(atomic.Int32), new(atomic.Int32)
	first := cache.insert([]byte("first"), cacheCloseTrackingRule{closed: firstClosed})
	shared := cache.insert([]byte("first"), cacheCloseTrackingRule{closed: duplicateClosed})
	second := cache.insert([]byte("second"), cacheCloseTrackingRule{closed: secondClosed})
	if firstClosed.Load() != 0 || duplicateClosed.Load() != 1 {
		t.Fatal("active matcher closed or duplicate matcher leaked")
	}
	first.Release()
	if firstClosed.Load() != 0 {
		t.Fatal("matcher closed while another lease was active")
	}
	shared.Release()
	if firstClosed.Load() != 1 {
		t.Fatalf("evicted matcher close count = %d, want 1", firstClosed.Load())
	}
	second.Release()
	third := cache.insert([]byte("third"), cacheCloseTrackingRule{closed: thirdClosed})
	if secondClosed.Load() != 1 {
		t.Fatalf("idle eviction close count = %d, want 1", secondClosed.Load())
	}
	third.Release()
}
