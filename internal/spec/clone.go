package spec

import "slices"

// Clone returns an independently mutable configuration, preserving absent and empty arrays.
func (s RunSpec) Clone() RunSpec {
	s.Nodes = CloneNodes(s.Nodes)
	s.Groups = CloneGroups(s.Groups)
	s.Rules = CloneRules(s.Rules)
	s.AppGroups = slices.Clone(s.AppGroups)
	for i := range s.AppGroups {
		s.AppGroups[i].Apps = slices.Clone(s.AppGroups[i].Apps)
	}
	s.RuleSets = slices.Clone(s.RuleSets)
	if s.AdFiltering != nil {
		ad := *s.AdFiltering
		ad.Categories = slices.Clone(ad.Categories)
		ad.AllowDomains = slices.Clone(ad.AllowDomains)
		ad.CustomBlockDomains = slices.Clone(ad.CustomBlockDomains)
		ad.CustomLists = slices.Clone(ad.CustomLists)
		s.AdFiltering = &ad
	}
	s.Inbound.Tun.Excludes = slices.Clone(s.Inbound.Tun.Excludes)
	s.Inbound.ExtraInbounds = slices.Clone(s.Inbound.ExtraInbounds)
	s.DNS = s.DNS.Clone()
	return s
}

func CloneNodes(nodes []Node) []Node {
	out := slices.Clone(nodes)
	for i := range out {
		out[i].Outbound = slices.Clone(out[i].Outbound)
	}
	return out
}

func CloneGroups(groups []Group) []Group {
	out := slices.Clone(groups)
	for i := range out {
		out[i].Members = slices.Clone(out[i].Members)
		out[i].SourceSubIDs = slices.Clone(out[i].SourceSubIDs)
	}
	return out
}

func CloneRules(rules []Rule) []Rule {
	out := slices.Clone(rules)
	for i := range out {
		out[i].Apps = slices.Clone(out[i].Apps)
		out[i].Hosts = slices.Clone(out[i].Hosts)
		out[i].Ports = slices.Clone(out[i].Ports)
	}
	return out
}

func (d DNS) Clone() DNS {
	d.Servers = slices.Clone(d.Servers)
	d.Rules = slices.Clone(d.Rules)
	for i := range d.Rules {
		d.Rules[i].Domains = slices.Clone(d.Rules[i].Domains)
	}
	d.Hosts = slices.Clone(d.Hosts)
	for i := range d.Hosts {
		d.Hosts[i].IPs = slices.Clone(d.Hosts[i].IPs)
	}
	d.FakeIPFilter = slices.Clone(d.FakeIPFilter)
	d.DHCPIntranet = slices.Clone(d.DHCPIntranet)
	for i := range d.DHCPIntranet {
		d.DHCPIntranet[i].Suffixes = slices.Clone(d.DHCPIntranet[i].Suffixes)
	}
	return d
}
