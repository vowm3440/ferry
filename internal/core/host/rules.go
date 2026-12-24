package host

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"ferry/internal/memctl"
	"ferry/internal/routing"
	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"ferry/internal/telemetry"
)

// TestRule is a simulation of rule mode. It does not dial destinations or make
// DNS requests; unresolved addresses are explicitly reported as indeterminate.
func (h *Host) TestRule(ctx context.Context, input telemetry.RuleTestRequest) (result telemetry.RuleTestResult, err error) {
	plan, err := h.testPlans.get(input.Config)
	if err != nil {
		return telemetry.RuleTestResult{}, err
	}
	if !policy.Host(input.Host) || input.Port < 1 || input.Port > 65535 || len(input.App) > 32768 || strings.ContainsAny(input.App, "\x00\r\n") || (input.Network != "tcp" && input.Network != "udp") {
		return telemetry.RuleTestResult{}, errors.New("规则测试的应用、主机、端口或网络类型无效")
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
	for _, guard := range plan.guards {
		if matched, err := guard.template.match(ctx, input); matched || err != nil {
			return rejectionResult("", guard.name), err
		}
	}
	if input.Config.Mode != "direct" && plan.adBlock.encoded != nil {
		if matched, err := plan.adBlock.match(ctx, input); matched || err != nil {
			return rejectionResult("adfilter", "广告与跟踪拦截"), err
		}
	}
	for i := range plan.rules {
		if ctx.Err() != nil {
			return telemetry.RuleTestResult{}, errCanceled
		}
		result, matched, err := plan.rules[i].evaluate(ctx, input.Config, input)
		if err != nil {
			return telemetry.RuleTestResult{}, err
		}
		if matched {
			return result, nil
		}
	}
	return telemetry.RuleTestResult{}, errors.New("规则测试未找到默认规则")
}

func rejectionResult(id, name string) telemetry.RuleTestResult {
	return telemetry.RuleTestResult{MatchedRuleID: id, MatchedRuleName: name, Action: "block", OutboundTag: "REJECT", Chain: []string{"REJECT"}, Stage: "matched"}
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
	metadata := testRuleMetadata(ctx, input)
	if state, ok := ctx.Value(ruleSetContextKey{}).(*testRuleContext); ok && state.host.ruleCache != nil {
		lease, err := state.host.ruleCache.acquire(ctx, data)
		if err != nil {
			return false, err
		}
		defer lease.Release()
		return lease.match(metadata), nil
	}
	rule, err := compileTestRule(ctx, data)
	if err != nil {
		return false, err
	}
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
