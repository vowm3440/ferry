package host

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"ferry/internal/core/rulesets"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
	M "github.com/sagernet/sing/common/metadata"
)

// NewWithRuleSets uses a trusted host-selected cache directory, never a path
// received through the GUI protocol. New() remains usable without a catalogue.
func NewWithRuleSets(root string) *Host {
	h := New()
	h.ruleSets = rulesets.NewWithBundled(root)
	if filepath.IsAbs(root) {
		h.cachePath = filepath.Join(filepath.Dir(filepath.Clean(root)), "cache.db")
	}
	return h
}

func (h *Host) RuleSetList(context.Context) ([]telemetry.RuleSetInfo, error) {
	if h.ruleSets == nil {
		return nil, userError("规则集缓存未初始化")
	}
	result := []telemetry.RuleSetInfo{}
	for _, v := range h.ruleSets.List() {
		result = append(result, telemetry.RuleSetInfo{
			ID: v.ID, Name: v.Name, URL: v.URL, UpdatedAt: v.UpdatedAt, SizeBytes: v.SizeBytes,
			Status: v.Status, Custom: v.Custom, AutoUpdate: v.AutoUpdate, UpdateHours: v.UpdateHours,
		})
	}
	return result, nil
}

func (h *Host) RuleSetUpdate(ctx context.Context, id string) error {
	if h.ruleSets == nil {
		return userError("规则集缓存未初始化")
	}
	if err := h.ruleSets.Update(ctx, id); err != nil {
		return userError(err.Error())
	}
	return nil
}

func (h *Host) RuleSetSync(_ context.Context, sets []spec.RuleSet) error {
	if h.ruleSets == nil {
		return userError("规则集缓存未初始化")
	}
	if err := h.ruleSets.SyncCustom(sets); err != nil {
		return userError(err.Error())
	}
	return nil
}

func (h *Host) RuleSetDelete(_ context.Context, id string) error {
	if h.ruleSets == nil {
		return userError("规则集缓存未初始化")
	}
	if err := h.ruleSets.Delete(id); err != nil {
		return userError(err.Error())
	}
	return nil
}

func (h *Host) RuleSetSetMirror(_ context.Context, prefix string) error {
	if h.ruleSets == nil {
		return userError("规则集缓存未初始化")
	}
	if err := h.ruleSets.SetMirrorPrefix(prefix); err != nil {
		return userError(err.Error())
	}
	return nil
}

func (h *Host) loadRuleSets(s spec.RunSpec, options *option.Options, needsBridge bool) error {
	dnsSets := dnsReferencedRuleSets(s)
	for _, id := range s.ReferencedRuleSets() {
		if h.ruleSets == nil {
			return userError("规则引用的离线资源未安装，请先下载规则集")
		}
		plain, err := h.ruleSets.LoadForSpec(id, s.RuleSetDefinitions())
		// Preserve offline bootstrap for a standalone core. A child process
		// requires every referenced set to be available before it starts.
		if !needsBridge && errors.Is(err, os.ErrNotExist) && !spec.ValidRuleSetID(id) {
			h.logs.WriteMessage(log.LevelWarn, fmt.Sprintf("Rule set %s is not downloaded. An empty set is used for this run. Update it from the Rule Sets page after the core starts.", id))
			plain, err = placeholderRuleSet(), nil
		}
		if err != nil {
			return userError("离线规则集缺失或无效，请在规则集页面下载后重试")
		}
		if dnsSets[id] && !ruleSetAllowedForDNS(plain.Rules) {
			return userError("分流 DNS 规则仅支持域名规则集，不能引用包含 IP 条件的自定义规则集")
		}
		options.Route.RuleSet = append(options.Route.RuleSet, option.RuleSet{Type: "inline", Tag: badoption.Listable[string]{id}, InlineOptions: plain})
	}
	return nil
}

func placeholderRuleSet() option.PlainRuleSet {
	return option.PlainRuleSet{Rules: []option.HeadlessRule{{
		Type: C.RuleTypeDefault, DefaultOptions: option.DefaultHeadlessRule{Domain: []string{"unfetched-ruleset.invalid"}},
	}}}
}

func dnsReferencedRuleSets(s spec.RunSpec) map[string]bool {
	out := map[string]bool{}
	for _, r := range s.DNS.Rules {
		if !r.Enabled {
			continue
		}
		for _, item := range r.Domains {
			if id, ok := s.RuleSetID(item); ok {
				out[id] = true
			}
		}
	}
	return out
}

func ruleSetAllowedForDNS(rules []option.HeadlessRule) bool {
	hasDomain := false
	for _, r := range rules {
		if r.Type == C.RuleTypeLogical {
			if !ruleSetAllowedForDNS(r.LogicalOptions.Rules) {
				return false
			}
			hasDomain = true
			continue
		}
		d := r.DefaultOptions
		if len(d.IPCIDR) > 0 || len(d.SourceIPCIDR) > 0 || d.IPSet != nil || d.SourceIPSet != nil {
			return false
		}
		if d.DomainMatcher != nil || d.AdGuardDomainMatcher != nil || len(d.Domain) > 0 || len(d.DomainSuffix) > 0 || len(d.DomainKeyword) > 0 || len(d.DomainRegex) > 0 {
			hasDomain = true
		}
	}
	return hasDomain
}

// resolveSafeProxyOutbound unwraps selector/urltest groups to the active leaf
// outbound and rejects direct/block/dns leaves so LocalSystem rule-set fetches
// can never be redirected to localhost or LAN via DNS rebinding.
func resolveSafeProxyOutbound(b *box.Box, tag string) (adapter.Outbound, bool) {
	if b == nil || b.Outbound() == nil {
		return nil, false
	}
	cur, ok := b.Outbound().Outbound(tag)
	for depth := 0; ok && cur != nil && depth < 16; depth++ {
		if grp, isGroup := cur.(adapter.OutboundGroup); isGroup {
			cur = grp.Selected("tcp")
			continue
		}
		switch cur.Type() {
		case "direct", "block", "dns":
			return nil, false
		default:
			return cur, true
		}
	}
	return nil, false
}

func safeRuleSetProxyDialer(running *instance) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if running == nil || running.box == nil || running.defaultProxyTag == "" {
		return nil
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		out, ok := resolveSafeProxyOutbound(running.box, running.defaultProxyTag)
		if !ok {
			return nil, errors.New("active proxy outbound is direct or unavailable")
		}
		return out.DialContext(ctx, network, M.ParseSocksaddr(addr))
	}
}
