//go:build darwin && !ios

package macos

import (
	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// Files dragged out of the app: a mouse drag on a view whose props carry DragFiles becomes an AppKit dragging session, where its pan would activate, with one NSDraggingItem per file, each an NSURL file URL (NSPasteboardTypeFileURL) shown by its Finder icon. The view's native NSView is the session's NSDraggingSource: it offers Copy and Link, and Move and Generic when DragFilesMove, and reports the operation the destination took when the session ends.

// NSDragOperation's bits (nsDragOperationCopy is in permissionguide.go).
const (
	nsDragOperationLink    = 2
	nsDragOperationGeneric = 4
	nsDragOperationMove    = 16
	nsDragOperationDelete  = 32
)

// fileDragIconSize is the side of each file's icon under the pointer, in points.
const fileDragIconSize = 32

// panView returns the nearest view from native up that follows pans or drags files out.
func panView(native objc.ID) *view {
	for n := native; n != 0; n = n.Send(selSuperview) {
		if v := views[n]; v != nil && v.native == n && (v.events.Has(driver.EventPan) || v.dragsFiles()) {
			return v
		}
	}
	return nil
}

// dragsFiles reports whether a drag on v carries files out of the app now.
func (v *view) dragsFiles() bool { return driver.DragsFiles(v.events, v.viewProps()) }

// dragFilesOut starts a dragging session carrying v's files from the mouse drag event.
func (v *view) dragFilesOut(event objc.ID) {
	files := v.viewProps().DragFileList()
	at := fromWindow(v.native, eventLocation(event))
	items := objc.ID(apple.Class("NSMutableArray")).Send(sel("array"))
	workspace := objc.ID(apple.Class("NSWorkspace")).Send(sel("sharedWorkspace"))
	for i, path := range files {
		url := objc.ID(apple.Class("NSURL")).Send(sel("fileURLWithPath:"), apple.NSString(path))
		item := objc.ID(apple.Class("NSDraggingItem")).Send(selAlloc).Send(sel("initWithPasteboardWriter:"), url)
		icon := workspace.Send(sel("iconForFile:"), apple.NSString(path))
		icon.Send(sel("setSize:"), apple.CGSize{Width: fileDragIconSize, Height: fileDragIconSize})
		// A few points apart, so several files show as a stack the session then gathers.
		off := float64(min(i, 4) * 4)
		item.Send(sel("setDraggingFrame:contents:"), apple.Rect(at.X-fileDragIconSize/2+off, at.Y-fileDragIconSize/2+off, fileDragIconSize, fileDragIconSize), icon)
		items.Send(sel("addObject:"), item)
		item.Send(selRelease)
	}
	session := v.native.Send(sel("beginDraggingSessionWithItems:event:source:"), items, event, v.native)
	session.Send(sel("setAnimatesToStartingPositionsOnCancelOrFail:"), true)
}

// fileDragMethods are the NSDraggingSource methods of NSGo's views, for the sessions dragFilesOut starts.
func fileDragMethods() []objc.MethodDef {
	return []objc.MethodDef{
		{Cmd: sel("draggingSession:sourceOperationMaskForDraggingContext:"), Fn: fileDragMask},
		{Cmd: sel("draggingSession:endedAtPoint:operation:"), Fn: fileDragEnded},
	}
}

func fileDragMask(self objc.ID, _ objc.SEL, _ objc.ID, _ int) uint {
	mask := uint(nsDragOperationCopy | nsDragOperationLink)
	if v := views[self]; v != nil && v.viewProps().DragFilesMove {
		mask |= nsDragOperationMove | nsDragOperationGeneric
	}
	return mask
}

func fileDragEnded(self objc.ID, _ objc.SEL, _ objc.ID, _ apple.CGPoint, op uint) {
	v := views[self]
	if v == nil || v.native != self || v.surface == nil {
		return
	}
	// The session took the mouse's release, which ends the touch the press began.
	const leftMouseUp = 2 // NSEventTypeLeftMouseUp
	nsApp := objc.ID(apple.Class("NSApplication")).Send(sel("sharedApplication"))
	if up := nsApp.Send(sel("currentEvent")); up != 0 && objc.Send[int](up, sel("type")) == leftMouseUp {
		v.surface.touch(up, func(s *surface, p driver.Point) (driver.Event, bool) { return s.mouse.Up(p) })
	}
	v.surface.engine.Dispatch(driver.Event{Kind: driver.EventDragFilesEnd, ID: v.id, Index: dragOperation(op)})
}

// dragOperation is the driver's DragOperation for the NSDragOperation a destination took.
func dragOperation(op uint) int {
	switch {
	case op&nsDragOperationCopy != 0:
		return driver.DragOperationCopy
	case op&(nsDragOperationMove|nsDragOperationGeneric|nsDragOperationDelete) != 0:
		return driver.DragOperationMove
	case op&nsDragOperationLink != 0:
		return driver.DragOperationLink
	}
	return driver.DragOperationNone
}
