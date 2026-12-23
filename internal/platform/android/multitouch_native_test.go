//go:build android && nsgotest

package android

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// awaitScroll waits until the view at at scrolls, or does not, as scrolls says: the layout reached the platform.
func awaitScroll(t *testing.T, s *testSurface, at driver.Point, scrolls string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		s.Sync()
		ready, err := s.ask(map[string]any{"op": "scroll-ready", "x": at.X, "y": at.Y})
		if err != nil {
			t.Fatal(err)
		}
		if ready == scrolls {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("scroll-ready stayed %s", ready)
		}
	}
}

// openRefreshable opens a refreshable list of 60 pressable rows, 100 points tall each, which setCount changes; pulled is how far the content is pulled down.
func openRefreshable(t *testing.T) (s *testSurface, setCount func(int), presses, drags, pulled *atomic.Int32) {
	t.Helper()
	presses, drags, pulled = new(atomic.Int32), new(atomic.Int32), new(atomic.Int32)
	var rows *core.Signal[int]
	var scope *core.Scope
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		rows, scope = core.NewSignal(cx, 60), cx
		return core.List{
			Count: rows.Get, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			OnRefresh: func() {}, Refreshing: func() bool { return false },
			OnScroll:          func(e core.ScrollEvent) { pulled.Store(int32(-e.Offset.Y)) },
			OnScrollDragStart: func(core.ScrollEvent) { drags.Add(1) },
			Row: func(*core.Scope, core.ListRow) core.Node {
				return core.View{
					Style: core.Style{Height: core.Pt(100)}, Role: core.RoleButton,
					OnPress:  func(core.PressEvent) { presses.Add(1) },
					Children: []core.Node{core.Text{Content: "Row"}},
				}
			},
		}
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s = surface.(*testSurface)
	awaitScroll(t, s, driver.Point{X: 100, Y: 100}, "true")
	return s, func(n int) {
		scope.Post(func() { rows.Set(n) })
		awaitScroll(t, s, driver.Point{X: 100, Y: 100}, "false")
	}, presses, drags, pulled
}

// pullWithTwoFingers pulls a list too short to scroll down with a second finger already resting on it, then lifts the first: ScrollView, which leaves a view that cannot scroll alone, must still know the fingers of the touch the pull took.
func pullWithTwoFingers(t *testing.T) {
	s, setCount, _, drags, _ := openRefreshable(t)
	setCount(2)
	frames := [][]pointer{{{0, 100, 60}}, {{0, 100, 60}, {1, 250, 150}}}
	for y := driver.Points(70); y <= 160; y += 10 {
		frames = append(frames, []pointer{{0, 100, y}, {1, 250, 150}})
	}
	frames = append(frames, []pointer{{1, 250, 150}})
	if err := s.do(map[string]any{"op": "fingers", "frames": frames}); err != nil {
		t.Fatal(err)
	}
	s.Sync()
	if drags.Load() != 1 {
		t.Errorf("the pull reported %d drag starts, want 1", drags.Load())
	}
}

// tapAfterPull pulls a list that scrolls, lets it become too short to scroll, and taps a row with a finger that trembles: the pull's drag ended with its touch, so the tap is the row's.
func tapAfterPull(t *testing.T) {
	s, setCount, presses, _, pulled := openRefreshable(t)
	if err := s.do(map[string]any{"op": "drag", "path": []driver.Point{{X: 100, Y: 100}, {X: 100, Y: 180}}}); err != nil {
		t.Fatal(err)
	}
	setCount(2)
	for deadline := time.Now().Add(5 * time.Second); pulled.Load() != 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s.Sync()
	}
	if err := s.do(map[string]any{"op": "fingers", "frames": [][]pointer{{{0, 100, 50}}, {{0, 101, 51}}, {{0, 101, 51}}}}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); presses.Load() == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s.Sync()
	}
	if presses.Load() != 1 {
		t.Errorf("the tap after the pull pressed %d rows, want 1", presses.Load())
	}
}

// scrollTargetSecondFinger drags a view whose ScrollTarget is a list with fingers whose ids are not 0, as while another finger holds something else, and lifts one of two: the list takes the drag and knows its fingers.
func scrollTargetSecondFinger(t *testing.T) {
	l := openTargeted(t, &targeted{})
	held := pointer{0, 50, 50}
	frames := [][]pointer{{held}, {held, {1, 100, 280}}, {held, {1, 100, 280}, {2, 200, 280}}}
	for y := driver.Points(270); y >= 150; y -= 10 {
		frames = append(frames, []pointer{held, {1, 100, y}, {2, 200, y}})
	}
	frames = append(frames, []pointer{held, {1, 100, 150}}, []pointer{held})
	if err := l.s.do(map[string]any{"op": "fingers", "frames": frames}); err != nil {
		t.Fatal(err)
	}
	l.s.Sync()
	if l.offset.Load() < 80 {
		t.Errorf("the drag over the header scrolled the list to %d, want over 80", l.offset.Load())
	}
}

// sheet is a list in a sheet whose pan takes the list's drag over at its top (PanScrollHandoff), with the list's offset and drags, and how many pans ended.
type sheet struct {
	s                           *testSurface
	offset, starts, ends, ended atomic.Int32
}

// openSheet opens it. Past the offset off, 0 for never, the view around the sheet takes no touches.
func openSheet(t *testing.T, off int32) *sheet {
	t.Helper()
	h := &sheet{}
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		drag, none := core.NewAnimatedValue(cx, 0), core.NewSignal(cx, false)
		return core.View{StyleFunc: func() core.Style {
			if none.Get() {
				return core.Style{PointerEvents: core.PointerEventsNone}
			}
			return core.Style{}
		}, Children: []core.Node{core.View{
			PanActivation: core.PanActivation{ActiveOffsetY: 8, FailOffsetX: 12}, PanScrollHandoff: true,
			PanValues: core.AnimatedXY{Y: drag},
			OnPan: func(e core.PanEvent) {
				if e.Phase == core.GestureEnded || e.Phase == core.GestureCancelled {
					h.ended.Add(1)
				}
			},
			Style: core.Style{Width: core.Pct(100), Height: core.Pt(400), Animated: &core.AnimatedStyle{TranslateY: drag}},
			Children: []core.Node{core.List{
				Count: func() int { return 60 }, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				OnScroll: func(e core.ScrollEvent) {
					h.offset.Store(int32(e.Offset.Y))
					if off > 0 && int32(e.Offset.Y) > off {
						none.Set(true)
					}
				},
				OnScrollDragStart: func(core.ScrollEvent) { h.starts.Add(1) },
				OnScrollDragEnd:   func(core.ScrollEvent) { h.ends.Add(1) },
				Row: func(*core.Scope, core.ListRow) core.Node {
					return core.View{Style: core.Style{Height: core.Pt(100)}, Role: core.RoleButton, OnPress: func(core.PressEvent) {}}
				},
			}},
		}}}
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h.s = surface.(*testSurface)
	awaitScroll(t, h.s, driver.Point{X: 100, Y: 200}, "true")
	return h
}

// handoffLift drags a scrolled list in a sheet down past its top, where the sheet's pan takes the drag, and lifts that finger at the next event while another stays: the list hears no more of a touch it was cancelled in.
func handoffLift(t *testing.T) {
	h := openSheet(t, 0)
	if err := h.s.do(map[string]any{"op": "drag", "path": []driver.Point{{X: 100, Y: 200}, {X: 100, Y: 150}}}); err != nil {
		t.Fatal(err)
	}
	h.s.Sync()
	at := driver.Points(h.offset.Load())
	if at < 10 {
		t.Fatalf("the list scrolled to %v before the pull", at)
	}
	held := pointer{1, 250, 300}
	frames := [][]pointer{{{0, 100, 100}}, {{0, 100, 100}, held}}
	for y := driver.Points(110); y <= 100+at; y += 10 {
		frames = append(frames, []pointer{{0, 100, y}, held})
	}
	// The step that crosses the top, then the lift.
	frames = append(frames, []pointer{{0, 100, 100 + at + 40}, held}, []pointer{held}, []pointer{held})
	if err := h.s.do(map[string]any{"op": "fingers", "frames": frames}); err != nil {
		t.Fatal(err)
	}
	h.s.Sync()
	if h.offset.Load() != 0 || h.ended.Load() != 1 {
		t.Errorf("the pull left the list at %d and ended %d pans, want 0 and 1", h.offset.Load(), h.ended.Load())
	}
}

// noScrollEnds holds two fingers on a row of a horizontal scroll view whose NoScroll ends meanwhile, then lifts them: the view leaves alone a touch it did not see start.
func noScrollEnds(t *testing.T) {
	var laidOut, ended atomic.Bool
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		still := core.NewSignal(cx, true)
		return core.Scroll{
			Horizontal: true, Style: core.Style{Width: core.Pct(100), Height: core.Pt(300)},
			OnLayout:     func(core.Bounds) { laidOut.Store(true) },
			BehaviorFunc: func() core.ScrollBehavior { return core.ScrollBehavior{NoScroll: still.Get()} },
			Children: []core.Node{core.View{
				Style: core.Style{Width: core.Pt(1000), Height: core.Pct(100)}, Role: core.RoleButton,
				OnPress: func(core.PressEvent) {},
				OnPressDown: func(core.PressEvent) {
					// Once both fingers are down.
					cx.AfterFunc(200*time.Millisecond, func() { still.Set(false); ended.Store(true) })
				},
			}},
		}
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := surface.(*testSurface)
	for deadline := time.Now().Add(5 * time.Second); !laidOut.Load() && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	s.Sync()
	frames := [][]pointer{{{0, 100, 100}}}
	for range 60 {
		frames = append(frames, []pointer{{0, 100, 100}, {1, 250, 200}})
	}
	if err := s.do(map[string]any{"op": "fingers", "frames": frames}); err != nil {
		t.Fatal(err)
	}
	s.Sync()
	if !ended.Load() {
		t.Error("the press did not end NoScroll during the touch")
	}
}

// targeted is a list of 60 rows, 100 points tall each, under a header 100 to 300 points down whose ScrollTarget is the list.
type targeted struct {
	s                               *testSurface
	offset, starts, ends, refreshes atomic.Int32
	// Past at, or a pull of -at, the header goes away, or with off all of it PointerEventsNone, or with offList the list.
	at           int32
	off, offList bool
}

func openTargeted(t *testing.T, l *targeted) *targeted {
	t.Helper()
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		var list core.Ref
		header, off := core.NewSignal(cx, true), core.NewSignal(cx, false)
		refreshing := core.NewSignal(cx, false)
		return core.View{StyleFunc: func() core.Style {
			s := core.Style{Width: core.Pct(100), Height: core.Pct(100)}
			if off.Get() && !l.offList {
				s.PointerEvents = core.PointerEventsNone
			}
			return s
		}, Children: []core.Node{
			core.View{Style: core.Style{Height: core.Pt(100)}, Role: core.RoleButton, OnPress: func(core.PressEvent) {}},
			core.Show{When: header.Get, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(200)}, ScrollTarget: func() *core.Ref { return &list }}
			}},
			core.List{
				Ref: &list, Count: func() int { return 60 }, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				StyleFunc: func() core.Style {
					if off.Get() && l.offList {
						return core.Style{PointerEvents: core.PointerEventsNone}
					}
					return core.Style{}
				},
				OnRefresh: func() {
					l.refreshes.Add(1)
					refreshing.Set(true)
					cx.AfterFunc(100*time.Millisecond, func() { refreshing.Set(false) })
				},
				Refreshing: refreshing.Get,
				OnScroll: func(e core.ScrollEvent) {
					y := int32(e.Offset.Y)
					l.offset.Store(y)
					if l.at > 0 && y > l.at || l.at < 0 && y < l.at {
						header.Set(l.off || l.offList)
						off.Set(l.off || l.offList)
					}
				},
				OnScrollDragStart: func(core.ScrollEvent) { l.starts.Add(1) },
				OnScrollDragEnd:   func(core.ScrollEvent) { l.ends.Add(1) },
				Row: func(*core.Scope, core.ListRow) core.Node {
					return core.View{Style: core.Style{Height: core.Pt(100)}, Role: core.RoleButton, OnPress: func(core.PressEvent) {}}
				},
			},
		}}
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	l.s = surface.(*testSurface)
	awaitScroll(t, l.s, driver.Point{X: 100, Y: 350}, "true")
	return l
}

// check waits for the list to end its drags and close its pull, and holds it to the drags and refreshes wanted.
func (l *targeted) check(t *testing.T, starts, refreshes int32) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); (l.ends.Load() < l.starts.Load() || l.offset.Load() < 0) && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		l.s.Sync()
	}
	if l.starts.Load() != starts || l.ends.Load() != starts {
		t.Errorf("%d drags started and %d ended, want %d", l.starts.Load(), l.ends.Load(), starts)
	}
	if l.offset.Load() < 0 {
		t.Errorf("the pull stayed open at %d", l.offset.Load())
	}
	if l.refreshes.Load() != refreshes {
		t.Errorf("refreshed %d times, want %d", l.refreshes.Load(), refreshes)
	}
}

func doFingers(t *testing.T, s *testSurface, frames [][]pointer) {
	t.Helper()
	if err := s.do(map[string]any{"op": "fingers", "frames": frames}); err != nil {
		t.Fatal(err)
	}
	s.Sync()
}

// headerDragsHeldList lands a finger on the header, holds the list with two more, then drags the header and lifts the list's one by one: the list is theirs, so the header moves nothing, now or once they lift.
func headerDragsHeldList(t *testing.T) {
	l := openTargeted(t, &targeted{})
	a, b := pointer{1, 100, 400}, pointer{2, 250, 450}
	frames := [][]pointer{{{0, 150, 280}}, {{0, 150, 280}, a}, {{0, 150, 280}, a, b}}
	for y := driver.Points(270); y >= 200; y -= 10 {
		frames = append(frames, []pointer{{0, 150, y}, a, b})
	}
	frames = append(frames, []pointer{{0, 150, 200}, a}, []pointer{{0, 150, 200}})
	for y := driver.Points(190); y >= 120; y -= 10 {
		frames = append(frames, []pointer{{0, 150, y}})
	}
	doFingers(t, l.s, frames)
	if l.offset.Load() != 0 {
		t.Errorf("the header scrolled the held list to %d, want 0", l.offset.Load())
	}
}

// listTakesHeaderDrag drags the header with two fingers, then the list with a third while one of them lifts: the list follows the finger on itself.
func listTakesHeaderDrag(t *testing.T) {
	l := openTargeted(t, &targeted{})
	b := pointer{1, 250, 200}
	frames := [][]pointer{{{0, 100, 280}}, {{0, 100, 280}, b}}
	for y := driver.Points(270); y >= 230; y -= 10 {
		frames = append(frames, []pointer{{0, 100, y}, b})
	}
	a := pointer{0, 100, 230}
	frames = append(frames, []pointer{a, b, {2, 150, 600}}, []pointer{b, {2, 150, 600}})
	for y := driver.Points(590); y >= 400; y -= 10 {
		frames = append(frames, []pointer{b, {2, 150, y}})
	}
	doFingers(t, l.s, frames)
	if l.offset.Load() < 150 {
		t.Errorf("the finger on the list scrolled it to %d, want over 150", l.offset.Load())
	}
}

// targetAroundOrInside drags with a second finger down, in steps finer than a pixel, on a list whose touches a view with that list as its ScrollTarget sees too: a view in its rows, or one around it. The drag stays the list's, which scrolls and knows its fingers.
func targetAroundOrInside(t *testing.T, inside bool) {
	var offset atomic.Int32
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		var ref core.Ref
		target := func() *core.Ref { return &ref }
		fill := core.Style{Width: core.Pct(100), Height: core.Pct(100)}
		list := core.List{
			Ref: &ref, Count: func() int { return 60 }, Style: fill,
			OnScroll: func(e core.ScrollEvent) { offset.Store(int32(e.Offset.Y)) },
			Row: func(*core.Scope, core.ListRow) core.Node {
				row := core.View{Style: core.Style{Height: core.Pt(200)}, Children: []core.Node{
					core.View{Style: fill, Role: core.RoleButton, OnPress: func(core.PressEvent) {}},
				}}
				if inside {
					row.ScrollTarget = target
				}
				return row
			},
		}
		if inside {
			return list
		}
		return core.View{Style: fill, ScrollTarget: target, Children: []core.Node{list}}
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := surface.(*testSurface)
	awaitScroll(t, s, driver.Point{X: 100, Y: 350}, "true")
	b := pointer{1, 250, 350}
	frames := [][]pointer{{{0, 100, 350}}, {{0, 100, 350}, b}}
	for y := driver.Points(349.9); y > 339; y -= 0.1 {
		frames = append(frames, []pointer{{0, 100, y}, b})
	}
	for y := driver.Points(330); y >= 150; y -= 10 {
		frames = append(frames, []pointer{{0, 100, y}, b})
	}
	frames = append(frames, []pointer{{0, 100, 150}})
	doFingers(t, s, frames)
	if offset.Load() < 150 {
		t.Errorf("the drag scrolled the list to %d, want over 150", offset.Load())
	}
}

// noScrollStarts sets NoScroll while a list is pulled down or dragged, and lifts the finger after: the pull comes back, and the drag does not go on into the next touch.
func noScrollStarts(t *testing.T) {
	var presses, y atomic.Int32
	var still *core.Signal[bool]
	var rows *core.Signal[int]
	var scope *core.Scope
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		still, rows, scope = core.NewSignal(cx, false), core.NewSignal(cx, 60), cx
		return core.List{
			Count: rows.Get, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			OnRefresh: func() {}, Refreshing: func() bool { return false },
			BehaviorFunc: func() core.ScrollBehavior { return core.ScrollBehavior{NoScroll: still.Get()} },
			OnScroll: func(e core.ScrollEvent) {
				y.Store(int32(e.Offset.Y))
				if e.Offset.Y < -20 || e.Offset.Y > 20 {
					still.Set(true)
				}
			},
			Row: func(*core.Scope, core.ListRow) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(100)}, Role: core.RoleButton, OnPress: func(core.PressEvent) { presses.Add(1) }}
			},
		}
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := surface.(*testSurface)
	at := driver.Point{X: 100, Y: 100}
	set := func(fn func(), scrolls string) { t.Helper(); scope.Post(fn); awaitScroll(t, s, at, scrolls) }
	awaitScroll(t, s, at, "true")
	if err := s.do(map[string]any{"op": "drag", "path": []driver.Point{at, {X: 100, Y: 240}}}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); y.Load() != 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s.Sync()
	}
	if y.Load() != 0 {
		t.Errorf("the pull stayed at %d after NoScroll ended it, want 0", y.Load())
	}
	set(func() { still.Set(false) }, "true")
	if err := s.do(map[string]any{"op": "drag", "path": []driver.Point{{X: 100, Y: 300}, {X: 100, Y: 200}}}); err != nil {
		t.Fatal(err)
	}
	set(func() { rows.Set(2) }, "false")
	scope.Post(func() { still.Set(false) })
	s.Sync()
	time.Sleep(300 * time.Millisecond)
	doFingers(t, s, [][]pointer{{{0, 100, 50}}, {{0, 101, 51}}, {{0, 101, 51}}})
	for deadline := time.Now().Add(3 * time.Second); presses.Load() == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s.Sync()
	}
	if presses.Load() != 1 {
		t.Errorf("the tap after the drag pressed %d rows, want 1", presses.Load())
	}
}

// headerGoes has the header go away while it leads a drag of the list, or a pull: the list's drag ends, and the pull closes without a refresh.
func headerGoes(t *testing.T, pull bool) {
	at, from, to := int32(40), driver.Points(280), driver.Points(110)
	if pull {
		at, from, to = -20, 110, 290
	}
	l := openTargeted(t, &targeted{at: at})
	step := (to - from) / 17
	frames := [][]pointer{{{0, 100, from}}}
	for n := range 17 {
		frames = append(frames, []pointer{{0, 100, from + driver.Points(n+1)*step}})
	}
	// The finger stays down for the header to go.
	for range 30 {
		frames = append(frames, []pointer{{0, 100, to}})
	}
	doFingers(t, l.s, frames)
	l.check(t, 1, 0)
}

// fingerSwitches rests two fingers far apart, first and second points down, lifts the first and trembles the other: that moves nothing and refreshes nothing.
func fingerSwitches(t *testing.T, first, second int) {
	l := openTargeted(t, &targeted{})
	a, b := pointer{0, 100, driver.Points(first)}, pointer{1, 250, driver.Points(second)}
	frames := [][]pointer{{a}, {a, b}, {a, b}, {b}}
	for i := range 10 {
		frames = append(frames, []pointer{{b.ID, b.X, b.Y + driver.Points(i%2)}})
	}
	doFingers(t, l.s, frames)
	if l.offset.Load() != 0 {
		t.Errorf("the other finger scrolled the list to %d, want 0", l.offset.Load())
	}
	l.check(t, 0, 0)
}

// handoffOtherFingers has a sheet's pan take over a list's drag and give it back, with fingers whose ids are not 0, as while another finger holds another window, and lifts one: the list follows the drag it got back and knows its fingers.
func handoffOtherFingers(t *testing.T) {
	h := openSheet(t, 0)
	b := pointer{2, 250, 300}
	frames := [][]pointer{{{1, 100, 200}}, {{1, 100, 200}, b}}
	for y := driver.Points(210); y <= 280; y += 10 {
		frames = append(frames, []pointer{{1, 100, y}, b})
	}
	for y := driver.Points(270); y >= 50; y -= 10 {
		frames = append(frames, []pointer{{1, 100, y}, b})
	}
	frames = append(frames, []pointer{{1, 100, 50}})
	doFingers(t, h.s, frames)
	if h.offset.Load() < 100 {
		t.Errorf("the drag given back scrolled the list to %d, want over 100", h.offset.Load())
	}
}

// touchEndsWithPointerEvents gives a list, or the view around it, PointerEventsNone while a finger drags the list: the drag ends there, once, and the list stays where it is.
func touchEndsWithPointerEvents(t *testing.T, itself bool) {
	l := openTargeted(t, &targeted{at: 40, off: !itself, offList: itself})
	frames := [][]pointer{{{0, 100, 600}}}
	for y := driver.Points(590); y >= 200; y -= 10 {
		frames = append(frames, []pointer{{0, 100, y}})
	}
	doFingers(t, l.s, frames)
	l.check(t, 1, 0)
	// The drag is 400 points long, less what moves before the view has heard.
	if at := l.offset.Load(); at > 200 {
		t.Errorf("the list went on to %d once it took no touches", at)
	}
}

// pressEndsWithPointerEvents rests a finger on a button in a card while the button, the card or an Overlay around both stops taking touches, for good or, with back, for a moment: the press goes up once with no press or long press, and the card hears nothing.
func pressEndsWithPointerEvents(t *testing.T, where string, back bool) {
	var laid, down, up, press, long, card atomic.Int32
	surface, err := testhost.Current().Open(func(cx *core.Scope) core.Node {
		off := core.NewSignal(cx, false)
		fill := core.Style{Width: core.Pct(100), Height: core.Pct(100)}
		none := func(at string) func() core.Style {
			return func() core.Style {
				if at == where && off.Get() {
					return core.Style{PointerEvents: core.PointerEventsNone}
				}
				return core.Style{}
			}
		}
		heard := func(core.PressEvent) { card.Add(1) }
		node := core.View{
			Style: fill, StyleFunc: none("around"), Role: core.RoleButton, OnPressDown: heard, OnPressUp: heard, OnPress: heard,
			Children: []core.Node{core.View{
				Style: core.Style{Width: core.Pct(100), Height: core.Pt(200)}, StyleFunc: none("itself"), Role: core.RoleButton,
				OnLayout: func(core.Bounds) { laid.Store(1) },
				OnPressDown: func(core.PressEvent) {
					down.Add(1)
					off.Set(true)
					if back {
						cx.AfterFunc(150*time.Millisecond, func() { off.Set(false) })
					}
				},
				OnPressUp:   func(core.PressEvent) { up.Add(1) },
				OnPress:     func(core.PressEvent) { press.Add(1) },
				OnLongPress: func(core.PressEvent) { long.Add(1) },
			}},
		}
		if where == "overlay" {
			return core.View{Style: fill, Children: []core.Node{core.Overlay{Style: fill, Closing: off.Get, Children: []core.Node{node}}}}
		}
		return node
	}, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := surface.(*testSurface)
	for deadline := time.Now().Add(5 * time.Second); laid.Load() == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s.Sync()
	}
	// The platform lays the views out after it mounts them.
	time.Sleep(200 * time.Millisecond)
	s.Sync()
	if back {
		// Moves too, which reach the views once they take touches again.
		frames := make([][]pointer, 60)
		for i := range frames {
			frames[i] = []pointer{{0, 100, 100}}
		}
		doFingers(t, s, frames)
	} else if err := s.do(map[string]any{"op": "press", "x": 100, "y": 100, "hold": 1200}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	s.Sync()
	if down.Load() != 1 || up.Load() != 1 || press.Load() != 0 || long.Load() != 0 || card.Load() != 0 {
		t.Errorf("%d downs, %d ups, %d presses, %d long presses and %d of the card's, want 1, 1 and none", down.Load(), up.Load(), press.Load(), long.Load(), card.Load())
	}
}

// handoffEndsWithPointerEvents has a sheet's pan give the drag back to its list, which then scrolls until the view around takes no touches: the list's drag ends too, and it stops.
func handoffEndsWithPointerEvents(t *testing.T) {
	h := openSheet(t, 40)
	frames := [][]pointer{{{0, 100, 200}}}
	for y := driver.Points(210); y <= 280; y += 10 {
		frames = append(frames, []pointer{{0, 100, y}})
	}
	for y := driver.Points(270); y >= -200; y -= 5 {
		frames = append(frames, []pointer{{0, 100, y}})
	}
	doFingers(t, h.s, frames)
	for deadline := time.Now().Add(3 * time.Second); h.ends.Load() < h.starts.Load() && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		h.s.Sync()
	}
	if h.starts.Load() != 1 || h.ends.Load() != 1 || h.ended.Load() != 1 {
		t.Errorf("%d drags started, %d ended and %d pans ended, want 1 each", h.starts.Load(), h.ends.Load(), h.ended.Load())
	}
	// The way back is 400 points long, less what moves before the view has heard.
	if at := h.offset.Load(); at < 40 || at > 200 {
		t.Errorf("the list stopped at %d, want soon after 40", at)
	}
}

// TestScrollTouchCancelsEveryFinger holds one view by its frame and another by its hit slop while the view around them stops taking touches: both presses go up, once, whichever finger is whose.
func TestScrollTouchCancelsEveryFinger(t *testing.T) {
	var off *core.Signal[bool]
	var scope *core.Scope
	s := openTouchStage(t, func(cx *core.Scope, s *touchStage) []core.Node {
		off, scope = core.NewSignal(cx, false), cx
		button := func(name string, style core.Style, slop core.Edges) core.Node {
			return core.View{Style: style, HitSlop: slop, OnPressDown: s.press(name + " down"), OnPressUp: s.press(name + " up"), OnPress: s.press(name)}
		}
		return []core.Node{core.View{
			Style: boxAt(0, 100, 360, 300),
			StyleFunc: func() core.Style {
				if off.Get() {
					return core.Style{PointerEvents: core.PointerEventsNone}
				}
				return core.Style{}
			},
			Children: []core.Node{
				button("frame", boxAt(10, 10, 100, 100), core.Edges{}),
				button("slop", boxAt(200, 10, 50, 50), core.Edges{Bottom: 60}),
			},
		}}
	})
	frame, slop := pointer{0, 50, 150}, pointer{1, 225, 190}
	s.touch(actionDown, frame)
	s.touch(actionPointerDown, frame, slop)
	s.want("frame down", "slop down")
	scope.Post(func() { off.Set(true) })
	s.wait(200 * time.Millisecond)
	got := s.take()
	slices.Sort(got)
	if !slices.Equal(got, []string{"frame up", "slop up"}) {
		t.Errorf("as the view around took no more touches they heard %q, want each up", got)
	}
	s.touch(actionPointerUp, frame, slop)
	s.touch(actionUp, frame)
	s.want()
}

// TestScrollTouchLedFromHitSlop drags a header whose ScrollTarget is a list by a finger on a button and one in another's hit slop, after the finger that started the touch lifted: the list follows them.
func TestScrollTouchLedFromHitSlop(t *testing.T) {
	var offset atomic.Int32
	s := openTouchStage(t, func(cx *core.Scope, s *touchStage) []core.Node {
		var list core.Ref
		return []core.Node{
			core.List{Ref: &list, Style: boxAt(0, 300, 360, 300), Count: func() int { return 60 },
				OnScroll: func(e core.ScrollEvent) { offset.Store(int32(e.Offset.Y)) },
				Row: func(*core.Scope, core.ListRow) core.Node {
					return core.View{Style: core.Style{Height: core.Pt(100)}}
				}},
			core.View{Style: boxAt(0, 100, 360, 200), ScrollTarget: func() *core.Ref { return &list }, Children: []core.Node{
				core.View{Style: boxAt(20, 20, 50, 50), HitSlop: core.Edges{Bottom: 120}, OnPress: func(core.PressEvent) {}},
				core.View{Style: boxAt(200, 20, 100, 100), OnPress: func(core.PressEvent) {}},
			}},
		}
	})
	first, slop, held := pointer{0, 220, 150}, pointer{1, 45, 280}, pointer{2, 260, 200}
	s.touch(actionDown, first)
	s.touch(actionPointerDown, first, slop)
	s.touch(actionPointerDown, first, slop, held)
	s.motion(map[string]any{"action": actionPointerUp, "index": 0}, first, slop, held)
	for range 12 {
		slop.Y -= 10
		held.Y -= 10
		s.touch(actionMove, slop, held)
	}
	s.wait(200 * time.Millisecond)
	if at := offset.Load(); at < 60 || at > 130 {
		t.Errorf("a drag of 120 points scrolled the list to %d", at)
	}
	s.touch(actionPointerUp, slop, held)
	s.touch(actionUp, slop)
}
