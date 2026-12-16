//go:build windows

package windows

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// withCOMProbe ensures the calling OS thread has a COM apartment for WinRT or
// Media Foundation capability probes without disturbing the UI thread's
// OleInitialize apartment.
func withCOMProbe(fn func()) {
	hr, _, _ := coInitializeEx.Call(0, coinitMultithreaded)
	if hr == 0 || hr == 1 {
		defer coUninitialize.Call()
	}
	fn()
}

var (
	winProbed       atomic.Uint32
	winCamMu        sync.Mutex
	winCamKnown     bool
	winCamAvailable bool
)

func cachedCameraAvailable() bool {
	winCamMu.Lock()
	if winCamKnown {
		v := winCamAvailable
		winCamMu.Unlock()
		return v
	}
	winCamMu.Unlock()
	v := scanCameraAvailable()
	winCamMu.Lock()
	winCamAvailable = v
	winCamKnown = true
	winCamMu.Unlock()
	return v
}

type winEnvProbe struct{}

func (winEnvProbe) ProbeEnv(_ uint32, group driver.EnvLazy, env *driver.Environment) {
	if group&driver.EnvLazyCamera != 0 {
		cam := cachedCameraAvailable()
		env.Camera = cam
		env.ScanCode = cam
		winProbed.Or(uint32(driver.EnvLazyCamera))
	}
	if group&driver.EnvLazySpeech != 0 {
		env.Speech = speechAvailable()
		env.Speak = speakAvailable()
		winProbed.Or(uint32(driver.EnvLazySpeech))
	}
	if group&driver.EnvLazyAudio != 0 {
		ok := audioAvailable()
		env.Audio = ok
		env.AudioPlaybackControls = ok
		winProbed.Or(uint32(driver.EnvLazyAudio))
	}
	if group&driver.EnvLazyMedia != 0 {
		env.NowPlaying = smtcAvailable()
		winProbed.Or(uint32(driver.EnvLazyMedia))
	}
	if group&driver.EnvLazyDiscovery != 0 {
		env.DiscoverServices = dnsAvailable()
		winProbed.Or(uint32(driver.EnvLazyDiscovery))
	}
	if group&driver.EnvLazyGPU != 0 {
		env.GPU = d3dCompile.Find() == nil
		winProbed.Or(uint32(driver.EnvLazyGPU))
	}
	if group&driver.EnvLazyDevice != 0 {
		env.DeviceName, env.DeviceModel = deviceIdentity()
		env.HardwareConcurrency = runtime.NumCPU()
		env.DeviceMemoryGB = physicalMemoryGB()
		winProbed.Or(uint32(driver.EnvLazyDevice))
	}
}

// displayPlacement is a monitor as monitorLayout lays it out: origin is its top left in points.
type displayPlacement struct {
	monitor uintptr
	info    monitorInfoEx
	scale   float64
	origin  driver.Point
	display driver.DisplayInfo
}

var (
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")
	shcore = syscall.NewLazyDLL("shcore.dll")

	systemParametersInfoW    = user32.NewProc("SystemParametersInfoW")
	getUserDefaultLocaleName = kernel32.NewProc("GetUserDefaultLocaleName")
	getLocaleInfoEx          = kernel32.NewProc("GetLocaleInfoEx")
	globalMemoryStatusEx     = kernel32.NewProc("GlobalMemoryStatusEx")
	dwmSetWindowAttribute    = dwmapi.NewProc("DwmSetWindowAttribute")
	enumDisplayMonitors      = user32.NewProc("EnumDisplayMonitors")
	getDpiForMonitor         = shcore.NewProc("GetDpiForMonitor")

	isWindowVisible          = user32.NewProc("IsWindowVisible")
	getForegroundWindow      = user32.NewProc("GetForegroundWindow")
	getWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
)

const (
	spiGetScreenReader        = 0x0046
	spiGetHighContrast        = 0x0042
	spiGetClientAreaAnimation = 0x1042
	spiGetWheelScrollLines    = 0x0068
	spiGetWheelScrollChars    = 0x006C
	localeIReadingLayout      = 0x0070
	localeIFirstDayOfWeek     = 0x100C // 0 Monday to 6 Sunday
	localeSTimeFormat         = 0x1003
	localeIMeasure            = 0x000D // 0 metric, 1 U.S.
	localeReturnNumber        = 0x20000000
	localeNameMaxLength       = 85
	hcfHighContrastOn         = 0x00000001

	dwmwaUseImmersiveDarkMode    = 20
	dwmwaUseImmersiveDarkModeOld = 19 // before Windows 10 20H1
)

type monitorInfoEx struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
	Device  [32]uint16
}

type highContrast struct {
	Size          uint32
	Flags         uint32
	DefaultScheme *uint16
}

// environment reads what Windows says about where the app runs, resolving all
// capabilities eagerly (used directly by unit tests).
func (w *window) environment() driver.Environment {
	return w.buildEnvironment(false)
}

// environmentLazy reads what Windows says about where the app runs while
// deferring expensive COM, WinRT, Media Foundation, XAudio2, D3DCompile and
// DNS-SD probes until the app first reads them.
func (w *window) environmentLazy() driver.Environment {
	return w.buildEnvironment(true)
}

func (w *window) buildEnvironment(lazy bool) driver.Environment {
	readWheelSettings()
	locale := userLocale()
	displays, displayID := w.displays()
	probed := driver.EnvLazy(winProbed.Load())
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

	var speechOK, speakOK bool
	if lazy && probed&driver.EnvLazySpeech == 0 {
		lazyMask |= driver.EnvLazySpeech
	} else {
		speechOK = speechAvailable()
		speakOK = speakAvailable()
	}

	var camOK bool
	if lazy && probed&driver.EnvLazyCamera == 0 {
		lazyMask |= driver.EnvLazyCamera
	} else if lazy {
		camOK = cachedCameraAvailable()
	} else {
		camOK = scanCameraAvailable()
	}

	var audioOK bool
	if lazy && probed&driver.EnvLazyAudio == 0 {
		lazyMask |= driver.EnvLazyAudio
	} else {
		audioOK = audioAvailable()
	}

	var nowPlayingOK bool
	if lazy && probed&driver.EnvLazyMedia == 0 {
		lazyMask |= driver.EnvLazyMedia
	} else {
		nowPlayingOK = smtcAvailable()
	}

	var gpuOK bool
	if lazy && mainGfx != nil && probed&driver.EnvLazyGPU == 0 {
		lazyMask |= driver.EnvLazyGPU
	} else if lazy && mainGfx != nil {
		gpuOK = d3dCompile.Find() == nil
	} else {
		gpuOK = gpuAvailable()
	}

	var dnsOK bool
	if lazy && probed&driver.EnvLazyDiscovery == 0 {
		lazyMask |= driver.EnvLazyDiscovery
	} else {
		dnsOK = dnsAvailable()
	}

	return driver.Environment{
		LaunchedAtLogin:         w.opts.LaunchedAtLogin,
		DeviceName:              deviceName,
		DeviceModel:             deviceModel,
		HardwareConcurrency:     hardwareConcurrency,
		DeviceMemoryGB:          deviceMemoryGB,
		Dark:                    windowsThemeDark(w.kind, regDWORD),
		AccentColor:             systemAccentColor(),
		FontScale:               float32(regDWORD(`Software\Microsoft\Accessibility`, "TextScaleFactor", 100)) / 100,
		ReduceMotion:            !systemFlag(spiGetClientAreaAnimation, true),
		IncreaseContrast:        highContrastEnabled(),
		ScreenReader:            systemFlag(spiGetScreenReader, false),
		MonoAudio:               regDWORD(`Software\Microsoft\Multimedia\Audio`, "AccessibilityMonoMixState", 0) != 0,
		ScreenColor:             true,
		RTL:                     rightToLeft(locale),
		PixelRatio:              float32(w.scale),
		Locale:                  locale,
		LocaleSettings:          localeSettings(),
		KeyCodeNames:            w.keyboardCodeNames(),
		Displays:                displays,
		DisplayID:               displayID,
		OS:                      driver.OSWindows,
		HasWebView:              true,
		HasIsolatedWebDataStore: true,
		WebViewCapabilities: driver.WebViewCapabilities{
			IsolatedDataStore:    true,
			FilterNavigation:     true,
			RestrictSubresources: true,
			HandleSchemes:        true,
			Proxy:                true,
		},
		CanSendInput:          true,
		WebInputFeatures:      driver.WebInputFeaturesAll,
		CanLockPointer:        true,
		CanRenderDrawings:     true,
		WideColor:             displayWideColor(displays, displayID),
		OSVersion:             osVersion(),
		Idiom:                 driver.IdiomDesktop,
		TitleBar:              w.titleBarArea(),
		WindowMaterial:        w.material,
		Maximized:             w.zoomed() || w.maximizeFirst && !w.chrome.fullScreen,
		FullScreen:            w.chrome.fullScreen,
		CanFullScreen:         w.kind == driver.SurfaceWindow && !w.embedded && !(w.primary && w.opts.Hidden),
		Minimized:             w.minimized(),
		WindowFrame:           w.windowFrame(),
		NativeWindow:          w.nativeWindow(),
		CanDockPanels:         !w.embedded,
		WindowCapabilities:    w.windowCapabilities(),
		Lifecycle:             w.lifecycle(),
		LowPowerMode:          lowPowerMode(),
		Battery:               battery(),
		Speech:                speechOK,
		Speak:                 speakOK,
		ScanCode:              camOK,
		Camera:                camOK,
		Gamepads:              true,
		Audio:                 audioOK,
		AudioPlaybackControls: audioOK,
		NowPlaying:            nowPlayingOK,
		FrontmostApp:          frontmostApp(),
		GPU:                   gpuOK,
		DiscoverServices:      dnsOK,
		ClipboardItems:        true,
		ClipboardFiles:        true,

		// Only a window opened transparent has the composition that shows what is behind it (look.go); a transparent panel's is its own.
		CanMakeWindowsTransparent: w.canTransparent && !w.embedded && w.kind == driver.SurfaceWindow,
		CanSkipTaskbar:            w.kind == driver.SurfaceWindow && !w.embedded && !(w.primary && w.opts.Hidden),
		CanExcludeFromCapture:     w.canExcludeFromCapture(),

		// The foreground window says which app is in front to every app.
		CanReadFrontmostApp: true,
		CanReadIdleTime:     true,
		CanWatchPointer:     true,
		CanStartDrag:        w.hwnd != 0,
		CustomCursor:        true,
		HardwareKeyboard:    true,

		// The toast notifier's schedule, with daily and weekly repeats chained while the app runs and rearmed on launch.
		ScheduledNotifications: true,
		// A toast's buttons and text inputs.
		NotificationActions: true,
		NotificationReply:   true,
		// A toast's ms-winsoundevent sounds, and in an MSIX package its files.
		NotificationSound: true,
		// A toast's app logo, and its inline picture.
		NotificationIcon:  true,
		NotificationImage: true,

		// An embedding host owns its window, and the app's own surface and a tray icon's show in none, as on macOS.
		CanQuickLook:      w.showsOwnWindow(),
		CanSetWindowLevel: w.showsOwnWindow(),
		CanPlaceWindows:   w.showsOwnWindow(),

		// A window or a panel opened transparent with DirectComposition draws nothing of its own until SetWindowTransparent frames the window (look.go).
		WindowTransparent: w.transparent,
		Lazy:              lazyMask,
	}
}

// deviceIdentity returns the device name Settings' About page shows, the computer's physical DNS host name as os.Hostname reads it, and the firmware's product name. Either may be unavailable on a restricted host.
func deviceIdentity() (name, model string) {
	name, _ = os.Hostname()
	return name, hardwareModel()
}

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

var physicalMemoryGB = sync.OnceValue(func() float32 {
	var st memoryStatusEx
	st.Length = uint32(unsafe.Sizeof(st))
	if r, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st))); r == 0 || st.TotalPhys == 0 {
		return 0
	}
	return float32(float64(st.TotalPhys) / (1024 * 1024 * 1024))
})

// hardwareModel is the firmware's product name, empty when the board maker left a placeholder there. It never changes while the app runs.
var (
	hardwareModelOnce sync.Once
	hardwareModelVal  string
)

func hardwareModel() string {
	hardwareModelOnce.Do(func() {
		hardwareModelVal = func() string {
			return firmwareModel(regString(syscall.HKEY_LOCAL_MACHINE, 0, `HARDWARE\DESCRIPTION\System\BIOS`, "SystemProductName"))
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

func highContrastEnabled() bool {
	hc := highContrast{Size: uint32(unsafe.Sizeof(highContrast{}))}
	r, _, _ := systemParametersInfoW.Call(spiGetHighContrast, uintptr(hc.Size), uintptr(unsafe.Pointer(&hc)), 0)
	return r != 0 && hc.Flags&hcfHighContrastOn != 0
}

// displays reads the monitors in the virtual desktop, in the points monitorLayout lays them out in, as WindowFrame uses.
func (w *window) displays() ([]driver.DisplayInfo, string) {
	placements := monitorLayout()
	hdrByDevice := queryDisplayHDR()
	out := make([]driver.DisplayInfo, 0, len(placements))
	current := w.currentMonitor()
	currentID := ""
	for _, placement := range placements {
		display := placement.display
		display.RefreshRate, display.MaxRefreshRate = displayRates(placement.info.Device)
		if info, ok := hdrByDevice[syscall.UTF16ToString(placement.info.Device[:])]; ok {
			display.HDR = info.hdr
			display.HDRSupported = info.supported
			display.HDRHeadroom = info.headroom
			display.SDRWhiteLevel = info.sdrWhiteLevel
			display.MaxLuminance = info.maxLuminance
		}
		if placement.monitor == current {
			currentID = display.ID
		}
		out = append(out, display)
	}
	return out, currentID
}

// currentMonitor follows the surface's top-level window, including a host's.
func (w *window) currentMonitor() uintptr {
	if hwnd := w.owner(); hwnd != 0 && !(w.primary && w.opts.Hidden) && w.kind != driver.SurfaceTrayIcon {
		monitor, _, _ := monitorFromWindow.Call(hwnd, monitorDefaultNear)
		return monitor
	}
	return 0
}

func (w *window) currentDisplayID() string {
	info := monitorInfoEx{Size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
	if monitor := w.currentMonitor(); monitor != 0 {
		if ok, _, _ := getMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info))); ok != 0 {
			return monitorDisplayID(monitor, info.Device)
		}
	}
	return ""
}

// monitorLayout reads the monitors, in physical pixels, with their DPI, and lays them out in points (layoutMonitors).
func monitorLayout() []displayPlacement {
	monitorsFound.mu.Lock()
	monitorsFound.all = nil
	enumDisplayMonitors.Call(0, 0, monitorFound, 0)
	all := monitorsFound.all
	monitorsFound.all = nil
	monitorsFound.mu.Unlock()
	scales := make([]float64, len(all))
	for i, item := range all {
		scales[i] = 1
		var dpi, dpiY uint32
		if r, _, _ := getDpiForMonitor.Call(item.monitor, 0, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&dpiY))); r == 0 && dpi > 0 {
			scales[i] = float64(dpi) / 96
		}
	}
	return layoutMonitors(all, scales)
}

// layoutMonitors gives each monitor its place in one point space. A monitor's top left is its pixel offset from the primary monitor's top left divided by the smallest scale of all monitors, and within a monitor a point is that monitor's own scale's. Monitors never overlap in pixels, and no monitor's scale is below the smallest, so their frames never overlap in points either, and at one shared scale they tile as their pixels do. Dividing every offset by its own monitor's scale would not: a 200% monitor right of a 100% one would start halfway across it.
func layoutMonitors(all []foundMonitor, scales []float64) []displayPlacement {
	if len(all) == 0 {
		return nil
	}
	primary := 0
	for i := range all {
		if all[i].info.Flags&1 != 0 {
			primary = i
			break
		}
	}
	base := all[primary].info.Monitor
	least := scales[0]
	for _, scale := range scales {
		least = min(least, scale)
	}
	out := make([]displayPlacement, 0, len(all))
	for i, item := range all {
		p := displayPlacement{monitor: item.monitor, info: item.info, scale: scales[i]}
		p.origin = driver.Point{X: driver.Points(float64(item.info.Monitor.Left-base.Left) / least), Y: driver.Points(float64(item.info.Monitor.Top-base.Top) / least)}
		bounds := func(r rect) driver.Bounds {
			return driver.Bounds{Origin: p.point(r.Left, r.Top), Size: driver.Size{Width: driver.Points(float64(r.Right-r.Left) / p.scale), Height: driver.Points(float64(r.Bottom-r.Top) / p.scale)}}
		}
		p.display = driver.DisplayInfo{ID: monitorDisplayID(item.monitor, item.info.Device), Frame: bounds(item.info.Monitor), VisibleFrame: bounds(item.info.Work), Scale: float32(p.scale), Main: item.info.Flags&1 != 0}
		out = append(out, p)
	}
	return out
}

func monitorDisplayID(monitor uintptr, device [32]uint16) string {
	if id := syscall.UTF16ToString(device[:]); id != "" {
		return id
	}
	return fmt.Sprintf("%x", monitor)
}

// point converts a virtual desktop pixel position to points through the monitor.
func (p displayPlacement) point(x, y int32) driver.Point {
	return driver.Point{X: p.origin.X + driver.Points(float64(x-p.info.Monitor.Left)/p.scale), Y: p.origin.Y + driver.Points(float64(y-p.info.Monitor.Top)/p.scale)}
}

// pixel converts a position in points to the virtual desktop's pixels through the monitor, as point's inverse.
func (p displayPlacement) pixel(x, y driver.Points) (int32, int32) {
	return p.info.Monitor.Left + int32(math.Round(float64(x-p.origin.X)*p.scale)), p.info.Monitor.Top + int32(math.Round(float64(y-p.origin.Y)*p.scale))
}

// px converts a length in points to the monitor's pixels.
func (p displayPlacement) px(v driver.Points) int32 { return int32(math.Round(float64(v) * p.scale)) }

// monitorsFound collects what EnumDisplayMonitors reports, through the one callback monitorFound: Go makes at most about 2000 callbacks in a process, and windows read the layout on every move.
var monitorsFound struct {
	mu  sync.Mutex
	all []foundMonitor
}

type foundMonitor struct {
	monitor uintptr
	info    monitorInfoEx
}

var monitorFound = syscall.NewCallback(func(monitor, _, _, _ uintptr) uintptr {
	var info monitorInfoEx
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info))); ok != 0 {
		monitorsFound.all = append(monitorsFound.all, foundMonitor{monitor: monitor, info: info})
	}
	return 1
})

func displayContains(d driver.Bounds, p driver.Point) bool {
	return p.X >= d.Origin.X && p.X < d.Origin.X+d.Size.Width && p.Y >= d.Origin.Y && p.Y < d.Origin.Y+d.Size.Height
}

// placementForFrame chooses the monitor that owns the frame's center. A frame copied from Env.Displays therefore uses that display's scale when it is passed back to SetWindowFrame, even before the window has moved there.
func placementForFrame(f driver.WindowFrame) (displayPlacement, bool) {
	return choosePlacement(monitorLayout(), f)
}

// choosePlacement is placementForFrame on placements: the one whose frame holds f's center, which layoutMonitors keeps to at most one, or else the nearest.
func choosePlacement(placements []displayPlacement, f driver.WindowFrame) (displayPlacement, bool) {
	p := driver.Point{X: f.X + f.Width/2, Y: f.Y + f.Height/2}
	for _, placement := range placements {
		if displayContains(placement.display.Frame, p) {
			return placement, true
		}
	}
	if len(placements) == 0 {
		return displayPlacement{}, false
	}
	// If a frame is outside every display, keep the nearest monitor's scale.
	best, distance := placements[0], math.Inf(1)
	for _, placement := range placements {
		dx := max(max(float64(placement.display.Frame.Origin.X-p.X), float64(p.X-(placement.display.Frame.Origin.X+placement.display.Frame.Size.Width))), 0)
		dy := max(max(float64(placement.display.Frame.Origin.Y-p.Y), float64(p.Y-(placement.display.Frame.Origin.Y+placement.display.Frame.Size.Height))), 0)
		if d := dx*dx + dy*dy; d < distance {
			best, distance = placement, d
		}
	}
	return best, true
}

// appActive is whether the app is the active one, as the last
// WM_ACTIVATEAPP said, which Windows sends per thread; before the first,
// whether the foreground window is the process's.
var (
	appActiveOnce sync.Once
	appActiveVal  *bool
)

func appActive() *bool {
	appActiveOnce.Do(func() {
		appActiveVal = func() *bool {
			active := false
			if fg, _, _ := getForegroundWindow.Call(); fg != 0 {
				var pid uint32
				getWindowThreadProcessID.Call(fg, uintptr(unsafe.Pointer(&pid)))
				active = pid == uint32(syscall.Getpid())
			}
			return &active
		}()
	})
	return appActiveVal
}

// lifecycle is whether the app is in use: in the background while the window, an embedded view's root window, is minimized or hidden, active while the app is the active one. The app's own surface, the hidden root window nsgo.Run(App) runs on, takes the lifecycle of the windows and panels it opened, as on macOS and Linux: in the background only while none of them shows.
func (w *window) lifecycle() driver.Lifecycle {
	l := w.windowLifecycle()
	if w.primary && w.opts.Hidden {
		for _, other := range windows {
			if other.hostWindow == w && other.kind != driver.SurfaceTrayIcon && other.hwnd != 0 && !other.destroying {
				l = min(l, other.windowLifecycle())
			}
		}
	}
	return l
}

// updateAppSurface reads the environment of the app's own surface again after one of the windows it opened changed or went, as its lifecycle follows theirs.
func (w *window) updateAppSurface() {
	if h := w.hostWindow; h != nil && h != w && h.primary && h.opts.Hidden && h.engine != nil && h.hwnd != 0 && !h.destroying && !h.destroyed {
		h.updateEnvironment()
	}
}

// minimized reports whether the window, or an embedded view's ancestor root window, is minimized.
func (w *window) minimized() bool {
	if w.embedded {
		if state, ok := embeddedRoots.stateOf(w); ok {
			return state.minimized
		}
		root := w.embeddedAncestorRoot()
		return root != 0 && isIconicWindow(root)
	}
	return isIconicWindow(w.hwnd)
}

// windowLifecycle is the lifecycle of the window itself, an embedded view's root window's.
func (w *window) windowLifecycle() driver.Lifecycle {
	if w.embedded {
		if state, ok := embeddedRoots.stateOf(w); ok {
			return state.lifecycle()
		}
		return readEmbeddedRootState(w.embeddedAncestorRoot()).lifecycle()
	}
	root := w.owner()
	if visible, _, _ := isWindowVisible.Call(root); visible == 0 || isIconicWindow(root) {
		return driver.LifecycleBackground
	}
	if *appActive() {
		return driver.LifecycleActive
	}
	return driver.LifecycleInactive
}

// updateEnvironment reads the environment again, after Windows broadcast
// a settings change, and reports it when it changed.
func (w *window) updateEnvironment() {
	env := w.environmentLazy()
	w.reportFrameWindow()
	if env.Equal(w.env) {
		return
	}
	w.devFrame.changed(w)
	dark := w.shownDark()
	accentChanged := env.AccentColor != w.env.AccentColor
	redock := w.dock.Edge != driver.WindowPlaceDefault && w.visible && !slices.Equal(env.Displays, w.env.Displays)
	w.env = env
	if accentChanged {
		for _, v := range w.selected {
			if !v.deleted && v.selEnd > v.selStart {
				w.redrawView(v)
			}
		}
	}
	if w.shownDark() != dark {
		w.applyCaption()
		w.refreshMaterial()
		if w.chrome.bar != 0 && menuHasTemplateIcon(w.chrome.menu) {
			w.showMenuBar()
		}
	}
	w.engine.SetEnvironment(env)
	w.updateAppSurface()
	if redock {
		w.placeDockedPanel()
	}
}

func (w *window) reportFrameWindow() {
	if w.engine == nil || w.hwnd == 0 {
		return
	}
	foreground, _, _ := getForegroundWindow.Call()
	visible := w.kind != driver.SurfaceTrayIcon && w.windowLifecycle() != driver.LifecycleBackground
	w.engine.SetFrameWindow(visible, visible && foreground == w.owner())
}

// blendsCaption reports whether the default title bar takes the color along the top of the content: the core knows one, and DWM draws the caption of a framed window of the app's own, with no backdrop material showing through it.
func (w *window) blendsCaption() bool {
	return w.chrome.titleBar == driver.TitleBarDefault && w.chrome.background&0xff == 0xff && !w.transparent && !w.embedded &&
		w.kind == driver.SurfaceWindow && w.material == driver.WindowMaterialNone
}

// applyCaption has DWM draw the title bar as captionLookFor says: blending with the content in its color on Windows 11, and on Windows 10, which has no caption colors, in the dark mode that color reads in; else the system's in the window's appearance.
func (w *window) applyCaption() {
	if dwmSetWindowAttribute.Find() != nil {
		return
	}
	l := captionLookFor(w.blendsCaption(), w.chrome.background, w.shownDark())
	on := int32(boolArg(l.dark))
	if r, _, _ := dwmSetWindowAttribute.Call(w.hwnd, dwmwaUseImmersiveDarkMode, uintptr(unsafe.Pointer(&on)), 4); r != 0 {
		dwmSetWindowAttribute.Call(w.hwnd, dwmwaUseImmersiveDarkModeOld, uintptr(unsafe.Pointer(&on)), 4)
	}
	// Each fails quietly before Windows 11.
	dwmSetWindowAttribute.Call(w.hwnd, dwmwaCaptionColor, uintptr(unsafe.Pointer(&l.caption)), 4)
	dwmSetWindowAttribute.Call(w.hwnd, dwmwaTextColor, uintptr(unsafe.Pointer(&l.text)), 4)
}

// systemAccentColor reads the user's Windows accent color from the registry,
// returning 0 when neither AccentColorMenu nor DWM\AccentColor is present.
func systemAccentColor() driver.Color {
	if abgr, ok := regDWORDOK(`Software\Microsoft\Windows\CurrentVersion\Explorer\Accent`, "AccentColorMenu"); ok {
		return windowsAccentFromABGR(abgr)
	}
	if abgr, ok := regDWORDOK(`Software\Microsoft\Windows\DWM`, "AccentColor"); ok {
		return windowsAccentFromABGR(abgr)
	}
	return 0
}

// regDWORDOK reads a DWORD under HKEY_CURRENT_USER and reports whether it existed.
func regDWORDOK(path, name string) (uint32, bool) {
	return regDWORDInOK(syscall.HKEY_CURRENT_USER, path, name)
}

// regDWORDInOK reads a DWORD under root and reports whether it existed.
func regDWORDInOK(root syscall.Handle, path, name string) (uint32, bool) {
	var key syscall.Handle
	if syscall.RegOpenKeyEx(root, wide(path), 0, syscall.KEY_READ, &key) != nil {
		return 0, false
	}
	defer syscall.RegCloseKey(key)
	var value, kind uint32
	size := uint32(unsafe.Sizeof(value))
	if syscall.RegQueryValueEx(key, wide(name), nil, &kind, (*byte)(unsafe.Pointer(&value)), &size) != nil ||
		kind != syscall.REG_DWORD {
		return 0, false
	}
	return value, true
}

// regDWORD reads a DWORD under HKEY_CURRENT_USER, or returns fallback.
func regDWORD(path, name string, fallback uint32) uint32 {
	return regDWORDIn(syscall.HKEY_CURRENT_USER, path, name, fallback)
}

// regDWORDIn reads a DWORD under root, or returns fallback.
func regDWORDIn(root syscall.Handle, path, name string, fallback uint32) uint32 {
	if v, ok := regDWORDInOK(root, path, name); ok {
		return v
	}
	return fallback
}

// systemFlag reads a BOOL system parameter, or returns fallback.
func systemFlag(action uintptr, fallback bool) bool {
	var on int32
	if r, _, _ := systemParametersInfoW.Call(action, 0, uintptr(unsafe.Pointer(&on)), 0); r == 0 {
		return fallback
	}
	return on != 0
}

// readWheelSettings reads how far the user set a wheel's notch and tilt
// to scroll, keeping the last reading where the system gives none.
func readWheelSettings() {
	for _, s := range []struct {
		action uintptr
		to     *atomic.Uint32
	}{{spiGetWheelScrollLines, &wheelLines}, {spiGetWheelScrollChars, &wheelChars}} {
		var n uint32
		if r, _, _ := systemParametersInfoW.Call(s.action, 0, uintptr(unsafe.Pointer(&n)), 0); r != 0 {
			s.to.Store(n)
		}
	}
}

// userLocale returns the user's locale as a BCP 47 tag, such as "en-US".
func userLocale() string {
	var buf [localeNameMaxLength]uint16
	if n, _, _ := getUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n == 0 {
		return ""
	}
	// An alternate sort order follows an underscore, as in "de-DE_phoneb".
	name, _, _ := strings.Cut(syscall.UTF16ToString(buf[:]), "_")
	return name
}

// localeSettings reads the regional format with the user's changes:
// the first day of the week, the time format's hour letter and the
// measurement system.
func localeSettings() driver.LocaleSettings {
	var s driver.LocaleSettings
	number := func(kind uintptr) (uint32, bool) {
		var v uint32
		r, _, _ := getLocaleInfoEx.Call(0, kind|localeReturnNumber, uintptr(unsafe.Pointer(&v)), unsafe.Sizeof(v)/2)
		return v, r != 0
	}
	if first, ok := number(localeIFirstDayOfWeek); ok && first <= 6 {
		s.FirstDayOfWeek = int(first) + 1
	}
	var buf [80]uint16
	if r, _, _ := getLocaleInfoEx.Call(0, localeSTimeFormat, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r != 0 {
		// The hours' letter, outside quoted text.
		quoted := false
		for _, c := range syscall.UTF16ToString(buf[:]) {
			if c == '\'' {
				quoted = !quoted
				continue
			}
			if c == 'H' && !quoted {
				s.HourCycle = "h23"
				break
			}
			if c == 'h' && !quoted {
				s.HourCycle = "h12"
				break
			}
		}
	}
	if m, ok := number(localeIMeasure); ok {
		s.MeasurementSystem = map[uint32]string{0: "metric", 1: "us"}[m]
	}
	return s
}

// rightToLeft reports whether locale's script reads right to left.
func rightToLeft(locale string) bool {
	var layout uint32 // 0 left to right, 1 right to left, 2 and 3 vertical
	r, _, _ := getLocaleInfoEx.Call(uintptr(unsafe.Pointer(wide(locale))), localeIReadingLayout|localeReturnNumber,
		uintptr(unsafe.Pointer(&layout)), unsafe.Sizeof(layout)/2) // in UTF-16 units
	return r != 0 && layout == 1
}

// showsOwnWindow reports whether the surface shows in a top-level window of its own, which SetWindowLevel and SetWindowFrame reach: not a view a host embeds, the app's own surface (Options.Hidden), or a tray icon's.
func (w *window) showsOwnWindow() bool {
	return !w.embedded && !(w.primary && w.opts.Hidden) && w.kind != driver.SurfaceTrayIcon
}

// windowCapabilities reports what desktop windows and panels the app opens can do on this Windows session, known from startup even in the app's own hidden surface or a tray icon's; zero for a host-embedded view.
func (w *window) windowCapabilities() driver.WindowCapabilities {
	if w.embedded {
		return driver.WindowCapabilities{}
	}
	return driver.WindowCapabilities{
		Place:              true,
		Level:              true,
		Transparent:        compositionAvailable(),
		ExcludeFromCapture: canExcludeFromCapturePlatform(),
		SkipTaskbar:        true,
		Workspaces:         false,
		DockPanels:         true,
	}
}

// desktopPointForPixel converts a virtual-desktop physical pixel coordinate
// through the display that contains it into the point space shared by
// Env.Displays, WindowFrame and cursorPoint.
func desktopPointForPixel(x, y int32) (driver.Point, bool) {
	bounds := rect{Left: x, Right: x + 1, Top: y, Bottom: y + 1}
	monitor, _, _ := monitorFromRect.Call(uintptr(unsafe.Pointer(&bounds)), monitorDefaultNear)
	for _, p := range monitorLayout() {
		if p.monitor == monitor {
			return p.point(x, y), true
		}
	}
	return driver.Point{}, false
}

// cursorPoint converts the native cursor pixels through the display that
// contains them, rather than through the app window's current DPI.
func cursorPoint() (driver.Point, bool) {
	var at point
	if ok, _, _ := getCursorPos.Call(uintptr(unsafe.Pointer(&at))); ok == 0 {
		return driver.Point{}, false
	}
	return desktopPointForPixel(at.X, at.Y)
}

// motionReduced uses a test's pinned preference for the renderer too; the system's environment is kept intact for future preference changes.
func (w *window) motionReduced() bool { return driver.Pinned(w.env, w.envPin).ReduceMotion }

// nativeWindow is the surface's own top-level window's identity (core.Window.NativeHandle), its HWND, which CreateWindowExW returned before the surface reports its first environment, the primary's too where it is the main window (Options.PlatformMain); none for the hidden primary of an app that opens its windows itself, a view a host embeds, a child of the host's window, and a tray icon's surface, which shows in no window.
func (w *window) nativeWindow() driver.NativeHandle {
	if w.embedded || w.hwnd == 0 || (w.primary && w.opts.Hidden) || (w.kind != driver.SurfaceWindow && w.kind != driver.SurfacePanel) {
		return driver.NativeHandle{}
	}
	return driver.NativeHandle{Kind: driver.NativeHandleWin32, Handle: w.hwnd}
}
