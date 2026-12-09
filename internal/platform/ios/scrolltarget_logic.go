package ios

import "math"

// decelerationRate is UIScrollViewDecelerationRateNormal, the speed kept
// per millisecond.
const (
	decelerationRate = 0.998
	handMaxGlideDT   = 0.1
	handStopSpeed    = 10
)

// handShouldBeginDelta reports whether a drag velocity (dx, dy) is
// predominantly vertical and therefore eligible for vertical scroll handoff.
func handShouldBeginDelta(dx, dy float64) bool {
	return math.Abs(dy) > math.Abs(dx)
}

// handStretch applies UIKit's rubber-band damping past [start, end] when
// bounces is true and height > 0, or clamps to [start, end] otherwise.
func handStretch(y, start, end, height float64, bounces bool) float64 {
	if !bounces || height <= 0 {
		return min(max(y, start), end)
	}
	band := func(x float64) float64 { return (1 - 1/(x*0.55/height+1)) * height }
	switch {
	case y < start:
		return start - band(start-y)
	case y > end:
		return end + band(y-end)
	}
	return y
}

// handGlideStep advances a vertical glide by dt seconds under UIKit's normal
// deceleration rate. Non-positive dt ticks are ignored (step == false); large
// dt values are capped to avoid jumps after app suspension.
func handGlideStep(y, speed, dt, start, end float64) (nextY, nextSpeed float64, step, done bool) {
	if dt <= 0 {
		return y, speed, false, false
	}
	dt = min(dt, handMaxGlideDT)
	nextSpeed = speed * math.Pow(decelerationRate, dt*1000)
	raw := y + nextSpeed*dt
	edge := raw <= start || raw >= end
	nextY = min(max(raw, start), end)
	return nextY, nextSpeed, true, edge || math.Abs(nextSpeed) < handStopSpeed
}
