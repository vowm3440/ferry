package host

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"errors"
	"sync"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	sbrule "github.com/sagernet/sing-box/route/rule"
	corejson "github.com/sagernet/sing/common/json"
)

const maxCompiledTestRules = 2048
const maxCompiledTestRuleBytes = 32 << 20

type compiledTestRuleCache struct {
	mu       sync.Mutex
	capacity int
	maxBytes uint64
	bytes    uint64
	entries  map[[sha256.Size]byte]*compiledTestRule
	order    list.List
}

type compiledTestRule struct {
	digest  [sha256.Size]byte
	encoded []byte
	rule    adapter.Rule
	leases  int
	retired bool
	matchMu sync.Mutex
	element *list.Element
	weight  uint64
}

type compiledTestRuleLease struct {
	cache *compiledTestRuleCache
	entry *compiledTestRule
	once  sync.Once
}

func newCompiledTestRuleCache(capacity int) *compiledTestRuleCache {
	if capacity < 1 {
		capacity = 1
	}
	return &compiledTestRuleCache{capacity: capacity, maxBytes: maxCompiledTestRuleBytes, entries: make(map[[sha256.Size]byte]*compiledTestRule)}
}

func (c *compiledTestRuleCache) acquire(ctx context.Context, encoded []byte) (*compiledTestRuleLease, error) {
	digest := sha256.Sum256(encoded)
	c.mu.Lock()
	if entry := c.entries[digest]; entry != nil && bytes.Equal(entry.encoded, encoded) {
		lease := c.leaseLocked(entry)
		c.mu.Unlock()
		return lease, nil
	}
	c.mu.Unlock()
	rule, err := compileTestRule(ctx, encoded)
	if err != nil {
		return nil, err
	}
	return c.insertDigest(digest, encoded, rule), nil
}

func (c *compiledTestRuleCache) insert(encoded []byte, rule adapter.Rule) *compiledTestRuleLease {
	return c.insertDigest(sha256.Sum256(encoded), encoded, rule)
}

func (c *compiledTestRuleCache) insertDigest(digest [sha256.Size]byte, encoded []byte, rule adapter.Rule) *compiledTestRuleLease {
	return c.insertWeighted(digest, encoded, rule, uint64(len(encoded))*32+1024)
}

func (c *compiledTestRuleCache) insertWeighted(digest [sha256.Size]byte, encoded []byte, rule adapter.Rule, weight uint64) *compiledTestRuleLease {
	var closeRules []adapter.Rule
	c.mu.Lock()
	if entry := c.entries[digest]; entry != nil && bytes.Equal(entry.encoded, encoded) {
		lease := c.leaseLocked(entry)
		c.mu.Unlock()
		if entry.rule != rule {
			_ = rule.Close()
		}
		return lease
	}
	if weight > c.maxBytes {
		entry := &compiledTestRule{digest: digest, encoded: bytes.Clone(encoded), rule: rule, leases: 1, weight: weight, retired: true}
		c.mu.Unlock()
		return &compiledTestRuleLease{cache: c, entry: entry}
	}
	if collision := c.entries[digest]; collision != nil {
		if closed := c.retireLocked(collision); closed != nil {
			closeRules = append(closeRules, closed)
		}
	}
	for len(c.entries) > 0 && (len(c.entries) >= c.capacity || c.bytes+weight > c.maxBytes) {
		oldest := c.order.Back().Value.(*compiledTestRule)
		if closed := c.retireLocked(oldest); closed != nil {
			closeRules = append(closeRules, closed)
		}
	}
	entry := &compiledTestRule{digest: digest, encoded: bytes.Clone(encoded), rule: rule, leases: 1, weight: weight}
	entry.element = c.order.PushFront(entry)
	c.entries[digest] = entry
	c.bytes += weight
	lease := &compiledTestRuleLease{cache: c, entry: entry}
	c.mu.Unlock()
	closeCompiledRules(closeRules)
	return lease
}

func (c *compiledTestRuleCache) leaseLocked(entry *compiledTestRule) *compiledTestRuleLease {
	entry.leases++
	c.order.MoveToFront(entry.element)
	return &compiledTestRuleLease{cache: c, entry: entry}
}

func (c *compiledTestRuleCache) retireLocked(entry *compiledTestRule) adapter.Rule {
	c.bytes -= entry.weight
	delete(c.entries, entry.digest)
	c.order.Remove(entry.element)
	entry.retired = true
	if entry.leases == 0 {
		return entry.rule
	}
	return nil
}

func (lease *compiledTestRuleLease) match(metadata *adapter.InboundContext) bool {
	lease.entry.matchMu.Lock()
	defer lease.entry.matchMu.Unlock()
	return lease.entry.rule.Match(metadata)
}

func (lease *compiledTestRuleLease) Release() {
	lease.once.Do(func() {
		lease.cache.mu.Lock()
		lease.entry.leases--
		shouldClose := lease.entry.retired && lease.entry.leases == 0
		rule := lease.entry.rule
		lease.cache.mu.Unlock()
		if shouldClose {
			_ = rule.Close()
		}
	})
}

func compileTestRule(ctx context.Context, encoded []byte) (adapter.Rule, error) {
	var options option.Rule
	if err := corejson.UnmarshalContext(ctx, encoded, &options); err != nil {
		return nil, errors.New("内核不支持此规则")
	}
	rule, err := sbrule.NewRule(ctx, log.NewNOPFactory().NewLogger("rule-test"), options, false)
	if err != nil {
		return nil, errors.New("内核无法构造测试规则")
	}
	return rule, nil
}

func closeCompiledRules(rules []adapter.Rule) {
	for _, rule := range rules {
		_ = rule.Close()
	}
}
