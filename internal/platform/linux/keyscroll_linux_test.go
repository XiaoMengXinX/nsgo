//go:build linux && !android

package linux

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// Up and down leave the pages a list is on alone, at the list's ends too, while
// left and right turn them.
func TestPickKeyScrollViewTurnsPagesAlongTheirAxis(t *testing.T) {
	frame := driver.Bounds{Size: driver.Size{Width: 300, Height: 200}}
	pager := &view{kind: driver.KindScroll, frame: frame, size: driver.Size{Width: 900, Height: 200},
		offset: driver.Point{X: 300}, scroll: &driver.ScrollConfig{Horizontal: true, Behavior: driver.ScrollBehavior{Paging: true}}}
	list := &view{kind: driver.KindScroll, frame: frame, size: driver.Size{Width: 300, Height: 900}, scroll: &driver.ScrollConfig{}}
	chain := []*view{list, pager}
	for _, tc := range []struct {
		name       string
		at         driver.Points
		horizontal bool
		sign       driver.Points
		want       *view
	}{
		{"down", 0, false, 1, list},
		{"up at the top", 0, false, -1, nil},
		{"down at the end", 700, false, 1, nil},
		{"right", 0, true, 1, pager},
		{"left", 0, true, -1, pager},
	} {
		list.offset.Y = tc.at
		if got := pickKeyScrollView(chain, tc.horizontal, tc.sign, true); got != tc.want {
			t.Errorf("%s scrolls %p, want %p (list %p, pager %p)", tc.name, got, tc.want, list, pager)
		}
	}
}
