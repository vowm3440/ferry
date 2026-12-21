package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"ferry/internal/routing"
	"ferry/internal/spec"
)

const ppxPreviewTTL = 15 * time.Minute

type ppxPreviewEntry struct {
	bundle     routing.PPXBundle
	revision   uint64
	expires    time.Time
	committing bool
}

type ppxPreviewStore struct {
	mu      sync.Mutex
	entries map[string]*ppxPreviewEntry
	order   []string
}

func (s *Session) ppxStore() *ppxPreviewStore {
	if s.ppxPreviews == nil {
		s.ppxPreviews = &ppxPreviewStore{entries: map[string]*ppxPreviewEntry{}}
	}
	return s.ppxPreviews
}

func (r *Rules) importPPX(ctx context.Context, content string) (routing.ImportPreview, error) {
	if err := ctx.Err(); err != nil {
		return routing.ImportPreview{}, err
	}
	r.session.mu.Lock()
	config, revision := r.session.config.Clone(), r.session.revision
	store := r.session.ppxStore()
	r.session.mu.Unlock()
	bundle, err := routing.ParsePPXBundle(content, config)
	if err != nil {
		return routing.ImportPreview{}, err
	}
	token, err := ppxToken()
	if err != nil {
		return routing.ImportPreview{}, errors.New("无法创建 PPX 预览标识")
	}
	bundle.Profile.Token = token
	store.mu.Lock()
	store.add(token, &ppxPreviewEntry{bundle: bundle, revision: revision, expires: time.Now().Add(ppxPreviewTTL)})
	store.mu.Unlock()
	return routing.ImportPreview{Rules: []spec.Rule{}, Warnings: slices.Clone(bundle.Warnings), Profile: clonePPXProfile(&bundle.Profile)}, nil
}

func ppxToken() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return hex.EncodeToString(data), nil
}

func (s *ppxPreviewStore) add(token string, entry *ppxPreviewEntry) {
	s.removeExpired(time.Now())
	s.entries[token], s.order = entry, append(s.order, token)
	for len(s.order) > 8 {
		delete(s.entries, s.order[0])
		s.order = s.order[1:]
	}
}

func clonePPXProfile(profile *routing.PPXImportPreview) *routing.PPXImportPreview {
	clone := *profile
	clone.Sections, clone.Items = slices.Clone(profile.Sections), slices.Clone(profile.Items)
	for i := range clone.Sections {
		clone.Sections[i].ReasonCodes = slices.Clone(profile.Sections[i].ReasonCodes)
	}
	for i := range clone.Items {
		clone.Items[i].DependsOn = slices.Clone(profile.Items[i].DependsOn)
	}
	return &clone
}

type PPXCommitResult struct {
	AddedNodes  int `json:"addedNodes"`
	AddedChains int `json:"addedChains"`
	AddedRules  int `json:"addedRules"`
}

func (r *Rules) CommitPPXImport(ctx context.Context, token string, selectedItemIDs []string) (PPXCommitResult, error) {
	if err := ctx.Err(); err != nil {
		return PPXCommitResult{}, err
	}
	r.session.mu.Lock()
	store := r.session.ppxStore()
	store.mu.Lock()
	entry, err := store.lockEntry(token, r.session.revision)
	if err != nil {
		store.mu.Unlock()
		r.session.mu.Unlock()
		return PPXCommitResult{}, err
	}
	selected, err := validatePPXSelection(entry.bundle.Profile, selectedItemIDs)
	if err != nil {
		entry.committing = false
		store.mu.Unlock()
		r.session.mu.Unlock()
		return PPXCommitResult{}, err
	}
	next := r.session.declaredSnapshot()
	result, err := applyPPXSelection(&next, entry.bundle, selected)
	if err == nil {
		err = projectReferences(&next)
	}
	if err == nil {
		err = r.session.applyConfig(ctx, next, false)
	}
	if err != nil {
		entry.committing = false
		store.mu.Unlock()
		r.session.mu.Unlock()
		return PPXCommitResult{}, err
	}
	delete(store.entries, token)
	store.remove(token)
	version := r.session.revision
	store.mu.Unlock()
	r.session.mu.Unlock()
	if result.AddedNodes > 0 {
		r.session.emit("nodes:updated", map[string]uint64{"version": version})
	}
	r.session.emit("rules:applied", map[string]uint64{"version": version})
	return result, nil
}

func (s *ppxPreviewStore) lockEntry(token string, revision uint64) (*ppxPreviewEntry, error) {
	s.removeExpired(time.Now())
	entry := s.entries[token]
	if entry == nil {
		return nil, errors.New("PPX 预览不存在或已过期")
	}
	if entry.committing {
		return nil, errors.New("PPX 预览正在提交")
	}
	if entry.revision != revision {
		return nil, errors.New("配置已变更，请重新解析预览")
	}
	entry.committing = true
	return entry, nil
}

func (s *ppxPreviewStore) remove(token string) {
	for i, value := range s.order {
		if value == token {
			s.order = append(s.order[:i], s.order[i+1:]...)
			return
		}
	}
}

func (s *ppxPreviewStore) removeExpired(now time.Time) {
	kept := s.order[:0]
	for _, token := range s.order {
		entry := s.entries[token]
		if entry == nil || now.After(entry.expires) {
			delete(s.entries, token)
			continue
		}
		kept = append(kept, token)
	}
	s.order = kept
}

func validatePPXSelection(profile routing.PPXImportPreview, ids []string) (map[string]bool, error) {
	if len(ids) == 0 {
		return nil, errors.New("请选择至少一个可导入的 PPX 项目")
	}
	known, selected := map[string]routing.PPXPreviewItem{}, map[string]bool{}
	for _, item := range profile.Items {
		known[item.ID] = item
	}
	for _, id := range ids {
		item, ok := known[id]
		if !ok || !item.Selected || selected[id] {
			return nil, errors.New("PPX 选择包含不可导入项目")
		}
		selected[id] = true
	}
	for id := range selected {
		for _, dep := range known[id].DependsOn {
			if !selected[dep] {
				return nil, fmt.Errorf("PPX 项目 %s 缺少依赖 %s", id, dep)
			}
		}
	}
	return selected, nil
}
