package core

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestDynamicRunAgainKeepsItsViews(t *testing.T) {
	var a, b *Signal[int]
	runs := 0
	h := newHost(t, Size{Width: 200, Height: 200}, func(cx *Scope) Node {
		a, b = NewSignal(cx, 0), NewSignal(cx, 0)
		return View{Children: []Node{
			View{TestID: "press", Style: Style{Width: Pt(10), Height: Pt(10)}, OnPress: func(PressEvent) { a.Set(a.GetUntracked() + 1); b.Set(1) }},
			Dynamic(func(cx *Scope) Node {
				runs++
				n, _ := a.Get(), b.Get()
				label := Text{TestID: "label", Content: "run"}
				if n%2 == 1 {
					label.Content = "odd"
				}
				return View{Children: []Node{
					label,
					Scroll{TestID: "scroll", ContentOffset: Point{Y: 10}, Style: Style{Height: Pt(50)}, Children: []Node{
						View{Style: Style{Height: Pt(500)}},
					}},
				}}
			}),
		}}
	})
	defer h.root.Dispose()
	h.commit()
	scroll, label := h.find("scroll"), h.find("label")
	scrollID, labelID := scroll.id, label.id
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: scrollID, Point: Point{Y: 120}, Count: 1}) // after the ContentOffset sent
	h.commit()

	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: h.find("press").id})
	batch := h.commit()
	if runs != 2 {
		t.Fatalf("the press ran the region %d times, want once more", runs-1)
	}
	now := h.find("scroll")
	if now == scroll || now.id != scrollID || h.find("label").id != labelID {
		t.Fatalf("ids: scroll %d -> %d, label %d -> %d", scrollID, now.id, labelID, h.find("label").id)
	}
	if now.scroll.Offset.Y != 120 {
		t.Fatalf("scroll offset %v, want 120", now.scroll.Offset)
	}
	k := kinds(batch)
	if k[driver.ItemCreate] != 0 || k[driver.ItemDelete] != 0 || k[driver.ItemRemove] != 0 || k[driver.ItemInsert] != 0 || k[driver.ItemScrollTo] != 0 {
		t.Fatalf("a run that changed a text made or moved views: %v", k)
	}
	if k[driver.ItemText] == 0 {
		t.Fatalf("the changed text was not sent: %v", k)
	}
	// The old nodes went: their bindings no longer run.
	if len(h.errs) != 0 {
		t.Fatalf("errors %v", h.errs)
	}
}

func TestDynamicHandsViewsOnByKindAndTestID(t *testing.T) {
	var step *Signal[int]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		step = NewSignal(cx, 0)
		return View{Children: []Node{Dynamic(func(cx *Scope) Node {
			switch step.Get() {
			case 0:
				return Group{Text{TestID: "a", Content: "a"}, Scroll{TestID: "s"}, View{TestID: "v"}}
			case 1:
				// Reordered: each keeps its view by TestID.
				return Group{View{TestID: "v"}, Scroll{TestID: "s"}, Text{TestID: "a", Content: "a"}}
			default:
				// A new kind in a TestID's place gets a view of its own.
				return Group{Text{TestID: "v", Content: "v"}, Input{TestID: "s"}}
			}
		})}}
	})
	defer h.root.Dispose()
	h.commit()
	ids := map[string]NodeID{"a": h.find("a").id, "s": h.find("s").id, "v": h.find("v").id}
	step.Set(1)
	b := h.commit()
	for id, was := range ids {
		if got := h.find(id).id; got != was {
			t.Fatalf("%s: id %d -> %d", id, was, got)
		}
	}
	if k := kinds(b); k[driver.ItemCreate] != 0 || k[driver.ItemDelete] != 0 {
		t.Fatalf("reordering made views: %v", k)
	}
	step.Set(2)
	b = h.commit()
	if h.find("v").id == ids["v"] || h.find("s").id == ids["s"] {
		t.Fatal("a view of another kind took a view")
	}
	if k := kinds(b); k[driver.ItemDelete] != 3 || k[driver.ItemCreate] != 2 {
		t.Fatalf("batch %v", k)
	}
}

func TestDynamicKeptViewReportsItsLayout(t *testing.T) {
	var run *Signal[int]
	var heard []Bounds
	h := newHost(t, Size{Width: 200, Height: 200}, func(cx *Scope) Node {
		run = NewSignal(cx, 0)
		return View{Children: []Node{Dynamic(func(cx *Scope) Node {
			run.Get()
			return View{TestID: "v", Style: Style{Width: Pt(40), Height: Pt(20)}, OnLayout: func(b Bounds) { heard = append(heard, b) }}
		})}}
	})
	defer h.root.Dispose()
	h.commit()
	id := h.find("v").id
	run.Set(1)
	h.commit()
	if h.find("v").id != id || len(heard) != 2 || heard[1].Size != (Size{Width: 40, Height: 20}) {
		t.Fatalf("the kept view's OnLayout heard %v", heard)
	}
}

func TestDynamicHandsAnInputOn(t *testing.T) {
	var run *Signal[int]
	var heard []string
	h := newHost(t, Size{Width: 200, Height: 200}, func(cx *Scope) Node {
		run = NewSignal(cx, 0)
		return View{OnFocusIn: func() { heard = append(heard, "in") }, OnFocusOut: func() { heard = append(heard, "out") },
			Children: []Node{Dynamic(func(cx *Scope) Node {
				label := "run " + string(rune('0'+run.Get()))
				return View{TestID: "box", Style: Style{FocusWithin: &Style{Opacity: Alpha(0.5)}},
					OnFocusIn: func() { heard = append(heard, "box in") }, OnFocusOut: func() { heard = append(heard, "box out") },
					Children: []Node{
						Text{Content: label},
						Input{TestID: "field", DefaultValue: "start", Placeholder: label,
							OnFocus: func() { heard = append(heard, "focus") }, OnBlur: func() { heard = append(heard, "blur") }},
					}}
			})}}
	})
	defer h.root.Dispose()
	h.commit()
	field := h.find("field")
	id := field.id
	h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: id})
	h.tree.Dispatch(driver.Event{Kind: driver.EventChangeText, ID: id, Text: "typed", Count: 1})
	h.tree.Dispatch(driver.Event{Kind: driver.EventSelectionChange, ID: id, Index: 1, Count: 3})
	h.commit()
	h.drain()
	heard = heard[:0]

	run.Set(1)
	b := h.commit()
	h.drain()
	now := h.find("field")
	if now == field || now.id != id {
		t.Fatalf("the field's view went: id %d -> %d", id, now.id)
	}
	if now.input.value != "typed" {
		t.Fatalf("the field shows %q, want what was typed", now.input.value)
	}
	if h.tree.focus != now || now.states&stateFocused == 0 || h.find("box").states&stateFocusWithin == 0 {
		t.Fatal("the focus did not stay on the field")
	}
	if len(heard) != 0 {
		t.Fatalf("a run that kept the focused field ran %v", heard)
	}
	k := kinds(b)
	// A value, a selection or a focus sent would reset what the user selected.
	if k[driver.ItemCreate] != 0 || k[driver.ItemDelete] != 0 || k[driver.ItemInputValue] != 0 || k[driver.ItemSelection] != 0 || k[driver.ItemFocus] != 0 {
		t.Fatalf("batch %v", k)
	}
	if k[driver.ItemInput] != 1 {
		t.Fatalf("the changed placeholder was not sent: %v", k)
	}
	// The platform's blur reaches the field that took the view.
	h.tree.Dispatch(driver.Event{Kind: driver.EventBlur, ID: id})
	h.commit()
	h.drain()
	if h.tree.focus != nil || len(heard) != 3 || heard[0] != "blur" {
		t.Fatalf("after the blur: focus %v, heard %v", h.tree.focus, heard)
	}
	if len(h.errs) != 0 {
		t.Fatalf("errors %v", h.errs)
	}
}

func TestDynamicInputHandOnKeepsControlledValuesAndForms(t *testing.T) {
	var step *Signal[int]
	h := newHost(t, Size{Width: 200, Height: 200}, func(cx *Scope) Node {
		step = NewSignal(cx, 0)
		return View{Children: []Node{Dynamic(func(cx *Scope) Node {
			switch s := step.Get(); s {
			case 0, 1:
				v := []string{"one", "two"}[s]
				return Input{TestID: "field", Value: func() string { return v }}
			default:
				// A multiline field is another view.
				return Input{TestID: "field", Multiline: true}
			}
		})}}
	})
	defer h.root.Dispose()
	h.commit()
	id := h.find("field").id
	h.tree.Dispatch(driver.Event{Kind: driver.EventChangeText, ID: id, Text: "typed", Count: 1})
	h.commit()
	step.Set(1)
	b := h.commit()
	if f := h.find("field"); f.id != id || f.input.value != "two" {
		t.Fatalf("controlled field: id %d -> %d, value %q", id, f.id, f.input.value)
	}
	if k := kinds(b); k[driver.ItemInputValue] != 1 || k[driver.ItemCreate] != 0 {
		t.Fatalf("batch %v", k)
	}
	step.Set(2)
	b = h.commit()
	if h.find("field").id == id {
		t.Fatal("a multiline field took a single-line field's view")
	}
	if k := kinds(b); k[driver.ItemCreate] != 1 || k[driver.ItemDelete] != 1 {
		t.Fatalf("batch %v", k)
	}
}

func TestDynamicKeepsTheHover(t *testing.T) {
	var run *Signal[int]
	var heard []string
	h := newHost(t, Size{Width: 200, Height: 200}, func(cx *Scope) Node {
		run = NewSignal(cx, 0)
		return View{Children: []Node{Dynamic(func(cx *Scope) Node {
			run.Get()
			return View{TestID: "button", Style: Style{Group: "button", Opacity: Alpha(0.5), Hover: &Style{Opacity: Alpha(1)}},
				OnMouseEnter: func(MouseEvent) { heard = append(heard, "enter") },
				OnMouseLeave: func(MouseEvent) { heard = append(heard, "leave") },
				Children: []Node{
					View{TestID: "layer", Style: Style{Opacity: Alpha(0.5), GroupStyle: &GroupStyle{Name: "button", Hover: &Style{Opacity: Alpha(1)}}}},
				}}
		})}}
	})
	defer h.root.Dispose()
	h.commit()
	check := func(when string, want float32) {
		t.Helper()
		for _, id := range []string{"button", "layer"} {
			if got := h.find(id).sent.viewStyle.Opacity; got != want {
				t.Fatalf("%s: %s has opacity %v, want %v", when, id, got, want)
			}
		}
	}
	button := h.find("button")
	id := button.id
	h.tree.Dispatch(driver.Event{Kind: driver.EventMouseEnter, ID: id})
	h.commit()
	check("hovered", 1)

	run.Set(1)
	h.commit()
	if now := h.find("button"); now == button || now.id != id {
		t.Fatalf("the button's view went: id %d -> %d", id, now.id)
	}
	check("after the run", 1)

	h.tree.Dispatch(driver.Event{Kind: driver.EventMouseLeave, ID: id})
	h.commit()
	check("after the leave", 0.5)
	if !slices.Equal(heard, []string{"enter", "leave"}) {
		t.Fatalf("heard %v, want one enter and one leave", heard)
	}

	run.Set(2)
	h.commit()
	check("a run away from the pointer", 0.5)
}
