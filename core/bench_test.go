package core

import (
	"fmt"
	"io"
	"log"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// The commit's benchmarks, NSH's bench_view_tick, bench_high_frequency
// and list scrolling, on the approximate text engine:
//
//	go tool nsgo test -bench . ./core -- -benchmem

// benchTree mounts app in a size surface and commits it once, without
// the tests' check of every commit.
func benchTree(b *testing.B, size Size, app func(cx *Scope) Node) *Tree {
	root := NewRoot(RootOptions{Post: func(func()) {}, Clock: NewManualClock(time.Unix(0, 0)), RequestFrame: func() {}})
	tree := NewTree(root, ApproxTextEngine{})
	tree.Resize(size, Geometry{})
	tree.Mount(app)
	tree.Commit()
	return tree
}

// commitEach runs change, then a commit, b.N times, reporting the mount
// items per commit.
func commitEach(b *testing.B, tree *Tree, change func(i int)) {
	b.Helper()
	items := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		change(i)
		if batch := tree.Commit(); batch != nil {
			items += len(batch.Items)
		}
	}
	b.ReportMetric(float64(items)/float64(b.N), "items/op")
}

// BenchmarkViewTick is a view of 300 static rows and a counter text, the
// counter changing on each commit.
func BenchmarkViewTick(b *testing.B) {
	var tick *Signal[int]
	tree := benchTree(b, Size{Width: 400, Height: 800}, func(cx *Scope) Node {
		tick = NewSignal(cx, 0)
		kids := []Node{Text{ContentFunc: func() string { return fmt.Sprintf("tick %d", tick.Get()) }}}
		for i := range 300 {
			kids = append(kids, View{Style: Style{Direction: Row, Padding: All(8), Gap: 8}, Children: []Node{
				View{Style: Style{Width: Pt(20), Height: Pt(20), Background: RGB(0x3366ff)}},
				Text{Content: fmt.Sprintf("row %d", i), Style: Style{FontSize: 14}},
			}})
		}
		return View{Children: kids}
	})
	commitEach(b, tree, func(i int) { tick.Set(i + 1) })
}

// BenchmarkWindowMove reports a new window frame before each commit over trees of static rows, as a window drag does: its cost stays the same whatever the tree holds (#178).
func BenchmarkWindowMove(b *testing.B) {
	for _, rows := range []int{300, 3000} {
		b.Run(fmt.Sprint(rows), func(b *testing.B) {
			tree := benchTree(b, Size{Width: 400, Height: 800}, func(*Scope) Node {
				kids := make([]Node, rows)
				for i := range kids {
					kids[i] = View{Style: Style{Direction: Row, Padding: All(8), Gap: 8}, Children: []Node{
						View{Style: Style{Width: Pt(20), Height: Pt(20), Background: RGB(0x3366ff)}},
						Text{Content: fmt.Sprintf("row %d", i), Style: Style{FontSize: 14}},
					}}
				}
				return View{Children: kids}
			})
			commitEach(b, tree, func(i int) {
				tree.SetEnvironment(Environment{WindowFrame: WindowFrame{X: Points(i + 1), Y: 40, Width: 400, Height: 800}})
			})
		})
	}
}

// BenchmarkMountChildren checks that mounting children stays linear in their count: plain ones whether or not a positional class is in another branch (#584), and striped ones that each follow their place.
func BenchmarkMountChildren(b *testing.B) {
	for _, count := range []int{1000, 4000} {
		for _, kind := range []string{"plain", "positional-elsewhere", "striped"} {
			b.Run(fmt.Sprintf("%d/%s", count, kind), func(b *testing.B) {
				kids := make([]Node, count)
				for i := range kids {
					kids[i] = View{Style: Style{Height: Pt(1)}}
					if kind == "striped" {
						kids[i] = View{Class: "odd:bg-gray-100", Style: Style{Height: Pt(1)}}
					}
				}
				class := ""
				if kind == "positional-elsewhere" {
					class = "last:hidden"
				}
				b.ReportAllocs()
				for range b.N {
					tree := benchTree(b, Size{Width: 400, Height: 800}, func(*Scope) Node {
						return View{Children: []Node{
							View{Children: []Node{View{Class: class}}},
							View{Children: kids},
						}}
					})
					tree.root.Dispose()
				}
			})
		}
	}
}

// board is NSH's quote board: 80 rows of a mark and five cells, the
// first cells of 40 rows changing together on each tick. Fixed cells
// have a size of their own; widening values change width every tick.
func board(fixed, widening bool) (func(cx *Scope) Node, func(i int)) {
	const rows, ticking = 80, 40
	var ticks []*Signal[int]
	var root *Scope
	cell := func(content Text) Node {
		s := Style{Padding: All(4)}
		if fixed {
			s.Width, s.Height = Pt(56), Pt(24)
		}
		return View{Style: s, Children: []Node{content}}
	}
	app := func(cx *Scope) Node {
		ticks, root = nil, cx
		var kids []Node
		for row := range rows {
			var first Text
			if row < ticking {
				tick := NewSignal(cx, 0)
				ticks = append(ticks, tick)
				first = Text{ContentFunc: func() string {
					t := tick.Get()
					sign := ""
					if widening && t%2 == 1 {
						sign = "+"
					}
					return fmt.Sprintf("%s%d.%02d", sign, 9+t/3, t%100)
				}}
			} else {
				first = Text{Content: fmt.Sprintf("%d.00", row)}
			}
			cells := []Node{View{Style: Style{Width: Pt(12), Height: Pt(12), Background: RGB(0x22aa66)}}, cell(first)}
			for col := 1; col < 5; col++ {
				cells = append(cells, cell(Text{Content: fmt.Sprintf("r%d c%d", row, col)}))
			}
			kids = append(kids, View{Style: Style{Direction: Row, AlignItems: AlignCenter, Padding: All(4), Gap: 8},
				Children: cells})
		}
		return View{Children: kids}
	}
	change := func(int) {
		root.Batch(func() {
			for _, t := range ticks {
				t.Set(t.GetUntracked() + 7)
			}
		})
	}
	return app, change
}

func BenchmarkBoard(b *testing.B) {
	for _, c := range []struct {
		name            string
		fixed, widening bool
	}{{"fixed", true, false}, {"content", false, false}, {"widening", false, true}} {
		b.Run(c.name, func(b *testing.B) {
			app, change := board(c.fixed, c.widening)
			commitEach(b, benchTree(b, Size{Width: 600, Height: 2400}, app), change)
		})
	}
}

// BenchmarkListScroll scrolls a list of 1000 rows of an avatar, two texts
// and a bound color 10 points a commit.
func BenchmarkListScroll(b *testing.B) {
	var shade *Signal[int]
	tree := benchTree(b, Size{Width: 390, Height: 844}, func(cx *Scope) Node {
		shade = NewSignal(cx, 0)
		return List{Count: func() int { return 1000 }, EstimatedSize: 76, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, r ListRow) Node {
				return View{Style: Style{Direction: Row, Padding: All(12), Gap: 12, Height: Pt(76)}, Children: []Node{
					View{StyleFunc: func() Style {
						return Style{Width: Pt(52), Height: Pt(52), CornerRadius: 26, Background: RGB(uint32(0x204080 + shade.Get() + r.Index()))}
					}},
					View{Style: Style{FlexGrow: 1}, Children: []Node{
						Text{ContentFunc: func() string { return fmt.Sprintf("Row %d", r.Index()) }, Style: Style{FontSize: 16}},
						Text{ContentFunc: func() string { return fmt.Sprintf("Subtitle of row %d", r.Index()) }, Style: Style{FontSize: 13}},
					}},
				}}
			}}
	})
	var list *node
	for _, n := range tree.nodes {
		if n != nil && n.list != nil && n.scroll != nil {
			list = n
		}
	}
	y := Points(0)
	commitEach(b, tree, func(int) {
		y += 10
		if y > 60000 {
			y = 0
		}
		tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: list.id, Point: Point{Y: y}})
	})
}

// BenchmarkSiblingListScroll scrolls one tab while the others keep their
// rows mounted outside the viewport.
func BenchmarkSiblingListScroll(b *testing.B) {
	for _, count := range []int{1, 4, 12} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			var active Ref
			tree := benchTree(b, Size{Width: 360, Height: 700}, func(*Scope) Node {
				var tabs Group
				for i := range count {
					style := Style{Position: Absolute, Top: Pt(0), Left: Pt(0), Bottom: Pt(0), Right: Pt(0)}
					list := List{
						Style: Style{FlexGrow: 1}, EstimatedSize: 100,
						Count:   func() int { return 1000 },
						RowType: func(i int) any { return i % 3 },
						Row: func(cx *Scope, r ListRow) Node {
							return View{Style: Style{Height: Pt(100)}, Children: []Node{
								Text{ContentFunc: func() string { return fmt.Sprint(r.Index()) }},
							}}
						},
					}
					if i == 0 {
						list.Ref = &active
					} else {
						style.Visibility, style.Left, style.Right = VisibilityHidden, Pct(100), Pct(-100)
					}
					tabs = append(tabs, View{Style: style, Children: []Node{list}})
				}
				return tabs
			})
			commitEach(b, tree, func(i int) {
				y := Points((i + 1) % 6000 * 10)
				tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: active.n.id, Point: Point{Y: y}})
			})
		})
	}
}

// BenchmarkHoverToggle compares toggling visual-only hover state on a 100-card grid:
// Signal+StyleFunc (Go commit), declarative Hover (Go commit), and main-thread InteractionLook.Apply.
func BenchmarkHoverToggle(b *testing.B) {
	const cardCount = 100
	restBg := RGB(0xffffff)
	hoverBg := RGB(0xf3f4f6)
	restBorder := RGB(0xe5e7eb)
	hoverBorder := RGB(0x2563eb)

	b.Run("SignalStyleFunc", func(b *testing.B) {
		var hovered *Signal[int]
		tree := benchTree(b, Size{Width: 1000, Height: 1200}, func(cx *Scope) Node {
			hovered = NewSignal(cx, -1)
			cards := make([]Node, cardCount)
			for i := range cards {
				idx := i
				cards[i] = View{
					StyleFunc: func() Style {
						bg, border := restBg, restBorder
						if hovered.Get() == idx {
							bg, border = hoverBg, hoverBorder
						}
						return Style{Width: Pt(180), Height: Pt(120), CornerRadius: 12, BorderWidth: 1, Background: bg, BorderColor: border}
					},
					Children: []Node{Text{Content: fmt.Sprintf("Card %d", idx)}},
				}
			}
			return View{Style: Style{Direction: Row, Wrap: Wrap, Gap: 12}, Children: cards}
		})
		commitEach(b, tree, func(i int) {
			hovered.Set(i % cardCount)
		})
	})

	b.Run("DeclarativeGoCommit", func(b *testing.B) {
		var refs [cardCount]Ref
		tree := benchTree(b, Size{Width: 1000, Height: 1200}, func(cx *Scope) Node {
			cards := make([]Node, cardCount)
			for i := range cards {
				cards[i] = View{
					Ref: &refs[i],
					Style: Style{
						Width: Pt(180), Height: Pt(120), CornerRadius: 12, BorderWidth: 1,
						Background: restBg, BorderColor: restBorder,
						Hover: &Style{Background: hoverBg, BorderColor: hoverBorder},
					},
					Children: []Node{Text{Content: fmt.Sprintf("Card %d", i)}},
				}
			}
			return View{Style: Style{Direction: Row, Wrap: Wrap, Gap: 12}, Children: cards}
		})
		prev := -1
		commitEach(b, tree, func(i int) {
			if prev >= 0 {
				tree.Dispatch(driver.Event{Kind: driver.EventMouseLeave, ID: refs[prev].n.id})
			}
			cur := i % cardCount
			tree.Dispatch(driver.Event{Kind: driver.EventMouseEnter, ID: refs[cur].n.id})
			prev = cur
		})
	})

	b.Run("InteractionLookMainThread", func(b *testing.B) {
		var ref Ref
		_ = benchTree(b, Size{Width: 1000, Height: 1200}, func(cx *Scope) Node {
			return View{
				Ref: &ref,
				Style: Style{
					Width: Pt(180), Height: Pt(120), CornerRadius: 12, BorderWidth: 1,
					Background: restBg, BorderColor: restBorder,
					Hover: &Style{Background: hoverBg, BorderColor: hoverBorder},
				},
			}
		})
		vs := ref.n.viewStyle()
		prev := vs
		cur := vs
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			prev = vs.Interaction.Apply(prev, false, false)
			cur = vs.Interaction.Apply(cur, true, false)
		}
		_, _ = prev, cur
	})
}

// BenchmarkListHeterogeneousScroll compares scrolling a 1000-row mixed header/item
// list using Dynamic inside List.Row vs typed pooling with List.RowType.
func BenchmarkListHeterogeneousScroll(b *testing.B) {
	const rowCount = 1000
	kindOf := func(i int) any {
		if i%5 == 0 {
			return "header"
		}
		return "item"
	}
	headerView := func(idx func() int) Node {
		return View{Style: Style{Direction: Row, Padding: All(8), Height: Pt(40)}, Children: []Node{
			Text{ContentFunc: func() string { return fmt.Sprintf("Section %d", idx()/5) }, Style: Style{FontSize: 13}},
			Text{Content: "Pinned", Style: Style{FontSize: 12}},
		}}
	}
	itemView := func(idx func() int) Node {
		return View{Style: Style{Direction: Row, Padding: All(12), Gap: 12, Height: Pt(76)}, Children: []Node{
			View{Style: Style{Width: Pt(52), Height: Pt(52), CornerRadius: 26, Background: RGB(0x204080)}},
			View{Style: Style{FlexGrow: 1}, Children: []Node{
				Text{ContentFunc: func() string { return fmt.Sprintf("Row %d", idx()) }, Style: Style{FontSize: 16}},
				Text{ContentFunc: func() string { return fmt.Sprintf("Subtitle of row %d", idx()) }, Style: Style{FontSize: 13}},
			}},
		}}
	}

	for _, mode := range []string{"Dynamic", "RowType"} {
		b.Run(mode, func(b *testing.B) {
			oldOut := log.Writer()
			log.SetOutput(io.Discard)
			defer log.SetOutput(oldOut)

			tree := benchTree(b, Size{Width: 390, Height: 844}, func(cx *Scope) Node {
				l := List{
					Count:         func() int { return rowCount },
					EstimatedSize: 68,
					Style:         Style{FlexGrow: 1},
				}
				if mode == "RowType" {
					l.RowType = kindOf
					l.Row = func(cx *Scope, r ListRow) Node {
						if r.Type() == "header" {
							return headerView(r.Index)
						}
						return itemView(r.Index)
					}
				} else {
					l.Row = func(cx *Scope, r ListRow) Node {
						return Dynamic(func(cx *Scope) Node {
							i := r.Index()
							if kindOf(i) == "header" {
								return headerView(func() int { return i })
							}
							return itemView(func() int { return i })
						})
					}
				}
				return l
			})

			var list *node
			for _, n := range tree.nodes {
				if n != nil && n.list != nil && n.scroll != nil {
					list = n
				}
			}
			y := Points(0)
			items := 0
			startNodes := tree.nodesCreated
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				y += 120
				if y > 55000 {
					y = 0
				}
				tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: list.id, Point: Point{Y: y}})
				if batch := tree.Commit(); batch != nil {
					items += len(batch.Items)
				}
			}
			b.StopTimer()
			b.ReportMetric(float64(items)/float64(b.N), "items/op")
			b.ReportMetric(float64(tree.nodesCreated-startNodes)/float64(b.N), "nodes/op")
		})
	}
}

// BenchmarkDisplayNonePanels mounts 8 tab panels (1 visible, 7 DisplayNone,
// ~3,200 nodes total) and commits startup plus any paced frames, comparing
// deferred DisplayNone view creation against eager creation (#3540).
func BenchmarkDisplayNonePanels(b *testing.B) {
	build := func(*Scope) Node {
		panels := make([]Node, 8)
		for p := range panels {
			rows := make([]Node, 100)
			for r := range rows {
				rows[r] = View{Style: Style{Direction: Row, Height: Pt(24), Gap: 4}, Children: []Node{
					View{Style: Style{Width: Pt(16), Height: Pt(16), Background: RGB(0x3366ff)}},
					Text{Content: fmt.Sprintf("panel %d row %d", p, r)},
					View{Style: Style{Width: Pt(40), Height: Pt(16)}},
				}}
			}
			st := Style{FlexGrow: 1}
			if p > 0 {
				st = Style{Display: DisplayNone}
			}
			panels[p] = View{Style: st, Children: []Node{
				Scroll{Style: Style{FlexGrow: 1}, Children: rows},
			}}
		}
		return View{Style: Style{FlexGrow: 1}, Children: panels}
	}
	for _, mode := range []string{"deferred", "eager"} {
		b.Run(mode, func(b *testing.B) {
			var totalItems, totalCreates, totalFrames int
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				clock := NewManualClock(time.Unix(0, 0))
				frameWanted := false
				root := NewRoot(RootOptions{
					Post:         func(func()) {},
					Clock:        clock,
					RequestFrame: func() { frameWanted = true },
				})
				tree := NewTree(root, ApproxTextEngine{})
				if mode == "eager" {
					tree.SetViewPacing(false)
				}
				tree.Resize(Size{Width: 400, Height: 600}, Geometry{})
				tree.Mount(build)
				if batch := tree.Commit(); batch != nil {
					totalItems += len(batch.Items)
					totalCreates += created(batch)
				}
				for tree.Pacing() {
					if frameWanted {
						frameWanted = false
						root.RunFrame()
					}
					totalFrames++
					if batch := tree.Commit(); batch != nil {
						totalItems += len(batch.Items)
						totalCreates += created(batch)
					}
				}
				root.Dispose()
			}
			b.StopTimer()
			b.ReportMetric(float64(totalCreates)/float64(b.N), "creates/op")
			b.ReportMetric(float64(totalItems)/float64(b.N), "items/op")
			b.ReportMetric(float64(totalFrames)/float64(b.N), "frames/op")
		})
	}
}
