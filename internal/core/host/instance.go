package host

import (
	"context"
	"errors"
	include "ferry/internal/core/boxinclude"
	"ferry/internal/core/compile"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/experimental/clashmode"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type modeController interface {
	Mode() string
	SetMode(string)
}

type networkResetter interface {
	ResetNetwork(context.Context)
}

type instance struct {
	box *box.Box
	*auxiliaryBridges
	cancel          context.CancelFunc
	mixedPort       uint16
	defaultProxyTag string
	resolvers       include.ProbeResolvers
	traffic         trafficController
	mode            modeController
	history         *urltest.HistoryStorage
	network         networkResetter
	probeLatency    func(context.Context, string) (uint16, error)
	groups          map[string]map[string]bool
	nodes           map[string]bool
	ruleLookup      map[adapter.Rule]compile.RuleMeta
	proxyTraffic    *proxyTrafficTracker
	adFilter        *adFilterTelemetry
	started         time.Time
}

type instanceConfig struct {
	options       option.Options
	ruleMeta      []compile.RuleMeta
	nodes         []spec.ParsedNode
	bridgeSecrets []string
	startupDigest string
}

func newInstance(config *instanceConfig, s spec.RunSpec, logs *logBuffer, cachePath string) (*instance, error) {
	logs.configure(s.Log.Level, config.nodes, config.bridgeSecrets...)
	return startInstanceOnce(config, s, logs, cachePath)
}

func startInstanceOnce(config *instanceConfig, s spec.RunSpec, logs *logBuffer, cachePath string) (*instance, error) {
	options := config.options
	options.Experimental = &option.ExperimentalOptions{ClashAPI: &option.ClashAPIOptions{DefaultMode: s.Mode},
		CacheFile: buildCacheFileOptions(cachePath, s.DNS.Mode == "fakeip")}
	resolvers := include.ProbeResolvers{Remote: s.DNS.Remote, Bootstrap: s.DNS.Direct}
	adFilter := newAdFilterTelemetry(s.EffectiveAdMode(), s.EffectiveAdCategories())
	ctx := include.WithAdFilterRecorder(context.Background(), adFilter)
	ctx, cancel := context.WithCancel(include.WithProbeResolvers(service.ExtendContext(include.Context(ctx)), resolvers))
	core, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		cancel()
		return nil, userError("\u5185\u6838\u914d\u7f6e\u521d\u59cb\u5316\u5931\u8d25\uff0c\u8bf7\u68c0\u67e5\u8282\u70b9\u53c2\u6570")
	}
	if config.options.Route != nil {
		config.options.Route.RuleSet = nil
	}
	config.options = option.Options{}
	options = option.Options{} // Release inline rule sets once the router has built them.
	core.LogFactory().AttachPlatformWriter(logs)
	traffic := service.PtrFromContext[trafficcontrol.Manager](ctx)
	mode := service.PtrFromContext[clashmode.Manager](ctx)
	history := service.PtrFromContext[urltest.HistoryStorage](ctx)
	network := service.FromContext[adapter.NetworkManager](ctx)
	if traffic == nil || mode == nil || history == nil || network == nil {
		cancel()
		_ = core.Close()
		return nil, errors.New("missing in-process Clash services")
	}
	proxyTraffic := &proxyTrafficTracker{}
	if core.Router() != nil {
		core.Router().AppendTracker(proxyTraffic)
	}
	if err := core.Start(); err != nil {
		cancel()
		return nil, userError("\u5185\u6838\u542f\u52a8\u5931\u8d25\uff0c\u8bf7\u68c0\u67e5\u8282\u70b9\u53c2\u6570")
	}
	inst := &instance{box: core, cancel: cancel, mixedPort: s.Inbound.MixedPort,
		defaultProxyTag: compile.DefaultProxy(s), resolvers: resolvers, traffic: traffic, adFilter: adFilter,
		mode: mode, history: history, network: network, groups: selectionGroups(s), nodes: nodeSet(s),
		ruleLookup: buildRuleLookup(core, config.ruleMeta), proxyTraffic: proxyTraffic, started: time.Now(),
	}
	if err := inst.finishStart(ctx, s); err != nil {
		return nil, err
	}
	return inst, nil
}

func (i *instance) finishStart(ctx context.Context, s spec.RunSpec) error {
	if i.mode != nil && !strings.EqualFold(i.mode.Mode(), s.Mode) {
		i.mode.SetMode(s.Mode)
		if !strings.EqualFold(i.mode.Mode(), s.Mode) {
			_ = i.close()
			return errors.New("failed to synchronize cached runtime mode")
		}
	}
	startFallbackSupervisors(ctx, i, s.Groups)
	return nil
}

func buildCacheFileOptions(cachePath string, storeFakeIP bool) *option.CacheFileOptions {
	if !storeFakeIP || cachePath == "" || !filepath.IsAbs(cachePath) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		return nil
	}
	return &option.CacheFileOptions{Enabled: true, Path: cachePath, StoreFakeIP: true}
}

func buildRuleLookup(core *box.Box, meta []compile.RuleMeta) map[adapter.Rule]compile.RuleMeta {
	lookup := map[adapter.Rule]compile.RuleMeta{
		nil: {RuleID: spec.BuiltinDefaultRuleID, RuleName: "\u9ed8\u8ba4\u89c4\u5219", Kind: "rule"},
	}
	if core == nil || core.Router() == nil {
		return lookup
	}
	compiled := core.Router().Rules()
	for i := 0; i < len(compiled) && i < len(meta); i++ {
		if meta[i].Kind == "system" || meta[i].Kind == "resolve" {
			continue
		}
		if _, exists := lookup[compiled[i]]; !exists {
			lookup[compiled[i]] = meta[i]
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
	bridgeErr := i.auxiliaryBridges.Close()
	if err := i.box.Close(); err != nil {
		return errors.Join(errors.New("\u5185\u6838\u5173\u95ed\u5931\u8d25\uff0c\u8bf7\u9000\u51fa\u5e94\u7528\u540e\u91cd\u8bd5"), bridgeErr)
	}
	return bridgeErr
}
