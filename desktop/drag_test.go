package desktop_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestStartDragValidationAndAvailability(t *testing.T) {
	var canStart bool
	var invalidErr error
	var started *desktop.DragSession
	var ended []desktop.DragResult

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		canStart = desktop.CanStartDrag(cx)
		_, invalidErr = desktop.StartDrag(cx, desktop.DragOptions{})
		return core.View{
			TestID: "start",
			Style:  core.Style{Width: core.Pt(80), Height: core.Pt(40)},
			OnPress: func(core.PressEvent) {
				var err error
				started, err = desktop.StartDrag(cx, desktop.DragOptions{
					Type:    "demo.item",
					Data:    []byte("payload"),
					Actions: desktop.DragActionMove,
					OnEnd:   func(res desktop.DragResult) { ended = append(ended, res) },
				})
				if err != nil {
					t.Errorf("StartDrag failed: %v", err)
				}
			},
		}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	if !canStart {
		t.Fatal("CanStartDrag = false on macOS desktop, want true")
	}
	if !errors.Is(invalidErr, desktop.ErrDragInvalid) {
		t.Fatalf("empty Type err = %v, want ErrDragInvalid", invalidErr)
	}

	app.Press("id:start")
	if started == nil || started.ID() == 0 {
		t.Fatalf("started session = %v, want non-zero ID", started)
	}
	if got := app.ValueDrag().SessionID(); got != started.ID() {
		t.Fatalf("ValueDrag.SessionID() = %d, want %d", got, started.ID())
	}
	res := app.ValueDrag().DropOutside()
	if res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) {
		t.Fatalf("DropOutside = %+v", res)
	}
	if len(ended) != 1 || ended[0] != res {
		t.Fatalf("ended = %+v, want [%+v]", ended, res)
	}

	// Unsupported targets report ErrDragUnsupported (wrapping errors.ErrUnsupported).
	for _, env := range []core.Environment{
		{OS: core.OSWindows, Idiom: core.IdiomDesktop},
		{OS: core.OSIOS, Idiom: core.IdiomPhone},
		{OS: core.OSWeb, Idiom: core.IdiomDesktop},
	} {
		var gotCan bool
		var gotErr error
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			gotCan = desktop.CanStartDrag(cx)
			_, gotErr = desktop.StartDrag(cx, desktop.DragOptions{Type: "demo.item"})
			return core.View{}
		}, nsgotest.Environment(env))
		if gotCan {
			t.Fatalf("CanStartDrag(%+v) = true, want false", env)
		}
		if !errors.Is(gotErr, desktop.ErrDragUnsupported) || !errors.Is(gotErr, errors.ErrUnsupported) {
			t.Fatalf("StartDrag(%+v) err = %v, want ErrDragUnsupported", env, gotErr)
		}
	}
}
