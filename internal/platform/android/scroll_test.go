package android

import "testing"

// Keep the entry points visible to the tool's host-side test discovery. Their bodies require the Android test host and skip on other targets.
func TestVerticalListTouchStopsMomentum(t *testing.T) { listTouchStopsMomentum(t, false) }

func TestHorizontalListTouchStopsMomentum(t *testing.T) { listTouchStopsMomentum(t, true) }

func TestZoomScrollTouchStopsMomentum(t *testing.T) { zoomScrollTouchStopsMomentum(t) }

func TestScrollTouchPullsWithTwoFingers(t *testing.T) { pullWithTwoFingers(t) }

func TestScrollTouchTapsAfterPull(t *testing.T) { tapAfterPull(t) }

func TestScrollTouchLedBySecondFinger(t *testing.T) { scrollTargetSecondFinger(t) }

func TestScrollTouchHandsOffAndLifts(t *testing.T) { handoffLift(t) }

func TestScrollTouchOutlastsNoScroll(t *testing.T) { noScrollEnds(t) }

func TestScrollTouchKeepsHeldList(t *testing.T) { headerDragsHeldList(t) }

func TestScrollTouchTakesListBack(t *testing.T) { listTakesHeaderDrag(t) }

func TestScrollTouchWithTargetInRows(t *testing.T) { targetAroundOrInside(t, true) }

func TestScrollTouchWithTargetAround(t *testing.T) { targetAroundOrInside(t, false) }

func TestScrollTouchEndsWithNoScroll(t *testing.T) { noScrollStarts(t) }

func TestScrollTouchEndsWithHeader(t *testing.T) { headerGoes(t, false) }

func TestScrollTouchClosesPullWithHeader(t *testing.T) { headerGoes(t, true) }

func TestScrollTouchHandsOffOtherFingers(t *testing.T) { handoffOtherFingers(t) }

func TestScrollTouchSwitchesHeaderFingers(t *testing.T) { fingerSwitches(t, 280, 110) }

func TestScrollTouchEndsWithPointerEvents(t *testing.T) { touchEndsWithPointerEvents(t, false) }

func TestScrollTouchEndsWithPointerEventsItself(t *testing.T) { touchEndsWithPointerEvents(t, true) }

func TestScrollTouchPressesNoneItself(t *testing.T) { pressEndsWithPointerEvents(t, "itself", false) }

func TestScrollTouchPressesNoneAround(t *testing.T) { pressEndsWithPointerEvents(t, "around", false) }

func TestScrollTouchPressesNoneClosing(t *testing.T) { pressEndsWithPointerEvents(t, "overlay", false) }

func TestScrollTouchPressesNoneItselfAndBack(t *testing.T) {
	pressEndsWithPointerEvents(t, "itself", true)
}

func TestScrollTouchPressesNoneAroundAndBack(t *testing.T) {
	pressEndsWithPointerEvents(t, "around", true)
}

func TestScrollTouchEndsHandoffWithPointerEvents(t *testing.T) { handoffEndsWithPointerEvents(t) }
