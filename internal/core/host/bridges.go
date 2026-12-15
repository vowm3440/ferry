package host

import (
	"context"
	"errors"
	"maps"
	"sync"

	"ferry/internal/core/compile"
	"ferry/internal/core/omhybridge"
	"ferry/internal/core/xraybridge"
	"ferry/internal/spec"
)

type bridgeStarters struct {
	xray func(context.Context, spec.XrayBridgeConfig, []spec.ParsedNode, bool) (*xraybridge.Process, map[string]xraybridge.Endpoint, error)
	omhy func(context.Context, spec.XrayBridgeConfig, []spec.ParsedNode, bool) (*omhybridge.Process, map[string]omhybridge.Endpoint, error)
}

type auxiliaryBridges struct {
	xrayBridge  *xraybridge.Process
	omhyBridge  *omhybridge.Process
	cancelWatch context.CancelFunc
	watchers    sync.WaitGroup
}

// Watch the lifetime of this instance, independent of the startup request.
func (b *auxiliaryBridges) watch(logs *logBuffer) {
	if b == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancelWatch = cancel
	if b.xrayBridge != nil {
		b.watchers.Go(func() { b.xrayBridge.Watch(ctx, logs.bridgeReporter("Xray")) })
	}
	if b.omhyBridge != nil {
		b.watchers.Go(func() { b.omhyBridge.Watch(ctx, logs.bridgeReporter("oh-my-hysteria")) })
	}
}

func (b *auxiliaryBridges) Close() error {
	if b == nil {
		return nil
	}
	if b.cancelWatch != nil {
		b.cancelWatch()
		b.watchers.Wait()
	}
	return errors.Join(b.xrayBridge.Close(), b.omhyBridge.Close())
}

func (b *auxiliaryBridges) checkRunning() error {
	if b == nil {
		return nil
	}
	if b.xrayBridge != nil {
		if err := b.xrayBridge.CheckRunning(); err != nil {
			return userError("Xray " + err.Error())
		}
	}
	if b.omhyBridge != nil {
		if err := b.omhyBridge.CheckRunning(); err != nil {
			return userError("oh-my-hysteria " + err.Error())
		}
	}
	return nil
}

// Windows may expand short names when the executable is pinned. Use the
// launched image for TUN matching without changing the saved startup digest.
func (b *auxiliaryBridges) imagePaths() compile.BridgePaths {
	var paths compile.BridgePaths
	if b.xrayBridge != nil {
		paths.Xray = b.xrayBridge.BinaryPath()
	}
	if b.omhyBridge != nil {
		paths.OMHY = b.omhyBridge.BinaryPath()
	}
	return paths
}

func (start bridgeStarters) launch(ctx context.Context, s spec.RunSpec, plan *compile.Plan, service bool) (*auxiliaryBridges, map[string]compile.BridgeEndpoint, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	group := &auxiliaryBridges{}
	var wg sync.WaitGroup
	var xray, omhy map[string]compile.BridgeEndpoint
	if len(plan.Xray) > 0 {
		wg.Go(func() {
			var err error
			group.xrayBridge, xray, err = start.xray(ctx, s.XrayBridge, plan.Xray, service)
			if err != nil {
				cancel(err)
			}
		})
	}
	if len(plan.OMHY) > 0 {
		wg.Go(func() {
			var err error
			group.omhyBridge, omhy, err = start.omhy(ctx, s.OMHYBridge, plan.OMHY, service)
			if err != nil {
				cancel(err)
			}
		})
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return group, nil, err
	}
	if err := group.checkRunning(); err != nil {
		return group, nil, err
	}
	if xray == nil {
		return group, omhy, nil
	}
	maps.Copy(xray, omhy)
	return group, xray, nil
}
