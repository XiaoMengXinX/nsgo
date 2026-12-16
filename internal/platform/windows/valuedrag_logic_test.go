package windows

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestOLEDragActionsAndOperationsMapping(t *testing.T) {
	cases := []struct {
		actions driver.DragActions
		want    uint32
	}{
		{0, oleDropEffectNone},
		{driver.DragActionCopy, oleDropEffectCopy},
		{driver.DragActionMove, oleDropEffectMove},
		{driver.DragActionLink, oleDropEffectLink},
		{driver.DragActionCopy | driver.DragActionMove, oleDropEffectCopy | oleDropEffectMove},
		{driver.DragActionCopy | driver.DragActionMove | driver.DragActionLink, oleDropEffectCopy | oleDropEffectMove | oleDropEffectLink},
	}
	for _, tc := range cases {
		if got := oleDropEffects(tc.actions); got != tc.want {
			t.Errorf("oleDropEffects(%v) = %#x, want %#x", tc.actions, got, tc.want)
		}
		if got := driverDragActionsFromOLE(tc.want); got != tc.actions {
			t.Errorf("driverDragActionsFromOLE(%#x) = %v, want %v", tc.want, got, tc.actions)
		}
	}

	opCases := map[uint32]int{
		oleDropEffectNone:                     driver.DragOperationNone,
		oleDropEffectCopy:                     driver.DragOperationCopy,
		oleDropEffectMove:                     driver.DragOperationMove,
		oleDropEffectLink:                     driver.DragOperationLink,
		oleDropEffectCopy | oleDropEffectMove: driver.DragOperationMove,
		oleDropEffectCopy | oleDropEffectLink: driver.DragOperationCopy,
	}
	for eff, want := range opCases {
		if got := oleDropOperation(eff); got != want {
			t.Errorf("oleDropOperation(%#x) = %d, want %d", eff, got, want)
		}
	}
}

func TestWinDragQueryContinueDecisions(t *testing.T) {
	// App cancellation takes highest priority.
	if hr, esc, uc, rel := winDragQueryContinue(true, false, oleMKLeftButton, oleMKLeftButton); hr != oleDragDropSCancel || esc || uc || rel {
		t.Fatalf("cancelledByApp = (%#x, %v, %v, %v)", hr, esc, uc, rel)
	}
	// Escape cancels even if button also released in the same poll.
	if hr, esc, uc, rel := winDragQueryContinue(false, true, 0, oleMKLeftButton); hr != oleDragDropSCancel || !esc || uc || rel {
		t.Fatalf("escapePressed = (%#x, %v, %v, %v)", hr, esc, uc, rel)
	}
	// Right-click while left-dragging cancels as user cancel.
	if hr, esc, uc, rel := winDragQueryContinue(false, false, oleMKLeftButton|oleMKRightButton, oleMKLeftButton); hr != oleDragDropSCancel || esc || !uc || rel {
		t.Fatalf("rightClickCancel = (%#x, %v, %v, %v)", hr, esc, uc, rel)
	}
	// Releasing left button triggers drop and marks buttonReleased.
	if hr, esc, uc, rel := winDragQueryContinue(false, false, 0, oleMKLeftButton); hr != oleDragDropSDrop || esc || uc || !rel {
		t.Fatalf("buttonReleased = (%#x, %v, %v, %v)", hr, esc, uc, rel)
	}
	// Holding left button continues drag (S_OK).
	if hr, esc, uc, rel := winDragQueryContinue(false, false, oleMKLeftButton, oleMKLeftButton); hr != 0 || esc || uc || rel {
		t.Fatalf("continue = (%#x, %v, %v, %v)", hr, esc, uc, rel)
	}
}

func TestResolveWinDragResultMapping(t *testing.T) {
	cases := []struct {
		name           string
		hr             uintptr
		effect         uint32
		performed      uint32
		cancelledByApp bool
		escapePressed  bool
		userCancelled  bool
		buttonReleased bool
		wantOp         int
		wantReason     driver.DragEndReason
	}{
		{
			name: "drop move completed",
			hr:   oleDragDropSDrop, effect: oleDropEffectMove, buttonReleased: true,
			wantOp: driver.DragOperationMove, wantReason: driver.DragEndCompleted,
		},
		{
			name: "drop copy completed",
			hr:   oleDragDropSDrop, effect: oleDropEffectCopy, buttonReleased: true,
			wantOp: driver.DragOperationCopy, wantReason: driver.DragEndCompleted,
		},
		{
			name: "drop link completed",
			hr:   oleDragDropSDrop, effect: oleDropEffectLink, buttonReleased: true,
			wantOp: driver.DragOperationLink, wantReason: driver.DragEndCompleted,
		},
		{
			name: "optimized move via Performed DropEffect",
			hr:   oleDragDropSDrop, effect: oleDropEffectNone, performed: oleDropEffectMove, buttonReleased: true,
			wantOp: driver.DragOperationMove, wantReason: driver.DragEndCompleted,
		},
		{
			name: "drop with DROPEFFECT_NONE maps to NoTarget",
			hr:   oleDragDropSDrop, effect: oleDropEffectNone, buttonReleased: true,
			wantOp: driver.DragOperationNone, wantReason: driver.DragEndNoTarget,
		},
		{
			name: "OLE DRAGDROP_S_CANCEL after button release over non-accepting area maps to NoTarget",
			hr:   oleDragDropSCancel, effect: oleDropEffectNone, buttonReleased: true,
			wantOp: driver.DragOperationNone, wantReason: driver.DragEndNoTarget,
		},
		{
			name: "Escape key maps to Cancelled",
			hr:   oleDragDropSCancel, effect: oleDropEffectNone, escapePressed: true,
			wantOp: driver.DragOperationNone, wantReason: driver.DragEndCancelled,
		},
		{
			name: "Right-click user cancel maps to Cancelled",
			hr:   oleDragDropSCancel, effect: oleDropEffectNone, userCancelled: true,
			wantOp: driver.DragOperationNone, wantReason: driver.DragEndCancelled,
		},
		{
			name: "App Cancel maps to Cancelled even if hr is DRAGDROP_S_DROP",
			hr:   oleDragDropSDrop, effect: oleDropEffectMove, cancelledByApp: true,
			wantOp: driver.DragOperationNone, wantReason: driver.DragEndCancelled,
		},
		{
			name: "System cancel without button release maps to Cancelled",
			hr:   oleDragDropSCancel, effect: oleDropEffectNone,
			wantOp: driver.DragOperationNone, wantReason: driver.DragEndCancelled,
		},
		{
			name: "Failed HRESULT maps to Failed",
			hr:   0x80004005, effect: oleDropEffectNone,
			wantOp: driver.DragOperationNone, wantReason: driver.DragEndFailed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			op, reason := resolveWinDragResult(tc.hr, tc.effect, tc.performed, tc.cancelledByApp, tc.escapePressed, tc.userCancelled, tc.buttonReleased)
			if op != tc.wantOp || reason != tc.wantReason {
				t.Fatalf("resolveWinDragResult = (%d, %v), want (%d, %v)", op, reason, tc.wantOp, tc.wantReason)
			}
		})
	}
}

func TestWinDragSessionCodec(t *testing.T) {
	raw := encodeWinDragSession(123456, 9876543210)
	pid, sid, ok := decodeWinDragSession(raw)
	if !ok || pid != 123456 || sid != 9876543210 {
		t.Fatalf("decodeWinDragSession = (%d, %d, %v)", pid, sid, ok)
	}
	if _, _, ok := decodeWinDragSession(raw[:15]); ok {
		t.Fatal("expected short slice to fail decoding")
	}
}
