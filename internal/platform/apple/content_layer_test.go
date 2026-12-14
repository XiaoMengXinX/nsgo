//go:build darwin

package apple

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestCanDisplayContent(t *testing.T) {
	// Nil callbacks expose any unnecessary ancestor walk.
	if CanDisplayContent(false, true, false, false, nil, nil, nil, nil) {
		t.Fatal("hidden text was displayed")
	}
	if !CanDisplayContent(true, true, true, false, nil, nil, nil, nil) {
		t.Fatal("visible text was skipped")
	}
	frame := func() CGRect { return BoundsRect(driver.Bounds{Size: driver.Size{Width: 100, Height: 30}}) }
	if !CanDisplayContent(true, true, false, false, frame, func() float64 { return 2 }, nil, nil) {
		t.Fatal("small text awaiting its first layer was skipped")
	}
	clip := func() bool { return true }
	visible := func() (driver.Bounds, bool) { return driver.Bounds{}, false }
	if CanDisplayContent(true, true, true, true, nil, nil, clip, visible) {
		t.Fatal("oversized text with an empty clip was displayed")
	}
}
