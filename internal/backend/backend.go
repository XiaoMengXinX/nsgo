// Package backend runs an app on the platform it is built for, which build tags pick (run_*.go, view_*.go): what nsgo.Run and nsgo.NewView do once they have gathered their options.
package backend

import (
	"log"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/dev"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
	"github.com/nsgo-dev/nsgo/internal/restart"
)

// name and id are the app's name, "NSGo" where the tool set none, and ID.
var name, id = appName(), core.App().ID

func appName() string {
	if n := core.App().Name; n != "" {
		return n
	}
	return "NSGo"
}

// restarter starts the program again (restart.Start) through driver.AppRestarter, whose method only an app that restarts links (core.Scope.Restart).
type restarter struct{}

func (restarter) RestartApp(args []string) error { return restart.Start(args) }

// Options are what nsgo.Run's and nsgo.NewView's options set.
type Options struct {
	Components core.NativeComponents
	// Fonts are the font files to register, under the app's resources.
	Fonts []string
	// Monitor shows the performance monitor over the app: --nsgo-fps.
	Monitor bool
	// Material is the material behind the main window's content, and Width and Height its size.
	Material      core.WindowMaterial
	Width, Height core.Points
	// Frame is where the main window opens, when it moves. Its size replaces Width and Height when it gives both sides.
	Frame core.WindowFrame
	// Constraints limit the main window.
	Constraints core.WindowConstraints
	// Appearance is the appearance the app starts in.
	Appearance core.Appearance
	// AuthoredFontSizes uses the app's own font sizes as the baseline instead of scaling text by a platform's TypeScale (nsgo.UseAuthoredFontSizes).
	AuthoredFontSizes bool
	// Simulate is the OS a web build runs as: --nsgo-os. Other platforms ignore it.
	Simulate core.OS
	// InstanceKey scopes the Windows and Linux instance lock; empty keeps one per app ID.
	InstanceKey string
	// LaunchFiles replaces the Windows and Linux command-line file scan; nil keeps the default.
	LaunchFiles func(args []string) []string
	// HideDock starts the app out of the Dock (macOS).
	HideDock bool
	// Transparent, NoShadow and SkipTaskbar are the main window's (core.WindowOptions).
	Transparent, NoShadow, SkipTaskbar bool
	// ExcludeFromCapture keeps the main window out of screenshots, recordings and screen sharing from its first frame (nsgo.WindowExcludedFromCapture).
	ExcludeFromCapture bool
	// Hidden opens the main window without showing it (nsgo.StartHidden).
	Hidden bool
	// Maximized opens the main window maximized (nsgo.WindowMaximized).
	Maximized bool
	// TitleBar and TitleBarHeight open the main window with its title bar so (nsgo.WindowTitleBar).
	TitleBar       core.TitleBarStyle
	TitleBarHeight core.Points
	// Parent is the window NewView's view is made in (Windows).
	Parent uintptr
}

// Run runs root, a root view, or app, the app's function, and the platform's event loop.
// It applies the launch flags and nsgo dev's client.
// It starts the app again when the app asked to restart (desktop.Restart).
func Run(root engine.App, app func(*core.Scope), o Options) {
	restart.Await()
	driver.AppRestarter = restarter{}
	stopCrashReports := startCrashReports()
	launch.apply(&o)
	resolveSize(&o)
	dev.Start()
	if app != nil {
		run(nil, dev.WrapApp(launch.localizedApp(app)), o)
	} else {
		run(dev.Wrap(launch.localized(root)), nil, o)
	}
	// nsgo dev ends with the app it started, so a restart there only quits.
	if core.Restarting() && !dev.Build {
		if restart.Looping() {
			log.Printf("nsgo: not restarting: the app restarted again within %v of its restart", restart.LoopWindow)
		} else if err := core.StartAgain(launchArgs); err != nil {
			log.Printf("nsgo: cannot restart: %v", err)
		}
	}
	// A panic unwinding Run still needs the output file when the runtime prints it.
	stopCrashReports()
}

// resolveSize puts o's starting content size under its constraints.
// A frame that gives both sides replaces Width and Height, so a platform without frames opens at the saved size.
func resolveSize(o *Options) {
	o.Constraints = o.Constraints.Normalized()
	if o.Frame.Width > 0 && o.Frame.Height > 0 {
		o.Width, o.Height = o.Frame.Width, o.Frame.Height
	}
	size := o.Constraints.Clamp(core.Size{Width: o.Width, Height: o.Height})
	o.Width, o.Height = size.Width, size.Height
}

// View is a backend's embedded view, which nsgo.View wraps.
type View interface {
	Handle() uintptr
	SetHostEnvironment(engine.HostEnvironment)
	SetTokens(core.Tokens)
	Close()
}

// NewView makes the platform's view showing app, for a host that runs the event loop itself.
func NewView(app engine.App, o Options, h engine.HostOptions) View {
	dev.Start()
	return newView(app, o, h)
}

// appOf returns the app's function of what Run runs: app, or one showing
// root as its main view.
func appOf(root engine.App, app func(*core.Scope)) func(*core.Scope) {
	if app != nil {
		return app
	}
	return func(cx *core.Scope) { cx.SetMainView(root) }
}

// rootOf returns the root view of what Run runs on a platform that opens no windows: root, or app's main view.
func rootOf(root engine.App, app func(*core.Scope)) engine.App {
	if app != nil {
		return core.AppRoot(app)
	}
	return root
}

// hiddenMain returns what Run runs with o.Hidden on Windows and Linux. These open a hidden main window only from the app's function, so root becomes the app's main view.
func hiddenMain(root engine.App, app func(*core.Scope), o Options) (engine.App, func(*core.Scope)) {
	if o.Hidden && app == nil {
		return nil, appOf(root, nil)
	}
	return root, app
}
