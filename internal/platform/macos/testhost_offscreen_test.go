//go:build darwin && !ios && nsgotest

package macos

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestOffscreenInput(t *testing.T) {
	// These steps must fail before touching a window or the system menu.
	s := &testSurface{test: &testWindow{offscreen: offscreenGuard(t.Errorf)}}
	for _, err := range []error{
		s.keyboard(),
		s.ChooseMenu(1),
		s.RightClick(driver.Point{}),
		s.Press(driver.Point{}, 0, driver.Modifiers{Control: true}),
		s.MouseDown(driver.Point{}, driver.MouseButtonRight, driver.Modifiers{}),
	} {
		if err == nil || !strings.Contains(err.Error(), "-offscreen") {
			t.Errorf("expected an offscreen refusal, got %v", err)
		}
	}
}

func TestOffscreenBatches(t *testing.T) {
	window := driver.NewOpenSurfaceItem(&driver.SurfaceConfig{Kind: driver.SurfaceWindow, Main: true})
	closeWindow := driver.NewWindowItem(&driver.WindowCommand{Action: driver.WindowDestroy})
	view := driver.MountItem{Kind: driver.ItemCreate, View: driver.KindView, ID: 1}
	// The responder requests the drag, and its preview takes back until
	// the cancellable overlay is dismissed.
	takeBack := driver.MountItem{Kind: driver.ItemHistory, BackTaken: true}
	block := driver.MountItem{Kind: driver.ItemBlockNative, ID: 1}
	endDrag := []driver.MountItem{{Kind: driver.ItemHistory}, {Kind: driver.ItemBlockNative}}
	for _, it := range []driver.MountItem{
		driver.NewAlertItem(&driver.AlertConfig{}),
		{Kind: driver.ItemSaveFile}, {Kind: driver.ItemPickFiles}, {Kind: driver.ItemPopupMenu},
		{Kind: driver.ItemTray}, {Kind: driver.ItemSetClipboard}, {Kind: driver.ItemOpenURL},
		{Kind: driver.ItemCreate, View: driver.KindNative},
		driver.NewViewPropsItem(1, &driver.ViewProps{BeyondWindow: true}),
		driver.NewOpenSurfaceItem(&driver.SurfaceConfig{Kind: driver.SurfacePanel}),
		driver.NewWindowItem(&driver.WindowCommand{Action: driver.WindowShow}),
		{Kind: 255},
	} {
		var message string
		guard := offscreenGuard(func(format string, args ...any) {
			message = fmt.Sprintf(format, args...)
		})
		accept := func(items ...driver.MountItem) bool {
			return guard(&driver.MountBatch{Items: items})
		}
		if !accept(window) || !accept(view, takeBack, block) || !accept(endDrag...) || message != "" {
			t.Fatalf("refused window or in-window drag: %s", message)
		}
		if accept(view, takeBack, block, it) || !strings.Contains(message, "-offscreen") || !strings.Contains(message, it.Kind.String()) {
			t.Errorf("did not reject %s with a diagnostic: %s", it.Kind, message)
		}
		if accept(view) || !accept(closeWindow) {
			t.Errorf("after %s only teardown should proceed", it.Kind)
		}
	}

	t.Run("drawings", func(t *testing.T) {
		var refusals int
		s := &surface{test: &testWindow{offscreen: offscreenGuard(func(string, ...any) { refusals++ })}}
		first, later := driver.NewPooledDrawing(nil, nil), driver.NewPooledDrawing(nil, nil)
		// A separate owner must keep its retain when the batch is discarded.
		first.Retain()
		// Queue as MountCommitErr does, without scheduling a main-thread wakeup.
		queue := func(items ...driver.MountItem) {
			b := &driver.MountBatch{Items: items}
			driver.RetainBatchDrawings(b)
			s.batches.PushCommit(0, b)
		}
		queue(driver.MountItem{Kind: driver.ItemCanvas, Drawing: first},
			driver.MountItem{Kind: driver.ItemCreate, View: driver.KindNative})
		queue(driver.MountItem{Kind: driver.ItemCanvas, Drawing: later})
		s.applyBatches(0, true)
		if refusals != 1 || s.batch != 0 {
			t.Fatalf("refusals = %d, applied = %d, want 1 and 0", refusals, s.batch)
		}
		if !first.InUse() {
			t.Fatal("refusal released another owner's retain")
		}
		first.Release()
		if first.InUse() || later.InUse() {
			t.Errorf("drawing still in use after refusal: first=%v later=%v", first.InUse(), later.InUse())
		}
	})
}

func TestOffscreenViewPropertyDiagnostic(t *testing.T) {
	paths := []string{"private-file"}
	for _, tc := range []struct {
		property string
		props    driver.ViewProps
	}{
		{"BeyondWindow", driver.ViewProps{BeyondWindow: true}},
		{"SelectionArea", driver.ViewProps{SelectionArea: true}},
		{"WindowDragOn", driver.ViewProps{WindowDrag: driver.WindowDragOn}},
		{"DragFiles", driver.ViewProps{DragFiles: &paths}},
		{"AcceptsValueDrop", driver.ViewProps{AcceptsValueDrop: true}},
	} {
		t.Run(tc.property, func(t *testing.T) {
			var message string
			guard := offscreenGuard(func(format string, args ...any) {
				message = fmt.Sprintf(format, args...)
			})
			apply := func(p *driver.ViewProps) bool {
				return guard(&driver.MountBatch{Items: []driver.MountItem{driver.NewViewPropsItem(1, p)}})
			}
			if !apply(&driver.ViewProps{WindowDrag: driver.WindowDragOff}) {
				t.Fatalf("ordinary view refused: %s", message)
			}
			tc.props.Label = "private-label"
			if apply(&tc.props) || !strings.Contains(message, "ItemViewProps") || !strings.Contains(message, tc.property) ||
				!strings.Contains(message, "-offscreen") || strings.Contains(message, "private-") {
				t.Fatalf("unexpected diagnostic: %q", message)
			}
			if apply(&driver.ViewProps{}) {
				t.Fatal("accepted another view after refusal")
			}
		})
	}
}
