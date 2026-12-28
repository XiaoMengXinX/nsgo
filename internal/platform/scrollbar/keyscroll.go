package scrollbar

import (
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// KeyAnimation is the duration of keyboard scroll animations; repeated keys
// retarget an active animation.
const KeyAnimation = 200 * time.Millisecond

// KeyTarget returns the clamped offset along one axis for keyboard scroll move
// m from base within [lo, hi] for a viewport of length viewport.
func KeyTarget(m driver.KeyMove, base, viewport, lo, hi driver.Points) driver.Points {
	var to driver.Points
	switch m.Kind {
	case driver.KeyMovePoints:
		to = base + driver.Points(m.Delta)
	case driver.KeyMovePages:
		page := max(viewport*driver.Points(driver.KeyScrollPage), driver.KeyScrollLine)
		to = base + driver.Points(m.Delta)*page
	case driver.KeyMoveStart:
		to = lo
	case driver.KeyMoveEnd:
		to = hi
	default:
		to = base
	}
	return min(max(to, lo), hi)
}

// KeyJumpFar reports whether a Home or End jump is far enough (> KeyJumpPages
// viewports) to jump immediately instead of animating through unmounted rows.
func KeyJumpFar(m driver.KeyMove, base, to, viewport driver.Points) bool {
	if m.Kind != driver.KeyMoveStart && m.Kind != driver.KeyMoveEnd || viewport <= 0 {
		return false
	}
	d := to - base
	if d < 0 {
		d = -d
	}
	return d > driver.Points(driver.KeyJumpPages)*viewport
}

// DesktopKeyScrollHost bridges a desktop backend's scroll view to
// DesktopKeyScroll.
type DesktopKeyScrollHost struct {
	Horizontal   bool
	Zooms        bool
	ReduceMotion bool
	Base         driver.Points
	Viewport     driver.Points
	Lo, Hi       driver.Points
	Behavior     driver.ScrollBehavior
	Interrupt    func()
	MoveTo       func(driver.Points) bool
	AnimateTo    func(driver.Points, time.Duration)
	Rest         func()
	Report       func()
	KeyScrolled  func(m driver.KeyMove, postMove bool)
}

// DesktopKeyScroll executes keyboard scroll move m on a native desktop surface.
// Vertical Home and End on a non-zooming scroll view are delegated to core
// before moving so destination rows and the scroll command mount together in
// one batch. Other moves jump or animate locally and notify core after. Arrow
// and page keys take a view that snaps or pages on to the next snap point their
// way, as a wheel that came to rest does.
func DesktopKeyScroll(h DesktopKeyScrollHost, m driver.KeyMove, flip bool) {
	if (m.Kind == driver.KeyMoveStart || m.Kind == driver.KeyMoveEnd) && !h.Horizontal && !h.Zooms {
		h.Interrupt()
		h.Report()
		h.KeyScrolled(m, false)
		return
	}
	moved := m
	if flip && moved.Kind == driver.KeyMovePoints {
		moved.Delta = -moved.Delta
	}
	to := KeyTarget(moved, h.Base, h.Viewport, h.Lo, h.Hi)
	if !h.Zooms && (moved.Kind == driver.KeyMovePoints || moved.Kind == driver.KeyMovePages) {
		if at, ok := h.Behavior.SnapTarget(h.Base, to, moved.Sign()*WheelSnap, h.Viewport, h.Hi+h.Viewport); ok {
			to = min(max(at, h.Lo), h.Hi)
		}
	}
	// Base can be the destination of a running animation. A repeated key
	// at the edge must let that animation finish.
	if to != h.Base {
		h.Interrupt()
		if KeyJumpFar(moved, h.Base, to, h.Viewport) || h.ReduceMotion {
			if h.MoveTo(to) {
				h.Rest()
			}
			h.Report()
		} else {
			h.AnimateTo(to, KeyAnimation)
		}
	}
	h.KeyScrolled(m, true)
}

// WindowsKeyMove maps a Windows virtual-key press to a scroll axis and move.
func WindowsKeyMove(vk uintptr, shift, ctrl, alt, meta bool) (horizontal bool, m driver.KeyMove, ok bool) {
	if alt || meta {
		return false, driver.KeyMove{}, false
	}
	const (
		vkSpace = 0x20
		vkPrior = 0x21
		vkNext  = 0x22
		vkEnd   = 0x23
		vkHome  = 0x24
		vkLeft  = 0x25
		vkUp    = 0x26
		vkRight = 0x27
		vkDown  = 0x28
	)
	switch vk {
	case vkHome:
		return false, driver.KeyMove{Kind: driver.KeyMoveStart}, true
	case vkEnd:
		return false, driver.KeyMove{Kind: driver.KeyMoveEnd}, true
	}
	if ctrl {
		return false, driver.KeyMove{}, false
	}
	line := float32(driver.KeyScrollLine)
	switch vk {
	case vkUp:
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case vkDown:
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case vkLeft:
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case vkRight:
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case vkPrior:
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
	case vkNext:
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	case vkSpace:
		if shift {
			return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
		}
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	}
	return false, driver.KeyMove{}, false
}

// LinuxKeyMove maps a GDK keyval press to a scroll axis and move.
func LinuxKeyMove(keyval uint32, shift, ctrl, alt, meta bool) (horizontal bool, m driver.KeyMove, ok bool) {
	if alt || meta {
		return false, driver.KeyMove{}, false
	}
	const (
		gdkSpace      = 0x0020
		gdkHome       = 0xff50
		gdkLeft       = 0xff51
		gdkUp         = 0xff52
		gdkRight      = 0xff53
		gdkDown       = 0xff54
		gdkPageUp     = 0xff55
		gdkPageDown   = 0xff56
		gdkEnd        = 0xff57
		gdkKPHome     = 0xff95
		gdkKPLeft     = 0xff96
		gdkKPUp       = 0xff97
		gdkKPRight    = 0xff98
		gdkKPDown     = 0xff99
		gdkKPPageUp   = 0xff9a
		gdkKPPageDown = 0xff9b
		gdkKPEnd      = 0xff9c
	)
	switch keyval {
	case gdkHome, gdkKPHome:
		return false, driver.KeyMove{Kind: driver.KeyMoveStart}, true
	case gdkEnd, gdkKPEnd:
		return false, driver.KeyMove{Kind: driver.KeyMoveEnd}, true
	}
	if ctrl {
		return false, driver.KeyMove{}, false
	}
	line := float32(driver.KeyScrollLine)
	switch keyval {
	case gdkUp, gdkKPUp:
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case gdkDown, gdkKPDown:
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case gdkLeft, gdkKPLeft:
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case gdkRight, gdkKPRight:
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case gdkPageUp, gdkKPPageUp:
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
	case gdkPageDown, gdkKPPageDown:
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	case gdkSpace:
		if shift {
			return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
		}
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	}
	return false, driver.KeyMove{}, false
}

// MacOSKeyMove maps an AppKit virtual key code and modifiers to a scroll axis
// and move, including Command+Up/Down for Home/End and Option+Up/Down for
// PageUp/PageDown as in AppKit scroll views.
func MacOSKeyMove(code uint16, shift, cmd, opt, ctrl bool) (horizontal bool, m driver.KeyMove, ok bool) {
	const (
		kcSpace    = 49
		kcHome     = 115
		kcPageUp   = 116
		kcEnd      = 119
		kcPageDown = 121
		kcLeft     = 123
		kcRight    = 124
		kcDown     = 125
		kcUp       = 126
	)
	shortcut := cmd || opt || ctrl
	switch {
	case code == kcUp && cmd && !opt && !ctrl:
		code, shortcut = kcHome, false
	case code == kcDown && cmd && !opt && !ctrl:
		code, shortcut = kcEnd, false
	case code == kcUp && opt && !cmd && !ctrl:
		code, shortcut = kcPageUp, false
	case code == kcDown && opt && !cmd && !ctrl:
		code, shortcut = kcPageDown, false
	}
	if shortcut {
		return false, driver.KeyMove{}, false
	}
	line := float32(driver.KeyScrollLine)
	switch code {
	case kcHome:
		return false, driver.KeyMove{Kind: driver.KeyMoveStart}, true
	case kcEnd:
		return false, driver.KeyMove{Kind: driver.KeyMoveEnd}, true
	case kcPageUp:
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
	case kcPageDown:
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	case kcUp:
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case kcDown:
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case kcLeft:
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case kcRight:
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case kcSpace:
		if shift {
			return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
		}
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	}
	return false, driver.KeyMove{}, false
}

// WebKeyMove maps a DOM KeyboardEvent.key name to a scroll move for notifying
// core after browser-native scrolling.
func WebKeyMove(key string, shift, ctrl, alt, meta bool) (horizontal bool, m driver.KeyMove, ok bool) {
	if alt || meta {
		return false, driver.KeyMove{}, false
	}
	switch key {
	case "Home":
		return false, driver.KeyMove{Kind: driver.KeyMoveStart}, true
	case "End":
		return false, driver.KeyMove{Kind: driver.KeyMoveEnd}, true
	}
	if ctrl {
		return false, driver.KeyMove{}, false
	}
	line := float32(driver.KeyScrollLine)
	switch key {
	case "ArrowUp":
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case "ArrowDown":
		return false, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case "ArrowLeft":
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -line}, true
	case "ArrowRight":
		return true, driver.KeyMove{Kind: driver.KeyMovePoints, Delta: line}, true
	case "PageUp":
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
	case "PageDown":
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	case " ":
		if shift {
			return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}, true
		}
		return false, driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, true
	}
	return false, driver.KeyMove{}, false
}
