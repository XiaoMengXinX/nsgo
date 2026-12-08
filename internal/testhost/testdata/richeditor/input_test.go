package richeditor_test

import (
	"strings"
	"testing"

	_ "github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestRichEditorTypingPreservesCodeBlock(t *testing.T) {
	const title = "代码与链接"
	s, err := richeditor.NewSession(richeditor.SessionConfig{
		Extensions: richeditor.StarterKit(richeditor.StarterOptions{}),
		Markdown:   "# " + title + "\n\nInline `code`.\n\n```python\n# 🙂\u2028a\u2029b\vc\nprint(1)\n\nprint(2)\n```\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	before := s.Markdown()
	const field = "role:textbox"
	app := nsgotest.Start(t, func(*core.Scope) core.Node {
		return richeditor.View{Editor: s, AutoFocus: true, Label: "Document", Style: core.Style{FlexGrow: 1}}
	})

	// A selection keeps the sink empty until the caret returns to the title.
	app.Post(func() {
		doc := s.State().Doc
		from := doc.FirstChild().NodeSize() + 1
		to := from + doc.Child(1).NodeSize() + 4
		s.Dispatch(s.State().Tr().SetSelection(richeditor.TextSelectionAt(doc, from, to)))
	})
	app.Settle()
	app.Post(func() {
		doc := s.State().Doc
		end := doc.FirstChild().NodeSize() - 1
		s.Dispatch(s.State().Tr().SetSelection(richeditor.TextSelectionAt(doc, end, end)))
	})
	app.Settle()
	app.Type(field, "1")
	if want := strings.Replace(before, title, title+"1", 1); s.Markdown() != want {
		t.Fatalf("typing in the title changed later blocks:\ngot  %q\nwant %q", s.Markdown(), want)
	}

	app.Post(func() {
		doc := s.State().Doc
		end := doc.Child(0).NodeSize() + doc.Child(1).NodeSize() + doc.Child(2).NodeSize() - 1
		s.Dispatch(s.State().Tr().SetSelection(richeditor.TextSelectionAt(doc, end, end)))
	})
	app.Settle()
	app.Type(field, "!")
	want := strings.Replace(before, title, title+"1", 1)
	want = strings.Replace(want, "print(2)", "print(2)!", 1)
	if got := s.Markdown(); got != want {
		t.Fatalf("typing after a code newline:\ngot  %q\nwant %q", got, want)
	}
}
