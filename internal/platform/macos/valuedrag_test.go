//go:build darwin && !ios

package macos

import (
	"bytes"
	"image"
	"image/color"
	"sync"
	"testing"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

func TestMacDragSessionSingleActionAndEndSurvivesViewDeletion(t *testing.T) {
	var mu sync.Mutex
	var got []driver.Event
	eng := engine.Start(actionEngine{}, func(*core.Scope) core.Node { return core.View{} }, engine.Options{
		Event: func(_ uint32, e driver.Event) {
			mu.Lock()
			got = append(got, e)
			mu.Unlock()
		},
	})

	onMain(func() {
		loadAppKit()
		pool := objc.ID(apple.Class("NSAutoreleasePool")).Send(selNew)
		defer pool.Send(sel("drain"))

		srcObj := objc.ID(nsDragSourceClass()).Send(selAlloc).Send(selInit)
		sess := &macosDragSession{
			sessionID: 42,
			engine:    eng,
			typ:       "term.tab",
			data:      []byte("tab-42"),
			actions:   driver.DragActionMove,
			sourceObj: srcObj,
		}
		activeMacDragBySource[srcObj] = sess
		activeMacDragByID[42] = sess

		// Single offered action: Move only (never Copy|Move|Generic).
		if gotMask := macDragSessionMask(srcObj, 0, 0, 0); gotMask != nsDragOperationMove {
			t.Errorf("mask = %b, want nsDragOperationMove only", gotMask)
		}
		if !hasActiveMacValueDrag() {
			t.Error("expected hasActiveMacValueDrag true while session active")
		}

		// End fires even though no view/surface is attached to srcObj.
		macDragSessionEnded(srcObj, 0, 0, apple.CGPoint{}, nsDragOperationMove)
		if hasActiveMacValueDrag() {
			t.Error("expected hasActiveMacValueDrag false after session ended")
		}
		if _, ok := activeMacDragByID[42]; ok {
			t.Error("activeMacDragByID leaked ended session")
		}

		// Duplicate end is a no-op.
		sess.finish(driver.DragOperationCopy, driver.DragEndCompleted)
	})
	eng.Close()

	mu.Lock()
	defer mu.Unlock()
	var ends []driver.DragSessionEnd
	for _, ev := range got {
		if ev.Kind == driver.EventDragSessionEnd {
			if end, ok := ev.Data.(*driver.DragSessionEnd); ok && end != nil {
				ends = append(ends, *end)
			}
		}
	}
	if len(ends) != 1 || ends[0] != (driver.DragSessionEnd{SessionID: 42, Operation: driver.DragOperationMove, Reason: driver.DragEndCompleted}) {
		t.Fatalf("ends = %+v, want single Move/Completed", ends)
	}
}

func TestMacDragSessionEndReasonsAndCancel(t *testing.T) {
	if got := macDragEndReason(false, driver.DragOperationMove, 0); got != driver.DragEndCompleted {
		t.Fatalf("completed -> %v", got)
	}
	if got := macDragEndReason(true, driver.DragOperationNone, 0); got != driver.DragEndCancelled {
		t.Fatalf("cancelledByApp -> %v", got)
	}
	if got := macDragEndReason(false, driver.DragOperationNone, 0); got != driver.DragEndNoTarget {
		t.Fatalf("no currentEvent -> %v, want DragEndNoTarget", got)
	}

	onMain(func() {
		loadAppKit()
		pool := objc.ID(apple.Class("NSAutoreleasePool")).Send(selNew)
		defer pool.Send(sel("drain"))

		// Real drag image & hotspot from RGBA pixels (not 1x1 empty fallback).
		pix := image.NewRGBA(image.Rect(0, 0, 24, 16))
		for y := range 16 {
			for x := range 24 {
				pix.SetRGBA(x, y, color.RGBA{R: 0x22, G: 0x88, B: 0xee, A: 0xff})
			}
		}
		img, size, hot := buildDragNSImage(driver.ImageSource{Pixels: pix}, driver.Point{X: 10, Y: 6})
		if img == 0 {
			t.Fatal("buildDragNSImage returned 0")
		}
		defer img.Send(selRelease)
		if size != (driver.Size{Width: 24, Height: 16}) {
			t.Fatalf("drag image size = %v, want (24, 16)", size)
		}
		if hot != (driver.Point{X: 10, Y: 6}) {
			t.Fatalf("drag image hotspot = %v, want (10, 6)", hot)
		}

		// Empty image still produces a 1x1 fallback NSImage required by AppKit.
		fallback, fbSize, fbHot := buildDragNSImage(driver.ImageSource{}, driver.Point{X: 5, Y: 5})
		if fallback == 0 {
			t.Fatal("fallback buildDragNSImage returned 0")
		}
		defer fallback.Send(selRelease)
		if fbSize != (driver.Size{Width: 1, Height: 1}) || fbHot != (driver.Point{}) {
			t.Fatalf("fallback = (%v, %v), want (1x1, 0,0)", fbSize, fbHot)
		}
	})
}

func TestValueDragPasteboardRoundTrip(t *testing.T) {
	want := driver.DragValue{Type: "term.tab", Data: []byte("tab-42")}
	raw := driver.EncodeDragValuePayload(want)
	onMain(func() {
		loadAppKit()
		pool := objc.ID(apple.Class("NSAutoreleasePool")).Send(selNew)
		defer pool.Send(sel("drain"))

		pb := objc.ID(apple.Class("NSPasteboard")).Send(sel("pasteboardWithUniqueName"))
		if pb == 0 {
			t.Fatal("could not open a unique pasteboard")
		}
		defer pb.Send(sel("releaseGlobally"))

		pbType := apple.NSString(driver.DragValuePasteboardType)
		pbItem := objc.ID(apple.Class("NSPasteboardItem")).Send(selAlloc).Send(selInit)
		if !objc.Send[bool](pbItem, sel("setData:forType:"), apple.NSData(raw), pbType) {
			pbItem.Send(selRelease)
			t.Fatal("NSPasteboardItem setData:forType: failed")
		}
		pb.Send(sel("clearContents"))
		objs := objc.ID(apple.Class("NSArray")).Send(sel("arrayWithObject:"), pbItem)
		okWrite := objc.Send[bool](pb, sel("writeObjects:"), objs)
		pbItem.Send(selRelease)
		if !okWrite {
			t.Fatal("NSPasteboard writeObjects: failed")
		}

		gotRaw := apple.Bytes(pb.Send(sel("dataForType:"), pbType))
		got, ok := driver.DecodeDragValuePayload(gotRaw)
		if !ok || got.Type != want.Type || !bytes.Equal(got.Data, want.Data) {
			t.Fatalf("pasteboard roundtrip = (%+v, %v), want %+v", got, ok, want)
		}
	})
}

func TestValueDragDispatchesSessionPayloadOnEnterMoveAndDrop(t *testing.T) {
	var mu sync.Mutex
	var got []driver.Event
	eng := engine.Start(actionEngine{}, func(*core.Scope) core.Node { return core.View{} }, engine.Options{
		Event: func(_ uint32, e driver.Event) {
			mu.Lock()
			got = append(got, e)
			mu.Unlock()
		},
	})
	s := &surface{
		engine:        eng,
		dragValue:     &driver.DragValue{Type: "term.tab", Data: []byte("tab-1")},
		dragSessionID: 77,
		dragInProcess: true,
	}
	v1 := &view{id: 10, surface: s}
	v2 := &view{id: 20, surface: s}

	s.setValueDragTarget(v1, 77, "term.tab", []byte("tab-1"), driver.DragActionMove, driver.DragOperationMove, driver.Point{X: 4, Y: 5}, driver.Point{X: 14, Y: 15})
	s.setValueDragTarget(v1, 77, "term.tab", []byte("tab-1"), driver.DragActionMove, driver.DragOperationMove, driver.Point{X: 6, Y: 7}, driver.Point{X: 16, Y: 17})
	s.setValueDragTarget(v2, 77, "term.tab", []byte("tab-1"), driver.DragActionMove, driver.DragOperationMove, driver.Point{X: 8, Y: 9}, driver.Point{X: 28, Y: 29})
	v2.dispatchValueDrag(driver.Event{
		Kind:  driver.EventValueDrop,
		Text:  "term.tab",
		Data:  &driver.ValueDragPayload{SessionID: 77, Data: []byte("tab-1"), Actions: driver.DragActionMove, Operation: driver.DragOperationMove},
		Point: driver.Point{X: 8, Y: 9},
		Page:  driver.Point{X: 28, Y: 29},
	})
	s.setValueDragTarget(nil, 0, "", nil, 0, driver.DragOperationNone, driver.Point{}, driver.Point{})
	eng.Close()

	mu.Lock()
	defer mu.Unlock()
	wantKinds := []driver.EventKind{
		driver.EventValueDragEnter,
		driver.EventValueDragMove,
		driver.EventValueDragLeave,
		driver.EventValueDragEnter,
		driver.EventValueDrop,
		driver.EventValueDragLeave,
	}
	wantIDs := []driver.NodeID{10, 10, 10, 20, 20, 20}
	if len(got) != len(wantKinds) {
		t.Fatalf("got %d events %+v, want %d", len(got), got, len(wantKinds))
	}
	for i := range wantKinds {
		if got[i].Kind != wantKinds[i] || got[i].ID != wantIDs[i] || got[i].Text != "term.tab" {
			t.Fatalf("event[%d] = %+v, want kind=%v id=%d type=term.tab", i, got[i], wantKinds[i], wantIDs[i])
		}
		p, ok := got[i].Data.(*driver.ValueDragPayload)
		if !ok || p == nil || p.SessionID != 77 || p.Operation != driver.DragOperationMove {
			t.Fatalf("event[%d] payload = %#v", i, got[i].Data)
		}
		if wantKinds[i] != driver.EventValueDragLeave && !bytes.Equal(p.Data, []byte("tab-1")) {
			t.Fatalf("event[%d] missing synchronous in-process Data: %q", i, p.Data)
		}
	}
	if got[2].Point != (driver.Point{X: 6, Y: 7}) || got[2].Page != (driver.Point{X: 16, Y: 17}) {
		t.Fatalf("v1 leave coords = (%v, %v), want last move coords", got[2].Point, got[2].Page)
	}
}
