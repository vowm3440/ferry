package rulesets

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
)

const srsValidationVersion = 1

type srsMetaCache struct {
	digest  [sha256.Size]byte
	version int
	valid   bool
}

// Manager owns an offline cache. Updates are serialized and cancellable;
// readers keep using the previous complete file until atomic publication.
type Manager struct {
	root            string
	bundledDir      string
	bundledFallback bool
	client          *http.Client
	customClient    *http.Client
	gate            chan struct{}
	mu              sync.RWMutex
	status          map[string]string
	metaCache       map[string]srsMetaCache
	custom          []Info
	customSupplied  bool
	localProxyPort  uint16
	proxyDialer     func(ctx context.Context, network, addr string) (net.Conn, error)
	mirrorPrefix    string
}

// New accepts a trusted, absolute data directory, such as the user-mode core's
// %LOCALAPPDATA%/Ferry/rulesets. Construction performs no filesystem or network IO.
func New(root string) *Manager { return NewWithClient(root, nil) }

// NewWithClient uses only the supplied client's transport and bounded timeout.
func NewWithClient(root string, client *http.Client) *Manager {
	return &Manager{
		root:           root,
		client:         downloadClient(client, checkRedirect),
		customClient:   downloadClient(client, checkCustomRedirect),
		customSupplied: client != nil,
		gate:           make(chan struct{}, 1),
		status:         make(map[string]string),
		metaCache:      make(map[string]srsMetaCache),
	}
}

// SetLocalProxyPort sets the active local mixed proxy port used for proxy-first
// rule-set downloads while the core is running (0 disables proxy-first mode).
func (m *Manager) SetLocalProxyPort(port uint16) {
	m.mu.Lock()
	m.localProxyPort = port
	m.mu.Unlock()
}

// SetProxyDialer installs a direct remote-outbound dialer (bypassing the local
// MixedPort router and its ip_is_private -> __direct rule) for proxy-first fetches.
func (m *Manager) SetProxyDialer(dialer func(ctx context.Context, network, addr string) (net.Conn, error)) {
	m.mu.Lock()
	m.proxyDialer = dialer
	m.mu.Unlock()
}

// SetMirrorPrefix configures an optional HTTPS acceleration prefix for
// raw.githubusercontent.com rule-set downloads (empty clears it).
func (m *Manager) SetMirrorPrefix(prefix string) error {
	normalized, err := normalizeMirrorPrefix(prefix)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.mirrorPrefix = normalized
	m.mu.Unlock()
	return nil
}

// SyncCustom replaces the in-memory custom remote rule-set definitions.
func (m *Manager) SyncCustom(sets []spec.RuleSet) error {
	if len(sets) > spec.MaxCustomRuleSets {
		return errors.New("自定义规则集数量超过限制")
	}
	next := make([]Info, 0, len(sets))
	seen := make(map[string]bool, len(sets))
	for _, rs := range sets {
		if seen[rs.ID] {
			return errors.New("自定义规则集标识重复")
		}
		if err := spec.ValidateRuleSet(rs); err != nil {
			return err
		}
		seen[rs.ID] = true
		next = append(next, Info{
			ID: rs.ID, Name: rs.Name, URL: rs.URL, Status: "missing",
			Custom: true, AutoUpdate: rs.AutoUpdate, UpdateHours: rs.UpdateHours,
		})
	}
	m.mu.Lock()
	m.custom = next
	m.mu.Unlock()
	return nil
}

// Delete removes a custom rule-set's cached file (ignoring missing files).
func (m *Manager) Delete(id string) error {
	if !spec.ValidID(id) || spec.ValidRuleSetID(id) {
		return errors.New("不能删除内置或无效的规则集")
	}
	m.mu.Lock()
	delete(m.status, id)
	delete(m.metaCache, id)
	m.mu.Unlock()
	root, err := openCacheRoot(m.root, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	if err := root.Remove(id + ".srs"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("cannot remove rule-set cache")
	}
	return nil
}

func (m *Manager) definition(id string) (Info, error) {
	if item, err := builtinDefinition(id); err == nil {
		return item, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, item := range m.custom {
		if item.ID == id {
			return item, nil
		}
	}
	return Info{}, errors.New("unknown rule-set ID")
}

// List validates local files only. A failed refresh reports error while retaining
// the previous valid file's metadata, so callers can distinguish usable fallback.
func (m *Manager) List() []Info {
	result := Catalog()
	m.mu.RLock()
	result = append(result, m.custom...)
	m.mu.RUnlock()
	root, rootErr := openCacheRoot(m.root, false)
	if rootErr == nil {
		defer root.Close()
	}
	for index := range result {
		m.populateItemStatus(root, rootErr, &result[index])
	}
	return result
}

func (m *Manager) populateItemStatus(root *os.Root, rootErr error, item *Info) {
	if rootErr != nil {
		if errors.Is(rootErr, os.ErrNotExist) {
			item.Status, item.SizeBytes, item.UpdatedAt = m.inspectBundled(*item)
		} else {
			item.Status = "invalid"
		}
	} else {
		item.Status, item.SizeBytes, item.UpdatedAt = m.inspectCachedFile(root, item.ID)
		if item.Status == "missing" {
			item.Status, item.SizeBytes, item.UpdatedAt = m.inspectBundled(*item)
		}
	}
	m.mu.RLock()
	if state := m.status[item.ID]; state != "" {
		item.Status = state
	}
	m.mu.RUnlock()
}

func (m *Manager) inspectCachedFile(root *os.Root, id string) (string, int64, int64) {
	data, info, err := readCacheFile(root, id+".srs")
	if errors.Is(err, os.ErrNotExist) {
		return "missing", 0, 0
	}
	if err != nil {
		return "invalid", 0, 0
	}
	if _, err := m.checkedContents(id, data, false); err != nil {
		return "invalid", 0, 0
	}
	return "ready", info.Size(), info.ModTime().UnixMilli()
}

// checkedContents grants a cached validation only to the exact bytes about to be used.
func (m *Manager) checkedContents(id string, data []byte, decode bool) (option.PlainRuleSet, error) {
	digest := sha256.Sum256(data)
	m.mu.RLock()
	cached, ok := m.metaCache[id]
	m.mu.RUnlock()
	if ok && cached.digest == digest && cached.version == srsValidationVersion {
		if !cached.valid {
			return option.PlainRuleSet{}, errInvalidSRS
		}
		if decode {
			return readVerifiedSRS(data)
		}
		return option.PlainRuleSet{}, nil
	}
	rules, err := validateSRS(data)
	m.mu.Lock()
	m.metaCache[id] = srsMetaCache{digest: digest, version: srsValidationVersion, valid: err == nil}
	m.mu.Unlock()
	return rules, err
}

func (m *Manager) rememberValid(id string, data []byte) {
	m.mu.Lock()
	m.metaCache[id] = srsMetaCache{digest: sha256.Sum256(data), version: srsValidationVersion, valid: true}
	m.mu.Unlock()
}

// Resolve verifies a local resource and returns its core-owned path without downloading.
func (m *Manager) Resolve(id string) (string, error) {
	_, info, err := m.load(id)
	if err != nil {
		return "", err
	}
	if info == nil {
		return "", errors.New("bundled rule-set has no cache path")
	}
	return filepath.Join(m.root, id+".srs"), nil
}

// Load returns a validated, independent in-memory rule-set snapshot.
func (m *Manager) Load(id string) (option.PlainRuleSet, error) {
	rules, _, err := m.load(id)
	return rules, err
}

// LoadForSpec checks a candidate definition without changing the live catalogue.
// The URL matters when a custom ID also names a bundled rule set.
func (m *Manager) LoadForSpec(id string, sets []spec.RuleSet) (option.PlainRuleSet, error) {
	if spec.ValidRuleSetID(id) {
		return m.Load(id)
	}
	for _, rs := range sets {
		if rs.ID != id {
			continue
		}
		if err := spec.ValidateRuleSet(rs); err != nil {
			return option.PlainRuleSet{}, err
		}
		rules, _, err := m.loadItem(Info{ID: id, URL: rs.URL, Custom: true})
		return rules, err
	}
	return option.PlainRuleSet{}, errors.New("unknown rule-set ID")
}

func (m *Manager) load(id string) (option.PlainRuleSet, os.FileInfo, error) {
	item, err := m.definition(id)
	if err != nil {
		return option.PlainRuleSet{}, nil, err
	}
	return m.loadItem(item)
}

func (m *Manager) loadItem(item Info) (option.PlainRuleSet, os.FileInfo, error) {
	id := item.ID
	root, err := openCacheRoot(m.root, false)
	if err != nil {
		if m.bundledFallback && errors.Is(err, os.ErrNotExist) {
			plain, bundledErr := m.loadBundled(item)
			return plain, nil, bundledErr
		}
		return option.PlainRuleSet{}, nil, err
	}
	defer root.Close()
	data, info, err := readCacheFile(root, id+".srs")
	if err != nil {
		if m.bundledFallback && errors.Is(err, os.ErrNotExist) {
			plain, bundledErr := m.loadBundled(item)
			return plain, nil, bundledErr
		}
		return option.PlainRuleSet{}, nil, err
	}
	rules, err := m.checkedContents(id, data, true)
	return rules, info, err
}

// Update fetches a built-in or synced custom rule-set URL.
func (m *Manager) Update(ctx context.Context, id string) (err error) {
	item, err := m.definition(id)
	if err != nil || ctx.Err() != nil {
		if err != nil {
			return err
		}
		return ctx.Err()
	}
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	m.setStatus(id, "updating")
	defer func() { m.finishUpdate(id, err) }()
	return m.downloadAndPublish(ctx, item)
}

func (m *Manager) finishUpdate(id string, err error) {
	state := ""
	if err != nil {
		state = "error"
	}
	m.setStatus(id, state)
}

func (m *Manager) downloadAndPublish(ctx context.Context, item Info) error {
	root, err := openCacheRoot(m.root, true)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = safeDestination(root, item.ID+".srs"); err != nil {
		return err
	}
	data, err := m.fetch(ctx, item.URL, item.Custom)
	if err != nil {
		return err
	}
	if _, err = validateSRSContext(ctx, data); err != nil {
		return err
	}
	if err := publish(ctx, root, item.ID+".srs", data); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.metaCache, item.ID)
	m.mu.Unlock()
	return nil
}

func (m *Manager) setStatus(id, state string) {
	m.mu.Lock()
	m.status[id] = state
	m.mu.Unlock()
}
