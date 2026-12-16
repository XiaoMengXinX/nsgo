package core

import (
	"bytes"
	"errors"
	"image"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestDragSessionLifecycleAndTargetDispatch(t *testing.T) {
	type tabPayload struct{ ID string }
	var ended []DragResult
	var events []string
	var seen []ValueDropEvent
	var showSrc *Signal[bool]
	var disabled *Signal[bool]
	var srcScope *Scope

	h := newHost(t, Size{Width: 400, Height: 300}, func(cx *Scope) Node {
		showSrc = NewSignal(cx, true)
		disabled = NewSignal(cx, false)
		return View{Children: []Node{
			Show{When: showSrc.Get, Then: func(cx *Scope) Node {
				srcScope = cx
				return View{TestID: "src"}
			}},
			View{
				TestID:   "dst",
				Disabled: disabled.Get,
				Desktop: DesktopViewProps{
					DropValueTypes:   []string{"app.tab"},
					DropValueActions: DragActionMove,
					OnValueDragEnter: func(e ValueDropEvent) { events = append(events, "enter:"+e.Type); seen = append(seen, e) },
					OnValueDragMove:  func(e ValueDropEvent) { events = append(events, "move:"+e.Type); seen = append(seen, e) },
					OnValueDragLeave: func(e ValueDropEvent) { events = append(events, "leave:"+e.Type); seen = append(seen, e) },
					OnValueDrop: func(e ValueDropEvent) {
						events = append(events, "drop:"+e.Type)
						seen = append(seen, e)
						// Removing the source view during drop must not drop OnEnd.
						showSrc.Set(false)
					},
				},
			},
		}}
	})
	h.tree.SetEnvironment(Environment{OS: OSLinux, Idiom: IdiomDesktop, CanStartDrag: true})
	h.commit()

	dst := h.find("dst")
	if !dst.props.AcceptsValueDrop || dst.props.DropValueActions != driver.DragActionMove || !slices.Equal(dst.props.DropValueTypeList(), []string{"app.tab"}) {
		t.Fatalf("unexpected target props: accepts=%v actions=%v types=%v", dst.props.AcceptsValueDrop, dst.props.DropValueActions, dst.props.DropValueTypeList())
	}

	// Empty Type fails with ErrDragInvalid.
	if _, err := srcScope.StartDrag(DragOptions{}); !errors.Is(err, ErrDragInvalid) {
		t.Fatalf("empty Type err = %v, want ErrDragInvalid", err)
	}

	// Start a drag session with typed in-process value, cross-process bytes, single Move action, and icon pixels.
	pix := image.NewRGBA(image.Rect(0, 0, 2, 2))
	pix.Pix[0] = 0xaa
	raw := []byte("tab-1")
	sess, err := srcScope.StartDrag(DragOptions{
		Type:    "app.tab",
		Data:    raw,
		Value:   tabPayload{ID: "tab-1"},
		Actions: DragActionMove,
		Image:   ImageSource{Pixels: pix},
		Hotspot: Point{X: 1, Y: 1},
		OnEnd:   func(r DragResult) { ended = append(ended, r) },
	})
	if err != nil || sess == nil || sess.ID() == 0 {
		t.Fatalf("StartDrag = (%v, %v)", sess, err)
	}
	// Mutating caller buffers must not affect the committed snapshot.
	raw[0] = 'X'
	pix.Pix[0] = 0x00

	batch := h.commit()
	var started *driver.DragSessionConfig
	for _, it := range batch.Items {
		if it.Kind == driver.ItemStartDrag {
			started = it.DragSession()
		}
	}
	if started == nil || started.SessionID != uint64(sess.ID()) || started.Type != "app.tab" ||
		!bytes.Equal(started.Data, []byte("tab-1")) || started.Actions != driver.DragActionMove ||
		started.Hotspot != (Point{X: 1, Y: 1}) || started.Image.Pixels == nil || started.Image.Pixels.Pix[0] != 0xaa {
		t.Fatalf("ItemStartDrag = %+v", started)
	}

	// Dispatch enter, move, drop (which deletes src), leave, and session end.
	p := &driver.ValueDragPayload{
		SessionID: uint64(sess.ID()),
		Actions:   driver.DragActionMove,
		Operation: driver.DragOperationMove,
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDragEnter, ID: dst.id, Text: "app.tab", Data: p, Point: Point{X: 10, Y: 5}, Page: Point{X: 30, Y: 15}})
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDragMove, ID: dst.id, Text: "app.tab", Data: p, Point: Point{X: 12, Y: 6}, Page: Point{X: 32, Y: 16}})
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDrop, ID: dst.id, Text: "app.tab", Data: p, Point: Point{X: 14, Y: 7}, Page: Point{X: 34, Y: 17}})
	h.commit() // commits deletion of srcScope
	if !srcScope.Disposed() {
		t.Fatal("expected srcScope disposed after drop")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDragLeave, ID: dst.id, Text: "app.tab", Data: p, Point: Point{X: 14, Y: 7}, Page: Point{X: 34, Y: 17}})

	// Session end arrives after source view deletion and fires OnEnd exactly once.
	endEv := driver.Event{
		Kind: driver.EventDragSessionEnd,
		Data: &driver.DragSessionEnd{SessionID: uint64(sess.ID()), Operation: driver.DragOperationMove, Reason: driver.DragEndCompleted},
	}
	h.tree.Dispatch(endEv)
	h.tree.Dispatch(endEv) // duplicate end must be ignored

	wantEvents := []string{"enter:app.tab", "move:app.tab", "drop:app.tab", "leave:app.tab"}
	if !slices.Equal(events, wantEvents) {
		t.Fatalf("events = %v, want %v", events, wantEvents)
	}
	if len(seen) != 4 {
		t.Fatalf("seen = %d, want 4", len(seen))
	}
	// Enter, move and drop all receive synchronous in-process SessionID, Data, Value, Actions, Operation.
	for i := range 3 {
		ev := seen[i]
		if ev.SessionID != sess.ID() || !bytes.Equal(ev.Data, []byte("tab-1")) || ev.Value != (tabPayload{ID: "tab-1"}) ||
			ev.Actions != DragActionMove || ev.Operation != DragMoved {
			t.Fatalf("seen[%d] = %+v", i, ev)
		}
	}
	if seen[3].Data != nil || seen[3].Value != nil {
		t.Fatalf("leave should not carry payload: %+v", seen[3])
	}
	if len(ended) != 1 || ended[0] != (DragResult{Operation: DragMoved, Reason: DragEndCompleted}) {
		t.Fatalf("ended = %+v, want single DragMoved/DragEndCompleted", ended)
	}

	// Cross-process drop (SessionID == 0) delivers Data bytes and nil Value.
	events, seen = nil, nil
	ext := &driver.ValueDragPayload{Data: []byte("remote-tab"), Actions: driver.DragActionCopy, Operation: driver.DragOperationCopy}
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDrop, ID: dst.id, Text: "app.tab", Data: ext})
	if len(seen) != 1 || seen[0].SessionID != 0 || !bytes.Equal(seen[0].Data, []byte("remote-tab")) || seen[0].Value != nil || seen[0].Operation != DragCopied {
		t.Fatalf("cross-process drop = %+v", seen)
	}

	// Cancel emits ItemCancelDrag once and reports DragEndCancelled.
	showSrc.Set(true)
	h.commit()
	ended = nil
	sess2, err := srcScope.StartDrag(DragOptions{
		Type:  "app.tab",
		OnEnd: func(r DragResult) { ended = append(ended, r) },
	})
	if err != nil {
		t.Fatalf("StartDrag 2: %v", err)
	}
	sess2.Cancel()
	sess2.Cancel() // idempotent
	batch2 := h.commit()
	var cancels int
	for _, it := range batch2.Items {
		if it.Kind == driver.ItemCancelDrag && it.DragSession().SessionID == uint64(sess2.ID()) {
			cancels++
		}
	}
	if cancels != 1 {
		t.Fatalf("ItemCancelDrag count = %d, want 1", cancels)
	}
	h.tree.Dispatch(driver.Event{
		Kind: driver.EventDragSessionEnd,
		Data: &driver.DragSessionEnd{SessionID: uint64(sess2.ID()), Operation: driver.DragOperationNone, Reason: driver.DragEndCancelled},
	})
	if len(ended) != 1 || ended[0] != (DragResult{Operation: DragCancelled, Reason: DragEndCancelled}) {
		t.Fatalf("cancel ended = %+v", ended)
	}

	// Unsupported environments return ErrDragUnsupported (wrapping errors.ErrUnsupported).
	for _, env := range []Environment{
		{OS: OSWindows, Idiom: IdiomDesktop},
		{OS: OSIOS, Idiom: IdiomPhone},
		{OS: OSWeb, Idiom: IdiomDesktop},
		{OS: OSLinux, Idiom: IdiomDesktop, Simulated: true},
	} {
		h.tree.SetEnvironment(env)
		if Untracked(srcScope, srcScope.CanStartDrag) {
			t.Fatalf("CanStartDrag = true for %+v, want false", env)
		}
		if _, err := srcScope.StartDrag(DragOptions{Type: "app.tab"}); !errors.Is(err, ErrDragUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Fatalf("StartDrag(%+v) err = %v, want ErrDragUnsupported", env, err)
		}
	}

	// Disabled target ignores enter/move/drop but still delivers leave.
	h.tree.SetEnvironment(Environment{OS: OSLinux, Idiom: IdiomDesktop, CanStartDrag: true})
	disabled.Set(true)
	h.commit()
	events = nil
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDragEnter, ID: dst.id, Text: "app.tab"})
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDragMove, ID: dst.id, Text: "app.tab"})
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDrop, ID: dst.id, Text: "app.tab", Data: ext})
	h.tree.Dispatch(driver.Event{Kind: driver.EventValueDragLeave, ID: dst.id, Text: "app.tab"})
	if !slices.Equal(events, []string{"leave:app.tab"}) {
		t.Fatalf("disabled events = %v, want [leave:app.tab]", events)
	}
}
