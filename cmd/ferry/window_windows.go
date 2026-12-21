//go:build windows

package main

import (
	"context"
	"sync"
	"time"
)

type windowPhase uint8

const (
	windowHidden windowPhase = iota
	windowMinimized
	windowUnfocused
	windowFocused
)

func (p windowPhase) visible() bool { return p == windowUnfocused || p == windowFocused }

type managedWindow interface {
	ShowFocus()
	HideWin()
	CloseWin()
	observe(hwnd uintptr) windowPhase
}

type windowMemory interface {
	Trim(func() bool)
	EnableEco(func() bool)
	Restore() bool
}

type windowRuntime struct {
	after      func(time.Duration, func()) func() bool
	memory     windowMemory
	reclaim    func()
	visibility func(uint64, bool)
}

type windowFactory func(uint64, func() bool) managedWindow

type windowView struct {
	generation, epoch uint64
	phase             windowPhase
	ctx               context.Context
}

type windowController struct {
	mu, createMu, effects            sync.Mutex
	commands                         sync.Mutex
	factory                          windowFactory
	rt                               windowRuntime
	current                          managedWindow
	hwnd                             uintptr
	view                             windowView
	cancel                           context.CancelFunc
	wake                             chan struct{}
	parked, lightweight, quitting    bool
	navigated, startupTrimmed        bool
	ecoEpoch                         uint64 // protected by effects
	stopStateTimer, stopStartupTimer func() bool
}

func newWindowController(hidden, lightweight bool, rt windowRuntime, factory windowFactory) *windowController {
	c := windowControllerWithRuntime(hidden, lightweight, rt, factory)
	if !hidden || !lightweight {
		c.ensureWindow()
	}
	return c
}

func windowControllerWithRuntime(hidden, lightweight bool, rt windowRuntime, factory windowFactory) *windowController {
	c := &windowController{rt: rt, factory: factory, wake: make(chan struct{}, 1), parked: hidden, lightweight: lightweight}
	c.view.ctx, c.cancel = context.WithCancel(context.Background())
	return c
}

// Publish the generation before creating the native window: Wails can start requesting assets
// inside NewWithOptions. Never hold the state mutex across a synchronous native UI call.
func (c *windowController) ensureWindow() (managedWindow, uint64, bool) {
	c.createMu.Lock()
	defer c.createMu.Unlock()
	c.mu.Lock()
	if c.current != nil || c.quitting {
		win, gen := c.current, c.view.generation
		c.mu.Unlock()
		return win, gen, false
	}
	c.newGenerationLocked()
	gen := c.view.generation
	c.mu.Unlock()
	win := c.factory(gen, func() bool { return c.handleClosing(gen) })
	c.mu.Lock()
	if c.quitting || c.view.generation != gen {
		c.mu.Unlock()
		win.CloseWin()
		return nil, gen, false
	}
	c.current = win
	c.observeLocked()
	if c.parked && c.view.phase == windowHidden && c.stopStateTimer == nil {
		c.scheduleLocked()
	}
	c.mu.Unlock()
	return win, gen, true
}

func (c *windowController) newGenerationLocked() {
	c.current = nil
	c.hwnd = 0
	c.navigated, c.startupTrimmed = false, false
	c.view.generation++
	c.transitionLocked(windowHidden)
}

func (c *windowController) handleClosing(gen uint64) bool {
	c.mu.Lock()
	if c.view.generation != gen || c.quitting {
		c.mu.Unlock()
		return false
	}
	win := c.current
	c.parked = true
	destroy := c.lightweight || win == nil
	if destroy {
		c.newGenerationLocked()
	} else {
		c.transitionLocked(windowHidden)
	}
	c.mu.Unlock()
	if !destroy {
		c.applyCommand(gen, win, true)
	}
	c.rt.reclaim()
	return !destroy
}

func (c *windowController) Show() bool {
	win, gen, recreated := c.ensureWindow()
	if win == nil {
		return false
	}
	c.mu.Lock()
	if c.quitting || c.view.generation != gen {
		c.mu.Unlock()
		return false
	}
	c.parked = false
	c.mu.Unlock()
	c.applyCommand(gen, win, false)
	c.observe(gen)
	return recreated
}

func (c *windowController) applyCommand(gen uint64, win managedWindow, hide bool) {
	c.commands.Lock()
	defer c.commands.Unlock()
	c.mu.Lock()
	current := c.view.generation == gen && c.parked == hide && !c.quitting
	c.mu.Unlock()
	if !current {
		return
	}
	if hide {
		win.HideWin()
	} else {
		win.ShowFocus()
	}
}

func (c *windowController) SetLightweight(on bool) {
	c.mu.Lock()
	c.lightweight = on
	win := c.current
	if !on || !c.parked || win == nil {
		c.mu.Unlock()
		return
	}
	c.newGenerationLocked()
	c.mu.Unlock()
	win.CloseWin()
	c.rt.reclaim()
}

func (c *windowController) observe(gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.view.generation == gen {
		c.observeLocked()
	}
}

func (c *windowController) observeLocked() {
	p := windowHidden
	if c.current != nil && !c.parked && !c.quitting {
		p = c.current.observe(c.hwnd)
	}
	if c.view.phase != p {
		c.transitionLocked(p)
	}
}

// NativeWindow accesses Wails' UI-owned implementation. Only creation/lifecycle callbacks can
// acquire it on the UI thread. Timers and the poller use the published handle under mu.
func (c *windowController) syncNative(gen uint64, readOnUI func() uintptr) {
	c.mu.Lock()
	if c.view.generation != gen || c.quitting {
		c.mu.Unlock()
		return
	}
	if c.hwnd != 0 {
		c.observeLocked()
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	hwnd := readOnUI()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.view.generation != gen || c.quitting {
		return
	}
	if c.hwnd == 0 {
		c.hwnd = hwnd
	}
	c.observeLocked()
}

func (c *windowController) transitionLocked(phase windowPhase) {
	old := c.view.phase
	oldEpoch := c.view.epoch
	if c.stopStateTimer != nil {
		c.stopStateTimer()
		c.stopStateTimer = nil
	}
	if c.stopStartupTimer != nil {
		c.stopStartupTimer()
		c.stopStartupTimer = nil
	}
	c.cancel()
	c.view.ctx, c.cancel = context.WithCancel(context.Background())
	c.view.epoch++
	c.view.phase = phase
	if c.rt.visibility != nil {
		c.rt.visibility(c.view.generation, phase.visible())
	}
	c.signal()
	if old == windowMinimized || old == windowHidden && oldEpoch != 0 && (phase.visible() || c.current == nil) {
		c.rt.after(0, func() { c.restore(oldEpoch) })
	}
	c.scheduleLocked()
}

func (c *windowController) snapshot() windowView {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observeLocked()
	return c.view
}

func (c *windowController) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *windowController) MarkQuitting() {
	c.mu.Lock()
	if !c.quitting {
		c.quitting = true
		c.newGenerationLocked()
	}
	c.mu.Unlock()
	c.restore(0)
}

func (c *windowController) publish(v windowView, emit func()) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observeLocked()
	if c.view.epoch != v.epoch || !c.view.phase.visible() {
		return false
	}
	emit()
	return true
}

func (c *windowController) IsHidden() bool    { return c.snapshot().phase == windowHidden }
func (c *windowController) IsMinimized() bool { return c.snapshot().phase == windowMinimized }
func (c *windowController) IsFocused() bool   { return c.snapshot().phase == windowFocused }
func (c *windowController) IsSuspended() bool { return !c.snapshot().phase.visible() }
func (c *windowController) IsLightweight() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lightweight
}
