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
	w := &window{ticking: true, animator: driver.NewAnimator(func(driver.Event) {})}
	v := &view{wheeling: &scrollbar.OffsetAnimation{To: driver.Point{Y: 48}}}
	w.wheelTurned(v, 48)
	w.stopWheelScrolls([]*view{v}, nil)
	if v.wheeling != nil || v.wheel != nil || v.offset != (driver.Point{}) {
		t.Fatal("precise input retained pending motion at the displayed edge")
	}
	if w.frames[0](time.Now().Add(time.Second)) {
		t.Fatal("precise input left the previous wheel's settlement active")
	}
}

func TestStoppedWheelSettlesViewsTheTurnLeaves(t *testing.T) {
	w := &window{ticking: true, animator: driver.NewAnimator(func(driver.Event) {})}
	paging := driver.ScrollConfig{Behavior: driver.ScrollBehavior{Paging: true}}
	outer := &view{
		scroll: paging, frame: driver.Bounds{Size: driver.Size{Height: 100}}, size: driver.Size{Height: 500},
		offset: driver.Point{Y: 130}, wheeling: &scrollbar.OffsetAnimation{From: driver.Point{Y: 100}, To: driver.Point{Y: 200}},
	}
	inner := &view{
		scroll: paging, frame: driver.Bounds{Size: driver.Size{Height: 100}}, size: driver.Size{Height: 500},
		offset: driver.Point{Y: 130}, wheeling: &scrollbar.OffsetAnimation{From: driver.Point{Y: 100}, To: driver.Point{Y: 200}},
	}
	w.wheelTurned(outer, 48)
	w.stopWheelScrolls([]*view{outer, inner}, inner)
	if outer.wheeling != nil || outer.scrolling == nil || outer.scrolling.To != (driver.Point{Y: 100}) {
		t.Fatalf("outer left mid-page: wheeling %v, snap %+v", outer.wheeling, outer.scrolling)
	}
	if inner.wheeling != nil || inner.scrolling != nil {
		t.Fatalf("the turn's own target settled early: wheeling %v, snap %+v", inner.wheeling, inner.scrolling)
	}
}
