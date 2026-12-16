//go:build windows

package windows

// Files dragged out of the app: a mouse drag on a view whose props carry DragFiles becomes an OLE drag, where its pan would activate. The shell makes the data object from the files' item IDs (an IShellItemArray bound to BHID_DataObject), so it carries CF_HDROP, the shell's ID lists and file contents as Explorer's own drags do, and SHDoDragDrop runs the drag with the shell's drop source and drag image. It offers Copy and Link, and Move when DragFilesMove. SHDoDragDrop returns when the drag ends: the effect the destination took, or, for an optimized move, the shell's "Performed DropEffect", goes to the view.

import (
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/logging"
)

var (
	shParseDisplayName                = shell32.NewProc("SHParseDisplayName")
	shCreateShellItemArrayFromIDLists = shell32.NewProc("SHCreateShellItemArrayFromIDLists")
	shDoDragDrop                      = shell32.NewProc("SHDoDragDrop")

	bhidDataObject = parseGUID("b8c0bd9f-ed24-455c-83e6-d5390c4fe8c4")
	iidDataObject  = parseGUID("0000010e-0000-0000-c000-000000000046")
)

const (
	dropEffectMove = 2
	dropEffectLink = 4

	dragdropSDrop = 0x00040100 // DRAGDROP_S_DROP

	shellItemArrayBindToHandler = 3 // IShellItemArray::BindToHandler
)

// dragsFiles reports whether a drag on v carries files out of the app now.
func (v *view) dragsFiles() bool { return driver.DragsFiles(v.events, &v.props) }

// dragFilesOut drags v's files out of the app until the drag ends, then tells v what the destination did. The mouse button is down: SHDoDragDrop follows it from here, running its own message loop.
func (w *window) dragFilesOut(v *view) {
	op := driver.DragOperationNone
	defer func() {
		if !v.deleted {
			w.engine.Dispatch(driver.Event{Kind: driver.EventDragFilesEnd, ID: v.id, Index: op})
		}
	}()
	data := shellDataObject(v.props.DragFileList())
	if data == nil {
		return
	}
	defer data.release()
	// OLE drags need the thread in a single-threaded apartment, as drops do (updateDrop).
	if !w.ensureOLE() {
		return
	}
	allowed := uint32(dropEffectCopy | dropEffectLink)
	if v.props.DragFilesMove {
		allowed |= dropEffectMove
	}
	var effect uint32
	hr, _, _ := shDoDragDrop.Call(w.hwnd, data.ptr(), 0, uintptr(allowed), uintptr(unsafe.Pointer(&effect)))
	if hr != dragdropSDrop {
		if failed(hr) {
			logging.Errorf("%v", hresultError("nsgo: dragging files out failed", hr))
		}
		return
	}
	if effect == dropEffectNone {
		// A destination that moved the files itself (an optimized move) reports none and says so in the data object.
		effect = performedDropEffect(data)
	}
	op = dropOperation(effect)
}

// dropOperation is the driver's DragOperation for a DROPEFFECT the destination took.
func dropOperation(effect uint32) int {
	return oleDropOperation(effect)
}

// shellDataObject returns the shell's IDataObject for the files at paths, nil when none of them is found.
func shellDataObject(paths []string) *comObject {
	var ids []uintptr
	defer func() {
		for _, id := range ids {
			coTaskMemFree.Call(id)
		}
	}()
	for _, path := range paths {
		name, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		var id uintptr
		if hr, _, _ := shParseDisplayName.Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&id)), 0, 0); failed(hr) || id == 0 {
			logging.Errorf("%v", hresultError("nsgo: a dragged file cannot be found: "+path, hr))
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	var items *comObject
	if hr, _, _ := shCreateShellItemArrayFromIDLists.Call(uintptr(len(ids)), uintptr(unsafe.Pointer(&ids[0])), uintptr(unsafe.Pointer(&items))); failed(hr) || items == nil {
		logging.Errorf("%v", hresultError("nsgo: the dragged files cannot be listed", hr))
		return nil
	}
	defer items.release()
	var data *comObject
	if hr := items.call(shellItemArrayBindToHandler, 0, uintptr(unsafe.Pointer(&bhidDataObject)), uintptr(unsafe.Pointer(&iidDataObject)), uintptr(unsafe.Pointer(&data))); failed(hr) || data == nil {
		logging.Errorf("%v", hresultError("nsgo: the dragged files have no data object", hr))
		return nil
	}
	return data
}

// performedDropEffect reads the "Performed DropEffect" a destination set on data, DROPEFFECT_NONE without one.
func performedDropEffect(data *comObject) uint32 {
	format, err := clipboardFormatID("Performed DropEffect")
	if err != nil {
		return dropEffectNone
	}
	f := formatEtc{format: uint16(format), aspect: dvAspectContent, index: -1, tymed: tymedHGlobal}
	var m stgMedium
	if data.call(dataGetData, uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&m))) != sOK {
		return dropEffectNone
	}
	defer releaseStgMedium.Call(uintptr(unsafe.Pointer(&m)))
	if m.tymed != tymedHGlobal || m.handle == 0 {
		return dropEffectNone
	}
	p, _, _ := globalLock.Call(m.handle)
	if p == 0 {
		return dropEffectNone
	}
	defer globalUnlock.Call(m.handle)
	var effect uint32
	rtlMoveMemory.Call(uintptr(unsafe.Pointer(&effect)), p, unsafe.Sizeof(effect))
	return effect
}
