package rulesets

import (
	"slices"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badjson"
	"github.com/sagernet/sing/common/json/badoption"
)

func clonePlainRuleSet(source option.PlainRuleSet) option.PlainRuleSet {
	result := option.PlainRuleSet{Rules: make([]option.HeadlessRule, len(source.Rules))}
	for index, rule := range source.Rules {
		result.Rules[index] = cloneHeadlessRule(rule)
	}
	return result
}

func cloneHeadlessRule(source option.HeadlessRule) option.HeadlessRule {
	result := source
	if source.Type == "logical" {
		result.LogicalOptions.Rules = make([]option.HeadlessRule, len(source.LogicalOptions.Rules))
		for index, rule := range source.LogicalOptions.Rules {
			result.LogicalOptions.Rules[index] = cloneHeadlessRule(rule)
		}
		return result
	}
	result.DefaultOptions = cloneDefaultHeadlessRule(source.DefaultOptions)
	return result
}

func cloneDefaultHeadlessRule(source option.DefaultHeadlessRule) option.DefaultHeadlessRule {
	result := source
	result.QueryType = slices.Clone(source.QueryType)
	result.Network = slices.Clone(source.Network)
	result.Domain = slices.Clone(source.Domain)
	result.DomainSuffix = slices.Clone(source.DomainSuffix)
	result.DomainKeyword = slices.Clone(source.DomainKeyword)
	result.DomainRegex = slices.Clone(source.DomainRegex)
	result.SourceIPCIDR = slices.Clone(source.SourceIPCIDR)
	result.IPCIDR = slices.Clone(source.IPCIDR)
	result.SourcePort = slices.Clone(source.SourcePort)
	result.SourcePortRange = slices.Clone(source.SourcePortRange)
	result.Port = slices.Clone(source.Port)
	result.PortRange = slices.Clone(source.PortRange)
	result.ProcessName = slices.Clone(source.ProcessName)
	result.ProcessPath = slices.Clone(source.ProcessPath)
	result.ProcessPathRegex = slices.Clone(source.ProcessPathRegex)
	result.PackageName = slices.Clone(source.PackageName)
	result.PackageNameRegex = slices.Clone(source.PackageNameRegex)
	result.NetworkType = slices.Clone(source.NetworkType)
	result.WIFISSID = slices.Clone(source.WIFISSID)
	result.WIFIBSSID = slices.Clone(source.WIFIBSSID)
	result.DefaultInterfaceAddress = clonePrefixables(source.DefaultInterfaceAddress)
	result.NetworkInterfaceAddress = clonePrefixMap(source.NetworkInterfaceAddress)
	result.AdGuardDomain = slices.Clone(source.AdGuardDomain)
	return result
}

func clonePrefixables(source badoption.Listable[*badoption.Prefixable]) badoption.Listable[*badoption.Prefixable] {
	if source == nil {
		return nil
	}
	result := make(badoption.Listable[*badoption.Prefixable], len(source))
	for index, prefix := range source {
		if prefix != nil {
			value := *prefix
			result[index] = &value
		}
	}
	return result
}

func clonePrefixMap[K comparable](source *badjson.TypedMap[K, badoption.Listable[*badoption.Prefixable]]) *badjson.TypedMap[K, badoption.Listable[*badoption.Prefixable]] {
	if source == nil {
		return nil
	}
	result := new(badjson.TypedMap[K, badoption.Listable[*badoption.Prefixable]])
	for _, entry := range source.Entries() {
		result.Put(entry.Key, clonePrefixables(entry.Value))
	}
	return result
}
