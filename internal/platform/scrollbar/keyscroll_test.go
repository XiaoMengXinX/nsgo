package scrollbar

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestDesktopKeyScrollDelegatesVerticalDocumentEdgesBeforeMoving(t *testing.T) {
	var pos driver.Points
	var interrupted, reported, rested, animated int
	var events []struct {
		m        driver.KeyMove
		postMove bool
	}
	host := func(horizontal, zooms, reduce bool) DesktopKeyScrollHost {
		return DesktopKeyScrollHost{
			Horizontal:   horizontal,
			Zooms:        zooms,
			ReduceMotion: reduce,
			Base:         pos,
			Viewport:     300,
			Lo:           0,
			Hi:           99700,
			Interrupt:    func() { interrupted++ },
			MoveTo: func(to driver.Points) bool {
				moved := pos != to
				pos = to
				return moved
			},
			AnimateTo: func(to driver.Points, d time.Duration) {
				animated++
				pos = to
			},
			Rest:   func() { rested++ },
			Report: func() { reported++ },
			KeyScrolled: func(m driver.KeyMove, postMove bool) {
				events = append(events, struct {
					m        driver.KeyMove
					postMove bool
				}{m, postMove})
			},
		}
	}

	// Vertical End on non-zooming scroll view delegates to core BEFORE moving.
	DesktopKeyScroll(host(false, false, false), driver.KeyMove{Kind: driver.KeyMoveEnd}, false)
	if pos != 0 || animated != 0 || interrupted != 1 || reported != 1 {
		t.Fatalf("vertical End moved locally: pos=%v animated=%d interrupted=%d reported=%d", pos, animated, interrupted, reported)
	}
	if len(events) != 1 || events[0].m.Kind != driver.KeyMoveEnd || events[0].postMove {
		t.Fatalf("vertical End events = %+v, want pre-move KeyMoveEnd", events)
	}

	// PageDown animates locally and reports postMove=true.
	DesktopKeyScroll(host(false, false, false), driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}, false)
	if animated != 1 || pos != 300*driver.Points(driver.KeyScrollPage) {
		t.Fatalf("PageDown: animated=%d pos=%v", animated, pos)
	}
	if len(events) != 2 || !events[1].postMove {
		t.Fatalf("PageDown events = %+v, want postMove=true", events)
	}

	// Horizontal End from far away (> 3 viewports) jumps immediately and rests.
	pos = 0
	DesktopKeyScroll(host(true, false, false), driver.KeyMove{Kind: driver.KeyMoveEnd}, false)
	if pos != 99700 || rested != 1 || animated != 1 {
		t.Fatalf("far horizontal End: pos=%v rested=%d animated=%d", pos, rested, animated)
	}
	// Repeating End at the same offset does not emit a second Rest.
	DesktopKeyScroll(host(true, false, false), driver.KeyMove{Kind: driver.KeyMoveEnd}, false)
	if rested != 1 {
		t.Fatalf("repeated End at edge rested %d times, want 1", rested)
	}

	// Near horizontal End (<= 3 viewports) animates when motion is enabled.
	pos = 99500
	DesktopKeyScroll(host(true, false, false), driver.KeyMove{Kind: driver.KeyMoveEnd}, false)
	if animated != 2 || pos != 99700 {
		t.Fatalf("near horizontal End: animated=%d pos=%v", animated, pos)
	}
}

func TestDesktopKeyScrollStopsAtSnapPoints(t *testing.T) {
	line := driver.KeyMove{Kind: driver.KeyMovePoints, Delta: float32(driver.KeyScrollLine)}
	back := driver.KeyMove{Kind: driver.KeyMovePoints, Delta: -float32(driver.KeyScrollLine)}
	page := driver.KeyMove{Kind: driver.KeyMovePages, Delta: 1}
	pageBack := driver.KeyMove{Kind: driver.KeyMovePages, Delta: -1}
	end := driver.KeyMove{Kind: driver.KeyMoveEnd}
	pages := driver.ScrollBehavior{Paging: true}
	items := driver.ScrollBehavior{SnapToInterval: 100}
	for _, tc := range []struct {
		name     string
		behavior driver.ScrollBehavior
		zooms    bool
		base     driver.Points
		move     driver.KeyMove
		want     driver.Points
	}{
		{"line without snapping", driver.ScrollBehavior{}, false, 0, line, 40},
		{"line turns a page", pages, false, 0, line, 300},
		{"line back turns a page", pages, false, 600, back, 300},
		{"line from between pages", pages, false, 310, line, 600},
		{"page key turns one page", pages, false, 300, page, 600},
		{"page key back turns one page", pages, false, 300, pageBack, 0},
		{"last page is short", pages, false, 600, page, 700},
		{"end", pages, false, 0, end, 700},
		{"line goes to the next item", items, false, 100, line, 200},
		{"page key goes items on", items, false, 100, page, 400},
		{"page key back goes items back", items, false, 400, pageBack, 100},
		{"zoomed content does not snap", pages, true, 0, line, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := tc.base
			DesktopKeyScroll(DesktopKeyScrollHost{
				Horizontal:  true,
				Zooms:       tc.zooms,
				Base:        tc.base,
				Viewport:    300,
				Hi:          700,
				Behavior:    tc.behavior,
				Interrupt:   func() {},
				AnimateTo:   func(to driver.Points, _ time.Duration) { at = to },
				KeyScrolled: func(driver.KeyMove, bool) {},
			}, tc.move, false)
			if at != tc.want {
				t.Fatalf("from %v to %v, want %v", tc.base, at, tc.want)
			}
		})
	}
}

func TestDesktopKeyScrollRepeatsAtPageEdges(t *testing.T) {
	for _, delta := range []float32{-float32(driver.KeyScrollLine), float32(driver.KeyScrollLine)} {
		var interrupts, animations, reports int
		h := DesktopKeyScrollHost{
			Horizontal: true, Base: 300, Viewport: 300, Hi: 600,
			Behavior:    driver.ScrollBehavior{Paging: true},
			Interrupt:   func() { interrupts++ },
			KeyScrolled: func(driver.KeyMove, bool) { reports++ },
		}
		h.AnimateTo = func(to driver.Points, _ time.Duration) {
			animations++
			h.Base = to // The next key starts from the animation's destination.
		}
		move := driver.KeyMove{Kind: driver.KeyMovePoints, Delta: delta}
		DesktopKeyScroll(h, move, false)
		DesktopKeyScroll(h, move, false)
		if interrupts != 1 || animations != 1 || reports != 2 {
			t.Errorf("repeating %v: %d interrupts, %d animations, %d reports", delta, interrupts, animations, reports)
		}
		move.Delta = -delta
		DesktopKeyScroll(h, move, false)
		if h.Base != 300 || interrupts != 2 || animations != 2 {
			t.Errorf("reversing %v: destination %v, %d interrupts, %d animations", delta, h.Base, interrupts, animations)
		}
	}
}

func TestPlatformKeyMoveMappings(t *testing.T) {
	// Windows: Home, Ctrl+End, Shift+Space, Left; Alt+Left rejected.
	if h, m, ok := WindowsKeyMove(0x24, false, false, false, false); !ok || h || m.Kind != driver.KeyMoveStart {
		t.Fatalf("Windows Home = (%v, %+v, %v)", h, m, ok)
	}
	if h, m, ok := WindowsKeyMove(0x23, false, true, false, false); !ok || h || m.Kind != driver.KeyMoveEnd {
		t.Fatalf("Windows Ctrl+End = (%v, %+v, %v)", h, m, ok)
	}
	if h, m, ok := WindowsKeyMove(0x20, true, false, false, false); !ok || h || m.Kind != driver.KeyMovePages || m.Delta != -1 {
		t.Fatalf("Windows Shift+Space = (%v, %+v, %v)", h, m, ok)
	}
	if _, _, ok := WindowsKeyMove(0x25, false, false, true, false); ok {
		t.Fatal("Windows Alt+Left unexpectedly mapped to scroll")
	}

	// Linux: Home, KP_End, Space, Right; Ctrl+Down rejected.
	if h, m, ok := LinuxKeyMove(0xff50, false, false, false, false); !ok || h || m.Kind != driver.KeyMoveStart {
		t.Fatalf("Linux Home = (%v, %+v, %v)", h, m, ok)
	}
	if h, m, ok := LinuxKeyMove(0xff9c, false, false, false, false); !ok || h || m.Kind != driver.KeyMoveEnd {
		t.Fatalf("Linux KP_End = (%v, %+v, %v)", h, m, ok)
	}
	if _, _, ok := LinuxKeyMove(0xff54, false, true, false, false); ok {
		t.Fatal("Linux Ctrl+Down unexpectedly mapped to scroll")
	}

	// macOS: Cmd+Up/Down -> Home/End, Opt+Up/Down -> PageUp/PageDown.
	if h, m, ok := MacOSKeyMove(126, false, true, false, false); !ok || h || m.Kind != driver.KeyMoveStart {
		t.Fatalf("macOS Cmd+Up = (%v, %+v, %v)", h, m, ok)
	}
	if h, m, ok := MacOSKeyMove(125, false, true, false, false); !ok || h || m.Kind != driver.KeyMoveEnd {
		t.Fatalf("macOS Cmd+Down = (%v, %+v, %v)", h, m, ok)
	}
	if h, m, ok := MacOSKeyMove(126, false, false, true, false); !ok || h || m.Kind != driver.KeyMovePages || m.Delta != -1 {
		t.Fatalf("macOS Opt+Up = (%v, %+v, %v)", h, m, ok)
	}
	if h, m, ok := MacOSKeyMove(125, false, false, true, false); !ok || h || m.Kind != driver.KeyMovePages || m.Delta != 1 {
		t.Fatalf("macOS Opt+Down = (%v, %+v, %v)", h, m, ok)
	}
	if _, _, ok := MacOSKeyMove(123, false, true, false, false); ok {
		t.Fatal("macOS Cmd+Left unexpectedly mapped to scroll")
	}

	// Web: Home, End, ArrowDown.
	if h, m, ok := WebKeyMove("End", false, false, false, false); !ok || h || m.Kind != driver.KeyMoveEnd {
		t.Fatalf("Web End = (%v, %+v, %v)", h, m, ok)
	}
}
