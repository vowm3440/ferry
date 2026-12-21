package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/store"
	"ferry/internal/sysproxy"
	"ferry/internal/userpaths"
)

type releaseGateStorage struct {
	base     Storage
	failSave bool
}

func (s *releaseGateStorage) Load() ([]byte, error) { return s.base.Load() }
func (s *releaseGateStorage) Save(data []byte) error {
	if s.failSave {
		return errors.New("injected interrupted write")
	}
	return s.base.Save(data)
}

func TestReleaseGateZeroConfigLoss(t *testing.T) {
	t.Run("atomic-write-rollback", func(t *testing.T) {
		file := store.New(filepath.Join(t.TempDir(), "state.dat"))
		initial, err := NewPersistentSession(&remoteFixture{}, file)
		if err != nil {
			t.Fatal(err)
		}
		settings := &Settings{initial}
		if err := settings.SetTheme(context.Background(), "light"); err != nil {
			t.Fatal(err)
		}
		before, err := file.Load()
		if err != nil {
			t.Fatal(err)
		}
		failing := &releaseGateStorage{base: file, failSave: true}
		loaded, err := NewPersistentSession(&remoteFixture{}, failing)
		if err != nil {
			t.Fatal(err)
		}
		value, _ := (&Settings{loaded}).Get(context.Background())
		value.Theme = "dark"
		if err := (&Settings{loaded}).Set(context.Background(), value); err == nil {
			t.Fatal("interrupted write was reported as committed")
		}
		after, err := file.Load()
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("failed write damaged state.dat: %v", err)
		}
		recovered, err := NewPersistentSession(&remoteFixture{}, file)
		if err != nil {
			t.Fatal(err)
		}
		recoveredValue, _ := (&Settings{recovered}).Get(context.Background())
		if recoveredValue.Theme != "light" {
			t.Fatalf("recovery loaded theme %q, want prior value", recoveredValue.Theme)
		}
	})

	t.Run("partial-views-and-mutations", func(t *testing.T) {
		t.Run("settings-scene-import-pack", TestRoundTripPropertyPartialViewsPreserveCoreState)
		t.Run("subscription-update", TestRoundTripPropertySubUpdatePreservesAliasesDetoursAndDynamicGroups)
		t.Run("rule-crud", TestRulesPreservePinnedOrderAndRejectInvalidEdits)
		t.Run("app-groups", TestAppGroupsPersistWithoutAliasingCallerState)
	})

	t.Run("v1-migration-preserves-fields", testReleaseGateMigrationPreservesFields)
	t.Run("portable-config-isolation", testReleaseGatePortableConfigIsolation)
}

func testReleaseGateMigrationPreservesFields(t *testing.T) {
	t.Helper()
	config := spec.Default()
	config.Nodes = []spec.Node{{ID: "migration-node", Tag: "Migration node", Outbound: json.RawMessage(`{"type":"socks","server":"127.0.0.1","server_port":1080}`)}}
	config.Groups = []spec.Group{{ID: "migration-group", Name: "Migration group", Type: "select", Members: []string{"migration-node"}}}
	config.Rules = append(spec.DefaultRules()[:1], spec.Rule{ID: "migration-rule", Name: "Migration rule", Enabled: true, Apps: []string{}, Hosts: []string{"example.com"}, Ports: []string{}, Network: "tcp", Action: "direct"}, spec.DefaultRules()[1])
	config.AppGroups = []spec.AppGroup{{ID: "migration-apps", Name: "Migration apps", Apps: []string{"browser.exe"}}}
	config.Inbound.Tun.Enabled = true
	config.Inbound.Tun.Excludes = []string{"192.0.2.0/24"}
	config.DNS.Servers = []spec.DNSServer{{ID: "migration-dns", Name: "Migration DNS", Address: "udp://192.0.2.53:53", Detour: "direct"}}
	config.DNS.Rules = []spec.DNSRule{{ID: "migration-dns-rule", Name: "Migration DNS rule", Enabled: true, Domains: []string{"example.com"}, Server: "migration-dns"}}
	config.DNS.Hosts = []spec.HostEntry{{Domain: "migration.example", IPs: []string{"192.0.2.10"}}}
	if err := config.Validate(); err != nil {
		t.Fatalf("invalid migration fixture: %v", err)
	}
	wantSettings := fromSpec(defaultSettings(), config)
	wantSettings.Scenes = []NetworkScene{{
		ID:               "scene-migration",
		Name:             "Migration scene",
		Enabled:          true,
		SSIDs:            []string{"fixture-wifi"},
		Subnets:          []string{},
		Gateways:         []string{},
		ProxyMode:        "system",
		ToggleRuleSetIDs: []string{},
	}}
	state := savedSession{Version: 1, Config: config, Settings: wantSettings, Favorites: map[string]bool{}, Selected: map[string]string{}}
	legacy, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	file := store.New(filepath.Join(t.TempDir(), "state.dat"))
	if err := file.Save(legacy); err != nil {
		t.Fatal(err)
	}
	session, err := NewPersistentSession(&remoteFixture{}, file)
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Settings{session}).SetTheme(context.Background(), "dark"); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewPersistentSession(&remoteFixture{}, file)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(reloaded.config, config) {
		t.Fatalf("migration changed nodes, groups, rules, app groups, TUN or DNS fields\n got: %+v\nwant: %+v", reloaded.config, config)
	}
	value, err := (&Settings{reloaded}).Get(context.Background())
	if err != nil || !reflect.DeepEqual(value.Scenes, wantSettings.Scenes) {
		t.Fatalf("migration changed scenes: %+v, %v", value.Scenes, err)
	}
}

func testReleaseGatePortableConfigIsolation(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	portableRoot := filepath.Join(root, "portable")
	if err := os.MkdirAll(portableRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(portableRoot, ".portable"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	localRoot := filepath.Join(root, "local")
	resolved, err := userpaths.ResolveConfigDir("", filepath.Join(portableRoot, "Ferry.exe"), localRoot, "")
	if err != nil || resolved != filepath.Join(portableRoot, "data") {
		t.Fatalf("portable config path = %q, %v", resolved, err)
	}
	t.Setenv("FERRY_CONFIG_DIR", resolved)
	portable, err := NewPersistentSession(&remoteFixture{}, store.New(filepath.Join(os.Getenv("FERRY_CONFIG_DIR"), "state.dat")))
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Settings{portable}).SetTheme(context.Background(), "dark"); err != nil {
		t.Fatal(err)
	}
	regular, err := NewPersistentSession(&remoteFixture{}, store.New(filepath.Join(localRoot, "Ferry", "state.dat")))
	if err != nil {
		t.Fatal(err)
	}
	regularValue, _ := (&Settings{regular}).Get(context.Background())
	if regularValue.Theme == "dark" {
		t.Fatal("portable write leaked into the normal config store")
	}
	if _, err := os.Stat(filepath.Join(localRoot, "Ferry", "state.dat")); !os.IsNotExist(err) {
		t.Fatalf("portable startup wrote the normal config path: %v", err)
	}
}

type releaseGateRegistry struct {
	value      sysproxy.Config
	writes     int
	failWrites int
}

func (r *releaseGateRegistry) Read() (sysproxy.Config, error) { return r.value, nil }
func (r *releaseGateRegistry) Write(value sysproxy.Config) error {
	r.writes++
	if r.failWrites > 0 {
		r.failWrites--
		return errors.New("injected registry write failure")
	}
	r.value = value
	return nil
}

type releaseGateJournal struct {
	data []byte
	fail bool
}

func (j *releaseGateJournal) Load() ([]byte, error) { return bytes.Clone(j.data), nil }
func (j *releaseGateJournal) Save(data []byte) error {
	if j.fail {
		return errors.New("injected journal write failure")
	}
	j.data = bytes.Clone(data)
	return nil
}

func TestReleaseGateSysProxyJournalRecovery(t *testing.T) {
	original := sysproxy.Config{Enabled: 1, Server: "third-party:8080", Bypass: "localhost", PAC: "", Present: 7}
	t.Run("normal-exit", func(t *testing.T) {
		registry, journal := &releaseGateRegistry{value: original}, &releaseGateJournal{}
		manager := sysproxy.New(registry, journal)
		if err := manager.Enable(17890); err != nil {
			t.Fatal(err)
		}
		if err := manager.Disable(); err != nil || registry.value != original {
			t.Fatalf("normal exit did not restore proxy: %+v %v", registry.value, err)
		}
	})
	t.Run("crash-recovery", func(t *testing.T) {
		registry, journal := &releaseGateRegistry{value: original}, &releaseGateJournal{}
		if err := sysproxy.New(registry, journal).Enable(17890); err != nil {
			t.Fatal(err)
		}
		if err := sysproxy.New(registry, journal).Recover(); err != nil || registry.value != original {
			t.Fatalf("startup recovery failed: %+v %v", registry.value, err)
		}
	})
	t.Run("service-pause-resume", func(t *testing.T) {
		registry, journal := &releaseGateRegistry{value: original}, &releaseGateJournal{}
		manager := sysproxy.New(registry, journal)
		if err := manager.Enable(17890); err != nil {
			t.Fatal(err)
		}
		if err := manager.PauseForService(); err != nil || registry.value != original {
			t.Fatalf("service pause failed: %+v %v", registry.value, err)
		}
		relaunched := sysproxy.New(registry, journal)
		if err := relaunched.Recover(); err != nil {
			t.Fatal(err)
		}
		if err := relaunched.ResumeAfterService(17890); err != nil {
			t.Fatal(err)
		}
		if on, _, err := relaunched.Status(); err != nil || !on {
			t.Fatalf("service resume did not reapply owned proxy: on=%v err=%v", on, err)
		}
		if err := relaunched.Disable(); err != nil || registry.value != original {
			t.Fatalf("service exit did not restore proxy: %+v %v", registry.value, err)
		}
	})
	t.Run("interrupted-write-rollback", func(t *testing.T) {
		registry, journal := &releaseGateRegistry{value: original, failWrites: 1}, &releaseGateJournal{}
		if err := sysproxy.New(registry, journal).Enable(17890); err == nil {
			t.Fatal("failed registry write was reported as success")
		}
		if registry.value != original {
			t.Fatalf("partial registry write was not rolled back: %+v", registry.value)
		}
	})
	t.Run("journal-required-before-write", func(t *testing.T) {
		registry, journal := &releaseGateRegistry{value: original}, &releaseGateJournal{fail: true}
		if err := sysproxy.New(registry, journal).Enable(17890); err == nil || registry.writes != 0 || registry.value != original {
			t.Fatalf("registry changed without durable journal: %+v writes=%d err=%v", registry.value, registry.writes, err)
		}
	})
	t.Run("foreign-proxy-edit-is-preserved", func(t *testing.T) {
		registry, journal := &releaseGateRegistry{value: original}, &releaseGateJournal{}
		manager := sysproxy.New(registry, journal)
		if err := manager.Enable(17890); err != nil {
			t.Fatal(err)
		}
		registry.value = sysproxy.Config{Enabled: 1, Server: "external-app:9999", Bypass: "external", Present: 7}
		foreign := registry.value
		if err := manager.Disable(); err != nil || registry.value != foreign {
			t.Fatalf("Ferry overwrote a third-party proxy edit: %+v %v", registry.value, err)
		}
	})
}
