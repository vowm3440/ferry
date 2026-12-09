package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"ferry/internal/safefetch"
	"ferry/internal/spec"
)

type PackExportSet struct {
	ID         string `json:"id"`
	RouteRules int    `json:"routeRules"`
	DNSRules   int    `json:"dnsRules"`
}

type PackExportReview struct {
	Revision    string          `json:"revision"`
	RuleSets    []PackExportSet `json:"ruleSets"`
	ProbeGroups []string        `json:"probeGroups"`
}

type PackExportOptions struct {
	Revision string `json:"revision"`
	// Exactly one decision per sensitive rule set. An empty value omits its dependants.
	RuleSetURLs map[string]string `json:"ruleSetURLs"`
}

func (r *Rules) PreviewPackExport(_ context.Context) (PackExportReview, error) {
	return reviewPack(r.exportTemplate())
}

func (r *Rules) ExportPackWithOptions(_ context.Context, name, description string, options PackExportOptions) (string, error) {
	pack := r.exportTemplate()
	review, err := reviewPack(pack)
	if err != nil {
		return "", err
	}
	if options.Revision != review.Revision {
		return "", errors.New("配置已变化，请重新预览导出范围")
	}
	if err := applyExportChoices(&pack, review, options.RuleSetURLs); err != nil {
		return "", err
	}
	return encodeExport(pack, name, description)
}

func (r *Rules) exportTemplate() FerryPack {
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	cfg := r.session.config
	rules := extractUserRules(cfg.Rules)
	for i := range rules {
		rules[i].Apps = slices.Clone(rules[i].Apps)
		rules[i].Hosts = slices.Clone(rules[i].Hosts)
		rules[i].Ports = slices.Clone(rules[i].Ports)
	}
	return FerryPack{Format: ferryPackFormat, RuleSets: slices.Clone(cfg.RuleSets), AppGroups: cloneAppGroups(cfg.AppGroups),
		PreRules: rules, Groups: extractDynamicTemplateGroups(cfg.Groups), Hosts: cloneDNSHosts(cfg.DNS.Hosts),
		DNSServers: cloneDNSServers(cfg.DNS.Servers), DNSRules: cloneDNSRules(cfg.DNS.Rules)}
}

func reviewPack(pack FerryPack) (PackExportReview, error) {
	raw, err := json.Marshal(pack)
	if err != nil {
		return PackExportReview{}, errors.New("无法预览配置包")
	}
	digest := sha256.Sum256(raw)
	review := PackExportReview{Revision: hex.EncodeToString(digest[:]), RuleSets: []PackExportSet{}, ProbeGroups: []string{}}
	for _, rs := range pack.RuleSets {
		if !privateExportURL(rs.URL) {
			continue
		}
		ref := spec.CustomRuleSetPrefix + rs.ID
		item := PackExportSet{ID: rs.ID}
		for _, rule := range pack.PreRules {
			if slices.Contains(rule.Hosts, ref) {
				item.RouteRules++
			}
		}
		for _, rule := range pack.PostRules {
			if slices.Contains(rule.Hosts, ref) {
				item.RouteRules++
			}
		}
		for _, rule := range pack.DNSRules {
			if slices.Contains(rule.Domains, ref) {
				item.DNSRules++
			}
		}
		review.RuleSets = append(review.RuleSets, item)
	}
	for _, g := range pack.Groups {
		if privateExportURL(g.TestURL) {
			review.ProbeGroups = append(review.ProbeGroups, g.ID)
		}
	}
	return review, nil
}

func privateExportURL(raw string) bool { return strings.ContainsAny(raw, "?#") }

func applyExportChoices(pack *FerryPack, review PackExportReview, choices map[string]string) error {
	if len(choices) != len(review.RuleSets) {
		return errors.New("请确认每个私有规则集的导出方式")
	}
	omitted := map[string]bool{}
	for _, risk := range review.RuleSets {
		replacement, ok := choices[risk.ID]
		if !ok {
			return errors.New("规则集的导出选择已过期")
		}
		if replacement == "" {
			omitted[spec.CustomRuleSetPrefix+risk.ID] = true
			continue
		}
		if _, err := safefetch.PublicSubscriptionURL(replacement, ""); err != nil || privateExportURL(replacement) || !spec.ValidRuleSetURL(replacement) {
			return errors.New("替代地址须为不带查询串或片段的公网 HTTPS .srs 地址")
		}
	}
	pack.RuleSets = slices.DeleteFunc(pack.RuleSets, func(rs spec.RuleSet) bool { return omitted[spec.CustomRuleSetPrefix+rs.ID] })
	for i, rs := range pack.RuleSets {
		if u, ok := choices[rs.ID]; ok {
			pack.RuleSets[i].URL = u
		}
	}
	omitRule := func(r spec.Rule) bool { return referencesOmitted(r.Hosts, omitted) }
	pack.PreRules = slices.DeleteFunc(pack.PreRules, omitRule)
	pack.PostRules = slices.DeleteFunc(pack.PostRules, omitRule)
	pack.DNSRules = slices.DeleteFunc(pack.DNSRules, func(r spec.DNSRule) bool { return referencesOmitted(r.Domains, omitted) })
	for i, g := range pack.Groups {
		if privateExportURL(g.TestURL) {
			pack.Groups[i].TestURL = ""
		}
	}
	return nil
}

func referencesOmitted(refs []string, omitted map[string]bool) bool {
	for _, ref := range refs {
		if omitted[ref] {
			return true
		}
	}
	return false
}
