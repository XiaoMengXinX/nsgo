package core

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

type batchTrackingEngine struct {
	base driver.TextEngine

	singleMeasures int
	singleLayouts  int
	measureBatches int
	batchedMeasure int
	layoutBatches  int
	batchedLayout  int

	// partialMeasureLimit, when > 0, caps completed prefix in MeasureBatch to
	// simulate mid-batch cancellation / surface close.
	partialMeasureLimit int
}

type batchTrackingPrepared struct {
	eng *batchTrackingEngine
	p   driver.PreparedText
}

func (e *batchTrackingEngine) Prepare(t *driver.AttributedText) driver.PreparedText {
	return &batchTrackingPrepared{eng: e, p: e.base.Prepare(t)}
}

func (p *batchTrackingPrepared) Measure(maxWidth Points) Size {
	p.eng.singleMeasures++
	return p.p.Measure(maxWidth)
}

func (p *batchTrackingPrepared) Layout(size Size) driver.TextLayout {
	p.eng.singleLayouts++
	return p.p.Layout(size)
}

func (p *batchTrackingPrepared) Release() { p.p.Release() }

func (e *batchTrackingEngine) MeasureBatch(reqs []driver.TextMeasureRequest) ([]Size, int) {
	e.measureBatches++
	e.batchedMeasure += len(reqs)
	out := make([]Size, len(reqs))
	completed := len(reqs)
	if e.partialMeasureLimit > 0 && e.partialMeasureLimit < completed {
		completed = e.partialMeasureLimit
	}
	for i := range completed {
		tp := reqs[i].Prepared.(*batchTrackingPrepared)
		out[i] = tp.p.Measure(reqs[i].MaxWidth)
	}
	return out, completed
}

func (e *batchTrackingEngine) LayoutBatch(reqs []driver.TextLayoutRequest) []driver.TextLayout {
	e.layoutBatches++
	e.batchedLayout += len(reqs)
	out := make([]driver.TextLayout, len(reqs))
	for i, req := range reqs {
		tp := req.Prepared.(*batchTrackingPrepared)
		out[i] = tp.p.Layout(req.Size)
	}
	return out
}

func TestTextBatcherColumnAndNestedBubbles(t *testing.T) {
	const msgCount = 100
	buildApp := func(conv *Signal[int], nested bool) func(*Scope) Node {
		return func(cx *Scope) Node {
			return Dynamic(func(*Scope) Node {
				c := conv.Get()
				kids := make([]Node, msgCount)
				for i := range msgCount {
					txt := Text{
						Content: fmt.Sprintf("[%d-%03d] %s", c, i, strings.Repeat("hello world ", 3)),
						Style:   Style{FontSize: Points(12 + i%5)},
					}
					if !nested {
						kids[i] = txt
						continue
					}
					kids[i] = View{
						Style: Style{Direction: Row, Gap: 8, Padding: All(6)},
						Children: []Node{
							View{Style: Style{Width: Pt(36), Height: Pt(36)}},
							View{
								Style:    Style{Direction: Column, FlexGrow: 1, Padding: All(4)},
								Children: []Node{txt},
							},
						},
					}
				}
				return View{Style: Style{Width: Pt(480), Direction: Column, Gap: 4}, Children: kids}
			})
		}
	}

	for _, tc := range []struct {
		name        string
		nested      bool
		wantBatched int
	}{
		{"flat-column", false, msgCount},
		{"nested-row-bubbles", true, 2 * msgCount},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rootRef := testRoot(RootOptions{})
			convRef := NewSignal(rootRef, 0)
			treeRef := NewTree(rootRef, ApproxTextEngine{})
			treeRef.Resize(Size{Width: 480, Height: 720}, Geometry{})
			treeRef.Mount(buildApp(convRef, tc.nested))
			_ = treeRef.Commit()

			rootBatch := testRoot(RootOptions{})
			convBatch := NewSignal(rootBatch, 0)
			eng := &batchTrackingEngine{base: ApproxTextEngine{}}
			treeBatch := NewTree(rootBatch, eng)
			treeBatch.Resize(Size{Width: 480, Height: 720}, Geometry{})
			treeBatch.Mount(buildApp(convBatch, tc.nested))
			_ = treeBatch.Commit()

			// Switch to 100 fresh messages and compare frames and call counts.
			eng.singleMeasures, eng.singleLayouts = 0, 0
			eng.measureBatches, eng.batchedMeasure = 0, 0
			eng.layoutBatches, eng.batchedLayout = 0, 0

			convRef.Set(1)
			bRef := treeRef.Commit()
			convBatch.Set(1)
			bBatch := treeBatch.Commit()

			if eng.measureBatches != 1 || eng.batchedMeasure != tc.wantBatched {
				t.Fatalf("measure batches = (%d batches, %d items), want (1, %d)", eng.measureBatches, eng.batchedMeasure, tc.wantBatched)
			}
			if eng.singleMeasures != 0 {
				t.Fatalf("singleMeasures = %d, want 0 (all measures should hit batch)", eng.singleMeasures)
			}
			if eng.layoutBatches != 1 || eng.batchedLayout != msgCount {
				t.Fatalf("layout batches = (%d batches, %d items), want (1, %d)", eng.layoutBatches, eng.batchedLayout, msgCount)
			}
			if eng.singleLayouts != 0 {
				t.Fatalf("singleLayouts = %d, want 0 (all layouts should hit batch)", eng.singleLayouts)
			}

			// Verify identical frames and text content boxes between batched and unbatched trees.
			framesRef := frames(bRef)
			framesBatch := frames(bBatch)
			if len(framesRef) != len(framesBatch) {
				t.Fatalf("frame count mismatch: batched=%d ref=%d", len(framesBatch), len(framesRef))
			}
			for id, f := range framesRef {
				if got := framesBatch[id]; got != f {
					t.Fatalf("node %d frame = %v, want %v", id, got, f)
				}
			}
		})
	}
}

func TestTextBatcherPartialMeasureCompletionDoesNotPoisonCache(t *testing.T) {
	root := testRoot(RootOptions{})
	eng := &batchTrackingEngine{
		base:                ApproxTextEngine{},
		partialMeasureLimit: 3,
	}
	tree := NewTree(root, eng)
	tree.Resize(Size{Width: 320, Height: 480}, Geometry{})
	tree.Mount(func(*Scope) Node {
		kids := make([]Node, 6)
		for i := range kids {
			kids[i] = Text{Content: fmt.Sprintf("partial message %d", i), Style: Style{FontSize: 14}}
		}
		return View{Style: Style{Width: Pt(320), Direction: Column}, Children: kids}
	})
	b := tree.Commit()
	if b == nil {
		t.Fatal("expected non-nil mount batch")
	}
	// First 3 came from MeasureBatch; remaining 3 must NOT have cached zero
	// sizes and must fall back to individual Measure during layout.Compute.
	if eng.measureBatches != 1 {
		t.Fatalf("measureBatches = %d, want 1", eng.measureBatches)
	}
	if eng.singleMeasures != 3 {
		t.Fatalf("singleMeasures = %d, want 3 (uncompleted tail must fall back)", eng.singleMeasures)
	}
	for _, it := range b.Items {
		if it.Kind == driver.ItemText && it.Text != nil {
			if it.Text.Content.Size.Height <= 0 {
				t.Fatalf("node %d laid out with non-positive height %v (cache poisoned)", it.ID, it.Text.Content.Size)
			}
		}
	}
}

func TestTextBatcherFastTextsAndHiddenViews(t *testing.T) {
	root := testRoot(RootOptions{})
	eng := &batchTrackingEngine{base: ApproxTextEngine{}}
	tree := NewTree(root, eng)
	tree.Resize(Size{Width: 300, Height: 400}, Geometry{})

	sigs := make([]*Signal[string], 10)
	for i := range sigs {
		sigs[i] = NewSignal(root, fmt.Sprintf("v0-%02d", i))
	}
	tree.Mount(func(*Scope) Node {
		kids := make([]Node, 0, len(sigs)+2)
		for i := range sigs {
			s := sigs[i]
			kids = append(kids, Text{ContentFunc: s.Get, Style: Style{Width: Pt(120), FontSize: 14}})
		}
		// Hidden subtree must not trigger batchLayoutTexts work before creation.
		kids = append(kids, View{
			Style: Style{Display: DisplayNone},
			Children: []Node{
				Text{Content: "hidden A", Style: Style{FontSize: 14}},
				Text{Content: "hidden B", Style: Style{FontSize: 14}},
			},
		})
		return View{Style: Style{Width: Pt(300), Direction: Column}, Children: kids}
	})
	_ = tree.Commit()
	if eng.batchedLayout != len(sigs) {
		t.Fatalf("initial batchedLayout = %d, want %d (hidden views must be skipped)", eng.batchedLayout, len(sigs))
	}

	// Update all 10 equal-width texts so commitFastTexts runs.
	eng.layoutBatches, eng.batchedLayout, eng.singleLayouts = 0, 0, 0
	root.Batch(func() {
		for i := range sigs {
			sigs[i].Set(fmt.Sprintf("v1-%02d", i))
		}
	})
	_ = tree.Commit()
	if eng.layoutBatches != 1 || eng.batchedLayout != len(sigs) {
		t.Fatalf("fast text layout batches = (%d, %d), want (1, %d)", eng.layoutBatches, eng.batchedLayout, len(sigs))
	}
	if eng.singleLayouts != 0 {
		t.Fatalf("fast text singleLayouts = %d, want 0", eng.singleLayouts)
	}
}

// A text's narrowest width takes every word, which for Chinese is every character.
func TestMinContentMeasuresWordsTogether(t *testing.T) {
	const text = "天地玄黄宇宙洪荒日月盈昃辰宿列张寒来暑往秋收冬藏"
	width := func(eng driver.TextEngine) Points {
		root := NewRoot(RootOptions{})
		defer root.Dispose()
		tree := NewTree(root, eng)
		var ref Ref
		tree.Mount(func(cx *Scope) Node {
			return View{Style: Style{Width: Pt(40), AlignItems: AlignStart}, Children: []Node{Text{Ref: &ref, Content: text}}}
		})
		tree.Resize(Size{Width: 400, Height: 400}, Geometry{})
		tree.Commit()
		b, _ := ref.Bounds()
		return b.Size.Width
	}
	eng := &batchTrackingEngine{base: ApproxTextEngine{}}
	if got, want := width(eng), width(ApproxTextEngine{}); got != want {
		t.Fatalf("width = %v, want %v", got, want)
	}
	if eng.batchedMeasure < 24 || eng.singleMeasures > 6 {
		t.Fatalf("%d words measured together and %d texts alone", eng.batchedMeasure, eng.singleMeasures)
	}
}
