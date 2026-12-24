package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/netip"
	"strings"
	"sync"

	"ferry/internal/core/compile"
	"ferry/internal/routing"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

const maxTestPlanBytes = 16 << 20

type testPlanCache struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]*testRulePlan
	order   [][sha256.Size]byte
	bytes   int
}

type testRulePlan struct {
	encoded []byte
	weight  int
	guards  []plannedGuard
	rules   []plannedTestRule
	adBlock ruleTemplate
}
type plannedGuard struct {
	name     string
	template ruleTemplate
}
type plannedTestRule struct {
	// User rules resolve through ruleIndex from the exact-digest-matched request.
	source                 spec.Rule
	ruleIndex              int
	reject, match, resolve ruleTemplate
	appsOnce               sync.Once
	rejectOnce             sync.Once
	matchOnce              sync.Once
	resolveOnce            sync.Once
	apps                   []string
	appsErr                error
}
type ruleTemplate struct {
	encoded []byte
	sets    bool
}

func (c *testPlanCache) get(config spec.RunSpec) (*testRulePlan, error) {
	encoded, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(encoded)
	c.mu.Lock()
	if plan := c.entries[digest]; plan != nil && bytes.Equal(plan.encoded, encoded) {
		c.touch(digest)
		c.mu.Unlock()
		return plan, nil
	}
	c.mu.Unlock()
	if err := config.Validate(); err != nil {
		return nil, err
	}
	weight, err := estimateTestPlanWeight(config, encoded)
	if err != nil {
		return nil, err
	}
	plan := buildTestRulePlan(config)
	plan.encoded, plan.weight = encoded, weight
	c.mu.Lock()
	defer c.mu.Unlock()
	if previous := c.entries[digest]; previous != nil && bytes.Equal(previous.encoded, encoded) {
		return previous, nil
	}
	if c.entries == nil {
		c.entries = make(map[[sha256.Size]byte]*testRulePlan)
	}
	if plan.weight > maxTestPlanBytes {
		return plan, nil
	}
	for len(c.entries) >= 16 || c.bytes+plan.weight > maxTestPlanBytes {
		oldest := c.order[0]
		c.bytes -= c.entries[oldest].weight
		delete(c.entries, oldest)
		c.order = c.order[1:]
	}
	c.entries[digest] = plan
	c.bytes += plan.weight
	c.order = append(c.order, digest)
	return plan, nil
}

func estimateTestPlanWeight(config spec.RunSpec, encoded []byte) (int, error) {
	// App-group members are repeated in prepared rules, so account for escaped
	// regex and JSON copies separately from the source config's fixed allowance.
	weight := len(encoded)*32 + 1024
	for _, rule := range config.Rules {
		if !rule.Enabled || rule.Pinned {
			continue
		}
		apps := rule.Apps
		for _, app := range rule.Apps {
			if !strings.HasPrefix(app, spec.AppGroupPrefix) {
				continue
			}
			var err error
			apps, err = config.ExpandApps(rule.Apps)
			if err != nil {
				return 0, err
			}
			break
		}
		copies := 1
		if routing.NeedsRejectQUIC(rule) {
			copies++
		}
		if routing.NeedsResolve(rule) {
			copies++
		}
		weight += copies * routing.EstimateExpandedHostMatcherBytes(rule.Hosts)
		if weight > maxTestPlanBytes {
			return weight, nil
		}
		for _, app := range apps {
			// Regex quoting and JSON escaping can each double member length.
			weight += copies * (8*len(app) + 64)
			if weight > maxTestPlanBytes {
				return weight, nil
			}
		}
	}
	return weight, nil
}

func (c *testPlanCache) touch(digest [sha256.Size]byte) {
	for i, key := range c.order {
		if key == digest {
			c.order = append(append(c.order[:i], c.order[i+1:]...), digest)
			return
		}
	}
}

func buildTestRulePlan(config spec.RunSpec) *testRulePlan {
	plan := new(testRulePlan)
	plan.adBlock = newRuleTemplate(compile.AdFilterRouteRule(config))
	for _, guard := range compile.PrivacyGuards(config) {
		plan.guards = append(plan.guards, plannedGuard{guard.Name, newRuleTemplate(guard.Rule)})
	}
	defaults := spec.DefaultRules()
	if defaults[0].Enabled {
		plan.rules = append(plan.rules, plannedTestRule{source: defaults[0], ruleIndex: -1})
	}
	for index, rule := range config.Rules {
		if !rule.Pinned && rule.Enabled {
			plan.rules = append(plan.rules, plannedTestRule{ruleIndex: index})
		}
	}
	if defaults[1].Enabled {
		plan.rules = append(plan.rules, plannedTestRule{source: defaults[1], ruleIndex: -1})
	}
	return plan
}

func newRuleTemplate(value map[string]any) ruleTemplate {
	if value == nil {
		return ruleTemplate{}
	}
	if actionOnly(value) {
		value["network"] = []string{"tcp", "udp"}
	}
	encoded, _ := json.Marshal(value) // All values are produced by validated routing builders.
	return ruleTemplate{encoded: encoded, sets: bytes.Contains(encoded, []byte(`"rule_set":`))}
}

func (template ruleTemplate) match(ctx context.Context, input telemetry.RuleTestRequest) (bool, error) {
	if template.encoded == nil {
		return false, nil
	}
	if template.sets {
		var value map[string]any
		if err := json.Unmarshal(template.encoded, &value); err != nil {
			return false, err
		}
		return matchOptions(ctx, restoreRuleTemplate(value), input)
	}
	state := ctx.Value(ruleSetContextKey{}).(*testRuleContext)
	lease, err := state.host.ruleCache.acquire(ctx, template.encoded)
	if err != nil {
		return false, err
	}
	defer lease.Release()
	return lease.match(testRuleMetadata(ctx, input)), nil
}

// Restore the slice types expected by the portable rule-set substitution pass.
func restoreRuleTemplate(value map[string]any) map[string]any {
	for key, raw := range value {
		items, ok := raw.([]any)
		if !ok {
			continue
		}
		if key == "rules" {
			children := make([]map[string]any, len(items))
			for i, child := range items {
				children[i] = restoreRuleTemplate(child.(map[string]any))
			}
			value[key] = children
		} else if key == "port" || key == "source_port" {
			ports := make([]uint16, len(items))
			for i, port := range items {
				ports[i] = uint16(port.(float64))
			}
			value[key] = ports
		} else {
			texts := make([]string, len(items))
			for i, text := range items {
				texts[i] = text.(string)
			}
			value[key] = texts
		}
	}
	return value
}

func (step *plannedTestRule) rule(config spec.RunSpec) spec.Rule {
	if step.ruleIndex >= 0 {
		return config.Rules[step.ruleIndex]
	}
	return step.source
}

func (step *plannedTestRule) prepareApps(config spec.RunSpec, rule spec.Rule) error {
	step.appsOnce.Do(func() { step.apps, step.appsErr = config.ExpandApps(rule.Apps) })
	return step.appsErr
}

func (step *plannedTestRule) prepareReject(config spec.RunSpec, rule spec.Rule) error {
	if err := step.prepareApps(config, rule); err != nil {
		return err
	}
	step.rejectOnce.Do(func() {
		step.reject = newRuleTemplate(routing.BuildRejectQUICValidated(config, rule, step.apps))
	})
	return nil
}

func (step *plannedTestRule) prepareMatch(config spec.RunSpec, rule spec.Rule) error {
	if err := step.prepareApps(config, rule); err != nil {
		return err
	}
	step.matchOnce.Do(func() { step.match = newRuleTemplate(routing.BuildValidated(config, rule, step.apps)) })
	return nil
}

func (step *plannedTestRule) prepareResolve(config spec.RunSpec, rule spec.Rule) error {
	if err := step.prepareApps(config, rule); err != nil {
		return err
	}
	step.resolveOnce.Do(func() {
		resolve := routing.BuildResolveValidated(config, rule, step.apps)
		if resolve != nil {
			delete(resolve, "server")
			delete(resolve, "strategy")
			resolve["action"], resolve["outbound"] = "route", "__direct"
			step.resolve = newRuleTemplate(resolve)
		}
	})
	return nil
}

func (step *plannedTestRule) evaluate(ctx context.Context, config spec.RunSpec, input telemetry.RuleTestRequest) (telemetry.RuleTestResult, bool, error) {
	rule := step.rule(config)
	if err := step.prepareReject(config, rule); err != nil {
		return telemetry.RuleTestResult{}, false, err
	}
	if matched, err := step.reject.match(ctx, input); matched || err != nil {
		return rejectionResult(rule.ID, rule.Name+" (屏蔽 QUIC)"), matched, err
	}
	if rule.ID == spec.BuiltinDefaultRuleID {
		return ruleResult(input.Config, rule), true, nil
	}
	if err := step.prepareMatch(config, rule); err != nil {
		return telemetry.RuleTestResult{}, false, err
	}
	if matched, err := step.match.match(ctx, input); matched || err != nil {
		return ruleResult(input.Config, rule), matched, err
	}
	if _, err := netip.ParseAddr(input.Host); err != nil {
		if !routing.NeedsResolve(rule) {
			return telemetry.RuleTestResult{}, false, nil
		}
		if err := step.prepareResolve(config, rule); err != nil {
			return telemetry.RuleTestResult{}, false, err
		}
		if uncertain, err := step.resolve.match(ctx, input); uncertain || err != nil {
			return telemetry.RuleTestResult{MatchedRuleID: rule.ID, MatchedRuleName: rule.Name, Chain: []string{}, Stage: "dns-required"}, uncertain, err
		}
	}
	return telemetry.RuleTestResult{}, false, nil
}
