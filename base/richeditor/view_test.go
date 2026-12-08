package richeditor_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func session(t *testing.T, markdown string) *richeditor.Session {
	t.Helper()
	exts := append(richeditor.StarterKit(richeditor.StarterOptions{}), richeditor.TableKit(richeditor.TableOptions{}),
		richeditor.Mention(richeditor.MentionOptions{}))
	s, err := richeditor.NewSession(richeditor.SessionConfig{Extensions: exts, Markdown: markdown})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func desktop() nsgotest.Option {
	return nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})
}

func view(s *richeditor.Session, more ...func(*richeditor.View)) func(*core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		v := richeditor.View{Editor: s, TestID: "rich", Label: "Doc", Placeholder: "Write…", Style: core.Style{Width: core.Pt(500), Height: core.Pt(300)}}
		for _, f := range more {
			f(&v)
		}
		return v
	}
}

func TestViewShowsBlocksAndMarks(t *testing.T) {
	s := session(t, "# Title\n\nSome **bold** text\n\n- one\n- two\n\n1. first\n")
	bold := core.Style{FontWeight: core.FontWeightBold}
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
		v.Styles.Marks = map[string]core.Style{"bold": bold}
		v.Styles.Nodes = map[string]core.Style{"heading": {FontSize: 24}, "heading[level=1]": {FontSize: 30}}
	}), desktop())
	app.Find("text:Title")
	if got := app.Find("text:Title").TextStyle.Font.Size; got != 30 {
		t.Fatalf("heading font %v", got)
	}
	if style := app.SpanStyle("text:bold"); style.Font.Weight != core.FontWeightBold {
		t.Fatalf("span %+v", style)
	}
	if n := len(app.Query(`text:"•"`)); n != 2 {
		t.Fatalf("%d bullets", n)
	}
	app.Find(`text:"1."`)
}

func TestViewTypesAndMoves(t *testing.T) {
	s := session(t, "")
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) { v.AutoFocus = true }), desktop())
	app.Find("text:Write…")
	field := "role:textbox"
	app.Press("id:rich-editor-content")
	app.Type(field, "hi there")
	if got := s.Text(); got != "hi there" {
		t.Fatalf("typed %q", got)
	}
	if app.Exists("text:Write…") {
		t.Fatal("the placeholder stays")
	}
	app.Key("enter")
	app.Type(field, "next")
	if got := s.Text(); got != "hi there\n\nnext" {
		t.Fatalf("typed %q", got)
	}
	app.Key("left")
	app.Key("left")
	if got := s.State().Selection.Head(); got != 13 {
		t.Fatalf("head %d", got)
	}
	app.Key("up")
	app.Settle()
	if got := s.State().Selection.FromPos().Parent().TextContent(); got != "hi there" {
		t.Fatalf("up went to %q", got)
	}
	app.Key("shift+end")
	if s.State().Selection.Empty() {
		t.Fatal("shift+end selected nothing")
	}
	app.Settle()
	if len(app.Query("id:rich-editor-selection")) == 0 {
		t.Fatal("no selection box")
	}
	app.Key("mod+b")
	if md := s.Markdown(); !strings.Contains(md, "**") {
		t.Fatalf("no bold: %q", md)
	}
	app.Key("mod+z")
	if md := s.Markdown(); strings.Contains(md, "**") {
		t.Fatalf("undo left %q", md)
	}
}

func TestViewPressesAndWords(t *testing.T) {
	s := session(t, "one two three\n\nsecond line\n")
	app := nsgotest.Start(t, view(s), desktop())
	app.Settle()
	app.Press("id:rich-editor-content >> text:one two three")
	app.Press("id:rich-editor-content >> text:one two three")
	if got := selected(s); got == "" || strings.Contains(got, " ") {
		t.Fatalf("a double press selected %q", got)
	}
}

func TestViewWordBoundariesMixedCJKAndCode(t *testing.T) {
	s := session(t, "调试NSGo输入框 git.demo.io don't 3.14\n")
	app := nsgotest.Start(t, view(s), desktop())
	app.Settle()

	// doubleClick double-clicks dx points right of the caret at docPos.
	doubleClick := func(docPos int, dx float64) string {
		t.Helper()
		app.Advance(time.Second)
		c, ok := s.CoordsAtPos(docPos)
		if !ok {
			t.Fatalf("no coords for pos %d", docPos)
		}
		pt := core.Point{X: core.Points(c.X + dx), Y: core.Points(c.Y + c.Height/2)}
		app.PressAt("id:rich-editor-content", pt)
		app.PressAt("id:rich-editor-content", pt)
		return selected(s)
	}

	// Doc pos 1..3 is "调试", 3..7 is "NSGo", 7..10 is "输入框".
	if got := doubleClick(4, 1); got != "NSGo" {
		t.Fatalf("double-clicking NSGo in mixed CJK selected %q, want NSGo", got)
	}
	// The trailing half of NSGo's "o" puts the nearest caret before "输".
	if got := doubleClick(7, -1); got != "NSGo" {
		t.Fatalf("double-clicking the end of NSGo selected %q, want NSGo", got)
	}
	// "git.demo.io" starts at pos 11; "demo" starts at pos 15.
	if got := doubleClick(16, 1); got != "demo" {
		t.Fatalf("double-clicking domain part selected %q, want demo", got)
	}
	// "don't" is 23..28, the space after it 28..29.
	if got := doubleClick(25, 1); got != "don't" {
		t.Fatalf("double-clicking contraction selected %q, want don't", got)
	}
	if got := doubleClick(28, -1); got != "don't" {
		t.Fatalf("double-clicking the end of don't selected %q, want don't", got)
	}
	if got := doubleClick(28, 1); got != " " {
		t.Fatalf("double-clicking the space after don't selected %q, want a space", got)
	}
	// "3.14" starts at pos 29.
	if got := doubleClick(30, 1); got != "3.14" {
		t.Fatalf("double-clicking decimal selected %q, want 3.14", got)
	}

	// Option/Ctrl+Right steps cleanly across mixed CJK+English without swallowing the whole run.
	s.Dispatch(s.State().Tr().SetSelection(richeditor.TextSelectionAt(s.State().Doc, 3, 3)))
	s.MoveWord(1, false)
	if got := s.State().Selection.Head(); got != 7 {
		t.Fatalf("MoveWord forward from NSGo start = %d, want 7", got)
	}
}

func TestMoveWordSkipsWholeInlineAtom(t *testing.T) {
	extensions := append(richeditor.StarterKit(richeditor.StarterOptions{}), richeditor.Extension{
		Name: "inlineAtom", Nodes: []richeditor.NodeSpec{{Name: "inlineAtom", Inline: true, Group: "inline", Atom: true, Content: "text*"}},
	})
	s, err := richeditor.NewSession(richeditor.SessionConfig{
		Extensions: extensions,
		JSON:       `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"a"},{"type":"inlineAtom","content":[{"type":"text","text":"inside"}]},{"type":"text","text":" b"}]}]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	st := s.State()
	s.Dispatch(st.Tr().SetSelection(richeditor.TextSelectionAt(st.Doc, 2, 2)))
	s.MoveWord(1, false)
	if got := s.State().Selection.Head(); got != 10 {
		t.Fatalf("forward over atom = %d, want 10", got)
	}
	s.MoveWord(-1, false)
	if got := s.State().Selection.Head(); got != 2 {
		t.Fatalf("backward over atom = %d, want 2", got)
	}
}

func selected(s *richeditor.Session) string {
	sel := s.State().Selection
	return s.State().Doc.TextBetween(sel.From(), sel.To(), "\n", "")
}

func TestViewComposes(t *testing.T) {
	s := session(t, "ab\n")
	app := nsgotest.Start(t, view(s), desktop())
	app.Press("id:rich-editor-content")
	s.Dispatch(s.State().Tr().SetSelection(richeditor.TextSelectionAt(s.State().Doc, 2, 2)))
	app.Compose("role:textbox", "ni")
	app.Find("text:anib")
	if got := s.Text(); got != "ab" {
		t.Fatalf("the document does not wait for the composition: %q", got)
	}
	app.Compose("role:textbox", "你")
	app.Type("role:textbox", "你")
	app.Compose("role:textbox", "")
	if got := s.Text(); got != "a你b" {
		t.Fatalf("committed %q", got)
	}
	if richeditor.UndoDepth(s.State()) != 1 {
		t.Fatalf("depth %d", richeditor.UndoDepth(s.State()))
	}
}

func TestViewDrawsTablesAndBubbleMenu(t *testing.T) {
	s := session(t, "| a | b |\n| --- | --- |\n| c | d |\n\nend\n")
	var shown *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		shown = core.NewSignal(cx, false)
		return view(s, func(v *richeditor.View) {
			v.BubbleMenu = func() core.Node {
				if shown.Get() {
					return core.Text{Content: "menu"}
				}
				return nil
			}
		})(cx)
	}, desktop())
	app.Settle()
	a, d := app.Find(`text:"a"`).Parent, app.Find(`text:"d"`).Parent
	if a.Frame.Origin.X == d.Frame.Origin.X || a.Frame.Origin.Y == d.Frame.Origin.Y {
		t.Fatalf("cells stacked: %+v %+v", a.Frame, d.Frame)
	}
	doc := s.State().Doc
	first := 2
	s.Run(richeditor.SetCellSelection(first, first+doc.Child(0).Child(0).Child(0).NodeSize()))
	app.Settle()
	if n := len(app.Query("id:rich-editor-selected-cell")); n != 2 {
		t.Fatalf("%d selected cells", n)
	}
	if !s.Run(richeditor.MergeCells) {
		t.Fatal("merge")
	}
	app.Settle()
	if n := len(app.Query("id:rich-editor-table-grip")); n != 4 {
		t.Fatalf("%d grips", n)
	}
	shown.Set(true)
	app.Settle()
	app.Find("text:menu")
}

func TestViewMovesAColumnByItsGrip(t *testing.T) {
	s := session(t, "| a | b |\n| --- | --- |\n| c | d |\n")
	app := nsgotest.Start(t, view(s), desktop())
	s.Dispatch(s.State().Tr().SetSelection(richeditor.TextSelectionAt(s.State().Doc, 4, 4)))
	app.Settle()
	grips := app.Query("id:rich-editor-table-grip")
	if len(grips) != 4 {
		t.Fatalf("%d grips", len(grips))
	}
	width := app.Find("id:rich-editor-content").Frame.Size.Width
	app.Drag("id:rich-editor-table-grip >> nth=0", core.Point{X: 0, Y: 0}, core.Point{X: width * 0.5, Y: 0}, core.Point{X: width * 0.75, Y: 0})
	app.Settle()
	row := s.State().Doc.Child(0).Child(0)
	if got := row.Child(0).TextContent(); got != "b" {
		t.Fatalf("the first title is %q after the drag: %s", got, s.State().Doc)
	}
	if _, ok := s.State().Selection.(*richeditor.CellSelection); !ok {
		t.Fatalf("selection %T, want the moved column's cells", s.State().Selection)
	}
}

func TestViewResizesAColumnByItsBand(t *testing.T) {
	// Three rows: a band's middle is then clear of the rows' bands.
	s := session(t, "| a | b |\n| --- | --- |\n| c | d |\n| e | f |\n")
	app := nsgotest.Start(t, view(s), desktop())
	app.Settle()
	app.Drag("id:rich-editor-table-band >> nth=0", core.Point{}, core.Point{X: -60, Y: 0})
	app.Settle()
	widths := richeditor.ColumnWidths(s.State().Doc.Child(0))
	if widths[0] != 190 {
		t.Fatalf("widths %v, want the first 250 less 60", widths)
	}
	if got := richeditor.UndoDepth(s.State()); got != 1 {
		t.Fatalf("a drag is one undo step, took %d", got)
	}
}

func TestViewDrawsAndFillsTheGapCursor(t *testing.T) {
	s := session(t, "| a | b |\n| --- | --- |\n| c | d |\n")
	app := nsgotest.Start(t, view(s), desktop())
	app.Press("id:rich-editor-content")
	s.Dispatch(s.State().Tr().SetSelection(richeditor.NewGapCursor(s.State().Doc.Resolve(0))))
	app.Settle()
	gap := app.Find("id:rich-editor-gap-cursor")
	table := app.Find(`text:"a"`).Parent.Parent
	if gap.Frame.Origin.Y > table.Frame.Origin.Y || gap.Frame.Size.Width != 20 {
		t.Fatalf("gap cursor %+v over the table %+v", gap.Frame, table.Frame)
	}
	app.Compose("role:textbox", "x")
	app.Type("role:textbox", "x")
	app.Compose("role:textbox", "")
	doc := s.State().Doc
	if doc.Child(0).Type.Name != "paragraph" || doc.Child(0).TextContent() != "x" || doc.Child(1).Type.Name != "table" {
		t.Fatalf("doc %s", doc)
	}
	if app.Exists("id:rich-editor-gap-cursor") {
		t.Fatal("the gap cursor stays after typing")
	}
}

func TestViewShowsWidgetDecorations(t *testing.T) {
	widgets := &richeditor.Plugin{Key: "widgets", Decorations: func(st *richeditor.State) []richeditor.Decoration {
		return []richeditor.Decoration{
			{From: 3, To: 3, Key: "after", Widget: func(*core.Scope) core.Node {
				return core.View{TestID: "widget", Style: core.Style{Width: core.Pt(30), Height: core.Pt(10)}}
			}},
			{From: 3, To: 3, Key: "before", Side: -1, Widget: func(*core.Scope) core.Node {
				return core.View{TestID: "widget-before", Style: core.Style{Width: core.Pt(30), Height: core.Pt(10)}}
			}},
		}
	}}
	exts := append(richeditor.StarterKit(richeditor.StarterOptions{}), richeditor.Extension{Name: "widgets", Plugins: func(*richeditor.Schema) []*richeditor.Plugin { return []*richeditor.Plugin{widgets} }})
	s, err := richeditor.NewSession(richeditor.SessionConfig{Extensions: exts, Markdown: "abcd\n"})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, view(s), desktop())
	app.Press("id:rich-editor-content")
	s.Dispatch(s.State().Tr().SetSelection(richeditor.TextSelectionAt(s.State().Doc, 3, 3)))
	app.Settle()
	before, after := app.Find("id:widget-before"), app.Find("id:widget")
	caret := app.Find("id:rich-editor-caret")
	bx, ax, cx := pageX(before), pageX(after), pageX(caret)
	if !(bx+30 <= cx+1 && cx <= ax+1) {
		t.Fatalf("caret at %v between the widgets at %v and %v", cx, bx, ax)
	}
	app.Type("role:textbox", "Z")
	if got := s.Text(); got != "abZcd" {
		t.Fatalf("typed %q: widgets took positions", got)
	}
}

func TestViewShowsInlineNodeViews(t *testing.T) {
	s := session(t, "hi\n")
	if !s.RunNamed("insertMention", richeditor.Attrs{"id": "1", "label": "Alice"}) {
		t.Fatal("insert")
	}
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
		v.NodeViews = map[string]richeditor.NodeView{
			"mention": func(cx *core.Scope, p richeditor.NodeProps) core.Node {
				return core.View{TestID: "mention", Style: core.Style{Width: core.Pt(30), Height: core.Pt(10)},
					Children: []core.Node{core.Text{ContentFunc: func() string { return p.Node().AttrStr("label") }}}}
			},
		}
	}), desktop())
	// The node's own view is in the line, not its text.
	chip := app.Find("id:mention")
	if chip.Parent == nil {
		t.Fatal("the mention's view is not mounted")
	}
	app.Find("text:Alice")
	if got := s.Text(); got != "@Alice hi" {
		t.Fatalf("text %q", got)
	}
	// A press selects the node atomically.
	app.Press("id:mention")
	sel, ok := s.State().Selection.(*richeditor.NodeSelection)
	if !ok || sel.Node.Type.Name != "mention" || sel.From() != 1 {
		t.Fatalf("selection %+v", s.State().Selection)
	}
	// Typing replaces the node whole, one position.
	app.Type("role:textbox", "Z")
	if got := s.Text(); got != "Z hi" {
		t.Fatalf("typed %q", got)
	}
}

// pageX is a view's left in the surface.
func pageX(v *nsgotest.View) core.Points {
	x := v.Frame.Origin.X
	for p := v.Parent; p != nil; p = p.Parent {
		x += p.Frame.Origin.X - p.Offset.X
	}
	return x
}

func TestViewDragsABlockByAHandle(t *testing.T) {
	s := session(t, "one\n\ntwo\n\nthree\n")
	app := nsgotest.Start(t, view(s), desktop())
	app.Settle()
	if _, ok := s.PosAtPageCoords(0, 0); !ok {
		t.Fatal("no page geometry")
	}
	start, ok := s.PageCoordsAtPos(2)
	if !ok {
		t.Fatal("no page coordinates")
	}
	if pos, _ := s.PosAtPageCoords(start.X, start.Y+start.Height/2); pos != 2 {
		t.Fatalf("page point maps to %d", pos)
	}
	var drop richeditor.Rect2
	app.Post(func() {
		if !s.DragBlock(2, start.X-20, start.Y) {
			t.Error("the drag did not start")
		}
		end := s.State().Doc.Content.Size - 1
		last, _ := s.PageCoordsAtPos(end)
		drop = last
		s.DragTo(last.X-20, last.Y+last.Height-1)
	})
	app.Settle()
	cursor := app.Find("id:rich-editor-drop-cursor")
	if y := float64(cursor.Frame.Origin.Y); y < drop.Y {
		t.Fatalf("drop cursor at %v, above the last line at %v", y, drop.Y)
	}
	app.Post(func() {
		if !s.EndDrag() {
			t.Error("not dropped")
		}
	})
	app.Settle()
	if got := s.Text(); got != "two\n\nthree\n\none" {
		t.Fatalf("dropped to %q", got)
	}
	if app.Exists("id:rich-editor-drop-cursor") {
		t.Fatal("the drop cursor stays")
	}
	if got := richeditor.UndoDepth(s.State()); got != 1 {
		t.Fatalf("a drop is one undo step, took %d", got)
	}
}

func TestViewLongContinuousInputKeepsSinkAlive(t *testing.T) {
	s := session(t, "")
	var ref richeditor.Ref
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) {
		v.Ref = &ref
		v.AutoFocus = true
	}), nsgotest.Size(1024, 768), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet}))
	app.Press("id:rich-editor-content")

	// Stream >256 UTF-8 bytes of Chinese dictation/typing without moving the caret.
	// Resetting the hidden sink mid-stream would send ItemInputValue("") to UIKit
	// and abort an active iOS/iPadOS voice dictation session.
	chunk := "这是一段持续语音输入测试文本内容" // 48 UTF-8 bytes per chunk
	var want strings.Builder
	for i := range 8 {
		app.Type("role:textbox", chunk)
		want.WriteString(chunk)
		sink := app.Find("role:textbox")
		if sink.Text != want.String() {
			t.Fatalf("chunk %d (%d bytes): sink value was reset to %q (len %d), want %d bytes",
				i, want.Len(), sink.Text, len(sink.Text), want.Len())
		}
	}
	if len(want.String()) <= 256 {
		t.Fatalf("test setup error: total bytes = %d, want > 256", want.Len())
	}
	if got := s.Text(); got != want.String() {
		t.Fatalf("doc text len = %d, want %d", len(got), len(want.String()))
	}

	// An external document reset (e.g. tapping a Send button outside the editor)
	// clears the sink so stale text does not carry into the next draft.
	app.Post(func() {
		doc := s.State().Doc
		empty := doc.Type.Schema.Nodes["paragraph"].Create(nil, nil, nil)
		s.Dispatch(s.State().Tr().ReplaceRangeWith(0, doc.Content.Size, empty))
	})
	app.Settle()
	if got := app.Find("role:textbox").Text; got != "" {
		t.Fatalf("external doc reset left sink value %q, want empty", got)
	}

	// Blurring also clears the sink once editing ends.
	app.Type("role:textbox", "下一条消息")
	if got := app.Find("role:textbox").Text; got != "下一条消息" {
		t.Fatalf("sink before blur = %q, want 下一条消息", got)
	}
	app.Post(func() { ref.Blur() })
	app.Settle()
	if got := app.Find("role:textbox").Text; got != "" {
		t.Fatalf("blur left sink value %q, want empty", got)
	}
}

func TestViewSinkKeepsInlineNodes(t *testing.T) {
	s := session(t, "hi")
	tr := s.State().Tr().InsertText(" ", 3, 3)
	tr.Insert(4, s.State().Schema.Nodes["mention"].Create(richeditor.Attrs{"id": "u1", "label": "Alice"}, nil, nil))
	tr.SetSelection(richeditor.SelectionAtEnd(tr.Doc))
	s.Dispatch(tr)
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) { v.AutoFocus = true }),
		nsgotest.Environment(core.Environment{OS: core.OSIOS}))
	app.Settle()

	// The sink stands a character a single-line UITextField keeps for the
	// mention, and typing after it keeps the mention.
	if got := app.Find("role:textbox"); got.Text != "hi \u2063" || got.Selection != (core.TextRange{Start: 4, End: 4}) {
		t.Fatalf("sink %q selecting %v", got.Text, got.Selection)
	}
	app.Type("role:textbox", "!")
	p := s.State().Doc.Child(0)
	if p.ChildCount() != 3 || p.Child(1).Type.Name != "mention" || p.Child(2).Text != "!" {
		t.Fatalf("typed after the mention into %s", p)
	}
}

func TestViewMovesTheCaretWithTheKeyboardsCaretControl(t *testing.T) {
	s := session(t, "first\n\nsecond\n")
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) { v.AutoFocus = true }),
		nsgotest.Environment(core.Environment{OS: core.OSIOS}))
	app.Post(func() { s.Dispatch(s.State().Tr().SetSelection(richeditor.SelectionAtEnd(s.State().Doc))) })
	app.Settle()

	// The drag moves the caret through the editor's lines, from where it
	// was: up to the paragraph above, then to that line's start.
	first := app.Find("id:rich-editor-content >> text:first").Frame
	second := app.Find("id:rich-editor-content >> text:second").Frame
	up := first.Origin.Y - second.Origin.Y
	app.DragCaret("role:textbox", core.Point{Y: up / 2}, core.Point{Y: up})
	app.Settle()
	if got := s.State().Selection.Head(); got < 1 || got > 6 {
		t.Fatalf("caret at %d after dragging a line up, want in the first paragraph", got)
	}
	app.DragCaret("role:textbox", core.Point{X: -second.Size.Width - 20, Y: up})
	app.Settle()
	if got := s.State().Selection.Head(); got != 1 {
		t.Fatalf("caret at %d after dragging to the line's start, want 1", got)
	}
	if got := app.Find("role:textbox"); got.Selection != (core.TextRange{}) {
		t.Fatalf("sink selecting %v, want the caret at its start", got.Selection)
	}
}

func TestViewKeepsSinkThroughChangesThatLeaveItsText(t *testing.T) {
	s := session(t, "intro\n\n")
	var app *nsgotest.App
	s.DispatchTransaction = func(tr *richeditor.Transaction) {
		app.Post(func() { s.Apply(tr) })
	}
	app = nsgotest.Start(t, view(s, func(v *richeditor.View) { v.AutoFocus = true }),
		nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet}))
	app.Post(func() { s.Dispatch(s.State().Tr().SetSelection(richeditor.SelectionAtEnd(s.State().Doc))) })
	app.Settle()

	// Transactions applied after their typing keep the sink, which holds
	// the paragraph with the caret.
	app.Type("role:textbox", "hello")
	app.Settle()
	app.Type("role:textbox", " world")
	app.Settle()
	if got := app.Find("role:textbox").Text; got != "introhello world" {
		t.Fatalf("deferred dispatch left sink %q, want %q", got, "introhello world")
	}

	// A change before the caret, such as a collaborator's, gives the sink
	// the paragraph's new text with the caret where it was.
	app.Post(func() { s.Dispatch(s.State().Tr().InsertText("!", 6, 6)) })
	app.Settle()
	sink := app.Find("role:textbox")
	if sink.Text != "intro!hello world" || sink.Selection != (core.TextRange{Start: 17, End: 17}) {
		t.Fatalf("sink %q selecting %v after a change before the caret", sink.Text, sink.Selection)
	}
	if got := s.Text(); !strings.HasSuffix(got, "hello world") || !strings.HasPrefix(got, "intro!") {
		t.Fatalf("doc text = %q", got)
	}
}

func TestViewFocusesConfinedEditorOnPress(t *testing.T) {
	const target = "Target paragraph"
	s := session(t, "First paragraph\n\n"+target+"\n")
	var ref richeditor.Ref
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(500), Height: core.Pt(300)}, Children: []core.Node{
			core.Func(func(cx *core.Scope) core.Node {
				cx.Confine()
				return richeditor.View{Editor: s, Ref: &ref, TestID: "rich", Label: "Doc",
					Style: core.Style{Width: core.Pt(500), Height: core.Pt(300)}}
			}),
		}}
	}, desktop())
	app.Settle()

	// Without user activation, a confined editor cannot take focus on its own.
	app.Post(func() { ref.Focus() })
	app.Settle()
	if app.Find("role:textbox").Focused {
		t.Fatal("programmatic Focus focused a confined editor without user activation")
	}

	app.Press("text:" + target)
	if !app.Find("role:textbox").Focused {
		t.Fatal("first press did not focus confined editor")
	}
	pos := s.State().Selection.FromPos()
	if got := pos.Parent().TextContent(); got != target {
		t.Fatalf("caret landed in %q, want %q", got, target)
	}
	want := target[:pos.ParentOffset] + "a" + target[pos.ParentOffset:]
	app.Type("role:textbox", "a")
	if got := s.State().Selection.FromPos().Parent().TextContent(); got != want {
		t.Fatalf("typing after first press left %q, want %q", got, want)
	}
}

func TestViewFollowsTheInputMethodsCaret(t *testing.T) {
	s := session(t, "first\n\nsecond\n")
	app := nsgotest.Start(t, view(s, func(v *richeditor.View) { v.AutoFocus = true }),
		nsgotest.Environment(core.Environment{OS: core.OSIOS}))
	app.Post(func() { s.Dispatch(s.State().Tr().SetSelection(richeditor.SelectionAtEnd(s.State().Doc))) })
	app.Settle()
	if got := app.Find("role:textbox"); got.Text != "first\u2029second" || got.Selection != (core.TextRange{Start: 12, End: 12}) {
		t.Fatalf("sink %q selecting %v, want the paragraphs with the caret at the end", got.Text, got.Selection)
	}

	// A keyboard's cursor swipe moves the caret in the sink, and the
	// editor's with it; typing goes in there.
	app.Select("role:textbox", 9, 9)
	app.Settle()
	if got := s.State().Selection.Head(); got != 11 {
		t.Fatalf("caret at %d after the input method moved it, want 11", got)
	}
	app.Type("role:textbox", "X")
	if got := s.Text(); got != "first\n\nsecXond" {
		t.Fatalf("typed into %q", got)
	}
	app.KeyPress("role:textbox", "Backspace")
	if got := s.Text(); got != "first\n\nsecond" {
		t.Fatalf("deleted into %q", got)
	}

	// The swipe goes on from one paragraph to the next, and a Backspace
	// at the paragraph's start joins it to the one before.
	app.Select("role:textbox", 5, 5)
	app.Settle()
	if got := s.State().Selection.Head(); got != 6 {
		t.Fatalf("caret at %d after the input method moved it to the first line's end, want 6", got)
	}
	app.Select("role:textbox", 6, 6)
	app.Settle()
	if got := s.State().Selection.Head(); got != 8 {
		t.Fatalf("caret at %d after the input method moved it to the next line, want 8", got)
	}
	app.KeyPress("role:textbox", "Backspace")
	app.Settle()
	if got := s.Text(); got != "firstsecond" {
		t.Fatalf("a Backspace at the start left %q", got)
	}
	if got := app.Find("role:textbox"); got.Text != "firstsecond" || got.Selection != (core.TextRange{Start: 5, End: 5}) {
		t.Fatalf("sink %q selecting %v after the join", got.Text, got.Selection)
	}
}
