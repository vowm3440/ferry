package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"ferry/internal/ipc"
	"ferry/internal/routing"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

func (r *Rules) GetAdFiltering(context.Context) (spec.AdFilteringConfig, error) {
	r.session.mu.Lock()
	defer r.session.mu.Unlock()
	return normalizedAdFiltering(r.session.declaredSnapshot().Config.AdFiltering), nil
}

func (r *Rules) SaveAdFiltering(ctx context.Context, cfg spec.AdFilteringConfig) (spec.AdFilteringConfig, error) {
	cfg = normalizedAdFiltering(&cfg)
	return r.saveAdFiltering(ctx, cfg)
}

func (r *Rules) saveAdFiltering(ctx context.Context, cfg spec.AdFilteringConfig) (spec.AdFilteringConfig, error) {
	r.session.mu.Lock()
	next := r.session.declaredSnapshot()
	previous := next.Config.RuleSetDefinitions()
	next.Config.AdFiltering = &cfg
	err := r.applyAdFilteringLocked(ctx, next, previous)
	version := r.session.revision
	r.session.mu.Unlock()
	if err != nil {
		return spec.AdFilteringConfig{}, err
	}
	r.session.emit("rules:applied", map[string]uint64{"version": version})
	return cfg, nil
}

func (r *Rules) AllowAdDomain(ctx context.Context, domain string) (spec.AdFilteringConfig, error) {
	return r.changeAllowAdDomain(ctx, domain, true)
}

func (r *Rules) RemoveAllowAdDomain(ctx context.Context, domain string) (spec.AdFilteringConfig, error) {
	return r.changeAllowAdDomain(ctx, domain, false)
}

func (r *Rules) changeAllowAdDomain(ctx context.Context, domain string, allow bool) (spec.AdFilteringConfig, error) {
	domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	if err := spec.ValidateAdDomain(domain); err != nil {
		return spec.AdFilteringConfig{}, err
	}
	r.session.mu.Lock()
	next := r.session.declaredSnapshot()
	cfg := normalizedAdFiltering(next.Config.AdFiltering)
	index := slices.Index(cfg.AllowDomains, domain)
	changed := allow && index < 0 || !allow && index >= 0
	if !changed {
		r.session.mu.Unlock()
		return cfg, nil
	}
	if allow {
		cfg.AllowDomains = append(cfg.AllowDomains, domain)
	} else {
		cfg.AllowDomains = slices.Delete(cfg.AllowDomains, index, index+1)
	}
	previous := next.Config.RuleSetDefinitions()
	next.Config.AdFiltering = &cfg
	err := r.applyAdFilteringLocked(ctx, next, previous)
	version := r.session.revision
	r.session.mu.Unlock()
	if err != nil {
		return spec.AdFilteringConfig{}, err
	}
	r.session.emit("rules:applied", map[string]uint64{"version": version})
	return cfg, nil
}

func (r *Rules) PreviewAdList(_ context.Context, text string) (telemetry.AdListImportPreview, error) {
	if len(text) > ipc.MaxBodySize {
		return telemetry.AdListImportPreview{}, errors.New("广告列表内容超过 4 MiB 限制")
	}
	result, err := routing.ParseAdList([]byte(text))
	return result.Preview, err
}

func (r *Rules) ImportAdList(ctx context.Context, text string, replace bool) (telemetry.AdListImportCommitResult, error) {
	if len(text) > ipc.MaxBodySize {
		return telemetry.AdListImportCommitResult{}, errors.New("广告列表内容超过 4 MiB 限制")
	}
	parsed, err := routing.ParseAdList([]byte(text))
	if err != nil {
		return telemetry.AdListImportCommitResult{}, err
	}
	if len(parsed.BlockDomains)+len(parsed.AllowDomains) == 0 {
		return telemetry.AdListImportCommitResult{}, errors.New("广告列表中没有可导入的域名")
	}
	if err := r.importAdList(ctx, parsed, replace); err != nil {
		return telemetry.AdListImportCommitResult{}, err
	}
	return telemetry.AdListImportCommitResult{BlockImported: len(parsed.BlockDomains), AllowImported: len(parsed.AllowDomains)}, nil
}

func (r *Rules) importAdList(ctx context.Context, parsed routing.AdListParseResult, replace bool) error {
	r.session.mu.Lock()
	next := r.session.declaredSnapshot()
	cfg := normalizedAdFiltering(next.Config.AdFiltering)
	if replace {
		cfg.CustomBlockDomains = slices.Clone(parsed.BlockDomains)
		cfg.AllowDomains = slices.Clone(parsed.AllowDomains)
	} else {
		cfg.CustomBlockDomains = append(cfg.CustomBlockDomains, parsed.BlockDomains...)
		cfg.AllowDomains = append(cfg.AllowDomains, parsed.AllowDomains...)
	}
	cfg = normalizedAdFiltering(&cfg)
	previous := next.Config.RuleSetDefinitions()
	next.Config.AdFiltering = &cfg
	err := r.applyAdFilteringLocked(ctx, next, previous)
	version := r.session.revision
	r.session.mu.Unlock()
	if err != nil {
		return err
	}
	r.session.emit("rules:applied", map[string]uint64{"version": version})
	return nil
}

func normalizedAdFiltering(input *spec.AdFilteringConfig) spec.AdFilteringConfig {
	if input == nil {
		return spec.AdFilteringConfig{Mode: "off", Categories: []string{}, AllowDomains: []string{}, CustomBlockDomains: []string{}, CustomLists: []spec.AdFilterList{}}
	}
	cfg := *input
	view := spec.RunSpec{AdFiltering: &cfg}
	cfg.Mode = view.EffectiveAdMode()
	if cfg.Categories == nil {
		cfg.Categories = view.EffectiveAdCategories()
	}
	if cfg.Categories == nil {
		cfg.Categories = []string{}
	}
	view.NormalizeAdFiltering()
	for i := range cfg.CustomLists {
		cfg.CustomLists[i].ID = strings.TrimSpace(cfg.CustomLists[i].ID)
		cfg.CustomLists[i].Name = strings.TrimSpace(cfg.CustomLists[i].Name)
		cfg.CustomLists[i].URL = strings.TrimSpace(cfg.CustomLists[i].URL)
	}
	return cfg
}

func (r *Rules) applyAdFilteringLocked(ctx context.Context, next savedSession, previous []spec.RuleSet) error {
	if err := next.Config.ValidateDeclaration(); err != nil {
		return err
	}
	if err := syncAdFilteringRuleSets(ctx, r.session.remote, next.Config.RuleSetDefinitions()); err != nil {
		return err
	}
	if err := r.session.reconfigureDeclared(ctx, next); err != nil {
		return errors.Join(err, syncAdFilteringRuleSets(ctx, r.session.remote, previous))
	}
	return nil
}

func syncAdFilteringRuleSets(ctx context.Context, remote Remote, sets []spec.RuleSet) error {
	manager, ok := remote.(ipc.CustomRuleSetManager)
	if !ok {
		return nil
	}
	return manager.RuleSetSync(ctx, sets)
}

func configAdFilterSnapshot(config spec.RunSpec) telemetry.AdFilterSnapshot {
	categories := config.EffectiveAdCategories()
	if categories == nil {
		categories = []string{}
	}
	return telemetry.AdFilterSnapshot{
		Mode: config.EffectiveAdMode(), Categories: categories,
		Recent: []telemetry.AdBlockEvent{}, TopDomains: []telemetry.AdBlockedDomain{},
	}
}
