//go:build windows

package windows

import (
	"bytes"
	"encoding/binary"
	"os"
	"slices"
	"sync"
	"testing"
	"unsafe"
	"weak"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
)

func valueDataPinCount() int {
	valueDataObjectsMu.Lock()
	defer valueDataObjectsMu.Unlock()
	return len(valueDataObjects)
}

func valueDropSourcePinCount() int {
	valueDropSourcesMu.Lock()
	defer valueDropSourcesMu.Unlock()
	return len(valueDropSources)
}

func formatEnumPinCount() int {
	formatEnumsMu.Lock()
	defer formatEnumsMu.Unlock()
	return len(formatEnums)
}

func TestValueDataObjectRoundTripEnumSetDataAndPinning(t *testing.T) {
	vf := valueDragFormat()
	sf := valueDragSessionFormat()
	if vf == 0 || sf == 0 {
		t.Fatalf("clipboard format registration failed: vf=%d sf=%d", vf, sf)
	}

	// Verify exact byte preservation across empty, odd and medium payload sizes.
	for _, payload := range [][]byte{nil, []byte("a"), []byte("tab-123"), []byte("thirteenbytes"), bytes.Repeat([]byte{0x5a}, 257)} {
		want := driver.DragValue{Type: "term.tab", Data: payload}
		raw := driver.EncodeDragValuePayload(want)
		sessRaw := encodeWinDragSession(uint64(os.Getpid()), 77)
		d := newValueDataObject(vf, sf, raw, sessRaw)
		obj := (*comObject)(unsafe.Pointer(d))

		// QueryGetData succeeds for value and session formats, rejects unknown format.
		fVal := formatEtc{format: vf, aspect: dvAspectContent, index: -1, tymed: tymedHGlobal}
		if hr := obj.call(dataQueryGetData, uintptr(unsafe.Pointer(&fVal))); hr != sOK {
			d.release()
			t.Fatalf("QueryGetData(value) = %#x, want S_OK", hr)
		}
		fUnknown := formatEtc{format: cfHDrop, aspect: dvAspectContent, index: -1, tymed: tymedHGlobal}
		if hr := obj.call(dataQueryGetData, uintptr(unsafe.Pointer(&fUnknown))); hr != oleDvEFormatEtc {
			d.release()
			t.Fatalf("QueryGetData(CF_HDROP) = %#x, want DV_E_FORMATETC", hr)
		}

		// Read back framed payload through HGLOBAL and verify exact decoding.
		gotRaw, ok := readDataObjectHGlobal(obj, vf, maxWinValueDropBytes)
		if !ok {
			d.release()
			t.Fatalf("readDataObjectHGlobal failed for payload len %d", len(payload))
		}
		got, decOK := driver.DecodeDragValuePayload(gotRaw)
		if !decOK || !got.Equal(want) {
			d.release()
			t.Fatalf("round-trip payload len %d = (%+v, %v), want %+v", len(payload), got, decOK, want)
		}

		// Read back in-process session identity format.
		gotSessRaw, ok := readDataObjectHGlobal(obj, sf, 64)
		if !ok {
			d.release()
			t.Fatal("readDataObjectHGlobal(session) failed")
		}
		pid, sid, decOK := decodeWinDragSession(gotSessRaw)
		if !decOK || pid != uint64(os.Getpid()) || sid != 77 {
			d.release()
			t.Fatalf("session format = (%d, %d, %v)", pid, sid, decOK)
		}
		d.release()
	}

	// Test SetData (e.g. Performed DropEffect), EnumFormatEtc, and COM pinning across GC.
	var wpData weak.Pointer[valueDataObject]
	var wpEnum weak.Pointer[formatEnum]
	func() {
		raw := driver.EncodeDragValuePayload(driver.DragValue{Type: "app.item", Data: []byte("hello")})
		d := newValueDataObject(vf, sf, raw, encodeWinDragSession(uint64(os.Getpid()), 11))
		wpData = weak.Make(d)
		obj := (*comObject)(unsafe.Pointer(d))

		// SetData with fRelease=1 (Performed DropEffect = MOVE).
		perfFmt, err := clipboardFormatID("Performed DropEffect")
		if err != nil {
			t.Fatalf("clipboardFormatID(Performed DropEffect): %v", err)
		}
		var effBytes [4]byte
		binary.LittleEndian.PutUint32(effBytes[:], oleDropEffectMove)
		h := allocHGlobalBytes(effBytes[:])
		if h == 0 {
			t.Fatal("allocHGlobalBytes failed")
		}
		fPerf := formatEtc{format: uint16(perfFmt), aspect: dvAspectContent, index: -1, tymed: tymedHGlobal}
		mPerf := stgMedium{tymed: tymedHGlobal, handle: h}
		if hr := obj.call(7 /* SetData */, uintptr(unsafe.Pointer(&fPerf)), uintptr(unsafe.Pointer(&mPerf)), 1); hr != sOK {
			t.Fatalf("SetData = %#x, want S_OK", hr)
		}
		if got := performedDropEffect(obj); got != oleDropEffectMove {
			t.Fatalf("performedDropEffect = %#x, want MOVE", got)
		}

		// EnumFormatEtc(DATADIR_GET) lists valueFmt, sessionFmt, and perfFmt.
		var enumPtr unsafe.Pointer
		if hr := obj.call(8 /* EnumFormatEtc */, oleDataDirGet, uintptr(unsafe.Pointer(&enumPtr))); hr != sOK || enumPtr == nil {
			t.Fatalf("EnumFormatEtc = (%#x, %v)", hr, enumPtr)
		}
		enum := (*formatEnum)(enumPtr)
		wpEnum = weak.Make(enum)
		enumObj := (*comObject)(enumPtr)
		var gotFmts [4]formatEtc
		var fetched uint32
		if hr := enumObj.call(3 /* Next */, 4, uintptr(unsafe.Pointer(&gotFmts[0])), uintptr(unsafe.Pointer(&fetched))); hr != sFalse || fetched != 3 {
			t.Fatalf("EnumFormatEtc.Next = (%#x, fetched=%d), want (S_FALSE, 3)", hr, fetched)
		}
		if gotFmts[0].format != vf || gotFmts[1].format != sf || gotFmts[2].format != uint16(perfFmt) {
			t.Fatalf("enumerated formats = [%d, %d, %d], want [%d, %d, %d]",
				gotFmts[0].format, gotFmts[1].format, gotFmts[2].format, vf, sf, uint16(perfFmt))
		}
		enumObj.call(5 /* Reset */)
		var one formatEtc
		if hr := enumObj.call(3 /* Next */, 1, uintptr(unsafe.Pointer(&one)), 0); hr != sOK || one.format != vf {
			t.Fatalf("Reset+Next(1) = (%#x, fmt=%d)", hr, one.format)
		}

		// Keep COM ref on data object via QueryInterface, drop Go ref, and release enum.
		var qiOut unsafe.Pointer
		if hr := valueDataQueryInterface(d, &iidDataObject, &qiOut); hr != sOK || qiOut == nil {
			t.Fatalf("QI(IDataObject) = (%#x, %v)", hr, qiOut)
		}
		d.release()       // refs: 2 -> 1
		enumObj.release() // refs: 1 -> 0
	}()

	churnAndGC()
	if got := formatEnumPinCount(); got != 0 {
		t.Fatalf("formatEnums leaked %d entries", got)
	}
	if wpEnum.Value() != nil {
		t.Fatal("formatEnum remained reachable after Release")
	}
	if got := valueDataPinCount(); got != 1 {
		t.Fatalf("valueDataObjects pin count = %d while COM ref held, want 1", got)
	}
	if d := wpData.Value(); d == nil {
		t.Fatal("valueDataObject collected while COM refcount > 0")
	} else {
		d.release()
	}
	if got := valueDataPinCount(); got != 0 {
		t.Fatalf("valueDataObjects leaked %d entries after final Release", got)
	}
	churnAndGC()
	if wpData.Value() != nil {
		t.Fatal("valueDataObject remained reachable after final Release")
	}
}

func TestValueDropSourceCOMAndPinning(t *testing.T) {
	sess := &winDragSession{sessionID: 55, dragButton: oleMKLeftButton}
	var wp weak.Pointer[valueDropSource]
	func() {
		src := newValueDropSource(sess)
		wp = weak.Make(src)
		obj := (*comObject)(unsafe.Pointer(src))

		// GiveFeedback returns DRAGDROP_S_USEDEFAULTCURSORS.
		if hr := obj.call(4 /* GiveFeedback */, oleDropEffectMove); hr != oleDragDropSUseDefaultCursor {
			t.Fatalf("GiveFeedback = %#x, want DRAGDROP_S_USEDEFAULTCURSORS", hr)
		}
		// Holding left button continues drag.
		if hr := obj.call(3 /* QueryContinueDrag */, 0, oleMKLeftButton); hr != sOK {
			t.Fatalf("QueryContinueDrag(held) = %#x, want S_OK", hr)
		}
		// Escape cancels and sets escapePressed.
		if hr := obj.call(3 /* QueryContinueDrag */, 1, oleMKLeftButton); hr != oleDragDropSCancel || !sess.escapePressed {
			t.Fatalf("QueryContinueDrag(escape) = (%#x, esc=%v)", hr, sess.escapePressed)
		}
		// Releasing left button triggers drop and sets buttonReleased.
		sess.escapePressed = false
		if hr := obj.call(3 /* QueryContinueDrag */, 0, 0); hr != oleDragDropSDrop || !sess.buttonReleased {
			t.Fatalf("QueryContinueDrag(release) = (%#x, rel=%v)", hr, sess.buttonReleased)
		}
		// App cancellation returns DRAGDROP_S_CANCEL.
		sess.cancelledByApp = true
		if hr := obj.call(3 /* QueryContinueDrag */, 0, oleMKLeftButton); hr != oleDragDropSCancel {
			t.Fatalf("QueryContinueDrag(cancelledByApp) = %#x, want DRAGDROP_S_CANCEL", hr)
		}

		var out unsafe.Pointer
		if hr := valueDropSourceQueryInterface(src, &iidDropSource, &out); hr != sOK || out == nil {
			t.Fatalf("QI(IDropSource) = (%#x, %v)", hr, out)
		}
		src.release() // refs: 2 -> 1
	}()

	churnAndGC()
	if got := valueDropSourcePinCount(); got != 1 {
		t.Fatalf("valueDropSources pin count = %d while COM ref held, want 1", got)
	}
	if s := wp.Value(); s == nil {
		t.Fatal("valueDropSource collected while COM refcount > 0")
	} else {
		s.release()
	}
	if got := valueDropSourcePinCount(); got != 0 {
		t.Fatalf("valueDropSources leaked %d entries", got)
	}
	churnAndGC()
	if wp.Value() != nil {
		t.Fatal("valueDropSource remained reachable after final Release")
	}
}

func TestWinValueDropDestinationModalDisabledAndActions(t *testing.T) {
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
	acceptingParent := &view{
		id:     4,
		kind:   driver.KindView,
		parent: modal,
		frame:  driver.Bounds{Origin: driver.Point{X: 20, Y: 30}, Size: driver.Size{Width: 160, Height: 100}},
		style:  visible,
		props:  driver.ViewProps{AcceptsValueDrop: true, DropValueActions: driver.DragActionMove},
	}
	otherTypes := []string{"other.type"}
	mismatchedChild := &view{
		id:     5,
		kind:   driver.KindView,
		parent: acceptingParent,
		frame:  driver.Bounds{Origin: driver.Point{X: 0, Y: 0}, Size: driver.Size{Width: 80, Height: 50}},
		style:  visible,
		props:  driver.ViewProps{AcceptsValueDrop: true, DropValueTypes: &otherTypes},
	}
	disabledChild := &view{
		id:     6,
		kind:   driver.KindView,
		parent: acceptingParent,
		frame:  driver.Bounds{Origin: driver.Point{X: 80, Y: 0}, Size: driver.Size{Width: 80, Height: 50}},
		style:  visible,
		props:  driver.ViewProps{AcceptsValueDrop: true, DropValueActions: driver.DragActionMove, Disabled: true},
	}
	acceptingParent.children = []*view{mismatchedChild, disabledChild}
	modal.children = []*view{acceptingParent}
	root.children = []*view{behind, modal}

	w := &window{root: 1, scale: 1, views: []*view{nil, root, behind, modal, acceptingParent, mismatchedChild, disabledChild}}

	// Point outside the modal is blocked even though behind accepts drops.
	if dest, _, _, _ := w.valueDropDestination(driver.Point{X: 20, Y: 20}, "term.tab", driver.DragActionMove); dest != nil {
		t.Fatalf("expected modal to block drop outside modal, got view %d", dest.id)
	}
	// Copy-only drag does not match Move-only target.
	if dest, _, _, _ := w.valueDropDestination(driver.Point{X: 150, Y: 100}, "term.tab", driver.DragActionCopy); dest != nil {
		t.Fatalf("expected Copy drag rejected by Move-only target, got view %d", dest.id)
	}
	// Mismatched type child lets acceptingParent take the drag, with local/modal coordinates.
	dest, act, local, page := w.valueDropDestination(driver.Point{X: 150, Y: 100}, "term.tab", driver.DragActionCopy|driver.DragActionMove)
	if dest != acceptingParent || act != driver.DragActionMove {
		t.Fatalf("dest=%v act=%v, want acceptingParent/Move", dest, act)
	}
	if local != (driver.Point{X: 30, Y: 20}) {
		t.Fatalf("local = %v, want (30, 20)", local)
	}
	if page != (driver.Point{X: 50, Y: 50}) {
		t.Fatalf("page = %v, want (50, 50)", page)
	}
	// Disabled matching child blocks acceptingParent.
	if dest, _, _, _ := w.valueDropDestination(driver.Point{X: 220, Y: 100}, "term.tab", driver.DragActionMove); dest != nil {
		t.Fatalf("expected disabled matching child to block ancestor, got view %d", dest.id)
	}
}

func TestWinDropRegistrationCoexistenceAndValueDropLookup(t *testing.T) {
	origOleInit := callOleInitialize
	origOleUninit := callOleUninitialize
	origReg := callRegisterDragDrop
	origRev := callRevokeDragDrop
	defer func() {
		callOleInitialize = origOleInit
		callOleUninitialize = origOleUninit
		callRegisterDragDrop = origReg
		callRevokeDragDrop = origRev
	}()
	callOleInitialize = func() uintptr { return sOK }
	callOleUninitialize = func() {}
	callRegisterDragDrop = func(_, _ uintptr) uintptr { return sOK }
	callRevokeDragDrop = func(_ uintptr) uintptr { return sOK }

	fileV := &view{id: 1, events: 1 << driver.EventFileDrop}
	valV := &view{id: 2, props: driver.ViewProps{AcceptsValueDrop: true}}
	w := &window{hwnd: 1, scale: 1}

	// Registering only a value-drop view activates IDropTarget.
	w.valueDropProps(valV)
	w.updateDrop()
	if w.drop == nil {
		t.Fatal("expected updateDrop to register IDropTarget for value-drop view")
	}

	// Adding then removing a file-drop view keeps IDropTarget registered.
	w.dropEvents(fileV)
	w.updateDrop()
	fileV.events = 0
	w.dropEvents(fileV)
	w.updateDrop()
	if w.drop == nil {
		t.Fatal("expected IDropTarget to remain registered while valueDrops is non-empty")
	}

	// Removing the last value-drop view revokes IDropTarget cleanly.
	valV.props.AcceptsValueDrop = false
	w.valueDropProps(valV)
	w.updateDrop()
	if w.drop != nil {
		t.Fatal("expected updateDrop to revoke IDropTarget when both drops and valueDrops are empty")
	}
	if got := dropTargetPinCount(); got != 0 {
		t.Fatalf("dropTargets leaked %d entries", got)
	}

	// Verify resolveWinValueDrag: direct pointer, proxied session format, cross-process, and cancelled.
	vf := valueDragFormat()
	sf := valueDragSessionFormat()
	raw := driver.EncodeDragValuePayload(driver.DragValue{Type: "app.tab", Data: []byte("payload-1")})
	sess := &winDragSession{
		sessionID: 501,
		typ:       "app.tab",
		data:      []byte("payload-1"),
		actions:   driver.DragActionMove,
	}
	activeWinDragByID[501] = sess
	defer delete(activeWinDragByID, 501)

	dDirect := newValueDataObject(vf, sf, raw, encodeWinDragSession(uint64(os.Getpid()), 501))
	defer dDirect.release()
	activeWinDragByData[uintptr(unsafe.Pointer(dDirect))] = sess
	defer delete(activeWinDragByData, uintptr(unsafe.Pointer(dDirect)))

	sid, val, offered, inProc, ok := resolveWinValueDrag((*comObject)(unsafe.Pointer(dDirect)), oleDropEffectMove)
	if !ok || !inProc || sid != 501 || val.Type != "app.tab" || !bytes.Equal(val.Data, []byte("payload-1")) || offered != driver.DragActionMove {
		t.Fatalf("direct in-process resolve = (%d, %+v, %v, %v, %v)", sid, val, offered, inProc, ok)
	}

	// Proxied in-process IDataObject (not in activeWinDragByData, but carries our PID + sessionID).
	dProxied := newValueDataObject(vf, sf, raw, encodeWinDragSession(uint64(os.Getpid()), 501))
	defer dProxied.release()
	sid, val, offered, inProc, ok = resolveWinValueDrag((*comObject)(unsafe.Pointer(dProxied)), oleDropEffectMove)
	if !ok || !inProc || sid != 501 || val.Type != "app.tab" || !bytes.Equal(val.Data, []byte("payload-1")) || offered != driver.DragActionMove {
		t.Fatalf("proxied in-process resolve = (%d, %+v, %v, %v, %v)", sid, val, offered, inProc, ok)
	}

	// Cancelled in-process session must be rejected rather than falling back to cross-process.
	sess.cancelledByApp = true
	if _, _, _, _, ok := resolveWinValueDrag((*comObject)(unsafe.Pointer(dProxied)), oleDropEffectMove); ok {
		t.Fatal("expected cancelled in-process session to be rejected")
	}
	sess.cancelledByApp = false

	// Cross-process IDataObject (different PID in session format) decodes framed bytes with SessionID == 0.
	dCross := newValueDataObject(vf, sf, raw, encodeWinDragSession(uint64(os.Getpid())+999, 501))
	defer dCross.release()
	sid, val, offered, inProc, ok = resolveWinValueDrag((*comObject)(unsafe.Pointer(dCross)), oleDropEffectCopy)
	if !ok || inProc || sid != 0 || val.Type != "app.tab" || !bytes.Equal(val.Data, []byte("payload-1")) || offered != driver.DragActionCopy {
		t.Fatalf("cross-process resolve = (%d, %+v, %v, %v, %v)", sid, val, offered, inProc, ok)
	}
}

func TestWinDragSessionSilentInputClearAndSingleEndOnWindowClose(t *testing.T) {
	origOleInit := callOleInitialize
	origOleUninit := callOleUninitialize
	origDoDrag := callDoDragDrop
	defer func() {
		callOleInitialize = origOleInit
		callOleUninitialize = origOleUninit
		callDoDragDrop = origDoDrag
	}()
	callOleInitialize = func() uintptr { return sOK }
	callOleUninitialize = func() {}

	var mu sync.Mutex
	var got []driver.Event
	eng := engine.Start(noopPlatform{}, func(*core.Scope) core.Node { return core.View{} }, engine.Options{
		Event: func(_ uint32, e driver.Event) {
			mu.Lock()
			got = append(got, e)
			mu.Unlock()
		},
	})

	w := &window{
		hwnd:   1,
		scale:  1,
		engine: eng,
		pan:    &pan{v: &view{id: 10}, active: true},
		pressing: &pressing{
			v: &view{id: 10, events: 1 << driver.EventPressUp},
		},
		pressFrom: &view{id: 10},
		mouseHeld: map[driver.MouseButton]heldMouseButton{
			driver.MouseButtonLeft: {id: 10, clicks: 1},
		},
	}
	w.fingers.Down(true, driver.Point{X: 10, Y: 10})

	// Hook DoDragDrop to simulate: window loses focus mid-drag (must NOT emit
	// synthetic EventMouseUp), drop closes the source window, and drag finishes
	// with Move.
	callDoDragDrop = func(dataObj *valueDataObject, dropSrc *valueDropSource, allowed uint32, effect *uint32) uintptr {
		if !hasActiveWinValueDrag() {
			t.Error("expected hasActiveWinValueDrag true during DoDragDrop")
		}
		if allowed != oleDropEffectMove {
			t.Errorf("allowed = %#x, want oleDropEffectMove only", allowed)
		}
		// Focus loss during drag must not synthesize EventMouseUp.
		w.windowFocus(false)
		// Source window destroyed during drop!
		w.destroyed = true
		w.hwnd = 0
		valueDropSourceQueryContinueDrag(dropSrc, 0, 0) // release button
		*effect = oleDropEffectMove
		return oleDragDropSDrop
	}

	w.queueStartDragSession(&driver.DragSessionConfig{
		SessionID: 88,
		Type:      "term.tab",
		Data:      []byte("tab-88"),
		Actions:   driver.DragActionMove,
	})
	if !hasActiveWinValueDrag() {
		t.Fatal("expected hasActiveWinValueDrag true while queued")
	}
	if w.pan != nil || w.pressing != nil || w.pressFrom != nil || len(w.mouseHeld) != 0 {
		t.Fatal("queueStartDragSession did not silently clear in-progress input state")
	}

	// Run queued drag session (and simulate duplicate end attempt).
	w.runPendingDragSessions()
	if hasActiveWinValueDrag() {
		t.Fatal("expected hasActiveWinValueDrag false after drag ended")
	}
	if _, ok := activeWinDragByID[88]; ok {
		t.Fatal("activeWinDragByID leaked ended session")
	}

	eng.Close()

	mu.Lock()
	defer mu.Unlock()
	var ends []driver.DragSessionEnd
	for _, ev := range got {
		switch ev.Kind {
		case driver.EventMouseUp, driver.EventPressUp, driver.EventPan, driver.EventTouch:
			t.Fatalf("unexpected synthetic input event during drag handoff: %+v", ev)
		case driver.EventDragSessionEnd:
			if end, ok := ev.Data.(*driver.DragSessionEnd); ok && end != nil {
				ends = append(ends, *end)
			}
		}
	}
	want := []driver.DragSessionEnd{{SessionID: 88, Operation: driver.DragOperationMove, Reason: driver.DragEndCompleted}}
	if !slices.Equal(ends, want) {
		t.Fatalf("ends = %+v, want %+v", ends, want)
	}
}
