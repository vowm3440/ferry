package host

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	include "ferry/internal/core/boxinclude"
	"ferry/internal/core/compile"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/option"
	F "github.com/sagernet/sing/common/format"
	"github.com/sagernet/sing/service"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const maxControllerStartAttempts = 3

type instance struct {
	box *box.Box
	*auxiliaryBridges
	cancel          context.CancelFunc
	address         string
	secret          string
	mixedPort       uint16
	defaultProxyTag string
	resolvers       include.ProbeResolvers
	client          *http.Client
	groups          map[string]map[string]bool
	nodes           map[string]bool
	ruleLookup      map[string]compile.RuleMeta
	proxyTraffic    *proxyTrafficTracker
	started         time.Time
}

type instanceConfig struct {
	options       option.Options
	ruleMeta      []compile.RuleMeta
	nodes         []spec.ParsedNode
	bridgeSecrets []string
	startupDigest string
}

func newInstance(config instanceConfig, s spec.RunSpec, logs *logBuffer, cachePath string) (*instance, error) {
	logs.configure(s.Log.Level, config.nodes, config.bridgeSecrets...)
	inst, err := startWithControllerRetry(func() (*instance, string, error) {
		return startInstanceOnce(config, s, logs, cachePath)
	})
	if err != nil {
		if strings.Contains(err.Error(), "bind") || errors.Is(err, syscall.EADDRINUSE) {
			return nil, userError("内核启动失败，请检查代理端口是否被占用及节点参数")
		}
		return nil, err
	}
	return inst, nil
}

func startWithControllerRetry(startOnce func() (*instance, string, error)) (*instance, error) {
	var lastErr error
	for range maxControllerStartAttempts {
		inst, addr, err := startOnce()
		if err == nil {
			return inst, nil
		}
		lastErr = err
		if !isControllerBindError(err, addr) {
			break
		}
	}
	return nil, lastErr
}

func isControllerBindError(err error, addr string) bool {
	if err == nil || addr == "" {
		return false
	}
	msg := err.Error()
	if !strings.Contains(msg, addr) {
		return false
	}
	lower := strings.ToLower(msg)
	return errors.Is(err, syscall.EADDRINUSE) ||
		strings.Contains(lower, "address already in use") ||
		strings.Contains(lower, "only one usage of each socket address") ||
		strings.Contains(lower, "bind:")
}

func startInstanceOnce(config instanceConfig, s spec.RunSpec, logs *logBuffer, cachePath string) (*instance, string, error) {
	address, secret, err := controllerCredentials()
	if err != nil {
		return nil, "", err
	}
	options := config.options
	options.Experimental = &option.ExperimentalOptions{
		ClashAPI: &option.ClashAPIOptions{
			ExternalController: address, Secret: secret, DefaultMode: s.Mode,
			AccessControlAllowOrigin: []string{"http://ferry.invalid"},
		},
		CacheFile: buildCacheFileOptions(cachePath),
	}
	resolvers := include.ProbeResolvers{Remote: s.DNS.Remote, Bootstrap: s.DNS.Direct}
	ctx, cancel := context.WithCancel(include.WithProbeResolvers(service.ExtendContext(include.Context(context.Background())), resolvers))
	core, err := box.New(box.Options{Context: ctx, Options: options})
	options = option.Options{} // Release raw InlineOptions rule-sets immediately after router build.
	if err != nil {
		cancel()
		return nil, address, userError("内核配置初始化失败，请检查节点参数")
	}
	// Passing PlatformLogWriter to box.New implicitly enables sing-box's
	// cache.db. Attach after construction to preserve Ferry's own state source.
	core.LogFactory().AttachPlatformWriter(logs)
	proxyTraffic := &proxyTrafficTracker{}
	if core.Router() != nil {
		core.Router().AppendTracker(proxyTraffic)
	}
	if err := core.Start(); err != nil {
		cancel() // sing-box Start closes partial instances on failure.
		if isControllerBindError(err, address) {
			return nil, address, err
		}
		return nil, address, userError("内核启动失败，请检查代理端口是否被占用及节点参数")
	}
	inst := &instance{box: core, cancel: cancel, address: address, secret: secret, mixedPort: s.Inbound.MixedPort,
		defaultProxyTag: compile.DefaultProxy(s), resolvers: resolvers,
		client: &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}},
		groups: selectionGroups(s), nodes: nodeSet(s), ruleLookup: buildRuleLookup(core, config.ruleMeta),
		proxyTraffic: proxyTraffic, started: time.Now(),
	}
	if err := inst.finishStart(ctx, s, cachePath); err != nil {
		return nil, address, err
	}
	return inst, address, nil
}

func (i *instance) finishStart(ctx context.Context, s spec.RunSpec, cachePath string) error {
	if cachePath != "" {
		syncCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := i.request(syncCtx, http.MethodPatch, "/configs", map[string]string{"mode": s.Mode}, nil)
		cancel()
		if err != nil {
			if closeErr := i.close(); closeErr != nil {
				return userError("内核模式同步及关闭失败，请退出应用后重试")
			}
			return userError("内核模式同步失败，请重试")
		}
	}
	startFallbackSupervisors(ctx, i, s.Groups)
	return nil
}

func buildCacheFileOptions(cachePath string) *option.CacheFileOptions {
	if cachePath == "" || !filepath.IsAbs(cachePath) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		return nil
	}
	return &option.CacheFileOptions{
		Enabled:     true,
		Path:        cachePath,
		StoreFakeIP: true,
		StoreDNS:    true,
	}
}

func buildRuleLookup(core *box.Box, meta []compile.RuleMeta) map[string]compile.RuleMeta {
	lookup := map[string]compile.RuleMeta{
		"final": {RuleID: spec.BuiltinDefaultRuleID, RuleName: "默认规则", Kind: "rule"},
	}
	if core == nil || core.Router() == nil {
		return lookup
	}
	compiled := core.Router().Rules()
	for i := 0; i < len(compiled) && i < len(meta); i++ {
		if meta[i].Kind == "system" || meta[i].Kind == "resolve" {
			continue
		}
		key := F.ToString(compiled[i], " => ", compiled[i].Action())
		if _, exists := lookup[key]; !exists {
			lookup[key] = meta[i]
		}
	}
	return lookup
}

func nodeSet(s spec.RunSpec) map[string]bool {
	nodes := make(map[string]bool, len(s.Nodes))
	for _, node := range s.Nodes {
		nodes[node.ID] = true
	}
	return nodes
}

func controllerCredentials() (string, string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", "", errors.New("无法生成内核控制凭据")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", errors.New("无法分配本机内核控制端口")
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return "", "", errors.New("无法准备本机内核控制端口")
	}
	return address, base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

func selectionGroups(s spec.RunSpec) map[string]map[string]bool {
	groups := make(map[string]map[string]bool)
	if len(s.Groups) == 0 {
		groups[compile.ProxyTag] = make(map[string]bool)
		for _, node := range s.Nodes {
			groups[compile.ProxyTag][node.ID] = true
		}
	}
	for _, group := range s.Groups {
		if group.Type != "select" {
			continue
		}
		groups[group.ID] = make(map[string]bool)
		for _, id := range group.Members {
			groups[group.ID][id] = true
		}
	}
	return groups
}

func (i *instance) close() error {
	i.cancel()
	i.client.CloseIdleConnections()
	bridgeErr := i.auxiliaryBridges.Close()
	if err := i.box.Close(); err != nil {
		return errors.Join(errors.New("内核关闭失败，请退出应用后重试"), bridgeErr)
	}
	return bridgeErr
}
