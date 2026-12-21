//go:build windows

package main

import "time"

func (c *windowController) navigationCompleted(gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.view.generation || c.quitting || c.navigated {
		return
	}
	c.observeLocked()
	c.navigated = true
	c.scheduleStartupLocked()
}

func (c *windowController) scheduleLocked() {
	v := c.view
	switch v.phase {
	case windowMinimized:
		c.stopStateTimer = c.rt.after(1500*time.Millisecond, func() { c.minimize(v) })
	case windowHidden:
		if c.current != nil && !c.lightweight && !c.quitting {
			c.stopStateTimer = c.rt.after(1500*time.Millisecond, func() { c.minimize(v) })
		}
	case windowUnfocused:
		c.stopStateTimer = c.rt.after(time.Minute, func() { c.idle(v) })
	}
	c.scheduleStartupLocked()
}

func (c *windowController) scheduleStartupLocked() {
	if !c.navigated || c.startupTrimmed || !c.view.phase.visible() {
		return
	}
	v := c.view
	c.stopStartupTimer = c.rt.after(4*time.Second, func() { c.startup(v) })
}

func (c *windowController) valid(v windowView) bool {
	now := c.snapshot()
	return now.generation == v.generation && now.epoch == v.epoch
}

func (c *windowController) trimAndReclaim(eligible func() bool) {
	c.rt.memory.Trim(eligible)
	if c.rt.reclaim != nil && eligible() {
		c.rt.reclaim()
	}
}

func (c *windowController) startup(v windowView) {
	c.effects.Lock()
	defer c.effects.Unlock()
	c.mu.Lock()
	c.observeLocked()
	if c.view.epoch != v.epoch || c.startupTrimmed {
		c.mu.Unlock()
		return
	}
	c.startupTrimmed = true
	c.mu.Unlock()
	c.trimAndReclaim(func() bool { return c.valid(v) })
}

func (c *windowController) idle(v windowView) {
	c.effects.Lock()
	defer c.effects.Unlock()
	eligible := func() bool { return c.valid(v) }
	if !eligible() {
		return
	}
	c.trimAndReclaim(eligible)
	c.mu.Lock()
	c.observeLocked()
	if c.view.epoch == v.epoch {
		c.stopStateTimer = c.rt.after(5*time.Minute, func() { c.idle(v) })
	}
	c.mu.Unlock()
}

func (c *windowController) minimize(v windowView) {
	c.effects.Lock()
	defer c.effects.Unlock()
	eligible := func() bool { return c.valid(v) }
	if !eligible() {
		return
	}
	c.trimAndReclaim(eligible)
	if eligible() {
		c.ecoEpoch = v.epoch
		c.rt.memory.EnableEco(eligible)
	}
	if !eligible() {
		c.restoreLocked()
	}
}

func (c *windowController) restore(epoch uint64) {
	c.effects.Lock()
	defer c.effects.Unlock()
	if epoch == 0 || epoch == c.ecoEpoch {
		c.restoreLocked()
	}
}

func (c *windowController) restoreLocked() {
	if c.rt.memory.Restore() {
		epoch := c.ecoEpoch
		c.rt.after(time.Second, func() { c.restore(epoch) })
		return
	}
	c.ecoEpoch = 0
}
