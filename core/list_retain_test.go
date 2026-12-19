package core

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestListRetainNearbyRows(t *testing.T) {
	for _, inverted := range []bool{false, true} {
		t.Run(fmt.Sprintf("inverted=%v", inverted), func(t *testing.T) {
			var ref Ref
			h := newHost(t, Size{Width: 320, Height: 300}, func(cx *Scope) Node {
				return List{
					Count:            func() int { return 200 },
					Ref:              &ref,
					EstimatedSize:    50,
					Inverted:         inverted,
					Style:            Style{FlexGrow: 1},
					RetainNearbyRows: true,
					Row:              func(*Scope, ListRow) Node { return View{Style: Style{Height: Pt(50)}} },
				}
			})
			h.commit()
			h.paced()
			list := ref.n.list
			first := list.byIndex[0]
			if first == nil || list.byIndex[15] != nil {
				t.Fatal("retention grew the initial window")
			}
			// Distances run from row 0, so an inverted list scrolls toward lower native offsets. Each report acknowledges the list's own scrolls, such as an inverted list's initial one to its end.
			start, step := list.st.offset, Points(1)
			if inverted {
				step = -1
			}
			scroll := func(d Points) {
				h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: ref.n.id, Point: Point{Y: start + step*d}, Count: ref.n.scroll.Issued()})
				h.commit()
				h.paced()
			}
			scroll(1050)
			if list.byIndex[0] != first || list.byIndex[28] == nil {
				t.Fatal("lost a nearby cell or skipped a new row")
			}
			for i := 21; i <= 26; i++ {
				if list.byIndex[i] == nil {
					t.Fatalf("visible row %d is unbound beside retained rows", i)
				}
			}
			scroll(0)
			if list.byIndex[0] != first || list.byIndex[28] == nil {
				t.Fatal("reversing the scroll rebound a nearby row")
			}
			scroll(6000)
			if list.byIndex[0] != nil || list.byIndex[28] != nil || list.byIndex[120] == nil {
				t.Fatal("distant rows stayed bound after a jump")
			}
		})
	}
}

func TestListRetainedRowsFollowDataChanges(t *testing.T) {
	var ref Ref
	var count *Signal[int]
	var kind *Signal[string]
	h := newHost(t, Size{Width: 320, Height: 300}, func(cx *Scope) Node {
		count = NewSignal(cx, 100)
		kind = NewSignal(cx, "post")
		return List{
			Count: count.Get, Ref: &ref, EstimatedSize: 50, RetainNearbyRows: true, MaxCells: 1,
			Style: Style{FlexGrow: 1},
			RowType: func(i int) any {
				if i == 0 {
					return kind.Get()
				}
				return "post"
			},
			Row: func(*Scope, ListRow) Node { return View{Style: Style{Height: Pt(50)}} },
		}
	})
	h.commit()
	h.paced()
	list := ref.n.list
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: ref.n.id, Point: Point{Y: 900}})
	h.commit()
	h.paced()
	if list.byIndex[0] == nil {
		t.Fatal("first row was not retained")
	}
	kind.Set("header")
	h.commit()
	if list.byIndex[0] != nil {
		t.Fatal("retained row kept its old type")
	}
	count.Set(2)
	h.commit()
	h.paced()
	if len(list.byIndex) != 2 || list.byIndex[0] == nil || list.byIndex[0].rowType != "header" || len(list.free) > 1 {
		t.Fatal("shrinking the list left stale rows or excess spare cells")
	}
}
