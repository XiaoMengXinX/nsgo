//go:build !android || !nsgotest

package android

import "testing"

func listTouchStopsMomentum(t *testing.T, _ bool) { t.Skip("requires the Android test host") }

func zoomScrollTouchStopsMomentum(t *testing.T) { t.Skip("requires the Android test host") }

func pullWithTwoFingers(t *testing.T) { t.Skip("requires the Android test host") }

func tapAfterPull(t *testing.T) { t.Skip("requires the Android test host") }

func scrollTargetSecondFinger(t *testing.T) { t.Skip("requires the Android test host") }

func handoffLift(t *testing.T) { t.Skip("requires the Android test host") }

func noScrollEnds(t *testing.T) { t.Skip("requires the Android test host") }

func headerDragsHeldList(t *testing.T) { t.Skip("requires the Android test host") }

func listTakesHeaderDrag(t *testing.T) { t.Skip("requires the Android test host") }

func targetAroundOrInside(t *testing.T, _ bool) { t.Skip("requires the Android test host") }

func noScrollStarts(t *testing.T) { t.Skip("requires the Android test host") }

func headerGoes(t *testing.T, _ bool) { t.Skip("requires the Android test host") }

func handoffOtherFingers(t *testing.T) { t.Skip("requires the Android test host") }

func fingerSwitches(t *testing.T, _, _ int) { t.Skip("requires the Android test host") }

func touchEndsWithPointerEvents(t *testing.T, _ bool) { t.Skip("requires the Android test host") }

func pressEndsWithPointerEvents(t *testing.T, _ string, _ bool) {
	t.Skip("requires the Android test host")
}

func handoffEndsWithPointerEvents(t *testing.T) { t.Skip("requires the Android test host") }
