package core

import (
	goruntime "runtime"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestElementPerPropView(t *testing.T) {
	var el *Element
	pressed := 0
	var gotLayout Bounds
	h := newHost(t, Size{Width: 400, Height: 300}, func(cx *Scope) Node {
		root := NewElementOf(cx, ElementView)
		root.SetSharedStyle(ShareStyle(Style{Width: Pct(100), Height: Pct(100), AlignItems: AlignStart}))

		el = NewElementOf(cx, ElementView)
		if el.Kind() != ElementView {
			t.Fatalf("Kind() = %v, want ElementView", el.Kind())
		}
		if el.n.nodeExtra != &zeroExtra {
			t.Fatalf("plain ElementView allocated nodeExtra")
		}
		el.SetProps(
			PropTestID("btn"),
			PropRole(RoleButton),
			PropLabel("Save"),
			PropHint("Saves changes"),
			PropAccessibilityDescription("Saves the current document"),
			PropAccessibilityLevel(2),
			PropAccessible(true),
			PropHitSlop(All(6)),
			PropDelayLongPress(350*time.Millisecond),
			PropPointerEvents(PointerEventsBoxOnly),
			PropDesktopWindowDrag(WindowDragOff),
			PropOnPress(func(PressEvent) { pressed++ }),
			PropOnLayout(func(b Bounds) { gotLayout = b }),
			PropSharedStyle(ShareStyle(Style{Width: Pt(120), Height: Pt(40), Background: RGB(0x2244ff)})),
		)
		root.Insert(el, nil)
		return root
	})
	h.commit()

	n := h.find("btn")
	if n == nil {
		t.Fatal("element with TestID btn not found")
	}
	if n.props.Role != RoleButton || n.props.Label != "Save" || n.props.Hint != "Saves changes" ||
		n.props.Description != "Saves the current document" || n.props.Level != 2 ||
		n.props.Accessible != AccessibleYes || n.props.HitSlop != All(6) ||
		n.props.DelayLongPress != 350*time.Millisecond || n.props.PointerEvents != PointerEventsBoxOnly ||
		n.props.WindowDrag != WindowDragOff {
		t.Fatalf("unexpected props after SetProps: %+v", *n.props)
	}
	if gotLayout.Size.Width != 120 || gotLayout.Size.Height != 40 {
		t.Fatalf("OnLayout = %+v, want 120x40", gotLayout)
	}
	if ref := el.Ref(); ref == nil {
		t.Fatal("el.Ref() returned nil")
	} else if b, ok := ref.Frame(); !ok || b.Size.Width != 120 || b.Size.Height != 40 {
		t.Fatalf("el.Ref().Frame() = (%+v, %v), want 120x40", b, ok)
	}

	// Updating one prop keeps all other props, styles and handlers intact.
	el.SetProp(PropLabel("Commit"))
	el.SetProp(PropDisabled(true))
	el.SetProp(PropSelected(true))
	el.SetProp(PropChecked(true))
	el.SetProp(PropExpanded(true))
	el.SetProp(PropPressed(true))
	el.SetProp(PropBusy(true))
	el.SetProp(PropInvalid(true))
	h.commit()
	if n.props.Label != "Commit" || n.props.Hint != "Saves changes" || n.props.Role != RoleButton ||
		!n.props.Disabled || !n.props.Selected || !n.props.Checked || !n.props.Expandable ||
		!n.props.Expanded || !n.props.Pressed || !n.props.Busy || !n.props.Invalid {
		t.Fatalf("single-prop update clobbered siblings: %+v", *n.props)
	}
	if n.style.Background != RGB(0x2244ff) {
		t.Fatalf("style lost after prop updates: %#x", n.style.Background)
	}

	// Unsetting Expanded via PropExpandable(false) and enabling press again.
	el.SetProps(PropDisabled(false), PropExpandable(false), PropFocusable(true))
	h.commit()
	if n.props.Disabled || n.props.Expandable || n.props.Expanded || !n.props.Focusable || n.props.NoFocus {
		t.Fatalf("unexpected props after clear: %+v", *n.props)
	}
	el.SetProp(PropFocusableAuto())
	h.commit()
	if n.props.Focusable || n.props.NoFocus {
		t.Fatalf("PropFocusableAuto did not restore default focusability: %+v", *n.props)
	}

	// Press handler fires, and clearing all handlers returns to &noHandlers.
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id})
	if pressed != 1 {
		t.Fatalf("pressed = %d, want 1", pressed)
	}
	el.SetProps(PropOnPress(nil), PropOnLayout(nil))
	h.commit()
	if n.h != &noHandlers {
		t.Fatal("clearing last handler did not restore &noHandlers sentinel")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id})
	if pressed != 1 {
		t.Fatalf("cleared OnPress still fired: pressed=%d", pressed)
	}

	// Tooltip mount, replace and clear.
	el.SetProp(PropTooltip(Text{Content: "First tip"}))
	h.commit()
	if n.tip == nil || n.tooltipDescription != "First tip" {
		t.Fatalf("tooltip not mounted: tip=%v desc=%q", n.tip, n.tooltipDescription)
	}
	el.SetProp(PropTooltip(Text{Content: "Second tip"}))
	h.commit()
	if n.tooltipDescription != "Second tip" {
		t.Fatalf("replaced tooltip desc = %q, want Second tip", n.tooltipDescription)
	}
	el.SetProp(PropTooltip(nil))
	h.commit()
	if n.tip != nil || n.tooltipDescription != "" {
		t.Fatalf("cleared tooltip still active: tip=%v desc=%q", n.tip, n.tooltipDescription)
	}

	// Released elements ignore later SetProp calls safely.
	el.Release()
	el.SetProp(PropLabel("ignored"))
	el.SetSharedStyle(ShareStyle(Style{Width: Pt(10)}))
	el.SetClass("p-4")
	h.commit()
}

func TestElementSharedStyleAndStateStyles(t *testing.T) {
	const count = 1000
	shadows := []BoxShadow{{Blur: 6, Color: RGB(0x112233)}}
	hoverOrig := &Style{Background: RGB(0x4488ff)}
	raw := Style{
		Width:        Pt(100),
		Height:       Pt(32),
		Padding:      All(8),
		Background:   RGB(0x222222),
		CornerRadius: 6,
		Shadows:      shadows,
	}
	shared := ShareStyle(raw)
	hoverShared := ShareStyle(*hoverOrig)
	activeShared := ShareStyle(Style{Opacity: Alpha(0.6)})

	// Mutating caller's original slices/structs must not leak into SharedStyle.
	shadows[0].Blur = 99
	hoverOrig.Background = RGB(0xff0000)
	if shared.Style().Shadows[0].Blur != 6 || hoverShared.Style().Background != RGB(0x4488ff) {
		t.Fatal("caller mutation leaked into SharedStyle")
	}
	if !(*SharedStyle)(nil).IsZero() || !ShareStyle(Style{}).IsZero() || shared.IsZero() {
		t.Fatal("SharedStyle.IsZero returned wrong value")
	}

	rows := make([]*Element, count)
	h := newHost(t, Size{Width: 400, Height: 800}, func(cx *Scope) Node {
		root := NewElementOf(cx, ElementView)
		for i := range count {
			r := NewElementOf(cx, ElementView)
			r.SetSharedStyle(shared)
			rows[i] = r
			root.Insert(r, nil)
		}
		return root
	})
	h.commit()

	// Every row shares the exact same *Style, resolved *Style, *layout.Style, and zeroExtra.
	for i := range count {
		if rows[i].n.base != &shared.style {
			t.Fatalf("row %d base=%p, want %p", i, rows[i].n.base, &shared.style)
		}
		if rows[i].n.style != &shared.style {
			t.Fatalf("row %d style=%p, want %p", i, rows[i].n.style, &shared.style)
		}
		if rows[i].n.lstyle != rows[0].n.lstyle {
			t.Fatalf("row %d did not share layout.Style with row 0", i)
		}
		if rows[i].n.nodeExtra != &zeroExtra {
			t.Fatalf("row %d allocated nodeExtra", i)
		}
	}

	// Add per-state style overrides on row 0 only.
	rows[0].SetSharedStateStyle(StyleHover, hoverShared)
	rows[0].SetSharedStateStyle(StyleActive, activeShared)
	rows[0].SetProp(PropOnPress(func(PressEvent) {}))
	h.commit()

	// Hovering row 0 changes only row 0; row 1 still aliases shared.style.
	h.tree.Dispatch(driver.Event{Kind: driver.EventMouseEnter, ID: rows[0].n.id})
	h.commit()
	if rows[0].n.style.Background != RGB(0x4488ff) {
		t.Fatalf("hovered row 0 background = %#x, want 0x4488ff", rows[0].n.style.Background)
	}
	if rows[1].n.style != &shared.style || rows[1].n.style.Background != RGB(0x222222) {
		t.Fatalf("row 0 hover leaked into row 1")
	}

	// Replacing inline style on row 0 keeps its state style overrides intact.
	nextShared := ShareStyle(Style{Width: Pt(140), Height: Pt(32), Background: RGB(0x333333)})
	rows[0].SetSharedStyle(nextShared)
	h.commit()
	if rows[0].n.style.Width != Pt(140) || rows[0].n.style.Background != RGB(0x4488ff) {
		t.Fatalf("hovered row 0 after SetSharedStyle: width=%v bg=%#x", rows[0].n.style.Width, rows[0].n.style.Background)
	}

	// Leaving hover shows the new inline background.
	h.tree.Dispatch(driver.Event{Kind: driver.EventMouseLeave, ID: rows[0].n.id})
	h.commit()
	if rows[0].n.style.Background != RGB(0x333333) {
		t.Fatalf("unhovered row 0 background = %#x, want 0x333333", rows[0].n.style.Background)
	}

	// Clearing all state style overrides restores direct aliasing of nextShared.style.
	rows[0].SetSharedStateStyle(StyleHover, nil)
	rows[0].SetSharedStateStyle(StyleActive, nil)
	h.commit()
	if rows[0].n.base != &nextShared.style || rows[0].n.style != &nextShared.style {
		t.Fatalf("clearing state styles did not restore shared pointer: base=%p style=%p want=%p",
			rows[0].n.base, rows[0].n.style, &nextShared.style)
	}
}

func TestElementClassAndClassListIndependence(t *testing.T) {
	const count = 1000
	rows := make([]*Element, count)
	h := newHost(t, Size{Width: 400, Height: 800}, func(cx *Scope) Node {
		root := NewElementOf(cx, ElementView)
		for i := range count {
			r := NewElementOf(cx, ElementView)
			r.SetClass("flex-row p-2 gap-2 bg-white dark:bg-black rounded")
			rows[i] = r
			root.Insert(r, nil)
		}
		return root
	})
	h.commit()

	// All 1,000 rows share ONE *nodeClasses and ONE resolved *Style.
	for i := range count {
		if rows[i].n.cls != rows[0].n.cls {
			t.Fatalf("row %d did not share nodeClasses with row 0: %p != %p", i, rows[i].n.cls, rows[0].n.cls)
		}
		if rows[i].n.style != rows[0].n.style {
			t.Fatalf("row %d did not share resolved style with row 0", i)
		}
		if rows[i].n.nodeExtra != &zeroExtra {
			t.Fatalf("row %d allocated nodeExtra", i)
		}
	}

	// Toggling dark mode keeps all 1,000 rows sharing the new resolved *nodeClasses.
	h.tree.SetEnvironment(Environment{Dark: true})
	h.commit()
	for i := range count {
		if rows[i].n.style.Background != RGB(0x000000) {
			t.Fatalf("row %d dark background = %#x, want 0x000000", i, rows[i].n.style.Background)
		}
		if rows[i].n.cls != rows[0].n.cls || rows[i].n.style != rows[0].n.style {
			t.Fatalf("row %d stopped sharing resolved classes after dark mode", i)
		}
	}

	// Setting classList on row 0 composes with SetClass without affecting row 1.
	rows[0].SetClassList("opacity-50")
	h.commit()
	if rows[0].n.style.Opacity.Value() != 0.5 || rows[0].n.style.Background != RGB(0x000000) {
		t.Fatalf("row 0 with classList: opacity=%v bg=%#x", rows[0].n.style.Opacity.Value(), rows[0].n.style.Background)
	}
	if rows[1].n.style.Opacity.Value() != 1 {
		t.Fatalf("row 0 classList leaked into row 1: opacity=%v", rows[1].n.style.Opacity.Value())
	}

	// Updating SetClass keeps classList intact, and clearing classList restores base class.
	rows[0].SetClass("p-4 bg-white dark:bg-black")
	h.commit()
	if rows[0].n.style.Padding != All(16) || rows[0].n.style.Opacity.Value() != 0.5 {
		t.Fatalf("row 0 after SetClass update: pad=%+v opacity=%v", rows[0].n.style.Padding, rows[0].n.style.Opacity.Value())
	}
	rows[0].SetClassList("")
	h.commit()
	if rows[0].n.style.Opacity.Value() != 1 || rows[0].n.style.Padding != All(16) {
		t.Fatalf("row 0 after clearing classList: pad=%+v opacity=%v", rows[0].n.style.Padding, rows[0].n.style.Opacity.Value())
	}
}

func TestElementPerPropTextScrollInputImage(t *testing.T) {
	var txt, scr, inp, img *Element
	var changedVal string
	var scrollEvents int
	var textLines []TextLine

	h := newHost(t, Size{Width: 400, Height: 600}, func(cx *Scope) Node {
		root := NewElementOf(cx, ElementView)
		root.SetSharedStyle(ShareStyle(Style{Width: Pct(100), Height: Pct(100), AlignItems: AlignStart}))

		txt = NewElementOf(cx, ElementText)
		txt.SetProps(
			PropTestID("txt"),
			PropText("hello"),
			PropMaxLines(2),
			PropEllipsizeMode(EllipsizeTail),
			PropSelectableText(SelectableOn),
			PropOnTextLayout(func(lines []TextLine) { textLines = lines }),
		)

		scr = NewElementOf(cx, ElementScroll)
		scr.SetProps(
			PropTestID("scr"),
			PropHorizontal(true),
			PropNoShrink(true),
			PropHideIndicator(true),
			PropScrollBehavior(ScrollBehavior{Paging: true}),
			PropAnchorContent(true),
			PropRefreshing(true),
			PropMinZoomScale(1),
			PropMaxZoomScale(3),
			PropZoomScale(2),
			PropOnScroll(func(ScrollEvent) { scrollEvents++ }),
			PropSharedStyle(ShareStyle(Style{Width: Pt(200), Height: Pt(80)})),
		)

		inp = NewElementOf(cx, ElementInput)
		inp.SetProps(
			PropTestID("inp"),
			PropDefaultValue("init"),
			PropPlaceholder("Type here"),
			PropMasked(true),
			PropReadonly(true),
			PropMaxLength(20),
			PropMultiline(true),
			PropHideCaret(true),
			PropOnChange(func(s string) { changedVal = s }),
		)

		img = NewElementOf(cx, ElementImage)
		img.SetProps(
			PropTestID("img"),
			PropImageSource(ImageSource{URI: "https://example.com/a.png", Size: Size{Width: 64, Height: 32}}),
			PropResizeMode(Cover),
			PropImageSampling(ImageSamplingNearest),
			PropBlurRadius(4),
			PropMaxPixels(256),
			PropStill(true),
		)

		root.Insert(txt, nil)
		root.Insert(scr, nil)
		root.Insert(inp, nil)
		root.Insert(img, nil)
		return root
	})
	h.commit()

	// Text assertions & fast-path SetText update.
	if txt.n.nodeExtra != &zeroExtra {
		t.Fatal("ElementText allocated nodeExtra")
	}
	if txt.n.text.content != "hello" || txt.n.text.maxLines != 2 || txt.n.text.ellipsize != EllipsizeTail || len(textLines) == 0 {
		t.Fatalf("unexpected text state: content=%q maxLines=%d lines=%d", txt.n.text.content, txt.n.text.maxLines, len(textLines))
	}
	txt.SetText("updated")
	h.commit()
	if txt.n.text.content != "updated" || txt.n.text.maxLines != 2 {
		t.Fatalf("SetText did not preserve maxLines or update content: %q %d", txt.n.text.content, txt.n.text.maxLines)
	}
	txt.SetSpans([]Span{{Content: "bold", Style: Style{FontWeight: FontWeightBold}}})
	h.commit()
	if len(txt.n.text.spans) != 1 || txt.n.text.spans[0].content != "bold" {
		t.Fatalf("SetSpans failed: %+v", txt.n.text.spans)
	}
	txt.SetText("plain again")
	h.commit()
	if len(txt.n.text.spans) != 0 || txt.n.text.content != "plain again" {
		t.Fatalf("SetText after SetSpans did not clear spans: spans=%d content=%q", len(txt.n.text.spans), txt.n.text.content)
	}

	// Scroll assertions.
	sc := scr.n.scroll
	if !sc.config.Horizontal || !sc.config.HideIndicator || !sc.config.Behavior.Paging ||
		!sc.config.Refreshing || sc.config.MaxZoomScale != 3 || sc.config.ZoomScale != 2 ||
		scr.n.style.FlexShrink != NoShrink {
		t.Fatalf("unexpected scroll state: cfg=%+v shrink=%v", sc.config, scr.n.style.FlexShrink)
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: scr.n.id, Point: Point{X: 10}})
	if scrollEvents != 1 {
		t.Fatalf("scrollEvents = %d, want 1", scrollEvents)
	}

	// Input assertions + controlled value rollback.
	in := inp.n.input
	if in.value != "init" || in.config.Placeholder != "Type here" || !in.config.Masked ||
		!in.config.Readonly || in.config.MaxLength != 20 || !in.config.Multiline || !in.config.HideCaret {
		t.Fatalf("unexpected input state: val=%q cfg=%+v", in.value, in.config)
	}
	inp.SetProps(PropReadonly(false), PropInputValue("locked"))
	h.commit()
	h.tree.Dispatch(driver.Event{Kind: driver.EventChangeText, ID: inp.n.id, Text: "typed", Count: 1})
	h.commit()
	if changedVal != "typed" {
		t.Fatalf("OnChange got %q, want typed", changedVal)
	}
	if in.value != "locked" {
		t.Fatalf("controlled input value = %q, want locked", in.value)
	}
	inp.SetProp(PropInputUncontrolled())
	h.tree.Dispatch(driver.Event{Kind: driver.EventChangeText, ID: inp.n.id, Text: "free", Count: 2})
	h.commit()
	if in.value != "free" {
		t.Fatalf("uncontrolled input value = %q, want free", in.value)
	}

	// Image assertions + relayout on natural size change.
	if img.n.frame.Size.Width != 64 || img.n.frame.Size.Height != 32 {
		t.Fatalf("image frame = %+v, want 64x32", img.n.frame.Size)
	}
	if img.n.image.config.ResizeMode != Cover || img.n.image.config.Sampling != ImageSamplingNearest ||
		img.n.image.config.BlurRadius != 4 || img.n.image.config.MaxPixels != 256 || !img.n.image.config.Still {
		t.Fatalf("unexpected image config: %+v", img.n.image.config)
	}
	img.SetProp(PropImageSource(ImageSource{URI: "https://example.com/b.png", Size: Size{Width: 128, Height: 48}}))
	h.commit()
	if img.n.frame.Size.Width != 128 || img.n.frame.Size.Height != 48 {
		t.Fatalf("image frame after source resize = %+v, want 128x48", img.n.frame.Size)
	}
}

func TestElementMemoryFootprintSharedVsMirrored(t *testing.T) {
	const count = 1000
	rowStyle := Style{
		Direction:    Row,
		Width:        Pct(100),
		Height:       Pt(36),
		Padding:      Edges{Top: 6, Right: 12, Bottom: 6, Left: 12},
		Gap:          8,
		Background:   RGB(0x18181b),
		CornerRadius: 6,
		BorderWidth:  1,
		BorderColor:  RGB(0x27272a),
	}

	measure := func(name string, build func(cx *Scope) (Node, func())) float64 {
		t.Helper()
		goruntime.GC()
		goruntime.GC()
		var before goruntime.MemStats
		goruntime.ReadMemStats(&before)

		root := NewRoot(RootOptions{Post: func(func()) {}, Clock: NewManualClock(time.Unix(0, 0)), RequestFrame: func() {}})
		tree := NewTree(root, ApproxTextEngine{})
		tree.Resize(Size{Width: 800, Height: 600}, Geometry{})
		var poke func()
		tree.Mount(func(cx *Scope) Node {
			var n Node
			n, poke = build(cx)
			return n
		})
		tree.Commit()
		poke()
		tree.Commit()

		goruntime.GC()
		goruntime.GC()
		var after goruntime.MemStats
		goruntime.ReadMemStats(&after)

		nodeCount := 0
		for _, nd := range tree.nodes {
			if nd != nil && !nd.deleted {
				nodeCount++
			}
		}
		var delta int64
		if after.HeapAlloc >= before.HeapAlloc {
			delta = int64(after.HeapAlloc - before.HeapAlloc)
		}
		perNode := float64(delta) / float64(nodeCount)
		t.Logf("%-28s: %d nodes, HeapAlloc delta = %d B (%.1f B/node)", name, nodeCount, delta, perNode)
		goruntime.KeepAlive(tree)
		root.Dispose()
		return perNode
	}

	// Simulate the legacy TSX pattern: each node retains a core.View + core.Style
	// copy and calls Element.Set(v) when updating a single prop.
	type legacyNode struct {
		elem  *Element
		style Style
		view  View
	}
	var legacyKeep []*legacyNode
	legacyPerNode := measure("legacy-mirrored-1000-rows", func(cx *Scope) (Node, func()) {
		root := NewElement(cx, View{Style: Style{Width: Pct(100)}})
		legacyKeep = make([]*legacyNode, count)
		for i := range count {
			v := View{Style: rowStyle, Class: "flex-row p-2 gap-2"}
			ln := &legacyNode{elem: NewElement(cx, v), style: rowStyle, view: v}
			legacyKeep[i] = ln
			root.Insert(ln.elem, nil)
		}
		return root, func() {
			legacyKeep[0].view.TestID = "updated"
			legacyKeep[0].elem.Set(legacyKeep[0].view)
		}
	})
	goruntime.KeepAlive(legacyKeep)
	legacyKeep = nil

	// NSH-aligned pattern: zero retained props copy, shared SharedStyle and
	// shared resolved classes, incremental SetProp updates.
	var slimKeep []*Element
	slimPerNode := measure("nsh-aligned-1000-rows", func(cx *Scope) (Node, func()) {
		shared := ShareStyle(rowStyle)
		root := NewElementOf(cx, ElementView)
		root.SetSharedStyle(ShareStyle(Style{Width: Pct(100)}))
		slimKeep = make([]*Element, count)
		for i := range count {
			el := NewElementOf(cx, ElementView)
			el.SetSharedStyle(shared)
			el.SetClass("flex-row p-2 gap-2")
			slimKeep[i] = el
			root.Insert(el, nil)
		}
		return root, func() {
			slimKeep[0].SetProp(PropTestID("updated"))
		}
	})
	goruntime.KeepAlive(slimKeep)
	slimKeep = nil

	if slimPerNode >= legacyPerNode*0.5 {
		t.Errorf("NSH-aligned per-node heap (%.1f B) did not cut legacy mirrored heap (%.1f B) by at least 50%%",
			slimPerNode, legacyPerNode)
	}
	if slimPerNode > 1700 {
		t.Errorf("nsh-aligned-1000-rows = %.1f B/node, want <= 1700 B/node", slimPerNode)
	}
}

func BenchmarkElementMount1000Rows(b *testing.B) {
	rowStyle := Style{
		Direction:    Row,
		Width:        Pct(100),
		Height:       Pt(36),
		Padding:      Edges{Top: 6, Right: 12, Bottom: 6, Left: 12},
		Gap:          8,
		Background:   RGB(0x18181b),
		CornerRadius: 6,
	}
	sharedRow := ShareStyle(rowStyle)
	sharedRoot := ShareStyle(Style{Width: Pct(100)})

	b.Run("LegacySet", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			root := NewRoot(RootOptions{Post: func(func()) {}, Clock: NewManualClock(time.Unix(0, 0)), RequestFrame: func() {}})
			tree := NewTree(root, ApproxTextEngine{})
			tree.Resize(Size{Width: 800, Height: 600}, Geometry{})
			tree.Mount(func(cx *Scope) Node {
				r := NewElement(cx, View{Style: Style{Width: Pct(100)}})
				for i := range 1000 {
					v := View{Style: rowStyle, Class: "flex-row p-2 gap-2", TestID: strconv.Itoa(i)}
					r.Insert(NewElement(cx, v), nil)
				}
				return r
			})
			tree.Commit()
			root.Dispose()
		}
	})

	b.Run("SharedStyleAndPerProp", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			root := NewRoot(RootOptions{Post: func(func()) {}, Clock: NewManualClock(time.Unix(0, 0)), RequestFrame: func() {}})
			tree := NewTree(root, ApproxTextEngine{})
			tree.Resize(Size{Width: 800, Height: 600}, Geometry{})
			tree.Mount(func(cx *Scope) Node {
				r := NewElementOf(cx, ElementView)
				r.SetSharedStyle(sharedRoot)
				for i := range 1000 {
					el := NewElementOf(cx, ElementView)
					el.SetSharedStyle(sharedRow)
					el.SetClass("flex-row p-2 gap-2")
					el.SetProp(PropTestID(strconv.Itoa(i)))
					r.Insert(el, nil)
				}
				return r
			})
			tree.Commit()
			root.Dispose()
		}
	})
}

func BenchmarkElementSinglePropUpdate(b *testing.B) {
	rowStyle := Style{
		Direction:    Row,
		Width:        Pt(200),
		Height:       Pt(36),
		Padding:      All(8),
		Background:   RGB(0x18181b),
		CornerRadius: 6,
	}
	sharedA := ShareStyle(rowStyle)
	rowStyleB := rowStyle
	rowStyleB.Background = RGB(0x27272a)
	sharedB := ShareStyle(rowStyleB)

	setup := func() (*Scope, *Tree, *Element, *Element) {
		root := NewRoot(RootOptions{Post: func(func()) {}, Clock: NewManualClock(time.Unix(0, 0)), RequestFrame: func() {}})
		tree := NewTree(root, ApproxTextEngine{})
		tree.Resize(Size{Width: 800, Height: 600}, Geometry{})
		var vEl, tEl *Element
		tree.Mount(func(cx *Scope) Node {
			r := NewElementOf(cx, ElementView)
			r.SetSharedStyle(ShareStyle(Style{Width: Pct(100), Height: Pct(100)}))
			vEl = NewElementOf(cx, ElementView)
			vEl.SetSharedStyle(sharedA)
			vEl.SetClass("flex-row p-2")
			tEl = NewElementOf(cx, ElementText)
			tEl.SetText("0")
			r.Insert(vEl, nil)
			r.Insert(tEl, nil)
			return r
		})
		tree.Commit()
		return root, tree, vEl, tEl
	}

	b.Run("LegacySetViewToggleDisabled", func(b *testing.B) {
		root, tree, vEl, _ := setup()
		defer root.Dispose()
		v := View{Style: rowStyle, Class: "flex-row p-2"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			d := i%2 == 0
			v.Disabled = func() bool { return d }
			vEl.Set(v)
			tree.Commit()
		}
	})

	b.Run("SetPropDisabled", func(b *testing.B) {
		root, tree, vEl, _ := setup()
		defer root.Dispose()
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			vEl.SetProp(PropDisabled(i%2 == 0))
			tree.Commit()
		}
	})

	b.Run("SetSharedStyleSwap", func(b *testing.B) {
		root, tree, vEl, _ := setup()
		defer root.Dispose()
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			if i%2 == 0 {
				vEl.SetSharedStyle(sharedB)
			} else {
				vEl.SetSharedStyle(sharedA)
			}
			tree.Commit()
		}
	})

	b.Run("LegacySetText", func(b *testing.B) {
		root, tree, _, tEl := setup()
		defer root.Dispose()
		labels := [2]string{"price 100.01", "price 100.02"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			tEl.Set(Text{Content: labels[i%2]})
			tree.Commit()
		}
	})

	b.Run("SetTextFastPath", func(b *testing.B) {
		root, tree, _, tEl := setup()
		defer root.Dispose()
		labels := [2]string{"price 100.01", "price 100.02"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := range b.N {
			tEl.SetText(labels[i%2])
			tree.Commit()
		}
	})
}
