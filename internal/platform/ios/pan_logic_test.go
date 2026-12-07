package ios

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestPanGatePhase(t *testing.T) {
	cases := []struct {
		name       string
		state      int
		active     bool
		wantPhase  driver.GesturePhase
		wantActive bool
		wantOK     bool
	}{
		{"began starts inactive pan", stateBegan, false, driver.GestureBegan, true, true},
		{"changed follows active pan", stateChanged, true, driver.GestureChanged, true, true},
		{"ended closes active pan", stateEnded, true, driver.GestureEnded, false, true},
		{"cancelled closes active pan", stateCancelled, true, driver.GestureCancelled, false, true},
		{"failed closes active pan as cancelled", stateFailed, true, driver.GestureCancelled, false, true},
		{"failed before began emits nothing", stateFailed, false, 0, false, false},
		{"cancelled before began emits nothing", stateCancelled, false, 0, false, false},
		{"ended before began emits nothing", stateEnded, false, 0, false, false},
		{"possible emits nothing", statePossible, false, 0, false, false},
		{"duplicate began reports changed", stateBegan, true, driver.GestureChanged, true, true},
		{"changed without began starts pan", stateChanged, false, driver.GestureBegan, true, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			phase, nextActive, ok := panGatePhase(tc.state, tc.active)
			if phase != tc.wantPhase || nextActive != tc.wantActive || ok != tc.wantOK {
				t.Fatalf("panGatePhase(%d, %v) = (%v, %v, %v), want (%v, %v, %v)",
					tc.state, tc.active, phase, nextActive, ok, tc.wantPhase, tc.wantActive, tc.wantOK)
			}
		})
	}
}
