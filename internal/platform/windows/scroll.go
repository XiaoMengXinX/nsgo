//go:build windows

package windows

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/scrollbar"
)

// Scroll behavior: content insets widen the offsets, NoScroll keeps the
// wheel and the bar out, and snapping views settle on a snap point once
// the wheel rests or the bar is let go, as NSH's desktops do. Zooming scroll views (MaxZoomScale > MinZoomScale) scale their content around the origin, respond to ItemZoomTo and Ctrl+wheel, and pan along both axes.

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
			w.redrawView(v)
		}
		return
	}
	if !old.Zooms() {
		v.zoom = float64(c.ClampZoom(c.ZoomScale))
		w.redrawView(v)
		return
	}
	if c.MinZoomScale != old.MinZoomScale || c.MaxZoomScale != old.MaxZoomScale {
		v.zooming = nil
		z := scrollbar.LimitZoom(c, v.zoomScale(), false)
		if z != v.zoom {
			v.zoom = z
			w.redrawView(v)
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
func (w *window) wheelZoom(p driver.Point, delta int16) bool {
	root := w.view(w.root)
	if root == nil {
		return false
	}
	under := scrollsAt(root, p, nil)
	for _, v := range slices.Backward(under) {
		if !v.scrollConfig().Zooms() || v.scrollConfig().NoPinchZoom {
			continue
		}
		w.interruptScroll(v)
		focus := v.surfacePoint(p)
		z := v.zoomScale()
		center := scrollbar.ContentAt(v.offset, focus, z)
		// Positive wheel delta (away from user) zooms in, a notch by the default three lines whatever the user set.
		next := scrollbar.LimitZoom(v.scrollConfig(), scrollbar.WheelZoom(z, -float64(delta)/120*float64(3*wheelLine)), false)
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

// interruptScroll stops user scrolling before an app command, touch or scrollbar drag takes over.
func (w *window) interruptScroll(v *view) {
	v.wheeling, v.wheel = nil, nil
	w.interruptScrollAnimation(v)
}

// stopWheelScrolls stops the wheel's eased movement of the views in under at
// their displayed offsets, for a reversed turn or precise input, even at an
// edge where its first delta cannot select a scroll view. Each view but
// target, which the new input moves and settles, settles where it stopped:
// a snapping view snaps and every view reports its scroll's end.
func (w *window) stopWheelScrolls(under []*view, target *view) {
	for _, v := range under {
		if v.wheeling != nil {
			w.interruptScroll(v)
			if v != target {
				w.settle(v, 0)
			}
		}
	}
}

// interruptScrollAnimation lets a new wheel turn stop a snap, zoom or touch glide while retaining the wheel's pending settlement.
func (w *window) interruptScrollAnimation(v *view) {
	host := scrollbar.InterruptHost{
		Momentum:       v.scrolling != nil && v.scrolling.Momentum,
		ClearAnimation: func() { v.scrolling, v.zooming = nil, nil },
		Gliding:        v.glide != nil,
		Event:          func(kind driver.EventKind) { w.scrollEvent(v, kind) },
		ClearGlide:     func() { v.glide = nil },
		AfterGlide:     func() { w.spin(v) },
	}
	host.Interrupt()
}

// wheelTurned follows a wheel turn that moved snapping view v by d, to
// settle it once the wheel rests.
func (w *window) wheelTurned(v *view, d driver.Points) {
	if v.wheel != nil {
		v.wheel.Turn(time.Now(), d)
		return
	}
	turns := &scrollbar.Wheel{}
	v.wheel = turns
	turns.Turn(time.Now(), d)
	w.onFrame(func(now time.Time) bool {
		if v.deleted || v.wheel != turns {
			return false
		}
		if v.wheeling != nil {
			return true
		}
		velocity, ok := turns.Settled(now)
		if ok {
			v.wheel = nil
			w.settle(v, velocity)
		}
		return !ok
	})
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
	w.refreshCursor()
	if d.v.deleted {
		return
	}
	d.v.barShown = time.Now()
	if d.virtual {
		w.redrawView(d.v)
	}
	w.scrollEvent(d.v, driver.EventScrollDragEnd)
	w.settle(d.v, 0)
}

// showBar shows v's scroll bar now and fades it out once v stops moving
// and the pointer leaves it, as macOS's does: IndicatorHold at full, then
// IndicatorFade to nothing. A held thumb stays until it is let go.
func (w *window) showBar(v *view) {
	if v == nil || v.deleted || v.scrollConfig().HideIndicator || (v.field != nil && v.field.config.HideIndicator) {
		return
	}
	if _, _, ok := v.bar().Indicator(); !ok {
		return // nothing to scroll: no bar to show
	}
	v.barShown = time.Now()
	if !v.barTicking {
		v.barTicking = true
		w.onFrame(func(now time.Time) bool {
			if v.deleted {
				v.barTicking = false
				return false
			}
			if w.barDrag != nil && w.barDrag.v == v {
				v.barShown = now
			} else if a := scrollbar.IndicatorAlpha(now.Sub(v.barShown)); a != v.barAlpha {
				v.barAlpha = a
				w.redrawView(v)
			}
			if v.barAlpha <= 0 {
				v.barTicking = false
				return false
			}
			return true
		})
	}
	if v.barAlpha != 1 {
		v.barAlpha = 1
		w.redrawView(v)
	}
}

// scrollBy moves v's offset by d unclamped, carrying a finger's drag, a
// glide, a snap or a bar drag in flight along: the core keeps the visible
// content in place as rows above it change size.
func (w *window) scrollBy(v *view, d driver.Point) {
	var drag *scrollbar.Drag
	if b := w.barDrag; b != nil && b.v == v {
		drag = &b.drag
	}
	if v.wheeling != nil {
		scrollbar.RebaseOffset(v.scrollConfig(), v.offset, d, v.wheeling, nil)
	}
	if t := w.touching; t != nil {
		t.Shift(v, d)
	}
	if m := v.glide; m != nil {
		m.Shift(v.scrollConfig(), d)
		m.Fit(v.touchView(), time.Now())
	}
	w.moveOffset(v, scrollbar.RebaseOffset(v.scrollConfig(), v.offset, d, v.scrolling, drag))
}

// scrollMoveShowsIndicator reports whether an offset move continues a wheel turn, momentum or snap. App-owned ScrollTo, ScrollBy, reveal, inset and animated moves leave the indicator alone.
func scrollMoveShowsIndicator(v *view) bool {
	return v.wheeling != nil || v.scrolling != nil && v.scrolling.Momentum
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
	w.redrawView(v)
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
	w.redrawView(v)
	v.shift = shift
	f := v.laid
	f.Origin.X += shift.X
	f.Origin.Y += shift.Y
	v.frame = f
}

func (w *window) repinBound() {
	w.stickyBound.Repin(w.view, w.pinSticky)
}

// keyScroll scrolls the innermost scroll view around the focused view (or under
// the pointer / window center) that can move in the key's direction. Vertical
// Home and End on non-zooming scroll views are delegated to core before moving
// so destination rows and the scroll command mount together in one batch.
func (w *window) keyScroll(vk, lParam uintptr) bool {
	horizontal, m, ok := scrollbar.WindowsKeyMove(vk, keyDown(vkShift), keyDown(vkControl), keyMessageAlt(lParam), keyDown(vkLWin) || keyDown(vkRWin))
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
			at = w.pointer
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
	} else if v.wheeling != nil {
		basePt = v.wheeling.To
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
		Interrupt:    func() { w.interruptScroll(v) },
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
