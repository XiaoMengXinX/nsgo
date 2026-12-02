package windows

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/scrollbar"
)

func TestWheelScrollWaitsBeforeSnapAndCancels(t *testing.T) {
	w := &window{ticking: true}
	v := &view{wheeling: &scrollbar.OffsetAnimation{To: driver.Point{Y: 48}}}
	w.wheelTurned(v, 48)
	if len(w.frames) != 1 {
		t.Fatalf("wheel registered %d frame clients", len(w.frames))
	}
	w.wheelTurned(v, 48)
	if len(w.frames) != 1 {
		t.Fatal("repeated notch registered another settlement")
	}
	callback := w.frames[0]
	if !callback(time.Now().Add(time.Second)) {
		t.Fatal("wheel settled before its displayed motion finished")
	}
	w.interruptScroll(v)
	if v.wheeling != nil || v.wheel != nil || callback(time.Now().Add(time.Second)) {
		t.Fatal("interrupted scroll retained motion or pending settlement")
	}
	w.wheelTurned(v, -48)
	if callback(time.Now().Add(time.Second)) {
		t.Fatal("new wheel sequence revived the old settlement")
	}
}

func TestPreciseScrollCancelsPendingWheelAtEdge(t *testing.T) {
	w := &window{ticking: true}
	v := &view{wheeling: &scrollbar.OffsetAnimation{To: driver.Point{Y: 48}}}
	w.wheelTurned(v, 48)
	w.stopWheelScrolls([]*view{v})
	if v.wheeling != nil || v.wheel != nil || v.offset != (driver.Point{}) {
		t.Fatal("precise input retained pending motion at the displayed edge")
	}
	if w.frames[0](time.Now().Add(time.Second)) {
		t.Fatal("precise input left the previous wheel's settlement active")
	}
}
