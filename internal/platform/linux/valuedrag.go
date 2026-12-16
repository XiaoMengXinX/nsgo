//go:build linux && !android

package linux

import (
	"bytes"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
)

// GdkDragCancelReason values from gdk/gdkdrag.h.
const (
	gdkDragCancelNoTarget      = 0 // GDK_DRAG_CANCEL_NO_TARGET
	gdkDragCancelUserCancelled = 1 // GDK_DRAG_CANCEL_USER_CANCELLED
	gdkDragCancelError         = 2 // GDK_DRAG_CANCEL_ERROR
)

// linuxDragSession owns an active explicit GdkDrag session started by
// ItemStartDrag. It lives in process-level maps (main thread only) rather than
// on a source view or window so completion always fires exactly once even when
// a drop deletes the source view or closes its window.
type linuxDragSession struct {
	sessionID      uint64
	engine         *engine.Engine
	typ            string
	data           []byte
	actions        driver.DragActions
	drag           uintptr // transfer-full GdkDrag ref
	wayland        bool
	dropPerformed  bool
	dropDone       bool
	cancelledByApp bool
	ended          bool
}

var (
	// activeDragByGdk maps an in-process GdkDrag handle to its session so drop
	// targets in the same process resolve SessionID, Type, Data and Actions
	// synchronously during enter, move and drop via gdk_drop_get_drag.
	activeDragByGdk = map[uintptr]*linuxDragSession{}
	// activeDragByID maps SessionID to its active session for ItemCancelDrag
	// and signal dispatch independent of window lifetime.
	activeDragByID = map[uint64]*linuxDragSession{}
)

// hasActiveValueDrag reports whether an explicit desktop value drag session is
// currently running in this process. While true, focus/active-window changes
// (such as Wayland's DnD grab) must not synthesize MouseUp or cancel pans.
func hasActiveValueDrag() bool {
	return len(activeDragByGdk) > 0
}

func gdkDragActions(a driver.DragActions) uint32 {
	var out uint32
	if a&driver.DragActionCopy != 0 {
		out |= gdkActionCopy
	}
	if a&driver.DragActionMove != 0 {
		out |= gdkActionMove
	}
	if a&driver.DragActionLink != 0 {
		out |= gdkActionLink
	}
	return out
}

func driverDragActionsFromGDK(mask uint32) driver.DragActions {
	var out driver.DragActions
	if mask&gdkActionCopy != 0 {
		out |= driver.DragActionCopy
	}
	if mask&gdkActionMove != 0 {
		out |= driver.DragActionMove
	}
	if mask&gdkActionLink != 0 {
		out |= driver.DragActionLink
	}
	return out
}

func gdkActionToDriverOp(action uint32) int {
	switch {
	case action&gdkActionMove != 0:
		return driver.DragOperationMove
	case action&gdkActionCopy != 0:
		return driver.DragOperationCopy
	case action&gdkActionLink != 0:
		return driver.DragOperationLink
	default:
		return driver.DragOperationNone
	}
}

func dragCancelReasonFromGDK(reason int32) driver.DragEndReason {
	switch reason {
	case gdkDragCancelNoTarget:
		return driver.DragEndNoTarget
	case gdkDragCancelUserCancelled:
		return driver.DragEndCancelled
	default:
		return driver.DragEndFailed
	}
}

// resolveDragCancelReason maps GTK4's GdkDrag::cancel reason to a driver
// DragEndReason. On Wayland, wl_data_source.cancelled carries no reason and
// GTK4's gdkdrag-wayland.c unconditionally passes GDK_DRAG_CANCEL_ERROR; when
// no drop was performed, selectedAction == 0 indicates a drop with no accepting
// target (e.g. tab tear-off onto the desktop) while a non-zero selectedAction
// indicates compositor/user cancellation (such as Escape) while hovering a
// valid target.
func resolveDragCancelReason(reason int32, wayland, dropPerformed, cancelledByApp bool, selectedAction uint32) driver.DragEndReason {
	if cancelledByApp {
		return driver.DragEndCancelled
	}
	if wayland && reason == gdkDragCancelError && !dropPerformed {
		if selectedAction == 0 {
			return driver.DragEndNoTarget
		}
		return driver.DragEndCancelled
	}
	return dragCancelReasonFromGDK(reason)
}

func (w *window) dragPointerDevice(gdkSurf uintptr) uintptr {
	if w.lastPointerDevice != 0 {
		return w.lastPointerDevice
	}
	if gdkSurf == 0 || gdkSurfaceGetDisplay == nil || gdkDisplayGetDefaultSeat == nil || gdkSeatGetPointer == nil {
		return 0
	}
	display := gdkSurfaceGetDisplay(gdkSurf)
	if display == 0 {
		return 0
	}
	seat := gdkDisplayGetDefaultSeat(display)
	if seat == 0 {
		return 0
	}
	return gdkSeatGetPointer(seat)
}

func (w *window) startDragSession(cfg *driver.DragSessionConfig) {
	if cfg == nil || cfg.SessionID == 0 {
		return
	}
	fail := func() {
		if w.engine != nil {
			w.engine.Dispatch(driver.Event{
				Kind: driver.EventDragSessionEnd,
				Data: &driver.DragSessionEnd{
					SessionID: cfg.SessionID,
					Operation: driver.DragOperationNone,
					Reason:    driver.DragEndFailed,
				},
			})
		}
	}
	if cfg.Type == "" || w.surface == 0 || w.closing.Load() || gdkDragBegin == nil {
		fail()
		return
	}
	native := gtkWidgetGetNative(w.surface)
	if native == 0 {
		fail()
		return
	}
	gdkSurf := gtkNativeGetSurface(native)
	if gdkSurf == 0 {
		fail()
		return
	}
	device := w.dragPointerDevice(gdkSurf)
	if device == 0 {
		fail()
		return
	}
	mime := driver.EncodeDragValueMIME(cfg.Type)
	if mime == "" {
		fail()
		return
	}
	data := bytes.Clone(cfg.Data)
	var ptr unsafe.Pointer
	if len(data) > 0 {
		ptr = unsafe.Pointer(&data[0])
	}
	gb := gBytesNew(ptr, uintptr(len(data)))
	runtime.KeepAlive(data)
	content := gdkContentProviderNewForBytes(cstr(mime), gb)
	gBytesUnref(gb)
	if content == 0 {
		fail()
		return
	}
	actions := driver.EffectiveDragActions(cfg.Actions)
	gdkActions := gdkDragActions(actions)
	drag := gdkDragBegin(gdkSurf, device, content, gdkActions, 0, 0)
	gObjectUnref(content)
	if drag == 0 {
		fail()
		return
	}

	// Silently clear in-progress press/pan/mouse-held state on the source
	// window without synthesizing EventMouseUp(Clicks == 0), EventPressUp,
	// or EventPan(GestureCancelled).
	w.cancelLongPress()
	w.pressedDown = false
	w.pressConsumed = true
	w.pressFrom = nil
	w.panning = nil
	w.windowMove = nil
	w.dragOut.from = nil
	clear(w.mouseHeld)

	w.applyDragIcon(drag, cfg.Image, cfg.Hotspot)

	sess := &linuxDragSession{
		sessionID: cfg.SessionID,
		engine:    w.engine,
		typ:       cfg.Type,
		data:      data,
		actions:   actions,
		drag:      drag,
		wayland:   displayServer() == "wayland",
	}
	activeDragByGdk[drag] = sess
	activeDragByID[cfg.SessionID] = sess

	gSignalConnect(drag, "drop-performed", cbDragSessionDropPerformed, uintptr(cfg.SessionID))
	gSignalConnect(drag, "dnd-finished", cbDragSessionFinished, uintptr(cfg.SessionID))
	gSignalConnect(drag, "cancel", cbDragSessionCancel, uintptr(cfg.SessionID))
}

func (w *window) applyDragIcon(drag uintptr, src driver.ImageSource, hotspot driver.Point) {
	if drag == 0 || src.Empty() || gtkDragIconSetFromPaintable == nil {
		return
	}
	scale := w.displayScale()
	img := decodeLinuxCursorSource(src, scale)
	if img == nil || len(img.Frames) == 0 || img.Width <= 0 || img.Height <= 0 {
		return
	}
	pix := img.Frames[0].Pix
	if len(pix) < img.Width*img.Height*4 {
		return
	}
	gb := gBytesNew(unsafe.Pointer(&pix[0]), uintptr(img.Width*img.Height*4))
	runtime.KeepAlive(pix)
	if gb == 0 {
		return
	}
	const bgraPremultiplied = 0
	tex := gdkMemoryTextureNew(int32(img.Width), int32(img.Height), bgraPremultiplied, gb, uintptr(img.Width*4))
	gBytesUnref(gb)
	if tex == 0 {
		return
	}
	defer gObjectUnref(tex)

	density := src.Density()
	if density <= 0 {
		density = 1
	}
	hx, hy := driver.ClampHotspotPixels(hotspot, img.Width, img.Height, density)
	gtkDragIconSetFromPaintable(drag, tex, int32(hx), int32(hy))
}

func (w *window) cancelDragSession(sessionID uint64) {
	sess := activeDragByID[sessionID]
	if sess == nil || sess.ended {
		return
	}
	sess.cancelledByApp = true
	clearValueDropForSession(sessionID)
	drag := sess.drag
	if drag != 0 && !sess.dropDone && gdkDragDropDone != nil {
		sess.dropDone = true
		gdkDragDropDone(drag, 0)
	}
	sess.finish(driver.DragOperationNone, driver.DragEndCancelled)
}

func (s *linuxDragSession) finish(op int, reason driver.DragEndReason) {
	if s == nil || s.ended {
		return
	}
	s.ended = true
	drag := s.drag
	s.drag = 0
	if drag != 0 {
		delete(activeDragByGdk, drag)
	}
	delete(activeDragByID, s.sessionID)
	if drag != 0 {
		if !s.dropDone && gdkDragDropDone != nil {
			s.dropDone = true
			gdkDragDropDone(drag, boolInt(reason == driver.DragEndCompleted))
		}
		gObjectUnref(drag)
	}
	if s.engine != nil {
		s.engine.Dispatch(driver.Event{
			Kind: driver.EventDragSessionEnd,
			Data: &driver.DragSessionEnd{
				SessionID: s.sessionID,
				Operation: op,
				Reason:    reason,
			},
		})
	}
}

func dragSessionDropPerformedCallback(drag, data uintptr) {
	sess := activeDragByID[uint64(data)]
	if sess == nil || sess.ended {
		return
	}
	sess.dropPerformed = true
	if !sess.dropDone && gdkDragDropDone != nil {
		sess.dropDone = true
		gdkDragDropDone(drag, 1)
	}
}

func dragSessionFinishedCallback(drag, data uintptr) {
	sess := activeDragByID[uint64(data)]
	if sess == nil || sess.ended {
		return
	}
	op := driver.DragOperationNone
	if drag != 0 && gdkDragGetSelectedAction != nil {
		op = gdkActionToDriverOp(gdkDragGetSelectedAction(drag))
	}
	if op == driver.DragOperationNone {
		op = driver.DragActionOperation(driver.NegotiateDragAction(sess.actions, 0))
	}
	sess.finish(op, driver.DragEndCompleted)
}

func dragSessionCancelCallback(drag uintptr, reason int32, data uintptr) {
	sess := activeDragByID[uint64(data)]
	if sess == nil || sess.ended {
		return
	}
	var selectedAction uint32
	if drag != 0 && gdkDragGetSelectedAction != nil {
		selectedAction = gdkDragGetSelectedAction(drag)
	}
	r := resolveDragCancelReason(reason, sess.wayland, sess.dropPerformed, sess.cancelledByApp, selectedAction)
	if !sess.dropDone && gdkDragDropDone != nil {
		sess.dropDone = true
		gdkDragDropDone(drag, 0)
	}
	sess.finish(driver.DragOperationNone, r)
}

var (
	gdkDragBegin                func(surface, device, content uintptr, actions uint32, dx, dy float64) uintptr
	gdkDragDropDone             func(drag uintptr, success int32)
	gdkSurfaceGetDisplay        func(surface uintptr) uintptr
	gdkDisplayGetDefaultSeat    func(display uintptr) uintptr
	gdkSeatGetPointer           func(seat uintptr) uintptr
	gtkDragIconSetFromPaintable func(drag, paintable uintptr, hotX, hotY int32)

	cbDragSessionDropPerformed uintptr
	cbDragSessionFinished      uintptr
	cbDragSessionCancel        uintptr
)

func bindValueDrag() {
	gtk := func(fn any, name string) { purego.RegisterLibFunc(fn, gtkLib, name) }
	gtk(&gdkDragBegin, "gdk_drag_begin")
	gtk(&gdkDragDropDone, "gdk_drag_drop_done")
	gtk(&gdkSurfaceGetDisplay, "gdk_surface_get_display")
	gtk(&gdkDisplayGetDefaultSeat, "gdk_display_get_default_seat")
	gtk(&gdkSeatGetPointer, "gdk_seat_get_pointer")
	gtk(&gtkDragIconSetFromPaintable, "gtk_drag_icon_set_from_paintable")
	cbDragSessionDropPerformed = newCallback(dragSessionDropPerformedCallback)
	cbDragSessionFinished = newCallback(dragSessionFinishedCallback)
	cbDragSessionCancel = newCallback(dragSessionCancelCallback)
}
