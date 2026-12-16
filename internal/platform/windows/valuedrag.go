//go:build windows

package windows

import (
	"bytes"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
	"github.com/nsgo-dev/nsgo/internal/logging"
)

var (
	doDragDrop       = ole32.NewProc("DoDragDrop")
	oleDuplicateData = ole32.NewProc("OleDuplicateData")
	winIsWindow      = user32.NewProc("IsWindow")

	iidDropSource       = parseGUID("00000121-0000-0000-c000-000000000046")
	iidEnumFormatEtc    = parseGUID("00000103-0000-0000-c000-000000000046")
	clsidDragDropHelper = parseGUID("4657278a-411b-11d2-839a-00c04fd918d0")
	iidDragSourceHelper = parseGUID("de5bf786-477a-11d2-839d-00c04fd918d0")
	iidDropTargetHelper = parseGUID("4657278b-411b-11d2-839a-00c04fd918d0")

	callDoDragDrop = func(dataObj *valueDataObject, dropSrc *valueDropSource, allowed uint32, effect *uint32) uintptr {
		hr, _, _ := doDragDrop.Call(
			uintptr(unsafe.Pointer(dataObj)),
			uintptr(unsafe.Pointer(dropSrc)),
			uintptr(allowed),
			uintptr(unsafe.Pointer(effect)),
		)
		return hr
	}
)

const (
	oleEInvalidArg         = 0x80070057
	oleDvEFormatEtc        = 0x80040064
	oleDvETymed            = 0x80040069
	oleEAdviseNotSupported = 0x80040003
	oleDataSSameFormatEtc  = 0x00040130
	oleDataDirGet          = 1
	oleGmemZeroInit        = 0x0040
	oleTymedIStream        = 4
	oleTymedIStorage       = 8
	oleTymedGDI            = 16
	oleTymedMFPict         = 32
	oleTymedEnhMF          = 64
	oleClrNone             = 0xFFFFFFFF
	dragSourceInitBitmap   = 3 // IDragSourceHelper::InitializeFromBitmap
	dropTargetHelperEnter  = 3 // IDropTargetHelper::DragEnter
	dropTargetHelperLeave  = 4 // IDropTargetHelper::DragLeave
	dropTargetHelperOver   = 5 // IDropTargetHelper::DragOver
	dropTargetHelperDrop   = 6 // IDropTargetHelper::Drop
)

type size32 struct{ CX, CY int32 }

// shDragImage is SHDRAGIMAGE for IDragSourceHelper::InitializeFromBitmap.
type shDragImage struct {
	SizeDragImage size32
	PtOffset      point
	HBmpDragImage uintptr
	CrColorKey    uint32
}

var (
	cachedValueDragFormat        atomic.Uint32
	cachedValueDragSessionFormat atomic.Uint32
)

func valueDragFormat() uint16 {
	if id := cachedValueDragFormat.Load(); id != 0 {
		return uint16(id)
	}
	id, err := clipboardFormatID(driver.DragValuePasteboardType)
	if err != nil || id == 0 {
		return 0
	}
	cachedValueDragFormat.Store(uint32(id))
	return uint16(id)
}

func valueDragSessionFormat() uint16 {
	if id := cachedValueDragSessionFormat.Load(); id != 0 {
		return uint16(id)
	}
	id, err := clipboardFormatID(oleValueDragSessionFormatName)
	if err != nil || id == 0 {
		return 0
	}
	cachedValueDragSessionFormat.Store(uint32(id))
	return uint16(id)
}

// winDragSession owns an active explicit OLE DoDragDrop value-drag session
// started by ItemStartDrag. It lives in process-level maps (UI thread only)
// rather than on a view or window so EventDragSessionEnd always fires exactly
// once even if a drop deletes the source view or closes its window.
type winDragSession struct {
	sessionID      uint64
	engine         *engine.Engine
	typ            string
	data           []byte
	actions        driver.DragActions
	image          driver.ImageSource
	hotspot        driver.Point
	dragButton     uint32
	cancelledByApp bool
	escapePressed  bool
	userCancelled  bool
	buttonReleased bool
	ended          bool
}

var (
	// activeWinDragByID maps SessionID to its active session for ItemCancelDrag
	// and proxied in-process resolution independent of window lifetime.
	activeWinDragByID = map[uint64]*winDragSession{}
	// activeWinDragByData maps an in-process valueDataObject pointer to its
	// active session for O(1) synchronous lookup in IDropTarget callbacks.
	activeWinDragByData = map[uintptr]*winDragSession{}
	// activeWinDragRunning counts live DoDragDrop modal loops on the UI thread.
	activeWinDragRunning int
)

// hasActiveWinValueDrag reports whether an explicit desktop value drag session
// is queued or running in this process. While true, focus/capture/menu-loop
// changes must not synthesize EventMouseUp(Clicks == 0) or cancel gestures.
func hasActiveWinValueDrag() bool {
	return len(activeWinDragByID) > 0 || activeWinDragRunning > 0
}

func (s *winDragSession) finish(op int, reason driver.DragEndReason) {
	if s == nil || s.ended {
		return
	}
	s.ended = true
	delete(activeWinDragByID, s.sessionID)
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

// clearDragInputState silently clears in-progress press, pan, held mouse
// buttons and primary finger tracking before handing off to OLE DoDragDrop,
// without synthesizing EventMouseUp(Clicks == 0), EventPressUp, or
// EventPan(GestureCancelled).
func (w *window) clearDragInputState() {
	w.pan = nil
	w.pressing = nil
	w.pressFrom = nil
	if w.hwnd != 0 {
		killTimer.Call(w.hwnd, longPressTimer)
	}
	clear(w.mouseHeld)
	_, _ = w.fingers.Cancel(w.pointer)
}

func (w *window) queueStartDragSession(cfg *driver.DragSessionConfig) {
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
	if cfg.Type == "" || w.hwnd == 0 || w.destroying || w.destroyed || activeWinDragRunning > 0 {
		fail()
		return
	}
	data := bytes.Clone(cfg.Data)
	sess := &winDragSession{
		sessionID:  cfg.SessionID,
		engine:     w.engine,
		typ:        cfg.Type,
		data:       data,
		actions:    driver.EffectiveDragActions(cfg.Actions),
		image:      cfg.Image,
		hotspot:    cfg.Hotspot,
		dragButton: oleMKLeftButton,
	}
	activeWinDragByID[cfg.SessionID] = sess
	w.clearDragInputState()
	w.pendingDrags = append(w.pendingDrags, sess)
	// Start DoDragDrop from a posted message of its own so its modal message
	// loop never nests inside w.applyBatches().
	postMessageW.Call(w.hwnd, wmStartDrag, 0, 0)
}

func (w *window) runPendingDragSessions() {
	for len(w.pendingDrags) > 0 {
		sess := w.pendingDrags[0]
		w.pendingDrags[0] = nil
		w.pendingDrags = w.pendingDrags[1:]
		if sess == nil || sess.ended || sess.cancelledByApp {
			continue
		}
		w.runDragSession(sess)
	}
}

func (w *window) failPendingDrags() {
	for i, sess := range w.pendingDrags {
		w.pendingDrags[i] = nil
		if sess != nil && !sess.ended {
			sess.finish(driver.DragOperationNone, driver.DragEndFailed)
		}
	}
	w.pendingDrags = nil
}

func (w *window) runDragSession(sess *winDragSession) {
	if sess == nil || sess.ended {
		return
	}
	if sess.cancelledByApp {
		sess.finish(driver.DragOperationNone, driver.DragEndCancelled)
		return
	}
	if activeWinDragRunning > 0 || w.destroying || w.destroyed || w.hwnd == 0 {
		sess.finish(driver.DragOperationNone, driver.DragEndFailed)
		return
	}
	raw := driver.EncodeDragValuePayload(driver.DragValue{Type: sess.typ, Data: sess.data})
	valFmt := valueDragFormat()
	if len(raw) == 0 || valFmt == 0 {
		sess.finish(driver.DragOperationNone, driver.DragEndFailed)
		return
	}
	// Balance OleInitialize/OleUninitialize around DoDragDrop itself so OLE
	// stays initialized even if a drop closes the source window (running
	// w.uninitOLE in wmDestroy) before DoDragDrop unwinds.
	const rpcEChangedMode = 0x80010106
	if hr := callOleInitialize(); uint32(hr) == rpcEChangedMode || failed(hr) {
		if uint32(hr) == rpcEChangedMode {
			logging.Errorf("nsgo: value drags need a single-threaded COM apartment on the UI thread")
		} else {
			logging.Errorf("%v", hresultError("nsgo: OLE initialization failed for value drag", hr))
		}
		sess.finish(driver.DragOperationNone, driver.DragEndFailed)
		return
	}
	defer callOleUninitialize()

	sessFmt := valueDragSessionFormat()
	sessRaw := encodeWinDragSession(uint64(os.Getpid()), sess.sessionID)
	dataObj := newValueDataObject(valFmt, sessFmt, raw, sessRaw)
	defer dataObj.release()

	if !sess.image.Empty() {
		scale := float32(w.scale)
		if scale <= 0 {
			scale = 1
		}
		attachWinDragImage(dataObj, sess.image, sess.hotspot, scale)
	}

	dropSrc := newValueDropSource(sess)
	defer dropSrc.release()

	dataKey := uintptr(unsafe.Pointer(dataObj))
	activeWinDragByData[dataKey] = sess
	defer delete(activeWinDragByData, dataKey)

	// Silently clear any input state that arrived between wmApply and
	// wmStartDrag, and release capture while hasActiveWinValueDrag() is true so
	// WM_CAPTURECHANGED dispatches nothing spurious.
	w.clearDragInputState()
	if cap, _, _ := getCapture.Call(); cap != 0 && cap == w.hwnd {
		releaseCapture.Call()
	}

	activeWinDragRunning++
	defer func() { activeWinDragRunning-- }()

	allowed := oleDropEffects(sess.actions)
	var effect uint32
	hr := callDoDragDrop(dataObj, dropSrc, allowed, &effect)

	var performed uint32
	if hr == oleDragDropSDrop && effect == oleDropEffectNone {
		performed = performedDropEffect((*comObject)(unsafe.Pointer(dataObj)))
	}
	op, reason := resolveWinDragResult(
		hr, effect, performed,
		sess.cancelledByApp, sess.escapePressed, sess.userCancelled, sess.buttonReleased,
	)
	clearWinValueDropForSession(sess.sessionID)
	sess.finish(op, reason)
}

func (w *window) cancelDragSession(sessionID uint64) {
	sess := activeWinDragByID[sessionID]
	if sess == nil || sess.ended {
		return
	}
	sess.cancelledByApp = true
	clearWinValueDropForSession(sessionID)
	sess.finish(driver.DragOperationNone, driver.DragEndCancelled)
	// Wake OLE's DoDragDrop modal loop so QueryContinueDrag sees cancelledByApp
	// and unwinds promptly even if the pointer is stationary.
	if activeWinDragRunning > 0 {
		if cap, _, _ := getCapture.Call(); cap != 0 {
			postMessageW.Call(cap, wmMouseMove, uintptr(sess.dragButton), 0)
		}
	}
}

// attachWinDragImage configures an optional Shell drag image on dataObj via
// IDragSourceHelper::InitializeFromBitmap. Failures are silently ignored so
// the OLE drag still proceeds with default cursors.
func attachWinDragImage(dataObj *valueDataObject, src driver.ImageSource, hotspot driver.Point, scale float32) {
	if dataObj == nil || src.Empty() {
		return
	}
	img := decodeWindowsCursorSource(src, scale)
	if img == nil || len(img.Frames) == 0 || img.Width <= 0 || img.Height <= 0 {
		return
	}
	w, h := img.Width, img.Height
	srcPix := img.Frames[0].Pix
	if len(srcPix) < w*h*4 {
		return
	}
	bi := bitmapInfo{
		Width:    int32(w),
		Height:   -int32(h), // top-down 32-bit BGRA DIB
		Planes:   1,
		BitCount: 32,
	}
	bi.Size = uint32(unsafe.Sizeof(bi)) - 4
	dc, _, _ := createCompatibleDC.Call(0)
	if dc == 0 {
		return
	}
	var bits unsafe.Pointer
	dib, _, _ := createDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	deleteDC.Call(dc)
	if dib == 0 || bits == nil {
		if dib != 0 {
			deleteObject.Call(dib)
		}
		return
	}
	copy(unsafe.Slice((*byte)(bits), w*h*4), srcPix[:w*h*4])

	var helper *comObject
	if hr, _, _ := coCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidDragDropHelper)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidDragSourceHelper)), uintptr(unsafe.Pointer(&helper)),
	); failed(hr) || helper == nil {
		deleteObject.Call(dib)
		return
	}
	defer helper.release()

	density := src.Density()
	if density <= 0 {
		density = 1
	}
	hx, hy := driver.ClampHotspotPixels(hotspot, w, h, density)
	sdi := shDragImage{
		SizeDragImage: size32{CX: int32(w), CY: int32(h)},
		PtOffset:      point{X: int32(hx), Y: int32(hy)},
		HBmpDragImage: dib,
		CrColorKey:    oleClrNone,
	}
	if hr := helper.call(dragSourceInitBitmap, uintptr(unsafe.Pointer(&sdi)), uintptr(unsafe.Pointer(dataObj))); failed(hr) {
		deleteObject.Call(dib)
	}
}

// --- IDropSource ---

type valueDropSource struct {
	vtbl *[5]uintptr
	refs atomic.Int32
	sess *winDragSession
}

var (
	valueDropSourcesMu  sync.Mutex
	valueDropSources    = map[*valueDropSource]struct{}{}
	valueDropSourceOnce sync.Once
	valueDropSourceVtbl [5]uintptr
)

func getValueDropSourceVtbl() *[5]uintptr {
	valueDropSourceOnce.Do(func() {
		valueDropSourceVtbl = [5]uintptr{
			syscall.NewCallback(valueDropSourceQueryInterface),
			syscall.NewCallback(valueDropSourceAddRef),
			syscall.NewCallback(valueDropSourceRelease),
			syscall.NewCallback(valueDropSourceQueryContinueDrag),
			syscall.NewCallback(valueDropSourceGiveFeedback),
		}
	})
	return &valueDropSourceVtbl
}

func newValueDropSource(sess *winDragSession) *valueDropSource {
	s := &valueDropSource{vtbl: getValueDropSourceVtbl(), sess: sess}
	s.refs.Store(1)
	valueDropSourcesMu.Lock()
	valueDropSources[s] = struct{}{}
	valueDropSourcesMu.Unlock()
	return s
}

func (s *valueDropSource) release() { valueDropSourceRelease(s) }

func valueDropSourceQueryInterface(s *valueDropSource, iid *guid, out *unsafe.Pointer) uintptr {
	if out == nil {
		return ePointer
	}
	if iid == nil {
		*out = nil
		return ePointer
	}
	if *iid == iidUnknown || *iid == iidDropSource {
		*out = unsafe.Pointer(s)
		valueDropSourceAddRef(s)
		return sOK
	}
	*out = nil
	return eNoInterface
}

func valueDropSourceAddRef(s *valueDropSource) uintptr {
	valueDropSourcesMu.Lock()
	n := s.refs.Add(1)
	if n == 1 {
		valueDropSources[s] = struct{}{}
	}
	valueDropSourcesMu.Unlock()
	return uintptr(n)
}

func valueDropSourceRelease(s *valueDropSource) uintptr {
	valueDropSourcesMu.Lock()
	n := s.refs.Add(-1)
	if n <= 0 {
		delete(valueDropSources, s)
	}
	valueDropSourcesMu.Unlock()
	return uintptr(n)
}

func valueDropSourceQueryContinueDrag(s *valueDropSource, fEscapePressed, grfKeyState uintptr) uintptr {
	if s == nil || s.sess == nil {
		return oleDragDropSCancel
	}
	sess := s.sess
	hr, setEsc, setUserCancel, setBtnRel := winDragQueryContinue(
		sess.cancelledByApp,
		uint32(fEscapePressed) != 0,
		uint32(grfKeyState),
		sess.dragButton,
	)
	if setEsc {
		sess.escapePressed = true
	}
	if setUserCancel {
		sess.userCancelled = true
	}
	if setBtnRel {
		sess.buttonReleased = true
	}
	return hr
}

func valueDropSourceGiveFeedback(_ *valueDropSource, _ uintptr) uintptr {
	return oleDragDropSUseDefaultCursor
}

// --- IDataObject ---

type valueDataEntry struct {
	format formatEtc
	medium stgMedium
}

type valueDataObject struct {
	vtbl       *[12]uintptr
	refs       atomic.Int32
	mu         sync.Mutex
	valueFmt   uint16
	sessionFmt uint16
	raw        []byte
	sessionRaw []byte
	extras     []valueDataEntry
}

var (
	valueDataObjectsMu  sync.Mutex
	valueDataObjects    = map[*valueDataObject]struct{}{}
	valueDataObjectOnce sync.Once
	valueDataObjectVtbl [12]uintptr
)

func getValueDataObjectVtbl() *[12]uintptr {
	valueDataObjectOnce.Do(func() {
		valueDataObjectVtbl = [12]uintptr{
			syscall.NewCallback(valueDataQueryInterface),
			syscall.NewCallback(valueDataAddRef),
			syscall.NewCallback(valueDataRelease),
			syscall.NewCallback(valueDataGetData),
			syscall.NewCallback(valueDataGetDataHere),
			syscall.NewCallback(valueDataQueryGetData),
			syscall.NewCallback(valueDataGetCanonicalFormatEtc),
			syscall.NewCallback(valueDataSetData),
			syscall.NewCallback(valueDataEnumFormatEtc),
			syscall.NewCallback(valueDataDAdvise),
			syscall.NewCallback(valueDataDUnadvise),
			syscall.NewCallback(valueDataEnumDAdvise),
		}
	})
	return &valueDataObjectVtbl
}

func newValueDataObject(valueFmt, sessionFmt uint16, raw, sessionRaw []byte) *valueDataObject {
	d := &valueDataObject{
		vtbl:       getValueDataObjectVtbl(),
		valueFmt:   valueFmt,
		sessionFmt: sessionFmt,
		raw:        bytes.Clone(raw),
		sessionRaw: bytes.Clone(sessionRaw),
	}
	d.refs.Store(1)
	valueDataObjectsMu.Lock()
	valueDataObjects[d] = struct{}{}
	valueDataObjectsMu.Unlock()
	return d
}

func (d *valueDataObject) release() { valueDataRelease(d) }

func valueDataQueryInterface(d *valueDataObject, iid *guid, out *unsafe.Pointer) uintptr {
	if out == nil {
		return ePointer
	}
	if iid == nil {
		*out = nil
		return ePointer
	}
	if *iid == iidUnknown || *iid == iidDataObject {
		*out = unsafe.Pointer(d)
		valueDataAddRef(d)
		return sOK
	}
	*out = nil
	return eNoInterface
}

func valueDataAddRef(d *valueDataObject) uintptr {
	valueDataObjectsMu.Lock()
	n := d.refs.Add(1)
	if n == 1 {
		valueDataObjects[d] = struct{}{}
	}
	valueDataObjectsMu.Unlock()
	return uintptr(n)
}

func valueDataRelease(d *valueDataObject) uintptr {
	valueDataObjectsMu.Lock()
	n := d.refs.Add(-1)
	if n <= 0 {
		delete(valueDataObjects, d)
	}
	valueDataObjectsMu.Unlock()
	if n <= 0 {
		d.mu.Lock()
		extras := d.extras
		d.extras = nil
		d.mu.Unlock()
		for i := range extras {
			releaseStgMedium.Call(uintptr(unsafe.Pointer(&extras[i].medium)))
		}
	}
	return uintptr(n)
}

func matchesHGlobalFormat(f *formatEtc, fmtID uint16) bool {
	if f == nil || fmtID == 0 || f.format != fmtID {
		return false
	}
	if f.aspect != 0 && f.aspect&dvAspectContent == 0 {
		return false
	}
	if f.index != -1 && f.index != 0 {
		return false
	}
	return f.tymed == 0 || f.tymed&tymedHGlobal != 0
}

func matchesStoredEntry(f *formatEtc, e *valueDataEntry) bool {
	if f == nil || f.format != e.format.format {
		return false
	}
	if f.aspect != 0 && e.format.aspect != 0 && f.aspect&e.format.aspect == 0 {
		return false
	}
	if f.index != -1 && e.format.index != -1 && f.index != e.format.index {
		return false
	}
	return f.tymed == 0 || f.tymed&e.medium.tymed != 0
}

func allocHGlobalBytes(data []byte) uintptr {
	size := max(1, len(data))
	h, _, _ := globalAlloc.Call(gmemMoveable|oleGmemZeroInit, uintptr(size))
	if h == 0 {
		return 0
	}
	if len(data) > 0 {
		p, _, _ := globalLock.Call(h)
		if p == 0 {
			globalFree.Call(h)
			return 0
		}
		rtlMoveMemory.Call(p, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
		globalUnlock.Call(h)
	}
	return h
}

func copyHGlobal(src uintptr) uintptr {
	if src == 0 {
		return 0
	}
	n, _, _ := globalSize.Call(src)
	if n == 0 {
		return 0
	}
	pSrc, _, _ := globalLock.Call(src)
	if pSrc == 0 {
		return 0
	}
	defer globalUnlock.Call(src)
	dst, _, _ := globalAlloc.Call(gmemMoveable|oleGmemZeroInit, n)
	if dst == 0 {
		return 0
	}
	pDst, _, _ := globalLock.Call(dst)
	if pDst == 0 {
		globalFree.Call(dst)
		return 0
	}
	rtlMoveMemory.Call(pDst, pSrc, n)
	globalUnlock.Call(dst)
	return dst
}

func comObjectFromField(p *uintptr) *comObject {
	if p == nil || *p == 0 {
		return nil
	}
	return *(**comObject)(unsafe.Pointer(p))
}

func cloneStgMedium(src *stgMedium, format uint16) (stgMedium, uintptr) {
	if src == nil {
		return stgMedium{}, oleEInvalidArg
	}
	switch src.tymed {
	case tymedHGlobal:
		h := copyHGlobal(src.handle)
		if h == 0 {
			return stgMedium{}, eOutOfMemory
		}
		return stgMedium{tymed: tymedHGlobal, handle: h}, sOK
	case oleTymedGDI, oleTymedMFPict, oleTymedEnhMF:
		if src.handle == 0 {
			return stgMedium{}, oleDvETymed
		}
		h, _, _ := oleDuplicateData.Call(src.handle, uintptr(format), 0)
		if h == 0 {
			return stgMedium{}, eOutOfMemory
		}
		return stgMedium{tymed: src.tymed, handle: h}, sOK
	case oleTymedIStream, oleTymedIStorage:
		if obj := comObjectFromField(&src.handle); obj != nil {
			obj.addRef()
		} else {
			return stgMedium{}, oleDvETymed
		}
		if unk := comObjectFromField(&src.release); unk != nil {
			unk.addRef()
		}
		return *src, sOK
	default:
		if unk := comObjectFromField(&src.release); unk != nil {
			unk.addRef()
			return *src, sOK
		}
		return stgMedium{}, oleDvETymed
	}
}

func valueDataQueryGetData(d *valueDataObject, f *formatEtc) uintptr {
	if d == nil || f == nil {
		return oleEInvalidArg
	}
	if matchesHGlobalFormat(f, d.valueFmt) && len(d.raw) > 0 {
		return sOK
	}
	if matchesHGlobalFormat(f, d.sessionFmt) && len(d.sessionRaw) > 0 {
		return sOK
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.extras {
		if matchesStoredEntry(f, &d.extras[i]) {
			return sOK
		}
	}
	return oleDvEFormatEtc
}

func valueDataGetData(d *valueDataObject, f *formatEtc, m *stgMedium) uintptr {
	if d == nil || f == nil || m == nil {
		return oleEInvalidArg
	}
	*m = stgMedium{}
	if matchesHGlobalFormat(f, d.valueFmt) && len(d.raw) > 0 {
		h := allocHGlobalBytes(d.raw)
		if h == 0 {
			return eOutOfMemory
		}
		*m = stgMedium{tymed: tymedHGlobal, handle: h}
		return sOK
	}
	if matchesHGlobalFormat(f, d.sessionFmt) && len(d.sessionRaw) > 0 {
		h := allocHGlobalBytes(d.sessionRaw)
		if h == 0 {
			return eOutOfMemory
		}
		*m = stgMedium{tymed: tymedHGlobal, handle: h}
		return sOK
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.extras {
		if matchesStoredEntry(f, &d.extras[i]) {
			cloned, hr := cloneStgMedium(&d.extras[i].medium, f.format)
			if hr != sOK {
				return hr
			}
			*m = cloned
			return sOK
		}
	}
	return oleDvEFormatEtc
}

func valueDataGetDataHere(_ *valueDataObject, _ *formatEtc, _ *stgMedium) uintptr {
	return eNotImpl
}

func valueDataGetCanonicalFormatEtc(_ *valueDataObject, in, out *formatEtc) uintptr {
	if out != nil {
		if in != nil {
			*out = *in
		} else {
			*out = formatEtc{}
		}
		out.device = 0
	}
	return oleDataSSameFormatEtc
}

func valueDataSetData(d *valueDataObject, f *formatEtc, m *stgMedium, fRelease uintptr) uintptr {
	if d == nil || f == nil || m == nil {
		return oleEInvalidArg
	}
	storedFmt := *f
	storedFmt.device = 0
	if storedFmt.aspect == 0 {
		storedFmt.aspect = dvAspectContent
	}
	var owned stgMedium
	if uint32(fRelease) != 0 {
		owned = *m
	} else {
		var hr uintptr
		owned, hr = cloneStgMedium(m, storedFmt.format)
		if hr != sOK {
			return hr
		}
	}
	d.mu.Lock()
	var prev *stgMedium
	for i := range d.extras {
		e := &d.extras[i]
		if e.format.format == storedFmt.format && e.format.aspect == storedFmt.aspect && e.format.index == storedFmt.index {
			old := e.medium
			prev = &old
			e.format = storedFmt
			e.medium = owned
			break
		}
	}
	if prev == nil {
		d.extras = append(d.extras, valueDataEntry{format: storedFmt, medium: owned})
	}
	d.mu.Unlock()
	if prev != nil {
		releaseStgMedium.Call(uintptr(unsafe.Pointer(prev)))
	}
	return sOK
}

func valueDataEnumFormatEtc(d *valueDataObject, dir uintptr, out *unsafe.Pointer) uintptr {
	if out == nil {
		return ePointer
	}
	*out = nil
	if d == nil || uint32(dir) != oleDataDirGet {
		return eNotImpl
	}
	var formats []formatEtc
	if d.valueFmt != 0 && len(d.raw) > 0 {
		formats = append(formats, formatEtc{format: d.valueFmt, aspect: dvAspectContent, index: -1, tymed: tymedHGlobal})
	}
	if d.sessionFmt != 0 && len(d.sessionRaw) > 0 {
		formats = append(formats, formatEtc{format: d.sessionFmt, aspect: dvAspectContent, index: -1, tymed: tymedHGlobal})
	}
	d.mu.Lock()
	for i := range d.extras {
		formats = append(formats, d.extras[i].format)
	}
	d.mu.Unlock()
	enum := newFormatEnum(formats)
	*out = unsafe.Pointer(enum)
	return sOK
}

func valueDataDAdvise(_ *valueDataObject, _ *formatEtc, _, _ uintptr, _ *uint32) uintptr {
	return oleEAdviseNotSupported
}

func valueDataDUnadvise(_ *valueDataObject, _ uintptr) uintptr {
	return oleEAdviseNotSupported
}

func valueDataEnumDAdvise(_ *valueDataObject, out *unsafe.Pointer) uintptr {
	if out != nil {
		*out = nil
	}
	return oleEAdviseNotSupported
}

// --- IEnumFORMATETC ---

type formatEnum struct {
	vtbl    *[7]uintptr
	refs    atomic.Int32
	formats []formatEtc
	index   int
}

var (
	formatEnumsMu  sync.Mutex
	formatEnums    = map[*formatEnum]struct{}{}
	formatEnumOnce sync.Once
	formatEnumVtbl [7]uintptr
)

func getFormatEnumVtbl() *[7]uintptr {
	formatEnumOnce.Do(func() {
		formatEnumVtbl = [7]uintptr{
			syscall.NewCallback(formatEnumQueryInterface),
			syscall.NewCallback(formatEnumAddRef),
			syscall.NewCallback(formatEnumRelease),
			syscall.NewCallback(formatEnumNext),
			syscall.NewCallback(formatEnumSkip),
			syscall.NewCallback(formatEnumReset),
			syscall.NewCallback(formatEnumClone),
		}
	})
	return &formatEnumVtbl
}

func newFormatEnum(formats []formatEtc) *formatEnum {
	cp := make([]formatEtc, len(formats))
	copy(cp, formats)
	e := &formatEnum{vtbl: getFormatEnumVtbl(), formats: cp}
	e.refs.Store(1)
	formatEnumsMu.Lock()
	formatEnums[e] = struct{}{}
	formatEnumsMu.Unlock()
	return e
}

func formatEnumQueryInterface(e *formatEnum, iid *guid, out *unsafe.Pointer) uintptr {
	if out == nil {
		return ePointer
	}
	if iid == nil {
		*out = nil
		return ePointer
	}
	if *iid == iidUnknown || *iid == iidEnumFormatEtc {
		*out = unsafe.Pointer(e)
		formatEnumAddRef(e)
		return sOK
	}
	*out = nil
	return eNoInterface
}

func formatEnumAddRef(e *formatEnum) uintptr {
	formatEnumsMu.Lock()
	n := e.refs.Add(1)
	if n == 1 {
		formatEnums[e] = struct{}{}
	}
	formatEnumsMu.Unlock()
	return uintptr(n)
}

func formatEnumRelease(e *formatEnum) uintptr {
	formatEnumsMu.Lock()
	n := e.refs.Add(-1)
	if n <= 0 {
		delete(formatEnums, e)
	}
	formatEnumsMu.Unlock()
	return uintptr(n)
}

func formatEnumNext(e *formatEnum, celtArg uintptr, rgelt *formatEtc, pceltFetched *uint32) uintptr {
	celt := uint32(celtArg)
	if rgelt == nil || (celt > 1 && pceltFetched == nil) {
		return oleEInvalidArg
	}
	if celt == 0 {
		if pceltFetched != nil {
			*pceltFetched = 0
		}
		return sOK
	}
	dst := unsafe.Slice(rgelt, celt)
	var fetched uint32
	for fetched < celt && e.index < len(e.formats) {
		dst[fetched] = e.formats[e.index]
		e.index++
		fetched++
	}
	if pceltFetched != nil {
		*pceltFetched = fetched
	}
	if fetched < celt {
		return sFalse
	}
	return sOK
}

func formatEnumSkip(e *formatEnum, celtArg uintptr) uintptr {
	celt := int(uint32(celtArg))
	if e.index+celt > len(e.formats) {
		e.index = len(e.formats)
		return sFalse
	}
	e.index += celt
	return sOK
}

func formatEnumReset(e *formatEnum) uintptr {
	e.index = 0
	return sOK
}

func formatEnumClone(e *formatEnum, out *unsafe.Pointer) uintptr {
	if out == nil {
		return ePointer
	}
	cp := newFormatEnum(e.formats)
	cp.index = e.index
	*out = unsafe.Pointer(cp)
	return sOK
}

// --- Incoming value drop resolution ---

func readDataObjectHGlobal(data *comObject, format uint16, maxBytes int) ([]byte, bool) {
	if data == nil || format == 0 {
		return nil, false
	}
	f := formatEtc{format: format, aspect: dvAspectContent, index: -1, tymed: tymedHGlobal}
	var m stgMedium
	if data.call(dataGetData, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&m))) != sOK {
		return nil, false
	}
	defer releaseStgMedium.Call(uintptr(unsafe.Pointer(&m)))
	if m.tymed != tymedHGlobal || m.handle == 0 {
		return nil, false
	}
	n, _, _ := globalSize.Call(m.handle)
	if n == 0 || (maxBytes > 0 && int(n) > maxBytes) {
		return nil, false
	}
	p, _, _ := globalLock.Call(m.handle)
	if p == 0 {
		return nil, false
	}
	defer globalUnlock.Call(m.handle)
	out := make([]byte, n)
	rtlMoveMemory.Call(uintptr(unsafe.Pointer(&out[0])), p, n)
	return out, true
}

// resolveWinValueDrag resolves an incoming OLE IDataObject as an NSGo value
// drag. It checks the in-process active session map first (by raw object
// pointer and, if proxied, via dev.nsgo.drag-session PID+SessionID) so enter,
// move and drop get synchronous in-process SessionID and Data bytes, falling
// back to decoding framed dev.nsgo.drag-value bytes for cross-process drags.
func resolveWinValueDrag(data *comObject, allowedEffect uint32) (sessionID uint64, val driver.DragValue, offered driver.DragActions, inProcess bool, ok bool) {
	if data == nil {
		return 0, driver.DragValue{}, 0, false, false
	}
	if sess := activeWinDragByData[uintptr(unsafe.Pointer(data))]; sess != nil {
		if sess.ended || sess.cancelledByApp {
			return 0, driver.DragValue{}, 0, false, false
		}
		return sess.sessionID, driver.DragValue{Type: sess.typ, Data: sess.data}, sess.actions, true, true
	}
	if sf := valueDragSessionFormat(); sf != 0 {
		f := formatEtc{format: sf, aspect: dvAspectContent, index: -1, tymed: tymedHGlobal}
		if data.call(dataQueryGetData, uintptr(unsafe.Pointer(&f))) == sOK {
			if raw, readOK := readDataObjectHGlobal(data, sf, 64); readOK {
				if pid, sid, decOK := decodeWinDragSession(raw); decOK && pid == uint64(os.Getpid()) {
					sess := activeWinDragByID[sid]
					if sess == nil || sess.ended || sess.cancelledByApp {
						return 0, driver.DragValue{}, 0, false, false
					}
					return sess.sessionID, driver.DragValue{Type: sess.typ, Data: sess.data}, sess.actions, true, true
				}
			}
		}
	}
	vf := valueDragFormat()
	if vf == 0 {
		return 0, driver.DragValue{}, 0, false, false
	}
	f := formatEtc{format: vf, aspect: dvAspectContent, index: -1, tymed: tymedHGlobal}
	if data.call(dataQueryGetData, uintptr(unsafe.Pointer(&f))) != sOK {
		return 0, driver.DragValue{}, 0, false, false
	}
	raw, readOK := readDataObjectHGlobal(data, vf, maxWinValueDropBytes)
	if !readOK {
		return 0, driver.DragValue{}, 0, false, false
	}
	v, decOK := driver.DecodeDragValuePayload(raw)
	if !decOK {
		return 0, driver.DragValue{}, 0, false, false
	}
	return 0, v, driverDragActionsFromOLE(allowedEffect), false, true
}
