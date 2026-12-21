package host

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/adapter"
	sbrule "github.com/sagernet/sing-box/route/rule"
	M "github.com/sagernet/sing/common/metadata"
)

type ruleSetContextKey struct{}

type testRuleContext struct {
	host       *Host
	sets       map[string][]adapter.HeadlessRule
	metadata   *adapter.InboundContext
	addressErr error
}

func (h *Host) ruleTestContext(ctx context.Context, s spec.RunSpec, input telemetry.RuleTestRequest) (context.Context, *testRuleContext, error) {
	if h.ruleSets != nil && len(s.RuleSets) > 0 {
		if err := h.ruleSets.SyncCustom(s.RuleSets); err != nil {
			return nil, nil, err
		}
	}
	addr, addressErr := netip.ParseAddr(input.Host)
	metadata := newTestRuleMetadata(s, input, addr, addressErr)
	state := &testRuleContext{host: h, sets: map[string][]adapter.HeadlessRule{}, metadata: metadata, addressErr: addressErr}
	return context.WithValue(ctx, ruleSetContextKey{}, state), state, nil
}

func (s *testRuleContext) Close() error {
	failed := false
	for _, rules := range s.sets {
		for _, rule := range rules {
			if closer, ok := rule.(interface{ Close() error }); ok && closer.Close() != nil {
				failed = true
			}
		}
	}
	if failed {
		return errors.New("rule test cleanup failed")
	}
	return nil
}

func testRuleMetadata(ctx context.Context, input telemetry.RuleTestRequest) *adapter.InboundContext {
	if state, ok := ctx.Value(ruleSetContextKey{}).(*testRuleContext); ok {
		state.metadata.ResetRuleCache()
		return state.metadata
	}
	address, err := netip.ParseAddr(input.Host)
	return newTestRuleMetadata(input.Config, input, address, err)
}

func newTestRuleMetadata(s spec.RunSpec, input telemetry.RuleTestRequest, address netip.Addr, addressErr error) *adapter.InboundContext {
	metadata := &adapter.InboundContext{Inbound: ruleTestInbound(s), Network: input.Network, Destination: M.ParseSocksaddr(net.JoinHostPort(input.Host, strconv.Itoa(input.Port))), ProcessInfo: &adapter.ConnectionOwner{ProcessPath: input.App}}
	if addressErr != nil {
		metadata.Domain = input.Host
	} else if address.Unmap().Is4() {
		metadata.IPVersion = 4
	} else {
		metadata.IPVersion = 6
	}
	return metadata
}

// Replace each rule_set condition with its offline matcher result.
func resolveTestSets(ctx context.Context, value map[string]any, input telemetry.RuleTestRequest) error {
	if ids, ok := value["rule_set"].([]string); ok {
		matched, err := matchTestSets(ctx, ids, input)
		if err != nil {
			return err
		}
		inverted, _ := value["invert"].(bool)
		delete(value, "rule_set")
		value["port"] = []uint16{uint16(input.Port)}
		value["invert"] = inverted == matched
	}
	if children, ok := value["rules"].([]map[string]any); ok {
		for _, child := range children {
			if err := resolveTestSets(ctx, child, input); err != nil {
				return err
			}
		}
	}
	return nil
}

func matchTestSets(ctx context.Context, ids []string, input telemetry.RuleTestRequest) (bool, error) {
	state, _ := ctx.Value(ruleSetContextKey{}).(*testRuleContext)
	if state == nil {
		return false, errors.New("offline rule set unavailable for rule test")
	}
	for _, id := range ids {
		rules, err := state.load(ctx, id)
		if err != nil {
			return false, err
		}
		if strings.HasPrefix(id, "geoip-") && state.addressErr != nil {
			continue
		}
		for _, rule := range rules {
			state.metadata.ResetRuleCache()
			if rule.Match(state.metadata) && state.metadata.DeferredIPCIDRMatchGroups == 0 {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *testRuleContext) load(ctx context.Context, id string) ([]adapter.HeadlessRule, error) {
	if rules, ok := s.sets[id]; ok {
		return rules, nil
	}
	if s.host.ruleSets == nil {
		return nil, errors.New("rule set not installed")
	}
	plain, err := s.host.ruleSets.Load(id)
	if err != nil {
		return nil, errors.New("offline rule set missing or invalid")
	}
	rules := make([]adapter.HeadlessRule, 0, len(plain.Rules))
	for _, option := range plain.Rules {
		rule, err := sbrule.NewHeadlessRule(ctx, option)
		if err != nil {
			closeHeadlessRules(rules)
			return nil, errors.New("rule set cannot be used for testing")
		}
		rules = append(rules, rule)
	}
	s.sets[id] = rules
	return rules, nil
}

func closeHeadlessRules(rules []adapter.HeadlessRule) {
	for _, rule := range rules {
		if closer, ok := rule.(interface{ Close() error }); ok {
			_ = closer.Close()
		}
	}
}
