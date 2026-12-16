package windows

import (
	"encoding/binary"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// Windows OLE drag-and-drop constants shared between platform code and
// host-independent unit tests.
const (
	oleDropEffectNone = 0
	oleDropEffectCopy = 1
	oleDropEffectMove = 2
	oleDropEffectLink = 4

	oleDragDropSDrop             = 0x00040100 // DRAGDROP_S_DROP
	oleDragDropSCancel           = 0x00040101 // DRAGDROP_S_CANCEL
	oleDragDropSUseDefaultCursor = 0x00040102 // DRAGDROP_S_USEDEFAULTCURSORS

	oleMKLeftButton  = 0x0001
	oleMKRightButton = 0x0002

	// oleValueDragSessionFormatName carries [pid(uint64)][sessionID(uint64)]
	// alongside dev.nsgo.drag-value so an in-process drop target can still
	// resolve the live session even if COM marshals or wraps IDataObject.
	oleValueDragSessionFormatName = "dev.nsgo.drag-session"

	// maxWinValueDropBytes caps cross-process HGLOBAL reads so a malformed or
	// hostile sender cannot exhaust memory.
	maxWinValueDropBytes = 64 << 20
)

func oleDropEffects(a driver.DragActions) uint32 {
	var out uint32
	if a&driver.DragActionCopy != 0 {
		out |= oleDropEffectCopy
	}
	if a&driver.DragActionMove != 0 {
		out |= oleDropEffectMove
	}
	if a&driver.DragActionLink != 0 {
		out |= oleDropEffectLink
	}
	return out
}

func driverDragActionsFromOLE(effect uint32) driver.DragActions {
	var out driver.DragActions
	if effect&oleDropEffectCopy != 0 {
		out |= driver.DragActionCopy
	}
	if effect&oleDropEffectMove != 0 {
		out |= driver.DragActionMove
	}
	if effect&oleDropEffectLink != 0 {
		out |= driver.DragActionLink
	}
	return out
}

func oleDropOperation(effect uint32) int {
	switch {
	case effect&oleDropEffectMove != 0:
		return driver.DragOperationMove
	case effect&oleDropEffectCopy != 0:
		return driver.DragOperationCopy
	case effect&oleDropEffectLink != 0:
		return driver.DragOperationLink
	default:
		return driver.DragOperationNone
	}
}

// winDragQueryContinue implements IDropSource::QueryContinueDrag's decision
// logic. Escape, app cancellation and secondary-button abort cancel the drag
// before button release; releasing the drag button asks OLE to drop.
func winDragQueryContinue(cancelledByApp, escapePressed bool, keyState, dragButton uint32) (hr uintptr, setEscape, setUserCancel, setButtonReleased bool) {
	if cancelledByApp {
		return oleDragDropSCancel, false, false, false
	}
	if escapePressed {
		return oleDragDropSCancel, true, false, false
	}
	if dragButton == 0 {
		dragButton = oleMKLeftButton
	}
	if dragButton == oleMKLeftButton && keyState&oleMKRightButton != 0 {
		return oleDragDropSCancel, false, true, false
	}
	if keyState&dragButton == 0 {
		return oleDragDropSDrop, false, false, true
	}
	return 0, false, false, false
}

// resolveWinDragResult maps OLE DoDragDrop's HRESULT, returned DROPEFFECT,
// optional "Performed DropEffect" and IDropSource tracking flags into a
// driver DragOperation and DragEndReason.
//
// On Windows OLE, releasing the mouse button over a window with no accepting
// IDropTarget (or an area returning DROPEFFECT_NONE) causes DoDragDrop to
// return DRAGDROP_S_CANCEL even though QueryContinueDrag returned
// DRAGDROP_S_DROP; tracking buttonReleased vs escapePressed/userCancelled in
// IDropSource disambiguates drop-outside (DragEndNoTarget) from user cancel
// (DragEndCancelled).
func resolveWinDragResult(hr uintptr, effect, performedEffect uint32, cancelledByApp, escapePressed, userCancelled, buttonReleased bool) (int, driver.DragEndReason) {
	if cancelledByApp {
		return driver.DragOperationNone, driver.DragEndCancelled
	}
	if int32(hr) < 0 {
		return driver.DragOperationNone, driver.DragEndFailed
	}
	switch hr {
	case oleDragDropSDrop:
		eff := effect
		if eff == oleDropEffectNone {
			eff = performedEffect
		}
		if op := oleDropOperation(eff); op != driver.DragOperationNone {
			return op, driver.DragEndCompleted
		}
		return driver.DragOperationNone, driver.DragEndNoTarget
	case oleDragDropSCancel:
		if escapePressed || userCancelled {
			return driver.DragOperationNone, driver.DragEndCancelled
		}
		if buttonReleased {
			return driver.DragOperationNone, driver.DragEndNoTarget
		}
		return driver.DragOperationNone, driver.DragEndCancelled
	default:
		if op := oleDropOperation(effect); op != driver.DragOperationNone {
			return op, driver.DragEndCompleted
		}
		if buttonReleased {
			return driver.DragOperationNone, driver.DragEndNoTarget
		}
		return driver.DragOperationNone, driver.DragEndCancelled
	}
}

func encodeWinDragSession(pid, sessionID uint64) []byte {
	var buf [16]byte
	binary.LittleEndian.PutUint64(buf[0:8], pid)
	binary.LittleEndian.PutUint64(buf[8:16], sessionID)
	return buf[:]
}

func decodeWinDragSession(raw []byte) (pid, sessionID uint64, ok bool) {
	if len(raw) < 16 {
		return 0, 0, false
	}
	return binary.LittleEndian.Uint64(raw[0:8]), binary.LittleEndian.Uint64(raw[8:16]), true
}
