package app

import (
	"context"
	"testing"
)

func TestLegacyBootPreferencesCommitOnceAfterReliableRead(t *testing.T) {
	db := &memoryStorage{}
	s, err := NewPersistentSession(&remoteFixture{}, db)
	if err != nil {
		t.Fatal(err)
	}
	s.storage = failingStorage{}
	if err = s.ImportLegacyBootPrefs("dark", "en-US"); err == nil || s.LegacyBootPrefsRead() {
		t.Fatal("failed save marked migration complete")
	}
	if theme, lang := s.BootPrefs(); theme != "system" || lang != "zh-CN" {
		t.Fatal("failed save leaked preferences")
	}
	s.storage = db
	if err = s.ImportLegacyBootPrefs("dark", "en-US"); err != nil {
		t.Fatal(err)
	}
	s, err = NewPersistentSession(&remoteFixture{}, db)
	if err != nil {
		t.Fatal(err)
	}
	if !s.LegacyBootPrefsRead() {
		t.Fatal("completion did not survive restart")
	}
	if err = s.ImportLegacyBootPrefs("light", "zh-CN"); err != nil {
		t.Fatal(err)
	}
	if theme, lang := s.BootPrefs(); theme != "dark" || lang != "en-US" {
		t.Fatal(theme, lang)
	}
}

func TestLegacyBootPreferencesRespectExplicitGoValuesAndMissingKeys(t *testing.T) {
	for _, test := range []struct{ chosen, old, want string }{{"system", "dark", "system"}, {"dark", "light", "dark"}, {"", "invalid", "system"}, {"", "", "system"}} {
		s := NewSession(&remoteFixture{})
		s.storage = &memoryStorage{}
		if test.chosen != "" {
			_, _, settings := s.Services()
			if err := settings.SetTheme(context.Background(), test.chosen); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.ImportLegacyBootPrefs(test.old, ""); err != nil {
			t.Fatal(err)
		}
		if theme, lang := s.BootPrefs(); theme != test.want || lang != "zh-CN" || !s.LegacyBootPrefsRead() {
			t.Fatal(test, theme, lang)
		}
	}
}
