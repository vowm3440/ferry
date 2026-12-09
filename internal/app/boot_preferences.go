package app

import "errors"

type bootPreferenceState struct {
	LegacyRead     bool `json:"legacyRead,omitempty"`
	ThemeChosen    bool `json:"themeChosen,omitempty"`
	LanguageChosen bool `json:"languageChosen,omitempty"`
}

func (s *Session) LegacyBootPrefsRead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bootPrefs.LegacyRead
}

// ImportLegacyBootPrefs commits the receipt and the recovered preferences in the same atomic
// storage write. Historical non-default Go settings are authoritative; newer explicit default
// choices are recorded too. Empty or unrecognized values represent successfully inspected keys.
func (s *Session) ImportLegacyBootPrefs(theme, language string) error {
	s.mu.Lock()
	if s.bootPrefs.LegacyRead {
		s.mu.Unlock()
		return nil
	}
	if s.storage == nil {
		s.mu.Unlock()
		return errors.New("偏好迁移需要持久存储")
	}
	next := s.snapshot()
	next.BootPreferences.LegacyRead = true
	if !s.bootPrefs.ThemeChosen && next.Settings.Theme == "system" && (theme == "light" || theme == "dark") {
		next.Settings.Theme = theme
	}
	changeLanguage := !s.bootPrefs.LanguageChosen && next.Settings.Language == "zh-CN" && language == "en-US"
	if changeLanguage {
		next.Settings.Language = language
	}
	hook := s.languageHook
	err := s.commit(next)
	s.mu.Unlock()
	if err == nil && changeLanguage && hook != nil {
		hook(language)
	}
	return err
}
