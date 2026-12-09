package richeditor

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestWordDragKeepsTheInitialWord(t *testing.T) {
	s, err := NewSession(SessionConfig{Extensions: StarterKit(StarterOptions{}), Markdown: "foo:bar baz\n"})
	if err != nil {
		t.Fatal(err)
	}
	var ref Ref
	app := nsgotest.Start(t, func(*core.Scope) core.Node {
		return View{Editor: s, Ref: &ref, Style: core.Style{Width: core.Pt(500), Height: core.Pt(300)}}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()
	point := func(pos int, dx float64) core.Point {
		t.Helper()
		c, ok := s.CoordsAtPos(pos)
		if !ok {
			t.Fatalf("no coords at %d", pos)
		}
		return core.Point{X: core.Points(c.X + dx), Y: core.Points(c.Y + c.Height/2)}
	}
	checkSelection := func(want string) {
		t.Helper()
		st := s.State()
		if got := st.Doc.TextBetween(st.Selection.From(), st.Selection.To(), "\n", ""); got != want {
			t.Fatalf("selected %q, want %q", got, want)
		}
	}
	bar, colon := point(7, 1), point(5, -1)
	ref.v.pressDown(bar, 2, core.Modifiers{})
	checkSelection("bar")
	ref.v.extendTo(colon)
	checkSelection(":bar")
	ref.v.extendTo(bar)
	checkSelection("bar")
}

func TestSinkMovedIgnoresNegativeAndStaleRanges(t *testing.T) {
	s, err := NewSession(SessionConfig{Extensions: StarterKit(StarterOptions{}), Markdown: "first\n\nsecond\n"})
	if err != nil {
		t.Fatal(err)
	}
	var ref Ref
	app := nsgotest.Start(t, func(*core.Scope) core.Node {
		return View{Editor: s, Ref: &ref, AutoFocus: true, Style: core.Style{Width: core.Pt(500), Height: core.Pt(300)}}
	}, nsgotest.Environment(core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone}))
	app.Post(func() { s.Dispatch(s.State().Tr().SetSelection(SelectionAtEnd(s.State().Doc))) })
	app.Settle()

	endHead := s.State().Selection.Head()
	wantSel := core.TextRange{Start: 12, End: 12}

	// Negative platform indices (e.g. Android -1) and out-of-range selections
	// must be ignored rather than indexing v.sinkBlocks[-1] or resolving past Doc.
	app.Post(func() {
		ref.v.sinkMoved(core.TextRange{Start: -1, End: -1})
		ref.v.sinkMoved(core.TextRange{Start: -1, End: 2})
		ref.v.sinkMoved(core.TextRange{Start: 2, End: -1})
		ref.v.sinkMoved(core.TextRange{Start: 0, End: 99})
	})
	app.Settle()
	if got := s.State().Selection.Head(); got != endHead {
		t.Fatalf("head after negative/out-of-range sinkMoved = %d, want %d", got, endHead)
	}
	if ref.v.sinkSel != wantSel {
		t.Fatalf("sinkSel after negative/out-of-range sinkMoved = %v, want %v", ref.v.sinkSel, wantSel)
	}

	// A queued sinkMoved must bail out if an external edit replaces the document
	// before the posted callback runs, even when v.edits did not change and the
	// new document has the same text length.
	app.Post(func() {
		ref.v.sinkMoved(core.TextRange{Start: 2, End: 2})
		doc, err := ParseMarkdown(s.State().Schema, "alpha\n\nbeta!!\n")
		if err != nil {
			t.Error(err)
			return
		}
		tr := s.State().Tr().ReplaceWith(0, s.State().Doc.Content.Size, doc.Content.Content...)
		tr.SetSelection(TextSelectionAt(tr.Doc, 9, 9))
		s.Dispatch(tr)
	})
	app.Settle()
	if got := s.State().Selection.Head(); got != 9 {
		t.Fatalf("stale sinkMoved overwrote external edit selection: head = %d, want 9", got)
	}

	// A sinkMoved after a deferred/rejected edit whose v.typed diverged from
	// v.sinkText must not resolve a UTF-16 offset past the stale sinkBlocks.
	s.DispatchTransaction = func(*Transaction) {}
	app.Post(func() {
		ref.v.sinkChanged("alpha\u2029beta!!XY")
		ref.v.sinkMoved(core.TextRange{Start: 14, End: 14})
	})
	app.Settle()
	if got := s.State().Selection.Head(); got != 9 {
		t.Fatalf("stale sinkMoved after rejected edit changed selection: head = %d, want 9", got)
	}
}

func TestFlushSinkHandlesDeferredAndRejectedEditsAcrossParagraphs(t *testing.T) {
	s, err := NewSession(SessionConfig{Extensions: StarterKit(StarterOptions{}), Markdown: "first\n\nsecond\n"})
	if err != nil {
		t.Fatal(err)
	}
	var ref Ref
	app := nsgotest.Start(t, func(*core.Scope) core.Node {
		return View{Editor: s, Ref: &ref, AutoFocus: true, Style: core.Style{Width: core.Pt(500), Height: core.Pt(300)}}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))

	// Place caret at the end of the first paragraph (pos 6, sink offset 5).
	app.Post(func() { s.Dispatch(s.State().Tr().SetSelection(TextSelectionAt(s.State().Doc, 6, 6))) })
	app.Settle()

	// Back-to-back deferred edits in the first paragraph grow v.typed past the
	// paragraph separator's old offset in v.sinkBlocks. Falling back to the
	// relative path prevents jumping the selection into the second paragraph.
	var queued []*Transaction
	s.DispatchTransaction = func(tr *Transaction) {
		queued = append(queued, tr)
	}
	app.Post(func() {
		ref.v.sinkChanged("firsta\u2029second")
		ref.v.sinkChanged("firstab\u2029second")
		ref.v.sinkChanged("firstabc\u2029second")
	})
	app.Settle()

	if len(queued) != 3 {
		t.Fatalf("dispatched %d transactions for 3 deferred edits, want 3 (no stray SetSelection)", len(queued))
	}
	for i, tr := range queued {
		if !tr.DocChanged() {
			t.Fatalf("tx %d did not change doc (unexpected selection-only jump to %d)", i, tr.Selection().Head())
		}
		if got := tr.Doc.Child(1).TextContent(); got != "second" {
			t.Fatalf("tx %d corrupted second paragraph to %q, want %q", i, got, "second")
		}
	}

	// Restore normal dispatch and move the caret to the end of the second
	// paragraph (pos 14, sink offset 12, doc size 15).
	s.DispatchTransaction = nil
	app.Post(func() { s.Dispatch(s.State().Tr().SetSelection(SelectionAtEnd(s.State().Doc))) })
	app.Settle()

	// Back-to-back rejected edits past the end of the last paragraph must not
	// call v.sinkPos with stale v.sinkBlocks and panic in TextSelectionAt/Resolve.
	s.DispatchTransaction = func(*Transaction) {}
	app.Post(func() {
		ref.v.sinkChanged("first\u2029second1")
		ref.v.sinkChanged("first\u2029second12")
		ref.v.sinkChanged("first\u2029second123")
		ref.v.sinkChanged("first\u2029second12")
	})
	app.Settle()
	if got := s.Text(); got != "first\n\nsecond" {
		t.Fatalf("doc after rejected edits = %q, want %q", got, "first\n\nsecond")
	}

	// Verify back-to-back typing also succeeds when a plugin filters edits out
	// (leaving v.dirty false and v.typed != v.sinkText across multiple keys).
	s.DispatchTransaction = nil
	reject := true
	exts := append(StarterKit(StarterOptions{}), Extension{
		Name: "rejector",
		Plugins: func(*Schema) []*Plugin {
			return []*Plugin{{
				Key: "rejector",
				FilterTransaction: func(tr *Transaction, _ *State) bool {
					return !reject || !tr.DocChanged()
				},
			}}
		},
	})
	s2, err := NewSession(SessionConfig{Extensions: exts, Markdown: "first\n\nsecond\n"})
	if err != nil {
		t.Fatal(err)
	}
	app2 := nsgotest.Start(t, func(*core.Scope) core.Node {
		return View{Editor: s2, AutoFocus: true, Style: core.Style{Width: core.Pt(500), Height: core.Pt(300)}}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	app2.Post(func() { s2.Dispatch(s2.State().Tr().SetSelection(SelectionAtEnd(s2.State().Doc))) })
	app2.Settle()
	app2.Type("role:textbox", "xyz")
	if got := s2.Text(); got != "first\n\nsecond" {
		t.Fatalf("filtered doc = %q, want %q", got, "first\n\nsecond")
	}
	// Once edits are accepted again, typing resumes cleanly.
	reject = false
	app2.Type("role:textbox", "!")
	if got := s2.Text(); got != "first\n\nsecond!" {
		t.Fatalf("doc after unblocking filter = %q, want %q", got, "first\n\nsecond!")
	}
}
