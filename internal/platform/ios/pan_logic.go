package ios

import "github.com/nsgo-dev/nsgo/internal/driver"

// panGatePhase maps a UIKit UIGestureRecognizerState action callback on
// NsgoPanGate to the driver.GesturePhase to report and whether the pan remains
// active. Driving pan reports from UIKit's target-action instead of directly
// from touchesMoved:/touchesEnded: ensures a recognizer prevented by a scroll
// view or system gesture never emits a stray GestureBegan, and an externally
// cancelled recognizer always closes its active pan.
func panGatePhase(state int, active bool) (phase driver.GesturePhase, nextActive, ok bool) {
	switch state {
	case stateBegan:
		if active {
			return driver.GestureChanged, true, true
		}
		return driver.GestureBegan, true, true
	case stateChanged:
		if !active {
			return driver.GestureBegan, true, true
		}
		return driver.GestureChanged, true, true
	case stateEnded:
		if !active {
			return 0, false, false
		}
		return driver.GestureEnded, false, true
	case stateCancelled, stateFailed:
		if !active {
			return 0, false, false
		}
		return driver.GestureCancelled, false, true
	default:
		return 0, active, false
	}
}
