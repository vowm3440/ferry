//go:build windows

package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ferry/internal/app"
	"ferry/internal/instance"
	"ferry/internal/ipc"
	"ferry/internal/memctl"
	"ferry/internal/ui"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type launchOptions struct {
	deepLink            string
	afterServiceInstall bool
	autoStartCore       bool
	restoreSysProxy     bool
	quitRunning         bool
	serviceHandoff      bool
	receiver            *serviceReceiver
}

func main() {
	if app.RunUpdateGuardMode(os.Args[1:]) {
		return
	}
	runDiagnosticIfRequested(os.Args[1:])
	memctl.ConfigureGUI()
	opts := parseLaunchOptions(os.Args[1:])
	if opts.serviceHandoff && (!opts.afterServiceInstall || opts.quitRunning) {
		return
	}
	if opts.quitRunning {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = instance.ForwardQuit(ctx)
		return
	}
	lock, err := opts.instanceLease()
	if err != nil {
		if opts.serviceHandoff {
			return
		}
		if handleRunningInstance(err, opts.deepLink) {
			return
		}
		startupError(err)
		return
	}
	defer func() {
		if err := lock.Close(); err != nil {
			slog.Error(err.Error())
		}
	}()
	launchWithLease(opts, lock)
}

func launchWithLease(opts launchOptions, lock *instance.Lock) {
	executable, err := os.Executable()
	if err != nil {
		slog.Error("无法确定应用安装位置")
		return
	}
	coreExe := filepath.Join(filepath.Dir(executable), "ferry-core.exe")
	configDir, err := resolveConfigDirectory()
	if err != nil {
		startupError(err)
		return
	}
	router := ipc.NewRouter(coreExe, configDir)
	session, err := loadSession(router, opts.serviceHandoff, configDir)
	if err != nil {
		if !opts.serviceHandoff {
			startupError(err)
		}
		return
	}
	session.SetServiceController(app.NewWindowsServiceController(executable, coreExe))
	runDesktop(session, router, lock, executable, opts)
}

func handleRunningInstance(err error, deepLink string) bool {
	if !errors.Is(err, instance.ErrRunning) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if deepLink != "" {
		return instance.ForwardDeepLink(ctx, deepLink) == nil
	}
	return instance.ForwardActivate(ctx) == nil
}

func (opts *launchOptions) instanceLease() (*instance.Lock, error) {
	if opts.serviceHandoff {
		receiver, lock, err := receiveServiceLease(os.Stdin)
		opts.receiver = receiver
		return lock, err
	}
	if opts.afterServiceInstall {
		return instance.AcquireWithTimeout(10 * time.Second)
	}
	return instance.Acquire()
}

func newDesktopApplication(session *app.Session, profile webViewProfile, shutdownAll func(), receiver *serviceReceiver) (*application.App, *app.Core, *app.Settings) {
	core, nodes, settings := session.Services()
	desktop := application.New(application.Options{
		Name: "Ferry", Description: "轻量 Windows 代理客户端",
		Services: []application.Service{
			application.NewService(core), application.NewService(nodes), application.NewService(settings),
			application.NewService(session.Subs()), application.NewService(session.System()),
			application.NewService(session.Connections()), application.NewService(session.Logs()),
			application.NewService(session.Rules()), application.NewService(session.AppGroups()),
			application.NewService(session.RuleSets()), application.NewService(session.Window()),
			application.NewService(session.Update()), application.NewService(session.Scenes()),
		},
		Assets:     application.AssetOptions{Handler: receiver.assets(wrapBootAssets(application.AssetFileServerFS(ui.Assets()), session, profile.legacy)), DisableLogging: true},
		Windows:    devToolsOptions(profile.path),
		OnShutdown: shutdownAll,
	})
	return desktop, core, settings
}

func runDesktop(session *app.Session, router *ipc.Router, lock *instance.Lock, executable string, opts launchOptions) {
	ctx, cancel := context.WithCancel(context.Background())
	var winCtrl *windowController
	var stopOnce sync.Once
	shutdownAll := func() {
		stopOnce.Do(func() {
			if winCtrl != nil {
				winCtrl.MarkQuitting()
			}
			if opts.receiver != nil && !opts.receiver.active.Load() {
				cancel()
				return
			}
			shutdown(cancel, session, router)
		})
	}
	desktop, core, settings := newDesktopApplication(session, desktopProfile(session, executable), shutdownAll, opts.receiver)
	session.EnableTelemetryDemandGate()
	throttle := newTrafficThrottle()
	session.SetEmitter(func(name string, value any) { desktop.Event.Emit(name, value) })
	cfg, _ := settings.Get(ctx)
	startMinimized := opts.serviceHandoff || cfg.StartMinimized && !opts.afterServiceInstall
	winCtrl = newDesktopWindowController(desktop, session, startMinimized, cfg.Lightweight && !opts.serviceHandoff, session.SetTelemetryWindow)
	session.SetViewStateHook(func(page string, connsActive, logsActive bool) {
		throttle.SetActivity(snapshotActivity{connsActive: connsActive, logsActive: logsActive})
		if page == "overview" {
			throttle.ForceNext()
		}
		winCtrl.signal()
	})
	session.SetLightweightHook(func(on bool) error { winCtrl.SetLightweight(on); return nil })
	requestQuit := func() { winCtrl.MarkQuitting(); shutdownAll(); desktop.Quit() }
	session.SetUpdateInstaller(nil, requestQuit)
	session.SetServiceRelauncher(makeServiceRestarter(executable, lock), func() { go requestQuit() })
	opts.receiver.whenReady(ctx, desktop, session, func() {
		if opts.serviceHandoff {
			winCtrl.Show()
			winCtrl.SetLightweight(cfg.Lightweight)
		}
		startDesktopWorkers(ctx, desktop, session, core, cfg, opts, winCtrl, throttle, shutdownAll, requestQuit)
	})
	if err := desktop.Run(); err != nil {
		shutdownAll()
		slog.Error("无法启动 Ferry 窗口")
	}
}

func startDesktopWorkers(ctx context.Context, desktop *application.App, session *app.Session, core *app.Core, cfg app.SettingsValue, opts launchOptions, winCtrl *windowController, throttle *trafficThrottle, shutdownAll, requestQuit func()) {
	go app.CleanupUpdateGuards(ctx, filepath.Join(session.ConfigDir(), "updates"))
	go watchEndSession(ctx, shutdownAll)
	go memctl.StartBackgroundTrimmer(ctx, 30*time.Second)
	go session.RunBackground(ctx)
	go session.RunNetworkAutomation(ctx)
	trayCtrl := setupTray(desktop, winCtrl, session, cfg.Language)
	go startDeepLinkListener(ctx, desktop, winCtrl, requestQuit, opts.deepLink)
	if !opts.serviceHandoff && (opts.autoStartCore || !opts.afterServiceInstall && cfg.AutoStartCore) {
		go autoStartPostServiceInstall(ctx, desktop, core, session, opts)
	}
	go emitSnapshots(ctx, desktop, core, session, winCtrl, trayCtrl, throttle)
	memctl.ReclaimAsync()
}

func autoStartPostServiceInstall(ctx context.Context, desktop *application.App, core *app.Core, session *app.Session, opts launchOptions) {
	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var err error
	if opts.afterServiceInstall {
		err = session.AutoStartAfterServiceInstall(startCtx, opts.restoreSysProxy)
	} else {
		err = core.Start(startCtx)
	}
	if err != nil {
		slog.Error(err.Error())
	}
	statusCtx, statusCancel := context.WithTimeout(ctx, 2*time.Second)
	defer statusCancel()
	desktop.Event.Emit("core:state", core.Status(statusCtx))
}

func shutdown(cancel context.CancelFunc, session *app.Session, router *ipc.Router) {
	cancel()
	for _, close := range []func() error{session.CloseShares, session.RestoreSystemProxy, router.Close} {
		if err := close(); err != nil {
			slog.Error(err.Error())
		}
	}
}

func pollCoreState(ctx context.Context, core *app.Core, session *app.Session) ipc.State {
	recoveryCtx, recoveryCancel := context.WithTimeout(ctx, 15*time.Second)
	recoveryErr := session.RecoverCore(recoveryCtx, time.Now())
	recoveryCancel()
	if ctx.Err() != nil {
		return ipc.State{}
	}
	statusCtx, statusCancel := context.WithTimeout(ctx, 2*time.Second)
	state := core.Status(statusCtx)
	statusCancel()
	if recoveryErr != nil {
		state.Error = recoveryErr.Error()
	}
	return state
}

func stateChanged(a, b ipc.State) bool {
	return a.Status != b.Status || a.Mode != b.Mode || a.Error != b.Error || a.ServiceMode != b.ServiceMode ||
		a.CoreInstanceID != b.CoreInstanceID || a.RestartCount != b.RestartCount
}

func parseLaunchOptions(args []string) launchOptions {
	var opts launchOptions
	for _, arg := range args {
		trimmed := strings.TrimSpace(arg)
		lower := strings.ToLower(trimmed)
		switch {
		case trimmed == "--after-service-install":
			opts.afterServiceInstall = true
		case trimmed == "--service-handoff-v1", trimmed == "--service-handoff-v2":
			opts.serviceHandoff = true
		case trimmed == "--auto-start-core":
			opts.autoStartCore = true
		case trimmed == "--restore-sysproxy":
			opts.restoreSysProxy = true
		case trimmed == "--quit":
			opts.quitRunning = true
		case opts.deepLink == "" && (strings.HasPrefix(lower, "ferry://") || strings.HasPrefix(lower, "clash://") || strings.HasPrefix(lower, "sing-box://")):
			opts.deepLink = trimmed
		}
	}
	return opts
}

func startDeepLinkListener(ctx context.Context, desktop *application.App, winCtrl *windowController, requestQuit func(), initial string) {
	deliver := func(raw string) {
		if raw == instance.QuitToken {
			if requestQuit != nil {
				requestQuit()
			}
			return
		}
		if raw == instance.ActivateToken {
			winCtrl.Show()
			return
		}
		preview, err := app.ParseDeepLinkURL(raw)
		if err != nil {
			return
		}
		recreated := winCtrl.Show()
		if recreated {
			time.Sleep(800 * time.Millisecond)
		}
		desktop.Event.Emit("deeplink:received", preview)
	}
	retryHandoffListener(ctx, func() error { return instance.ListenDeepLinks(ctx, deliver) })
	if initial != "" {
		go func() {
			time.Sleep(1500 * time.Millisecond)
			deliver(initial)
		}()
	}
}
