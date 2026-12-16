//go:build darwin && !ios

package macos

import (
	"math"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// Mouse drags pan the nearest view around the press that pans, once its
// PanActivation activates; the press is then the pan's. Trackpad pinches
// and rotations go to the nearest view under the pointer that follows
// them.

// panTrack is a drag that may become a view's pan.
type panTrack struct {
	view      *view
	pressed   *view // the view the press went to, if it is pressable
	start     apple.CGPoint
	active    bool
	at        driver.Point // the translation last seen
	page      driver.Point // current point in the surface
	screen    driver.Point // current point in desktop screen coordinates
	hasScreen bool
	velocity  driver.Point
	time      float64 // when it was last seen, in seconds
}

// gestureTrack is a pinch or rotation in progress.
type gestureTrack struct {
	view     *view
	value    float64
	velocity float64
	time     float64
}

var (
	selTimestamp = sel("timestamp")
	selCGEvent   = sel("CGEvent")
)

// screenPoint converts window point at of s.window into desktop screen points
// (primary screen's top left, y growing down, matching setWindowFrame and
// cursorPoint).
func (s *surface) screenPoint(at apple.CGPoint) (driver.Point, bool) {
	if s.window == 0 {
		return driver.Point{}, false
	}
	screens := objc.ID(apple.Class("NSScreen")).Send(sel("screens"))
	if objc.Send[uint](screens, sel("count")) == 0 {
		return driver.Point{}, false
	}
	primary := objc.Send[apple.CGRect](screens.Send(sel("objectAtIndex:"), uint(0)), sel("frame"))
	sp := objc.Send[apple.CGPoint](s.window, sel("convertPointToScreen:"), at)
	return driver.Point{
		X: driver.Points(sp.X - primary.Origin.X),
		Y: driver.Points(primary.Origin.Y + primary.Size.Height - sp.Y),
	}, true
}

// eventScreenPoint returns event's pointer location in desktop screen points.
// Reading CGEventGetLocation when event carries a CoreGraphics event avoids
// feedback from a window moved between event creation and dispatch.
func (s *surface) eventScreenPoint(event objc.ID, at apple.CGPoint) (driver.Point, bool) {
	if event != 0 {
		if cg := objc.Send[uintptr](event, selCGEvent); cg != 0 {
			if loc := loadPointerLock().location; loc != nil {
				p := loc(cg)
				return driver.Point{X: driver.Points(p.X), Y: driver.Points(p.Y)}, true
			}
		}
	}
	return s.screenPoint(at)
}

// gestureView returns the nearest view from native up that follows
// gestures of kind.
func gestureView(native objc.ID, kind driver.EventKind) *view {
	for n := native; n != 0; n = n.Send(selSuperview) {
		if v := views[n]; v != nil && v.native == n && v.events.Has(kind) {
			return v
		}
	}
	return nil
}

// startPan follows a mouse down on native for the pan of the view
// around it, if one pans or drags files out.
func (s *surface) startPan(native, event objc.ID) {
	s.pan = nil
	v := panView(native)
	if v == nil {
		return
	}
	t := &panTrack{view: v, start: eventLocation(event),
		time: objc.Send[float64](event, selTimestamp)}
	if p := views[native]; p != nil && p.pressable() {
		t.pressed = p
	}
	s.pan = t
}

func mouseDragged(self objc.ID, cmd objc.SEL, event objc.ID) {
	v := views[self]
	if v != nil {
		v.surface.dragMoved(event)
		v.surface.touch(event, func(s *surface, p driver.Point) (driver.Event, bool) { return s.mouse.Move(p) })
	}
	if v == nil || v.surface.pan == nil {
		apple.Super(self, cmd, event)
		return
	}
	t := v.surface.pan
	at := eventLocation(event)
	// Window points go up.
	d := driver.Point{X: driver.Points(at.X - t.start.X), Y: driver.Points(t.start.Y - at.Y)}
	now := objc.Send[float64](event, selTimestamp)
	if dt := now - t.time; dt > 0 {
		inst := driver.Point{X: (d.X - t.at.X) / driver.Points(dt), Y: (d.Y - t.at.Y) / driver.Points(dt)}
		// Smoothed, so one uneven sample does not throw a flick.
		t.velocity = driver.Point{X: inst.X*0.7 + t.velocity.X*0.3, Y: inst.Y*0.7 + t.velocity.Y*0.3}
	}
	t.at, t.page, t.time = d, driver.Point{X: driver.Points(at.X), Y: driver.Points(at.Y)}, now
	phase := driver.GestureChanged
	if !t.active {
		switch t.view.activation.Decide(d) {
		case 1:
			t.active, phase = true, driver.GestureBegan
			if p := t.pressed; p != nil && p.pressing.Swap(false) {
				if p.viewStyle().Interaction != nil && !p.disabled {
					p.restyleWith(true)
				}
				p.longFired.Store(true)
				p.pressed(driver.EventPressUp)
			}
			// A view offering files drags them out of the window instead: AppKit's session takes the mouse until it ends.
			if t.view.dragsFiles() {
				v.surface.pan = nil
				t.view.dragFilesOut(event)
				return
			}
		case -1:
			v.surface.pan = nil
			return
		default:
			return
		}
	}
	local := t.view.windowPoint(at)
	page := t.view.page(at)
	screen := page
	if p, ok := v.surface.eventScreenPoint(event, at); ok {
		screen = p
	}
	t.screen, t.hasScreen = screen, true
	t.view.report(driver.Event{Kind: driver.EventPan, Phase: phase, Point: d, Position: driver.Point{X: driver.Points(local.X), Y: driver.Points(local.Y)}, PagePosition: page, ScreenPosition: screen, Velocity: t.velocity, PointerKind: driver.PointerMouse})
}

// endPan ends the pan a mouse up lifts, reporting whether one was active.
func (s *surface) endPan(event objc.ID) bool {
	t := s.pan
	s.pan = nil
	if t == nil || !t.active {
		return false
	}
	velocity := t.velocity
	// A drag that stopped before the release is no flick.
	if objc.Send[float64](event, selTimestamp)-t.time > 0.05 {
		velocity = driver.Point{}
	}
	at := apple.CGPoint{X: float64(t.start.X) + float64(t.at.X), Y: float64(t.start.Y) - float64(t.at.Y)}
	local := t.view.windowPoint(at)
	page := t.view.page(at)
	screen := page
	if event != 0 {
		if p, ok := s.eventScreenPoint(event, eventLocation(event)); ok {
			screen = p
		} else if t.hasScreen {
			screen = t.screen
		}
	} else if t.hasScreen {
		screen = t.screen
	} else if p, ok := s.screenPoint(at); ok {
		screen = p
	}
	t.view.report(driver.Event{Kind: driver.EventPan, Phase: driver.GestureEnded, Point: t.at, Position: driver.Point{X: driver.Points(local.X), Y: driver.Points(local.Y)}, PagePosition: page, ScreenPosition: screen, Velocity: velocity, PointerKind: driver.PointerMouse})
	return true
}

// cancelPan cancels an in-progress pan when the window stops being key,
// reporting GestureCancelled if the pan had already activated so views do not
// receive stale translation deltas when focus returns.
func (s *surface) cancelPan() {
	t := s.pan
	s.pan = nil
	if t == nil || !t.active {
		return
	}
	at := apple.CGPoint{X: float64(t.start.X) + float64(t.at.X), Y: float64(t.start.Y) - float64(t.at.Y)}
	local := t.view.windowPoint(at)
	page := t.view.page(at)
	screen := page
	if t.hasScreen {
		screen = t.screen
	} else if p, ok := s.screenPoint(at); ok {
		screen = p
	}
	t.view.report(driver.Event{
		Kind:           driver.EventPan,
		Phase:          driver.GestureCancelled,
		Point:          t.at,
		Position:       driver.Point{X: driver.Points(local.X), Y: driver.Points(local.Y)},
		PagePosition:   page,
		ScreenPosition: screen,
		PointerKind:    driver.PointerMouse,
	})
}

// NSEventPhase's bits.
const phaseBegan, phaseChanged, phaseEnded, phaseCancelled = 1, 4, 8, 16

// trackpadSample is the AppKit input a pinch or rotation needs.
type trackpadSample struct {
	phase uint
	time  float64
	at    apple.CGPoint
}

func readTrackpad(event objc.ID) trackpadSample {
	return trackpadSample{
		phase: objc.Send[uint](event, sel("phase")),
		time:  objc.Send[float64](event, selTimestamp),
		at:    eventLocation(event),
	}
}

// magnify follows a trackpad pinch: its scale is 1 plus the
// magnification so far.
func magnify(self objc.ID, cmd objc.SEL, event objc.ID) {
	m := objc.Send[float64](event, sel("magnification"))
	if !magnifyAt(self, readTrackpad(event), m) {
		apple.Super(self, cmd, event)
	}
}

func magnifyAt(native objc.ID, sample trackpadSample, delta float64) bool {
	if v := views[native]; v != nil {
		defer v.surface.measuring(true)()
	}
	if v := pinchZoomView(native); v != nil {
		v.pinchBy(sample, delta)
		return true
	}
	return trackpad(native, sample, driver.EventPinch, 1, delta)
}

// rotate follows a trackpad rotation; AppKit counts degrees
// counterclockwise, views turn clockwise.
func rotate(self objc.ID, cmd objc.SEL, event objc.ID) {
	if v := views[self]; v != nil {
		defer v.surface.measuring(true)()
	}
	r := float64(objc.Send[float32](event, sel("rotation")))
	if !trackpad(self, readTrackpad(event), driver.EventRotation, 0, -r*math.Pi/180) {
		apple.Super(self, cmd, event)
	}
}

// trackpad moves the gesture of kind by delta from its first value
// initial, reporting whether a view follows it.
func trackpad(self objc.ID, sample trackpadSample, kind driver.EventKind, initial, delta float64) bool {
	v := views[self]
	if v == nil {
		return false
	}
	s := v.surface
	slot := &s.pinch
	if kind == driver.EventRotation {
		slot = &s.rotation
	}
	phase, now := sample.phase, sample.time
	t := *slot
	report := driver.GestureChanged
	if phase&phaseBegan != 0 || t == nil {
		if t != nil {
			t.view.report(driver.Event{Kind: kind, Phase: driver.GestureCancelled, Value: float32(t.value)})
		}
		target := gestureView(self, kind)
		if target == nil {
			*slot = nil
			return false
		}
		if phase&(phaseBegan|phaseChanged) == 0 {
			return true
		}
		t = &gestureTrack{view: target, value: initial, time: now}
		*slot = t
		report = driver.GestureBegan
	}
	if dt := now - t.time; dt > 0 && delta != 0 {
		t.velocity = delta / dt
	}
	t.value += delta
	t.time = now
	switch {
	case phase&phaseEnded != 0:
		report, *slot = driver.GestureEnded, nil
	case phase&phaseCancelled != 0:
		report, *slot = driver.GestureCancelled, nil
	}
	ev := driver.Event{Kind: kind, Phase: report, Value: float32(t.value), Velocity: driver.Point{X: driver.Points(t.velocity)}}
	if kind == driver.EventPinch {
		// A pinch zooms around the pointer over the trackpad.
		p := t.view.windowPoint(sample.at)
		ev.Point = driver.Point{X: driver.Points(p.X), Y: driver.Points(p.Y)}
	}
	t.view.report(ev)
	return true
}
