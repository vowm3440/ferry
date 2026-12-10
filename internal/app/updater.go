package app

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"ferry/internal/release"
	"ferry/internal/update"
	"ferry/internal/wintrust"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type UpdateInfo struct {
	Available  bool   `json:"available"`
	Version    string `json:"version"`
	Channel    string `json:"channel"`
	Configured bool   `json:"configured"`
}

type UpdateState struct {
	Phase    string `json:"phase"` // idle | checking | available | downloading | staged | installing | error | unconfigured
	Version  string `json:"version"`
	Progress int    `json:"progress"`
	Error    string `json:"error,omitempty"`
}

type UpdateSource struct {
	ManifestURL      string
	BetaManifestURL  string
	AlphaManifestURL string
	PublicKey        ed25519.PublicKey
	Client           *http.Client
	StageDir         string
}

// UpdateInstallerFunc launches a verified staged artifact and reports whether
// the running desktop application should exit immediately so files can be replaced.
type UpdateInstallerFunc func(stagedPath string) (shouldQuit bool, err error)

type stagedUpdate struct {
	path     string
	manifest update.Manifest
}

var (
	errInstallerPending = errors.New("正在等待 Windows 确认安装程序启动，请检查授权窗口")
	errManifestNotFound = errors.New("更新服务器返回异常状态")
)

func isValidUpdateChannel(channel string) bool {
	return channel == "stable" || channel == "beta" || channel == "alpha"
}

type pendingUpdateLaunch struct{ decision <-chan error }

func (*pendingUpdateLaunch) Error() string { return errInstallerPending.Error() }

type updateRuntime struct {
	operation sync.Mutex
	pending   *pendingUpdateLaunch // guarded by operation
	source    *UpdateSource
	state     UpdateState
	channel   string // requested channel; a beta check may select a stable release
	manifest  *update.Manifest
	staged    *stagedUpdate
	installer UpdateInstallerFunc
	quit      func()
}

type Update struct{ session *Session }

func (s *Session) Update() *Update { return &Update{session: s} }

func (s *Session) SetUpdateSource(src *UpdateSource) {
	s.updater.operation.Lock()
	defer s.updater.operation.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updater.source = nil
	s.updater.channel = ""
	s.updater.manifest, s.updater.staged = nil, nil
	if src != nil {
		copied := *src
		copied.PublicKey = append(ed25519.PublicKey(nil), src.PublicKey...)
		s.updater.source = &copied
	}
}

func (s *Session) SetUpdateInstaller(installer UpdateInstallerFunc, quit func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updater.installer = installer
	s.updater.quit = quit
}

func (u *Update) GetState(context.Context) (UpdateState, error) {
	u.session.mu.Lock()
	defer u.session.mu.Unlock()
	if u.session.updater.state.Phase == "" {
		if _, err := u.session.resolveUpdateSource(); err != nil {
			return UpdateState{Phase: "unconfigured"}, nil
		}
		return UpdateState{Phase: "idle"}, nil
	}
	return u.session.updater.state, nil
}

func (s *Session) resolveUpdateSource() (UpdateSource, error) {
	if s.updater.source != nil {
		if s.updater.source.ManifestURL == "" || len(s.updater.source.PublicKey) != ed25519.PublicKeySize {
			return UpdateSource{}, release.ErrUpdateUnconfigured
		}
		return *s.updater.source, nil
	}
	feed, err := release.RequireUpdateFeed()
	if err != nil {
		return UpdateSource{}, err
	}
	return UpdateSource{
		ManifestURL:      feed.ManifestURL,
		BetaManifestURL:  feed.BetaManifestURL,
		AlphaManifestURL: feed.AlphaManifestURL,
		PublicKey:        feed.PublicKey,
		StageDir:         filepath.Join(s.configDir, "updates"),
	}, nil
}

func (s *System) CheckUpdate(ctx context.Context, channel string) (UpdateInfo, error) {
	s.session.updater.operation.Lock()
	defer s.session.updater.operation.Unlock()
	if s.session.updater.pending != nil {
		return UpdateInfo{}, errInstallerPending
	}
	if !isValidUpdateChannel(channel) {
		return UpdateInfo{}, errors.New("更新通道无效")
	}
	s.session.mu.Lock()
	if s.session.updater.channel != channel {
		s.session.updater.manifest, s.session.updater.staged = nil, nil
		s.session.updater.channel = channel
	}
	stage := s.session.updater.staged
	src, err := s.session.resolveUpdateSource()
	s.session.mu.Unlock()
	if err != nil {
		s.session.setUpdateState(UpdateState{Phase: "unconfigured", Error: err.Error()})
		return UpdateInfo{Channel: channel, Configured: false}, err
	}
	s.session.setUpdateState(UpdateState{Phase: "checking"})
	manifest, err := checkUpdateCandidate(ctx, src, channel)
	if err != nil {
		if errors.Is(err, update.ErrVersionNotNewer) {
			s.session.mu.Lock()
			s.session.updater.manifest, s.session.updater.staged = nil, nil
			s.session.mu.Unlock()
			s.session.setUpdateState(UpdateState{Phase: "idle", Version: release.Version})
			return UpdateInfo{Available: false, Version: release.Version, Channel: channel, Configured: true}, nil
		}
		state := UpdateState{Phase: "error", Error: err.Error()}
		if stage != nil {
			state.Phase, state.Version, state.Progress = "staged", stage.manifest.Version(), 100
		}
		s.session.setUpdateState(state)
		return UpdateInfo{Channel: channel, Configured: true}, err
	}
	s.session.mu.Lock()
	if stage := s.session.updater.staged; stage != nil && stage.manifest != manifest {
		s.session.updater.staged = nil
	}
	s.session.updater.manifest = &manifest
	s.session.mu.Unlock()
	s.session.setUpdateState(UpdateState{Phase: "available", Version: manifest.Version()})
	return UpdateInfo{Available: true, Version: manifest.Version(), Channel: manifest.Channel(), Configured: true}, nil
}

type updateProbe struct {
	channel     string
	allowAbsent bool
}

type manifestProbeResult struct {
	manifest update.Manifest
	err      error
}

func updateProbes(src UpdateSource, channel string) []updateProbe {
	if channel == "beta" && src.BetaManifestURL != "" && src.BetaManifestURL != src.ManifestURL {
		return []updateProbe{{channel: "beta"}, {channel: "stable"}}
	}
	if channel == "alpha" && src.AlphaManifestURL != "" && src.AlphaManifestURL != src.ManifestURL {
		probes := []updateProbe{{channel: "alpha"}}
		if src.BetaManifestURL != "" && src.BetaManifestURL != src.ManifestURL && src.BetaManifestURL != src.AlphaManifestURL {
			probes = append(probes, updateProbe{channel: "beta", allowAbsent: true})
		}
		return append(probes, updateProbe{channel: "stable"})
	}
	return []updateProbe{{channel: channel}}
}

func checkUpdateCandidate(ctx context.Context, src UpdateSource, channel string) (update.Manifest, error) {
	probes := updateProbes(src, channel)
	if len(probes) == 1 {
		return fetchAndVerifyChannel(ctx, src, probes[0].channel)
	}
	results := make([]manifestProbeResult, len(probes))
	var wg sync.WaitGroup
	wg.Add(len(probes))
	for i, p := range probes {
		go func(idx int, ch string) {
			defer wg.Done()
			m, err := fetchAndVerifyChannel(ctx, src, ch)
			results[idx] = manifestProbeResult{manifest: m, err: err}
		}(i, p.channel)
	}
	wg.Wait()
	return selectHighestManifest(probes, results)
}

func fetchAndVerifyChannel(ctx context.Context, src UpdateSource, channel string) (update.Manifest, error) {
	raw, sig, err := fetchSignedManifest(ctx, src, channel)
	if err != nil {
		return update.Manifest{}, err
	}
	manifest, err := update.VerifyManifest(raw, sig, src.PublicKey, release.Version, channel)
	if err != nil {
		if errors.Is(err, update.ErrVersionNotNewer) {
			return update.Manifest{}, update.ErrVersionNotNewer
		}
		return update.Manifest{}, errors.New("更新清单签名或内容验证失败")
	}
	return manifest, nil
}

func selectHighestManifest(probes []updateProbe, results []manifestProbeResult) (update.Manifest, error) {
	var best update.Manifest
	var hasBest bool
	var firstErr error
	for i, r := range results {
		if r.err == nil {
			if !hasBest || update.NewerVersion(r.manifest.Version(), best.Version()) {
				best, hasBest = r.manifest, true
			}
			continue
		}
		if errors.Is(r.err, update.ErrVersionNotNewer) {
			continue
		}
		if probes[i].allowAbsent && errors.Is(r.err, errManifestNotFound) {
			continue
		}
		if firstErr == nil {
			firstErr = r.err
		}
	}
	if hasBest {
		return best, nil
	}
	if firstErr != nil {
		return update.Manifest{}, firstErr
	}
	return update.Manifest{}, update.ErrVersionNotNewer
}

func (s *System) ApplyUpdate(ctx context.Context) error {
	s.session.updater.operation.Lock()
	defer s.session.updater.operation.Unlock()
	if s.session.updater.pending != nil {
		return errInstallerPending
	}
	s.session.mu.Lock()
	src, err := s.session.resolveUpdateSource()
	manifest := s.session.updater.manifest
	s.session.mu.Unlock()
	if err != nil {
		return err
	}
	if manifest == nil {
		return errors.New("请先检查并验证可用更新")
	}
	if src.StageDir == "" || !filepath.IsAbs(src.StageDir) {
		return errors.New("更新暂存目录无效")
	}
	dir, err := wintrust.PrivateStageDirectory(src.StageDir, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	target := filepath.Join(src.StageDir, stagedFilename(*manifest))
	file, err := lockStagedArtifact(target, *manifest)
	if err != nil {
		_ = os.Remove(target)
		s.session.setUpdateState(UpdateState{Phase: "downloading", Version: manifest.Version(), Progress: 10})
		if err := update.NewDownloader(src.Client).Download(ctx, *manifest, target); err != nil {
			s.session.setUpdateState(UpdateState{Phase: "error", Version: manifest.Version(), Error: "更新包下载或完整性校验失败"})
			return errors.New("更新包下载或完整性校验失败")
		}
	} else {
		file.Close()
	}
	s.session.mu.Lock()
	s.session.updater.staged = &stagedUpdate{target, *manifest}
	s.session.mu.Unlock()
	s.session.setUpdateState(UpdateState{Phase: "staged", Version: manifest.Version(), Progress: 100})
	return nil
}

func (s *System) InstallUpdate(ctx context.Context) error {
	s.session.updater.operation.Lock()
	defer s.session.updater.operation.Unlock()
	if s.session.updater.pending != nil {
		return errInstallerPending
	}
	s.session.mu.Lock()
	stage := s.session.updater.staged
	installer, quit := s.session.updater.installer, s.session.updater.quit
	s.session.mu.Unlock()
	if stage == nil {
		return errors.New("尚未下载并暂存可用更新包")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	shouldQuit, err := s.launchStagedUpdate(ctx, stage, installer)
	var pending *pendingUpdateLaunch
	if errors.As(err, &pending) {
		s.session.updater.pending = pending
		go func() {
			outcome := <-pending.decision
			s.session.updater.operation.Lock()
			defer s.session.updater.operation.Unlock()
			s.session.updater.pending = nil
			s.session.finishInstall(stage, quit, outcome == nil, outcome)
		}()
		return errInstallerPending
	}
	return s.session.finishInstall(stage, quit, shouldQuit, err)
}

func (s *System) launchStagedUpdate(ctx context.Context, stage *stagedUpdate, installer UpdateInstallerFunc) (bool, error) {
	dir, err := wintrust.PrivateStageDirectory(filepath.Dir(stage.path), false)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	file, err := lockStagedArtifact(stage.path, stage.manifest)
	if err != nil {
		return false, err
	}
	defer file.Close()
	s.session.setUpdateState(UpdateState{Phase: "installing", Version: stage.manifest.Version(), Progress: 100})
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if installer != nil {
		return installer(file.FinalPath())
	}
	return defaultLaunchUpdate(ctx, file, stage.manifest)
}

func (s *Session) finishInstall(stage *stagedUpdate, quit func(), shouldQuit bool, err error) error {
	if err != nil {
		s.setUpdateState(UpdateState{Phase: "error", Version: stage.manifest.Version(), Error: err.Error()})
		return err
	}
	if shouldQuit {
		s.mu.Lock()
		s.updater.staged = nil
		s.mu.Unlock()
		if quit != nil {
			quit()
		}
	}
	return nil
}

func stagedFilename(m update.Manifest) string {
	ext := ".bin"
	if parsed, err := url.Parse(m.URL()); err == nil {
		lower := strings.ToLower(parsed.Path)
		if strings.HasSuffix(lower, ".exe") {
			ext = ".exe"
		} else if strings.HasSuffix(lower, ".zip") {
			ext = ".zip"
		}
	}
	return "Ferry-" + m.Version() + ext
}

func lockStagedArtifact(path string, m update.Manifest) (*wintrust.VerifiedFile, error) {
	if filepath.Base(path) != stagedFilename(m) {
		return nil, errors.New("更新包文件名与签名清单不一致")
	}
	file, err := wintrust.Open(path)
	if err != nil {
		return nil, errors.New("无法锁定暂存的更新包")
	}
	digest, size, err := file.Digest(m.Size())
	if err != nil || size != m.Size() || subtle.ConstantTimeCompare([]byte(digest), []byte(m.SHA256())) != 1 {
		file.Close()
		return nil, errors.New("更新包大小或 SHA-256 与签名清单不一致")
	}
	return file, nil
}

func defaultLaunchUpdate(ctx context.Context, file *wintrust.VerifiedFile, m update.Manifest) (bool, error) {
	if strings.EqualFold(filepath.Ext(file.FinalPath()), ".exe") {
		err := launchGuardedInstaller(ctx, file, m)
		return err == nil, err
	}
	return false, exec.Command("explorer.exe", "/select,"+file.FinalPath()).Start()
}

func (s *Session) setUpdateState(st UpdateState) {
	s.mu.Lock()
	s.updater.state = st
	s.mu.Unlock()
	s.emit("update:state", st)
}

func fetchSignedManifest(ctx context.Context, src UpdateSource, channel string) ([]byte, []byte, error) {
	client := src.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	manifestURL := resolveManifestURL(src, channel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, nil, errors.New("无法创建更新请求")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, errors.New("无法连接更新服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil, errManifestNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, errors.New("更新服务器返回异常状态")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, update.MaxManifestBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > update.MaxManifestBytes {
		return nil, nil, errors.New("更新清单大小无效")
	}
	sigText := strings.TrimSpace(resp.Header.Get("X-Ferry-Signature"))
	if sigText == "" {
		sigText, err = fetchCompanionSignature(ctx, client, manifestURL)
		if err != nil {
			return nil, nil, err
		}
	}
	sig, err := base64.StdEncoding.DecodeString(sigText)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, nil, errors.New("更新清单缺少有效的 ed25519 签名")
	}
	return raw, sig, nil
}

func resolveManifestURL(src UpdateSource, channel string) string {
	if channel == "alpha" && src.AlphaManifestURL != "" {
		return src.AlphaManifestURL
	}
	if channel == "beta" && src.BetaManifestURL != "" {
		return src.BetaManifestURL
	}
	if strings.Contains(src.ManifestURL, "{channel}") {
		return strings.ReplaceAll(src.ManifestURL, "{channel}", channel)
	}
	if strings.HasSuffix(src.ManifestURL, ".json") {
		return src.ManifestURL
	}
	return src.ManifestURL + "?channel=" + channel
}

func fetchCompanionSignature(ctx context.Context, client *http.Client, manifestURL string) (string, error) {
	sigURL := strings.SplitN(manifestURL, "?", 2)[0] + ".sig"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sigURL, nil)
	if err != nil {
		return "", errors.New("更新清单缺少有效的 ed25519 签名")
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("更新清单缺少有效的 ed25519 签名")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("更新清单缺少有效的 ed25519 签名")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512))
	if err != nil {
		return "", errors.New("更新清单缺少有效的 ed25519 签名")
	}
	return strings.TrimSpace(string(body)), nil
}
