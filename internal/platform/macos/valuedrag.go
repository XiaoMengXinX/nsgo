//go:build darwin && !ios

package macos

import (
	"bytes"
	"sync"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// macosDragSession owns an active explicit NSDraggingSession started by
// ItemStartDrag. Its NSDraggingSource is a standalone NsgoDragSessionSource
// object rather than a view's NSView so completion still fires exactly once
// even if the source view or window is deleted during drop.
type macosDragSession struct {
	sessionID      uint64
	engine         *engine.Engine
	typ            string
	data           []byte
	actions        driver.DragActions
	sourceObj      objc.ID // retained NsgoDragSessionSource
	cancelledByApp bool
	ended          bool
}

var (
	dragSourceClassOnce sync.Once
	dragSourceClass     objc.Class

	// Main-thread-only registries of active explicit value drag sessions.
	activeMacDragBySource = map[objc.ID]*macosDragSession{}
	activeMacDragByID     = map[uint64]*macosDragSession{}
)

// hasActiveMacValueDrag reports whether an explicit desktop value drag session
// is currently running in this process.
func hasActiveMacValueDrag() bool {
	return len(activeMacDragBySource) > 0
}

func nsDragSourceClass() objc.Class {
	dragSourceClassOnce.Do(func() {
		cls, err := objc.RegisterClass("NsgoDragSessionSource", apple.Class("NSObject"), nil, nil, []objc.MethodDef{
			{Cmd: sel("draggingSession:sourceOperationMaskForDraggingContext:"), Fn: macDragSessionMask},
			{Cmd: sel("draggingSession:endedAtPoint:operation:"), Fn: macDragSessionEnded},
		})
		if err != nil {
			panic(err)
		}
		dragSourceClass = cls
	})
	return dragSourceClass
}

func nsDragActionsMask(a driver.DragActions) uint {
	var mask uint
	if a&driver.DragActionCopy != 0 {
		mask |= nsDragOperationCopy
	}
	if a&driver.DragActionMove != 0 {
		mask |= nsDragOperationMove
	}
	if a&driver.DragActionLink != 0 {
		mask |= nsDragOperationLink
	}
	return mask
}

func driverDragActionsFromNS(mask uint) driver.DragActions {
	var out driver.DragActions
	if mask&nsDragOperationCopy != 0 {
		out |= driver.DragActionCopy
	}
	if mask&nsDragOperationMove != 0 {
		out |= driver.DragActionMove
	}
	if mask&nsDragOperationLink != 0 {
		out |= driver.DragActionLink
	}
	return out
}

func (s *surface) setLastDragEvent(ev objc.ID) {
	if s.lastDragEvent == ev {
		return
	}
	if s.lastDragEvent != 0 {
		s.lastDragEvent.Send(selRelease)
		s.lastDragEvent = 0
	}
	if ev != 0 {
		s.lastDragEvent = ev.Send(sel("retain"))
	}
}

// buildDragNSImage returns a retained NSImage and logical size + clamped
// hotspot for a dragging item. Returns a 1x1 transparent image when src is
// empty or fails to decode (AppKit requires a non-nil image).
func buildDragNSImage(src driver.ImageSource, hotspot driver.Point) (objc.ID, driver.Size, driver.Point) {
	fallback := func() (objc.ID, driver.Size, driver.Point) {
		img := objc.ID(apple.Class("NSImage")).Send(selAlloc).Send(sel("initWithSize:"), apple.CGSize{Width: 1, Height: 1})
		return img, driver.Size{Width: 1, Height: 1}, driver.Point{}
	}
	if src.Empty() {
		return fallback()
	}
	decoded := decodeCursorSource(src, 1)
	if decoded == nil || len(decoded.Pix) == 0 || decoded.Width <= 0 || decoded.Height <= 0 {
		return fallback()
	}
	var logical driver.Size
	switch {
	case src.Size.Width > 0 && src.Size.Height > 0:
		logical = src.Size
	case decoded.IsSVG && decoded.Size.Width > 0 && decoded.Size.Height > 0:
		logical = decoded.Size
	default:
		d := src.Density()
		if d <= 0 {
			d = 1
		}
		logical = driver.Size{
			Width:  max(driver.Points(1), driver.Points(decoded.Width)/driver.Points(d)),
			Height: max(driver.Points(1), driver.Points(decoded.Height)/driver.Points(d)),
		}
	}
	if logical.Width <= 0 || logical.Height <= 0 {
		return fallback()
	}
	nsSize := apple.CGSize{Width: float64(logical.Width), Height: float64(logical.Height)}
	nsImg := objc.ID(apple.Class("NSImage")).Send(selAlloc).Send(sel("initWithSize:"), nsSize)
	if nsImg == 0 {
		return fallback()
	}
	cg := apple.RGBAImage(decoded.Pix, decoded.Width, decoded.Height)
	if cg == 0 {
		nsImg.Send(selRelease)
		return fallback()
	}
	defer apple.Release(cg)
	rep := objc.ID(apple.Class("NSBitmapImageRep")).Send(selAlloc).Send(sel("initWithCGImage:"), objc.ID(cg))
	if rep == 0 {
		nsImg.Send(selRelease)
		return fallback()
	}
	defer rep.Send(selRelease)
	rep.Send(sel("setSize:"), nsSize)
	nsImg.Send(sel("addRepresentation:"), rep)
	hot := driver.ClampHotspot(hotspot, logical)
	return nsImg, logical, hot
}

func (s *surface) startDragSession(cfg *driver.DragSessionConfig) {
	if cfg == nil || cfg.SessionID == 0 {
		return
	}
	fail := func() {
		if s.engine != nil {
			s.engine.Dispatch(driver.Event{
				Kind: driver.EventDragSessionEnd,
				Data: &driver.DragSessionEnd{
					SessionID: cfg.SessionID,
					Operation: driver.DragOperationNone,
					Reason:    driver.DragEndFailed,
				},
			})
		}
	}
	if cfg.Type == "" || s.native == 0 {
		fail()
		return
	}
	ev := s.lastDragEvent
	if ev == 0 {
		nsApp := objc.ID(apple.Class("NSApplication")).Send(sel("sharedApplication"))
		ev = nsApp.Send(sel("currentEvent"))
	}
	if ev == 0 {
		fail()
		return
	}
	data := bytes.Clone(cfg.Data)
	raw := driver.EncodeDragValuePayload(driver.DragValue{Type: cfg.Type, Data: data})
	if len(raw) == 0 {
		fail()
		return
	}
	at := fromWindow(s.native, eventLocation(ev))

	pbItem := objc.ID(apple.Class("NSPasteboardItem")).Send(selAlloc).Send(selInit)
	pbItem.Send(sel("setData:forType:"), apple.NSData(raw), apple.NSString(driver.DragValuePasteboardType))
	item := objc.ID(apple.Class("NSDraggingItem")).Send(selAlloc).Send(sel("initWithPasteboardWriter:"), pbItem)
	pbItem.Send(selRelease)

	nsImg, imgSize, hot := buildDragNSImage(cfg.Image, cfg.Hotspot)
	item.Send(sel("setDraggingFrame:contents:"),
		apple.Rect(at.X-float64(hot.X), at.Y-float64(hot.Y), float64(imgSize.Width), float64(imgSize.Height)),
		nsImg)
	nsImg.Send(selRelease)

	items := objc.ID(apple.Class("NSArray")).Send(sel("arrayWithObject:"), item)
	item.Send(selRelease)

	srcObj := objc.ID(nsDragSourceClass()).Send(selAlloc).Send(selInit)
	actions := driver.EffectiveDragActions(cfg.Actions)
	sess := &macosDragSession{
		sessionID: cfg.SessionID,
		engine:    s.engine,
		typ:       cfg.Type,
		data:      data,
		actions:   actions,
		sourceObj: srcObj,
	}
	activeMacDragBySource[srcObj] = sess
	activeMacDragByID[cfg.SessionID] = sess

	// Silently clear in-progress press/pan/mouse-held state without
	// synthesizing EventMouseUp(Clicks == 0).
	s.pan = nil
	clear(s.mouseHeld)

	session := s.native.Send(sel("beginDraggingSessionWithItems:event:source:"), items, ev, srcObj)
	if session == 0 {
		delete(activeMacDragBySource, srcObj)
		delete(activeMacDragByID, cfg.SessionID)
		srcObj.Send(selRelease)
		fail()
		return
	}
	session.Send(sel("setAnimatesToStartingPositionsOnCancelOrFail:"), false)
}

func (s *surface) cancelDragSession(sessionID uint64) {
	sess := activeMacDragByID[sessionID]
	if sess == nil || sess.ended {
		return
	}
	sess.cancelledByApp = true
	// Leave any hovered target tracking this session across all surfaces.
	for _, v := range views {
		if v != nil && v.surface != nil && v.surface.valueDragTarget != nil && v.surface.valueDragSessionID == sessionID {
			v.surface.setValueDragTarget(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
		}
	}
	sess.finish(driver.DragOperationNone, driver.DragEndCancelled)
}

func (sess *macosDragSession) finish(op int, reason driver.DragEndReason) {
	if sess == nil || sess.ended {
		return
	}
	sess.ended = true
	delete(activeMacDragByID, sess.sessionID)
	if sess.engine != nil {
		sess.engine.Dispatch(driver.Event{
			Kind: driver.EventDragSessionEnd,
			Data: &driver.DragSessionEnd{
				SessionID: sess.sessionID,
				Operation: op,
				Reason:    reason,
			},
		})
	}
}

func macDragSessionMask(self objc.ID, _ objc.SEL, _ objc.ID, _ int) uint {
	sess := activeMacDragBySource[self]
	if sess == nil || sess.cancelledByApp {
		return 0
	}
	return nsDragActionsMask(sess.actions)
}

func macDragEndReason(cancelledByApp bool, op int, currentEvent objc.ID) driver.DragEndReason {
	if op != driver.DragOperationNone {
		return driver.DragEndCompleted
	}
	if cancelledByApp {
		return driver.DragEndCancelled
	}
	const (
		nsEventKeyDown = 10
		macEscapeKey   = 53
	)
	if currentEvent != 0 && objc.Send[uint](currentEvent, sel("type")) == nsEventKeyDown &&
		objc.Send[uint16](currentEvent, sel("keyCode")) == macEscapeKey {
		return driver.DragEndCancelled
	}
	return driver.DragEndNoTarget
}

func macDragSessionEnded(self objc.ID, _ objc.SEL, _ objc.ID, _ apple.CGPoint, op uint) {
	sess := activeMacDragBySource[self]
	delete(activeMacDragBySource, self)
	if self != 0 {
		self.Send(selRelease)
	}
	if sess == nil || sess.ended {
		return
	}
	driverOp := dragOperation(op)
	var curEv objc.ID
	if driverOp == driver.DragOperationNone && !sess.cancelledByApp {
		nsApp := objc.ID(apple.Class("NSApplication")).Send(sel("sharedApplication"))
		curEv = nsApp.Send(sel("currentEvent"))
	}
	reason := macDragEndReason(sess.cancelledByApp, driverOp, curEv)
	sess.finish(driverOp, reason)
}
