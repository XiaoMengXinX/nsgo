//go:build linux && !android

package linux

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/scrollbar"
)

// Scroll behavior: content insets widen the offsets, NoScroll keeps the
// wheel and the bar out, and snapping views settle on a snap point once
// the wheel rests or the bar is let go, as NSH's desktops do. A mouse
// wheel's notches move the view directly, as GTK's do. A touchpad
// glides on as its fingers lift (wheelGlide), as a finger's drag does
// (touchscroll.go). Zooming scroll views (MaxZoomScale > MinZoomScale) scale their content around the origin, respond to ItemZoomTo, Ctrl+wheel and two-finger pinches, and pan along both axes.

// zoomAnim is an animated scroll zoom in flight.
type zoomAnim struct {
	ease  scrollbar.ZoomEase
	start time.Time
}

// zoomScale returns v's active scroll zoom scale, 1 when v does not zoom.
func (v *view) zoomScale() float64 {
	if !v.scrollConfig().Zooms() || v.zoom <= 0 {
		return 1
	}
	return v.zoom
}

// zoomValue returns the zoom reported on scroll events: 0 when v does not zoom.
func (v *view) zoomValue() float32 {
	if v.scrollConfig().Zooms() {
		return float32(v.zoomScale())
	}
	return 0
}

// clampOffset clamps offset to v's content limits, accounting for scroll zoom and any active refresh room. A view hidden with its ancestor has no limits until it is laid out again (scrollbar.Unlaid).
func (v *view) clampOffset(offset driver.Point, refreshing bool) driver.Point {
	if scrollbar.Unlaid(v.frame.Size) {
		return offset
	}
	if v.scrollConfig().Zooms() {
		return scrollbar.ClampZoomOffset(v.scrollConfig(), v.frame.Size, v.size, offset, v.zoomScale())
	}
	return scrollbar.ClampRefreshing(v.scrollConfig(), v.frame.Size, v.size, offset, refreshing)
}

// contentPoint maps a point p in v's viewport into v's unzoomed content space.
func (v *view) contentPoint(p driver.Point) driver.Point {
	p.X += v.offset.X
	p.Y += v.offset.Y
	if z := v.zoomScale(); z != 1 {
		zp := driver.Points(z)
		p.X /= zp
		p.Y /= zp
	}
	return p
}

// configureScrollZoom updates v's zoom state after v.scroll changed from old.
func (w *window) configureScrollZoom(v *view, old *driver.ScrollConfig) {
	c := v.scrollConfig()
	if !c.Zooms() {
		v.zooming = nil
		if v.zoom != 0 && v.zoom != 1 {
			v.zoom = 1
			if v.widget != 0 {
				w.queueAllocate(v.widget)
			}
			w.moved(v)
			w.redrawCanvasesUnder(v)
		}
		return
	}
	if !old.Zooms() {
		v.zoom = float64(c.ClampZoom(c.ZoomScale))
		if v.widget != 0 {
			w.queueAllocate(v.widget)
		}
		w.moved(v)
		w.redrawCanvasesUnder(v)
		return
	}
	if c.MinZoomScale != old.MinZoomScale || c.MaxZoomScale != old.MaxZoomScale {
		v.zooming = nil
		z := scrollbar.LimitZoom(c, v.zoomScale(), false)
		if z != v.zoom {
			v.zoom = z
			if v.widget != 0 {
				w.queueAllocate(v.widget)
			}
			w.moved(v)
			w.redrawCanvasesUnder(v)
		}
	}
	if c.ZoomScale != old.ZoomScale {
		w.zoomTo(v, &driver.ZoomRequest{Scale: c.ZoomScale}, true)
	}
}

// zoomTo zooms scroll view v to r.Scale, keeping content point r.Center (or the current viewport center) in the middle of the viewport.
func (w *window) zoomTo(v *view, r *driver.ZoomRequest, animated bool) {
	if r == nil || !v.scrollConfig().Zooms() {
		return
	}
	w.stopWheelGlide()
	w.interruptScroll(v)
	target := scrollbar.LimitZoom(v.scrollConfig(), float64(r.Scale), false)
	focus := driver.Point{X: v.frame.Size.Width / 2, Y: v.frame.Size.Height / 2}
	z := v.zoomScale()
	center := scrollbar.ContentAt(v.offset, focus, z)
	if r.Center != nil {
		center = *r.Center
	}
	if !animated || w.motionReduced() {
		at := scrollbar.ClampZoomOffset(v.scrollConfig(), v.frame.Size, v.size, scrollbar.OffsetFor(center, focus, target), target)
		v.zoom = target
		w.moveOffset(v, at)
		w.restScroll(v)
		return
	}
	ease, at, ok := scrollbar.NewZoomEase(v.scrollConfig(), v.frame.Size, v.size, v.offset, z, center, focus, target)
	if !ok {
		v.zoom = target
		w.moveOffset(v, at)
		w.restScroll(v)
		return
	}
	v.zooming = &zoomAnim{ease: ease, start: time.Now()}
	w.animate(v)
}

// wheelZoom handles Ctrl+wheel over a zooming scroll view, zooming around p.
func (w *window) wheelZoom(p driver.Point, delta float64) bool {
	root := w.view(w.root)
	if root == nil {
		return false
	}
	under := scrollsAt(root, p, nil)
	for _, v := range slices.Backward(under) {
		if !v.scrollConfig().Zooms() || v.scrollConfig().NoPinchZoom {
			continue
		}
		w.stopWheelGlide()
		w.interruptScroll(v)
		focus := v.surfacePoint(p)
		z := v.zoomScale()
		center := scrollbar.ContentAt(v.offset, focus, z)
		next := scrollbar.LimitZoom(v.scrollConfig(), scrollbar.WheelZoom(z, delta*48), false)
		at := scrollbar.ClampZoomOffset(v.scrollConfig(), v.frame.Size, v.size, scrollbar.OffsetFor(center, focus, next), next)
		if next != z || at != v.offset {
			v.zoom = next
			w.moveOffset(v, at)
		}
		return true
	}
	return false
}

// scrollEvent reports kind on scroll view v at its offset, within the content as moveOffset reports it, if v listens.
// nsgo:allow-duplicate the Linux and Windows views are distinct types; the body only forwards to the engine and the geometry observer.
func (w *window) scrollEvent(v *view, kind driver.EventKind) {
	defer w.reportGeometry()
	if v.events.Has(kind) {
		w.engine.Dispatch(driver.Event{Kind: kind, ID: v.id, Point: v.clampOffset(v.offset, false), Value: v.zoomValue(), Count: v.applied})
	}
}

// interruptScroll stops v's pending wheel settle, snap, zoom animation or glide before an app command, touch or scrollbar drag takes over.
func (w *window) interruptScroll(v *view) {
	v.wheel = scrollbar.Wheel{}
	w.interruptScrollAnimation(v)
}

// interruptScrollAnimation lets a new wheel turn stop a snap, zoom or glide while retaining the wheel's pending settlement.
func (w *window) interruptScrollAnimation(v *view) {
	host := scrollbar.InterruptHost{
		Momentum:       v.scrolling != nil && v.scrolling.Momentum,
		ClearAnimation: func() { v.scrolling, v.zooming = nil, nil },
		Gliding:        v.glide != nil,
		Event:          func(kind driver.EventKind) { w.scrollEvent(v, kind) },
		ClearGlide: func() {
			if v.glide == w.wheelMotion {
				w.wheelMotion = nil
			}
			v.glide = nil
		},
	}
	host.Interrupt()
}

// wheelDelta is how far a wheel turn of dx and dy moves v: notches scale
// by v's viewport along each axis, touchpad points pass through.
func (v *view) wheelDelta(dx, dy float64, notches bool) driver.Point {
	d := driver.Point{X: driver.Points(dx), Y: driver.Points(dy)}
	if notches {
		d.X *= wheelNotchStep(v.frame.Size.Width)
		d.Y *= wheelNotchStep(v.frame.Size.Height)
	}
	return d
}

// wheelTurned follows a wheel turn that moved snapping view v by d; the
// frame clock settles it once the wheel rests.
func (w *window) wheelTurned(v *view, d driver.Points) {
	v.wheel.Turn(time.Now(), d)
	w.animate(v)
}

// wheelGlide lets the view the touchpad moved glide on at (vx, vy) points
// per millisecond as the fingers lift, stopping at the edge it reaches:
// touchpads do not bounce here. Snapping views settle once the wheel rests
// instead.
func (w *window) wheelGlide(vx, vy float32) {
	v := w.wheeled
	if v == nil || v.deleted || v.scrollConfig().Behavior.Snaps() || w.motionReduced() {
		return
	}
	c := *v.scrollConfig()
	c.Behavior.NoBounces = true
	at := v.touchView()
	at.Config = &c
	m := at.Release(driver.Point{X: driver.Points(vx), Y: driver.Points(vy)}, time.Now())
	if !m.Moves() {
		return
	}
	v.wheel = scrollbar.Wheel{}
	v.glide, w.wheelMotion = &m, &m
	w.scrollEvent(v, driver.EventMomentumStart)
	w.animate(v)
}

// stopWheelGlide stops the touchpad's glide where it is; the view rests
// as it does when the wheel stops.
func (w *window) stopWheelGlide() {
	v := w.wheeled
	if v == nil || v.deleted || v.glide == nil || v.glide != w.wheelMotion {
		return
	}
	v.glide, w.wheelMotion = nil, nil
	w.scrollEvent(v, driver.EventMomentumEnd)
	w.wheelTurned(v, 0)
}

// restScroll follows v coming to rest, after a drag that set nothing in
// motion, a glide, a snap, an animated scroll or the wheel: it reports
// EventScrollEnd, and the snapping diff clamps that follow v settle.
func (w *window) restScroll(v *view) {
	scrollbar.Rest(w.animator, v.id, func() { w.scrollEvent(v, driver.EventScrollEnd) }, w.startClock)
}

// settle moves snapping view v to where it rests after the user let it
// go at velocity (points per millisecond along its axis).
func (w *window) settle(v *view, velocity float32) {
	host := scrollbar.SettleHost{
		Scroll: func(to driver.Point) { w.scrollTo(v, to) },
		Animate: func(to driver.Point) {
			v.scrolling = &scrollbar.OffsetAnimation{From: v.offset, To: to, Start: time.Now(), Momentum: true}
			w.animate(v)
		},
		Event: func(kind driver.EventKind) { w.scrollEvent(v, kind) },
		Rest:  func() { w.restScroll(v) },
	}
	host.Settle(v.scrollConfig(), v.frame.Size, v.size, v.offset, velocity, w.motionReduced())
}

// releaseBar ends dragging the scroll bar: a snapping view settles.
func (w *window) releaseBar() {
	d := w.barDrag
	w.barDrag = nil
	if d == nil {
		return
	}
	w.updatePointerCursor()
	if d.v.deleted {
		return
	}
	if d.virtual {
		gtkWidgetQueueDraw(w.surface)
	}
	w.scrollEvent(d.v, driver.EventScrollDragEnd)
	w.settle(d.v, 0)
}

// scrollBy moves v's offset by d unclamped, carrying a finger's drag, a
// glide, a snap or a bar drag in flight along: the core keeps the visible
// content in place as rows above it change size.
func (w *window) scrollBy(v *view, d driver.Point) {
	var drag *scrollbar.Drag
	if b := w.barDrag; b != nil && b.v == v {
		drag = &b.drag
	}
	w.touching.Shift(v, d)
	if m := v.glide; m != nil {
		m.Shift(v.scrollConfig(), d)
		m.Fit(v.touchView(), time.Now())
	}
	w.moveOffset(v, scrollbar.RebaseOffset(v.scrollConfig(), v.offset, d, v.scrolling, drag))
}

// setSticky replaces scroll view v's sticky cells; cells no longer
// sticky go back to their frames.
func (w *window) setSticky(v *view, cells []driver.StickyCell) {
	w.stickyBound.Replace(v, v.id, &v.sticky, cells, w.placeSticky, w.pinSticky)
	var nodes []uint32
	for _, c := range cells {
		if c.Node != 0 {
			nodes = append(nodes, c.Node)
		}
	}
	w.animator.BindSticky(v.id, nodes)
	w.syncScrollContent(v)
}

func (w *window) pinSticky(v *view) {
	v.sticky.Pin(v.offset, v.scrollConfig().Horizontal, w.animator, w.placeSticky)
}

func (w *window) placeSticky(id driver.NodeID, shift driver.Point) {
	if v := w.view(id); v != nil {
		w.stick(v, shift)
	}
}

// stick moves cell v by shift from the frame the core gave it.
func (w *window) stick(v *view, shift driver.Point) {
	if shift == v.shift {
		return
	}
	v.shift = shift
	f := v.laid
	f.Origin.X += shift.X
	f.Origin.Y += shift.Y
	v.frame = f
	w.reposition(v)
	w.redrawCanvasesUnder(v)
}

func (w *window) repinBound() {
	w.stickyBound.Repin(w.view, w.pinSticky)
}

// keyScroll scrolls the innermost scroll view around the focused view (or under
// the pointer / window center) that can move in the key's direction. Vertical
// Home and End on non-zooming scroll views are delegated to core before moving
// so destination rows and the scroll command mount together in one batch.
func (w *window) keyScroll(keyval, state uint32) bool {
	mods := modifiers(state)
	horizontal, m, ok := scrollbar.LinuxKeyMove(keyval, mods.Shift, mods.Control, mods.Alt, mods.Platform)
	if !ok {
		return false
	}
	root := w.view(w.root)
	if root == nil {
		return false
	}
	sign := driver.Points(m.Sign())
	var target *view
	if focused := w.focusedView(); focused != nil && focused != root {
		var chain []*view
		for p := focused; p != nil; p = p.parent {
			if p.kind == driver.KindScroll {
				chain = append(chain, p)
			}
		}
		target = pickKeyScrollView(chain, horizontal, sign, true)
	}
	if target == nil {
		at := driver.Point{X: root.frame.Size.Width / 2, Y: root.frame.Size.Height / 2}
		if w.pointerIn {
			at = w.lastPointer
		}
		under := scrollsAt(root, at, nil)
		target = pickKeyScrollView(under, horizontal, sign, false)
	}
	if target == nil {
		return false
	}
	v := target
	c := v.scrollConfig()
	zooms := c.Zooms()
	axisHoriz := c.Horizontal
	if zooms {
		axisHoriz = horizontal
	}
	basePt := v.offset
	if v.scrolling != nil {
		basePt = v.scrolling.To
	}
	lo, hi, base, vp := scrollAxisMetrics(v, axisHoriz, basePt)
	scrollbar.DesktopKeyScroll(scrollbar.DesktopKeyScrollHost{
		Horizontal:   axisHoriz,
		Zooms:        zooms,
		ReduceMotion: w.motionReduced(),
		Base:         base,
		Viewport:     vp,
		Lo:           lo,
		Hi:           hi,
		Behavior:     c.Behavior,
		Interrupt: func() {
			w.stopWheelGlide()
			w.interruptScroll(v)
		},
		MoveTo: func(to driver.Points) bool {
			at := v.offset
			if axisHoriz {
				at.X = to
			} else {
				at.Y = to
			}
			return w.scrollTo(v, at)
		},
		AnimateTo: func(to driver.Points, d time.Duration) {
			at := v.offset
			if axisHoriz {
				at.X = to
			} else {
				at.Y = to
			}
			v.scrolling = &scrollbar.OffsetAnimation{From: v.offset, To: at, Start: time.Now(), Duration: d}
			w.animate(v)
		},
		Rest: func() { w.restScroll(v) },
		Report: func() {
			w.reportScroll(driver.Event{Kind: driver.EventScroll, ID: v.id, Point: v.clampOffset(v.offset, false), Value: v.zoomValue(), Count: v.applied})
		},
		KeyScrolled: func(move driver.KeyMove, postMove bool) {
			if w.engine != nil {
				w.engine.Dispatch(driver.Event{
					Kind:     driver.EventKeyScroll,
					ID:       v.id,
					Index:    move.Kind,
					Value:    move.Delta,
					Finished: postMove,
				})
			}
		},
	}, m, false)
	return true
}

// nsgo:allow-duplicate Linux and Windows views are distinct types; metrics helper maps axis bounds to scrollbar.DesktopKeyScroll.
func scrollAxisMetrics(v *view, horizontal bool, basePt driver.Point) (lo, hi, base, vp driver.Points) {
	c := v.scrollConfig()
	if c.Zooms() {
		loPt := v.clampOffset(driver.Point{X: -1e9, Y: -1e9}, false)
		hiPt := v.clampOffset(driver.Point{X: 1e9, Y: 1e9}, false)
		if horizontal {
			return loPt.X, hiPt.X, basePt.X, v.frame.Size.Width
		}
		return loPt.Y, hiPt.Y, basePt.Y, v.frame.Size.Height
	}
	lo, hi = scrollbar.Limits(c, v.frame.Size, v.size, false)
	if c.Horizontal {
		return lo, hi, basePt.X, v.frame.Size.Width
	}
	return lo, hi, basePt.Y, v.frame.Size.Height
}

// nsgo:allow-duplicate Linux and Windows views are distinct types; canKeyScrollView checks axis limits.
func canKeyScrollView(v *view, horizontal bool, sign driver.Points) bool {
	c := v.scrollConfig()
	if c.Behavior.NoScroll {
		return false
	}
	if !c.Zooms() && horizontal && !c.Horizontal {
		return false
	}
	axisHoriz := c.Horizontal
	if c.Zooms() {
		axisHoriz = horizontal
	}
	lo, hi, at, _ := scrollAxisMetrics(v, axisHoriz, v.offset)
	if hi <= lo {
		return false
	}
	return sign > 0 && at < hi-0.5 || sign < 0 && at > lo+0.5
}

// nsgo:allow-duplicate Linux and Windows views are distinct types; pickKeyScrollView selects matching axis first.
func pickKeyScrollView(chain []*view, horizontal bool, sign driver.Points, innermostFirst bool) *view {
	var fallback *view
	n := len(chain)
	for i := range n {
		v := chain[i]
		if !innermostFirst {
			v = chain[n-1-i]
		}
		if !canKeyScrollView(v, horizontal, sign) {
			continue
		}
		c := v.scrollConfig()
		if c.Horizontal == horizontal || c.Zooms() {
			return v
		}
		// A key across its axis does not turn a page or snap.
		if fallback == nil && !c.Behavior.Snaps() {
			fallback = v
		}
	}
	return fallback
}
