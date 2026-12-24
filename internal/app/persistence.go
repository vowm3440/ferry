package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"ferry/internal/spec"
	"ferry/internal/store"
)

type Storage interface {
	Load() ([]byte, error)
	Save([]byte) error
}

type savedSubscription struct {
	ShadowedNodeIDs []string     `json:"shadowedNodeIds,omitempty"`
	SourceRefs      []string     `json:"sourceRefs,omitempty"`
	View            Subscription `json:"view"`
	NodeIDs         []string     `json:"nodeIds"`
	RawGroups       []spec.Group `json:"rawGroups,omitempty"`
	RawNodes        []spec.Node  `json:"rawNodes,omitempty"`
	GroupIDs        []string     `json:"groupIds,omitempty"`
	URL             string       `json:"url,omitempty"`
	CustomUA        string       `json:"customUa,omitempty"`
	Filter          SubFilter    `json:"filter,omitempty"`
}

type savedSession struct {
	BootPreferences bootPreferenceState   `json:"bootPreferences,omitzero"`
	DeveloperAssets developerAssets       `json:"developerAssets,omitzero"`
	Declarations    referenceDeclarations `json:"declarations,omitzero"`
	Version         int                   `json:"version"`
	LightweightInit bool                  `json:"lightweightInit,omitempty"`
	ProbePolicyInit bool                  `json:"probePolicyInit,omitempty"`
	Config          spec.RunSpec          `json:"config"`
	Settings        SettingsValue         `json:"settings"`
	Favorites       map[string]bool       `json:"favorites"`
	Subs            []savedSubscription   `json:"subscriptions"`
	Selected        map[string]string     `json:"selected,omitempty"`
}

func NewPersistentSession(remote Remote, storage Storage) (*Session, error) {
	session := NewSession(remote)
	session.storage = storage
	data, err := storage.Load()
	if err != nil {
		return nil, errors.New("无法读取已保存配置；原文件未修改，请恢复备份后重试")
	}
	if len(data) == 0 {
		return session, nil
	}
	state, err := decodeSession(data)
	if err != nil {
		return nil, err
	}
	if state.Version == 1 {
		digest := sha256.Sum256(data)
		session.legacyDigest = &digest
	}
	session.apply(state)
	session.hadStoredState = true
	return session, nil
}

// Caller holds session.mu. Both the working copy and the published state own all mutable values.
func (s *Session) snapshot() savedSession {
	state := savedSession{Version: sessionVersion, LightweightInit: true, ProbePolicyInit: true,
		BootPreferences: s.bootPrefs,
		Config:          s.config.Clone(), Settings: s.settings.clone(), Favorites: maps.Clone(s.favorites), Selected: maps.Clone(s.selected),
		DeveloperAssets: s.developerAssets.clone(), Declarations: s.declarations.clone(),
	}
	if s.subs != nil {
		state.Subs = make([]savedSubscription, len(s.subs))
		for i, sub := range s.subs {
			state.Subs[i] = sub.saved()
		}
	}
	return state
}

func (s *Session) commit(state savedSession) error {
	if s.tunHealing {
		return errTunRecoveryInProgress
	}
	state.Version = sessionVersion
	if s.storage != nil {
		data, err := json.Marshal(state)
		if err != nil || len(data) > store.MaxBytes {
			return errors.New("配置无法编码或超过保存大小限制")
		}
		if err := s.preserveLegacyFile(); err != nil {
			return err
		}
		if err := s.storage.Save(data); err != nil {
			return errors.New("保存配置失败，未应用更改")
		}
		s.hadStoredState = true
	}
	s.legacyDigest = nil
	s.apply(state)
	s.revision++
	return nil
}

func (s *Session) apply(state savedSession) {
	if !slices.Equal(s.config.RuleSetDefinitions(), state.Config.RuleSetDefinitions()) {
		s.invalidateRuleSetSyncLocked()
	}
	s.bootPrefs = state.BootPreferences
	s.config, s.settings = state.Config.Clone(), state.Settings.clone()
	s.favorites, s.selected = maps.Clone(state.Favorites), maps.Clone(state.Selected)
	s.developerAssets = state.DeveloperAssets.clone()
	s.declarations = state.Declarations.clone()
	if s.favorites == nil {
		s.favorites = map[string]bool{}
	}
	if s.selected == nil {
		s.selected = map[string]string{}
	}
	liveNodeIDs := make(map[string]struct{}, len(s.config.Nodes))
	for _, node := range s.config.Nodes {
		liveNodeIDs[node.ID] = struct{}{}
	}
	s.inspection.mu.Lock()
	for id := range s.inspection.latencies {
		if _, live := liveNodeIDs[id]; !live {
			delete(s.inspection.latencies, id)
		}
	}
	s.inspection.mu.Unlock()
	s.subs = nil
	if state.Subs != nil {
		s.subs = make([]subscription, len(state.Subs))
		for i, sub := range state.Subs {
			s.subs[i] = sub.restored()
		}
	}
}

func decodeSession(data []byte) (savedSession, error) {
	var state savedSession
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if len(data) > store.MaxBytes || !json.Valid(data) || decoder.Decode(&state) != nil || (state.Version != 1 && state.Version != sessionVersion) {
		return state, errors.New("已保存配置的格式或版本无效")
	}
	if !state.ProbePolicyInit {
		normalizeSavedProbeURLs(&state)
		state.ProbePolicyInit = true
	}
	configData, err := json.Marshal(state.Config)
	if err != nil {
		return state, errors.New("已保存配置无法读取")
	}
	if _, err := spec.Decode(configData); err != nil || validateSettings(state.Settings) != nil {
		return state, errors.New("已保存配置未通过校验")
	}
	if !validSavedSubscriptions(state) {
		return state, errors.New("已保存订阅数据不一致")
	}
	if !validDeveloperAssets(state) {
		return state, errors.New("已保存配置的开发资产归属无效")
	}
	if state.Version == 1 {
		if err := checkLegacyFields(data, state.Subs); err != nil {
			return state, err
		}
		if err := initializeLegacyReferences(&state); err != nil {
			return state, err
		}
	}
	if err := validateReferenceDeclarations(state); err != nil {
		return state, err
	}
	state.Settings = fromSpec(state.Settings, state.Config)
	if !state.LightweightInit {
		state.Settings.Lightweight = true
		state.LightweightInit = true
	}
	return state, nil
}

func checkLegacyFields(data []byte, subs []savedSubscription) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for key := range fields {
		if strings.EqualFold(key, "developerAssets") || strings.EqualFold(key, "declarations") {
			return errors.New("旧版状态不能声明新版资产归属")
		}
	}
	for _, sub := range subs {
		if sub.RawGroups != nil || sub.SourceRefs != nil || sub.ShadowedNodeIDs != nil {
			return errors.New("旧版状态包含新版订阅数据")
		}
	}
	return nil
}

func validSavedSubscriptions(state savedSession) bool {
	known, owned, ids := map[string]bool{}, map[string]bool{}, map[string]bool{}
	groups, ownedGroups := map[string]bool{}, map[string]bool{}
	for _, group := range state.Config.Groups {
		groups[group.ID] = true
	}
	for _, node := range state.Config.Nodes {
		known[node.ID] = true
	}
	for _, sub := range state.Subs {
		if sub.View.ID == "" || ids[sub.View.ID] || sub.View.NodeCount != len(sub.NodeIDs) || sub.View.GroupCount != len(sub.GroupIDs) {
			return false
		}
		if len(sub.CustomUA) > 256 || strings.ContainsAny(sub.CustomUA, "\r\n\x00") || validateSubFilter(sub.Filter) != nil {
			return false
		}
		if sub.URL != "" {
			if _, err := subscriptionURL(sub.URL); err != nil {
				return false
			}
		}
		for _, id := range sub.GroupIDs {
			if !groups[id] || ownedGroups[id] {
				return false
			}
			ownedGroups[id] = true
		}
		ids[sub.View.ID] = true
		for _, id := range sub.NodeIDs {
			if !known[id] || owned[id] {
				return false
			}
			owned[id] = true
		}
	}
	return true
}
