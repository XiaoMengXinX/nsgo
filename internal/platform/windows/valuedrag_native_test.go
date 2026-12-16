//go:build windows

package windows

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// TestWindowsOLEValueDragSameAndCrossWindowNative exercises real native
// Windows HWNDs, RegisterDragDrop, IDataObject, IDropSource, IDropTarget, and
// IDragSourceHelper across:
//  1. Same-window drop where the drop deletes the source view (verifying
//     synchronous in-process enter/move/drop payload, no synthetic
//     EventMouseUp(Clicks == 0), and single OnEnd(DragMoved, DragEndCompleted)).
//  2. Cross-window drop from Window 1 into Window 2 deleting the source view.
//  3. Drop outside / on non-accepting area mapping to DragEndNoTarget.
//  4. Escape key cancellation mapping to DragEndCancelled.
//  5. Programmatic DragSession.Cancel mid-drag leaving the hovered target and
//     reporting DragEndCancelled.
//  6. Cross-process framed dev.nsgo.drag-value drop (SessionID == 0, Value == nil).
//  7. Coexistence with OnFileDrop on the same window.
func TestWindowsOLEValueDragSameAndCrossWindowNative(t *testing.T) {
	if testing.Short() {
		t.Skip("opens two native windows")
	}

	type tabValue struct{ ID string }
	iconPix := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			iconPix.SetRGBA(x, y, color.RGBA{R: 0x22, G: 0x77, B: 0xdd, A: 0xff})
		}
	}

	var mu sync.Mutex
	var events []string
	var enterData [][]byte
	var enterValues []any
	var dropped []core.ValueDropEvent
	var ended []desktop.DragResult
	var fileDrops [][]string
	var syntheticMouseUps int
	var canStartW1, canStartW2 bool
	var activeSess *desktop.DragSession
	var win1Scope *core.Scope
	var showSrc *core.Signal[bool]
	var deleteOnDrop bool

	reset := func(del bool) {
		mu.Lock()
		events = nil
		enterData = nil
		enterValues = nil
		dropped = nil
		ended = nil
		fileDrops = nil
		syntheticMouseUps = 0
		activeSess = nil
		deleteOnDrop = del
		mu.Unlock()
	}

	ready := make(chan struct{}, 2)
	title1 := "nsgo-ole-valuedrag-w1"
	title2 := "nsgo-ole-valuedrag-w2"

	app := core.AppRoot(func(cx *core.Scope) {
		cx.SetShutdownMode(core.ShutdownOnExplicit)
		cx.OpenWindow(core.WindowOptions{Title: title1, Width: 260, Height: 260}, func(cx *core.Scope) core.Node {
			win1Scope = cx
			showSrc = core.NewSignal(cx, true)
			mu.Lock()
			canStartW1 = desktop.CanStartDrag(cx)
			mu.Unlock()
			ready <- struct{}{}
			return core.View{
				Style: core.Style{Width: driver.Pt(260), Height: driver.Pt(260), Padding: core.All(10), Gap: 8, Background: driver.RGB(0xffffff)},
				Children: []core.Node{
					core.Show{When: showSrc.Get, Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID:      "src",
							Style:       core.Style{Width: driver.Pt(240), Height: driver.Pt(60), Background: driver.RGB(0x3366cc)},
							OnMouseDown: func(core.MouseButtonEvent) {},
							OnMouseUp: func(e core.MouseButtonEvent) {
								if e.Clicks == 0 {
									mu.Lock()
									syntheticMouseUps++
									mu.Unlock()
								}
							},
						}
					}},
					core.View{
						TestID: "same-dst",
						Style:  core.Style{Width: driver.Pt(240), Height: driver.Pt(70), Background: driver.RGB(0x44aa66)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: desktop.DragActionMove,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "w1:enter")
								enterData = append(enterData, bytes.Clone(e.Data))
								enterValues = append(enterValues, e.Value)
								mu.Unlock()
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								mu.Lock()
								if len(events) == 0 || events[len(events)-1] != "w1:move" {
									events = append(events, "w1:move")
								}
								mu.Unlock()
							},
							OnValueDragLeave: func(core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "w1:leave")
								mu.Unlock()
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "w1:drop")
								dropped = append(dropped, e)
								del := deleteOnDrop
								mu.Unlock()
								if del {
									showSrc.Set(false)
								}
							},
						},
					},
					core.View{
						TestID: "file-dst",
						Style:  core.Style{Width: driver.Pt(240), Height: driver.Pt(70), Background: driver.RGB(0xddaa33)},
						OnFileDrop: func(uris []string) {
							mu.Lock()
							fileDrops = append(fileDrops, slices.Clone(uris))
							mu.Unlock()
						},
					},
				},
			}
		})
		cx.OpenWindow(core.WindowOptions{Title: title2, Width: 260, Height: 220}, func(cx *core.Scope) core.Node {
			mu.Lock()
			canStartW2 = desktop.CanStartDrag(cx)
			mu.Unlock()
			ready <- struct{}{}
			return core.View{
				Style: core.Style{Width: driver.Pt(260), Height: driver.Pt(220), Padding: core.All(10), Gap: 8, Background: driver.RGB(0xf4f4f4)},
				Children: []core.Node{
					core.View{
						TestID: "w2-dst",
						Style:  core.Style{Width: driver.Pt(240), Height: driver.Pt(90), Background: driver.RGB(0x228855)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: desktop.DragActionMove | desktop.DragActionCopy,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "w2:enter")
								enterData = append(enterData, bytes.Clone(e.Data))
								enterValues = append(enterValues, e.Value)
								mu.Unlock()
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								mu.Lock()
								if len(events) == 0 || events[len(events)-1] != "w2:move" {
									events = append(events, "w2:move")
								}
								mu.Unlock()
							},
							OnValueDragLeave: func(core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "w2:leave")
								mu.Unlock()
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "w2:drop")
								dropped = append(dropped, e)
								del := deleteOnDrop
								mu.Unlock()
								if del {
									showSrc.Set(false)
								}
							},
						},
					},
					core.View{
						TestID: "w2-reject",
						Style:  core.Style{Width: driver.Pt(240), Height: driver.Pt(90), Background: driver.RGB(0xcc5555)},
						Desktop: core.DesktopViewProps{
							DropValueTypes: []string{"other.kind"},
							OnValueDrop: func(core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "w2:unexpected-drop")
								mu.Unlock()
							},
						},
					},
				},
			}
		})
	})

	root := startAppWith(t, app, Options{Title: "nsgo-ole-valuedrag-host", Width: 200, Height: 100, Hidden: true})
	for range 2 {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for windows to render")
		}
	}

	find := func(title string) uintptr {
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if hwnd, _, _ := findWindowW.Call(0, uintptr(unsafe.Pointer(wide(title)))); hwnd != 0 {
				return hwnd
			}
			if time.Now().After(deadline) {
				t.Fatalf("no window titled %q", title)
			}
		}
	}
	hwnd1 := find(title1)
	hwnd2 := find(title2)
	_ = root

	mu.Lock()
	if !canStartW1 || !canStartW2 {
		t.Fatalf("CanStartDrag = (%v, %v), want (true, true)", canStartW1, canStartW2)
	}
	mu.Unlock()

	// Wait until both windows have registered their OLE IDropTarget.
	waitDrop := func(hwnd uintptr) {
		deadline := time.Now().Add(5 * time.Second)
		for {
			var ok bool
			onMain(t, hwnd, func(w *window) { ok = w.drop != nil })
			if ok {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("window %#x did not register IDropTarget", hwnd)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitDrop(hwnd1)
	waitDrop(hwnd2)

	screenPt := func(hwnd uintptr, x, y float64) point {
		var pt point
		onMain(t, hwnd, func(w *window) {
			pt = point{X: w.px(driver.Points(x)), Y: w.px(driver.Points(y))}
			clientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
		})
		return pt
	}

	const (
		oleDragEnter = 3
		oleDragOver  = 4
		oleDragLeave = 5
		oleDrop      = 6
	)

	callTarget := func(hwnd uintptr, method int, dataPtr uintptr, at point, effectIn uint32) uint32 {
		eff := effectIn
		w := windows[hwnd]
		if w == nil || w.drop == nil {
			t.Fatalf("window %#x has no registered dropTarget", hwnd)
		}
		o := (*comObject)(unsafe.Pointer(w.drop))
		switch method {
		case oleDragEnter, oleDrop:
			args := []uintptr{dataPtr, 0}
			args = append(args, pointArgs(at.X, at.Y)...)
			args = append(args, uintptr(unsafe.Pointer(&eff)))
			o.call(method, args...)
		case oleDragOver:
			args := []uintptr{0}
			args = append(args, pointArgs(at.X, at.Y)...)
			args = append(args, uintptr(unsafe.Pointer(&eff)))
			o.call(method, args...)
		case oleDragLeave:
			o.call(method)
		}
		return eff
	}

	waitEnded := func() desktop.DragResult {
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			n := len(ended)
			var res desktop.DragResult
			if n > 0 {
				res = ended[0]
			}
			mu.Unlock()
			if n > 0 {
				return res
			}
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for DragSession.OnEnd")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	startDragFromWin1 := func(id string, actions desktop.DragActions) {
		win1Scope.Post(func() {
			showSrc.Set(true)
		})
		time.Sleep(40 * time.Millisecond)
		// Press left mouse button on src view before starting drag to verify
		// no synthetic EventMouseUp(Clicks == 0) leaks on handoff.
		onMain(t, hwnd1, func(w *window) {
			w.mouseButtonDown(driver.MouseButtonLeft, driver.Point{X: 40, Y: 30}, 1)
		})
		win1Scope.Post(func() {
			sess, err := desktop.StartDrag(win1Scope, desktop.DragOptions{
				Type:    "term.tab",
				Data:    []byte(id),
				Value:   tabValue{ID: id},
				Actions: actions,
				Image:   core.ImageSource{Pixels: iconPix},
				Hotspot: core.Point{X: 8, Y: 8},
				OnEnd: func(r desktop.DragResult) {
					mu.Lock()
					ended = append(ended, r)
					mu.Unlock()
				},
			})
			if err != nil {
				t.Errorf("StartDrag(%s) failed: %v", id, err)
				return
			}
			mu.Lock()
			activeSess = sess
			mu.Unlock()
		})
	}

	origDoDrag := callDoDragDrop
	defer func() { callDoDragDrop = origDoDrag }()

	// 1. Same-window drop deleting source view.
	reset(true)
	samePt1 := screenPt(hwnd1, 60, 100)
	samePt2 := screenPt(hwnd1, 80, 110)
	callDoDragDrop = func(dataObj *valueDataObject, dropSrc *valueDropSource, allowed uint32, effect *uint32) uintptr {
		dataPtr := uintptr(unsafe.Pointer(dataObj))
		eff := callTarget(hwnd1, oleDragEnter, dataPtr, samePt1, allowed)
		if eff != oleDropEffectMove {
			t.Errorf("same-window DragEnter effect = %#x, want MOVE", eff)
		}
		eff = callTarget(hwnd1, oleDragOver, 0, samePt2, allowed)
		if eff != oleDropEffectMove {
			t.Errorf("same-window DragOver effect = %#x, want MOVE", eff)
		}
		if hr := valueDropSourceQueryContinueDrag(dropSrc, 0, 0); hr != oleDragDropSDrop {
			t.Errorf("QueryContinueDrag(release) = %#x, want DRAGDROP_S_DROP", hr)
		}
		eff = callTarget(hwnd1, oleDrop, dataPtr, samePt2, allowed)
		*effect = eff
		return oleDragDropSDrop
	}
	startDragFromWin1("tab-same", desktop.DragActionMove)
	res := waitEnded()
	time.Sleep(60 * time.Millisecond)

	mu.Lock()
	if len(ended) != 1 || res != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("same-window ended = %+v, want single DragMoved/DragEndCompleted", ended)
	}
	if syntheticMouseUps != 0 {
		t.Fatalf("syntheticMouseUps = %d, want 0", syntheticMouseUps)
	}
	if !slices.Equal(events, []string{"w1:enter", "w1:move", "w1:drop", "w1:leave"}) {
		t.Fatalf("same-window events = %v", events)
	}
	if len(enterData) != 1 || !bytes.Equal(enterData[0], []byte("tab-same")) || enterValues[0] != (tabValue{ID: "tab-same"}) {
		t.Fatalf("same-window enter payload = (%q, %#v)", enterData, enterValues)
	}
	if len(dropped) != 1 || dropped[0].SessionID == 0 || !bytes.Equal(dropped[0].Data, []byte("tab-same")) || dropped[0].Value != (tabValue{ID: "tab-same"}) {
		t.Fatalf("same-window drop = %+v", dropped)
	}
	mu.Unlock()

	// 2. Cross-window drop (Window 1 -> Window 2) deleting source view.
	reset(true)
	w2Pt1 := screenPt(hwnd2, 60, 45)
	w2Pt2 := screenPt(hwnd2, 90, 55)
	callDoDragDrop = func(dataObj *valueDataObject, dropSrc *valueDropSource, allowed uint32, effect *uint32) uintptr {
		dataPtr := uintptr(unsafe.Pointer(dataObj))
		eff := callTarget(hwnd2, oleDragEnter, dataPtr, w2Pt1, allowed)
		if eff != oleDropEffectMove {
			t.Errorf("cross-window DragEnter effect = %#x, want MOVE", eff)
		}
		callTarget(hwnd2, oleDragOver, 0, w2Pt2, allowed)
		valueDropSourceQueryContinueDrag(dropSrc, 0, 0)
		eff = callTarget(hwnd2, oleDrop, dataPtr, w2Pt2, allowed)
		*effect = eff
		return oleDragDropSDrop
	}
	startDragFromWin1("tab-cross", desktop.DragActionMove)
	res = waitEnded()
	time.Sleep(60 * time.Millisecond)

	mu.Lock()
	if len(ended) != 1 || res != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("cross-window ended = %+v, want single DragMoved/DragEndCompleted", ended)
	}
	if !slices.Equal(events, []string{"w2:enter", "w2:move", "w2:drop", "w2:leave"}) {
		t.Fatalf("cross-window events = %v", events)
	}
	if len(dropped) != 1 || dropped[0].SessionID == 0 || dropped[0].Value != (tabValue{ID: "tab-cross"}) {
		t.Fatalf("cross-window drop = %+v", dropped)
	}
	mu.Unlock()

	// 3. Cross-window drop on incompatible target -> DragEndNoTarget.
	reset(false)
	rejectPt := screenPt(hwnd2, 60, 150)
	callDoDragDrop = func(dataObj *valueDataObject, dropSrc *valueDropSource, allowed uint32, effect *uint32) uintptr {
		eff := callTarget(hwnd2, oleDragEnter, uintptr(unsafe.Pointer(dataObj)), rejectPt, allowed)
		if eff != oleDropEffectNone {
			t.Errorf("incompatible target DragEnter effect = %#x, want NONE", eff)
		}
		valueDropSourceQueryContinueDrag(dropSrc, 0, 0) // release button -> sets buttonReleased
		callTarget(hwnd2, oleDragLeave, 0, rejectPt, allowed)
		*effect = oleDropEffectNone
		return oleDragDropSCancel // OLE returns DRAGDROP_S_CANCEL when released over DROPEFFECT_NONE
	}
	startDragFromWin1("tab-notarget", desktop.DragActionMove)
	res = waitEnded()
	if res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) {
		t.Fatalf("drop-outside ended = %+v, want DragCancelled/DragEndNoTarget", res)
	}

	// 4. Escape key cancellation -> DragEndCancelled (distinct from DragEndNoTarget).
	reset(false)
	callDoDragDrop = func(dataObj *valueDataObject, dropSrc *valueDropSource, allowed uint32, effect *uint32) uintptr {
		callTarget(hwnd2, oleDragEnter, uintptr(unsafe.Pointer(dataObj)), w2Pt1, allowed)
		if hr := valueDropSourceQueryContinueDrag(dropSrc, 1, oleMKLeftButton); hr != oleDragDropSCancel {
			t.Errorf("QueryContinueDrag(Escape) = %#x, want DRAGDROP_S_CANCEL", hr)
		}
		callTarget(hwnd2, oleDragLeave, 0, w2Pt1, allowed)
		*effect = oleDropEffectNone
		return oleDragDropSCancel
	}
	startDragFromWin1("tab-escape", desktop.DragActionMove)
	res = waitEnded()
	if res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled}) {
		t.Fatalf("escape ended = %+v, want DragCancelled/DragEndCancelled", res)
	}

	// 5. Programmatic Session.Cancel() mid-drag leaves hovered target and ends as DragEndCancelled.
	reset(false)
	callDoDragDrop = func(dataObj *valueDataObject, dropSrc *valueDropSource, allowed uint32, effect *uint32) uintptr {
		callTarget(hwnd2, oleDragEnter, uintptr(unsafe.Pointer(dataObj)), w2Pt1, allowed)
		mu.Lock()
		sess := activeSess
		mu.Unlock()
		if sess != nil {
			win1Scope.Post(func() { sess.Cancel() })
		}
		// Pump messages briefly on the UI thread until ItemCancelDrag applies.
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var m msg
			for {
				if r, _, _ := peekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1 /* PM_REMOVE */); r == 0 {
					break
				}
				translateMessage.Call(uintptr(unsafe.Pointer(&m)))
				dispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			}
			if valueDropSourceQueryContinueDrag(dropSrc, 0, oleMKLeftButton) == oleDragDropSCancel {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		*effect = oleDropEffectNone
		return oleDragDropSCancel
	}
	startDragFromWin1("tab-cancel", desktop.DragActionMove)
	res = waitEnded()
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	if len(ended) != 1 || res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled}) {
		t.Fatalf("Session.Cancel ended = %+v, want single DragCancelled/DragEndCancelled", ended)
	}
	if !slices.Equal(events, []string{"w2:enter", "w2:leave"}) {
		t.Fatalf("Session.Cancel events = %v, want [w2:enter w2:leave]", events)
	}
	mu.Unlock()

	// 6. Cross-process framed dev.nsgo.drag-value drop (no session format -> SessionID == 0, Value == nil).
	reset(false)
	vf := valueDragFormat()
	crossRaw := driver.EncodeDragValuePayload(driver.DragValue{Type: "term.tab", Data: []byte("remote-payload")})
	crossData := newValueDataObject(vf, 0, crossRaw, nil)
	defer crossData.release()
	onMain(t, hwnd2, func(w *window) {
		eff := callTarget(hwnd2, oleDragEnter, uintptr(unsafe.Pointer(crossData)), w2Pt1, oleDropEffectCopy)
		if eff != oleDropEffectCopy {
			t.Errorf("cross-process DragEnter effect = %#x, want COPY", eff)
		}
		eff = callTarget(hwnd2, oleDrop, uintptr(unsafe.Pointer(crossData)), w2Pt1, oleDropEffectCopy)
		if eff != oleDropEffectCopy {
			t.Errorf("cross-process Drop effect = %#x, want COPY", eff)
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(dropped)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for cross-process drop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if len(enterData) != 1 || enterData[0] != nil || enterValues[0] != nil {
		t.Fatalf("cross-process enter should have nil Data/Value, got (%v, %#v)", enterData, enterValues)
	}
	if len(dropped) != 1 || dropped[0].SessionID != 0 || dropped[0].Value != nil || !bytes.Equal(dropped[0].Data, []byte("remote-payload")) || dropped[0].Operation != desktop.DragCopied {
		t.Fatalf("cross-process drop = %+v", dropped)
	}
	mu.Unlock()

	// 7. Coexistence with OnFileDrop on Window 1.
	filePt := screenPt(hwnd1, 60, 190)
	fData := &fakeData{vtbl: &fakeDataVtbl, files: []string{`C:\nsgo\hello.txt`}}
	onMain(t, hwnd1, func(w *window) {
		eff := callTarget(hwnd1, oleDragEnter, uintptr(unsafe.Pointer(fData)), filePt, oleDropEffectCopy)
		if eff != oleDropEffectCopy {
			t.Errorf("file-drop coexistence DragEnter effect = %#x, want COPY", eff)
		}
		eff = callTarget(hwnd1, oleDrop, uintptr(unsafe.Pointer(fData)), filePt, oleDropEffectCopy)
		if eff != oleDropEffectCopy {
			t.Errorf("file-drop coexistence Drop effect = %#x, want COPY", eff)
		}
	})
	deadline = time.Now().Add(3 * time.Second)
	for {
		mu.Lock()
		n := len(fileDrops)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for OnFileDrop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	if !slices.Equal(fileDrops[0], []string{"file:///C:/nsgo/hello.txt"}) {
		t.Fatalf("fileDrops = %v, want [file:///C:/nsgo/hello.txt]", fileDrops)
	}
	mu.Unlock()
}

// TestWindowsOLELiveDoDragDropNative runs real ole32!DoDragDrop sessions with
// injected OS pointer/keyboard input on an interactive Windows desktop when
// NSGO_LIVE_DRAG=1 is set, covering:
//  1. Drop onto target deleting source view -> DragMoved / DragEndCompleted.
//  2. Release outside any target -> DragCancelled / DragEndNoTarget.
//  3. Escape key press mid-drag -> DragCancelled / DragEndCancelled.
//  4. Programmatic Session.Cancel() mid-drag -> DragCancelled / DragEndCancelled.
func TestWindowsOLELiveDoDragDropNative(t *testing.T) {
	if os.Getenv("NSGO_LIVE_DRAG") != "1" {
		t.Skip("set NSGO_LIVE_DRAG=1 in an interactive Windows desktop session")
	}

	keybdEvent := user32.NewProc("keybd_event")
	const (
		leftDown = 0x0002
		leftUp   = 0x0004
		keyUp    = 0x0002
	)
	var mu sync.Mutex
	var dropped []core.ValueDropEvent
	var ended []desktop.DragResult
	var syntheticMouseUps int
	var activeSess *desktop.DragSession
	var appScope *core.Scope
	var showSrc *core.Signal[bool]
	var pressAt core.Point
	var pressed, started bool

	reset := func() {
		mu.Lock()
		dropped = nil
		ended = nil
		syntheticMouseUps = 0
		activeSess = nil
		pressed = false
		started = false
		mu.Unlock()
	}

	title := "nsgo-live-ole-drag"
	app := func(cx *core.Scope) core.Node {
		appScope = cx
		showSrc = core.NewSignal(cx, true)
		return core.View{
			Style: core.Style{Width: driver.Pt(260), Height: driver.Pt(220), Padding: core.All(10), Gap: 10, Background: driver.RGB(0xffffff)},
			Children: []core.Node{
				core.Show{When: showSrc.Get, Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: driver.Pt(240), Height: driver.Pt(80), Background: driver.RGB(0x3366cc)},
						OnMouseDown: func(e core.MouseButtonEvent) {
							if e.Button == core.MouseButtonLeft {
								mu.Lock()
								pressed = true
								started = false
								pressAt = e.PagePosition
								mu.Unlock()
							}
						},
						OnMouseUp: func(e core.MouseButtonEvent) {
							if e.Clicks == 0 {
								mu.Lock()
								syntheticMouseUps++
								mu.Unlock()
							}
						},
						OnMouseMove: func(e core.MouseEvent) {
							mu.Lock()
							goDrag := pressed && !started && (e.PagePosition.Y-pressAt.Y >= 8 || e.PagePosition.X-pressAt.X >= 8)
							if goDrag {
								started = true
								pressed = false
							}
							mu.Unlock()
							if !goDrag {
								return
							}
							sess, _ := desktop.StartDrag(cx, desktop.DragOptions{
								Type:    "live.tab",
								Data:    []byte("live-1"),
								Value:   "live-1",
								Actions: desktop.DragActionMove,
								OnEnd: func(r desktop.DragResult) {
									mu.Lock()
									ended = append(ended, r)
									mu.Unlock()
								},
							})
							mu.Lock()
							activeSess = sess
							mu.Unlock()
						},
					}
				}},
				core.View{
					Style: core.Style{Width: driver.Pt(240), Height: driver.Pt(90), Background: driver.RGB(0x44aa66)},
					Desktop: core.DesktopViewProps{
						DropValueTypes:   []string{"live.tab"},
						DropValueActions: desktop.DragActionMove,
						OnValueDrop: func(e core.ValueDropEvent) {
							mu.Lock()
							dropped = append(dropped, e)
							mu.Unlock()
							showSrc.Set(false)
						},
					},
				},
			},
		}
	}

	hwnd := startApp(t, title, app, 260, 220)
	if _, ok := waitForPixel(t, hwnd, 30, 30, 0x3366cc, 5*time.Second); !ok {
		t.Skip("window is not visible on screen: run in an interactive desktop session")
	}
	var scale float64
	onMain(t, hwnd, func(w *window) {
		setForegroundWindow.Call(hwnd)
		scale = w.scale
	})
	time.Sleep(100 * time.Millisecond)

	toScreen := func(x, y float64) (int32, int32) {
		pt := point{X: int32(x * scale), Y: int32(y * scale)}
		clientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
		return pt.X, pt.Y
	}
	beginDrag := func() {
		reset()
		appScope.Post(func() { showSrc.Set(true) })
		time.Sleep(60 * time.Millisecond)
		sx, sy := toScreen(80, 40)
		setCursorPos.Call(uintptr(sx), uintptr(sy))
		time.Sleep(40 * time.Millisecond)
		mouseEvent.Call(leftDown, 0, 0, 0, 0)
		time.Sleep(40 * time.Millisecond)
		for i := 1; i <= 4; i++ {
			mx, my := toScreen(80, 40+float64(i)*5)
			setCursorPos.Call(uintptr(mx), uintptr(my))
			time.Sleep(30 * time.Millisecond)
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			ok := activeSess != nil
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("drag session did not start")
	}
	waitEnd := func(label string) desktop.DragResult {
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			n := len(ended)
			var res desktop.DragResult
			if n > 0 {
				res = ended[0]
			}
			mu.Unlock()
			if n > 0 {
				return res
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s timed out waiting for OnEnd", label)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	defer mouseEvent.Call(leftUp, 0, 0, 0, 0)

	// 1. Live drop onto target deleting source view.
	beginDrag()
	for i := 1; i <= 8; i++ {
		mx, my := toScreen(80, 60+float64(i)*12)
		setCursorPos.Call(uintptr(mx), uintptr(my))
		time.Sleep(30 * time.Millisecond)
	}
	mouseEvent.Call(leftUp, 0, 0, 0, 0)
	res := waitEnd("live drop")
	mu.Lock()
	if len(dropped) != 1 || !strings.EqualFold(dropped[0].Type, "live.tab") || string(dropped[0].Data) != "live-1" || dropped[0].Value != "live-1" {
		t.Fatalf("live drop = %+v", dropped)
	}
	if len(ended) != 1 || res != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("live drop ended = %+v, want DragMoved/DragEndCompleted", ended)
	}
	if syntheticMouseUps != 0 {
		t.Fatalf("live drop syntheticMouseUps = %d, want 0", syntheticMouseUps)
	}
	mu.Unlock()

	// 2. Live release outside any target -> DragEndNoTarget.
	beginDrag()
	ox, oy := toScreen(80, 40) // over source view (not a drop target)
	setCursorPos.Call(uintptr(ox), uintptr(oy))
	time.Sleep(50 * time.Millisecond)
	mouseEvent.Call(leftUp, 0, 0, 0, 0)
	res = waitEnd("live no-target")
	if res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) {
		t.Fatalf("live no-target ended = %+v, want DragCancelled/DragEndNoTarget", res)
	}

	// 3. Live Escape key mid-drag -> DragEndCancelled.
	beginDrag()
	tx, ty := toScreen(80, 150) // over accepting target
	setCursorPos.Call(uintptr(tx), uintptr(ty))
	time.Sleep(50 * time.Millisecond)
	keybdEvent.Call(vkEscape, 0, 0, 0)
	time.Sleep(30 * time.Millisecond)
	keybdEvent.Call(vkEscape, 0, keyUp, 0)
	res = waitEnd("live escape")
	mouseEvent.Call(leftUp, 0, 0, 0, 0)
	time.Sleep(40 * time.Millisecond)
	if res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled}) {
		t.Fatalf("live escape ended = %+v, want DragCancelled/DragEndCancelled", res)
	}

	// 4. Live programmatic Session.Cancel() while pointer is stationary -> DragEndCancelled.
	beginDrag()
	setCursorPos.Call(uintptr(tx), uintptr(ty))
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	sess := activeSess
	mu.Unlock()
	appScope.Post(func() { sess.Cancel() })
	res = waitEnd("live programmatic cancel")
	mouseEvent.Call(leftUp, 0, 0, 0, 0)
	time.Sleep(40 * time.Millisecond)
	if res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled}) {
		t.Fatalf("live cancel ended = %+v, want DragCancelled/DragEndCancelled", res)
	}
}
