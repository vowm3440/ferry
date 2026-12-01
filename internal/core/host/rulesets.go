package host

import (
	"context"
	"path/filepath"

	"ferry/internal/core/rulesets"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
)

// NewWithRuleSets uses a trusted host-selected cache directory, never a path
// received through the GUI protocol. New() remains usable without a catalogue.
func NewWithRuleSets(root string) *Host {
	h := New()
	h.ruleSets = rulesets.New(root)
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

func (h *Host) loadRuleSets(s spec.RunSpec, options *option.Options) error {
	if h.ruleSets != nil && len(s.RuleSets) > 0 {
		if err := h.ruleSets.SyncCustom(s.RuleSets); err != nil {
			return userError(err.Error())
		}
	}
	for _, id := range s.ReferencedRuleSets() {
		if h.ruleSets == nil {
			return userError("规则引用的离线资源未安装，请先下载规则集")
		}
		plain, err := h.ruleSets.Load(id)
		if err != nil {
			return userError("离线规则集缺失或无效，请在规则集页面下载后重试")
		}
		options.Route.RuleSet = append(options.Route.RuleSet, option.RuleSet{Type: "inline", Tag: badoption.Listable[string]{id}, InlineOptions: plain})
	}
	return nil
}
