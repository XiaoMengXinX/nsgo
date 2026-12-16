//go:build linux && !android

package linux

import (
	"bytes"
	"runtime"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// valueDrop handles incoming desktop value drags on a window via
// GtkDropTargetAsync installed on w.surface while at least one view accepts
// value drops.
//
// Because outgoing value drags start directly via gdk_drag_begin (never
// GtkDragSource, so gtk_widget_reset_controllers never resets the surface's
// controllers), GtkDropTargetAsync receives both same-surface and cross-window
// drags on X11 and Wayland while cooperating with GTK4's internal drop-status
// bookkeeping and leaving file drops on fileDrop's GtkDropTarget untouched.
type valueDrop struct {
	target    uintptr            // GtkDropTargetAsync, 0 while no view takes value drops
	views     int                // views whose props.AcceptsValueDrop is true
	over      *view              // the destination the drag is currently over
	sessionID uint64             // active in-process SessionID while over != nil (0 for cross-process)
	valueType string             // payload Type while over != nil
	actions   driver.DragActions // offered actions while over != nil
	operation int                // negotiated DragOperation while over != nil
	lastLocal driver.Point       // last view-local point reported to over
	lastPage  driver.Point       // last root/modal page point reported to over
}

// maxValueDropBytes caps cross-process async stream reads so a hostile or
// malformed sender cannot exhaust memory.
const maxValueDropBytes = 64 << 20
const valueDropReadChunk = 64 << 10

// setValueDropProps updates the window's value-drop target count and clears
// any active hover if v stopped accepting value drops or became disabled.
func (w *window) setValueDropProps(v *view, hadAccept bool) {
	hasAccept := v.props.AcceptsValueDrop
	switch {
	case !hadAccept && hasAccept:
		w.valueDrop.views++
	case hadAccept && !hasAccept:
		w.valueDrop.views--
	}
	if w.valueDrop.over == v {
		if _, ok := driver.MatchesValueDrop(&v.props, w.valueDrop.valueType, w.valueDrop.actions); !ok || v.props.Disabled {
			w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
		}
	}
}

// forgetValueDestination removes a deleted view from value-drop tracking.
func (w *window) forgetValueDestination(v *view) {
	if w.dragOut.from == v {
		w.dragOut.from = nil
	}
	if w.valueDrop.over == v {
		w.valueDrop.over = nil
		w.valueDrop.sessionID = 0
		w.valueDrop.valueType = ""
		w.valueDrop.actions = 0
		w.valueDrop.operation = driver.DragOperationNone
	}
	if v.props.AcceptsValueDrop {
		w.valueDrop.views--
		v.props.AcceptsValueDrop = false
	}
}

// clearValueDropForSession leaves any hovered target across all open windows
// tracking sessionID (for example when DragSession.Cancel runs).
func clearValueDropForSession(sessionID uint64) {
	if sessionID == 0 {
		return
	}
	windowHandles.Range(func(_, value any) bool {
		if w, ok := value.(*window); ok && w != nil && !w.closing.Load() {
			if w.valueDrop.over != nil && w.valueDrop.sessionID == sessionID {
				w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
			}
		}
		return true
	})
}

// updateValueDropTarget installs GtkDropTargetAsync while at least one view
// accepts value drops and removes it when none does.
func (w *window) updateValueDropTarget() {
	if w.surface == 0 {
		return
	}
	switch d := &w.valueDrop; {
	case d.views > 0 && d.target == 0:
		t := gtkDropTargetAsyncNew(0, gdkActionCopy|gdkActionMove|gdkActionLink)
		gtkEventControllerSetPropagationPhase(t, propagationPhaseCapture)
		gSignalConnect(t, "accept", cbValueDropAccept, w.handle)
		gSignalConnect(t, "drag-enter", cbValueDropEnter, w.handle)
		gSignalConnect(t, "drag-motion", cbValueDropMotion, w.handle)
		gSignalConnect(t, "drag-leave", cbValueDropLeave, w.handle)
		gSignalConnect(t, "drop", cbValueDrop, w.handle)
		gtkWidgetAddController(w.surface, t)
		d.target = t
	case d.views <= 0 && d.target != 0:
		w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
		gtkWidgetRemoveController(w.surface, d.target)
		d.target = 0
	}
}

func (w *window) clearValueDropController() {
	d := &w.valueDrop
	if d.target != 0 && w.surface != 0 {
		gtkWidgetRemoveController(w.surface, d.target)
	}
	d.target = 0
	d.over = nil
	d.sessionID = 0
	d.valueType = ""
	d.actions = 0
	d.operation = driver.DragOperationNone
}

// valueDropDestination returns the innermost enabled view under surface point
// at accepting valueType and offered actions, bounded by the topmost modal,
// along with its negotiated single action and local/page coordinates.
func (w *window) valueDropDestination(at driver.Point, valueType string, offered driver.DragActions) (dest *view, action driver.DragActions, local, page driver.Point) {
	if valueType == "" || offered == 0 {
		return nil, 0, driver.Point{}, driver.Point{}
	}
	root := w.view(w.root)
	if root == nil {
		return nil, 0, driver.Point{}, driver.Point{}
	}
	scope := topModal(root)
	hitPt := at
	page = at
	if scope != root {
		origin := w.frameAt(scope.parent)
		hitPt = driver.Point{X: at.X - origin.X, Y: at.Y - origin.Y}
		page = scope.surfacePoint(at)
	}
	for v := hit(scope, hitPt, func(*view) bool { return true }); v != nil; v = v.parent {
		if act, ok := driver.MatchesValueDrop(&v.props, valueType, offered); ok {
			if v.props.Disabled {
				return nil, 0, driver.Point{}, driver.Point{}
			}
			return v, act, v.surfacePoint(at), page
		}
		if v == scope {
			break
		}
	}
	return nil, 0, driver.Point{}, driver.Point{}
}

// setValueDropOver transitions the hovered value-drop destination, reporting
// EventValueDragLeave, EventValueDragEnter or EventValueDragMove.
func (w *window) setValueDropOver(v *view, sessionID uint64, valueType string, data []byte, offered driver.DragActions, op int, local, page driver.Point) {
	d := &w.valueDrop
	old := d.over
	if old == v {
		if v != nil && !v.deleted {
			d.sessionID = sessionID
			d.valueType = valueType
			d.actions = offered
			d.operation = op
			d.lastLocal = local
			d.lastPage = page
			w.engine.Dispatch(driver.Event{
				Kind:  driver.EventValueDragMove,
				ID:    v.id,
				Text:  valueType,
				Data:  &driver.ValueDragPayload{SessionID: sessionID, Data: bytes.Clone(data), Actions: offered, Operation: op},
				Point: local,
				Page:  page,
			})
		}
		return
	}
	if old != nil && !old.deleted {
		w.engine.Dispatch(driver.Event{
			Kind:  driver.EventValueDragLeave,
			ID:    old.id,
			Text:  d.valueType,
			Data:  &driver.ValueDragPayload{SessionID: d.sessionID, Actions: d.actions, Operation: d.operation},
			Point: d.lastLocal,
			Page:  d.lastPage,
		})
	}
	d.over = v
	if v == nil {
		d.sessionID = 0
		d.valueType = ""
		d.actions = 0
		d.operation = driver.DragOperationNone
		d.lastLocal = driver.Point{}
		d.lastPage = driver.Point{}
		return
	}
	d.sessionID = sessionID
	d.valueType = valueType
	d.actions = offered
	d.operation = op
	d.lastLocal = local
	d.lastPage = page
	w.engine.Dispatch(driver.Event{
		Kind:  driver.EventValueDragEnter,
		ID:    v.id,
		Text:  valueType,
		Data:  &driver.ValueDragPayload{SessionID: sessionID, Data: bytes.Clone(data), Actions: offered, Operation: op},
		Point: local,
		Page:  page,
	})
}

type resolvedDrop struct {
	sessionID uint64
	valueType string
	mime      string
	data      []byte
	offered   driver.DragActions
	inProcess bool
}

// resolveValueDrop inspects drop via synchronous in-process gdk_drop_get_drag
// lookup first, falling back to cross-process MIME inspection.
func resolveValueDrop(drop uintptr) (resolvedDrop, bool) {
	if drop == 0 {
		return resolvedDrop{}, false
	}
	if gdkDropGetDrag != nil {
		if drag := gdkDropGetDrag(drop); drag != 0 {
			if sess, ok := activeDragByGdk[drag]; ok {
				if sess.ended || sess.cancelledByApp {
					return resolvedDrop{}, false
				}
				return resolvedDrop{
					sessionID: sess.sessionID,
					valueType: sess.typ,
					mime:      driver.EncodeDragValueMIME(sess.typ),
					data:      sess.data,
					offered:   sess.actions,
					inProcess: true,
				}, true
			}
		}
	}
	valueType, mime, ok := valueDropType(drop)
	if !ok {
		return resolvedDrop{}, false
	}
	var offered driver.DragActions
	if gdkDropGetActions != nil {
		offered = driverDragActionsFromGDK(gdkDropGetActions(drop))
	}
	return resolvedDrop{
		valueType: valueType,
		mime:      mime,
		offered:   offered,
	}, true
}

func (w *window) valueDragOver(drop uintptr, at driver.Point) uint32 {
	rd, ok := resolveValueDrop(drop)
	if !ok {
		w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
		return 0
	}
	v, act, local, page := w.valueDropDestination(at, rd.valueType, rd.offered)
	if v == nil || act == 0 {
		w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
		return 0
	}
	op := driver.DragActionOperation(act)
	w.setValueDropOver(v, rd.sessionID, rd.valueType, rd.data, rd.offered, op, local, page)
	return gdkDragActions(act)
}

func (w *window) handleValueDrop(drop uintptr, at driver.Point) bool {
	rd, ok := resolveValueDrop(drop)
	if !ok {
		w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
		return false
	}
	v, act, local, page := w.valueDropDestination(at, rd.valueType, rd.offered)
	if v == nil || act == 0 {
		w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
		return false
	}
	op := driver.DragActionOperation(act)
	gdkAct := gdkDragActions(act)
	if w.valueDrop.over != v {
		w.setValueDropOver(v, rd.sessionID, rd.valueType, rd.data, rd.offered, op, local, page)
	} else {
		w.valueDrop.lastLocal = local
		w.valueDrop.lastPage = page
		w.valueDrop.operation = op
	}
	// Fast synchronous path for in-process same-surface and cross-window drags.
	if rd.inProcess {
		w.deliverValueDrop(v, rd.sessionID, rd.valueType, bytes.Clone(rd.data), rd.offered, op, local, page)
		gdkDropFinish(drop, gdkAct)
		return true
	}
	// Cross-process fallback: read raw MIME bytes asynchronously from GdkDrop.
	gObjectRef(drop)
	mimes := stringArray([]string{rd.mime})
	gdkDropReadAsync(drop, mimes.array(), 0, 0, cbAsync, async(func(source, result uintptr) {
		stream := gdkDropReadFinish(source, result, 0, 0)
		if stream == 0 {
			if !w.closing.Load() {
				w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
			}
			gdkDropFinish(drop, 0)
			gObjectUnref(drop)
			return
		}
		if w.closing.Load() {
			closePasteStream(stream)
			gdkDropFinish(drop, 0)
			gObjectUnref(drop)
			return
		}
		w.readValueDropChunk(drop, stream, v, rd.valueType, rd.offered, op, gdkAct, local, page, nil)
	}))
	runtime.KeepAlive(mimes)
	return true
}

func (w *window) readValueDropChunk(drop, stream uintptr, v *view, valueType string, offered driver.DragActions, op int, gdkAct uint32, local, page driver.Point, buf []byte) {
	gInputStreamReadBytesAsync(stream, valueDropReadChunk, 0, 0, cbAsync, async(func(source, result uintptr) {
		b := gInputStreamReadBytesFinish(source, result, 0)
		if b == 0 {
			closePasteStream(stream)
			if !w.closing.Load() {
				w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
			}
			gdkDropFinish(drop, 0)
			gObjectUnref(drop)
			return
		}
		var n uintptr
		ptr := gBytesGetData(b, &n)
		if n == 0 {
			gBytesUnref(b)
			closePasteStream(stream)
			if !w.closing.Load() && !v.deleted && driver.AcceptsValueDrop(&v.props, valueType) {
				w.deliverValueDrop(v, 0, valueType, buf, offered, op, local, page)
				gdkDropFinish(drop, gdkAct)
			} else {
				if !w.closing.Load() {
					w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
				}
				gdkDropFinish(drop, 0)
			}
			gObjectUnref(drop)
			return
		}
		if ptr != 0 && len(buf)+int(n) <= maxValueDropBytes {
			buf = append(buf, unsafe.Slice((*byte)(cPointer(ptr)), n)...)
		} else {
			gBytesUnref(b)
			closePasteStream(stream)
			if !w.closing.Load() {
				w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
			}
			gdkDropFinish(drop, 0)
			gObjectUnref(drop)
			return
		}
		gBytesUnref(b)
		w.readValueDropChunk(drop, stream, v, valueType, offered, op, gdkAct, local, page, buf)
	}))
}

func (w *window) deliverValueDrop(v *view, sessionID uint64, valueType string, data []byte, offered driver.DragActions, op int, local, page driver.Point) {
	w.engine.Dispatch(driver.Event{
		Kind:  driver.EventValueDrop,
		ID:    v.id,
		Text:  valueType,
		Data:  &driver.ValueDragPayload{SessionID: sessionID, Data: data, Actions: offered, Operation: op},
		Point: local,
		Page:  page,
	})
	w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
}

// valueDropType inspects drop's GdkContentFormats for an NSGo value MIME type
// and returns the decoded payload Type and the raw MIME string.
func valueDropType(drop uintptr) (valueType, mime string, ok bool) {
	if drop == 0 || gdkDropGetFormats == nil || gdkContentFormatsGetMimeTypes == nil {
		return "", "", false
	}
	formats := gdkDropGetFormats(drop)
	if formats == 0 {
		return "", "", false
	}
	var n uintptr
	mimes := gdkContentFormatsGetMimeTypes(formats, &n)
	if mimes == 0 {
		return "", "", false
	}
	for i := uintptr(0); ; i++ {
		ptr := *(*uintptr)(cPointer(mimes + i*unsafe.Sizeof(uintptr(0))))
		if ptr == 0 {
			break
		}
		m := goString(ptr)
		if vt, matched := driver.DecodeDragValueMIME(m); matched {
			return vt, m, true
		}
	}
	return "", "", false
}

func valueDropAcceptCallback(target, drop, data uintptr) int32 {
	w := windowOf(data)
	if w == nil || w.closing.Load() {
		return 0
	}
	_, ok := resolveValueDrop(drop)
	return boolInt(ok)
}

func valueDropMotionCallback(target, drop uintptr, x, y float64, data uintptr) uint32 {
	w := windowOf(data)
	if w == nil || w.closing.Load() {
		return 0
	}
	return w.valueDragOver(drop, driver.Point{X: driver.Points(x), Y: driver.Points(y)})
}

func valueDropLeaveCallback(target, drop, data uintptr) {
	if w := windowOf(data); w != nil && !w.closing.Load() {
		w.setValueDropOver(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
	}
}

func valueDropCallback(target, drop uintptr, x, y float64, data uintptr) int32 {
	w := windowOf(data)
	if w == nil || w.closing.Load() {
		return 0
	}
	return boolInt(w.handleValueDrop(drop, driver.Point{X: driver.Points(x), Y: driver.Points(y)}))
}

var (
	gtkDropTargetAsyncNew         func(uintptr, uint32) uintptr
	gdkDropGetFormats             func(uintptr) uintptr
	gdkDropGetActions             func(uintptr) uint32
	gdkDropGetDrag                func(uintptr) uintptr
	gdkDropFinish                 func(uintptr, uint32)
	gdkDropReadAsync              func(uintptr, uintptr, int32, uintptr, uintptr, uintptr)
	gdkDropReadFinish             func(uintptr, uintptr, uintptr, uintptr) uintptr
	gdkContentFormatsGetMimeTypes func(uintptr, *uintptr) uintptr
	cbValueDropAccept             uintptr
	cbValueDropEnter              uintptr
	cbValueDropMotion             uintptr
	cbValueDropLeave              uintptr
	cbValueDrop                   uintptr
)

func bindValueDrop() {
	gtk := func(fn any, name string) { purego.RegisterLibFunc(fn, gtkLib, name) }
	gtk(&gtkDropTargetAsyncNew, "gtk_drop_target_async_new")
	gtk(&gdkDropGetFormats, "gdk_drop_get_formats")
	gtk(&gdkDropGetActions, "gdk_drop_get_actions")
	gtk(&gdkDropGetDrag, "gdk_drop_get_drag")
	gtk(&gdkDropFinish, "gdk_drop_finish")
	gtk(&gdkDropReadAsync, "gdk_drop_read_async")
	gtk(&gdkDropReadFinish, "gdk_drop_read_finish")
	gtk(&gdkContentFormatsGetMimeTypes, "gdk_content_formats_get_mime_types")
	cbValueDropAccept = newCallback(valueDropAcceptCallback)
	cbValueDropEnter = newCallback(valueDropMotionCallback)
	cbValueDropMotion = newCallback(valueDropMotionCallback)
	cbValueDropLeave = newCallback(valueDropLeaveCallback)
	cbValueDrop = newCallback(valueDropCallback)
}
