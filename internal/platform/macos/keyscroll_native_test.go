//go:build darwin && !ios

package macos

import (
	"testing"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// Up and down scroll the list on a page and leave the pages alone at the list's
// ends too, right turns to the next page, and Space is the press of a focused
// view in the list.
func TestKeyScrollTurnsPagesAlongTheirAxis(t *testing.T) {
	onMain(func() {
		loadAppKit()
		const width, height = 300, 200
		window := objc.ID(classWindow).Send(selAlloc).Send(
			sel("initWithContentRect:styleMask:backing:defer:"),
			apple.Rect(40, 40, width, height), uint(0), uint(2), false,
		)
		window.Send(sel("setReleasedWhenClosed:"), false)
		s := newSurface(Options{Width: width, Height: height}, false)
		s.window = window
		window.Send(sel("setContentView:"), s.native)
		defer func() {
			s.close()
			window.Send(sel("close"))
			window.Send(selRelease)
			delete(views, s.native)
			s.native.Send(selRelease)
		}()
		style := driver.DefaultViewStyle
		frame := driver.Bounds{Size: driver.Size{Width: width, Height: height}}
		pages := driver.ScrollConfig{Horizontal: true, ZoomScale: 1, Behavior: driver.ScrollBehavior{Paging: true}}
		list := driver.ScrollConfig{ZoomScale: 1}
		s.apply(&driver.MountBatch{Root: 1, Items: []driver.MountItem{
			{Kind: driver.ItemCreate, ID: 1, View: driver.KindView},
			{Kind: driver.ItemFrame, ID: 1, Frame: frame},
			{Kind: driver.ItemViewStyle, ID: 1, ViewStyle: &style},
			{Kind: driver.ItemCreate, ID: 2, View: driver.KindScroll},
			{Kind: driver.ItemInsert, ID: 2, Parent: 1},
			{Kind: driver.ItemFrame, ID: 2, Frame: frame},
			{Kind: driver.ItemViewStyle, ID: 2, ViewStyle: &style},
			{Kind: driver.ItemScrollConfig, ID: 2, Payload: &pages},
			{Kind: driver.ItemCreate, ID: 3, View: driver.KindScroll},
			{Kind: driver.ItemInsert, ID: 3, Parent: 2},
			{Kind: driver.ItemFrame, ID: 3, Frame: frame},
			{Kind: driver.ItemViewStyle, ID: 3, ViewStyle: &style},
			{Kind: driver.ItemScrollConfig, ID: 3, Payload: &list},
			{Kind: driver.ItemCreate, ID: 4, View: driver.KindView},
			{Kind: driver.ItemInsert, ID: 4, Parent: 3},
			{Kind: driver.ItemFrame, ID: 4, Frame: driver.Bounds{Size: driver.Size{Width: width, Height: 40}}},
			{Kind: driver.ItemViewStyle, ID: 4, ViewStyle: &style},
			{Kind: driver.ItemEvents, ID: 4, Events: 1 << driver.EventPress},
			{Kind: driver.ItemScrollContent, ID: 3, Size: driver.Size{Width: width, Height: 900}},
			{Kind: driver.ItemScrollContent, ID: 2, Size: driver.Size{Width: 3 * width, Height: height}},
		}})
		pager, row := s.views[2], s.views[3]
		for _, tc := range []struct {
			name       string
			horizontal bool
			dx, dy     driver.Points
			want       *view
		}{
			{"down", false, 0, 1, row},
			{"up at the top", false, 0, -1, nil},
			{"right", true, 1, 0, pager},
			{"left at the first page", true, -1, 0, nil},
		} {
			if got := s.keyScrollTargetFrom(row, tc.horizontal, tc.dx, tc.dy); got != tc.want {
				t.Errorf("%s scrolls %v, want %v", tc.name, got, tc.want)
			}
		}
		key := func(code uint16, characters string) objc.ID {
			return apple.KeyEvent(evKeyDown, 0, 0, objc.Send[int](window, sel("windowNumber")), characters, characters, false, code)
		}
		if !objc.Send[bool](window, sel("makeFirstResponder:"), s.views[4].native) {
			t.Fatal("the button did not take the focus")
		}
		if s.keyScroll(key(49, " ")) {
			t.Error("Space scrolled the list around the focused button")
		}
		if !s.keyScroll(key(125, "\uF701")) {
			t.Error("Down did not scroll the list around the focused button")
		}
		for i := range 3 {
			page := driver.Points(min(i+1, 2) * width)
			if turned := s.keyScroll(key(124, "\uF703")); turned != (i < 2) {
				t.Errorf("Right %d turned a page: %v", i+1, turned)
			}
			if to := pager.sc.phase.to; to != page {
				t.Errorf("Right %d goes to %v, want page %v", i+1, to, page)
			}
			if i == 1 {
				pager.moveTo(page - width/2)
				if !s.keyScroll(key(124, "\uF703")) || pager.sc.phase.kind != easing || pager.sc.phase.to != page {
					t.Error("repeating Right interrupted the turn to the last page")
				}
			}
			pager.moveTo(page)
		}
		row.moveTo(700)
		pager.moveTo(width)
		if got := s.keyScrollTargetFrom(row, false, 0, 1); got != nil {
			t.Errorf("Down at the list's end scrolls %v", got)
		}
	})
}
