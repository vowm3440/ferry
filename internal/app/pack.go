package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"ferry/internal/spec"
)

const (
	ferryPackFormat   = "ferry-pack-v1"
	ferryPackMaxBytes = 512 << 10
)

type FerryPack struct {
	Format      string           `json:"format"`
	Name        string           `json:"name"`
	Description string           `json:"description,omitempty"`
	RuleSets    []spec.RuleSet   `json:"ruleSets,omitempty"`
	AppGroups   []spec.AppGroup  `json:"appGroups,omitempty"`
	PreRules    []spec.Rule      `json:"preRules,omitempty"`
	PostRules   []spec.Rule      `json:"postRules,omitempty"`
	Groups      []spec.Group     `json:"groups,omitempty"`
	Hosts       []spec.HostEntry `json:"hosts,omitempty"`
	DNSServers  []spec.DNSServer `json:"dnsServers,omitempty"`
	DNSRules    []spec.DNSRule   `json:"dnsRules,omitempty"`
}

type PackPreview struct {
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	RuleSetCount   int      `json:"ruleSetCount"`
	AppGroupCount  int      `json:"appGroupCount"`
	PreRuleCount   int      `json:"preRuleCount"`
	PostRuleCount  int      `json:"postRuleCount"`
	GroupCount     int      `json:"groupCount"`
	HostCount      int      `json:"hostCount"`
	DNSServerCount int      `json:"dnsServerCount"`
	DNSRuleCount   int      `json:"dnsRuleCount"`
	Warnings       []string `json:"warnings,omitempty"`
}

type PackImportResult struct {
	AddedRules      int `json:"addedRules"`
	AddedRuleSets   int `json:"addedRuleSets"`
	AddedAppGroups  int `json:"addedAppGroups"`
	AddedGroups     int `json:"addedGroups"`
	AddedHosts      int `json:"addedHosts"`
	AddedDNSServers int `json:"addedDnsServers"`
	AddedDNSRules   int `json:"addedDnsRules"`
}

// ExportPack exports credential-free routing rules, rule-sets, app groups,
// dynamic regex strategy templates, custom DNS, and static Hosts as .ferry-pack.json.
func (r *Rules) ExportPack(_ context.Context, name, description string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Ferry 分流配置包"
	}
	if len(name) > 128 || len(description) > 512 || strings.ContainsFunc(name+description, unicode.IsControl) {
		return "", errors.New("配置包名称或说明无效")
	}
	r.session.mu.Lock()
	cfg := r.session.snapshot().Config
	r.session.mu.Unlock()
	pack := FerryPack{
		Format:      ferryPackFormat,
		Name:        name,
		Description: strings.TrimSpace(description),
		RuleSets:    cfg.RuleSets,
		AppGroups:   cfg.AppGroups,
		PreRules:    extractUserRules(cfg.Rules),
		Groups:      extractDynamicTemplateGroups(cfg.Groups),
		Hosts:       cfg.DNS.Hosts,
		DNSServers:  cfg.DNS.Servers,
		DNSRules:    cfg.DNS.Rules,
	}
	data, err := json.MarshalIndent(pack, "", "  ")
	if err != nil || len(data) > ferryPackMaxBytes {
		return "", errors.New("无法生成配置包或体积超过 512 KiB")
	}
	return string(data), nil
}

func (r *Rules) PreviewPack(_ context.Context, content string) (PackPreview, error) {
	pack, err := decodeFerryPack(content)
	if err != nil {
		return PackPreview{}, err
	}
	warnings := []string{}
	if len(pack.Groups) > 0 {
		warnings = append(warnings, "动态正则策略组将在导入后自动匹配当前订阅节点")
	}
	if len(pack.RuleSets) > 0 {
		warnings = append(warnings, "包含自定义远程规则集，导入后请在「规则集」页更新下载")
	}
	if len(pack.DNSServers) > 0 && r.hasDuplicateDNSServerID(pack.DNSServers) {
		warnings = append(warnings, "包含与本地同 ID 的自定义 DNS 服务器，导入时将保留本地配置")
	}
	return PackPreview{
		Name: pack.Name, Description: pack.Description,
		RuleSetCount: len(pack.RuleSets), AppGroupCount: len(pack.AppGroups),
		PreRuleCount: len(pack.PreRules), PostRuleCount: len(pack.PostRules),
		GroupCount: len(pack.Groups), HostCount: len(pack.Hosts),
		DNSServerCount: len(pack.DNSServers), DNSRuleCount: len(pack.DNSRules),
		Warnings: warnings,
	}, nil
}

func (r *Rules) hasDuplicateDNSServerID(incoming []spec.DNSServer) bool {
	r.session.mu.Lock()
	existing := r.session.config.DNS.Servers
	r.session.mu.Unlock()
	for _, srv := range incoming {
		if slices.ContainsFunc(existing, func(e spec.DNSServer) bool { return e.ID == srv.ID }) {
			return true
		}
	}
	return false
}

// ImportPack safely merges a validated .ferry-pack.json into the current RunSpec.
// mode may be "prepend" (default), "append", or "replace".
func (r *Rules) ImportPack(ctx context.Context, content, mode string) (PackImportResult, error) {
	pack, err := decodeFerryPack(content)
	if err != nil {
		return PackImportResult{}, err
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "prepend"
	}
	if mode != "prepend" && mode != "append" && mode != "replace" {
		return PackImportResult{}, errors.New("导入模式仅支持 prepend、append 或 replace")
	}
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	next := r.session.snapshot()
	res, err := mergePackIntoSession(&next, pack, mode)
	if err != nil {
		return PackImportResult{}, err
	}
	syncDynamicGroups(&next)
	next.Settings = fromSpec(next.Settings, next.Config)
	if err := next.Config.Validate(); err != nil {
		return PackImportResult{}, err
	}
	if err := validateImportedConfig(next.Config); err != nil {
		return PackImportResult{}, err
	}
	if err := r.session.reconfigure(ctx, next); err != nil {
		return PackImportResult{}, err
	}
	return res, nil
}

func decodeFerryPack(content string) (FerryPack, error) {
	raw := []byte(strings.TrimSpace(content))
	if len(raw) == 0 || len(raw) > ferryPackMaxBytes {
		return FerryPack{}, errors.New("配置包为空或超过 512 KiB 限制")
	}
	var pack FerryPack
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pack); err != nil || pack.Format != ferryPackFormat {
		return FerryPack{}, errors.New("配置包格式无效，仅支持 ferry-pack-v1")
	}
	if strings.TrimSpace(pack.Name) == "" || len(pack.Name) > 128 || strings.ContainsFunc(pack.Name, unicode.IsControl) {
		return FerryPack{}, errors.New("配置包名称无效")
	}
	return pack, nil
}

func mergePackIntoSession(next *savedSession, pack FerryPack, mode string) (PackImportResult, error) {
	var res PackImportResult
	res.AddedRuleSets = mergePackRuleSets(&next.Config, pack.RuleSets)
	res.AddedAppGroups = mergePackAppGroups(&next.Config, pack.AppGroups)
	res.AddedGroups = mergePackGroups(&next.Config, pack.Groups)
	res.AddedHosts = mergePackHosts(&next.Config, pack.Hosts)
	res.AddedDNSServers, res.AddedDNSRules = mergePackDNS(&next.Config, pack.DNSServers, pack.DNSRules)
	addedRules, err := mergePackRules(&next.Config, pack.PreRules, pack.PostRules, mode)
	if err != nil {
		return PackImportResult{}, err
	}
	res.AddedRules = addedRules
	return res, nil
}

func extractUserRules(rules []spec.Rule) []spec.Rule {
	var out []spec.Rule
	for _, r := range rules {
		if !r.Pinned && r.ID != spec.BuiltinLANRuleID && r.ID != spec.BuiltinDefaultRuleID {
			out = append(out, r)
		}
	}
	return out
}

func extractDynamicTemplateGroups(groups []spec.Group) []spec.Group {
	var out []spec.Group
	for _, g := range groups {
		if isDynamicGroup(g) {
			cp := g
			cp.Members = []string{"__direct"}
			cp.SourceSubIDs = nil
			out = append(out, cp)
		}
	}
	return out
}

func mergePackRuleSets(cfg *spec.RunSpec, items []spec.RuleSet) int {
	added := 0
	for _, rs := range items {
		if !slices.ContainsFunc(cfg.RuleSets, func(e spec.RuleSet) bool { return e.ID == rs.ID }) {
			cfg.RuleSets = append(slices.Clone(cfg.RuleSets), rs)
			added++
		}
	}
	return added
}

func mergePackAppGroups(cfg *spec.RunSpec, items []spec.AppGroup) int {
	added := 0
	for _, ag := range items {
		if !slices.ContainsFunc(cfg.AppGroups, func(e spec.AppGroup) bool { return e.ID == ag.ID }) {
			cfg.AppGroups = append(slices.Clone(cfg.AppGroups), ag)
			added++
		}
	}
	return added
}

func mergePackGroups(cfg *spec.RunSpec, items []spec.Group) int {
	added := 0
	for _, g := range items {
		if !isDynamicGroup(g) {
			continue
		}
		if slices.ContainsFunc(cfg.Groups, func(e spec.Group) bool { return e.ID == g.ID || e.Name == g.Name }) {
			continue
		}
		g.Members = []string{"__direct"}
		g.SourceSubIDs = nil
		cfg.Groups = append(slices.Clone(cfg.Groups), g)
		added++
	}
	return added
}

func mergePackHosts(cfg *spec.RunSpec, items []spec.HostEntry) int {
	added := 0
	existing := map[string]bool{}
	for _, h := range cfg.DNS.Hosts {
		existing[strings.ToLower(h.Domain)] = true
	}
	for _, h := range items {
		key := strings.ToLower(strings.TrimSpace(h.Domain))
		if key != "" && !existing[key] {
			cfg.DNS.Hosts = append(slices.Clone(cfg.DNS.Hosts), h)
			existing[key] = true
			added++
		}
	}
	return added
}

func mergePackDNS(cfg *spec.RunSpec, servers []spec.DNSServer, rules []spec.DNSRule) (int, int) {
	addedSrv, addedRule := 0, 0
	for _, srv := range servers {
		if !slices.ContainsFunc(cfg.DNS.Servers, func(e spec.DNSServer) bool { return e.ID == srv.ID }) {
			cfg.DNS.Servers = append(slices.Clone(cfg.DNS.Servers), srv)
			addedSrv++
		}
	}
	for _, dr := range rules {
		if !slices.ContainsFunc(cfg.DNS.Rules, func(e spec.DNSRule) bool { return e.ID == dr.ID }) {
			cfg.DNS.Rules = append(slices.Clone(cfg.DNS.Rules), dr)
			addedRule++
		}
	}
	return addedSrv, addedRule
}

func mergePackRules(cfg *spec.RunSpec, pre, post []spec.Rule, mode string) (int, error) {
	defaults := spec.DefaultRules()
	existingUser := extractUserRules(cfg.Rules)
	if mode == "replace" {
		existingUser = nil
	}
	usedIDs := map[string]bool{spec.BuiltinLANRuleID: true, spec.BuiltinDefaultRuleID: true}
	for _, r := range existingUser {
		usedIDs[r.ID] = true
	}
	validTargets := collectRuleTargets(*cfg)
	prepended, err := preparePackRules(pre, usedIDs, validTargets)
	if err != nil {
		return 0, err
	}
	appended, err := preparePackRules(post, usedIDs, validTargets)
	if err != nil {
		return 0, err
	}
	var merged []spec.Rule
	merged = append(merged, defaults[0])
	if mode == "append" {
		merged = append(merged, existingUser...)
		merged = append(merged, prepended...)
		merged = append(merged, appended...)
	} else {
		merged = append(merged, prepended...)
		merged = append(merged, existingUser...)
		merged = append(merged, appended...)
	}
	merged = append(merged, defaults[1])
	cfg.Rules = merged
	return len(prepended) + len(appended), nil
}

func collectRuleTargets(cfg spec.RunSpec) map[string]bool {
	out := map[string]bool{"": true, "proxy": true}
	for _, n := range cfg.Nodes {
		out[n.ID] = true
	}
	for _, g := range cfg.Groups {
		out[g.ID] = true
	}
	return out
}

func preparePackRules(items []spec.Rule, usedIDs, validTargets map[string]bool) ([]spec.Rule, error) {
	out := make([]spec.Rule, 0, len(items))
	for _, r := range items {
		r.Pinned = false
		if r.ID == "" || r.ID == spec.BuiltinLANRuleID || r.ID == spec.BuiltinDefaultRuleID || usedIDs[r.ID] {
			id, err := newRuleID()
			if err != nil {
				return nil, err
			}
			r.ID = id
		}
		usedIDs[r.ID] = true
		if r.Action == "proxy" && !validTargets[r.TargetID] {
			r.TargetID = "proxy"
		}
		out = append(out, r)
	}
	return out, nil
}
