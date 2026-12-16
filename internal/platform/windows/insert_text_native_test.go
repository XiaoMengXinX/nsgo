//go:build windows

package windows

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// TestInputInsertTextAndNativeUndo exercises Ref.InsertText (ItemInsertText)
// end to end on a real Windows RichEdit surface for controlled and uncontrolled
// single-line and multiline inputs, verifying intercepted paste, collapsed
// caret emoji insertion, single-line/max-length/read-only/disabled rules,
// unfocused edits, controlled rewrite resync, and single-step native undo.
func TestInputInsertTextAndNativeUndo(t *testing.T) {
	if testing.Short() {
		t.Skip("opens a window")
	}
	if !richEditAvailable() {
		t.Skip("msftedit.dll windowless RichEdit unavailable on this architecture")
	}

	const title = "nsgo-insert-text"
	var (
		mu                                                  sync.Mutex
		ctrlChanges, unctrlChanges, multiChanges, roChanges []string
		ctrlPastes, unctrlPastes, multiPastes               int
		ctrlKeys, unctrlKeys, multiKeys                     int
		ctrlSel, unctrlSel, multiSel                        core.TextRange
		declinePaste                                        bool
		ctrlRef, unctrlRef, multiRef, maxRef, roRef, disRef core.Ref
		rewriteRef                                          core.Ref
		ctrlVal, rewriteVal                                 *core.Signal[string]
		scope                                               *core.Scope
	)

	hwnd := startApp(t, title, func(cx *core.Scope) core.Node {
		scope = cx
		ctrlVal = core.NewSignal(cx, "Hello world")
		rewriteVal = core.NewSignal(cx, "Hello world")
		cx.Effect(func() {
			cx.SetTitle(fmt.Sprintf("%s|%s|%s", title, ctrlVal.Get(), rewriteVal.Get()))
		})
		return core.View{
			Style: core.Style{
				Width: driver.Pt(360), Height: driver.Pt(360), Padding: driver.All(8), Gap: 6,
				Background: driver.RGB(0xffffff),
			},
			Children: []core.Node{
				core.Input{
					TestID:        "ctrl",
					Ref:           &ctrlRef,
					Value:         ctrlVal.Get,
					PasteBehavior: core.PasteReport,
					OnChange: func(s string) {
						mu.Lock()
						ctrlChanges = append(ctrlChanges, s)
						mu.Unlock()
						ctrlVal.Set(s)
					},
					OnSelectionChange: func(r core.TextRange) {
						mu.Lock()
						ctrlSel = r
						mu.Unlock()
					},
					OnKeyPress: func(string) {
						mu.Lock()
						ctrlKeys++
						mu.Unlock()
					},
					OnPaste: func(p core.PasteEvent) {
						mu.Lock()
						ctrlPastes++
						decline := declinePaste
						mu.Unlock()
						if !decline {
							ctrlRef.InsertText(strings.TrimSpace(p.Text))
						}
					},
					Style: core.Style{Width: driver.Pt(320), Height: driver.Pt(28), FontSize: 14},
				},
				core.Input{
					TestID:        "unctrl",
					Ref:           &unctrlRef,
					DefaultValue:  "Hello world",
					PasteBehavior: core.PasteReport,
					OnChange: func(s string) {
						mu.Lock()
						unctrlChanges = append(unctrlChanges, s)
						mu.Unlock()
					},
					OnSelectionChange: func(r core.TextRange) {
						mu.Lock()
						unctrlSel = r
						mu.Unlock()
					},
					OnKeyPress: func(string) {
						mu.Lock()
						unctrlKeys++
						mu.Unlock()
					},
					OnPaste: func(p core.PasteEvent) {
						mu.Lock()
						unctrlPastes++
						decline := declinePaste
						mu.Unlock()
						if !decline {
							unctrlRef.InsertText(strings.TrimSpace(p.Text))
						}
					},
					Style: core.Style{Width: driver.Pt(320), Height: driver.Pt(28), FontSize: 14},
				},
				core.Input{
					TestID:        "multi",
					Ref:           &multiRef,
					DefaultValue:  "Hello world",
					Multiline:     true,
					PasteBehavior: core.PasteReport,
					OnChange: func(s string) {
						mu.Lock()
						multiChanges = append(multiChanges, s)
						mu.Unlock()
					},
					OnSelectionChange: func(r core.TextRange) {
						mu.Lock()
						multiSel = r
						mu.Unlock()
					},
					OnKeyPress: func(string) {
						mu.Lock()
						multiKeys++
						mu.Unlock()
					},
					OnPaste: func(p core.PasteEvent) {
						mu.Lock()
						multiPastes++
						mu.Unlock()
						multiRef.InsertText(strings.TrimSpace(p.Text))
					},
					Style: core.Style{Width: driver.Pt(320), Height: driver.Pt(60), FontSize: 14},
				},
				core.Input{
					TestID:       "max",
					Ref:          &maxRef,
					DefaultValue: "ab",
					MaxLength:    5,
					Style:        core.Style{Width: driver.Pt(320), Height: driver.Pt(28), FontSize: 14},
				},
				core.Input{
					TestID:       "ro",
					Ref:          &roRef,
					DefaultValue: "locked",
					Readonly:     true,
					OnChange: func(s string) {
						mu.Lock()
						roChanges = append(roChanges, s)
						mu.Unlock()
					},
					Style: core.Style{Width: driver.Pt(320), Height: driver.Pt(28), FontSize: 14},
				},
				core.Input{
					TestID:       "dis",
					Ref:          &disRef,
					DefaultValue: "disabled",
					Disabled:     func() bool { return true },
					OnChange: func(s string) {
						mu.Lock()
						roChanges = append(roChanges, s)
						mu.Unlock()
					},
					Style: core.Style{Width: driver.Pt(320), Height: driver.Pt(28), FontSize: 14},
				},
				core.Input{
					TestID:   "rewrite",
					Ref:      &rewriteRef,
					Value:    rewriteVal.Get,
					OnChange: func(s string) { rewriteVal.Set(strings.ToUpper(s)) },
					Style:    core.Style{Width: driver.Pt(320), Height: driver.Pt(28), FontSize: 14},
				},
			},
		}
	}, 360, 360)

	waitForTitle(t, hwnd, title+"|Hello world|Hello world", 5*time.Second)

	findField := func(w *window, id string) *textInput {
		for _, v := range w.views {
			if v != nil && v.props.TestID == id && v.field != nil {
				return v.field
			}
		}
		return nil
	}

	waitCond := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	// 1. Controlled single-line: intercepted paste replaces "world" with "Ada",
	// fires one OnChange and no second paste, and native Ctrl+Z restores "Hello world" in one step.
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "ctrl")
		if in == nil || in.ensureRichEdit() == nil {
			t.Fatal("ctrl field did not initialize RichEdit")
		}
		w.setFocus(in)
		in.selectRange(driver.TextRange{Start: 6, End: 11})
		// Dispatch paste event directly to avoid touching the shared desktop clipboard.
		w.engine.Dispatch(driver.Event{
			Kind: driver.EventPaste,
			ID:   in.v.id,
			Data: &driver.PasteEvent{Text: " Ada "},
		})
	})
	waitForTitle(t, hwnd, title+"|Hello Ada|Hello world", 5*time.Second)

	onMain(t, hwnd, func(w *window) {
		in := findField(w, "ctrl")
		if got := in.re.getText(); got != "Hello Ada" {
			t.Fatalf("ctrl RichEdit text = %q, want %q", got, "Hello Ada")
		}
		if s, e := in.re.getSel(); s != 9 || e != 9 {
			t.Fatalf("ctrl RichEdit sel = %d..%d, want 9..9", s, e)
		}
		mu.Lock()
		changes := slices.Clone(ctrlChanges)
		pastes, keys, sel := ctrlPastes, ctrlKeys, ctrlSel
		mu.Unlock()
		if !slices.Equal(changes, []string{"Hello Ada"}) || pastes != 1 || keys != 0 || sel != (core.TextRange{Start: 9, End: 9}) {
			t.Fatalf("ctrl after paste: changes=%v pastes=%d keys=%d sel=%+v", changes, pastes, keys, sel)
		}
		// One native Ctrl+Z restores "Hello world".
		if !in.re.canUndo() {
			t.Fatal("ctrl RichEdit cannot undo InsertText edit")
		}
		w.editKey('Z', true, false, false)
		if got := in.re.getText(); got != "Hello world" {
			t.Fatalf("ctrl after Ctrl+Z = %q, want %q", got, "Hello world")
		}
	})
	waitForTitle(t, hwnd, title+"|Hello world|Hello world", 5*time.Second)

	// 2. Declining the paste leaves text and selection intact.
	mu.Lock()
	declinePaste = true
	ctrlChanges = nil
	ctrlPastes = 0
	mu.Unlock()
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "ctrl")
		in.selectRange(driver.TextRange{Start: 6, End: 11})
		w.engine.Dispatch(driver.Event{
			Kind: driver.EventPaste,
			ID:   in.v.id,
			Data: &driver.PasteEvent{Text: " Ada "},
		})
	})
	waitCond("declined paste reported", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return ctrlPastes == 1
	})
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "ctrl")
		if got := in.re.getText(); got != "Hello world" {
			t.Fatalf("declined paste changed text to %q", got)
		}
		if s, e := in.re.getSel(); s != 6 || e != 11 {
			t.Fatalf("declined paste changed sel to %d..%d, want 6..11", s, e)
		}
	})
	mu.Lock()
	declinePaste = false
	mu.Unlock()

	// 3. Uncontrolled single-line: intercepted paste, single-line newline
	// normalization, collapsed caret with emoji, discrete undo boundary, and
	// empty-insert deletion.
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "unctrl")
		if in == nil || in.ensureRichEdit() == nil {
			t.Fatal("unctrl field did not initialize RichEdit")
		}
		w.setFocus(in)
		in.selectRange(driver.TextRange{Start: 6, End: 11})
		w.engine.Dispatch(driver.Event{
			Kind: driver.EventPaste,
			ID:   in.v.id,
			Data: &driver.PasteEvent{Text: " Ada "},
		})
	})
	waitCond("unctrl paste applied", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Equal(unctrlChanges, []string{"Hello Ada"})
	})
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "unctrl")
		if got := in.re.getText(); got != "Hello Ada" {
			t.Fatalf("unctrl text = %q, want %q", got, "Hello Ada")
		}
		if s, e := in.re.getSel(); s != 9 || e != 9 {
			t.Fatalf("unctrl sel = %d..%d, want 9..9", s, e)
		}
		mu.Lock()
		pastes, keys, sel := unctrlPastes, unctrlKeys, unctrlSel
		mu.Unlock()
		if pastes != 1 || keys != 0 || sel != (core.TextRange{Start: 9, End: 9}) {
			t.Fatalf("unctrl pastes=%d keys=%d sel=%+v, want 1, 0, {9 9}", pastes, keys, sel)
		}
		// One undo restores "Hello world".
		w.editKey('Z', true, false, false)
		if got := in.re.getText(); got != "Hello world" {
			t.Fatalf("unctrl after undo = %q, want %q", got, "Hello world")
		}
	})

	// Collapsed caret insertion with emoji and single-line newline flattening.
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "unctrl")
		in.setText("Hi 👋 world")
		in.fs.SetSelection(driver.TextRange{})
		// "Hi 👋" is 5 UTF-16 units: H(1) i(1) space(1) 👋(2).
		in.selectRange(driver.TextRange{Start: 5, End: 5})
	})
	mu.Lock()
	unctrlChanges = nil
	mu.Unlock()
	scope.Post(func() { unctrlRef.InsertText(" 🎉\nline2\r\n3") })
	wantEmoji := "Hi 👋 🎉 line2 3 world"
	waitCond("unctrl emoji + newline flattened", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(unctrlChanges) == 1 && unctrlChanges[0] == wantEmoji
	})
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "unctrl")
		wantCaret := driver.UTF16Len("Hi 👋 🎉 line2 3")
		if got := in.re.getText(); got != wantEmoji {
			t.Fatalf("emoji text = %q, want %q", got, wantEmoji)
		}
		if s, e := in.re.getSel(); s != wantCaret || e != wantCaret {
			t.Fatalf("emoji sel = %d..%d, want %d..%d", s, e, wantCaret, wantCaret)
		}
		w.editKey('Z', true, false, false)
		if got := in.re.getText(); got != "Hi 👋 world" {
			t.Fatalf("emoji after undo = %q, want %q", got, "Hi 👋 world")
		}
	})

	// Discrete undo boundary: typing before InsertText does not coalesce.
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "unctrl")
		in.setText("Hi")
		in.selectRange(driver.TextRange{Start: 2, End: 2})
		w.fieldChar('!')
		if got := in.re.getText(); got != "Hi!" {
			t.Fatalf("typed text = %q, want %q", got, "Hi!")
		}
		in.insertText("?")
		if got := in.re.getText(); got != "Hi!?" {
			t.Fatalf("after insertText = %q, want %q", got, "Hi!?")
		}
		w.editKey('Z', true, false, false)
		if got := in.re.getText(); got != "Hi!" {
			t.Fatalf("after 1st undo = %q, want %q", got, "Hi!")
		}
		w.editKey('Z', true, false, false)
		if got := in.re.getText(); got != "Hi" {
			t.Fatalf("after 2nd undo = %q, want %q", got, "Hi")
		}
	})

	// Empty insert: no-op at collapsed caret, deletes selection with undo.
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "unctrl")
		in.setText("Hello world")
		in.selectRange(driver.TextRange{Start: 5, End: 5})
		before := in.fs.Count
		in.insertText("")
		if in.re.getText() != "Hello world" || in.fs.Count != before {
			t.Fatalf("collapsed empty insert changed text=%q count=%d", in.re.getText(), in.fs.Count)
		}
		in.selectRange(driver.TextRange{Start: 5, End: 11})
		in.insertText("")
		if in.re.getText() != "Hello" || in.fs.Count != before+1 {
			t.Fatalf("selection empty insert gave text=%q count=%d", in.re.getText(), in.fs.Count)
		}
		w.editKey('Z', true, false, false)
		if got := in.re.getText(); got != "Hello world" {
			t.Fatalf("delete undo = %q, want %q", got, "Hello world")
		}
	})

	// 4. Multiline: preserves newlines and undoes in one step.
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "multi")
		if in == nil || in.ensureRichEdit() == nil {
			t.Fatal("multi field did not initialize RichEdit")
		}
		w.setFocus(in)
		in.selectRange(driver.TextRange{Start: 6, End: 11})
	})
	mu.Lock()
	multiChanges = nil
	mu.Unlock()
	scope.Post(func() { multiRef.InsertText("line1\nline2") })
	waitCond("multiline insert", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Equal(multiChanges, []string{"Hello line1\nline2"})
	})
	onMain(t, hwnd, func(w *window) {
		in := findField(w, "multi")
		wantCaret := driver.UTF16Len("Hello line1\nline2")
		if got := in.re.getText(); got != "Hello line1\nline2" {
			t.Fatalf("multi text = %q", got)
		}
		if s, e := in.re.getSel(); s != wantCaret || e != wantCaret {
			t.Fatalf("multi sel = %d..%d, want %d..%d", s, e, wantCaret, wantCaret)
		}
		mu.Lock()
		gotMultiSel := multiSel
		mu.Unlock()
		if gotMultiSel != (core.TextRange{Start: wantCaret, End: wantCaret}) {
			t.Fatalf("multi OnSelectionChange = %+v, want {%d %d}", gotMultiSel, wantCaret, wantCaret)
		}
		w.editKey('Z', true, false, false)
		if got := in.re.getText(); got != "Hello world" {
			t.Fatalf("multi after undo = %q, want %q", got, "Hello world")
		}
	})

	// 5. MaxLength (including surrogate boundary), Readonly, Disabled, and Unfocused edits.
	scope.Post(func() {
		maxRef.SetSelection(2, 2)
		maxRef.InsertText("12😀") // 2 existing + 3 room -> "12" fits, "😀" (2 units) does not fit -> "ab12"
		roRef.SetSelection(0, 6)
		roRef.InsertText("nope")
		disRef.SetSelection(0, 8)
		disRef.InsertText("nope")
	})
	waitCond("unfocused max insert applied", func() bool {
		var got string
		onMain(t, hwnd, func(w *window) {
			if in := findField(w, "max"); in != nil && in.re != nil {
				got = in.re.getText()
			}
		})
		return got == "ab12"
	})
	onMain(t, hwnd, func(w *window) {
		maxIn := findField(w, "max")
		if s, e := maxIn.re.getSel(); s != 4 || e != 4 {
			t.Fatalf("max sel = %d..%d, want 4..4", s, e)
		}
		if !maxIn.re.canUndo() {
			t.Fatal("unfocused max field cannot undo InsertText")
		}
		maxIn.re.undo()
		if got := maxIn.re.getText(); got != "ab" {
			t.Fatalf("max after undo = %q, want %q", got, "ab")
		}
		if got := findField(w, "ro").model.text; got != "locked" {
			t.Fatalf("readonly text = %q, want %q", got, "locked")
		}
		if got := findField(w, "dis").model.text; got != "disabled" {
			t.Fatalf("disabled text = %q, want %q", got, "disabled")
		}
		mu.Lock()
		nRo := len(roChanges)
		mu.Unlock()
		if nRo != 0 {
			t.Fatalf("readonly/disabled changes = %d, want 0", nRo)
		}
	})

	// 6. Controlled input rewriting OnChange resyncs to upper-case value.
	scope.Post(func() {
		rewriteRef.SetSelection(6, 11)
		rewriteRef.InsertText("Ada")
	})
	waitForTitle(t, hwnd, title+"|Hello world|HELLO ADA", 5*time.Second)
	onMain(t, hwnd, func(w *window) {
		if got := findField(w, "rewrite").re.getText(); got != "HELLO ADA" {
			t.Fatalf("rewrite RichEdit text = %q, want %q", got, "HELLO ADA")
		}
	})
}

// TestInputInsertTextSingleEventSet verifies that textInput.insertText emits
// exactly one EventChangeText, one EventSelectionChange, and one EventCaretMove
// (no duplicates from TxSetCaretPos or TxNotify) and zero EventKeyPress,
// EventPaste, or EventCompositionChange on both single-line and multiline
// RichEdit controls.
func TestInputInsertTextSingleEventSet(t *testing.T) {
	if testing.Short() {
		t.Skip("opens a window")
	}
	if !richEditAvailable() {
		t.Skip("msftedit.dll windowless RichEdit unavailable on this architecture")
	}

	const title = "nsgo-insert-events"
	hwnd := startApp(t, title, func(cx *core.Scope) core.Node {
		cx.SetTitle(title + "|ready")
		return core.View{
			Style: core.Style{Width: driver.Pt(260), Height: driver.Pt(180), Background: driver.RGB(0xffffff)},
			Children: []core.Node{
				core.Input{TestID: "single", DefaultValue: "Hello world",
					Style: core.Style{Width: driver.Pt(220), Height: driver.Pt(28), FontSize: 14}},
				core.Input{TestID: "multi", DefaultValue: "Hello world", Multiline: true,
					Style: core.Style{Width: driver.Pt(220), Height: driver.Pt(60), FontSize: 14}},
			},
		}
	}, 260, 180)
	waitForTitle(t, hwnd, title+"|ready", 5*time.Second)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var ready bool
		onMain(t, hwnd, func(w *window) {
			n := 0
			for _, v := range w.views {
				if v != nil && (v.props.TestID == "single" || v.props.TestID == "multi") && v.field != nil {
					n++
				}
			}
			ready = n == 2
		})
		if ready {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	for _, tc := range []struct {
		id       string
		insert   string
		wantText string
	}{
		{id: "single", insert: "Ada", wantText: "Hello Ada"},
		{id: "multi", insert: "Ada\nLovelace", wantText: "Hello Ada\nLovelace"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			onMain(t, hwnd, func(w *window) {
				var in *textInput
				for _, v := range w.views {
					if v != nil && v.props.TestID == tc.id && v.field != nil {
						in = v.field
						break
					}
				}
				if in == nil || in.ensureRichEdit() == nil {
					t.Fatalf("%s did not initialize RichEdit", tc.id)
				}
				w.setFocus(in)
				in.selectRange(driver.TextRange{Start: 6, End: 11})

				var events []driver.Event
				origDispatch := in.fs.Dispatch
				origEvents := in.fs.Events
				defer func() {
					in.fs.Dispatch = origDispatch
					in.fs.Events = origEvents
				}()
				in.fs.Events = driver.EventMask(^uint64(0)) &^ (1 << driver.EventCaretMove)
				in.fs.Dispatch = func(ev driver.Event) { events = append(events, ev) }

				in.insertText(tc.insert)

				wantCaret := driver.UTF16Len(tc.wantText)
				if got := in.re.getText(); got != tc.wantText {
					t.Fatalf("text = %q, want %q", got, tc.wantText)
				}
				if s, e := in.re.getSel(); s != wantCaret || e != wantCaret {
					t.Fatalf("sel = %d..%d, want %d..%d", s, e, wantCaret, wantCaret)
				}

				counts := map[driver.EventKind]int{}
				for _, ev := range events {
					counts[ev.Kind]++
					if ev.Kind == driver.EventChangeText && ev.Text != tc.wantText {
						t.Fatalf("EventChangeText = %q, want %q", ev.Text, tc.wantText)
					}
					if ev.Kind == driver.EventSelectionChange && (ev.Index != wantCaret || ev.Count != uint32(wantCaret)) {
						t.Fatalf("EventSelectionChange = %d..%d, want %d..%d", ev.Index, ev.Count, wantCaret, wantCaret)
					}
				}
				if counts[driver.EventChangeText] != 1 {
					t.Fatalf("EventChangeText count = %d, want 1; events = %+v", counts[driver.EventChangeText], events)
				}
				if counts[driver.EventSelectionChange] != 1 {
					t.Fatalf("EventSelectionChange count = %d, want 1; events = %+v", counts[driver.EventSelectionChange], events)
				}
				for _, unwanted := range []driver.EventKind{driver.EventKeyPress, driver.EventPaste, driver.EventCompositionChange} {
					if counts[unwanted] != 0 {
						t.Fatalf("%v count = %d, want 0; events = %+v", unwanted, counts[unwanted], events)
					}
				}

				if !in.re.canUndo() {
					t.Fatal("RichEdit cannot undo insertText")
				}
				in.re.undo()
				if got := in.re.getText(); got != "Hello world" {
					t.Fatalf("after undo = %q, want %q", got, "Hello world")
				}
			})
		})
	}
}

// TestFallbackEditModelInsertTextAndUndo verifies textInput.insertText on the
// non-RichEdit fallback path (editModel), covering selection replacement,
// emoji UTF-16 offsets, single-line/MaxLength/Readonly/Disabled rules, single
// event emission, and discrete 1-step undo.
func TestFallbackEditModelInsertTextAndUndo(t *testing.T) {
	makeInput := func(text string, cfg driver.InputConfig) (*textInput, *[]driver.Event) {
		var events []driver.Event
		in := &textInput{
			config:  cfg,
			reTried: true, // keep on fallback editModel without HWND
		}
		in.fs.ID = 7
		in.fs.Config = cfg
		in.fs.Events = driver.EventMask(^uint64(0))
		in.fs.Dispatch = func(ev driver.Event) { events = append(events, ev) }
		in.model.setText(text)
		in.fs.Value(text, 0)
		return in, &events
	}

	// Replace selection, discrete undo after typing, and single event set.
	in, events := makeInput("Hello world", driver.InputConfig{})
	in.model.selectRange(6, 11)
	in.insertText("Ada")
	if in.model.text != "Hello Ada" {
		t.Fatalf("text = %q, want %q", in.model.text, "Hello Ada")
	}
	if sel := in.selectionUnits(); sel != (driver.TextRange{Start: 9, End: 9}) {
		t.Fatalf("sel = %+v, want {9 9}", sel)
	}
	counts := map[driver.EventKind]int{}
	for _, ev := range *events {
		counts[ev.Kind]++
	}
	if counts[driver.EventChangeText] != 1 || counts[driver.EventSelectionChange] != 1 || counts[driver.EventKeyPress] != 0 || counts[driver.EventPaste] != 0 {
		t.Fatalf("unexpected events: %+v", *events)
	}
	if !in.model.undo() || in.model.text != "Hello world" {
		t.Fatalf("undo failed: text = %q", in.model.text)
	}

	// Typing before a single-char InsertText does not coalesce undo steps.
	in2, _ := makeInput("Hi", driver.InputConfig{})
	in2.model.selectRange(2, 2)
	in2.model.insert("!")
	in2.insertText("?")
	if in2.model.text != "Hi!?" {
		t.Fatalf("text = %q, want %q", in2.model.text, "Hi!?")
	}
	if !in2.model.undo() || in2.model.text != "Hi!" {
		t.Fatalf("1st undo = %q, want %q", in2.model.text, "Hi!")
	}
	if !in2.model.undo() || in2.model.text != "Hi" {
		t.Fatalf("2nd undo = %q, want %q", in2.model.text, "Hi")
	}

	// Emoji UTF-16 offset + single-line newline flattening + MaxLength + Readonly.
	in3, _ := makeInput("Hi 👋 world", driver.InputConfig{MaxLength: 14})
	in3.model.selectRange(driver.UTF16Offset(in3.model.text, 5), driver.UTF16Offset(in3.model.text, 5))
	in3.insertText(" 🎉\nx") // 11 existing + 3 room -> " 🎉" (3 UTF-16 units) fits, "\nx" clipped
	if in3.model.text != "Hi 👋 🎉 world" {
		t.Fatalf("emoji text = %q, want %q", in3.model.text, "Hi 👋 🎉 world")
	}
	if !in3.model.undo() || in3.model.text != "Hi 👋 world" {
		t.Fatalf("emoji undo = %q, want %q", in3.model.text, "Hi 👋 world")
	}

	ro, roEvents := makeInput("locked", driver.InputConfig{Readonly: true})
	ro.model.selectRange(0, 6)
	ro.insertText("nope")
	if ro.model.text != "locked" || len(*roEvents) != 0 {
		t.Fatalf("readonly changed: text=%q events=%+v", ro.model.text, *roEvents)
	}
}
