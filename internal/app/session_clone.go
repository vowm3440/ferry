package app

import (
	"ferry/internal/spec"
	"slices"
)

func (v SettingsValue) clone() SettingsValue {
	v.AdFiltering = cloneAdFiltering(v.AdFiltering)
	v.ExtraInbounds = slices.Clone(v.ExtraInbounds)
	v.Tun.Excludes = slices.Clone(v.Tun.Excludes)
	d := spec.DNS{Servers: v.DNS.Servers, Rules: v.DNS.Rules, Hosts: v.DNS.Hosts, FakeIPFilter: v.DNS.FakeIPFilter}.Clone()
	v.DNS.Servers, v.DNS.Rules, v.DNS.Hosts, v.DNS.FakeIPFilter = d.Servers, d.Rules, d.Hosts, d.FakeIPFilter
	v.Scenes = slices.Clone(v.Scenes)
	for i := range v.Scenes {
		sc := &v.Scenes[i]
		sc.SSIDs = slices.Clone(sc.SSIDs)
		sc.Subnets = slices.Clone(sc.Subnets)
		sc.Gateways = slices.Clone(sc.Gateways)
		sc.ToggleRuleSetIDs = slices.Clone(sc.ToggleRuleSetIDs)
		if sc.EnableIntranetDNS != nil {
			enabled := *sc.EnableIntranetDNS
			sc.EnableIntranetDNS = &enabled
		}
	}
	return v
}

func (s Subscription) clone() Subscription {
	s.Warnings = slices.Clone(s.Warnings)
	s.Skipped = slices.Clone(s.Skipped)
	return s
}

func (s subscription) saved() savedSubscription {
	return savedSubscription{
		ShadowedNodeIDs: slices.Clone(s.shadowedNodeIDs),
		SourceRefs:      slices.Clone(s.sourceRefs),
		View:            s.view.clone(), NodeIDs: slices.Clone(s.nodeIDs), RawNodes: spec.CloneNodes(s.rawNodes),
		GroupIDs: slices.Clone(s.groupIDs), RawGroups: spec.CloneGroups(s.rawGroups), URL: s.url, CustomUA: s.customUA, Filter: s.filter,
	}
}

func (s savedSubscription) restored() subscription {
	view := s.View.clone()
	view.Filter = s.Filter
	return subscription{shadowedNodeIDs: slices.Clone(s.ShadowedNodeIDs), sourceRefs: slices.Clone(s.SourceRefs), view: view, nodeIDs: slices.Clone(s.NodeIDs), rawNodes: spec.CloneNodes(s.RawNodes),
		groupIDs: slices.Clone(s.GroupIDs), rawGroups: spec.CloneGroups(s.RawGroups), url: s.URL, customUA: s.CustomUA, filter: s.Filter}
}
