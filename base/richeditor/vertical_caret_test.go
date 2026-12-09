package richeditor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type overhangTextEngine struct{}

func (overhangTextEngine) Prepare(t *driver.AttributedText) driver.PreparedText {
	return overhangPreparedText{core.ApproxTextEngine{}.Prepare(t)}
}

type overhangPreparedText struct{ driver.PreparedText }

func (p overhangPreparedText) Layout(size driver.Size) driver.TextLayout {
	return overhangLayout{p.PreparedText.Layout(size)}
}

type overhangLayout struct{ driver.TextLayout }

func (l overhangLayout) HitTest(p driver.Point) driver.Caret {
	return driver.HitTest(l.TextLayout, p)
}

func (l overhangLayout) CaretRect(c driver.Caret) (driver.Bounds, bool) {
	b, ok := driver.CaretRect(l.TextLayout, c)
	if !ok {
		return b, false
	}
	b.Origin.Y -= 0.3
	b.Size.Height += 0.6
	return b, true
}

func (l overhangLayout) RangeRects(start, end int, out []driver.Bounds) []driver.Bounds {
	return driver.RangeRects(l.TextLayout, start, end, out)
}

func TestVerticalCaretCrossesSpacedParagraphs(t *testing.T) {
	s := session(t, "aaaab\n\nx\n\naaaac\n\naaaade")
	st := s.State()
	s.Dispatch(st.Tr().SetSelection(richeditor.TextSelectionAt(st.Doc, 4, 4)))
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
		v.AutoFocus = true
		v.Styles.Content = core.Style{Gap: 10, LineHeight: 27}
	}))
	app.Settle()

	for _, step := range []struct {
		key, text string
		offset    int
		anchor    int
	}{
		{"down", "x", 1, 9},
		{"down", "aaaac", 3, 14},
		{"shift+down", "aaaade", 3, 14},
		{"shift+up", "aaaac", 3, 14},
		{"up", "x", 1, 9},
		{"up", "aaaab", 3, 4},
		{"up", "aaaab", 0, 1},
	} {
		app.Key(step.key)
		sel := s.State().Selection
		if end := sel.HeadPos(); end.Parent().TextContent() != step.text || end.ParentOffset != step.offset || sel.Anchor() != step.anchor {
			t.Fatalf("%s: head %q:%d anchor %d; want %q:%d anchor %d", step.key, end.Parent().TextContent(), end.ParentOffset, sel.Anchor(), step.text, step.offset, step.anchor)
		}
	}
}

func TestVerticalCaretMovesThroughWrappedAndEmptyLines(t *testing.T) {
	s := session(t, "aa bb cc dd ee ff gg hh\n\nlast")
	st := s.State()
	between := st.Doc.Child(0).NodeSize()
	empty := st.Schema.Nodes["paragraph"].Create(nil, nil, nil)
	tr := st.Tr().Insert(between, empty)
	at := between + empty.NodeSize() + 1
	s.Dispatch(tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, at, at)))
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
		v.AutoFocus = true
		v.Styles.Nodes = map[string]core.Style{"paragraph": {Width: core.Pt(85), FontSize: 20}}
		v.Styles.Content = core.Style{Gap: 10}
	}))
	app.Settle()
	app.Key("up")
	if end := s.State().Selection.HeadPos(); !end.Parent().IsTextblock() || end.Parent().Content.Size != 0 {
		t.Fatalf("up did not reach the empty paragraph, head %q", end.Parent().TextContent())
	}
	app.Key("up")
	late := s.State().Selection.Head()
	app.Key("up")
	early := s.State().Selection.Head()
	if early <= 1 || early >= late || s.State().Selection.HeadPos().Parent() != s.State().Doc.Child(0) {
		t.Fatalf("up failed to move to the preceding wrapped line: %d → %d", late, early)
	}
	app.Key("down")
	if got := s.State().Selection.Head(); got != late {
		t.Fatalf("down after wrap: head %d, want %d", got, late)
	}
	app.Key("down")
	if end := s.State().Selection.HeadPos(); !end.Parent().IsTextblock() || end.Parent().Content.Size != 0 {
		t.Fatalf("down did not reach the empty paragraph, head %q", end.Parent().TextContent())
	}
}

func TestVerticalCaretCrossesZeroGapAndOverhangingCaret(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"default", nil},
		{"overhanging_caret", []nsgotest.Option{nsgotest.TextEngine(overhangTextEngine{})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := session(t, "aaaab\n\nx\n\naaaac\n\naaaade")
			st := s.State()
			between := st.Doc.Child(0).NodeSize() + st.Doc.Child(1).NodeSize()
			empty := st.Schema.Nodes["paragraph"].Create(nil, nil, nil)
			tr := st.Tr().Insert(between, empty)
			s.Dispatch(tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, 4, 4)))
			app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
				v.AutoFocus = true
				v.Styles.Content = core.Style{Gap: 0}
			}), tc.opts...)
			app.Settle()

			for _, step := range []struct {
				key, text string
				offset    int
			}{
				{"down", "x", 1},
				{"down", "", 0},
				{"down", "aaaac", 3},
				{"down", "aaaade", 3},
				{"up", "aaaac", 3},
				{"up", "", 0},
				{"up", "x", 1},
				{"up", "aaaab", 3},
			} {
				app.Key(step.key)
				end := s.State().Selection.HeadPos()
				if end.Parent().TextContent() != step.text || end.ParentOffset != step.offset {
					t.Fatalf("%s: head %q:%d; want %q:%d", step.key, end.Parent().TextContent(), end.ParentOffset, step.text, step.offset)
				}
			}
		})
	}
}

func TestVerticalCaretWrapBoundaryFlipsUpstreamWithoutChangingPos(t *testing.T) {
	s := session(t, "a\n\na")
	st := s.State()
	mention := st.Schema.Nodes["mention"].Create(richeditor.Attrs{"id": "u1", "label": "Alice"}, nil, nil)
	// First paragraph becomes: "a" followed by an inline mention leaf that wraps onto line 2.
	tr := st.Tr().Insert(2, mention)
	// Start at the end of the second paragraph ("a"), whose trailing x sits right of "a"
	// on line 0 and closer to the leading edge of the wider mention on line 1.
	start := tr.Doc.Child(0).NodeSize() + 1 + tr.Doc.Child(1).Content.Size
	s.Dispatch(tr.SetSelection(richeditor.TextSelectionAt(tr.Doc, start, start)))

	ref := &richeditor.Ref{}
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
		v.AutoFocus = true
		v.Ref = ref
		v.Styles.Nodes = map[string]core.Style{"paragraph": {Width: core.Pt(42), FontSize: 20}}
		v.NodeViews = map[string]richeditor.NodeView{
			"mention": func(cx *core.Scope, p richeditor.NodeProps) core.Node {
				return core.View{Style: core.Style{Width: core.Pt(40), Height: core.Pt(16)}}
			},
		}
	}))
	app.Settle()

	app.Key("up")
	app.Settle()
	boundaryPos := s.State().Selection.Head()
	if boundaryPos != 2 {
		t.Fatalf("first up landed at pos %d, want wrap boundary pos 2", boundaryPos)
	}
	line1 := ref.PageBounds(boundaryPos)

	// Moving up again stays at the exact same document position (2) while flipping
	// lineUpstream to place the caret at the trailing edge of line 0.
	app.Key("up")
	app.Settle()
	if got := s.State().Selection.Head(); got != boundaryPos {
		t.Fatalf("second up changed pos %d -> %d; want unchanged pos %d", boundaryPos, got, boundaryPos)
	}
	line0 := ref.PageBounds(boundaryPos)
	if line0.Origin.Y >= line1.Origin.Y || line0.Origin.X <= line1.Origin.X {
		t.Fatalf("up at wrap boundary did not move caret to end of previous line: line0=%+v line1=%+v", line0, line1)
	}

	// Moving down flips lineUpstream back to false at the same pos, returning to line 1.
	app.Key("down")
	app.Settle()
	if got := s.State().Selection.Head(); got != boundaryPos {
		t.Fatalf("down at wrap boundary changed pos %d -> %d; want unchanged pos %d", boundaryPos, got, boundaryPos)
	}
	backToLine1 := ref.PageBounds(boundaryPos)
	if backToLine1.Origin.Y != line1.Origin.Y || backToLine1.Origin.X != line1.Origin.X {
		t.Fatalf("down at wrap boundary did not return caret to start of line 1: got=%+v want=%+v", backToLine1, line1)
	}

	// Another down crosses out of the wrapped paragraph into the second paragraph.
	app.Key("down")
	if end := s.State().Selection.HeadPos(); end.Parent().TextContent() != "a" || s.State().Selection.Head() != start {
		t.Fatalf("second down head %d (%q), want %d", s.State().Selection.Head(), end.Parent().TextContent(), start)
	}
}

func TestVerticalCaretMultiColumnTable(t *testing.T) {
	s := session(t, "")
	sc := s.State().Schema
	para := func(text string) *richeditor.Node {
		return sc.Node("paragraph", nil, sc.Text(text))
	}
	cell := func(texts ...string) *richeditor.Node {
		kids := make([]*richeditor.Node, len(texts))
		for i, text := range texts {
			kids[i] = para(text)
		}
		return sc.Node("tableCell", nil, kids...)
	}
	row := func(cells ...*richeditor.Node) *richeditor.Node {
		return sc.Node("tableRow", nil, cells...)
	}
	doc := sc.Node("doc", nil,
		para("before"),
		sc.Node("table", nil,
			row(cell("a1", "a2", "a3"), cell("b1")),
			row(cell("c1", "c2", "c3"), cell("d1", "d2")),
		),
		para("after"),
	)

	findParaStart := func(target string) int {
		pos := -1
		doc.Descendants(func(n *richeditor.Node, at int, _ *richeditor.Node, _ int) bool {
			if n.Type.Name == "paragraph" && n.TextContent() == target {
				pos = at + 1
				return false
			}
			return true
		})
		if pos < 0 {
			t.Fatalf("paragraph %q not found", target)
		}
		return pos
	}

	b1Pos := findParaStart("b1") + 1
	st, err := richeditor.NewState(richeditor.StateConfig{
		Doc:       doc,
		Plugins:   s.State().Plugins,
		Selection: richeditor.TextSelectionAt(doc, b1Pos, b1Pos),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.UpdateState(st)

	app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
		v.AutoFocus = true
		v.Styles.Content = core.Style{Gap: 0}
	}))
	app.Settle()

	// Column 2 (shorter than column 1) moves strictly down and back up within column 2.
	for _, step := range []struct {
		key, text string
	}{
		{"down", "d1"},
		{"down", "d2"},
		{"down", "after"},
		{"up", "d2"},
		{"up", "d1"},
		{"up", "b1"},
		{"up", "before"},
	} {
		app.Key(step.key)
		if got := s.State().Selection.HeadPos().Parent().TextContent(); got != step.text {
			t.Fatalf("col2 %s: landed in %q, want %q", step.key, got, step.text)
		}
	}

	// Column 2 starting at offset 0 (right on the column boundary) still stays in column 2.
	b1Start := findParaStart("b1")
	cur := s.State()
	s.Dispatch(cur.Tr().SetSelection(richeditor.TextSelectionAt(cur.Doc, b1Start, b1Start)))
	app.Settle()
	for _, step := range []struct {
		key, text string
	}{
		{"down", "d1"},
		{"down", "d2"},
		{"down", "after"},
		{"up", "d2"},
		{"up", "d1"},
		{"up", "b1"},
	} {
		app.Key(step.key)
		if got := s.State().Selection.HeadPos().Parent().TextContent(); got != step.text {
			t.Fatalf("col2@0 %s: landed in %q, want %q", step.key, got, step.text)
		}
	}

	// Column 1 traverses every paragraph across both cells and back up.
	a1Pos := findParaStart("a1") + 1
	cur = s.State()
	s.Dispatch(cur.Tr().SetSelection(richeditor.TextSelectionAt(cur.Doc, a1Pos, a1Pos)))
	app.Settle()
	for _, step := range []struct {
		key, text string
	}{
		{"down", "a2"},
		{"down", "a3"},
		{"down", "c1"},
		{"down", "c2"},
		{"down", "c3"},
		{"down", "after"},
		{"up", "c3"},
		{"up", "c2"},
		{"up", "c1"},
		{"up", "a3"},
		{"up", "a2"},
		{"up", "a1"},
		{"up", "before"},
	} {
		app.Key(step.key)
		if got := s.State().Selection.HeadPos().Parent().TextContent(); got != step.text {
			t.Fatalf("col1 %s: landed in %q, want %q", step.key, got, step.text)
		}
	}
}
