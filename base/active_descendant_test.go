package base_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestComboboxActiveDescendantAndControls(t *testing.T) {
	items := make([]base.SelectItem, 30)
	for i := range items {
		items[i] = base.SelectItem{
			Value: fmt.Sprintf("item-%02d", i),
			Title: fmt.Sprintf("Option %02d", i),
		}
	}
	var committed []string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(320), Height: core.Pt(400)}, Children: []core.Node{
			base.Combobox{
				TestID:     "combo",
				Label:      "Fruit",
				Items:      func() []base.SelectItem { return items },
				PopupStyle: core.Style{MaxHeight: core.Pt(120)},
				ItemStyle:  core.Style{Height: core.Pt(32)},
				OnChange:   func(v []string) { committed = v },
			},
		}}
	}, nsgotest.Size(320, 400))

	// Closed: no active descendant or controlled listbox.
	if got := app.ActiveDescendant("role:combobox"); got != nil {
		t.Fatalf("closed ActiveDescendant = %+v, want nil", got)
	}
	if got := app.Controls("role:combobox"); len(got) != 0 {
		t.Fatalf("closed Controls = %d, want 0", len(got))
	}

	// Focus input and open with ArrowDown: controls points to listbox, active points to Option 00.
	app.Focus("role:combobox")
	app.Key("down")
	if !app.Find("role:combobox").Focused {
		t.Fatal("combobox input lost keyboard focus on open")
	}
	controls := app.Controls("role:combobox")
	if len(controls) != 1 || controls[0].Props.Role != core.RoleListbox {
		t.Fatalf("open Controls = %+v, want [RoleListbox]", controls)
	}
	active := app.ActiveDescendant("role:combobox")
	if active == nil || active.Props.Role != core.RoleOption || active.Props.Label != "Option 00" {
		t.Fatalf("open ActiveDescendant = %+v, want Option 00", active)
	}

	// Arrow navigation moves active descendant without changing focus or committed selection.
	app.Key("down")
	if active := app.ActiveDescendant("role:combobox"); active == nil || active.Props.Label != "Option 01" {
		t.Fatalf("after down ActiveDescendant = %+v, want Option 01", active)
	}
	if !app.Find("role:combobox").Focused || len(committed) != 0 {
		t.Fatalf("arrowing changed focus=%v or committed=%v", app.Find("role:combobox").Focused, committed)
	}

	// Filter to a later offscreen item so list cells recycle cleanly and active descendant updates.
	app.Type("role:combobox", "25")
	if got := app.Find("role:combobox").Text; got != "25" {
		t.Fatalf("typed value = %q, want 25", got)
	}
	if active := app.ActiveDescendant("role:combobox"); active == nil || active.Props.Label != "Option 25" {
		t.Fatalf("filtered ActiveDescendant = %+v, want Option 25", active)
	}
	if !app.Find("role:combobox").Focused || len(committed) != 0 {
		t.Fatalf("filtering disturbed focus=%v or committed=%v", app.Find("role:combobox").Focused, committed)
	}

	// Filter to a query with several matches and arrow through them while keeping input text/caret intact.
	app.Select("role:combobox", 0, 2)
	app.Type("role:combobox", "Option 1")
	if active := app.ActiveDescendant("role:combobox"); active == nil || active.Props.Label != "Option 10" {
		t.Fatalf("filtered 'Option 1' ActiveDescendant = %+v, want Option 10", active)
	}
	app.Key("down")
	if active := app.ActiveDescendant("role:combobox"); active == nil || active.Props.Label != "Option 11" {
		t.Fatalf("after down in filtered list ActiveDescendant = %+v, want Option 11", active)
	}
	if got := app.Find("role:combobox").Text; got != "Option 1" {
		t.Fatalf("arrowing changed input text to %q, want %q", got, "Option 1")
	}

	// Closing with Escape clears both ActiveDescendant and Controls.
	app.Key("escape")
	if got := app.ActiveDescendant("role:combobox"); got != nil {
		t.Fatalf("closed ActiveDescendant = %+v, want nil", got)
	}
	if got := app.Controls("role:combobox"); len(got) != 0 {
		t.Fatalf("closed Controls = %d, want 0", len(got))
	}
}

func TestSelectActiveDescendantAndControls(t *testing.T) {
	items := []base.SelectItem{
		{Value: "apple", Title: "Apple"},
		{Value: "banana", Title: "Banana"},
		{Value: "cherry", Title: "Cherry"},
	}

	t.Run("searchable", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Width: core.Pt(300), Height: core.Pt(320)}, Children: []core.Node{
				base.Select{
					TestID:      "sel",
					Label:       "Fruit",
					Searchable:  func() bool { return true },
					SearchLabel: "Search fruit",
					Items:       func() []base.SelectItem { return items },
					Trigger:     core.Text{Content: "Pick"},
					ItemStyle:   core.Style{Height: core.Pt(30)},
				},
			}}
		}, nsgotest.Size(300, 320))

		if got := app.Controls("id:sel"); len(got) != 0 {
			t.Fatalf("closed trigger Controls = %d, want 0", len(got))
		}
		app.Press("id:sel")
		searchSel := "label:Search fruit"
		if controls := app.Controls(searchSel); len(controls) != 1 || controls[0].Props.Role != core.RoleListbox {
			t.Fatalf("search Controls = %+v, want [RoleListbox]", controls)
		}
		if controls := app.Controls("id:sel"); len(controls) != 1 || controls[0].Props.Role != core.RoleListbox {
			t.Fatalf("trigger Controls = %+v, want [RoleListbox]", controls)
		}
		app.Key("down")
		if active := app.ActiveDescendant(searchSel); active == nil || active.Props.Label != "Apple" {
			t.Fatalf("first arrow ActiveDescendant = %+v, want Apple", active)
		}
		app.Key("down")
		if active := app.ActiveDescendant(searchSel); active == nil || active.Props.Label != "Banana" {
			t.Fatalf("second arrow ActiveDescendant = %+v, want Banana", active)
		}
		app.Type(searchSel, "ch")
		if active := app.ActiveDescendant(searchSel); active == nil || active.Props.Label != "Cherry" {
			t.Fatalf("filtered ActiveDescendant = %+v, want Cherry", active)
		}
		app.Key("escape")
		if got := app.Controls("id:sel"); len(got) != 0 {
			t.Fatalf("closed trigger Controls = %d, want 0", len(got))
		}
	})

	t.Run("non-searchable", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Width: core.Pt(300), Height: core.Pt(320)}, Children: []core.Node{
				base.Select{
					TestID:    "sel",
					Label:     "Fruit",
					Items:     func() []base.SelectItem { return items },
					Trigger:   core.Text{Content: "Pick"},
					ItemStyle: core.Style{Height: core.Pt(30)},
				},
			}}
		}, nsgotest.Size(300, 320), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

		app.Focus("id:sel")
		app.Key("down")
		if controls := app.Controls("id:sel"); len(controls) != 1 || controls[0].Props.Role != core.RoleListbox {
			t.Fatalf("open trigger Controls = %+v, want [RoleListbox]", controls)
		}
		if active := app.ActiveDescendant("id:sel"); active == nil || active.Props.Label != "Apple" {
			t.Fatalf("open trigger ActiveDescendant = %+v, want Apple", active)
		}
		app.Key("down")
		if active := app.ActiveDescendant("id:sel"); active == nil || active.Props.Label != "Banana" {
			t.Fatalf("after down ActiveDescendant = %+v, want Banana", active)
		}
		app.Key("escape")
		if got := app.ActiveDescendant("id:sel"); got != nil {
			t.Fatalf("closed trigger ActiveDescendant = %+v, want nil", got)
		}
		if got := app.Controls("id:sel"); len(got) != 0 {
			t.Fatalf("closed trigger Controls = %d, want 0", len(got))
		}
	})
}

func TestCommandActiveDescendantAndControls(t *testing.T) {
	items := make([]base.CommandItem, 25)
	for i := range items {
		items[i] = base.CommandItem{
			ID:    fmt.Sprintf("cmd-%02d", i),
			Label: fmt.Sprintf("Command %02d", i),
		}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(320), Height: core.Pt(240)}, Children: []core.Node{
			base.Command{
				TestID:      "palette",
				Label:       "Commands",
				SearchLabel: "Search commands",
				AutoFocus:   true,
				Items:       func() []base.CommandItem { return items },
				ListStyle:   core.Style{Height: core.Pt(120)},
				ItemStyle:   core.Style{Height: core.Pt(32)},
			},
		}}
	}, nsgotest.Size(320, 240))

	searchSel := "label:Search commands"
	if controls := app.Controls(searchSel); len(controls) != 1 || controls[0].Props.Role != core.RoleListbox {
		t.Fatalf("command Controls = %+v, want [RoleListbox]", controls)
	}
	if active := app.ActiveDescendant(searchSel); active == nil || active.Props.Label != "Command 00" {
		t.Fatalf("initial Command ActiveDescendant = %+v, want Command 00", active)
	}
	app.Key("down")
	if active := app.ActiveDescendant(searchSel); active == nil || active.Props.Label != "Command 01" {
		t.Fatalf("after down ActiveDescendant = %+v, want Command 01", active)
	}
	if !app.Find(searchSel).Focused {
		t.Fatal("command search input lost focus")
	}

	// Filter to an offscreen item and verify recycled row binds cleanly.
	app.Type(searchSel, "22")
	if active := app.ActiveDescendant(searchSel); active == nil || active.Props.Label != "Command 22" {
		t.Fatalf("filtered Command ActiveDescendant = %+v, want Command 22", active)
	}

	// Filter to no matches: listbox hides (DisplayNone), clearing both Controls and ActiveDescendant.
	app.Type(searchSel, "zzz")
	if active := app.ActiveDescendant(searchSel); active != nil {
		t.Fatalf("empty match ActiveDescendant = %+v, want nil", active)
	}
	if controls := app.Controls(searchSel); len(controls) != 0 {
		t.Fatalf("empty match Controls = %d, want 0", len(controls))
	}
}

func TestSuggestListActiveDescendantAndControls(t *testing.T) {
	people := []base.SuggestItem{
		{ID: "a", Label: "alice", Insert: "@alice "},
		{ID: "b", Label: "albert", Insert: "@albert "},
		{ID: "c", Label: "bob", Insert: "@bob "},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := core.NewSuggest(cx, core.SuggestOptions{})
		return core.View{Style: core.Style{Width: core.Pt(320), Height: core.Pt(260)}, Children: []core.Node{
			core.Input{TestID: "field", Label: "Message", Role: core.RoleCombobox, Suggest: s, Style: core.Style{Height: core.Pt(36)}},
			base.SuggestList{
				TestID:  "people",
				Label:   "People",
				Suggest: s,
				Items: func(q string) []base.SuggestItem {
					var out []base.SuggestItem
					for _, p := range people {
						if q == "" || len(p.Label) >= len(q) && p.Label[:len(q)] == q {
							out = append(out, p)
						}
					}
					return out
				},
			},
		}}
	}, nsgotest.Size(320, 260))

	if got := app.ActiveDescendant("id:field"); got != nil {
		t.Fatalf("closed suggest ActiveDescendant = %+v, want nil", got)
	}
	if got := app.Controls("id:field"); len(got) != 0 {
		t.Fatalf("closed suggest Controls = %d, want 0", len(got))
	}

	app.Type("id:field", "hi @")
	if controls := app.Controls("id:field"); len(controls) != 1 || controls[0].Props.Role != core.RoleListbox {
		t.Fatalf("open suggest Controls = %+v, want [RoleListbox]", controls)
	}
	if active := app.ActiveDescendant("id:field"); active == nil || active.Props.Label != "alice" {
		t.Fatalf("open suggest ActiveDescendant = %+v, want alice", active)
	}
	app.Key("down")
	if active := app.ActiveDescendant("id:field"); active == nil || active.Props.Label != "albert" {
		t.Fatalf("after down ActiveDescendant = %+v, want albert", active)
	}
	if v := app.Find("id:field"); !v.Focused || v.Text != "hi @" {
		t.Fatalf("arrowing disturbed input: focused=%v text=%q", v.Focused, v.Text)
	}

	app.Key("escape")
	if got := app.ActiveDescendant("id:field"); got != nil {
		t.Fatalf("closed suggest ActiveDescendant = %+v, want nil", got)
	}
	if got := app.Controls("id:field"); len(got) != 0 {
		t.Fatalf("closed suggest Controls = %d, want 0", len(got))
	}
}

func TestTokenInputSuggestActiveDescendantAndControls(t *testing.T) {
	people := []base.SuggestItem{
		{ID: "a", Label: "alice", Insert: "@alice "},
		{ID: "b", Label: "bob", Insert: "@bob "},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := core.NewSuggest(cx, core.SuggestOptions{})
		return core.View{Style: core.Style{Width: core.Pt(320), Height: core.Pt(260)}, Children: []core.Node{
			base.TokenInput{TestID: "composer", Label: "Composer", Suggest: s, Style: core.Style{Height: core.Pt(40)}},
			base.SuggestList{
				TestID:  "people",
				Label:   "People",
				Suggest: s,
				Items: func(q string) []base.SuggestItem {
					return people
				},
			},
		}}
	}, nsgotest.Size(320, 260), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	app.Type("id:composer", "@")
	if controls := app.Controls("id:composer"); len(controls) != 1 || controls[0].Props.Role != core.RoleListbox {
		t.Fatalf("token input Controls = %+v, want [RoleListbox]", controls)
	}
	if active := app.ActiveDescendant("id:composer"); active == nil || active.Props.Label != "alice" {
		t.Fatalf("token input ActiveDescendant = %+v, want alice", active)
	}
	app.Key("down")
	if active := app.ActiveDescendant("id:composer"); active == nil || active.Props.Label != "bob" {
		t.Fatalf("after down ActiveDescendant = %+v, want bob", active)
	}
	app.Key("escape")
	if got := app.ActiveDescendant("id:composer"); got != nil {
		t.Fatalf("closed token input ActiveDescendant = %+v, want nil", got)
	}
	if got := app.Controls("id:composer"); len(got) != 0 {
		t.Fatalf("closed token input Controls = %d, want 0", len(got))
	}
}
