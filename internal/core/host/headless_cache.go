package host

import (
	"context"
	"crypto/sha256"
	"errors"

	"ferry/internal/core/rulesets"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	sbrule "github.com/sagernet/sing-box/route/rule"
)

type headlessRuleGroup struct{ rules []adapter.HeadlessRule }

func (g *headlessRuleGroup) Type() string               { return "default" }
func (g *headlessRuleGroup) String() string             { return "offline rule set" }
func (g *headlessRuleGroup) Action() adapter.RuleAction { return nil }
func (g *headlessRuleGroup) Start() error               { return nil }
func (g *headlessRuleGroup) Close() error               { closeHeadlessRules(g.rules); return nil }
func (g *headlessRuleGroup) Match(metadata *adapter.InboundContext) bool {
	for _, rule := range g.rules {
		metadata.ResetRuleCache()
		if rule.Match(metadata) && metadata.DeferredIPCIDRMatchGroups == 0 {
			return true
		}
	}
	return false
}

func (c *compiledTestRuleCache) cachedHeadless(id string, digest [sha256.Size]byte) *compiledTestRuleLease {
	key := append([]byte("headless-v1/"+id+"/"), digest[:]...)
	cacheDigest := sha256.Sum256(key)
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[cacheDigest]
	if entry == nil {
		return nil
	}
	return c.leaseLocked(entry)
}

func (c *compiledTestRuleCache) acquireHeadless(ctx context.Context, id string, digest [sha256.Size]byte, plain option.PlainRuleSet) (*compiledTestRuleLease, error) {
	key := append([]byte("headless-v1/"+id+"/"), digest[:]...)
	cacheDigest := sha256.Sum256(key)
	if lease := c.cachedHeadless(id, digest); lease != nil {
		return lease, nil
	}
	group := &headlessRuleGroup{rules: make([]adapter.HeadlessRule, 0, len(plain.Rules))}
	for _, value := range plain.Rules {
		if ctx.Err() != nil {
			_ = group.Close()
			return nil, errCanceled
		}
		rule, err := sbrule.NewHeadlessRule(ctx, value)
		if err != nil {
			_ = group.Close()
			return nil, errors.New("rule set cannot be used for testing")
		}
		group.rules = append(group.rules, rule)
	}
	return c.insertWeighted(cacheDigest, key, group, rulesets.DecodedSize(plain)*4+1024), nil
}
