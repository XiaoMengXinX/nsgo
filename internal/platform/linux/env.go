//go:build linux && !android

package linux

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/speechd"
)

// speakAvailable is Environment.Speak, read once: speech-dispatcher listens or is installed.
var speakAvailable = sync.OnceValue(speechd.Available)

const (
	gtkTextDirLTR = 1
	gtkTextDirRTL = 2
	// gtk-xft-dpi is in 1024ths of a point per inch.
	xftDPIUnit = 1024
)

// linuxProbed records which deferred capability groups have been probed at
// least once so subsequent environmentLazy snapshots include their values.
var linuxProbed atomic.Uint32

type linuxEnvProbe struct {
	appID string
}

func (p linuxEnvProbe) ProbeEnv(_ uint32, group driver.EnvLazy, env *driver.Environment) {
	if group&driver.EnvLazyDevice != 0 {
		env.DeviceName, env.DeviceModel = deviceIdentity()
		env.HardwareConcurrency = runtime.NumCPU()
		env.DeviceMemoryGB = physicalMemoryGB()
		linuxProbed.Or(uint32(driver.EnvLazyDevice))
	}
	if group&driver.EnvLazyScreenColor != 0 {
		probeScreenColorPortal(p.appID)
		env.ScreenColor = screenColorPortalReady.Load()
		linuxProbed.Or(uint32(driver.EnvLazyScreenColor))
	}
	if group&driver.EnvLazySpeech != 0 {
		env.Speak = speakAvailable()
		linuxProbed.Or(uint32(driver.EnvLazySpeech))
	}
	if group&driver.EnvLazyCamera != 0 {
		cam := scanCameraAvailable()
		env.Camera = cam
		env.ScanCode = cam
		linuxProbed.Or(uint32(driver.EnvLazyCamera))
	}
	if group&driver.EnvLazyAudio != 0 {
		ok := loadSound()
		env.Audio = ok
		env.AudioSchedule = ok
		env.AudioPlaybackControls = ok
		linuxProbed.Or(uint32(driver.EnvLazyAudio))
	}
	if group&driver.EnvLazyGPU != 0 {
		env.GPU = loadGPU()
		linuxProbed.Or(uint32(driver.EnvLazyGPU))
	}
	if group&driver.EnvLazyNotifications != 0 {
		caps := notifyCapabilities()
		env.ScheduledNotifications = true
		env.NotificationActions = caps["actions"]
		env.NotificationReply = caps["actions"] && caps["inline-reply"]
		env.NotificationSound = true
		env.NotificationIcon = true
		linuxProbed.Or(uint32(driver.EnvLazyNotifications))
	}
}

// environment reads what GTK and the session say about where the app runs,
// resolving all capabilities eagerly (used directly by unit tests).
func (w *window) environment() driver.Environment {
	return w.buildEnvironment(false)
}

// environmentLazy reads what GTK and the session say about where the app runs
// while deferring GStreamer, OpenGL/GLES, D-Bus portals/notifications and
// speech-dispatcher probes until the app first reads them.
func (w *window) environmentLazy() driver.Environment {
	return w.buildEnvironment(true)
}

func (w *window) buildEnvironment(lazy bool) driver.Environment {
	dark, reduce, contrast, dpi := false, false, false, int32(96*xftDPIUnit)
	theme := ""
	if settings := gtkSettingsGetDefault(); settings != 0 {
		if colorScheme() {
			dark = settingInt(settings, "gtk-interface-color-scheme") == schemeDark
		} else {
			dark = settingBool(settings, "gtk-application-prefer-dark-theme")
		}
		reduce = !settingBool(settings, "gtk-enable-animations")
		dpi = settingInt(settings, "gtk-xft-dpi")
		theme = settingString(settings, "gtk-theme-name")
		if colorScheme() {
			contrast = settingInt(settings, "gtk-interface-contrast") == contrastMore
		}
	}
	if strings.Contains(strings.ToLower(theme), "dark") || strings.Contains(strings.ToLower(os.Getenv("GTK_THEME")), "dark") {
		dark = true
	}
	if w.kind == driver.SurfaceTrayIcon {
		dark = trayBarDark(dark)
	}
	// GTK 4.20 and later have the session's contrast as a setting. Before it, GNOME's High Contrast is read where its schema is installed, and other desktops say it with a high-contrast theme.
	contrast = contrast || gnomeHighContrast()
	for _, name := range []string{theme, os.Getenv("GTK_THEME")} {
		name = strings.ToLower(name)
		if strings.Contains(name, "highcontrast") || strings.Contains(name, "high-contrast") {
			contrast = true
		}
	}
	scale := 1.0
	var gdkSurf uintptr
	if native := gtkWidgetGetNative(w.surface); native != 0 {
		gdkSurf = gtkNativeGetSurface(native)
	}
	if gdkSurf != 0 {
		scale = gdkSurfaceGetScale(gdkSurf)
	} else if f := gtkWidgetGetScaleFactor(w.surface); f > 0 {
		scale = float64(f)
	}
	if scale <= 0 {
		scale = 1
	}
	fontScale := float32(1)
	if dpi > 0 {
		fontScale = float32(float64(dpi) / float64(96*xftDPIUnit))
	}
	locale := sessionLocale()
	probed := driver.EnvLazy(linuxProbed.Load())
	var lazyMask driver.EnvLazy

	var deviceName, deviceModel string
	var hardwareConcurrency int
	var deviceMemoryGB float32
	if lazy && probed&driver.EnvLazyDevice == 0 {
		lazyMask |= driver.EnvLazyDevice
	} else {
		deviceName, deviceModel = deviceIdentity()
		hardwareConcurrency = runtime.NumCPU()
		deviceMemoryGB = physicalMemoryGB()
	}

	var screenColorOK bool
	if lazy && probed&driver.EnvLazyScreenColor == 0 {
		lazyMask |= driver.EnvLazyScreenColor
	} else {
		screenColorOK = w.screenColorAvailable()
	}

	var speakOK bool
	if lazy && probed&driver.EnvLazySpeech == 0 {
		lazyMask |= driver.EnvLazySpeech
	} else {
		speakOK = speakAvailable()
	}

	var camOK bool
	if lazy && probed&driver.EnvLazyCamera == 0 {
		lazyMask |= driver.EnvLazyCamera
	} else {
		camOK = scanCameraAvailable()
	}

	var soundOK bool
	if lazy && probed&driver.EnvLazyAudio == 0 {
		lazyMask |= driver.EnvLazyAudio
	} else {
		soundOK = loadSound()
	}

	var gpuOK bool
	if lazy && probed&driver.EnvLazyGPU == 0 {
		lazyMask |= driver.EnvLazyGPU
	} else {
		gpuOK = loadGPU()
	}

	var notifActions, notifReply bool
	if lazy && probed&driver.EnvLazyNotifications == 0 {
		lazyMask |= driver.EnvLazyNotifications
	} else {
		caps := notifyCapabilities()
		notifActions = caps["actions"]
		notifReply = caps["actions"] && caps["inline-reply"]
	}

	var frame driver.WindowFrame
	if w.win != 0 {
		var width, height int32
		if w.kind == driver.SurfacePanel {
			width, height = w.panelSize()
		} else {
			gtkWindowGetDefaultSize(w.win, &width, &height)
		}
		frame.Width, frame.Height = driver.Points(width), driver.Points(height)
		if position, ok := w.framePosition(); ok {
			frame.X, frame.Y, frame.Move = position.X, position.Y, true
		}
	}
	minimized := false
	if w.surface != 0 {
		if native := gtkWidgetGetNative(w.surface); native != 0 {
			if top := gtkNativeGetSurface(native); top != 0 {
				minimized = gdkToplevelGetState(top)&toplevelMinimized != 0
			}
		}
	}
	front, followed := frontmostApp()
	native := w.nativeWindow()
	caps := w.windowCapabilities()
	return driver.Environment{
		LaunchedAtLogin:         w.opts.LaunchedAtLogin,
		DeviceName:              deviceName,
		DeviceModel:             deviceModel,
		HardwareConcurrency:     hardwareConcurrency,
		DeviceMemoryGB:          deviceMemoryGB,
		Dark:                    dark,
		AccentColor:             systemAccentColor(),
		FontScale:               fontScale,
		ReduceMotion:            reduce,
		IncreaseContrast:        contrast,
		ScreenColor:             screenColorOK,
		RTL:                     systemDirection() == gtkTextDirRTL || rightToLeft(locale),
		PixelRatio:              float32(scale),
		Locale:                  locale,
		KeyCodeNames:            w.keyboardCodeNames(),
		LocaleSettings:          localeSettings(),
		Displays:                displays(),
		DisplayID:               w.currentDisplayID(),
		OS:                      driver.OSLinux,
		DisplayServer:           displayServer(),
		CanLockPointer:          w.canLockPointer(),
		CanRenderDrawings:       true,
		HasWebView:              true,
		HasIsolatedWebDataStore: true,
		WebViewCapabilities: driver.WebViewCapabilities{
			IsolatedDataStore:    true,
			FilterNavigation:     true,
			RestrictSubresources: true,
			HandleSchemes:        true,
			Proxy:                true,
		},
		CanSendInput:       w.canSendWebInput(),
		WebInputFeatures:   driver.WebInputFeaturesAll,
		OSVersion:          osVersion(),
		Idiom:              driver.IdiomDesktop,
		TitleBar:           w.titleBarArea(),
		Maximized:          w.win != 0 && gtkWindowIsMaximized(w.win) != 0,
		FullScreen:         w.chrome.fullScreen,
		CanFullScreen:      w.ownWindow(),
		Minimized:          minimized,
		WindowFrame:        frame,
		NativeWindow:       native,
		PortalParent:       w.portalParent(native),
		CanDockPanels:      caps.DockPanels,
		WindowCapabilities: caps,
		Lifecycle:          w.lifecycle(),
		LowPowerMode:       lowPowerMode(),
		Battery:            battery(),
		Speak:              speakOK,
		ScanCode:           camOK,
		Camera:             camOK,
		Gamepads:           true,
		ClipboardFiles:     true,
		Audio:              soundOK,
		DiscoverServices:   true,
		AudioSchedule:      soundOK,
		GPU:                gpuOK,

		AudioPlaybackControls: soundOK,
		CanQuickLook:          w.canQuickLook(),

		// org.freedesktop.Notifications has no schedule, so scheduled notifications are kept while the app runs.
		ScheduledNotifications: true,
		NotificationActions:    notifActions,
		NotificationReply:      notifReply,
		// Its sound-file and sound-name hints, which servers that play sounds follow.
		NotificationSound: true,
		// The image-data hint, which servers show in the place of the app's icon; the specification has no place for a large picture.
		NotificationIcon: true,

		// X11 positions windows and asks its window manager for stacking; a Wayland compositor chooses both for an ordinary toplevel.
		CanPlaceWindows:        w.canPlace(),
		CanSetWindowLevel:      w.canSetLevel(),
		CanSetWindowWorkspaces: w.canSetWorkspaces(),

		CanMakeWindowsTransparent: w.ownWindow() && displayComposites(),
		CanSkipTaskbar:            w.ownWindow() && skipTaskbarHint(),
		FrontmostApp:              front,

		// Frontmost app tracking requires EWMH _NET_ACTIVE_WINDOW on native X11 or zwlr_foreign_toplevel_manager_v1 v2+ on Wayland.
		CanReadFrontmostApp: followed,
		CanReadIdleTime:     canReadIdleTime(),
		CanWatchPointer:     canWatchPointer(),
		CanStartDrag:        w.surface != 0,
		CustomCursor:        true,
		HardwareKeyboard:    true,

		// A window or panel cleared of its background shows through only while the display composites (look.go), and a window material only on a composited own window (material.go).
		WindowTransparent: w.transparent && displayComposites(),
		WindowMaterial:    w.material,
		Lazy:              lazyMask,
	}
}

// displayServer reports which display server GDK draws on: "x11" (Xwayland included), "wayland", or "" when no display is open or GDK uses another backend.
func displayServer() string {
	if gdkDisplayGetDefault == nil || gTypeIsA == nil {
		return ""
	}
	return displayServerFor(gdkDisplayGetDefault(), gTypeIsA, gdkX11DisplayType, gdkWaylandDisplayType)
}

func displayServerFor(display uintptr, isA func(uintptr, uintptr) int32, x11Type, waylandType func() uintptr) string {
	if display == 0 || isA == nil {
		return ""
	}
	if x11Type != nil {
		if t := x11Type(); t != 0 && isA(display, t) != 0 {
			return "x11"
		}
	}
	if waylandType != nil {
		if t := waylandType(); t != 0 && isA(display, t) != 0 {
			return "wayland"
		}
	}
	return ""
}

// windowCapabilities reports what desktop windows and panels the app opens can do on this Linux session (X11 vs Wayland, compositing and layer-shell), known from startup even in the app's own hidden surface or a tray icon's; zero for a host-embedded view.
func (w *window) windowCapabilities() driver.WindowCapabilities {
	if w.embedded || gdkDisplayGetDefault() == 0 {
		return driver.WindowCapabilities{}
	}
	x11 := drawsOnX11()
	return driver.WindowCapabilities{
		Place:              x11 && bindX11Frames(),
		Level:              x11,
		Transparent:        displayComposites(),
		ExcludeFromCapture: false,
		SkipTaskbar:        skipTaskbarHint(),
		Workspaces:         desktopScreen() != 0,
		DockPanels:         w.canDockPanels(),
	}
}

// deviceIdentity returns the name GNOME's and KDE's settings show, machine-info's PRETTY_HOSTNAME or else the hostname, read on every environment refresh so a rename reaches the app, and the hardware's model.
func deviceIdentity() (name, model string) {
	if data, err := os.ReadFile("/etc/machine-info"); err == nil {
		name = prettyHostname(string(data))
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	return name, hardwareModel()
}

var physicalMemoryGB = sync.OnceValue(func() float32 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	return parseMemInfoGB(string(data))
})

// prettyHostname reads PRETTY_HOSTNAME from machine-info, an environment-like file whose values may be quoted as a shell quotes them.
func prettyHostname(machineInfo string) string {
	for line := range strings.Lines(machineInfo) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.TrimSpace(key) != "PRETTY_HOSTNAME" {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			quote := value[0]
			value = value[1 : len(value)-1]
			if quote == '"' {
				value = strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, `$`, "\\`", "`").Replace(value)
			}
		}
		return value
	}
	return ""
}

// hardwareModel is the firmware's product name, or a device tree's model on boards without DMI, such as a Raspberry Pi; empty when neither names one. It never changes while the app runs.
var (
	hardwareModelOnce sync.Once
	hardwareModelVal  string
)

func hardwareModel() string {
	hardwareModelOnce.Do(func() {
		hardwareModelVal = func() string {
			if data, err := os.ReadFile("/sys/devices/virtual/dmi/id/product_name"); err == nil {
				if model := firmwareModel(string(data)); model != "" {
					return model
				}
			}
			if data, err := os.ReadFile("/proc/device-tree/model"); err == nil {
				return firmwareModel(string(data))
			}
			return ""
		}()
	})
	return hardwareModelVal
}

// firmwareModel trims a firmware string and drops the placeholders board makers leave in it, which name no model.
func firmwareModel(s string) string {
	s = strings.TrimSpace(strings.TrimRight(s, "\x00"))
	switch strings.ToLower(s) {
	case "to be filled by o.e.m.", "system product name", "default string", "not applicable", "not specified", "none", "unknown", "0123456789":
		return ""
	}
	return s
}

// displays reads GDK's monitors in the same logical coordinate space as
// WindowFrame. GTK exposes no primary-monitor flag, so the first monitor is
// the primary one, matching GTK's ordering.
func displays() []driver.DisplayInfo {
	display := gdkDisplayGetDefault()
	if display == 0 {
		return nil
	}
	model := gdkDisplayGetMonitors(display)
	if model == 0 {
		return nil
	}
	watchDisplays(model)
	count := gListModelGetNItems(model)
	out := make([]driver.DisplayInfo, 0, count)
	for i := range count {
		monitor := gListModelGetItem(model, i)
		if monitor == 0 {
			continue
		}
		watchMonitor(monitor)
		var frame gdkMonitorRectangle
		gdkMonitorGetGeometry(monitor, &frame)
		// Wayland reports no work area, so there the whole monitor is the visible one.
		visible := frame
		if gdkX11MonitorGetWorkarea != nil && gTypeIsA(monitor, gdkX11MonitorGetType()) != 0 {
			gdkX11MonitorGetWorkarea(monitor, &visible)
		}
		// The fractional scale, as PixelRatio's: the scale factor is its ceiling.
		var scale float32
		if gdkMonitorGetScale != nil {
			scale = float32(gdkMonitorGetScale(monitor))
		} else {
			scale = float32(gdkMonitorGetScaleFactor(monitor))
		}
		if scale <= 0 {
			scale = 1
		}
		point := func(r gdkMonitorRectangle) driver.Bounds {
			return driver.Bounds{Origin: driver.Point{X: driver.Points(float32(r.X)), Y: driver.Points(float32(r.Y))}, Size: driver.Size{Width: driver.Points(float32(r.Width)), Height: driver.Points(float32(r.Height))}}
		}
		hdr := queryWaylandMonitorHDR(monitor)
		out = append(out, driver.DisplayInfo{
			ID: monitorDisplayID(monitor), Frame: point(frame), VisibleFrame: point(visible), Scale: scale, Main: i == 0,
			RefreshRate:   float64(max(0, gdkMonitorGetRefreshRate(monitor))) / 1000,
			HDR:           hdr.hdr,
			HDRSupported:  hdr.supported,
			HDRHeadroom:   hdr.headroom,
			SDRWhiteLevel: hdr.sdrWhiteLevel,
			MaxLuminance:  hdr.maxLuminance,
		})
		gObjectUnref(monitor)
	}
	return out
}

// The connector names the display across runs. Only a connected monitor
// keeps its object address as a fallback ID.
func monitorDisplayID(monitor uintptr) string {
	if connector := gdkMonitorGetConnector(monitor); connector != 0 {
		if id := goString(connector); id != "" {
			return id
		}
	}
	return fmt.Sprintf("%x", monitor)
}

func (w *window) currentDisplayID() string {
	var surface uintptr
	if !w.closing.Load() && w.surface != 0 && !(w.primary && w.opts.Hidden) && w.kind != driver.SurfaceTrayIcon {
		if native := gtkWidgetGetNative(w.surface); native != 0 {
			surface = gtkNativeGetSurface(native)
		}
	}
	w.watchMonitorSurface(surface)
	display := gdkDisplayGetDefault()
	if display == 0 || surface == 0 {
		return ""
	}
	if monitor := gdkDisplayGetMonitorAtSurface(display, surface); monitor != 0 {
		return monitorDisplayID(monitor)
	}
	return ""
}

// Keep the host surface alive until its handlers can be disconnected when the
// view closes or changes hosts.
func (w *window) watchMonitorSurface(surface uintptr) {
	if surface == w.monitorSurface {
		return
	}
	if w.monitorSurface != 0 {
		for _, id := range w.monitorHandlers {
			gSignalHandlerDisconnect(w.monitorSurface, id)
		}
		gObjectUnref(w.monitorSurface)
	}
	w.monitorSurface = surface
	w.monitorHandlers = [2]uint64{}
	if surface != 0 {
		gObjectRef(surface)
		w.monitorHandlers = [2]uint64{
			gSignalConnect(surface, "enter-monitor", cbCurrentDisplayChanged, w.handle),
			gSignalConnect(surface, "leave-monitor", cbCurrentDisplayChanged, w.handle),
		}
	}
}

func currentDisplayChangedCallback(_, _, data uintptr) {
	if w := windowOf(data); w != nil && !w.closing.Load() {
		w.updateEnvironment()
	}
}

var watchedDisplays uintptr

func watchDisplays(model uintptr) {
	if watchedDisplays == model {
		return
	}
	watchedDisplays = model
	gSignalConnect(model, "items-changed", cbDisplaysChanged, 0)
}

// watchMonitor rereads the displays when monitor moves, resizes or changes its scale, which GDK reports on the monitor rather than as a change to the model's items. The mark it leaves on the monitor goes with it.
func watchMonitor(monitor uintptr) {
	key := cstr("nsgo-displays-watched")
	if gObjectGetData(monitor, key) != 0 {
		return
	}
	gObjectSetData(monitor, key, 1)
	for _, signal := range []string{"notify::geometry", "notify::scale", "notify::scale-factor", "notify::refresh-rate", "invalidate"} {
		gSignalConnect(monitor, signal, cbDisplaysChanged, 0)
	}
}

func displaysChangedCallback(_, _, _, _ uintptr) {
	windowHandles.Range(func(_, value any) bool {
		if w := value.(*window); !w.closing.Load() {
			w.updateEnvironment()
		}
		return true
	})
}

// GdkToplevelState's flags that hide a window: minimized, and suspended
// (on another workspace or covered, where the compositor says).
const toplevelMinimized, toplevelSuspended = 1 << 0, 1 << 16

// lifecycle is whether the app is in use: in the background while the
// surface is unmapped or its window minimized or suspended, active while
// one of the app's windows has the focus.
func (w *window) lifecycle() driver.Lifecycle {
	if w.primary && w.opts.Hidden {
		return appLifecycle()
	}
	if w.surface == 0 || gtkWidgetGetMapped(w.surface) == 0 {
		return driver.LifecycleBackground
	}
	if native := gtkWidgetGetNative(w.surface); native != 0 {
		if top := gtkNativeGetSurface(native); top != 0 &&
			gdkToplevelGetState(top)&(toplevelMinimized|toplevelSuspended) != 0 {
			return driver.LifecycleBackground
		}
	}
	active := false
	windowHandles.Range(func(_, v any) bool {
		if other := v.(*window); !other.closing.Load() && windowActive(other.rootWindow()) {
			active = true
		}
		return !active
	})
	if active {
		return driver.LifecycleActive
	}
	return driver.LifecycleInactive
}

// appLifecycle is the lifecycle of the app's own surface, which shows in no window (Options.Hidden): its windows', active while one has the focus and in the background while none shows.
func appLifecycle() driver.Lifecycle {
	l := driver.LifecycleBackground
	windowHandles.Range(func(_, v any) bool {
		w := v.(*window)
		if w.closing.Load() || w.primary && w.opts.Hidden {
			return true
		}
		switch w.lifecycle() {
		case driver.LifecycleActive:
			l = driver.LifecycleActive
			return false
		case driver.LifecycleInactive:
			l = driver.LifecycleInactive
		}
		return true
	})
	return l
}

// updateAppSurface reads the environment of the app's own surface again as one of its windows shows, hides or goes.
func updateAppSurface() {
	windowHandles.Range(func(_, v any) bool {
		if w := v.(*window); w.primary && w.opts.Hidden && !w.closing.Load() {
			w.updateEnvironment()
		}
		return true
	})
}

// windowActive reports whether win is a shown window with the keyboard focus. GTK keeps a hidden window's is-active set until the window manager moves the focus, which may never happen, so a window that is not mapped is never active.
func windowActive(win uintptr) bool {
	return win != 0 && gtkWidgetGetMapped(win) != 0 && gtkWindowIsActive(win) != 0
}

// rootWindow is the GtkWindow the surface shows in, the host's for an
// embedded one; 0 while it is in none.
func (w *window) rootWindow() uintptr {
	if w.win != 0 {
		return w.win
	}
	if w.surface == 0 {
		return 0
	}
	return gtkWidgetGetRoot(w.surface)
}

// mappedCallback follows the surface's map and unmap, and on the first
// map its window's focus and its toplevel's state, which exist only once
// it is in a window.
func mappedCallback(widget, data uintptr) {
	w := windowOf(data)
	if w == nil || w.closing.Load() {
		return
	}
	if gtkWidgetGetMapped(w.surface) == 0 {
		w.clearWaylandParent()
	} else if w.watchedRoot == 0 {
		if root := w.rootWindow(); root != 0 {
			w.watchedRoot = root
			// The host's window may outlive this surface. GTK disconnects these broadcasts when either endpoint goes.
			gSignalConnectObj(root, cstr("notify::is-active"), cbActivity, w.surface, 0)
			if native := gtkWidgetGetNative(w.surface); native != 0 {
				if top := gtkNativeGetSurface(native); top != 0 {
					gSignalConnectObj(top, cstr("notify::state"), cbActivity, w.surface, 0)
				}
			}
		}
	}
	if gtkWidgetGetMapped(w.surface) != 0 && len(w.backdrops) > 0 && w.backdropClockHandler == 0 {
		w.attachBackdropClock()
	}
	if !w.canHoldPointer() {
		if rel, ok := linuxPointerRelease.Get(); ok {
			rel(w, true)
		}
	}
	w.syncOwnedVisibility()
	w.updateEnvironment()
	if !w.primary {
		updateAppSurface()
	}
}

// activityCallback reads every window's environment again as one's focus
// or toplevel state changes, the app being active while any is.
func activityCallback(object, pspec, data uintptr) {
	windowHandles.Range(func(_, v any) bool {
		if w := v.(*window); !w.closing.Load() {
			if lockedPointer.owner == w && !w.canHoldPointer() {
				if rel, ok := linuxPointerRelease.Get(); ok {
					rel(w, true)
				}
			}
			w.syncOwnedVisibility()
			active := windowActive(w.win)
			if active {
				w.focused = true
			} else if !windowActive(w.rootWindow()) {
				// Another window or app took the focus: a press beyond the
				// overlays shown past this window.
				w.pressBeyond()
			}
			// Keys and mouse buttons held come up in another window once this one is no longer active: an embedded surface's is the host's.
			if !windowActive(w.rootWindow()) {
				w.releaseKeys()
				if !hasActiveValueDrag() {
					w.releaseMouseButtons()
					w.cancelPan()
				}
				w.selectUp()
			}
			if w.kind == driver.SurfacePanel && w.hideOnBlur && w.visible && w.focused && !active {
				w.visible = false
				gtkWidgetSetVisible(w.win, 0)
				if w.engine != nil {
					w.engine.Dispatch(driver.Event{Kind: driver.EventWindowHidden})
				}
			}
			w.updateEnvironment()
		}
		return true
	})
}

// updateEnvironment reads the environment again and reports it when it
// changed.
func (w *window) updateEnvironment() {
	env := w.environmentLazy()
	w.devFrame.record(w, env)
	if w.engine != nil {
		w.reportFrameWindow(env)
	}
	defer w.followCaptionLook()
	if env.Equal(w.env) {
		return
	}
	redock := w.dock.Edge != driver.WindowPlaceDefault && w.visible && !slices.Equal(env.Displays, w.env.Displays)
	selectionLookChanged := env.AccentColor != w.env.AccentColor || env.Dark != w.env.Dark
	w.env = env
	if selectionLookChanged {
		for _, v := range w.selected {
			if !v.deleted && v.widget != 0 {
				gtkWidgetQueueDraw(v.widget)
			}
		}
		if w.embedded && w.scoped != driver.AppearanceSystem {
			shown := w.scoped
			w.scoped = driver.AppearanceSystem
			w.scopeAppearance(shown)
		}
	}
	if w.engine != nil {
		w.engine.SetEnvironment(env)
	}
	if redock {
		w.placeDockedPanel()
	}
}

func (w *window) reportFrameWindow(env driver.Environment) {
	root := w.rootWindow()
	visible := root != 0 && w.surface != 0 && w.kind != driver.SurfaceTrayIcon && gtkWidgetGetMapped(w.surface) != 0 &&
		env.Lifecycle != driver.LifecycleBackground
	w.engine.SetFrameWindow(visible, visible && windowActive(root))
}

// settingBool reads a gboolean property of settings.
func settingBool(settings uintptr, name string) bool {
	var v int32
	key := cstr(name)
	gObjectGet(settings, key, &v, uintptr(0))
	runtime.KeepAlive(key)
	return v != 0
}

// settingInt reads an int property of settings.
func settingInt(settings uintptr, name string) int32 {
	var v int32
	key := cstr(name)
	gObjectGet(settings, key, &v, uintptr(0))
	runtime.KeepAlive(key)
	return v
}

// settingString reads a string property of settings; the copy GTK makes
// is freed.
func settingString(settings uintptr, name string) string {
	var p uintptr
	key := cstr(name)
	gObjectGet(settings, key, &p, uintptr(0))
	runtime.KeepAlive(key)
	s := goString(p)
	if p != 0 {
		gFree(p)
	}
	return s
}

// settingsChangedCallback rereads the environment and the UI font after a GTK setting changed.
func settingsChangedCallback(settings, pspec, data uintptr) {
	if readUIFont() {
		uiFontChanged()
	}
	if w := windowOf(data); w != nil && !w.closing.Load() {
		w.updateEnvironment()
		w.refreshMaterial()
	}
}

// uiFontChanged has every app prepare text again in GTK's new UI font, reloads editors' resolved families and redraws canvases.
func uiFontChanged() {
	windowHandles.Range(func(_, v any) bool {
		w := v.(*window)
		if w.closing.Load() {
			return true
		}
		if w.engine != nil {
			w.engine.FontsChanged()
		}
		for _, cv := range w.views {
			if cv == nil {
				continue
			}
			// A system family, also one in a fallback list, was resolved to the old UI font in the editor's CSS. Only those editors reload: each provider is the display's, so reloading one restyles every widget. Unset families inherit GTK's own changing default.
			if cv.entry != 0 && namesUIFont(cv.input.Style.Font.Family) {
				w.styleEntry(cv)
			}
			if cv.drawing != nil && cv.widget != 0 {
				gtkWidgetQueueDraw(cv.widget)
			}
		}
		return true
	})
}

// windowStateCallback rereads the environment after the window is
// maximized, restored or made full screen, by the app or the window
// manager.
func windowStateCallback(window, pspec, data uintptr) {
	w := windowOf(data)
	if w == nil || w.closing.Load() {
		return
	}
	if fullScreen := gtkWindowIsFullscreen(w.win) != 0; fullScreen != w.chrome.fullScreen {
		w.chrome.fullScreen = fullScreen
		w.chrome.fullScreenRequest = nil
		w.showMenuBar()
	}
	w.updateEnvironment()
	w.updatePointerCursor()
}

// sessionLocale returns the user's locale as a BCP 47 tag, such as
// "en-US".
func sessionLocale() string {
	locale := ""
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(key); v != "" {
			locale = v
			break
		}
	}
	// Drop the encoding and modifier: "de_DE.UTF-8@euro" is "de-DE".
	if i := strings.IndexAny(locale, ".@"); i >= 0 {
		locale = locale[:i]
	}
	return strings.ReplaceAll(locale, "_", "-")
}

// localeSettings is what the session sets apart from the language: the
// region of LC_TIME's formats, LC_MEASUREMENT's system, and GNOME's
// clock-format over the hours.
func localeSettings() driver.LocaleSettings {
	region := func(category string) string {
		for _, key := range []string{"LC_ALL", category, "LANG"} {
			if v := os.Getenv(key); v != "" {
				v, _, _ = strings.Cut(v, ".")
				v, _, _ = strings.Cut(v, "@")
				if _, r, ok := strings.Cut(v, "_"); ok && len(r) == 2 {
					return strings.ToUpper(r)
				}
				return ""
			}
		}
		return ""
	}
	s := driver.LocaleSettings{Region: region("LC_TIME")}
	switch region("LC_MEASUREMENT") {
	case "":
	case "US", "LR", "MM":
		s.MeasurementSystem = "us"
	case "GB":
		s.MeasurementSystem = "uk"
	default:
		s.MeasurementSystem = "metric"
	}
	switch gnomeClockFormat() {
	case "24h":
		s.HourCycle = "h23"
	case "12h":
		s.HourCycle = "h12"
	}
	return s
}

var (
	gSettingsMu                     sync.Mutex
	gSettingsSchemaSourceGetDefault func() uintptr
	gSettingsSchemaSourceLookup     func(uintptr, *byte, int32) uintptr
	gSettingsSchemaHasKey           func(uintptr, *byte) int32
	gSettingsSchemaUnref            func(uintptr)
	gSettingsNew                    func(*byte) uintptr
	gSettingsGetString              func(uintptr, *byte) uintptr
	gSettingsGetBoolean             func(uintptr, *byte) int32
	gnomeSettingsReady              bool
	gnomeSettings                   uintptr
	gnomeHasAccentKey               bool
	gnomeA11yReady                  bool
	gnomeA11ySettings               uintptr
	gnomeWMLayoutReady              bool
	gnomeWMLayoutSettings           uintptr
)

// bindGSettings resolves GLib's optional GSettings functions once GIO is open.
func bindGSettings() {
	gSettingsMu.Lock()
	defer gSettingsMu.Unlock()
	if gioLib == 0 || gSettingsSchemaSourceGetDefault != nil {
		return
	}
	tryBindSyscall(&gSettingsSchemaSourceGetDefault, gioLib, "g_settings_schema_source_get_default")
	tryBindSyscall(&gSettingsSchemaSourceLookup, gioLib, "g_settings_schema_source_lookup")
	tryBindSyscall(&gSettingsSchemaHasKey, gioLib, "g_settings_schema_has_key")
	tryBindSyscall(&gSettingsSchemaUnref, gioLib, "g_settings_schema_unref")
	tryBindSyscall(&gSettingsNew, gioLib, "g_settings_new")
	tryBindSyscall(&gSettingsGetString, gioLib, "g_settings_get_string")
	tryBindSyscall(&gSettingsGetBoolean, gioLib, "g_settings_get_boolean")
}

// hasGSettingsSchema reports whether schema is installed in GLib's default schema source.
func hasGSettingsSchema(schema string) bool {
	bindGSettings()
	gSettingsMu.Lock()
	defer gSettingsMu.Unlock()
	if gSettingsSchemaSourceGetDefault == nil || gSettingsSchemaSourceLookup == nil {
		return false
	}
	src := gSettingsSchemaSourceGetDefault()
	if src == 0 {
		return false
	}
	found := gSettingsSchemaSourceLookup(src, cstr(schema), 1)
	if found == 0 {
		return false
	}
	if gSettingsSchemaUnref != nil {
		gSettingsSchemaUnref(found)
	}
	return true
}

// openGSettingsLocked opens schema when installed in GLib's default schema
// source, releasing the looked-up GSettingsSchema reference. Caller holds gSettingsMu.
func openGSettingsLocked(schema string) uintptr {
	if gSettingsSchemaSourceGetDefault == nil || gSettingsSchemaSourceLookup == nil || gSettingsNew == nil {
		return 0
	}
	src := gSettingsSchemaSourceGetDefault()
	if src == 0 {
		return 0
	}
	found := gSettingsSchemaSourceLookup(src, cstr(schema), 1)
	if found == 0 {
		return 0
	}
	if gSettingsSchemaUnref != nil {
		gSettingsSchemaUnref(found)
	}
	return gSettingsNew(cstr(schema))
}

// openGnomeInterfaceSettingsLocked opens org.gnome.desktop.interface once when
// installed and checks whether its schema defines accent-color (GNOME 47+) so
// older releases never abort when reading or watching it. Caller holds gSettingsMu.
func openGnomeInterfaceSettingsLocked() {
	if gnomeSettingsReady || gSettingsSchemaSourceGetDefault == nil || gSettingsSchemaSourceLookup == nil || gSettingsNew == nil {
		return
	}
	gnomeSettingsReady = true
	gnomeHasAccentKey = false
	src := gSettingsSchemaSourceGetDefault()
	if src == 0 {
		return
	}
	found := gSettingsSchemaSourceLookup(src, cstr("org.gnome.desktop.interface"), 1)
	if found == 0 {
		return
	}
	if gSettingsSchemaHasKey != nil {
		gnomeHasAccentKey = gSettingsSchemaHasKey(found, cstr("accent-color")) != 0
	}
	if gSettingsSchemaUnref != nil {
		gSettingsSchemaUnref(found)
	}
	gnomeSettings = gSettingsNew(cstr("org.gnome.desktop.interface"))
}

// gnomeClockFormat is GNOME's clock-format setting, "" where its schema
// is not installed.
func gnomeClockFormat() string {
	bindGSettings()
	gSettingsMu.Lock()
	openGnomeInterfaceSettingsLocked()
	settings := gnomeSettings
	getString := gSettingsGetString
	gSettingsMu.Unlock()
	if settings == 0 || getString == nil {
		return ""
	}
	p := getString(settings, cstr("clock-format"))
	s := goString(p)
	if p != 0 {
		gFree(p)
	}
	return s
}

// gnomeAccentColor reads GNOME 47+'s org.gnome.desktop.interface accent-color
// setting, returning 0 where the schema or key is absent or unknown.
func gnomeAccentColor() driver.Color {
	bindGSettings()
	gSettingsMu.Lock()
	openGnomeInterfaceSettingsLocked()
	settings := gnomeSettings
	hasKey := gnomeHasAccentKey
	getString := gSettingsGetString
	gSettingsMu.Unlock()
	if settings == 0 || !hasKey || getString == nil {
		return 0
	}
	p := getString(settings, cstr("accent-color"))
	s := goString(p)
	if p != 0 {
		gFree(p)
	}
	return gnomeNamedAccent(s)
}

func gnomeAccentSettingsForWatch() uintptr {
	gnomeAccentColor()
	gSettingsMu.Lock()
	settings := gnomeSettings
	hasKey := gnomeHasAccentKey
	gSettingsMu.Unlock()
	if !hasKey {
		return 0
	}
	return settings
}

// gnomeHighContrast reads GNOME's optional accessibility setting without linking to GSettings at build time. Other GTK desktops use their theme name, handled by environment.
func gnomeHighContrast() bool {
	bindGSettings()
	gSettingsMu.Lock()
	if !gnomeA11yReady && gSettingsSchemaSourceGetDefault != nil {
		gnomeA11yReady = true
		gnomeA11ySettings = openGSettingsLocked("org.gnome.desktop.a11y.interface")
	}
	settings := gnomeA11ySettings
	getBool := gSettingsGetBoolean
	gSettingsMu.Unlock()
	if settings == 0 || getBool == nil {
		return false
	}
	return getBool(settings, cstr("high-contrast")) != 0
}

func gnomeA11ySettingsForWatch() uintptr {
	gnomeHighContrast()
	gSettingsMu.Lock()
	settings := gnomeA11ySettings
	gSettingsMu.Unlock()
	return settings
}

// gnomeButtonLayout reads GNOME's org.gnome.desktop.wm.preferences button-layout
// setting as a fallback when GtkSettings:gtk-decoration-layout is empty.
func gnomeButtonLayout() string {
	bindGSettings()
	gSettingsMu.Lock()
	if !gnomeWMLayoutReady && gSettingsSchemaSourceGetDefault != nil {
		gnomeWMLayoutReady = true
		gnomeWMLayoutSettings = openGSettingsLocked("org.gnome.desktop.wm.preferences")
	}
	settings := gnomeWMLayoutSettings
	getString := gSettingsGetString
	gSettingsMu.Unlock()
	if settings == 0 || getString == nil {
		return ""
	}
	p := getString(settings, cstr("button-layout"))
	s := goString(p)
	if p != 0 {
		gFree(p)
	}
	return s
}

func gnomeWMLayoutSettingsForWatch() uintptr {
	gnomeButtonLayout()
	gSettingsMu.Lock()
	settings := gnomeWMLayoutSettings
	gSettingsMu.Unlock()
	return settings
}

// rightToLeft reports whether locale's language reads right to left.
func rightToLeft(locale string) bool {
	language, _, _ := strings.Cut(strings.ToLower(locale), "-")
	switch language {
	case "ar", "arc", "ckb", "dv", "fa", "he", "ks", "ku", "ps", "sd", "ug", "ur", "yi":
		return true
	}
	return false
}

// motionReduced uses a test's pinned preference for the renderer too; the system's environment is kept intact for future preference changes.
func (w *window) motionReduced() bool { return driver.Pinned(w.env, w.envPin).ReduceMotion }
