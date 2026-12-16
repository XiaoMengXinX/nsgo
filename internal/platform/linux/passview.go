//go:build linux && !android

package linux

import (
	"fmt"
)

// NsgoPassView is NsgoView with contains always false: a box-none view
// takes no pointer itself, so GTK's picking passes the pointer to what is
// under it, after trying its children as GTK's picking does. Only those
// views pay for a Go callback; plain views keep GTK's C border-box contains.
// The internal scroll content container is one too, so GTK's picking tests
// its children and passes through the container to the scroll view's widget.

var viewPassType uintptr

// registerPassViewType registers NsgoPassView, the sibling of NsgoView
// registered with it, and gives it the accessible range interface.
func registerPassViewType(classSize, instanceSize uint32) error {
	viewPassType = gTypeRegisterStaticSimple(gtkWidgetGetType(), cstr("NsgoPassView"), classSize,
		cbViewPassClassInit, instanceSize, 0, 0)
	if viewPassType == 0 {
		return fmt.Errorf("GLib did not register NsgoPassView")
	}
	info := gInterfaceInfo{init: cbRangeIfaceInit}
	gTypeAddInterfaceStatic(viewPassType, gtkAccessibleRangeGetType(), &info)
	return nil
}

// viewPassClassInitCallback is NsgoPassView's class init: NsgoView with
// contains always false.
func viewPassClassInitCallback(class, data uintptr) {
	viewClassInitCallback(class, data)
	setSlot(class, offContains, cbViewPassContains)
}

// viewPassContainsCallback is NsgoPassView's contains: a box-none view
// takes no pointer itself, so GTK's pick passes through it to what is
// under it, after trying its children as GTK's picking does.
func viewPassContainsCallback(widget uintptr, x, y float64) int32 {
	return 0
}

// setViewPass makes v's widget an NsgoPassView when pass, or NsgoView
// otherwise, when pointer-events changes to or from box-none. The old
// widget's children move to the new one in order, and GTK allocates it
// and places its children again on the next frame. The caller syncs
// whether it can be a target.
func (w *window) setViewPass(v *view, pass bool) {
	if v == nil || v.widget == 0 || v.passWidget == pass {
		return
	}
	var savedFocus uintptr
	if w.win != 0 || w.surface != 0 {
		savedFocus = w.focusedWidgetIn(v)
	}
	old := v.widget
	parent := gtkWidgetGetParent(old)
	nw := w.newViewWidget(v, pass)
	if parent != 0 {
		gtkWidgetInsertBefore(nw, parent, old)
	}
	for c := gtkWidgetGetFirstChild(old); c != 0; c = gtkWidgetGetFirstChild(old) {
		gObjectRef(c)
		gtkWidgetUnparent(c)
		gtkWidgetInsertBefore(c, nw, 0)
		gObjectUnref(c)
	}
	gtkWidgetSetChildVisible(nw, boolInt(!v.style.Hidden))
	if parent != 0 {
		w.unparentWidget(old)
	}
	forgetWidget(old)
	gObjectUnref(old)
	v.widget = nw
	v.allocated = false
	v.allocNeeded = true
	if v.scrollContent != 0 {
		v.scrollContentAllocNeeded = true
	}
	// Reapply what the old widget carried: accessibility, cursor and focus.
	v.access = accessState{}
	if v.props.LabelledBy != nil || v.props.ActiveDescendant != 0 || v.props.Controls != nil {
		w.updateLabelRelation(v)
	}
	v.cursorSet, v.cursorKey = false, ""
	v.focusable, v.editorFocusable = false, false
	w.setCursor(v)
	w.syncFocusable(nil)
	if w.focus == v && v.entry != 0 {
		w.focusEntry(v)
	} else if savedFocus != 0 && savedFocus != old {
		w.restoreFocusWidget(savedFocus)
	}
	gtkWidgetQueueDraw(nw)
}
