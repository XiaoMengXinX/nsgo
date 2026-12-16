//go:build linux && !android

package linux

import (
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
)

func TestValueDropDestinationModalCoordinatesAndActions(t *testing.T) {
	visible := driver.ViewStyle{Opacity: 1}
	root := &view{
		id:    1,
		kind:  driver.KindView,
		frame: driver.Bounds{Size: driver.Size{Width: 400, Height: 300}},
		style: visible,
	}
	behind := &view{
		id:     2,
		kind:   driver.KindView,
		parent: root,
		frame:  driver.Bounds{Origin: driver.Point{X: 10, Y: 10}, Size: driver.Size{Width: 380, Height: 280}},
		style:  visible,
		props:  driver.ViewProps{AcceptsValueDrop: true},
	}
	modal := &view{
		id:     3,
		kind:   driver.KindModal,
		parent: root,
		frame:  driver.Bounds{Origin: driver.Point{X: 100, Y: 50}, Size: driver.Size{Width: 200, Height: 160}},
		style:  visible,
	}
	target := &view{
		id:     4,
		kind:   driver.KindView,
		parent: modal,
		frame:  driver.Bounds{Origin: driver.Point{X: 20, Y: 30}, Size: driver.Size{Width: 100, Height: 60}},
		style:  visible,
		props:  driver.ViewProps{AcceptsValueDrop: true, DropValueActions: driver.DragActionMove},
	}
	modal.children = []*view{target}
	root.children = []*view{behind, modal}

	w := &window{root: 1, views: []*view{nil, root, behind, modal, target}}

	// Point outside the modal is blocked even though behind accepts drops.
	if dest, _, _, _ := w.valueDropDestination(driver.Point{X: 20, Y: 20}, "term.tab", driver.DragActionMove); dest != nil {
		t.Fatalf("expected modal to block drop outside modal, got view %d", dest.id)
	}

	// Copy-only drag does not match Move-only target.
	if dest, _, _, _ := w.valueDropDestination(driver.Point{X: 150, Y: 100}, "term.tab", driver.DragActionCopy); dest != nil {
		t.Fatalf("expected Copy drag rejected by Move-only target, got view %d", dest.id)
	}

	// Point inside the modal's target reports negotiated Move action and local/modal coordinates.
	dest, act, local, page := w.valueDropDestination(driver.Point{X: 150, Y: 100}, "term.tab", driver.DragActionCopy|driver.DragActionMove)
	if dest != target || act != driver.DragActionMove {
		t.Fatalf("dest=%v act=%v, want target/Move", dest, act)
	}
	if local != (driver.Point{X: 30, Y: 20}) {
		t.Fatalf("local = %v, want (30, 20)", local)
	}
	if page != (driver.Point{X: 50, Y: 50}) {
		t.Fatalf("page = %v, want (50, 50) in modal coordinates", page)
	}
}

func TestDragSessionCancelReasonMappingAndSingleEnd(t *testing.T) {
	if got := dragCancelReasonFromGDK(gdkDragCancelNoTarget); got != driver.DragEndNoTarget {
		t.Fatalf("NO_TARGET -> %v", got)
	}
	if got := dragCancelReasonFromGDK(gdkDragCancelUserCancelled); got != driver.DragEndCancelled {
		t.Fatalf("USER_CANCELLED -> %v", got)
	}
	if got := dragCancelReasonFromGDK(gdkDragCancelError); got != driver.DragEndFailed {
		t.Fatalf("ERROR -> %v", got)
	}
	if got := resolveDragCancelReason(gdkDragCancelError, true, false, false, 0); got != driver.DragEndNoTarget {
		t.Fatalf("Wayland ERROR without drop or selected action -> %v, want DragEndNoTarget", got)
	}
	if got := resolveDragCancelReason(gdkDragCancelError, true, false, false, gdkActionMove); got != driver.DragEndCancelled {
		t.Fatalf("Wayland ERROR without drop while target accepted -> %v, want DragEndCancelled", got)
	}
	if got := resolveDragCancelReason(gdkDragCancelError, true, true, false, gdkActionMove); got != driver.DragEndFailed {
		t.Fatalf("Wayland ERROR after drop-performed -> %v, want DragEndFailed", got)
	}
	if got := resolveDragCancelReason(gdkDragCancelError, false, false, false, 0); got != driver.DragEndFailed {
		t.Fatalf("X11 ERROR -> %v, want DragEndFailed", got)
	}
	if got := resolveDragCancelReason(gdkDragCancelNoTarget, true, false, true, 0); got != driver.DragEndCancelled {
		t.Fatalf("cancelledByApp -> %v, want DragEndCancelled", got)
	}

	if got := gdkDragActions(driver.DragActionMove); got != gdkActionMove {
		t.Fatalf("gdkDragActions(Move) = %b, want Move only", got)
	}
	if got := gdkDragActions(driver.DragActionCopy); got != gdkActionCopy {
		t.Fatalf("gdkDragActions(Copy) = %b, want Copy only", got)
	}

	var mu sync.Mutex
	var got []driver.Event
	eng := engine.Start(noopPlatform{}, func(*core.Scope) core.Node { return core.View{} }, engine.Options{
		Event: func(_ uint32, e driver.Event) {
			mu.Lock()
			got = append(got, e)
			mu.Unlock()
		},
	})
	defer eng.Close()

	const fakeDrag = uintptr(0xdeadbeef01)
	const sid = uint64(9001)
	sess := &linuxDragSession{
		sessionID: sid,
		engine:    eng,
		typ:       "term.tab",
		data:      []byte("tab-1"),
		actions:   driver.DragActionMove,
		drag:      fakeDrag,
	}
	activeDragByGdk[fakeDrag] = sess
	activeDragByID[sid] = sess
	defer func() {
		delete(activeDragByGdk, fakeDrag)
		delete(activeDragByID, sid)
	}()

	if !hasActiveValueDrag() {
		t.Fatal("expected hasActiveValueDrag true while session is active")
	}

	// Clear drag pointer before finish so test doesn't call gObjectUnref on a fake pointer.
	sess.drag = 0
	delete(activeDragByGdk, fakeDrag)
	sess.finish(driver.DragOperationNone, driver.DragEndNoTarget)
	sess.finish(driver.DragOperationMove, driver.DragEndCompleted) // duplicate end is ignored

	if hasActiveValueDrag() {
		t.Fatal("expected hasActiveValueDrag false after session ended")
	}
	if _, ok := activeDragByID[sid]; ok {
		t.Fatal("activeDragByID leaked ended session")
	}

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
	want := []driver.DragSessionEnd{{SessionID: sid, Operation: driver.DragOperationNone, Reason: driver.DragEndNoTarget}}
	if !slices.Equal(ends, want) {
		t.Fatalf("ends = %+v, want %+v", ends, want)
	}
}
