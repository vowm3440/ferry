//go:build windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"
	"time"

	"ferry/internal/app"
	"ferry/internal/release"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type traySnapshot struct {
	running    bool
	mode       string
	sysProxyOn bool
	tunOn      bool
	mixedPort  int
	lang       string
}

type trayLabels struct {
	show, start, stop, restart string
	rule, global, direct       string
	sysProxy, tun, copyEnv     string
	quit                       string
}

type trayController struct {
	mu      sync.Mutex
	tray    *application.SystemTray
	desktop *application.App
	winCtrl *windowController
	session *app.Session
	state   traySnapshot
}

func trayLabelsFor(lang string) trayLabels {
	if lang == "en-US" {
		return trayLabels{
			show: "Show Ferry", start: "Start Core", stop: "Stop Core", restart: "Restart Core",
			rule: "Rule Mode", global: "Global Mode", direct: "Direct Mode",
			sysProxy: "System Proxy", tun: "TUN Mode",
			copyEnv: "Copy Terminal Proxy (PowerShell)", quit: "Quit Ferry",
		}
	}
	return trayLabels{
		show: "显示 Ferry", start: "启动内核", stop: "停止内核", restart: "重启内核",
		rule: "规则模式", global: "全局模式", direct: "直连模式",
		sysProxy: "系统代理", tun: "TUN 模式",
		copyEnv: "复制终端代理命令 (PowerShell)", quit: "退出 Ferry",
	}
}

func terminalProxyPowerShell(port int) string {
	if port < 1 || port > 65535 {
		port = 7890
	}
	return fmt.Sprintf(`$env:HTTP_PROXY="http://127.0.0.1:%d"; $env:HTTPS_PROXY="http://127.0.0.1:%d"; $env:ALL_PROXY="socks5://127.0.0.1:%d"`, port, port, port)
}

func trayTooltipText(s traySnapshot) string {
	if s.lang == "en-US" {
		if !s.running {
			return fmt.Sprintf("Ferry v%s · Stopped", release.Version)
		}
		if s.tunOn {
			return fmt.Sprintf("Ferry v%s · Running (TUN)", release.Version)
		}
		if s.sysProxyOn {
			return fmt.Sprintf("Ferry v%s · Running (SysProxy)", release.Version)
		}
		return fmt.Sprintf("Ferry v%s · Running", release.Version)
	}
	if !s.running {
		return fmt.Sprintf("Ferry v%s · 已停止", release.Version)
	}
	if s.tunOn {
		return fmt.Sprintf("Ferry v%s · 运行中 (TUN)", release.Version)
	}
	if s.sysProxyOn {
		return fmt.Sprintf("Ferry v%s · 运行中 (系统代理)", release.Version)
	}
	return fmt.Sprintf("Ferry v%s · 运行中", release.Version)
}

func setupTray(desktop *application.App, winCtrl *windowController, session *app.Session, initialLang string) *trayController {
	tray := desktop.SystemTray.New()
	tray.SetIcon(trayIcon())
	ctrl := &trayController{
		tray:    tray,
		desktop: desktop,
		winCtrl: winCtrl,
		session: session,
		state:   traySnapshot{mode: "rule", mixedPort: 7890, lang: initialLang},
	}
	tray.OnClick(func() { winCtrl.Show() })
	tray.SetTooltip(trayTooltipText(ctrl.state))
	tray.SetMenu(ctrl.buildMenu(ctrl.state))
	session.SetLanguageHook(func(lang string) {
		ctrl.mu.Lock()
		ctrl.state.lang = lang
		snap := ctrl.state
		ctrl.mu.Unlock()
		tray.SetTooltip(trayTooltipText(snap))
		tray.SetMenu(ctrl.buildMenu(snap))
	})
	go ctrl.Refresh(context.Background())
	return ctrl
}

func (c *trayController) Refresh(ctx context.Context) {
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	core, _, settingsSvc := c.session.Services()
	st := core.Status(qctx)
	cfg, _ := settingsSvc.Get(qctx)
	px, _ := c.session.System().SysProxyStatus(qctx)
	tun, _ := c.session.System().TunStatus(qctx)
	next := traySnapshot{
		running:    st.Status == "running",
		mode:       st.Mode,
		sysProxyOn: px.Enabled,
		tunOn:      tun.Enabled,
		mixedPort:  cfg.MixedPort,
		lang:       cfg.Language,
	}
	c.mu.Lock()
	if next == c.state {
		c.mu.Unlock()
		return
	}
	c.state = next
	c.mu.Unlock()
	c.tray.SetTooltip(trayTooltipText(next))
	c.tray.SetMenu(c.buildMenu(next))
}

func (c *trayController) buildMenu(s traySnapshot) *application.Menu {
	labels := trayLabelsFor(s.lang)
	menu := application.NewMenu()
	menu.Add(labels.show).OnClick(func(*application.Context) { c.winCtrl.Show() })
	core, _, _ := c.session.Services()
	if s.running {
		menu.Add(labels.stop).OnClick(func(*application.Context) { go c.runAction(core.Stop) })
		menu.Add(labels.restart).OnClick(func(*application.Context) { go c.runAction(core.Restart) })
	} else {
		menu.Add(labels.start).OnClick(func(*application.Context) { go c.runAction(core.Start) })
	}
	menu.AddSeparator()
	c.addModeItems(menu, labels, core, s.mode)
	menu.AddSeparator()
	c.addToggleAndCopyItems(menu, labels, s)
	menu.AddSeparator()
	menu.Add(labels.quit).OnClick(func(*application.Context) { c.winCtrl.MarkQuitting(); c.desktop.Quit() })
	return menu
}

func (c *trayController) addModeItems(menu *application.Menu, labels trayLabels, core *app.Core, activeMode string) {
	modes := []struct{ label, value string }{
		{labels.rule, "rule"},
		{labels.global, "global"},
		{labels.direct, "direct"},
	}
	for _, m := range modes {
		val := m.value
		menu.AddRadio(m.label, activeMode == val).OnClick(func(*application.Context) {
			go c.runAction(func(ctx context.Context) error { return core.SetMode(ctx, val) })
		})
	}
}

func (c *trayController) addToggleAndCopyItems(menu *application.Menu, labels trayLabels, s traySnapshot) {
	nextProxy := !s.sysProxyOn
	menu.AddCheckbox(labels.sysProxy, s.sysProxyOn).OnClick(func(*application.Context) {
		go c.runAction(func(ctx context.Context) error { return c.session.System().SetSysProxy(ctx, nextProxy) })
	})
	nextTun := !s.tunOn
	menu.AddCheckbox(labels.tun, s.tunOn).OnClick(func(*application.Context) {
		go c.runAction(func(ctx context.Context) error { return c.session.System().SetTun(ctx, nextTun) })
	})
	port := s.mixedPort
	menu.Add(labels.copyEnv).OnClick(func(*application.Context) {
		c.desktop.Clipboard.SetText(terminalProxyPowerShell(port))
	})
}

func (c *trayController) runAction(action func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := action(ctx)
	c.Refresh(ctx)
	if err != nil {
		c.desktop.Dialog.Error().SetTitle("Ferry").SetMessage(err.Error()).Show()
	}
}

// Rasterise the same gradient, sail and wave as frontend/public/favicon.svg.
func trayIcon() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			dx, dy := math.Max(math.Abs(float64(x)-31.5)-16, 0), math.Max(math.Abs(float64(y)-31.5)-16, 0)
			if dx*dx+dy*dy > 16*16 {
				continue
			}
			t := float64(x+y) / 126
			img.SetRGBA(x, y, color.RGBA{uint8(60 + 95*t), uint8(99 + 24*t), uint8(239 + 16*t), 255})
		}
	}
	for i := 0; i <= 200; i++ {
		t := float64(i) / 200
		paintIconPoint(img, 6+6*t, 13-9*t)
		paintIconPoint(img, 12+6*t, 4+9*t)
		for segment := 0; segment < 2; segment++ {
			x := 3 + 9*t + float64(segment)*9
			y := 17 - 6*t*(1-t)
			if segment == 1 {
				y = 17 + 6*t*(1-t)
			}
			paintIconPoint(img, x, y)
		}
	}
	var buffer bytes.Buffer
	if png.Encode(&buffer, img) != nil {
		return nil
	}
	return buffer.Bytes()
}

func paintIconPoint(img *image.RGBA, x, y float64) {
	x = (12 + (x-12)*.78) * 64 / 24
	y = (13 + (y-12)*.78) * 64 / 24
	for py := int(y) - 3; py <= int(y)+3; py++ {
		for px := int(x) - 3; px <= int(x)+3; px++ {
			dx, dy := float64(px)-x, float64(py)-y
			if dx*dx+dy*dy < 6.3 {
				img.SetRGBA(px, py, color.RGBA{255, 255, 255, 255})
			}
		}
	}
}
