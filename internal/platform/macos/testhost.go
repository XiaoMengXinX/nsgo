//go:build darwin && !ios && nsgotest

package macos

import (
	"errors"
	"os"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
	"github.com/nsgo-dev/nsgo/internal/platform/imageload"
	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// The test host opens the app's windows as Run does. The default host
// posts events to the application's queue, including its key and mouse
// monitors. An offscreen host delivers pointer events to the view it hit.

func init() { testhost.Register(&host{}) }

type host struct{ offscreen bool }

func (h *host) Main(run func() int) {
	if len(os.Args) > 1 && os.Args[1] == "-nsgo.offscreen" {
		h.offscreen = true
		os.Args = append(os.Args[:1:1], os.Args[2:]...)
	}
	nsApp := startApp(Options{Title: "NSGo test", HideDock: h.offscreen}, nil)
	if h.offscreen {
		// Block implicit ordering and focus as well as the initial show.
		no := func(objc.ID, objc.SEL) bool { return false }
		class, err := objc.RegisterClass("NsgoOffscreenWindow", unconstrainedTestWindow(), nil, nil, []objc.MethodDef{
			{Cmd: sel("canBecomeKeyWindow"), Fn: no},
			{Cmd: sel("canBecomeMainWindow"), Fn: no},
			{Cmd: sel("orderWindow:relativeTo:"), Fn: func(objc.ID, objc.SEL, int, int) {}},
		})
		if err != nil {
			panic(err)
		}
		classTestWindow = class
	}
	testInputFilter = scripted.contains
	go func() {
		code := run()
		os.Exit(code)
	}()
	nsApp.Send(sel("run"))
}

func (h *host) Open(app func(cx *core.Scope) core.Node, o testhost.Options) (testhost.Surface, error) {
	if h.offscreen && o.FPS {
		return nil, errors.New("macOS performance monitoring is unavailable with -offscreen")
	}
	var s *surface
	test := &testWindow{options: o, activate: !h.offscreen && os.Getenv("NSGO_TEST_ACTIVATE") == "1"}
	if h.offscreen {
		test.offscreen = offscreenGuard(o.Errorf)
	}
	onMainSync(func() {
		s = startTest(app, Options{Title: "NSGo test", Width: o.Size.Width, Height: o.Size.Height, Perf: o.FPS}, test)
	})
	return &testSurface{s: s, own: s, test: test}, nil
}

// Several implements testhost.Host: a desktop shows several windows.
func (host) Several() bool { return true }

// OpensWindows implements testhost.WindowHost: the app opens its windows itself, as Run's does.
func (host) OpensWindows(bool) bool { return true }

// Check whole batches on the main thread. Once a batch is refused, later
// batches may refer to views we never created. Still allow teardown.
func offscreenGuard(errorf func(string, ...any)) func(*driver.MountBatch) bool {
	failed := false
	return func(b *driver.MountBatch) bool {
		if isWindowDestroyBatch(b) {
			return true
		}
		if failed {
			return false
		}
		for i := range b.Items {
			if op := offscreenRefusal(&b.Items[i]); op != "" {
				failed = true
				errorf("nsgotest: %s is unavailable with -offscreen", op)
				return false
			}
		}
		return true
	}
}

// Limit offscreen tests to a single ordinary window and local view updates.
// A new platform service must never open system UI by default.
// An empty string accepts the item. Report names only, never view data.
func offscreenRefusal(it *driver.MountItem) string {
	switch it.Kind {
	case driver.ItemOpenSurface:
		w := it.Surface()
		if w != nil && w.Kind == driver.SurfaceWindow && w.Main && !w.Maximized && w.Parent == 0 && !w.ParentMain {
			return ""
		}
	case driver.ItemWindow:
		// The engine matches the title bar to the top of the content.
		if it.Window() != nil && it.Window().Action == driver.WindowSetBackground {
			return ""
		}
	case driver.ItemCreate:
		switch it.View {
		case driver.KindView, driver.KindText, driver.KindScroll, driver.KindImage, driver.KindCanvas:
			return ""
		}
		return it.Kind.String() + " " + it.View.String()
	case driver.ItemViewProps:
		p := it.ViewProps
		switch {
		case p == nil:
			return ""
		case p.BeyondWindow:
			return it.Kind.String() + " BeyondWindow"
		case p.SelectionArea:
			return it.Kind.String() + " SelectionArea"
		case p.WindowDrag == driver.WindowDragOn:
			return it.Kind.String() + " WindowDragOn"
		case p.DragFiles != nil:
			return it.Kind.String() + " DragFiles"
		case p.AcceptsValueDrop:
			return it.Kind.String() + " AcceptsValueDrop"
		}
		return ""
	case driver.ItemHistory, driver.ItemBlockNative:
		// A drag claims the touch and shows a cancellable overlay. The
		// macOS surface ignores both notifications.
		return ""
	case driver.ItemInsert, driver.ItemRemove, driver.ItemDelete, driver.ItemFrame, driver.ItemViewStyle,
		driver.ItemText, driver.ItemEvents, driver.ItemScrollConfig, driver.ItemScrollContent, driver.ItemImage,
		driver.ItemScrollTo, driver.ItemCanvas, driver.ItemKeymap, driver.ItemTitle, driver.ItemAnimation,
		driver.ItemZoomTo, driver.ItemImageInfo, driver.ItemSelection, driver.ItemInsertText, driver.ItemScrollBy, driver.ItemStickyCells,
		driver.ItemAccessibilityLabel, driver.ItemOverflow, driver.ItemAppearance, driver.ItemDirection,
		driver.ItemKeepImage, driver.ItemReleaseImage, driver.ItemReleaseOffscreen, driver.ItemClearTextSelection,
		driver.ItemStatusBar:
		return ""
	}
	return it.Kind.String()
}

func (t *testSurface) RequestQuit(id uint32, forced bool) {
	t.own.engine.Dispatch(driver.Event{Kind: driver.EventQuitRequest, Count: id, Forced: forced})
}

// startTest starts a test's app as startOwn starts Run's, on an own surface with no window, which opens the app's windows at the test's size, the main window's default without one; test is what the test opens it with.
func startTest(app engine.App, opts Options, test *testWindow) *surface {
	if opts.Width <= 0 || opts.Height <= 0 {
		opts.Width, opts.Height = 480, 640
	}
	o := opts
	o.Width, o.Height = 0, 0
	s := newSurface(o, false)
	s.opts = opts
	s.test, s.alerts = test, map[uint32]shownAlert{}
	s.env = s.environmentLazy()
	var monitor *engine.PerfMonitor
	if opts.Perf {
		// The first window the app opens shows it (attach).
		monitor = engine.NewPerfMonitor()
		ownPerf = monitor
	}
	eopts := engine.Options{ReadAsset: imageload.ReadAsset, ReadAssetProgress: imageload.ReadAssetProgress, Environment: s.env, NetworkWatcher: apple.NetworkWatcher{}, EnvProbe: macEnvProbe{}, Perf: monitor, Thread: apple.RaiseThread, Appearance: opts.Appearance,
		Secrets: apple.Keychain{}, Windows: &engine.WindowOptions{Title: opts.Title, Width: opts.Width, Height: opts.Height}}
	eopts.SetDirs(engine.AppDirs(opts.ID))
	eopts.UserDir = engine.SystemUserDir(nil)
	eopts.UseTest(test.options, &test.pin)
	s.envPin = eopts.Pin
	macCacheDir = eopts.CacheDir
	s.engine = engine.Start(s, app, eopts)
	observeApp()
	return s
}
