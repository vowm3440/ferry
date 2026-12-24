package spec

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"unicode"

	"ferry/internal/spec/policy"
)

var defaultAdCategories = map[string][]string{
	"basic":    {"ads"},
	"optimal":  {"ads", "privacy", "malware"},
	"complete": {"ads", "privacy", "malware", "annoyances", "cn"},
}

func (s RunSpec) EffectiveAdMode() string {
	if s.AdFiltering == nil || s.AdFiltering.Mode == "" {
		return "off"
	}
	return s.AdFiltering.Mode
}

func (s RunSpec) EffectiveAdCategories() []string {
	if s.AdFiltering == nil || s.EffectiveAdMode() == "off" {
		return nil
	}
	if s.AdFiltering.Categories != nil {
		return slices.Clone(s.AdFiltering.Categories)
	}
	return slices.Clone(defaultAdCategories[s.EffectiveAdMode()])
}

func AdCategoryRuleSetID(category string) string {
	switch category {
	case "ads":
		return "ads"
	case "privacy":
		return "ads-privacy"
	case "malware":
		return "ads-malware"
	case "annoyances":
		return "ads-annoyances"
	case "cn":
		return "ads-cn"
	default:
		return ""
	}
}

func (s RunSpec) AdFilteringActive() bool {
	if s.EffectiveAdMode() == "off" || s.AdFiltering == nil {
		return false
	}
	if len(s.EffectiveAdCategories()) > 0 || len(s.AdFiltering.CustomBlockDomains) > 0 {
		return true
	}
	for _, list := range s.AdFiltering.CustomLists {
		if list.Enabled {
			return true
		}
	}
	return false
}

func (s *RunSpec) NormalizeAdFiltering() {
	if s.AdFiltering == nil {
		return
	}
	s.AdFiltering.AllowDomains = normalizeAdDomains(s.AdFiltering.AllowDomains)
	s.AdFiltering.CustomBlockDomains = normalizeAdDomains(s.AdFiltering.CustomBlockDomains)
	s.AdFiltering.Categories = slices.Clone(s.AdFiltering.Categories)
	s.AdFiltering.CustomLists = slices.Clone(s.AdFiltering.CustomLists)
}

func normalizeAdDomains(values []string) []string {
	seen := make(map[string]bool, len(values))
	result := make([]string, 0, len(values))
	for _, raw := range values {
		value := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}

func (s RunSpec) validateAdFiltering() error {
	if s.AdFiltering == nil {
		return nil
	}
	if !oneOf(s.AdFiltering.Mode, "", "off", "basic", "optimal", "complete") {
		return errors.New("广告拦截模式无效")
	}
	if len(s.AdFiltering.AllowDomains) > MaxAdAllowDomains || len(s.AdFiltering.CustomBlockDomains) > MaxAdBlockDomains {
		return errors.New("广告拦截域名数量超过限制")
	}
	if err := validateAdDomains(s.AdFiltering.AllowDomains); err != nil {
		return err
	}
	if err := validateAdDomains(s.AdFiltering.CustomBlockDomains); err != nil {
		return err
	}
	if len(s.AdFiltering.Categories) > 5 {
		return errors.New("广告拦截分类数量超过限制")
	}
	seen := make(map[string]bool, len(s.AdFiltering.Categories))
	for _, category := range s.AdFiltering.Categories {
		if AdCategoryRuleSetID(category) == "" || seen[category] {
			return errors.New("广告拦截分类无效或重复")
		}
		seen[category] = true
	}
	if len(s.AdFiltering.CustomLists) > MaxAdCustomLists {
		return errors.New("广告拦截自定义列表数量超过限制")
	}
	seenLists := make(map[string]bool, len(s.AdFiltering.CustomLists))
	for _, list := range s.AdFiltering.CustomLists {
		if ValidRuleSetID(list.ID) {
			return errors.New("广告拦截自定义列表标识与内置规则集重复")
		}
		if seenLists[list.ID] {
			return errors.New("广告拦截自定义列表标识重复")
		}
		for _, existing := range s.RuleSets {
			if existing.ID == list.ID {
				return errors.New("广告拦截列表标识与自定义规则集重复")
			}
		}
		seenLists[list.ID] = true
		if err := ValidateRuleSet(RuleSet{ID: list.ID, Name: list.Name, URL: list.URL, AutoUpdate: list.AutoUpdate, UpdateHours: list.UpdateHours}); err != nil {
			return err
		}
	}
	return nil
}

// ValidateAdDomain checks that a single domain is valid for ad-filtering lists.
func ValidateAdDomain(domain string) error {
	return validateAdDomains([]string{domain})
}

func validateAdDomains(values []string) error {
	for _, raw := range values {
		value := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if len(value) == 0 || len(value) > 253 || strings.ContainsFunc(value, unicode.IsControl) || !policy.Host(value) {
			return errors.New("广告拦截域名无效")
		}
		if _, err := netip.ParseAddr(value); err == nil {
			return errors.New("广告拦截列表仅支持域名")
		}
	}
	return nil
}
