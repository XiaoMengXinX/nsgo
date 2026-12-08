package richeditor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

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
