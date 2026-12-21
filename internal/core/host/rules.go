package host

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"

	"ferry/internal/core/compile"
	"ferry/internal/memctl"
	"ferry/internal/routing"
	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	sbrule "github.com/sagernet/sing-box/route/rule"
	corejson "github.com/sagernet/sing/common/json"
)

// TestRule is a simulation of rule mode. It does not dial destinations or make
// DNS requests; unresolved addresses are explicitly reported as indeterminate.
func (h *Host) TestRule(ctx context.Context, input telemetry.RuleTestRequest) (result telemetry.RuleTestResult, err error) {
	if err := input.Config.Validate(); err != nil {
		return telemetry.RuleTestResult{}, err
	}
	if !policy.Host(input.Host) || input.Port < 1 || input.Port > 65535 || len(input.App) > 32768 || strings.ContainsAny(input.App, "\x00\r\n") || (input.Network != "tcp" && input.Network != "udp") {
		return telemetry.RuleTestResult{}, errors.New("规则测试的应用、主机、端口或网络类型无效")
	}
	if guard, matched, err := matchPrivacyGuard(ctx, input); matched || err != nil {
		return guard, err
	}
	if len(input.Config.ReferencedRuleSets()) > 0 {
		defer memctl.ReclaimAsync()
	}
	ctx, state, err := h.ruleTestContext(ctx, input.Config, input)
	if err != nil {
		return telemetry.RuleTestResult{}, err
	}
	defer func() {
		if closeErr := state.Close(); closeErr != nil && err == nil {
			result = telemetry.RuleTestResult{}
			err = closeErr
		}
	}()
	defaults := spec.DefaultRules()
	rules := []spec.Rule{defaults[0]}
	for _, r := range input.Config.Rules {
		if !r.Pinned {
			rules = append(rules, r)
		}
	}
	rules = append(rules, defaults[1])
	for _, r := range rules {
		if ctx.Err() != nil {
			return telemetry.RuleTestResult{}, errCanceled
		}
		if !r.Enabled {
			continue
		}
		result, matched, err := evaluateRule(ctx, input, r)
		if err != nil {
			return telemetry.RuleTestResult{}, err
		}
		if matched {
			return result, nil
		}
	}
	return telemetry.RuleTestResult{}, errors.New("规则测试未找到默认规则")
}

func matchPrivacyGuard(ctx context.Context, input telemetry.RuleTestRequest) (telemetry.RuleTestResult, bool, error) {
	for _, guard := range compile.PrivacyGuards(input.Config) {
		matched, err := matchOptions(ctx, guard.Rule, input)
		if err != nil {
			return telemetry.RuleTestResult{}, false, err
		}
		if matched {
			return rejectionResult("", guard.Name), true, nil
		}
	}
	return telemetry.RuleTestResult{}, false, nil
}

func rejectionResult(id, name string) telemetry.RuleTestResult {
	return telemetry.RuleTestResult{MatchedRuleID: id, MatchedRuleName: name, Action: "block", OutboundTag: "REJECT", Chain: []string{"REJECT"}, Stage: "matched"}
}

func evaluateRule(ctx context.Context, input telemetry.RuleTestRequest, r spec.Rule) (telemetry.RuleTestResult, bool, error) {
	apps, err := input.Config.ExpandApps(r.Apps)
	if err != nil {
		return telemetry.RuleTestResult{}, false, err
	}
	reject := routing.BuildRejectQUICValidated(input.Config, r, apps)
	if reject != nil {
		matched, err := matchOptions(ctx, reject, input)
		if err != nil {
			return telemetry.RuleTestResult{}, false, err
		}
		if matched {
			return rejectionResult(r.ID, r.Name+" (屏蔽 QUIC)"), true, nil
		}
	}
	value := routing.BuildValidated(input.Config, r, apps)
	matched := r.ID == "builtin-default"
	if !matched {
		matched, err = matchOptions(ctx, value, input)
	}
	if err != nil {
		return telemetry.RuleTestResult{}, false, err
	}
	if matched {
		return ruleResult(input.Config, r), true, nil
	}
	if _, err := netip.ParseAddr(input.Host); err != nil && routing.NeedsResolve(r) {
		resolve := routing.BuildResolveValidated(input.Config, r, apps)
		if resolve != nil {
			delete(resolve, "server")
			delete(resolve, "strategy")
			resolve["action"] = "route"
			resolve["outbound"] = "__direct"
			uncertain, err := matchOptions(ctx, resolve, input)
			if err != nil {
				return telemetry.RuleTestResult{}, false, err
			}
			if uncertain {
				return telemetry.RuleTestResult{MatchedRuleID: r.ID, MatchedRuleName: r.Name, Chain: []string{}, Stage: "dns-required"}, true, nil
			}
		}
	}
	return telemetry.RuleTestResult{}, false, nil
}

func matchOptions(ctx context.Context, value map[string]any, input telemetry.RuleTestRequest) (bool, error) {
	if err := resolveTestSets(ctx, value, input); err != nil {
		return false, err
	}
	// sing-box requires a condition even for an action-only match-all rule.
	if actionOnly(value) {
		value["network"] = []string{"tcp", "udp"}
	}
	data, err := json.Marshal(value)
	if err != nil {
		return false, errors.New("规则无法编码")
	}
	var options option.Rule
	if corejson.UnmarshalContext(ctx, data, &options) != nil {
		return false, errors.New("内核不支持此规则")
	}
	rule, err := sbrule.NewRule(ctx, log.NewNOPFactory().NewLogger("rule-test"), options, false)
	if err != nil {
		return false, errors.New("内核无法构造测试规则")
	}
	metadata := testRuleMetadata(ctx, input)
	matched := rule.Match(metadata)
	if err := rule.Close(); err != nil {
		return false, errors.New("规则测试清理失败")
	}
	return matched, nil
}

func ruleTestInbound(s spec.RunSpec) string {
	if s.Inbound.Tun.Enabled {
		return "__tun"
	}
	return "__mixed"
}

func actionOnly(value map[string]any) bool {
	for key := range value {
		if key != "action" && key != "outbound" && key != "tls_fragment" && key != "tls_record_fragment" {
			return false
		}
	}
	return true
}

func ruleResult(s spec.RunSpec, r spec.Rule) telemetry.RuleTestResult {
	tag := r.TargetID
	if r.Action == "direct" || r.Action == "direct_fragment" {
		tag = "__direct"
	}
	if r.Action == "block" {
		tag = "REJECT"
	}
	if r.Action == "proxy" {
		tag = routing.OutboundTag(s, r.TargetID)
	}
	if r.ID == spec.BuiltinDefaultRuleID && len(s.Groups) > 0 {
		tag = s.Groups[0].ID
	}
	return telemetry.RuleTestResult{MatchedRuleID: r.ID, MatchedRuleName: r.Name, Action: r.Action, OutboundTag: tag, Chain: []string{tag}, Stage: "matched"}
}
