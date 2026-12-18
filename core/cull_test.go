package core

import (
	"strconv"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// culledRows is a 300-point scroll view of n rows 30 points high, each a
// view holding a text and a child view.
func culledRows(t *testing.T, n int) *host {
	return newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		rows := make([]Node, n)
		for i := range rows {
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink},
				Children: []Node{
					Text{TestID: "text " + strconv.Itoa(i), Content: "row " + strconv.Itoa(i)},
					View{TestID: "cell " + strconv.Itoa(i), Style: Style{Height: Pt(10)}},
				}}
		}
		return Scroll{TestID: "scroll", Style: Style{Width: Pt(200), Height: Pt(300)}, Children: rows}
	})
}

func scrollTo(t *testing.T, h *host, id NodeID, y Points) *driver.MountBatch {
	t.Helper()
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: id, Point: Point{Y: y}})
	b := h.commit()
	for h.tree.Pacing() {
		h.frame()
		h.commit()
	}
	return b
}

func rowCreated(h *host) int {
	n := 0
	for i := range 1000 {
		if h.find("row " + strconv.Itoa(i)).created {
			n++
		}
	}
	return n
}

func TestScrollCullsRowsOutOfSightAndMakesThemOnScroll(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	if !h.find("row 0").created || !h.find("row 15").created {
		t.Fatal("rows near the viewport are not made")
	}
	for i := 25; i < 1000; i++ {
		if h.find("row " + strconv.Itoa(i)).created {
			t.Fatalf("row %d, far out of sight, was made", i)
		}
	}
	if got := rowCreated(h); got > 30 {
		t.Fatalf("%d rows made at the start, want only those near the viewport", got)
	}

	scroll := h.find("scroll")
	b := scrollTo(t, h, scroll.id, 9000)
	deleted := false
	for _, it := range b.Items {
		if it.Kind == driver.ItemDelete && it.ID == h.find("row 0").id {
			deleted = true
		}
	}
	if !deleted {
		t.Fatal("scrolling far away did not delete the native views of row 0")
	}
	if h.find("row 0").created {
		t.Fatal("row 0 still has a native view far out of sight")
	}
	node := h.find("row 0")
	if node.deleted || node.frame.Size.Height != 30 {
		t.Fatalf("the Go node of row 0 left or lost its frame: deleted=%v frame=%v", node.deleted, node.frame)
	}
	if !h.find("row 300").created || !h.find("row 315").created {
		t.Fatal("rows scrolled into sight were not made")
	}

	// Back at the start, row 0 is made again, its text updated while it
	// was away.
	if !h.find("row 0").created {
		scrollTo(t, h, scroll.id, 0)
	}
	if !h.find("row 0").created || h.find("row 300").created {
		t.Fatal("scrolling back did not make row 0 and release row 300")
	}
}

func TestScrollCullingKeepsGoStateAndRecreatesChangedContent(t *testing.T) {
	var label *Signal[string]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		label = NewSignal(cx, "first")
		rows := make([]Node, 200)
		for i := range rows {
			text := Text{TestID: "text " + strconv.Itoa(i), Content: "row " + strconv.Itoa(i)}
			if i == 0 {
				text = Text{TestID: "text 0", ContentFunc: label.Get}
			}
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink},
				Children: []Node{text}}
		}
		return Scroll{TestID: "scroll", Style: Style{Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	scrollTo(t, h, scroll.id, 3000)
	if h.find("row 0").created {
		t.Fatal("row 0 stays made far away")
	}
	label.Set("changed")
	h.commit()
	if h.find("text 0").text.content != "changed" {
		t.Fatal("Go-side content did not update while culled")
	}
	scrollTo(t, h, scroll.id, 0)
	if !h.find("row 0").created {
		t.Fatal("row 0 was not made again")
	}
	if got := h.find("text 0").text.content; got != "changed" {
		t.Fatalf("recreated text says %q, want changed", got)
	}
}

func TestScrollCullingKeepsViewsThatShowAwayFromTheirFrame(t *testing.T) {
	var inputRef *Ref
	var layoutCalls int
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		rows := make([]Node, 80)
		for i := range rows {
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		}
		// Far along the content, made whatever the viewport.
		rows[60] = View{TestID: "onlayout", Style: Style{Height: Pt(30), FlexShrink: NoShrink},
			OnLayout: func(Bounds) { layoutCalls++ }}
		x := NewAnimatedValue(cx, 1)
		rows[61] = View{TestID: "animated", Style: Style{Height: Pt(30), FlexShrink: NoShrink,
			Animated: &AnimatedStyle{TranslateX: x}}}
		sticky := Style{Height: Pt(30), FlexShrink: NoShrink, Position: Sticky, Bottom: Pt(0)}
		rows[62] = View{TestID: "sticky", Style: sticky}
		inputRef = &Ref{}
		rows[63] = Input{TestID: "input", Ref: inputRef, Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		return Scroll{TestID: "scroll", Style: Style{Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	for _, id := range []string{"onlayout", "animated", "sticky"} {
		if !h.find(id).created {
			t.Fatalf("%s, which shows away from its frame, was culled", id)
		}
	}
	if layoutCalls == 0 {
		t.Fatal("OnLayout did not run for a view far out of sight")
	}
	inputRef.Focus()
	b := h.commit()
	if !h.find("input").created {
		t.Fatal("a focused view waits out of sight")
	}
	if command(b, driver.ItemFocus) == nil {
		t.Fatal("focus command was not sent")
	}
	h.paced()
	if !h.find("input").created {
		t.Fatal("a focused view was released while far from the viewport")
	}
}

func TestScrollCullingStopsPacingWhenOnlyFarRowsWait(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	for range 1000 {
		if !h.tree.Pacing() {
			break
		}
		h.frame()
		h.commit()
	}
	if h.tree.Pacing() {
		t.Fatal("pacing kept running for rows far out of sight")
	}
	if len(h.tree.waiting) != 0 {
		t.Fatalf("%d views wait for frames that never matter", len(h.tree.waiting))
	}
}

func TestScrollCullingDoesNotTouchRowsWithoutScroll(t *testing.T) {
	kids := make([]Node, 100)
	for i := range kids {
		kids[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(10), FlexShrink: NoShrink}}
	}
	h := newHost(t, Size{Width: 200, Height: 200}, func(cx *Scope) Node {
		return View{TestID: "column", Style: Style{FlexGrow: 1}, Children: kids}
	})
	h.commit()
	h.paced()
	for i := range kids {
		if !h.find("row " + strconv.Itoa(i)).created {
			t.Fatalf("view %d outside a scroll view was culled", i)
		}
	}
}

func TestScrollCullingReleasesOnlyWhenFarBeyondOverscan(t *testing.T) {
	h := culledRows(t, 200)
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	// Rows just beyond the viewport stay made within the reclaim margin.
	scrollTo(t, h, scroll.id, 300)
	if !h.find("row 0").created {
		t.Fatal("row 0, a little out of sight, was released")
	}
	if !h.find("row 19").created {
		t.Fatal("row 19, a little out of sight, was released")
	}
}

func TestScrollCullingKeepsWebViewsMadeAfterScrollingPastThem(t *testing.T) {
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		rows := make([]Node, 100)
		for i := range rows {
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		}
		rows[1] = View{TestID: "row 1", Style: Style{Height: Pt(30), FlexShrink: NoShrink}, Children: []Node{
			WebView{TestID: "web", Source: WebSrc("https://example.com/")},
		}}
		return Scroll{TestID: "scroll", Style: Style{Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	if !h.find("web").created {
		t.Fatal("the web view near the viewport was not made")
	}
	scroll := h.find("scroll")
	b := scrollTo(t, h, scroll.id, 3000)
	if !h.find("row 1").created || !h.find("web").created {
		t.Fatal("the web view's row was released after scrolling far past it")
	}
	web := h.find("web").id
	for _, it := range b.Items {
		if it.Kind == driver.ItemDelete && it.ID == web {
			t.Fatal("scrolling far past the web view deleted its native view")
		}
	}
}

func TestScrollJumpToEndPromotesRowsWithoutAnotherChange(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	// The tree settled: the engine only runs a commit when something asks
	// for one.
	h.tree.changed = false
	if b := h.tree.Commit(); b != nil {
		t.Fatal("the tree still commits after it settled")
	}
	scroll := h.find("scroll")
	maxOffset := driver.Points(1000*30 - 300)
	// The platform reports where the user scrolled: a jump to the end that
	// changes nothing else in the tree.
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: scroll.id, Point: Point{Y: maxOffset}})
	h.commit()
	for h.tree.Pacing() {
		h.frame()
		h.commit()
	}
	for i := 980; i < 1000; i++ {
		if !h.find("row " + strconv.Itoa(i)).created {
			t.Fatalf("row %d at the end of the jump was not made", i)
		}
	}
	if h.find("row 0").created {
		t.Fatal("row 0 far out of sight was not released")
	}
}

func TestScrollCullRunsWhenPlainTextUpdatesInSameCommit(t *testing.T) {
	var ticker *Signal[string]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		ticker = NewSignal(cx, "tick 0")
		rows := make([]Node, 200)
		for i := range rows {
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		}
		return View{Style: Style{Height: Pt(300)}, Children: []Node{
			Text{TestID: "ticker", ContentFunc: ticker.Get},
			Scroll{TestID: "scroll", Style: Style{Height: Pt(270)}, Children: rows},
		}}
	})
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	// Scroll and update a plain text node in the same commit: the fast-text
	// path must not bypass syncCulled.
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: scroll.id, Point: Point{Y: 3000}})
	ticker.Set("tick 1")
	h.commit()
	for h.tree.Pacing() {
		h.frame()
		h.commit()
	}
	if !h.find("row 100").created {
		t.Fatal("row 100 was not made when a plain text updated in the same commit as the scroll")
	}
	if h.find("row 0").created {
		t.Fatal("row 0 far above the viewport was not released")
	}
}

func TestScrollCullEmitsMovesBeforeReleasingReorderedRows(t *testing.T) {
	var reversed *Signal[bool]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		reversed = NewSignal(cx, false)
		return Scroll{TestID: "scroll", Style: Style{Height: Pt(300)}, Children: []Node{
			Each(func() []int {
				n := 200
				out := make([]int, n)
				for i := range n {
					if reversed.Get() {
						out[i] = n - 1 - i
					} else {
						out[i] = i
					}
				}
				return out
			}, func(i int) int { return i }, func(cx *Scope, item func() int, _ func() int) Node {
				id := strconv.Itoa(item())
				return View{TestID: "row " + id, Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
			}),
		}}
	})
	h.commit()
	h.paced()
	// Reversing moves created top rows (0..19) far below the viewport while
	// reordering children in the same commit.
	reversed.Set(true)
	b := h.commit()
	removed := map[NodeID]bool{}
	for _, it := range b.Items {
		switch it.Kind {
		case driver.ItemRemove, driver.ItemDelete:
			removed[it.ID] = true
		case driver.ItemInsert:
			if removed[it.ID] {
				t.Fatalf("ItemInsert emitted for view %d after it was removed/deleted in the same batch", it.ID)
			}
			if it.Before != 0 && removed[it.Before] {
				t.Fatalf("ItemInsert referenced removed/deleted sibling %d in Before", it.Before)
			}
		}
	}
	h.paced()
	if !h.find("row 199").created {
		t.Fatal("row 199 at the top after reversing was not made")
	}
	if h.find("row 0").created {
		t.Fatal("row 0 moved far below the viewport was not released")
	}
}

func TestScrollCullingKeepsBoundAnimatedViews(t *testing.T) {
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		panX := NewAnimatedValue(cx, 0)
		rows := make([]Node, 200)
		for i := range rows {
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		}
		rows[0] = View{TestID: "row 0", Style: Style{Height: Pt(30), FlexShrink: NoShrink}, PanValues: AnimatedXY{X: panX}}
		return Scroll{TestID: "scroll", Style: Style{Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	b := scrollTo(t, h, scroll.id, 3000)
	if !h.find("row 0").created {
		t.Fatal("a view bound to an animated gesture value was released far from the viewport")
	}
	row0 := h.find("row 0").id
	for _, it := range b.Items {
		if it.Kind == driver.ItemDelete && it.ID == row0 {
			t.Fatal("scrolling far past a pan-bound view deleted its native view")
		}
	}
}

// TestQuarterViewportScrollStepsNeverShowABlankRow scrolls in steps of a
// quarter viewport for ten viewports: after each step every row that
// intersects the viewport is made.
func TestQuarterViewportScrollStepsNeverShowABlankRow(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	rows := make([]*node, 1000)
	for i := range rows {
		rows[i] = h.find("row " + strconv.Itoa(i))
	}
	step := Points(75) // a quarter of the 300-point viewport
	for i := 1; i <= 40; i++ {
		y := step * Points(i)
		scrollTo(t, h, scroll.id, y)
		for j, row := range rows {
			top, bottom := row.frame.Origin.Y, row.frame.Origin.Y+row.frame.Size.Height
			if bottom <= y || top >= y+300 {
				continue
			}
			if !row.created {
				t.Fatalf("step %d at %v: row %d shows in the viewport but is not made", i, y, j)
			}
		}
	}
}

// TestAMadeRowInSightDoesNotWalkItsSubtree scrolls a culled scroll view a
// little: the rows it keeps in sight are kept without the recursive walk of
// reclaimable, which only a row far past the reclaim margin needs.
func TestAMadeRowInSightDoesNotWalkItsSubtree(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	h.tree.cull.reclaim = 0
	scrollTo(t, h, scroll.id, 100)
	if !h.find("row 0").created {
		t.Fatal("row 0 in sight was released")
	}
	if h.tree.cull.reclaim != 0 {
		t.Fatalf("a scroll in sight walked %d subtrees of reclaimable, want none", h.tree.cull.reclaim)
	}
	// Far away, the walk is needed and runs.
	scrollTo(t, h, scroll.id, 9000)
	if h.tree.cull.reclaim == 0 {
		t.Fatal("a scroll far from the made rows walked none of reclaimable")
	}
}

// TestAScrollWalksTheWindowOfALongColumn scrolls a 1000-row scroll view by
// nine viewports: the walk looks at the rows near the reclaim window and the
// made ones, not at every row.
func TestAScrollWalksTheWindowOfALongColumn(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	h.tree.cull.visited = 0
	scrollTo(t, h, scroll.id, 9000)
	if !h.find("row 300").created || h.find("row 0").created {
		t.Fatal("the culling of the rows after the scroll is wrong")
	}
	if h.tree.cull.visited > 500 {
		t.Fatalf("a scroll walked %d children, want only those near the window", h.tree.cull.visited)
	}
}

// TestScrollingDownAndBackReleasesFarRows scrolls twenty viewports down in
// quarter steps and back to the top: the rows made on the way are released
// as a full walk releases them.
func TestScrollingDownAndBackReleasesFarRows(t *testing.T) {
	run := func() (int, bool) {
		h := culledRows(t, 1000)
		h.commit()
		h.paced()
		scroll := h.find("scroll")
		for i := 1; i <= 80; i++ {
			scrollTo(t, h, scroll.id, Points(75)*Points(i))
		}
		scrollTo(t, h, scroll.id, 0)
		return rowCreated(h), h.find("row 0").created
	}
	made, atTop := run()
	if !atTop {
		t.Fatal("row 0 is not made back at the top")
	}
	cullColumnOff = true
	t.Cleanup(func() { cullColumnOff = false })
	full, fullAtTop := run()
	if made != full || atTop != fullAtTop {
		t.Fatalf("the column walk left %d rows made at the top, and a full walk %d", made, full)
	}
	if made > 40 {
		t.Fatalf("%d rows are made back at the top, want only those near the viewport", made)
	}
}

// TestAHorizontalScrollWalksTheWindowOfItsColumn scrolls a horizontal
// scroll view of 1000 columns by nine viewports: the walk looks at the
// columns near the reclaim window, not at every one of them.
func TestAHorizontalScrollWalksTheWindowOfItsColumn(t *testing.T) {
	h := newHost(t, Size{Width: 300, Height: 200}, func(cx *Scope) Node {
		cols := make([]Node, 1000)
		for i := range cols {
			cols[i] = View{TestID: "col " + strconv.Itoa(i), Style: Style{Width: Pt(30), Height: Pt(40), FlexShrink: NoShrink}}
		}
		return Scroll{TestID: "scroll", Horizontal: true, Style: Style{Width: Pt(300), Height: Pt(40)}, Children: cols}
	})
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	h.tree.cull.visited = 0
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: scroll.id, Point: Point{X: 9000}})
	h.commit()
	for h.tree.Pacing() {
		h.frame()
		h.commit()
	}
	if !h.find("col 300").created || h.find("col 0").created {
		t.Fatal("the culling of the columns after the scroll is wrong")
	}
	if h.tree.cull.visited > 500 {
		t.Fatalf("a horizontal scroll walked %d children, want only those near the window", h.tree.cull.visited)
	}
}

// TestAColumnForgetsTheRowsItReleased walks a column after a row far away
// was made outside a walk: the walk that sees it narrows the made range
// again, so the next walk is small.
func TestAColumnForgetsTheRowsItReleased(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	scrollTo(t, h, scroll.id, 9000)
	h.tree.makeNow(h.find("row 990"))
	h.commit()
	h.paced()
	// The walk that walks the wide made range releases the row far past
	// the reclaim window, and narrows the made range again.
	scrollTo(t, h, scroll.id, 9001)
	if h.find("row 990").created {
		t.Fatal("row 990, far past the reclaim window, was kept")
	}
	h.tree.cull.visited = 0
	scrollTo(t, h, scroll.id, 9002)
	if h.tree.cull.visited > 300 {
		t.Fatalf("the walk after it looked at %d children, want only the window and the made rows", h.tree.cull.visited)
	}
}

// TestAFocusedRowKeepsTheColumnRanges scrolls a culled scroll view of 1000
// rows with an Input in view focused: the walk still looks at the rows near
// the window, and the focused row is not released.
func TestAFocusedRowKeepsTheColumnRanges(t *testing.T) {
	var ref *Ref
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		ref = &Ref{}
		rows := make([]Node, 1000)
		for i := range rows {
			if i == 0 {
				rows[i] = View{TestID: "row 0", Style: Style{Height: Pt(30), FlexShrink: NoShrink}, Children: []Node{
					Input{TestID: "in", Ref: ref},
				}}
				continue
			}
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		}
		return Scroll{TestID: "scroll", Style: Style{Width: Pt(200), Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	ref.Focus()
	h.commit()
	t.Logf("after focus commit: focus=%v", h.tree.focus != nil)
	scroll := h.find("scroll")
	h.tree.cull.visited = 0
	scrollTo(t, h, scroll.id, 100)
	if !h.find("row 0").created || !h.find("in").created {
		t.Fatal("the focused row was released by a scroll in sight")
	}
	t.Logf("focus=%v visited=%d", h.tree.focus != nil, h.tree.cull.visited)
	if h.tree.cull.visited > 300 {
		t.Fatalf("a scroll with a focused view walked %d children, want only those near the window", h.tree.cull.visited)
	}
}

// TestAPinnedRowKeepsTheColumnRanges scrolls a culled scroll view of 1000
// rows with a pending command naming a row in sight: the walk still looks at
// the rows near the window, and the pinned row is not released.
func TestAPinnedRowKeepsTheColumnRanges(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	pinned := h.find("row 1")
	h.tree.commands = append(h.tree.commands, driver.MountItem{Kind: driver.ItemScrollTo, ID: pinned.id, Point: Point{Y: 30}})
	h.tree.cull.visited = 0
	scrollTo(t, h, scroll.id, 100)
	if !pinned.created {
		t.Fatal("a pinned row in sight was released")
	}
	if h.tree.cull.visited > 300 {
		t.Fatalf("a scroll with a pinned view walked %d children, want only those near the window", h.tree.cull.visited)
	}
}

// TestCullColumnInvalidatesOnZIndexReorder checks that changing a child's
// ZIndex without triggering layout invalidates the cached cull column so a
// reordered child is still made when scrolled into view and released when
// scrolled away.
func TestCullColumnInvalidatesOnZIndexReorder(t *testing.T) {
	var z *Signal[int]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		z = NewSignal(cx, 0)
		rows := make([]Node, 100)
		for i := range rows {
			if i == 90 {
				rows[i] = View{
					TestID: "row 90",
					StyleFunc: func() Style {
						return Style{Height: Pt(30), FlexShrink: NoShrink, ZIndex: z.Get()}
					},
				}
				continue
			}
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		}
		return Scroll{TestID: "scroll", Style: Style{Width: Pt(200), Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	// Scroll to the middle so col.made does not include index 0 (rows 0..19 are released).
	scrollTo(t, h, scroll.id, 1500)
	if h.tree.cull.cols[scroll] == nil {
		t.Fatal("expected cached cull column on scroll")
	}
	if h.find("row 0").created || h.find("row 90").created {
		t.Fatal("expected row 0 released and row 90 unmade at y=1500")
	}
	// Lower row 90's ZIndex so stacked() moves it to index 0 without relayout.
	layoutsBefore := h.tree.layoutRuns
	z.Set(-1)
	h.commit()
	if h.tree.layoutRuns != layoutsBefore {
		t.Fatalf("ZIndex change unexpectedly ran layout (%d -> %d)", layoutsBefore, h.tree.layoutRuns)
	}
	// Scroll to row 90 (Y = 2700): it must be made even though it sits at kids[0].
	scrollTo(t, h, scroll.id, 2700)
	if !h.find("row 90").created {
		t.Fatal("row 90 in viewport was not made after ZIndex reorder")
	}
}

// TestCullColumnFallsBackForZeroSizedScroll checks that a scroll view with a
// zero-sized viewport matches a full walk instead of skipping all children.
func TestCullColumnFallsBackForZeroSizedScroll(t *testing.T) {
	run := func(width, height Points) int {
		h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
			rows := make([]Node, 100)
			for i := range rows {
				rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
			}
			return Scroll{TestID: "scroll", Style: Style{Width: Pt(width), Height: Pt(height)}, Children: rows}
		})
		h.commit()
		h.paced()
		scroll := h.find("scroll")
		scrollTo(t, h, scroll.id, 30)
		made := 0
		for i := range 100 {
			if h.find("row " + strconv.Itoa(i)).created {
				made++
			}
		}
		return made
	}
	t.Cleanup(func() { cullColumnOff = false })
	for _, tc := range []struct {
		name string
		w, h Points
	}{
		{"zero-height", 200, 0},
		{"zero-width", 0, 300},
	} {
		got := run(tc.w, tc.h)
		cullColumnOff = true
		want := run(tc.w, tc.h)
		cullColumnOff = false
		if got != want {
			t.Fatalf("%s: column walk left %d rows made, full walk left %d", tc.name, got, want)
		}
	}
}

// A scroll alone walks the scroll view that moved, not every other one on the surface.
func TestScrollCullWalksOnlyTheScrollViewThatMoved(t *testing.T) {
	h := newHost(t, Size{Width: 600, Height: 300}, func(cx *Scope) Node {
		scroll := func(id string) Node {
			rows := make([]Node, 200)
			for i := range rows {
				rows[i] = View{Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
			}
			return Scroll{TestID: id, Style: Style{Width: Pt(200), Height: Pt(300)}, Children: rows}
		}
		return View{Style: Style{Direction: Row, Height: Pt(300)}, Children: []Node{scroll("a"), scroll("b"), scroll("c")}}
	})
	h.commit()
	h.paced()
	h.tree.cull.dirty = true
	h.tree.cull.visited = 0
	h.commit()
	full := h.tree.cull.visited
	h.tree.cull.visited = 0
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: h.find("a").id, Point: Point{Y: 30}})
	h.commit()
	if moved := h.tree.cull.visited; moved == 0 || moved*2 > full {
		t.Fatalf("a scroll of one of three scroll views visited %d views, a full walk %d", moved, full)
	}
}

// A list's own scroll view is not culled against: scrolling it walks only the scroll views the full walk does, none here.
func TestAListScrollDoesNotCullItsRows(t *testing.T) {
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		return List{Count: func() int { return 1000 }, Style: Style{FlexGrow: 1}, TestID: "list",
			Row: func(cx *Scope, row ListRow) Node {
				return View{Style: Style{Height: Pt(30)}}
			}}
	})
	h.commit()
	h.paced()
	list := h.find("list")
	for y := Points(3); y <= 30; y += 3 {
		h.tree.cull.visited = 0
		h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: list.id, Point: Point{Y: y}})
		h.commit()
		if v := h.tree.cull.visited; v != 0 {
			t.Fatalf("a list scroll to %v walked %d views, want none", y, v)
		}
	}
}

// Scrolling only an outer scroll view still makes the items of a scroll view nested in it that come into sight.
func TestAnOuterScrollMakesTheNestedScrollItemsItBringsIntoSight(t *testing.T) {
	h := newHost(t, Size{Width: 300, Height: 300}, func(cx *Scope) Node {
		rows := make([]Node, 100)
		for i := range rows {
			rows[i] = View{Style: Style{Height: Pt(30), FlexShrink: NoShrink}}
		}
		items := make([]Node, 20)
		for i := range items {
			items[i] = View{TestID: "item " + strconv.Itoa(i), Style: Style{Width: Pt(100), Height: Pt(100), FlexShrink: NoShrink}}
		}
		rows[60] = Scroll{Horizontal: true, Style: Style{Height: Pt(100), FlexShrink: NoShrink}, Children: items}
		return Scroll{TestID: "outer", Style: Style{Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	if h.find("item 0").created {
		t.Fatal("an item far below the outer viewport was made")
	}
	scrollTo(t, h, h.find("outer").id, 1700)
	if !h.find("item 0").created || !h.find("item 1").created {
		t.Fatal("scrolling the outer view did not make the nested items it brought into sight")
	}
}

// Scrolling a list walks the scroll views nested in its rows and no other:
// not the list's own rows, which it makes and releases itself, nor a scroll
// view beside it, which did not move.
func TestAListScrollWalksOnlyTheScrollViewsInItsRows(t *testing.T) {
	h := newHost(t, Size{Width: 300, Height: 300}, func(cx *Scope) Node {
		aside := make([]Node, 30)
		for i := range aside {
			aside[i] = View{Style: Style{Width: Pt(60), Height: Pt(40), FlexShrink: NoShrink}}
		}
		return View{Style: Style{FlexGrow: 1, Direction: Column}, Children: []Node{
			Scroll{TestID: "aside", Horizontal: true, Style: Style{Height: Pt(40), FlexShrink: NoShrink}, Children: aside},
			List{Count: func() int { return 100 }, Style: Style{FlexGrow: 1}, TestID: "list", EstimatedSize: 100,
				Row: func(cx *Scope, row ListRow) Node {
					items := make([]Node, 8)
					for i := range items {
						items[i] = View{Style: Style{Width: Pt(100), Height: Pt(100), FlexShrink: NoShrink}}
					}
					return Scroll{Horizontal: true, Style: Style{Height: Pt(100), FlexShrink: NoShrink}, Children: items}
				}},
		}}
	})
	h.commit()
	h.paced()
	h.tree.cull.visited = 0
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: h.find("list").id, Point: Point{Y: 3}})
	h.commit()
	moved := h.tree.cull.visited
	h.tree.cull.visited = 0
	h.tree.cull.dirty = true
	h.tree.syncCulled()
	full := h.tree.cull.visited
	if moved == 0 || moved >= full {
		t.Fatalf("a list scroll visited %d views, a full walk %d: want the rows' scroll views alone", moved, full)
	}
}

// A scroll alone does not walk into the rows whose views the last walk made
// all of, while they stay within the reclaim margin.
func TestAScrollSkipsRowsThatStayInSight(t *testing.T) {
	h := culledRows(t, 1000)
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	scrollTo(t, h, scroll.id, 30)
	h.tree.cull.visited = 0
	scrollTo(t, h, scroll.id, 60)
	moved := h.tree.cull.visited
	h.tree.cull.dirty = true
	h.tree.cull.visited = 0
	h.commit()
	if full := h.tree.cull.visited; moved == 0 || moved*3 > full*2 {
		t.Errorf("a scroll in sight visited %d views, a full walk %d, want a third fewer", moved, full)
	}
	// Rows that come into the window are walked and keep their children.
	scrollTo(t, h, scroll.id, 600)
	if !h.find("row 25").created || !h.find("text 25").created || !h.find("cell 25").created {
		t.Fatal("a row scrolled into sight is not made with its children")
	}
}

// A view laid out past its row's frame is made when it comes into the window,
// whether its row stays wholly in the window or lies past it.
func TestAScrollMakesViewsLaidOutPastTheirRow(t *testing.T) {
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		rows := make([]Node, 100)
		for i := range rows {
			var kids []Node
			switch i {
			case 0:
				kids = []Node{View{TestID: "below", Style: Style{Position: Absolute, Top: Pt(800), Width: Pt(20), Height: Pt(20)}}}
			case 40:
				kids = []Node{View{TestID: "above", Style: Style{Position: Absolute, Top: Pt(-700), Width: Pt(20), Height: Pt(20)}}}
			}
			rows[i] = View{TestID: "row " + strconv.Itoa(i), Style: Style{Height: Pt(30), FlexShrink: NoShrink}, Children: kids}
		}
		return Scroll{TestID: "scroll", Style: Style{Width: Pt(200), Height: Pt(300)}, Children: rows}
	})
	h.commit()
	h.paced()
	scroll := h.find("scroll")
	if h.find("below").created {
		t.Fatal("a view far past the window was made")
	}
	scrollTo(t, h, scroll.id, 30)
	// Row 0 stays wholly in the window while the view below it comes in.
	scrollTo(t, h, scroll.id, 250)
	if !h.find("below").created {
		t.Fatal("a view below its row, which stays in the window, is not made when it comes into the window")
	}
	scrollTo(t, h, scroll.id, 900)
	if !h.find("row 40").created || h.find("above").created {
		t.Fatal("row 40 is not made, or the view far above it is")
	}
	// Row 40 lies past the window while the view above it comes in.
	scrollTo(t, h, scroll.id, 300)
	if !h.find("above").created {
		t.Fatal("a view above its row, which lies past the window, is not made when it comes into the window")
	}
}
