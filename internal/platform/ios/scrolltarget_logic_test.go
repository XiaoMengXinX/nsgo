package ios

import (
	"math"
	"testing"
)

func TestHandShouldBeginDelta(t *testing.T) {
	cases := []struct {
		dx, dy float64
		want   bool
	}{
		{0, 100, true},
		{10, -50, true},
		{50, 50, false},
		{80, 20, false},
		{0, 0, false},
	}
	for _, tc := range cases {
		if got := handShouldBeginDelta(tc.dx, tc.dy); got != tc.want {
			t.Errorf("handShouldBeginDelta(%v, %v) = %v, want %v", tc.dx, tc.dy, got, tc.want)
		}
	}
}

func TestHandStretch(t *testing.T) {
	if got := handStretch(50, 0, 200, 400, true); got != 50 {
		t.Fatalf("in-range stretch = %v, want 50", got)
	}
	top := handStretch(-100, 0, 200, 400, true)
	if !(top < 0 && top > -100) {
		t.Fatalf("top rubber band = %v, want in (-100, 0)", top)
	}
	bottom := handStretch(300, 0, 200, 400, true)
	if !(bottom > 200 && bottom < 300) {
		t.Fatalf("bottom rubber band = %v, want in (200, 300)", bottom)
	}
	if got := handStretch(-100, 0, 200, 400, false); got != 0 {
		t.Fatalf("non-bouncing top clamp = %v, want 0", got)
	}
	if got := handStretch(300, 0, 200, 400, false); got != 200 {
		t.Fatalf("non-bouncing bottom clamp = %v, want 200", got)
	}
	if got := handStretch(-50, 0, 200, 0, true); math.IsNaN(got) || got != 0 {
		t.Fatalf("zero-height guard = %v, want 0", got)
	}
}

func TestHandGlideStep(t *testing.T) {
	// Non-positive dt is ignored cleanly.
	y, speed, step, done := handGlideStep(50, 500, 0, 0, 200)
	if step || done || y != 50 || speed != 500 {
		t.Fatalf("dt=0 -> (%v, %v, %v, %v)", y, speed, step, done)
	}
	// Normal frame advances and decays speed without finishing yet.
	y, speed, step, done = handGlideStep(50, 500, 1.0/120.0, 0, 200)
	if !step || done || !(y > 50 && y < 60) || !(speed > 0 && speed < 500) {
		t.Fatalf("normal step -> (%v, %v, %v, %v)", y, speed, step, done)
	}
	// Huge dt is clamped to handMaxGlideDT so background pauses do not jump arbitrarily far.
	yClamped, _, stepClamped, _ := handGlideStep(50, 200, 5.0, 0, 1000)
	yMax, _, _, _ := handGlideStep(50, 200, handMaxGlideDT, 0, 1000)
	if !stepClamped || yClamped != yMax {
		t.Fatalf("clamped dt -> %v, want %v", yClamped, yMax)
	}
	// Hitting an edge clamps and marks done.
	y, _, step, done = handGlideStep(195, 500, 0.05, 0, 200)
	if !step || !done || y != 200 {
		t.Fatalf("edge hit -> (%v, %v, %v)", y, step, done)
	}
	// Below rest threshold marks done.
	_, _, step, done = handGlideStep(50, 9, 1.0/60.0, 0, 200)
	if !step || !done {
		t.Fatalf("slow rest -> (step=%v, done=%v)", step, done)
	}
}
