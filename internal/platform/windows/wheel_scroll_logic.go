package windows

import (
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/scrollbar"
)

// wheelScrollCandidate accumulates notches against the pending destination so
// fast turns keep their distance and chain once that destination reaches an edge.
// A reversal starts at the displayed offset and cancels the pending movement,
// including when the reversed turn cannot move this view at all.
func wheelScrollCandidate(c scrollCandidate, motion *scrollbar.OffsetAnimation, delta driver.Point, horizontalFallback bool) (candidate scrollCandidate, reversed bool) {
	if motion == nil {
		return c, false
	}
	dx, dy := delta.X, delta.Y
	if !c.scroll.Zooms() {
		if c.scroll.Horizontal {
			if dx == 0 && horizontalFallback {
				dx = dy
			}
			dy = 0
		} else {
			dx = 0
		}
	}
	if (motion.To.X-c.offset.X)*dx < 0 || (motion.To.Y-c.offset.Y)*dy < 0 {
		return c, true
	}
	if c.scroll.Zooms() {
		c.offset = scrollbar.ClampZoomOffset(&c.scroll, c.frame, c.content, motion.To, c.zoom)
	} else {
		c.offset = scrollbar.Clamp(&c.scroll, c.frame, c.content, motion.To)
	}
	return c, false
}

// wheelScrollOffset uses the existing scroll duration with an ease-out curve:
// a notch responds on the first frame without adding inertia to precise input.
func wheelScrollOffset(motion *scrollbar.OffsetAnimation, now time.Time) (driver.Point, bool) {
	x := min(max(float64(now.Sub(motion.Start))/float64(scrollbar.Animation), 0), 1)
	e := driver.Points(scrollbar.EaseOut(x))
	return driver.Point{
		X: motion.From.X + (motion.To.X-motion.From.X)*e,
		Y: motion.From.Y + (motion.To.Y-motion.From.Y)*e,
	}, x >= 1
}
