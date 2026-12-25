//go:build darwin && !ios

package macos

import (
	"math"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
	"github.com/nsgo-dev/nsgo/internal/platform/scrollbar"
)

// Scroll views keep offsets of their own, as NSH's macOS backend does. A
// scroll view is a plain view holding its children in a container that
// fills it. Its offset, UIKit's contentOffset, lives in scrollState and
// shows as the container layer's sublayerTransform while it moves, so a
// scroll frame is one layer write. The container's bounds origin takes
// it, as NSClipView scrolls, once the view and the frame clock rest
// (commitDue): setBoundsOrigin: walks the whole subtree, which drops
// frames of a long list. AppKit's geometry (hit tests, conversions,
// tracking areas) follows the bounds, so what asks it first commits
// (commitPending): a press, a mouse move, a scroll gesture's start, a
// selection.
//
// A scroll view moves along its main axis only. Trackpads follow the system: a gesture rubber-bands past the edges unless NoBounces and springs back when the fingers lift, and the momentum after it is the system's, shown in step with the display (scrollbar.Resampler), which bounces at the edge it reaches; snapping views snap from the release instead. Mouse wheels move 40 points a line, as Safari and Chrome do, stop at the edges, and snapping views settle once the notches stop. A scroll stays on the view it began in: a gesture and its momentum until they end, wheel notches while they come within 200 ms. Mouse drags never scroll; the mouse drags the indicator as a scroll bar. Pulling a refreshable view past its top refreshes it, and a spinner, or the app's own indicator, keeps room above the content while it refreshes. A view that zooms moves along both axes instead (zoom.go). DecelerationRate shapes only snaps; the keyboard props do nothing on the Mac, as in NSH.

const (
	// wheelLine is how far a mouse wheel's line scrolls, as in Safari and Chrome on the Mac, and wheelLatch how long its notches stay on the view they began on.
	wheelLine  = 40
	wheelLatch = 200 * time.Millisecond
	// momentumWait is how soon after a gesture the system's momentum
	// begins, if it does.
	momentumWait = 100 * time.Millisecond
	// commitDelay is how long after the last move the bounds commit, and
	// restWait the longest it waits for the frame clock to rest once the
	// view does: past the indicator's fade, so a scroll alone commits when
	// nothing draws, while an endless animation holds it back briefly.
	commitDelay = 140 * time.Millisecond
	restWait    = time.Second
	// A press on the edge's strip (scrollbar.Bar.OnEdge) within thumbSlop of the shown indicator's ends grabs it, as it is thinner than a pointer is precise. Its thickness, inset and margins are scrollbar's.
	thumbSlop driver.Points = 4
)

// phaseMayBegin is the NSEvent phase of fingers resting on the trackpad
// (the others are gesture.go's).
const phaseMayBegin = 32

// phaseKind is what moves a scroll view.
type phaseKind uint8

const (
	atRest phaseKind = iota
	// onThumb: the mouse drags the indicator, from offset from.
	onThumb
	// wheeling: wheel or trackpad input, the last at last and total
	// points so far; gesture for a trackpad's, whose deltas put the
	// offset at raw before the rubber band.
	wheeling
	// awaitingMomentum: a trackpad gesture ended at last, let go at
	// velocity; the system's momentum may follow.
	awaitingMomentum
	// inMomentum: the system's momentum scrolls, at velocity by its event
	// at last.
	inMomentum
	// bouncing: the momentum hit the edge at to at velocity, shown at
	// start; the view bounces back to it.
	bouncing
	// easing: an eased move from from to to, from start for duration; momentum for a snap after a release, user for any move that follows the user's input (a snap or a spring back after a release or a pinch), settles to let the values that snap settle as it arrives. A zooming view eases its zoom too.
	easing
	// pinching: a trackpad pinch zooms the view.
	pinching
)

type scrollPhase struct {
	kind                             phaseKind
	from, to, raw, total             driver.Points
	velocity                         float32
	last, start, duration            time.Duration
	gesture, momentum, user, settles bool
	// A virtual scrollbar thumb drag's logical start and current offset.
	virtual                bool
	virtualFrom, virtualAt float64
	// A zooming view's: rawAt and rawZoom are where a gesture's deltas
	// and a pinch's put the offset and the zoom before the rubber band,
	// and zoom is an easing (zoom.go).
	rawAt   driver.Point
	rawZoom float64
	zoom    zoomEase
}

// scrollState is a scroll view's offset and what moves it.
type scrollState struct {
	config  driver.ScrollConfig
	content driver.Size
	// at is the offset, which shows as the container layer's translation
	// shift until the container's bounds origin takes it: committed.
	at, committed, shift driver.Point
	// zoom is the content's scale, which the container's bounds take at
	// once, as zoomed.
	zoom, zoomed float64
	phase        scrollPhase
	// resampled holds where trackpad events put the offset until frames
	// show it.
	resampled scrollbar.Resampler
	// ticking says the view runs on the frame clock; report that the
	// offset moved since it was last reported.
	ticking, report bool
	// The indicator: when it last showed, its opacity and whether it
	// shows for a dark appearance.
	shown time.Duration
	alpha float32
	dark  bool
	// refreshing shows the spinner, turned spin radians.
	refreshing bool
	spin       float64
	// overlay holds the indicator's layer, thumb, and the spinner's with
	// its spokes above the container; drawn is what the indicator last
	// showed.
	overlay, thumb, spinner objc.ID
	spokes                  [refreshSpokes]objc.ID
	drawn                   indicatorLook
	// edges are the effects at its sides.
	edges [4]edgeView
	// The bounds commit is due at commitAt; armed while a timer waits
	// for it, which saw the view rest from restedAt.
	commitAt, restedAt time.Duration
	armed              bool
	// applied counts the core's ItemScrollTo and ItemScrollBy items,
	// reported with each offset; follow carries an unclamped non-animated
	// ItemScrollTo across a shrinking layout motion; sticky are its sticky cells.
	applied uint32
	follow  macScrollFollow
	sticky  scrollbar.StickyCells
}

// indicatorLook is how the indicator shows.
type indicatorLook struct {
	frame        driver.Bounds
	alpha        float32
	dark, hidden bool
}

// mediaTime is the clock scroll views move on: Core Animation's, which
// NSEvent timestamps count on too.
func mediaTime() time.Duration { return apple.MediaTime() }

func eventTime(event objc.ID) time.Duration {
	return time.Duration(objc.Send[float64](event, selTimestamp) * float64(time.Second))
}

// newScroll makes scroll view v's container, where its children go. The
// container clips them, as NSClipView does: the view's own layer clips as
// its style says.
var (
	selSetBounds        = sel("setBounds:")
	selSetMasksToBounds = sel("setMasksToBounds:")
	selSetOpacity       = sel("setOpacity:")
	selSetPosition      = sel("setPosition:")
)

func (v *view) newScroll() {
	v.sc = &scrollState{zoom: 1, zoomed: 1}
	v.hover = trackingArea(v.native, true)
	v.content = objc.ID(apple.Msg(objc.ID(classContainer), selNew))
	apple.Msg(v.content, selSetWantsLayer, 1)
	apple.Msg(objc.ID(apple.Msg(v.content, selLayer)), selSetMasksToBounds, 1)
	apple.Msg(v.native, selAddSubview, uintptr(v.content))
	apple.Msg(v.content, selRelease)
}

// main returns p along the view's axis.
func (v *view) main(p driver.Point) driver.Points {
	if v.sc.config.Horizontal {
		return p.X
	}
	return p.Y
}

// setMain sets p along the view's axis.
func (v *view) setMain(p *driver.Point, to driver.Points) {
	if v.sc.config.Horizontal {
		p.X = to
	} else {
		p.Y = to
	}
}

// pos is the offset along the view's axis.
func (v *view) pos() driver.Points { return v.main(v.sc.at) }

// viewport is the view's length along its axis.
func (v *view) viewport() driver.Points {
	return v.main(driver.Point{X: v.frame.Size.Width, Y: v.frame.Size.Height})
}

// lead and trail are the content insets before and after the content
// along the axis.
func (v *view) lead() driver.Points {
	in := v.sc.config.Behavior.ContentInset
	return v.main(driver.Point{X: in.Left, Y: in.Top})
}

func (v *view) trail() driver.Points {
	in := v.sc.config.Behavior.ContentInset
	return v.main(driver.Point{X: in.Right, Y: in.Bottom})
}

// restLimits are the offsets the view rests within along its axis.
func (v *view) restLimits() (lo, hi driver.Points) {
	return v.axisLimits(v.sc.config.Horizontal, v.sc.zoom)
}

// axisLimits are the offsets the view rests within along an axis at zoom
// z: from the start of the content inset to the end of the content and
// its trailing inset. A zooming view with CenterContent centers content
// smaller than the viewport.
func (v *view) axisLimits(horizontal bool, z float64) (lo, hi driver.Points) {
	c := &v.sc.config
	in := c.Behavior.ContentInset
	lead, trail, length, viewport := in.Top, in.Bottom, v.sc.content.Height, v.frame.Size.Height
	if horizontal {
		lead, trail, length, viewport = in.Left, in.Right, v.sc.content.Width, v.frame.Size.Width
	}
	length *= driver.Points(z)
	lo = -lead
	if c.CenterContent && c.Zooms() && lead+length+trail < viewport {
		lo -= (viewport - lead - length - trail) / 2
		return lo, lo
	}
	return lo, max(length+trail-viewport, lo)
}

// limits are restLimits with the spinner's room above the content while
// it refreshes.
func (v *view) limits() (lo, hi driver.Points) {
	lo, hi = v.restLimits()
	if v.sc.refreshing && !v.sc.config.Horizontal {
		lo -= v.sc.config.Behavior.RefreshInset()
	}
	return lo, hi
}

// reported is the offset events and the engine see: within the content
// and its insets, as NSH's.
func (v *view) reported() driver.Point {
	p := v.sc.at
	if v.zooms() {
		return v.clampAt(p, v.sc.zoom)
	}
	lo, hi := v.restLimits()
	v.setMain(&p, min(max(v.pos(), lo), hi))
	return p
}

// indicates reports whether the view shows its indicator, which the
// mouse drags as a scroll bar. Unlike NSH's, a horizontal view hides it
// too when the app says so, as on NSGo's other desktops.
func (v *view) indicates() bool { return !v.sc.config.HideIndicator }

// userScrolling reports whether the offset moves under the user's input, which shows the indicator, as AppKit's overlay scrollers do: the wheel, the trackpad and the system's momentum, the indicator dragged, a pinch, and the snap or spring back after them. The app's scrolls (ScrollTo, ScrollBy, a field revealed, a refresh's room, content that shrank) leave it as it is.
func (v *view) userScrolling() bool {
	switch p := v.sc.phase; p.kind {
	case onThumb, wheeling, awaitingMomentum, inMomentum, bouncing, pinching:
		return true
	case easing:
		return p.user
	}
	// Frames still catch up with the trackpad's events.
	return v.sc.resampled.Active()
}

// showIndicator shows the indicator from now, as the user moves the view.
func (v *view) showIndicator() {
	if s := v.sc; v.indicates() {
		s.shown, s.alpha, s.dark = mediaTime(), 1, v.surface.env.Dark
	}
}

// moveTo moves the offset along the axis to pos, unclamped since gestures
// rubber-band, with what follows it: the translation, the sticky cells,
// the indicator, the values bound to the offset and what comes into view.
// The frame clock reports it.
func (v *view) moveTo(pos driver.Points) {
	at := v.sc.at
	v.setMain(&at, pos)
	v.moveZoom(at, v.sc.zoom)
}

// moveZoom is moveTo of an offset along both axes at zoom z.
func (v *view) moveZoom(at driver.Point, z float64) {
	v.placeZoom(at, z, v.userScrolling())
}

func (v *view) placeZoom(at driver.Point, z float64, showIndicator bool) {
	s := v.sc
	if s.at == at && s.zoom == z {
		return
	}
	pos := v.main(at)
	s.at, s.zoom = at, z
	if showIndicator {
		v.showIndicator()
	}
	s.report = true
	sf := v.surface
	if sf.inTransaction {
		v.applyOffset()
		v.drawInputsInSight()
		v.pinSticky()
		v.updateOverlay()
	} else {
		apple.WithoutAnimation(func() {
			v.applyOffset()
			v.drawInputsInSight()
			v.pinSticky()
			v.updateOverlay()
		})
	}
	if v.showEdges() || !s.config.Behavior.FadingEdge.IsNone() {
		v.fadeContent()
	}
	scrolled := sf.animator.Scroll(v.id, v.reported())
	if !s.config.Horizontal && sf.animator.Pull(v.id, max(-v.lead()-pos, 0)) {
		scrolled = true
	}
	// While a batch applies, the animated values are drawn and content is revisited after it.
	if !sf.applying {
		if scrolled {
			apple.WithoutAnimation(sf.applyAnimated)
		}
		sf.revisit()
	}
	sf.contentMoved(true)
	if apple.Msg(v.native, selWindow) != 0 {
		v.tickOn()
	} else {
		v.reportScroll() // no frames come out of a window
	}
}

// applyOffset shows the offset as the container layer's translation from
// its bounds: the pixels move without AppKit's geometry changing, which
// commit then catches up with. A new zoom or a scroll view holding an edited
// (non-sink) input commits at once so AppKit's caret and IME geometry stay
// aligned with the field.
func (v *view) applyOffset() {
	s := v.sc
	if s.zoom != s.zoomed || v.needsLiveBounds() {
		v.commit()
		return
	}
	// The translation is in the content's points, which the bounds scale.
	z := driver.Points(s.zoomed)
	shift := driver.Point{X: (s.committed.X - s.at.X) / z, Y: (s.committed.Y - s.at.Y) / z}
	if shift != s.shift {
		s.shift = shift
		layer := objc.ID(apple.Msg(v.content, selLayer))
		apple.SetSublayerTranslation(layer, float64(shift.X), float64(shift.Y))
		apple.MoveFade(layer, v.fadeBounds())
	}
	if shift != (driver.Point{}) {
		v.armCommit()
	}
}

// needsLiveBounds reports whether scroll view v must move its container's
// bounds live on every step rather than riding sublayerTransform: only when an
// input inside v is currently being edited and is not an idle caretless
// multiline keyboard sink (which draws no caret and commits scroll ancestors on
// IME geometry queries or composition start).
func (v *view) needsLiveBounds() bool {
	if v.surface == nil || len(v.surface.inputs) == 0 {
		return false
	}
	first := v.surface.firstResponder()
	if first == 0 || !objc.Send[bool](first, sel("isKindOfClass:"), apple.Class("NSTextView")) {
		return false
	}
	in := pasteInput(first)
	if in == nil {
		return false
	}
	iv := views[in.field]
	if iv == nil || !iv.inside(v) {
		return false
	}
	return !in.isIdleSink()
}

// drawInputsInSight commits the offset once when the layer translation brings
// a single-line NSTextField into sight beyond AppKit's last visible rect:
// AppKit skips drawing a single-line field whose visibleRect was empty, so one
// commit draws its backing store and subsequent scroll steps keep riding
// sublayerTransform. Multiline text views lay out via
// viewportBoundsForTextViewportLayoutController: without committing bounds.
func (v *view) drawInputsInSight() {
	if v.sc.shift == (driver.Point{}) {
		return
	}
	for in := range v.surface.inputs {
		if in.input == nil || in.input.multiline || !in.inside(v) {
			continue
		}
		part, ok := in.shownPart()
		if !ok {
			continue
		}
		drawn := objc.Send[apple.CGRect](in.native, selVisibleRect)
		if !holds(drawn, part) {
			v.commit()
			return
		}
	}
}

// holds reports whether r holds b, give or take half a point.
func holds(r apple.CGRect, b driver.Bounds) bool {
	const slop = 0.5
	return float64(b.Origin.X) >= r.Origin.X-slop && float64(b.Origin.Y) >= r.Origin.Y-slop &&
		float64(b.Origin.X+b.Size.Width) <= r.Origin.X+r.Size.Width+slop &&
		float64(b.Origin.Y+b.Size.Height) <= r.Origin.Y+r.Size.Height+slop
}

// inside reports whether v is in scroll view sc's content.
func (v *view) inside(sc *view) bool {
	for n := v.up; n != nil; n = n.up {
		if n == sc {
			return true
		}
	}
	return false
}

// armCommit commits the offset to the container's bounds commitDelay
// after it last moved.
func (v *view) armCommit() {
	s := v.sc
	s.commitAt = mediaTime() + commitDelay
	if s.armed {
		return
	}
	s.armed = true
	if v.surface.armed == nil {
		v.surface.armed = map[*view]struct{}{}
	}
	v.surface.armed[v] = struct{}{}
	v.later(commitDelay, v.commitWhenDue)
}

// later runs fn on the main thread after d, if v is still mounted.
func (v *view) later(d time.Duration, fn func()) {
	time.AfterFunc(d, func() {
		apple.OnMain(func() {
			if s := v.surface; !s.closed && int(v.id) < len(s.views) && s.views[v.id] == v {
				fn()
			}
		})
	})
}

func (v *view) commitWhenDue() {
	s := v.sc
	if !s.armed {
		return
	}
	if v.surface.applying {
		v.later(20*time.Millisecond, v.commitWhenDue)
		return
	}
	if !commitDue(mediaTime(), s.commitAt, s.phase.kind == atRest, v.surface.ticking, &s.restedAt) {
		v.later(32*time.Millisecond, v.commitWhenDue)
		return
	}
	v.commit()
}

// commitDue reports whether an armed bounds commit lands at t: the offset
// has not moved since commitAt and the view rests (idle), then once the
// frame clock rests too (busy false) or restWait after the view came to
// rest, which restedAt keeps (0 while it has not). Input and glides go on
// as long as they last, moving the translation only.
func commitDue(t, commitAt time.Duration, idle, busy bool, restedAt *time.Duration) bool {
	if commitAt-t > time.Millisecond || !idle {
		*restedAt = 0
		return false
	}
	if *restedAt == 0 {
		*restedAt = t
	}
	return !busy || t-*restedAt >= restWait
}

// commit moves the offset the translation shows into the container's
// bounds: one walk of the subtree tells AppKit where views are.
func (v *view) commit() {
	s := v.sc
	s.armed, s.restedAt = false, 0
	delete(v.surface.armed, v)
	apple.WithoutAnimation(func() {
		moved := s.committed != s.at || s.zoomed != s.zoom
		if moved {
			s.committed, s.zoomed = s.at, s.zoom
			apple.MsgRect(v.content, selSetBounds, v.contentBounds())
			v.followScrollClip()
		}
		if s.shift != (driver.Point{}) {
			s.shift = driver.Point{}
			apple.SetSublayerTranslation(objc.ID(apple.Msg(v.content, selLayer)), 0, 0)
		}
		if moved {
			v.fadeContent()
		}
	})
}

// contentBounds are the container's bounds for the committed offset and
// zoom: AppKit scales what bounds smaller than its frame hold.
func (v *view) contentBounds() apple.CGRect {
	s := v.sc
	z := s.zoomed
	return apple.Rect(float64(s.committed.X)/z, float64(s.committed.Y)/z,
		float64(v.frame.Size.Width)/z, float64(v.frame.Size.Height)/z)
}

// commitPending commits the offsets still shown as translations, before
// something asks AppKit where views are.
func (s *surface) commitPending() {
	for v := range s.armed {
		v.commit()
	}
}

// sizeScroll keeps the container and the overlay over the view as its
// size changes.
func (v *view) sizeScroll() {
	s := v.sc
	w, h := float64(v.frame.Size.Width), float64(v.frame.Size.Height)
	apple.WithoutAnimation(func() {
		apple.MsgRect(v.content, selSetFrame, apple.Rect(0, 0, w, h))
		if b := v.contentBounds(); objc.Send[apple.CGRect](v.content, selBounds) != b {
			apple.MsgRect(v.content, selSetBounds, b)
		}
		v.followScrollClip()
		// AppKit lays the layer out again.
		apple.SetSublayerTranslation(objc.ID(apple.Msg(v.content, selLayer)), float64(s.shift.X), float64(s.shift.Y))
		if s.overlay != 0 {
			apple.MsgRect(s.overlay, selSetFrame, apple.Rect(0, 0, w, h))
		}
	})
	v.updateOverlay()
	v.placeEdges()
	if !s.follow.active() {
		if v.zooms() {
			v.clampZoom()
		} else if _, hi := v.limits(); v.pos() > hi+0.5 {
			v.tickOn() // the frame pulls it back
		}
	}
}

// tickOn runs the view on the frame clock until it has nothing to do.
func (v *view) tickOn() {
	if v.sc.ticking {
		return
	}
	v.sc.ticking = true
	v.surface.moving(v, true)
}

// moving records whether scroll view v runs on the frame clock, which
// holds the surface's batches for the start of its frames.
func (s *surface) moving(v *view, on bool) {
	switch {
	case on && !s.live[v]:
		if s.live == nil {
			s.live = map[*view]bool{}
		}
		s.live[v] = true
		s.startTicking()
	case !on && s.live[v]:
		delete(s.live, v)
		// What waited for the scroll's frames goes now.
		s.applyQueued()
	}
}

// tickScrolls steps the scroll views on the frame clock at t.
func (s *surface) tickScrolls(t time.Duration) {
	var done []*view
	for v := range s.live {
		if !v.tickScroll(t) {
			done = append(done, v)
		}
	}
	for _, v := range done {
		v.sc.ticking = false
		s.moving(v, false)
	}
}

// scrollsMoving reports whether a scroll view moves on its own or under
// the user's input, an indicator fading aside.
func (s *surface) scrollsMoving() bool {
	if len(s.scrollFollows) > 0 {
		return true
	}
	for v := range s.live {
		if k := v.sc.phase.kind; v.sc.resampled.Active() || k != atRest && k != onThumb {
			return true
		}
	}
	return false
}

// tickScroll steps one frame of the view at t, and reports whether
// frames are still needed.
func (v *view) tickScroll(t time.Duration) bool {
	s := v.sc
	// Events still come in these phases: hold at the newest until the next
	// one rather than end.
	p := s.phase
	input := p.kind == wheeling && p.gesture || p.kind == awaitingMomentum || p.kind == inMomentum
	if s.resampled.Active() {
		// A little more than an interval back: the event after it has come
		// by then, even a little late.
		pos, past := s.resampled.Sample(t - s.resampled.Interval - 2*time.Millisecond)
		v.moveTo(pos)
		if past && !input {
			s.resampled.Reset()
		}
	}
	_, hi := v.limits()
	switch p = s.phase; {
	case p.kind == easing:
		k := float64(t-p.start) / float64(p.duration)
		if v.zooms() {
			v.easeZoom(&p.zoom, scrollbar.EaseOut(min(k, 1)))
		} else {
			v.moveTo(p.from + (p.to-p.from)*driver.Points(scrollbar.EaseOut(k)))
		}
		if k >= 1 {
			s.phase = scrollPhase{}
			if p.momentum {
				v.emit(driver.EventMomentumEnd)
			}
			if p.settles {
				v.scrollEnded()
			}
		}
	case p.kind == wheeling && !p.gesture && t-p.last > scrollbar.WheelIdle:
		// A mouse wheel came to rest: a snapping view moves on to the next
		// snap point the wheel's way.
		s.phase = scrollPhase{}
		if s.config.Behavior.Snaps() {
			var velocity float32
			switch {
			case p.total >= 1:
				velocity = scrollbar.WheelSnap
			case p.total <= -1:
				velocity = -scrollbar.WheelSnap
			}
			v.release(0, velocity)
		} else {
			v.scrollEnded()
		}
	case p.kind == bouncing:
		over, back := scrollbar.Bounce(p.velocity, t-p.start)
		if back {
			s.phase = scrollPhase{}
			s.resampled.Reset()
			v.moveTo(p.to)
			v.emit(driver.EventMomentumEnd)
			v.scrollEnded()
		} else if !s.resampled.Active() {
			v.moveTo(p.to + over)
		}
	case p.kind == awaitingMomentum && t-p.last > momentumWait:
		s.phase = scrollPhase{}
		if v.surface != nil && v.surface.wheels.momentum == v {
			v.surface.wheels.momentum = nil
		}
		v.scrollEnded()
	case p.kind == atRest && !s.follow.active() && v.zooms():
		v.clampZoom()
	case p.kind == atRest && !s.follow.active() && v.pos() > hi+0.5:
		v.moveTo(hi) // the content shrank
	}
	v.reportScroll()
	k := s.phase.kind
	busy := s.resampled.Active() ||
		!(k == atRest || k == onThumb || k == inMomentum || k == wheeling && s.phase.gesture)
	overlays := false
	if k == onThumb {
		s.shown = t // a held thumb stays until let go
	} else if s.alpha > 0 {
		if a := scrollbar.IndicatorAlpha(t - s.shown); a != s.alpha {
			s.alpha, overlays = a, true
		}
		busy = busy || s.alpha > 0
	}
	if !s.config.Horizontal && s.refreshing && v.pos() < -v.lead() && s.config.Behavior.RefreshIndicator == 0 {
		s.spin = math.Mod(t.Seconds()*2*math.Pi, 2*math.Pi)
		overlays, busy = true, true
	}
	if overlays {
		v.updateOverlay()
	}
	return busy
}

// reportScroll reports the offset if it moved since it was last reported.
// In a tick that ends with the frame the app waits for, the report rides
// with that frame: the engine handles both in one pass, where a report
// that woke it on its own cost a second pass and commit every frame.
func (v *view) reportScroll() {
	defer v.surface.reportGeometry()
	s := v.sc
	if !s.report {
		return
	}
	s.report = false
	v.updateAXBar(true)
	if !v.events.Has(driver.EventScroll) || v.surface.engine == nil {
		return
	}
	ev := driver.Event{Kind: driver.EventScroll, ID: v.id, Point: v.reported(), Value: v.zoomValue(), Count: s.applied}
	if sf := v.surface; sf.stepping && sf.frameDue() {
		sf.engine.DispatchBeforeFrame(ev)
	} else {
		sf.engine.Dispatch(ev)
	}
}

// emit reports kind on the scroll view at its offset.
func (v *view) emit(kind driver.EventKind) {
	v.report(driver.Event{Kind: kind, Point: v.reported(), Value: v.zoomValue(), Count: v.sc.applied})
}

// scrollEnded follows the view coming to rest: it reports EventScrollEnd,
// and the values that snap as a scroll ends settle.
func (v *view) scrollEnded() {
	v.emit(driver.EventScrollEnd)
	s := v.surface
	s.animator.Settle(v.id)
	if s.animator.Running() {
		s.startTicking()
	}
}

// interrupt ends any active resize follow and the momentum or snap a new input stops.
func (v *view) interrupt() {
	v.cancelScrollFollow()
	v.interruptPhase()
}

func (v *view) interruptPhase() {
	v.showGoal()
	p := v.sc.phase
	v.sc.phase = scrollPhase{}
	if p.kind == inMomentum || p.kind == bouncing || p.kind == easing && p.momentum {
		v.emit(driver.EventMomentumEnd)
	}
}

func (v *view) scrollFollowLimits() (start, end [2]float64) {
	if v.zooms() {
		xlo, xhi := v.axisLimits(true, v.sc.zoom)
		ylo, yhi := v.axisLimits(false, v.sc.zoom)
		return scrollFollowLimits(v.sc.config.Horizontal, true, xlo, xhi, ylo, yhi)
	}
	lo, hi := v.limits()
	if v.sc.config.Horizontal {
		return scrollFollowLimits(true, false, lo, hi, 0, 0)
	}
	return scrollFollowLimits(false, false, 0, 0, lo, hi)
}

func (s *surface) scrollMotionSizes(v *view) (motionActive bool, currentSize, targetSize [2]float64) {
	m := s.motions[v]
	if m == nil || m.Frame == nil {
		return false, [2]float64{}, [2]float64{}
	}
	target := m.Frame.Target().Size
	return true,
		[2]float64{float64(v.frame.Size.Width), float64(v.frame.Size.Height)},
		[2]float64{float64(target.Width), float64(target.Height)}
}

func (v *view) cancelScrollFollow() {
	if n := v.sc.follow.cancel(); n > 0 {
		v.sc.applied += n
		if v.surface != nil {
			delete(v.surface.scrollFollows, v)
		}
		v.sc.report = true
		v.reportScroll()
	}
}

func (s *surface) advanceScrollFollows() {
	for v := range s.scrollFollows {
		if !s.alive(v) || !v.sc.follow.active() {
			delete(s.scrollFollows, v)
			continue
		}
		sc := v.sc
		userBusy := v.userScrolling() || sc.phase.kind != atRest
		start, end := v.scrollFollowLimits()
		motionActive, curSize, targetSize := s.scrollMotionSizes(v)
		applyTo, appliedDelta, active, cancelled, hadMoved := sc.follow.step(
			start, end, motionActive, curSize, targetSize, userBusy,
		)
		if appliedDelta > 0 {
			sc.applied += appliedDelta
		}
		if !active {
			delete(s.scrollFollows, v)
		}
		if cancelled {
			if appliedDelta > 0 {
				sc.report = true
				v.reportScroll()
			}
			continue
		}
		var moved bool
		if v.zooms() {
			moved = applyTo != sc.at
			sc.follow.recordMove(moved)
			v.moveZoom(applyTo, sc.zoom)
		} else {
			to := v.main(applyTo)
			moved = v.pos() != to
			sc.follow.recordMove(moved)
			v.moveTo(to)
		}
		if appliedDelta > 0 {
			sc.report = true
		}
		v.reportScroll()
		if !active && (moved || hadMoved) {
			v.scrollEnded()
		}
	}
}

// showGoal shows where trackpad events put the view at once, as something
// else moves it from there.
func (v *view) showGoal() {
	if goal, ok := v.sc.resampled.Goal(); ok {
		v.moveTo(goal) // the trackpad's: the indicator shows
		v.sc.resampled.Reset()
	}
}

// goal is where trackpad events put the view, ahead of what shows.
func (v *view) goal() driver.Points {
	if goal, ok := v.sc.resampled.Goal(); ok {
		return goal
	}
	return v.pos()
}

// feed records that a trackpad event at at put the offset at pos, shown
// from the next frame on.
func (v *view) feed(pos driver.Points, at time.Duration) {
	if apple.Msg(v.native, selWindow) == 0 {
		v.moveTo(pos)
		return
	}
	v.sc.resampled.Push(at, pos, v.pos())
	v.tickOn()
}

// animateTo eases to to, clamped to the limits, in d; momentum reports
// the move as momentum, settles lets snapping values settle at its end.
func (v *view) animateTo(to driver.Points, d time.Duration, momentum, settles bool) {
	v.showGoal()
	lo, hi := v.limits()
	to = min(max(to, lo), hi)
	from := v.pos()
	if math.Abs(float64(to-from)) < 0.5 || d <= 0 {
		v.sc.phase = scrollPhase{}
		v.moveTo(to)
		if momentum {
			v.emit(driver.EventMomentumEnd)
		}
		if settles {
			v.scrollEnded()
		}
		return
	}
	v.sc.phase = scrollPhase{kind: easing, from: from, to: to, start: mediaTime(), duration: d, momentum: momentum, settles: settles}
	v.tickOn()
}

// release follows the user letting go at velocity (points per
// millisecond along the axis): the view springs back, snaps or rests. A
// snap goes snapVelocity's way when it is not 0 (a mouse wheel that came
// to rest).
func (v *view) release(velocity, snapVelocity float32) {
	v.showGoal()
	s := v.sc
	b := &s.config.Behavior
	pos := v.pos()
	lo, hi := v.limits()
	if snapVelocity == 0 {
		snapVelocity = velocity
	}
	length := v.main(driver.Point{X: s.content.Width, Y: s.content.Height})
	target, snaps := b.SnapTarget(pos, driver.Projected(pos, velocity, b.Deceleration()), snapVelocity,
		v.viewport(), length+v.trail())
	switch {
	case pos < lo-0.5 || pos > hi+0.5:
		v.animateTo(pos, scrollbar.Animation, false, true)
	case snaps:
		d := scrollbar.SnapDuration(target-pos, velocity)
		if d > 0 {
			v.emit(driver.EventMomentumStart)
		}
		v.animateTo(target, d, d > 0, true)
	default:
		s.phase = scrollPhase{}
		v.scrollEnded()
	}
	// What moves after the release follows the user's input.
	s.phase.user = s.phase.kind == easing
}

// keepScrollStart keeps a scroll view resting at its start there across a ContentInset change, retaining any active refresh room. Keeping the previous RefreshIndicator height lets a simultaneous indicator-height change ease in configureScroll instead of jumping.
func keepScrollStart(oldCfg, newCfg *driver.ScrollConfig, refreshing bool, at driver.Point) driver.Point {
	if newCfg.Behavior.ContentInset == oldCfg.Behavior.ContentInset {
		return at
	}
	next := *newCfg
	next.Behavior.RefreshIndicator = oldCfg.Behavior.RefreshIndicator
	return scrollbar.KeepStart(scrollbar.RestInset(oldCfg, refreshing), scrollbar.RestInset(&next, refreshing), at)
}

// configureScroll applies a scroll view's configuration.
func (v *view) configureScroll(c *driver.ScrollConfig) {
	s := v.sc
	oldCfg := s.config
	old := oldCfg.Behavior.ContentInset
	indicator := oldCfg.Behavior.RefreshIndicator
	zoomed, scale := oldCfg.Zooms(), oldCfg.ZoomScale
	if c.Horizontal != oldCfg.Horizontal || c.Zooms() != zoomed {
		v.cancelScrollFollow()
	}
	s.config = *c
	if !v.indicates() {
		s.alpha = 0
	}
	if c.Behavior.NoScroll && (s.phase.kind == onThumb || s.phase.kind == wheeling) {
		s.phase = scrollPhase{}
	}
	in := c.Behavior.ContentInset
	// A view resting at its start stays there, keeping any refresh room.
	s.at = keepScrollStart(&oldCfg, c, s.refreshing, s.at)
	switch {
	case c.Zooms() && !zoomed:
		s.zoom = float64(c.ClampZoom(c.ZoomScale))
	case c.Zooms() && s.phase.kind != pinching:
		s.zoom = v.limitZoom(s.zoom, false)
	case c.Horizontal:
		// It shows the cross axis's inset.
		s.zoom, s.at.Y = 1, -in.Top
	default:
		s.zoom, s.at.X = 1, -in.Left
	}
	if c.Zooms() && s.phase.kind == atRest && !s.follow.active() {
		s.at = v.clampAt(s.at, s.zoom)
	}
	s.report = s.report || in != old || c.Zooms() != zoomed
	apple.WithoutAnimation(v.applyOffset)
	v.pinSticky()
	v.setRefreshing(c.Refreshing && !c.Horizontal)
	// A refresh in progress keeps the room of the indicator now showing.
	if c.Behavior.RefreshIndicator != indicator && s.refreshing && !c.Horizontal && !(s.phase.kind == wheeling && s.phase.gesture) &&
		v.pos() < -v.lead() {
		v.animateTo(-v.lead()-c.Behavior.RefreshInset(), scrollbar.Animation, false, false)
	}
	v.updateOverlay()
	v.placeEdges()
	if s.phase.kind == atRest && !s.ticking && !s.follow.active() {
		v.commit() // nothing moves: AppKit may as well know
	}
	v.reportScroll()
	if c.Zooms() && zoomed && c.ZoomScale != scale {
		v.zoomTo(&driver.ZoomRequest{Scale: c.ZoomScale}, true)
	}
}

// setContent follows the content's new size: content that shrank below
// the offset pulls it back on the next frame, once the rest of the batch
// (the ItemScrollBy keeping the visible content in place) is applied.
func (v *view) setContent(size driver.Size) {
	v.sc.content = size
	if !v.sc.follow.active() {
		if v.zooms() {
			v.clampZoom()
		} else if _, hi := v.limits(); v.pos() > hi+0.5 {
			v.tickOn()
		}
	}
	v.updateOverlay()
	if v.showEdges() || !v.sc.config.Behavior.FadingEdge.IsNone() {
		v.fadeContent()
	}
}

// setRefreshing shows the spinner above the content, scrolling to it from
// the top, or hides it.
func (v *view) setRefreshing(on bool) {
	s := v.sc
	if s.refreshing == on {
		return
	}
	s.refreshing = on
	v.updateOverlay()
	if s.phase.kind == wheeling && s.phase.gesture {
		return // the fingers hold it
	}
	switch start := -v.lead(); {
	case on && v.pos() <= start+0.5:
		v.animateTo(start-s.config.Behavior.RefreshInset(), scrollbar.Animation, false, false)
	case !on && v.pos() < start:
		v.animateTo(start, scrollbar.Animation, false, false)
	}
}

// pulledToRefresh starts a refresh when a release leaves the view pulled
// far enough past its top, as UIRefreshControl does: the spinner shows
// right away, and the next config says whether the app keeps it.
func (v *view) pulledToRefresh() {
	s := v.sc
	if c := &s.config; !c.Refreshable || c.Horizontal || s.refreshing || v.pos() > -v.lead()-c.Behavior.RefreshThreshold() {
		return
	}
	s.refreshing = true
	v.report(driver.Event{Kind: driver.EventRefresh, Point: v.reported(), Count: s.applied})
	v.updateOverlay()
}

// scrollTo follows ItemScrollTo: the offset goes to p along the axis,
// clamped to what the view shows. When a layout animation is shrinking the
// viewport and a non-animated target lies past the current end, follow holds
// the target and advances it as the viewport shrinks instead of stopping at
// the pre-shrink end.
func (v *view) scrollTo(p driver.Point, animated bool) {
	s := v.sc
	draggingVirtual := s.phase.kind == onThumb && s.phase.virtual
	if !draggingVirtual {
		v.interruptPhase()
	}
	start, end := v.scrollFollowLimits()
	motionActive, curSize, targetSize := v.surface.scrollMotionSizes(v)
	applyTo, appliedDelta, active, hadMoved := s.follow.scrollTo(
		p, animated, draggingVirtual, s.config.Horizontal, v.zooms(),
		start, end, motionActive, curSize, targetSize,
	)
	s.applied += appliedDelta
	if active {
		if v.surface.scrollFollows == nil {
			v.surface.scrollFollows = map[*view]bool{}
		}
		v.surface.scrollFollows[v] = true
	} else {
		delete(v.surface.scrollFollows, v)
	}
	s.report = true
	if v.zooms() {
		if animated && !draggingVirtual {
			v.panTo(applyTo, true)
		} else {
			moved := applyTo != s.at
			if !draggingVirtual {
				s.phase = scrollPhase{}
			}
			s.follow.recordMove(moved)
			v.moveZoom(applyTo, s.zoom)
			v.reportScroll()
			if !active && (moved || hadMoved) {
				v.scrollEnded()
			}
			return
		}
	} else if animated && !draggingVirtual {
		v.animateTo(v.main(applyTo), scrollbar.Animation, false, true)
	} else {
		to := v.main(applyTo)
		moved := v.pos() != to
		s.follow.recordMove(moved)
		v.moveTo(to)
		v.reportScroll()
		if !active && (moved || hadMoved) {
			v.scrollEnded()
		}
		return
	}
	v.reportScroll()
}

// scrollBy follows ItemScrollBy: the core keeps the visible content in
// place as rows above it change size. It is unclamped, as the core knows
// its content, and carries a gesture or animation in flight along.
func (v *view) scrollBy(d driver.Point) {
	s := v.sc
	if !s.follow.scrollBy(d, s.config.Horizontal, v.zooms()) {
		s.applied++
	}
	s.report = true
	// The cross axis would only push the content out of view.
	by := v.main(d)
	switch p := &s.phase; p.kind {
	case onThumb:
		p.from += by
	case wheeling:
		p.raw += by
	case easing:
		p.from += by
		p.to += by
	case bouncing:
		p.to += by
	}
	s.resampled.Shift(by)
	at := s.at
	if v.zooms() {
		s.phase.rawAt.X, s.phase.rawAt.Y = s.phase.rawAt.X+d.X, s.phase.rawAt.Y+d.Y
		at.X, at.Y = at.X+d.X, at.Y+d.Y
	} else {
		v.setMain(&at, v.pos()+by)
	}
	v.placeZoom(at, s.zoom, false)
	v.reportScroll()
}

// reveal scrolls the scroll views around v, animated, so that it shows, as
// phones show the field that gets the keyboard focus.
func (v *view) reveal() {
	s := v.surface
	// The rectangles are AppKit's, which the bounds place.
	s.commitPending()
	// Content the views inside moved, which rectangles measured now do not
	// show yet.
	var moved driver.Point
	win := apple.Msg(v.native, selWindow)
	for n := v.up; n != nil; n = n.up {
		if !s.alive(n) || win == 0 || apple.Msg(n.native, selWindow) != win {
			continue
		}
		r := objc.Send[apple.CGRect](v.native, sel("convertRect:toView:"), objc.Send[apple.CGRect](v.native, selBounds), n.native)
		start := driver.Points(r.Origin.Y) - moved.Y
		length := driver.Points(r.Size.Height)
		if n.sc.config.Horizontal {
			start, length = driver.Points(r.Origin.X)-moved.X, driver.Points(r.Size.Width)
		}
		// A running scroll counts from where it goes.
		base := n.pos()
		if n.sc.phase.kind == easing {
			base = n.sc.phase.to
		}
		start -= base - n.pos()
		lo, hi := n.limits()
		to := min(max(base+scrollbar.RevealDelta(start, start+length, n.viewport()), lo), hi)
		if abs(to-base) < 0.5 {
			continue
		}
		if n.sc.config.Horizontal {
			moved.X += to - base
		} else {
			moved.Y += to - base
		}
		n.interrupt()
		n.animateTo(to, scrollbar.Animation, false, true)
	}
}

// canScroll reports whether the user can move the view by wheel deltas
// (dx, dy), positive as the offset grows: it scrolls and is not at that
// edge yet.
func (v *view) canScroll(dx, dy driver.Points) bool {
	if v.sc.config.Behavior.NoScroll {
		return false
	}
	if v.zooms() {
		return v.zoomCanScroll(dx, dy)
	}
	lo, hi := v.limits()
	if hi <= lo {
		return false
	}
	d, pos := v.wheelDelta(dx, dy), v.pos()
	return d > 0 && pos < hi-0.5 || d < 0 && pos > lo+0.5
}

// canBounce reports whether a trackpad gesture by (dx, dy) may stretch
// the view past its edge: it scrolls, bounces and overflows along the
// gesture's axis, or pulls down a refreshable vertical view past its top.
func (v *view) canBounce(dx, dy driver.Points) bool {
	b := &v.sc.config.Behavior
	horizontal := abs(dx) > abs(dy)
	if b.NoScroll || b.NoBounces || !v.along(horizontal) {
		return false
	}
	if v.zooms() {
		lo, hi := v.axisLimits(horizontal, v.sc.zoom)
		return hi > lo
	}
	if v.sc.config.Refreshable && !v.sc.config.Horizontal && dy < 0 {
		return true
	}
	lo, hi := v.limits()
	return hi > lo
}

// along reports whether the view scrolls along the horizontal axis or
// the vertical one: a zooming view moves along both.
func (v *view) along(horizontal bool) bool {
	return v.sc.config.Horizontal == horizontal || v.zooms()
}

// wheelDelta is the share of wheel deltas (dx, dy) along the axis.
// Vertical wheels scroll horizontal views too.
func (v *view) wheelDelta(dx, dy driver.Points) driver.Points {
	if v.sc.config.Horizontal && dx != 0 {
		return dx
	}
	return dy
}

// keyScroll scrolls the innermost scroll view around the focused view (or under
// the pointer / window center) that can move in the key's direction. Vertical
// Home and End on non-zooming scroll views are delegated to core before moving
// so destination rows and the scroll command mount together in one batch.
func (s *surface) keyScroll(event objc.ID) bool {
	flags := apple.Modifiers(objc.Send[uint](event, sel("modifierFlags")))
	code := objc.Send[uint16](event, sel("keyCode"))
	horizontal, m, ok := scrollbar.MacOSKeyMove(code, flags.Shift, flags.Platform, flags.Alt, flags.Control)
	if !ok {
		return false
	}
	first := s.firstResponder()
	var from *view
	if first != 0 && first != s.native && first != s.window {
		v := views[first]
		if v == nil || v.surface != s || v.input != nil || v.web != nil {
			// A text input, hosted web view, or another surface owns the keys.
			return false
		}
		if v.pressable() && activates(event) {
			return false // Space presses the focused view
		}
		from = v
	}
	sign := driver.Points(m.Sign())
	dx, dy := driver.Points(0), sign
	if horizontal {
		dx, dy = sign, 0
	}
	target := s.keyScrollTargetFrom(from, horizontal, dx, dy)
	if target == nil {
		loc := objc.Send[apple.CGPoint](s.window, sel("mouseLocationOutsideOfEventStream"))
		frame := objc.Send[apple.CGRect](s.native, selBounds)
		inView := objc.Send[apple.CGPoint](s.native, sel("convertPoint:fromView:"), loc, objc.ID(0))
		if inView.X < 0 || inView.Y < 0 || inView.X >= frame.Size.Width || inView.Y >= frame.Size.Height {
			loc = objc.Send[apple.CGPoint](s.native, sel("convertPoint:toView:"), apple.CGPoint{X: frame.Size.Width / 2, Y: frame.Size.Height / 2}, objc.ID(0))
		}
		hit := s.hitTestAt(loc, true)
		if hit != 0 {
			target = s.keyScrollTargetFrom(views[hit], horizontal, dx, dy)
		}
	}
	if target == nil {
		return false
	}
	v := target
	zooms := v.zooms()
	axisHoriz := v.sc.config.Horizontal
	if zooms {
		axisHoriz = horizontal
	}
	var base, lo, hi, vp driver.Points
	if zooms {
		lo, hi = v.axisLimits(axisHoriz, v.sc.zoom)
		if axisHoriz {
			base, vp = v.sc.at.X, v.frame.Size.Width
		} else {
			base, vp = v.sc.at.Y, v.frame.Size.Height
		}
	} else {
		lo, hi = v.limits()
		base = v.pos()
		if v.sc.phase.kind == easing {
			base = v.sc.phase.to
		}
		vp = v.viewport()
	}
	scrollbar.DesktopKeyScroll(scrollbar.DesktopKeyScrollHost{
		Horizontal:   axisHoriz,
		Zooms:        zooms,
		ReduceMotion: s.env.ReduceMotion,
		Base:         base,
		Viewport:     vp,
		Lo:           lo,
		Hi:           hi,
		Behavior:     v.sc.config.Behavior,
		Interrupt:    func() { v.interrupt() },
		MoveTo: func(to driver.Points) bool {
			if zooms {
				at := v.sc.at
				if axisHoriz {
					at.X = to
				} else {
					at.Y = to
				}
				at = v.clampAt(at, v.sc.zoom)
				moved := at != v.sc.at
				v.moveZoom(at, v.sc.zoom)
				return moved
			}
			moved := v.pos() != to
			v.moveTo(to)
			return moved
		},
		AnimateTo: func(to driver.Points, d time.Duration) {
			if zooms {
				at := v.sc.at
				if axisHoriz {
					at.X = to
				} else {
					at.Y = to
				}
				v.panTo(v.clampAt(at, v.sc.zoom), true)
				return
			}
			v.animateTo(to, d, false, true)
		},
		Rest:   func() { v.scrollEnded() },
		Report: func() { v.reportScroll() },
		KeyScrolled: func(move driver.KeyMove, postMove bool) {
			if s.engine != nil {
				s.engine.Dispatch(driver.Event{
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

func (s *surface) keyScrollTargetFrom(from *view, horizontal bool, dx, dy driver.Points) *view {
	var chain []*view
	for v := from; v != nil; v = v.up {
		if s.alive(v) && v.canScroll(dx, dy) {
			chain = append(chain, v)
		}
	}
	for _, v := range chain {
		if v.sc.config.Horizontal == horizontal || v.zooms() {
			return v
		}
	}
	for _, v := range chain {
		// A key across its axis does not turn a page or snap.
		if !v.sc.config.Behavior.Snaps() {
			return v
		}
	}
	return nil
}

func (v *view) pinSticky() {
	v.sc.sticky.Pin(v.sc.at, v.sc.config.Horizontal, v.surface.animator, v.surface.placeSticky)
}

func (v *view) setSticky(cells []driver.StickyCell) {
	pinned := make(map[driver.NodeID]bool)
	for _, c := range cells {
		if c.Pinned {
			pinned[c.Cell] = true
		}
	}
	// Return previously lifted pinned bars that are no longer pinned back
	// into v.content.
	for _, old := range v.sc.sticky {
		if old.Pinned && !pinned[old.Cell] {
			if child := v.surface.viewOf(old.Cell); child != nil && child.pinnedBar && child.up == v {
				child.pinnedBar = false
				apple.Msg(v.content, selAddSubview, uintptr(child.native))
				if child.framed {
					child.place(child.frame)
				}
			}
		}
	}
	// Lift pinned built-in scroll bar hosts out of v.content into v.native
	// so they stay pinned in viewport coordinates without sublayerTransform
	// drift and are never masked by v.content's FadingEdge / EdgeEffects.
	for _, c := range cells {
		if !c.Pinned {
			continue
		}
		if child := v.surface.viewOf(c.Cell); child != nil && child.up == v && !child.pinnedBar {
			child.pinnedBar = true
			child.shift = driver.Point{}
			if v.sc.overlay != 0 {
				const below = ^uintptr(0) // NSWindowBelow (-1)
				apple.Msg(v.native, selAddSubviewPositioned, uintptr(child.native), below, uintptr(v.sc.overlay))
			} else {
				apple.Msg(v.native, selAddSubview, uintptr(child.native))
			}
			if child.framed {
				child.place(child.frame)
			}
		}
	}
	v.surface.stickyBound.Replace(v, v.id, &v.sc.sticky, cells, v.surface.placeSticky, (*view).pinSticky)
	var nodes []uint32
	for _, c := range cells {
		if c.Node != 0 {
			nodes = append(nodes, c.Node)
		}
	}
	v.surface.animator.BindSticky(v.id, nodes)
}

func (s *surface) repinBound() {
	s.stickyBound.Repin(func(id driver.NodeID) *view {
		if v := s.viewOf(id); v != nil && v.sc != nil {
			return v
		}
		return nil
	}, (*view).pinSticky)
}

func (s *surface) placeSticky(id driver.NodeID, shift driver.Point) {
	if v := s.viewOf(id); v != nil {
		if v.pinnedBar {
			shift = driver.Point{}
		}
		if shift != v.shift {
			v.shift = shift
			if v.framed {
				v.place(v.frame)
			}
		}
	}
}

// viewOf returns the view occupying id.
func (s *surface) viewOf(id driver.NodeID) *view {
	if int(id) < len(s.views) {
		return s.views[id]
	}
	return nil
}

// The trackpad and the mouse wheel.

// wheelBegin starts a trackpad gesture on the view; fingers resting on
// the trackpad begin one too, which stops what moves.
func (v *view) wheelBegin() {
	if v.sc.config.Behavior.NoScroll {
		return
	}
	v.interrupt()
	v.sc.phase = scrollPhase{kind: wheeling, last: mediaTime(), gesture: true, raw: v.pos(), rawAt: v.sc.at}
	v.emit(driver.EventScrollDragStart)
}

// wheelBy scrolls by wheel deltas (dx, dy) of an event at at. Outside a
// gesture it is a mouse wheel's, which settles by itself once it stops.
func (v *view) wheelBy(dx, dy driver.Points, at time.Duration) {
	s := v.sc
	if s.config.Behavior.NoScroll {
		return
	}
	if s.phase.kind != wheeling {
		v.interrupt()
		s.phase = scrollPhase{kind: wheeling, raw: v.pos(), rawAt: s.at}
	}
	p := &s.phase
	if v.zooms() {
		v.zoomWheelBy(dx, dy)
		return
	}
	lo, hi := v.limits()
	d, pos := v.wheelDelta(dx, dy), v.pos()
	var to driver.Points
	if p.gesture {
		// Trackpads stretch past the edges, as macOS's do.
		p.raw += d
		to = scrollbar.Dragged(p.raw, lo, hi, v.viewport(), !s.config.Behavior.NoBounces)
	} else {
		// Past an edge (the spinner's room), wheels only move back.
		to = min(max(pos+d, min(lo, pos)), max(hi, pos))
		p.raw = to
	}
	p.total += d
	p.last = mediaTime()
	if p.gesture {
		v.feed(to, at)
	} else {
		v.moveTo(to)
	}
	v.tickOn()
}

// wheelEnd ends a trackpad gesture let go at (vx, vy) points per
// millisecond: the view springs back, snaps, or waits for the system's
// momentum.
func (v *view) wheelEnd(vx, vy float32) {
	s := v.sc
	p := s.phase
	if p.kind != wheeling {
		return
	}
	velocity := float32(v.wheelDelta(driver.Points(vx), driver.Points(vy)))
	s.phase = scrollPhase{}
	if p.gesture {
		v.emit(driver.EventScrollDragEnd)
		v.pulledToRefresh()
	}
	if v.zooms() {
		v.zoomWheelEnd(p.gesture)
		return
	}
	// After the refresh: refreshing lowers the top limit.
	pos := v.goal()
	lo, hi := v.limits()
	outside := pos < lo-0.5 || pos > hi+0.5
	if p.gesture && !outside && !s.config.Behavior.Snaps() {
		s.phase = scrollPhase{kind: awaitingMomentum, last: mediaTime(), velocity: velocity}
		v.tickOn()
		return
	}
	var snap float32
	if velocity == 0 && p.total >= 1 {
		snap = scrollbar.WheelSnap
	} else if velocity == 0 && p.total <= -1 {
		snap = -scrollbar.WheelSnap
	}
	v.release(velocity, snap)
}

// momentumBegin starts the system's momentum after a gesture, and reports
// whether the view takes it: not when it springs back or snaps instead.
func (v *view) momentumBegin() bool {
	if v.sc.phase.kind != awaitingMomentum {
		return false
	}
	v.sc.phase = scrollPhase{kind: inMomentum, velocity: v.sc.phase.velocity}
	v.emit(driver.EventMomentumStart)
	return true
}

// momentumBy moves the view by the system's momentum. At the edge it
// reaches, the view bounces at the momentum's velocity unless NoBounces,
// as AppKit's do, and the rest of the momentum is ignored; otherwise it
// stops there.
func (v *view) momentumBy(dx, dy driver.Points, at time.Duration) {
	p := &v.sc.phase
	if p.kind != inMomentum {
		return
	}
	if v.zooms() {
		v.moveZoom(v.zoomWheelTo(dx, dy), v.sc.zoom)
		return
	}
	lo, hi := v.limits()
	d, pos := v.wheelDelta(dx, dy), v.goal()
	if p.last > 0 && at > p.last {
		p.velocity = float32(float64(d) / (float64(at-p.last) / float64(time.Millisecond)))
	}
	p.last = at
	to := min(max(pos+d, min(lo, pos)), max(hi, pos))
	v.feed(to, at)
	hit := pos+d < lo && pos >= lo-0.5 || pos+d > hi && pos <= hi+0.5
	if hit && !v.sc.config.Behavior.NoBounces {
		// The bounce starts as the frames show the edge, an interval later.
		*p = scrollPhase{kind: bouncing, to: to, velocity: p.velocity, start: at + v.sc.resampled.Interval + 2*time.Millisecond}
	}
}

// momentumEnd ends the system's momentum.
func (v *view) momentumEnd() {
	if v.sc.phase.kind != inMomentum {
		return
	}
	v.sc.phase = scrollPhase{}
	v.emit(driver.EventMomentumEnd)
	v.scrollEnded()
}

// catch stops a snap after a release where it is, as a finger catches a
// glide on iOS, and reports whether it caught one.
func (v *view) catch() bool {
	if p := v.sc.phase; p.kind != easing || !p.momentum {
		return false
	}
	v.interrupt()
	v.scrollEnded()
	return true
}

// The indicator as a scroll bar.

// thumbRect returns the indicator's frame in the view and how far it
// travels along its track, or false when the content fits.
func (v *view) thumbRect() (driver.Bounds, driver.Points, bool) {
	return v.bar().Indicator()
}

// scrollRTL is the direction of the drawn and accessible scroll bar.
func (v *view) scrollRTL() bool { return v.surface != nil && v.surface.rtl }

// bar returns the view's scroll bar, as the shared geometry lays it out.
func (v *view) bar() scrollbar.Bar {
	s := v.sc
	z := driver.Points(s.zoom)
	b := scrollbar.Bar{Horizontal: s.config.Horizontal, RTL: v.scrollRTL(), Frame: v.frame.Size,
		Content: driver.Size{Width: s.content.Width * z, Height: s.content.Height * z}, Offset: s.at, Inset: s.config.Behavior.ContentInset, BarInset: s.config.Behavior.BarInset(),
		VirtualTotal: s.config.VirtualTotal, VirtualOrigin: s.config.VirtualOrigin}
	if s.phase.kind == onThumb && s.phase.virtual {
		b.VirtualAt, b.HasVirtualAt = s.phase.virtualAt, true
	}
	return b
}

// onThumbTrack reports whether p, in the view, is on the indicator's track along the edge, which narrows on a view short across it (scrollbar.Bar.GrabWidth).
func (v *view) onThumbTrack(p driver.Point) bool { return v.bar().OnEdge(p) }

// grabsThumb reports whether a mouse press at p, in the view, grabs the indicator, which on the desktop is a scroll bar. Only a shown one takes the press, whether the view's move or the pointer on its track (hovered) showed it, as AppKit's overlay scrollers do: a faded indicator leaves the press to the content beneath (#3089).
func (v *view) grabsThumb(p driver.Point) bool {
	if !v.indicates() || v.sc.config.Behavior.NoScroll || v.sc.alpha <= 0 || !v.onThumbTrack(p) {
		return false
	}
	r, _, ok := v.thumbRect()
	if !ok {
		return false
	}
	along, start, length := p.Y, r.Origin.Y, r.Size.Height
	if v.sc.config.Horizontal {
		along, start, length = p.X, r.Origin.X, r.Size.Width
	}
	return along >= start-thumbSlop && along <= start+length+thumbSlop
}

// thumbBegin starts the mouse dragging the indicator.
func (v *view) thumbBegin() {
	v.interrupt()
	s := v.sc
	p := scrollPhase{kind: onThumb, from: v.pos()}
	if s.config.VirtualTotal > float64(v.viewport()) {
		at := s.config.VirtualOrigin + float64(v.pos())
		p.virtual, p.virtualFrom, p.virtualAt = true, at, at
	}
	s.phase = p
	s.shown, s.alpha, s.dark = mediaTime(), 1, v.surface.env.Dark
	v.updateOverlay()
	v.tickOn()
	v.emit(driver.EventScrollDragStart)
}

// thumbMove follows the indicator dragged by moved since it was grabbed:
// the content moves the other way, so the thumb follows the pointer.
func (v *view) thumbMove(moved driver.Point) {
	s := v.sc
	if s.phase.kind != onThumb {
		return
	}
	_, travel, ok := v.thumbRect()
	if !ok || travel <= 0 {
		return
	}
	if s.phase.virtual {
		span := max(s.config.VirtualTotal-float64(v.viewport()), 0)
		target := min(max(s.phase.virtualFrom+float64(v.main(moved))*span/float64(travel), 0), span)
		if target == s.phase.virtualAt {
			return
		}
		s.phase.virtualAt = target
		v.updateOverlay()
		if v.surface != nil && v.surface.engine != nil {
			v.surface.engine.Dispatch(driver.Event{Kind: driver.EventVirtualScroll, ID: v.id, VirtualOffset: target, Count: s.applied})
		}
		return
	}
	start, end := v.restLimits()
	lo, hi := v.limits()
	v.moveTo(min(max(s.phase.from+v.main(moved)*(end-start)/travel, lo), hi))
	// Report immediately rather than waiting for the next display-link tick:
	// the drag already moved the layer translation, and the engine coalesces
	// consecutive EventScroll updates in its queue.
	v.reportScroll()
}

// thumbEnd lets the indicator go: it fades from now, and a snapping view
// settles on a snap point.
func (v *view) thumbEnd() {
	s := v.sc
	if s.phase.kind != onThumb {
		return
	}
	s.phase = scrollPhase{}
	s.shown = mediaTime()
	v.updateOverlay()
	v.tickOn()
	v.emit(driver.EventScrollDragEnd)
	v.release(0, 0)
}

// whenScrolling caches whether the user shows scroll bars only while
// scrolling, read again at most once a second.
var whenScrolling struct {
	on   bool
	read time.Time
}

// hovered shows the indicator when loc, a point of the window, is on the edge track, unless the user shows it only while scrolling.
func (v *view) hovered(loc apple.CGPoint) {
	if !v.indicates() || v.sc.config.Behavior.NoScroll {
		return
	}
	p := fromWindow(v.native, loc)
	if !v.onThumbTrack(driver.Point{X: driver.Points(p.X), Y: driver.Points(p.Y)}) {
		return
	}
	if time.Since(whenScrolling.read) > time.Second {
		defaults := objc.ID(apple.Class("NSUserDefaults")).Send(sel("standardUserDefaults"))
		whenScrolling.on = apple.GoString(defaults.Send(sel("stringForKey:"), apple.NSString("AppleShowScrollBars"))) == "WhenScrolling"
		whenScrolling.read = time.Now()
	}
	if whenScrolling.on {
		return
	}
	if _, _, ok := v.thumbRect(); !ok {
		return
	}
	s := v.sc
	s.shown = mediaTime()
	if s.alpha == 1 {
		return
	}
	s.alpha, s.dark = 1, v.surface.env.Dark
	v.updateOverlay()
	v.tickOn()
}

// The overlay: the indicator and the refresh spinner.

// refreshSpokes is how many spokes the refresh spinner has.
const refreshSpokes = 8

// grays are the CGColors the overlay draws with, made once.
var grays = map[driver.Color]uintptr{}

// gray returns the CGColor of level (0 black, 1 white) at alpha.
func gray(level, alpha float64) uintptr {
	l, a := uint32(float64(level*255)+0.5), uint32(float64(alpha*255)+0.5)
	c := driver.Color(l<<24 | l<<16 | l<<8 | a)
	if ref, ok := grays[c]; ok {
		return ref
	}
	ref := apple.CGColor(c)
	grays[c] = ref
	return ref
}

// overlayLayer adds a layer to the view's overlay, a view above the
// container that lets the mouse through, made on first use.
func (v *view) overlayLayer() objc.ID {
	s := v.sc
	if s.overlay == 0 {
		s.overlay = objc.ID(classOverlay).Send(selAlloc).Send(sel("initWithFrame:"),
			apple.Rect(0, 0, float64(v.frame.Size.Width), float64(v.frame.Size.Height)))
		s.overlay.Send(selSetWantsLayer, true)
		v.native.Send(selAddSubview, s.overlay)
		s.overlay.Send(selRelease)
	}
	layer := objc.ID(apple.Class("CALayer")).Send(selNew)
	layer.Send(sel("setAnchorPoint:"), apple.CGPoint{})
	s.overlay.Send(selLayer).Send(sel("addSublayer:"), layer)
	layer.Send(selRelease)
	return layer
}

// updateOverlay shows the indicator and the refresh spinner at the
// offset.
func (v *view) updateOverlay() {
	s := v.sc
	look := indicatorLook{hidden: true}
	if s.alpha > 0 && v.indicates() {
		if frame, _, ok := v.thumbRect(); ok {
			look = indicatorLook{frame: frame, alpha: s.alpha, dark: s.dark}
		}
	}
	thumbChanged := look != s.drawn && (s.thumb != 0 || !look.hidden)
	spinnerActive := s.spinner != 0 || (!s.config.Horizontal && (s.refreshing || s.config.Refreshable) && s.config.Behavior.RefreshIndicator == 0 && v.pos() < -v.lead())
	if !thumbChanged && !spinnerActive {
		return
	}
	apply := func() {
		if thumbChanged {
			// Each frame of a scroll sends only what changed.
			old := s.drawn
			if s.thumb == 0 {
				s.thumb = v.overlayLayer()
				apple.MsgSetFloat64(s.thumb, selSetCornerRadius, float64(scrollbar.Thickness)/2)
				old = indicatorLook{alpha: -1, dark: !look.dark, hidden: true}
			}
			f := look.frame
			if !look.hidden && f.Size != old.frame.Size {
				apple.MsgRect(s.thumb, selSetBounds, apple.Rect(0, 0, float64(f.Size.Width), float64(f.Size.Height)))
			}
			if !look.hidden && f.Origin != old.frame.Origin {
				apple.MsgSetPoint(s.thumb, selSetPosition, apple.CGPoint{X: float64(f.Origin.X), Y: float64(f.Origin.Y)})
			}
			if !look.hidden && look.dark != old.dark {
				color := gray(0, 0.45)
				if look.dark {
					color = gray(1, 0.55)
				}
				apple.Msg(s.thumb, selSetBackgroundColor, color)
			}
			if !look.hidden && look.alpha != old.alpha {
				apple.MsgSetFloat32(s.thumb, selSetOpacity, look.alpha)
			}
			if look.hidden != old.hidden {
				apple.Msg(s.thumb, selSetHidden, boolArg(look.hidden))
			}
			if look.hidden {
				look.frame, look.alpha, look.dark = old.frame, old.alpha, old.dark
			}
			s.drawn = look
		}
		if spinnerActive {
			v.updateSpinner()
		}
	}
	if v.surface.inTransaction {
		apply()
	} else {
		apple.WithoutAnimation(apply)
	}
}

// updateSpinner shows the refresh spinner as an activity indicator's
// eight spokes: while pulling, as many as the pull is far, and turning in
// whole spokes while it refreshes. The app's own indicator replaces it.
func (v *view) updateSpinner() {
	s := v.sc
	pos, start := v.pos(), -v.lead()
	b := &s.config.Behavior
	if s.config.Horizontal || pos >= start || !s.refreshing && !s.config.Refreshable || b.RefreshIndicator > 0 {
		if s.spinner != 0 {
			s.spinner.Send(selSetHidden, true)
		}
		return
	}
	if s.spinner == 0 {
		s.spinner = v.overlayLayer()
		for i := range refreshSpokes {
			spoke := objc.ID(apple.Class("CALayer")).Send(selNew)
			spoke.Send(sel("setBounds:"), apple.Rect(0, 0, 2.5, 5.5))
			spoke.Send(sel("setCornerRadius:"), 1.25)
			// Each 7.25 points from the center, pointing outwards.
			angle := float64(i) * 2 * math.Pi / refreshSpokes
			spoke.Send(sel("setPosition:"), apple.CGPoint{X: math.Sin(angle) * 7.25, Y: -math.Cos(angle) * 7.25})
			apple.RotateLayer(spoke, angle)
			s.spinner.Send(sel("addSublayer:"), spoke)
			spoke.Send(selRelease)
			s.spokes[i] = spoke
		}
	}
	progress := 1.0
	if !s.refreshing {
		progress = min(float64(start-pos)/float64(b.RefreshThreshold()), 1)
	}
	s.spinner.Send(selSetHidden, false)
	s.spinner.Send(sel("setPosition:"), apple.CGPoint{X: float64(v.frame.Size.Width) / 2, Y: float64(-pos - b.RefreshInset()/2)})
	shown := min(int(math.Ceil(progress*refreshSpokes)), refreshSpokes)
	step := 2 * math.Pi / refreshSpokes
	lead := int(s.spin/step) % refreshSpokes
	level := 0.25
	if s.dark {
		level = 1
	}
	for i, spoke := range s.spokes {
		fade := 0.8
		if progress >= 1 {
			fade = 1 - float64((lead+refreshSpokes-i)%refreshSpokes)/refreshSpokes*0.85
		}
		spoke.Send(sel("setBackgroundColor:"), gray(level, fade))
		spoke.Send(selSetHidden, i >= shown)
	}
}

func abs(v driver.Points) driver.Points {
	if v < 0 {
		return -v
	}
	return v
}
