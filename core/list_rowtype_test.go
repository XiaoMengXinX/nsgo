package core

import (
	"bytes"
	"fmt"
	"log"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestListRowTypePoolsByKind(t *testing.T) {
	var ref Ref
	built := map[any]int{}
	s := NewRoot(RootOptions{})
	tr := NewTree(s, nil)
	kindOf := func(i int) any {
		if i%5 == 0 {
			return "header"
		}
		return "item"
	}
	tr.Mount(func(cx *Scope) Node {
		return List{
			Count:         func() int { return 200 },
			EstimatedSize: 50,
			RowType:       kindOf,
			Ref:           &ref,
			Row: func(cx *Scope, row ListRow) Node {
				rt := row.Type()
				built[rt]++
				if rt != kindOf(row.Index()) {
					t.Errorf("initial row %d got type %v, want %v", row.Index(), rt, kindOf(row.Index()))
				}
				return View{
					Style: Style{Height: Pt(50)},
					LabelFunc: func() string {
						i := row.Index()
						if kindOf(i) != rt {
							t.Errorf("reused cell of type %v bound to row %d of type %v", rt, i, kindOf(i))
						}
						return fmt.Sprintf("%v-%d", rt, i)
					},
				}
			},
		}
	})
	tr.Resize(Size{Width: 320, Height: 300}, Geometry{})
	tr.Commit()
	initialHeaders, initialItems := built["header"], built["item"]
	if initialHeaders == 0 || initialItems == 0 {
		t.Fatalf("expected both header and item cells built, got %v", built)
	}

	// Scroll far down so every initial cell becomes spare and gets recycled.
	for off := Points(200); off <= 4000; off += 300 {
		tr.Dispatch(driver.Event{Kind: driver.EventScroll, ID: ref.n.id, Point: Point{Y: off}})
		tr.Commit()
	}

	ln := ref.n.list
	for i, c := range ln.byIndex {
		if c.rowType != kindOf(i) {
			t.Fatalf("row %d has cell type %v, want %v", i, c.rowType, kindOf(i))
		}
	}
	// Recycling by type keeps total allocations bounded to one viewport plus
	// overscan above and below, well below the ~80 rows scrolled past.
	if built["header"] > 8 {
		t.Fatalf("built %d header cells (initial %d), expected reuse", built["header"], initialHeaders)
	}
	if built["item"] > 24 {
		t.Fatalf("built %d item cells (initial %d), expected reuse", built["item"], initialItems)
	}
}

func TestListRowTypeChangeRebindsCell(t *testing.T) {
	var ref Ref
	s := NewRoot(RootOptions{})
	tr := NewTree(s, nil)
	asHeader := NewSignal(s, false)
	version := NewSignal(s, 0)
	tr.Mount(func(cx *Scope) Node {
		return List{
			Count: func() int {
				version.Get()
				return 10
			},
			EstimatedSize: 40,
			RowType: func(i int) any {
				if i == 0 && asHeader.GetUntracked() {
					return "header"
				}
				return "item"
			},
			Ref: &ref,
			Row: func(cx *Scope, row ListRow) Node {
				return View{Style: Style{Height: Pt(40)}, TestID: fmt.Sprintf("kind-%v", row.Type())}
			},
		}
	})
	tr.Resize(Size{Width: 300, Height: 200}, Geometry{})
	tr.Commit()
	if got := ref.n.list.byIndex[0].rowType; got != "item" {
		t.Fatalf("row 0 type = %v, want item", got)
	}

	asHeader.Set(true)
	version.Set(1)
	tr.Commit()
	if got := ref.n.list.byIndex[0].rowType; got != "header" {
		t.Fatalf("row 0 type after change = %v, want header", got)
	}
}

func TestListReuseChurnWarnsOnce(t *testing.T) {
	var buf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(oldOut)

	var ref Ref
	s := NewRoot(RootOptions{})
	tr := NewTree(s, nil)
	tr.Mount(func(cx *Scope) Node {
		return List{
			TestID:        "media-grid",
			Count:         func() int { return 100 },
			EstimatedSize: 50,
			Ref:           &ref,
			Row: func(cx *Scope, row ListRow) Node {
				return Dynamic(func(cx *Scope) Node {
					i := row.Index()
					return View{
						Style: Style{Height: Pt(50)},
						Children: []Node{
							View{}, View{}, View{},
							View{Label: fmt.Sprintf("row %d", i)},
						},
					}
				})
			},
		}
	})
	tr.Resize(Size{Width: 300, Height: 200}, Geometry{})
	tr.Commit()
	for off := Points(300); off <= 1800; off += 300 {
		tr.Dispatch(driver.Event{Kind: driver.EventScroll, ID: ref.n.id, Point: Point{Y: off}})
		tr.Commit()
	}

	out := buf.String()
	if !strings.Contains(out, "core: List media-grid created") || !strings.Contains(out, "List.RowType") {
		t.Fatalf("expected reuse-churn warning, got %q", out)
	}
	if count := strings.Count(out, "while reusing"); count != 1 {
		t.Fatalf("expected warning once, got %d times: %q", count, out)
	}
}
