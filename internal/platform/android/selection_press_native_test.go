//go:build android && nsgotest

package android

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestLongPressSelectsTextWithALink(t *testing.T) {
	var linked core.Ref
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		selected := core.NewSignal(cx, "")
		taps := core.NewSignal(cx, 0)
		return core.View{Style: core.Style{Padding: core.All(40), FontSize: 24}, Children: []core.Node{
			core.View{Selectable: true, OnTextSelection: func(s core.TextSelection) { selected.Set(s.Text) }, Children: []core.Node{
				core.Text{TestID: "linked", Ref: &linked, Spans: []core.Span{
					{Content: "Plain "},
					{Content: "Link", OnPress: func(core.PressEvent) { taps.Set(taps.GetUntracked() + 1) }},
				}},
			}},
			core.Text{ContentFunc: func() string { return "Selected: " + selected.Get() }},
			core.Text{ContentFunc: func() string {
				if taps.Get() == 1 {
					return "Opened once"
				}
				return "Unexpected tap count"
			}},
		}}
	})
	app.WaitFor("id:linked", 5*time.Second)
	point := func(start, end int) core.Point {
		boxes := linked.TextRangeBoxes(start, end)
		if len(boxes) != 1 {
			t.Fatalf("expected one box for range %d–%d, got %v", start, end, boxes)
		}
		b := boxes[0]
		return core.Point{X: b.Origin.X + b.Size.Width/2, Y: b.Origin.Y + b.Size.Height/2}
	}
	app.PressAt("id:linked", point(6, 10))
	app.WaitFor("text:Opened once", time.Second)
	app.LongPressAt("id:linked", point(0, 5))
	app.WaitFor("text:Selected: Plain", time.Second)
	app.LongPressAt("id:linked", point(6, 10))
	app.WaitFor("text:Selected: Link", time.Second)
	app.WaitFor("text:Opened once", time.Second)
}
