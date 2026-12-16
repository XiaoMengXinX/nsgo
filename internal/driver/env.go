package driver

import (
	"maps"
	"slices"
	"strconv"
	"time"
)

// Environment is what the platform reports about where the app runs. The
// surface size is not part of it: Tree.Resize reports that.
type Environment struct {
	// CanSetPageHead says the surface owns the browser document's head. False for embedded surfaces, native targets and simulated test hosts without a document; independent of which OS a web app imitates.
	CanSetPageHead bool
	// Network is connectivity when a platform or test supplies it with its environment.
	Network *Network
	// DeviceName is the name the user gave the device, empty where the platform keeps it private (core.Env.DeviceName).
	DeviceName string
	// DeviceModel is the device's hardware model, empty where it names none (core.Env.DeviceModel).
	DeviceModel string
	// HardwareConcurrency is the number of logical CPU cores available to the device: runtime.NumCPU on native targets and navigator.hardwareConcurrency on the web, 0 when unavailable (core.Env.HardwareConcurrency).
	HardwareConcurrency int
	// DeviceMemoryGB is the device's approximate physical memory in gigabytes: physical RAM in GiB on native targets and navigator.deviceMemory on the web, 0 when unavailable (core.Env.DeviceMemoryGB).
	DeviceMemoryGB float32
	// Displays are the displays the platform reports, in screen coordinates.
	Displays []DisplayInfo
	// DisplayID names the surface's current display in Displays.
	DisplayID string
	// SafeArea is the part of each edge that system bars, notches and
	// rounded corners cover.
	SafeArea Edges
	// TitleBar is what a hidden desktop title bar still covers: its
	// height on top, its buttons on the left or right.
	TitleBar Edges
	// MenuButton is the frame of the menu and close buttons a mini game's host keeps over the screen (WeChat's and Douyin's capsule), in the surface's points; the zero Bounds where the host draws none, as on every other target. SafeArea leaves it out.
	MenuButton Bounds
	// WindowMaterial is the material behind the window's content; None
	// when the window is opaque.
	WindowMaterial WindowMaterial
	// WindowTransparent is whether the surface's window or panel draws nothing of its own now: a panel opened with SurfaceConfig.Transparent, or a window opened so or made so by WindowSetTransparent; false where the platform could not make it so, and for any other surface. CanMakeWindowsTransparent is whether a window could be.
	WindowTransparent bool
	// Maximized is whether the window is maximized or zoomed, so an app-drawn maximize button can show restore; a window opened maximized (SurfaceConfig.Maximized), or asked to be before it first shows (WindowSetMaximized), reports it before it shows.
	Maximized bool
	// FullScreen is whether the window fills its screen in full screen.
	FullScreen bool
	// CanFullScreen says WindowSetFullScreen and WindowToggleFullScreen can put the surface in full screen: true for an own desktop window on macOS, Windows and Linux, and on the web where the browser allows full screen (document.fullscreenEnabled).
	CanFullScreen bool
	// Minimized is whether the surface's window is minimized, an embedded surface's host window; false without desktop windows and where the compositor reports no minimized state.
	Minimized bool
	// WindowFrame is where the window is and how large, as WindowSetFrame
	// takes them; zero without a window, and a position only where the
	// platform knows one (Move).
	WindowFrame WindowFrame
	// NativeWindow is the surface's own window's handle on its platform (core.Window.NativeHandle); none for a surface in no window of its own, as an embedded view's, a tray icon's and the app's own surface where that is hidden or no window, but the handle of the main window the platform opens for a root view on Windows and Linux (their Options.PlatformMain), which is the app's own surface there.
	NativeWindow NativeHandle
	// PortalParent is the surface's own window's XDG desktop portal parent_window identifier (core.Window.PortalParent): "x11:<xid>" on X11, or "wayland:<handle>" on Wayland once the compositor has exported the mapped toplevel through xdg-foreign; "" elsewhere or for a surface in no window of its own.
	PortalParent string
	// KeyboardHeight is how much of the bottom the software keyboard
	// covers; KeyboardDuration is how long it takes to move.
	KeyboardHeight   Points
	KeyboardDuration time.Duration
	Dark             bool
	// AccentColor is the system's accent color, or 0 where the platform reports none (core.Env.AccentColor).
	AccentColor Color
	// DynamicColors is the system's color scheme taken from the wallpaper, nil where the device has none (core.Env.DynamicColors).
	DynamicColors *DynamicColors
	// FontScale multiplies text sizes, as the user's text size setting
	// asks; 0 means 1.
	FontScale    float32
	ReduceMotion bool
	// IncreaseContrast says the user asked the system for stronger contrast.
	IncreaseContrast bool
	ScreenReader     bool
	// Captions says the user enabled closed captions or subtitles system-wide.
	Captions bool
	// MonoAudio says the user asked to combine stereo audio channels into mono.
	MonoAudio bool
	// DifferentiateWithoutColor says the user asked not to rely on color alone to convey information.
	DifferentiateWithoutColor bool
	// DimFlashingLights says the user asked to dim or reduce flashing and strobing content.
	DimFlashingLights bool
	// SwitchControl says a switch control or switch access assistive service is active.
	SwitchControl bool
	// ScreenColor says ItemPickScreenColor works here.
	ScreenColor bool
	// Speech says ItemSpeech recognizes speech here, Speak that ItemSpeak speaks text, Audio that ItemAudio plays sounds and players, Gamepads that package gamepad reads game controllers, GPU that KindGPU views can create a GPU device here.
	Speech   bool
	Speak    bool
	Audio    bool
	Gamepads bool
	GPU      bool
	// AudioSchedule says ItemAudio honors AudioPlay's StartAt.
	AudioSchedule bool
	// AudioPlaybackControls says sound playbacks can be addressed and report when they end.
	AudioPlaybackControls bool
	// AudioRequiresGesture says the platform (the web) blocks audio output until a trusted user gesture.
	AudioRequiresGesture bool
	// OtherAudioPlaying says another app is playing audio the system advises silencing secondary music for (iOS secondaryAudioShouldBeSilencedHint, Android AudioManager.isMusicActive).
	OtherAudioPlaying bool
	// HapticPatterns reports support for playing timed haptic events.
	HapticPatterns bool
	// ClipboardItems says the clipboard supports native representations and a change count.
	ClipboardItems bool
	// ClipboardFiles says ItemSetClipboardFiles puts files on the clipboard here.
	ClipboardFiles bool
	// NowPlaying reports ItemNowPlaying support on this platform.
	NowPlaying bool
	// Camera says ItemTakePhoto shows a camera here.
	Camera bool
	// ScanCode says ItemScanCode shows a camera that reads codes here.
	ScanCode bool
	// CameraPreview says CameraPreviewComponent shows a camera's live picture here, and Cameras are the video capture devices it can show, in the platform's order; empty where the platform lists none.
	CameraPreview bool
	Cameras       []CameraDevice
	// DiscoverServices says the target can advertise and browse DNS-SD services.
	DiscoverServices bool
	// CanSendInput says Ref.SendInput can deliver trusted input to web views: a primary click, text and a key, and WebInputFeatures what more.
	CanSendInput     bool
	WebInputFeatures WebInputFeatures
	// CanLockPointer says ItemPointerLock can capture relative motion.
	CanLockPointer bool
	// CanLookUp says ItemLookUp can show the system dictionary panel.
	CanLookUp bool
	// CanQuickLook says ItemQuickLook can show the system's file preview panel.
	CanQuickLook bool
	// CanDockPanels says the backend can attach panels to a display's usable edge.
	CanDockPanels bool
	// WindowCapabilities describes what desktop windows and panels the app opens can do on this platform and session, known from startup even in the app's own hidden surface or a tray icon's.
	WindowCapabilities WindowCapabilities
	// CanSetWindowLevel says WindowSetLevel reaches the surface's window's stacking, and CanPlaceWindows that WindowSetFrame's position moves it: on macOS, Windows and Linux on X11 (CanPlaceWindows also for an Android overlay, which has no level). Both are false without a window of the surface's own (an embedded view, the app's own hidden surface, a tray icon) and on Wayland; CanSetWindowLevel is also false for an unmanaged X11 panel, and CanPlaceWindows for a docked panel.
	CanSetWindowLevel bool
	CanPlaceWindows   bool
	// CanSetWindowWorkspaces says WindowSetWorkspaces reaches the window's workspaces: on macOS, and on X11 where the window manager lists _NET_WM_DESKTOP in _NET_SUPPORTED; false without a desktop window of the surface's own (an embedded view, the app's own hidden surface, a tray icon, an unmanaged X11 panel), on Windows, which has no public API for it, on Wayland, phones and the web.
	CanSetWindowWorkspaces bool
	// HasWebView says this target provides a web view host.
	HasWebView bool
	// HasIsolatedWebDataStore says named WebView.DataStore profiles and
	// named-store website data operations isolate data per name rather than
	// sharing the app's default store. Kept in sync with
	// WebViewCapabilities.IsolatedDataStore.
	HasIsolatedWebDataStore bool
	// WebViewCapabilities describes what WebView storage, navigation,
	// subresource, custom-scheme and proxy boundaries this platform host
	// enforces. Zero where HasWebView is false.
	WebViewCapabilities WebViewCapabilities
	// SignInWithApple says ItemSignInWithApple and ItemAppleCredentialState reach Sign in with Apple here.
	SignInWithApple bool
	// MiniProgramSignIn says ItemMiniProgramSignIn reaches the host login API.
	MiniProgramSignIn bool
	// MiniProgramAPIs are the host APIs package miniprogram reaches here, none outside mini programs and mini games.
	MiniProgramAPIs MiniProgramAPI
	// Purchases says ItemPurchase reaches the platform's store here.
	Purchases bool
	// AgeRange says ItemAgeRange reaches the platform's age-signals API here (Apple Declared Age Range on iOS 26+ when bundled, or Google Play Age Signals on Android when packaged).
	AgeRange bool
	// CanRequestReview says ItemRequestReview can ask the platform's store to show an in-app rating prompt.
	CanRequestReview bool
	// CloudStorage says package cloud has a cloud storage backend available here: an Apple device signed into iCloud, Android with Google Play Games saved games, or a test app whose in-memory cloud store is enabled.
	CloudStorage bool
	// CanUseGameServices says package gameservices reaches a platform game service here: Game Center on macOS, iOS and tvOS where GameKit loads, and Google Play Games Services on Android where available; false on watchOS, Windows, Linux, the web and mini programs.
	CanUseGameServices bool
	// ScheduledNotifications says ItemShowNotification schedules a notification for a later At, natively where the platform offers a schedule or while the app runs elsewhere.
	ScheduledNotifications bool
	// NotificationActions says a Notification's Actions show as its buttons, and NotificationReply that a reply action takes typed text.
	NotificationActions bool
	NotificationReply   bool
	// NotificationSound says a Notification's Sound plays: its File, or its Name where the platform names sounds.
	NotificationSound bool
	// NotificationIcon says a Notification's Icon shows, and NotificationImage its Image.
	NotificationIcon  bool
	NotificationImage bool
	// CanMakeWindowsTransparent says SurfaceConfig.Transparent and WindowSetTransparent show what is behind the surface's window wherever the app draws nothing, and CanSkipTaskbar that SurfaceConfig.SkipTaskbar and WindowSetSkipTaskbar keep it off the taskbar; both false without a desktop window of the surface's own (an embedded view, the app's own hidden surface, a panel, a tray icon), and where the platform or session has no way (see desktop.CanMakeWindowsTransparent and desktop.CanSkipTaskbar).
	CanMakeWindowsTransparent bool
	CanSkipTaskbar            bool
	// CanExcludeFromCapture says SurfaceConfig.ExcludeFromCapture and WindowSetExcludedFromCapture keep the surface's window or panel out of screenshots, screen recordings and screen sharing: on macOS, and on Windows 10 version 2004 and later; false without a desktop window or panel of the surface's own (an embedded view, the app's own hidden surface, a tray icon), on Windows before 2004, Linux, phones and the web (see desktop.CanExcludeWindowsFromCapture).
	CanExcludeFromCapture bool
	// VerticalBarEdge is the edge the system chose for a vertical bar where it may place one, as iOS 27.1 does; Unspecified elsewhere. It is not geometry: Tree.Resize reports that.
	VerticalBarEdge VerticalBarEdge
	// InterfaceOrientation is the current interface orientation, one bit of Orientation (matching UIKit's UIInterfaceOrientation), or 0 where there is none, as on desktops.
	InterfaceOrientation Orientation
	// RTL lays the app out right to left.
	RTL bool
	// PixelRatio is device pixels per point; 0 means 1.
	PixelRatio float32
	// Locale is a BCP 47 language tag, such as "en-US".
	Locale string
	// LocaleSettings are how the user reads weeks, times and measures,
	// apart from the language, where the platform says.
	LocaleSettings LocaleSettings
	OS             OS
	// OSVersion is the system's version: major and minor on Apple
	// platforms, Windows and Linux (the kernel's), Android's API level
	// as Major, and zero on the web.
	OSVersion OSVersion
	// DisplayServer is the Linux display server GDK draws on: "x11" (Xwayland included) or "wayland", and "" off Linux or before a display is open.
	DisplayServer string
	Idiom         Idiom
	// Pointer is the precision of the primary pointing device when the platform reports it directly (such as CSS's pointer media query on the web); zero derives it from Idiom.
	Pointer Pointer
	// Simulated is whether OS and Idiom are ones the platform imitates rather than runs on, as a web build does for --nsgo-os, or whose native parts it lacks, as a mini program on its device's OS: the app's own views take that OS's paths, while its native components, system header, menus and window functions are absent.
	Simulated bool
	// AppleKeyboard says a browser or a mini program runs on an Apple platform, where "mod" is Command as on macOS and iOS.
	AppleKeyboard bool
	// HardwareKeyboard says a physical keyboard is connected: true on desktop
	// platforms, following hardware keyboard attachment on iOS, iPadOS, tvOS and
	// Android, and on the web where navigator.keyboard is available or after a
	// non-virtual keydown has been seen.
	HardwareKeyboard bool
	// KeyCodeNames maps physical positions to unmodified key names on the current keyboard layout, where the platform provides the map.
	KeyCodeNames map[string]string
	// HeaderHeight and LargeHeaderHeight are the heights of the system
	// header a platform draws over screens, without the status bar, and
	// with a large title. 0 where screens show their Header instead.
	HeaderHeight, LargeHeaderHeight Points
	// Lifecycle is whether the app is in use: the window's, an embedded
	// surface's the host window's.
	Lifecycle Lifecycle
	// ThermalState and LowPowerMode describe system power constraints.
	ThermalState ThermalState
	LowPowerMode LowPowerMode
	// Battery is the device's charge and charging state; a zero Battery where the platform reports none (core.Env.Battery).
	Battery Battery
	// AppClip says the app runs as an iOS App Clip, and OpenedURL is the link that last invoked the iOS or Android app, or the current address of a whole-page web app; "" when none was supplied.
	AppClip   bool
	OpenedURL string
	// InstallChannel is the Android distribution channel stamped into the APK (for example, "appgallery" or "taptap"); "" when unstamped or on other platforms.
	InstallChannel string
	// PageURL and PageBaseURL initialize the application address when the surface owns its browser history. Empty on other surfaces and targets.
	PageURL, PageBaseURL string
	// LaunchedAtLogin says the system started this run as a login item. It stays the same throughout the run, including subsequent reopens.
	LaunchedAtLogin bool
	// FrontmostApp is the application in front on the desktop, the app itself included, and CanReadFrontmostApp says the platform follows it: on macOS, Windows, X11 and supported Wayland compositors. FrontmostApp is zero where CanReadFrontmostApp is false.
	FrontmostApp        FrontmostAppInfo
	CanReadFrontmostApp bool
	// CanReadIdleTime says ItemIdleTime can answer the time since the user's last input in any app: on macOS, Windows, and Linux sessions under GNOME, under X11 with the XScreenSaver extension, or serving org.freedesktop.ScreenSaver's GetSessionIdleTime, as KDE Plasma does.
	CanReadIdleTime bool
	// CanWatchPointer says ItemWatchPointer can observe pointer events outside the app's windows: on macOS, Windows, and Linux under X11 (false on Wayland and Xwayland, where the protocol does not allow it).
	CanWatchPointer bool
	// CanStartDrag says ItemStartDrag can start an explicit desktop value drag session on this surface: on macOS and Linux (Windows pending OLE implementation; false off desktops, in simulated environments, and on non-windowed surfaces).
	CanStartDrag bool
	// CustomCursor says the platform shows image-based custom cursors (Style.CursorImage): true on macOS, Windows, Linux and the web; false on touch platforms.
	CustomCursor bool
	// CanRenderDrawings says ItemRenderDrawing plays a drawing into pixels off the screen here.
	CanRenderDrawings bool
	// WideColor says the surface can show colors outside sRGB (such as Display P3).
	// False on Linux (Cairo is sRGB-only) and on sRGB-only displays or contexts.
	WideColor bool
	// WeakRandom says crypto/rand reads bytes from weak entropy here (core.Env.HasSecureRandom): set by the mini-program backend, mini games included, on a host without a secure random source (Alipay, Douyin's sandbox, a Douyin base library before 2.87.0, Douyin mini games, whose API documents none), whose runtime seeds its generator from the time and Math.random rather than refuse to start; false on every other backend, whose crypto/rand is secure.
	WeakRandom bool
	// Lazy marks capability groups left deferred from this snapshot so the
	// platform skips expensive framework loads and hardware/IPC probes at
	// startup. core.Env resolves a group through EnvProbe on first read.
	Lazy EnvLazy
}

// EnvLazy marks environment capability groups deferred from eager snapshots.
// It aliases uint32 so core.Environment exposes no internal driver type.
type EnvLazy = uint32

const (
	EnvLazyCamera        EnvLazy = 1 << iota // Camera, ScanCode, CameraPreview, Cameras
	EnvLazyGPU                               // GPU
	EnvLazyAudio                             // Audio, AudioSchedule, AudioPlaybackControls
	EnvLazySpeech                            // Speech, Speak
	EnvLazyMedia                             // NowPlaying, HapticPatterns
	EnvLazyStore                             // Purchases, AgeRange, CanRequestReview, CanUseGameServices
	EnvLazyCloud                             // CloudStorage
	EnvLazyNotifications                     // ScheduledNotifications, NotificationActions, NotificationReply, NotificationSound, NotificationIcon, NotificationImage
	EnvLazyQuickLook                         // CanQuickLook
	EnvLazyScreenColor                       // ScreenColor
	EnvLazyDiscovery                         // DiscoverServices
	EnvLazyBattery                           // Battery
	EnvLazyDevice                            // DeviceName, DeviceModel, HardwareConcurrency, DeviceMemoryGB
	EnvLazyFrontmost                         // FrontmostApp
)

// EnvProbe resolves deferred environment groups (EnvLazy) on first read.
// ProbeEnv runs on the engine goroutine and populates the fields of group into
// env. Implementations must be safe to call concurrently with the platform's
// main thread.
type EnvProbe interface {
	ProbeEnv(surface uint32, group EnvLazy, env *Environment)
}

// MergeLazy copies the fields belonging to group from src into e and clears
// group from e.Lazy.
func (e *Environment) MergeLazy(group EnvLazy, src Environment) {
	if group&EnvLazyCamera != 0 {
		e.Camera = src.Camera
		e.ScanCode = src.ScanCode
		e.CameraPreview = src.CameraPreview
		e.Cameras = slices.Clone(src.Cameras)
	}
	if group&EnvLazyGPU != 0 {
		e.GPU = src.GPU
	}
	if group&EnvLazyAudio != 0 {
		e.Audio = src.Audio
		e.AudioSchedule = src.AudioSchedule
		e.AudioPlaybackControls = src.AudioPlaybackControls
		e.OtherAudioPlaying = src.OtherAudioPlaying
	}
	if group&EnvLazySpeech != 0 {
		e.Speech = src.Speech
		e.Speak = src.Speak
	}
	if group&EnvLazyMedia != 0 {
		e.NowPlaying = src.NowPlaying
		e.HapticPatterns = src.HapticPatterns
	}
	if group&EnvLazyStore != 0 {
		e.Purchases = src.Purchases
		e.AgeRange = src.AgeRange
		e.CanRequestReview = src.CanRequestReview
		e.CanUseGameServices = src.CanUseGameServices
	}
	if group&EnvLazyCloud != 0 {
		e.CloudStorage = src.CloudStorage
	}
	if group&EnvLazyNotifications != 0 {
		e.ScheduledNotifications = src.ScheduledNotifications
		e.NotificationActions = src.NotificationActions
		e.NotificationReply = src.NotificationReply
		e.NotificationSound = src.NotificationSound
		e.NotificationIcon = src.NotificationIcon
		e.NotificationImage = src.NotificationImage
	}
	if group&EnvLazyQuickLook != 0 {
		e.CanQuickLook = src.CanQuickLook
	}
	if group&EnvLazyScreenColor != 0 {
		e.ScreenColor = src.ScreenColor
	}
	if group&EnvLazyDiscovery != 0 {
		e.DiscoverServices = src.DiscoverServices
	}
	if group&EnvLazyBattery != 0 {
		e.Battery = src.Battery
	}
	if group&EnvLazyDevice != 0 {
		e.DeviceName = src.DeviceName
		e.DeviceModel = src.DeviceModel
		e.HardwareConcurrency = src.HardwareConcurrency
		e.DeviceMemoryGB = src.DeviceMemoryGB
	}
	if group&EnvLazyFrontmost != 0 {
		e.FrontmostApp = src.FrontmostApp
	}
	e.Lazy &^= group
}

// ThermalState is the system's current thermal pressure.
type ThermalState uint8

const (
	ThermalUnknown ThermalState = iota
	ThermalNominal
	ThermalFair
	ThermalSerious
	ThermalCritical
)

// LowPowerMode says whether the system's energy-saving mode is on.
type LowPowerMode uint8

const (
	LowPowerUnknown LowPowerMode = iota
	LowPowerOff
	LowPowerOn
)

// MemoryPressure is the severity of a system memory pressure event
// (EventMemoryPressure, core.Scope.OnMemoryPressure).
type MemoryPressure uint8

const (
	// MemoryPressureWarning asks the app to shed optional caches before memory grows tight.
	MemoryPressureWarning MemoryPressure = iota + 1
	// MemoryPressureCritical asks the app to shed everything it can rebuild right away to avoid termination.
	MemoryPressureCritical
)

// String returns the level's name: warning, critical, or unknown.
func (m MemoryPressure) String() string {
	switch m {
	case MemoryPressureWarning:
		return "warning"
	case MemoryPressureCritical:
		return "critical"
	default:
		return "unknown"
	}
}

// Battery is the device's battery as the system reports it.
type Battery struct {
	// Level is the charge from 0 to 1, or -1 where the system reports no level.
	Level float32
	// State is whether the device draws power from its battery.
	State BatteryState
}

// BatteryState says whether the device draws power from its battery.
type BatteryState uint8

const (
	// BatteryUnknown is a target or a reading that does not report the battery.
	BatteryUnknown BatteryState = iota
	// BatteryUnplugged is a device running on its battery.
	BatteryUnplugged
	// BatteryCharging is a device whose battery is taking a charge.
	BatteryCharging
	// BatteryFull is a device on external power whose battery takes no more charge.
	BatteryFull
)

// Network is the device's connectivity as its system reports it.
type Network struct {
	// Online says the system considers a network route usable.
	Online bool
	// Expensive says the system considers that route metered or expensive.
	Expensive bool
}

// NetworkWatcher supplies connectivity when an app reads its network state.
// Keeping its method behind an interface lets apps that never read that state
// leave the native watcher out of their binary.
type NetworkWatcher interface {
	// WatchNetwork returns the initial state and a stop function, or nil
	// when unsupported. Changes can arrive on any goroutine.
	WatchNetwork(changed func(Network)) (initial Network, stop func())
}

// WebViewCapabilities describes what WebView storage, navigation, subresource,
// custom-scheme and proxy boundaries the active platform host can enforce.
// Zero where Environment.HasWebView is false.
type WebViewCapabilities struct {
	// IsolatedDataStore reports whether WebView.DataStore and named-store
	// website data operations (SetWebCookiesIn, WebCookies with DataStore,
	// ClearWebsiteDataIn, DeleteWebsiteDataStore) isolate storage per name:
	// true on macOS 14+, iOS 17+, Windows and Linux; false on Android,
	// HarmonyOS, the web and earlier Apple OS versions.
	IsolatedDataStore bool
	// FilterNavigation reports whether the host enforces restricted top-level
	// navigation allowlists (Access.WebHosts) and page-scheme policies
	// (AccessWebSchemes) across all navigations, including subsequent
	// navigations inside external URL pages and history traversals: true on
	// macOS, iOS, Windows, Linux, Android and HarmonyOS; false on the web,
	// where browser same-origin policy hides cross-origin in-frame navigations
	// and native iframe history from the host page.
	FilterNavigation bool
	// RestrictSubresources reports whether the host enforces
	// WebView.Subresources on external URL sources in addition to HTML
	// sources: true on macOS, iOS, Windows, Linux and Android (when the
	// runtime supports subresource interception); false on the web (where CSP
	// meta tags apply only to srcdoc HTML) and HarmonyOS.
	RestrictSubresources bool
	// HandleSchemes reports whether Scope.ServeScheme and
	// Scope.ServeSchemeRequest serve app-owned URL schemes to WebView pages:
	// true on macOS, iOS, Windows and Linux; false on Android, HarmonyOS and
	// the web.
	HandleSchemes bool
	// Proxy reports whether WebView.Proxy routes a view's traffic through a
	// per-view proxy: true on macOS 14+, iOS 17+, Windows and Linux; false on
	// Android, HarmonyOS, the web and earlier Apple OS versions.
	Proxy bool
}

// WindowCapabilities describes what desktop windows and panels the app opens
// can do on this platform and session, known from startup even in the app's own
// scope or a tray icon's before any window opens; zero for an embedded view, a
// simulated web build, and targets without desktop windows. Unlike the
// per-surface CanPlaceWindows, CanSetWindowLevel, CanMakeWindowsTransparent,
// CanSkipTaskbar, CanExcludeFromCapture and CanSetWindowWorkspaces fields,
// these describe the session rather than a particular surface.
type WindowCapabilities struct {
	// Place reports whether a window or undocked panel opened by this app can be positioned at screen coordinates (WindowOptions.Frame, SetWindowFrame, Window.ShowAt): on macOS, Windows and Linux on X11; false on Wayland.
	Place bool
	// Level reports whether a window or managed panel opened by this app can change its stacking level (SetWindowLevel): on macOS, Windows and Linux on X11; false on Wayland.
	Level bool
	// Transparent reports whether a window or panel opened with Transparent shows what is behind it wherever the app draws nothing: on macOS, on Windows where DirectComposition is available, and on Linux where the display composites with an RGBA visual (Wayland, or X11 with a compositing manager).
	Transparent bool
	// ExcludeFromCapture reports whether a window or panel opened by this app can be kept out of screenshots, screen recordings and screen sharing (ExcludeFromCapture, SetWindowExcludedFromCapture): on macOS, and on Windows 10 version 2004 and later; false on earlier Windows and Linux.
	ExcludeFromCapture bool
	// SkipTaskbar reports whether a window opened by this app can be kept off the taskbar, task list or Window menu (WindowOptions.SkipTaskbar, SetSkipTaskbar): on macOS, Windows and Linux on X11; false on Wayland.
	SkipTaskbar bool
	// Workspaces reports whether a window opened by this app can be shown on every workspace (WindowOptions.Workspaces, SetWindowWorkspaces): on macOS, and on Linux on X11 where the window manager supports _NET_WM_DESKTOP; false on Windows and Wayland.
	Workspaces bool
	// DockPanels reports whether PanelOptions.Dock can attach a panel to a display's usable edge: on macOS, Windows, Linux on X11, and Wayland with gtk4-layer-shell and a compositor implementing layer-shell.
	DockPanels bool
}

// FrontmostAppInfo is the application in front on the desktop.
type FrontmostAppInfo struct {
	// ID is the macOS bundle identifier, else the executable's path; a packaged Windows app's AUMID, else its executable's path; on X11 the GTK application ID, else WM_CLASS; or the Wayland application ID. "" where the platform will not say, as Windows for a process it refuses to open.
	ID string
	// Name is the app's display name: macOS's localized name, a packaged Windows app's shell display name, else its executable's file description or file name; WM_CLASS on X11; or the desktop entry's name on Wayland, falling back to its application ID.
	Name string
	// PID is its process ID, 0 when unknown.
	PID int
	// FullScreen is whether its frontmost window is in full screen, not merely maximized.
	FullScreen bool
}

// Equal reports whether two platform environments have the same values.
// Environment includes slices and a map, so it cannot use ==.
func (e Environment) Equal(other Environment) bool {
	return e.CanSetPageHead == other.CanSetPageHead &&
		sameNetwork(e.Network, other.Network) &&
		e.DeviceName == other.DeviceName &&
		e.DeviceModel == other.DeviceModel &&
		e.HardwareConcurrency == other.HardwareConcurrency &&
		e.DeviceMemoryGB == other.DeviceMemoryGB &&
		slices.Equal(e.Displays, other.Displays) &&
		e.DisplayID == other.DisplayID &&
		e.SafeArea == other.SafeArea &&
		e.TitleBar == other.TitleBar &&
		e.MenuButton == other.MenuButton &&
		e.WindowMaterial == other.WindowMaterial &&
		e.WindowTransparent == other.WindowTransparent &&
		e.Maximized == other.Maximized &&
		e.FullScreen == other.FullScreen &&
		e.CanFullScreen == other.CanFullScreen &&
		e.Minimized == other.Minimized &&
		e.WindowFrame == other.WindowFrame &&
		e.NativeWindow == other.NativeWindow &&
		e.PortalParent == other.PortalParent &&
		e.KeyboardHeight == other.KeyboardHeight &&
		e.KeyboardDuration == other.KeyboardDuration &&
		e.Dark == other.Dark &&
		e.AccentColor == other.AccentColor &&
		sameDynamicColors(e.DynamicColors, other.DynamicColors) &&
		e.FontScale == other.FontScale &&
		e.ReduceMotion == other.ReduceMotion &&
		e.IncreaseContrast == other.IncreaseContrast &&
		e.ScreenReader == other.ScreenReader &&
		e.Captions == other.Captions &&
		e.MonoAudio == other.MonoAudio &&
		e.DifferentiateWithoutColor == other.DifferentiateWithoutColor &&
		e.DimFlashingLights == other.DimFlashingLights &&
		e.SwitchControl == other.SwitchControl &&
		e.ScreenColor == other.ScreenColor &&
		e.Speech == other.Speech &&
		e.Speak == other.Speak &&
		e.Audio == other.Audio &&
		e.Gamepads == other.Gamepads &&
		e.GPU == other.GPU &&
		e.AudioSchedule == other.AudioSchedule &&
		e.AudioPlaybackControls == other.AudioPlaybackControls &&
		e.AudioRequiresGesture == other.AudioRequiresGesture &&
		e.OtherAudioPlaying == other.OtherAudioPlaying &&
		e.HapticPatterns == other.HapticPatterns &&
		e.ClipboardItems == other.ClipboardItems &&
		e.ClipboardFiles == other.ClipboardFiles &&
		e.NowPlaying == other.NowPlaying &&
		e.Camera == other.Camera &&
		e.ScanCode == other.ScanCode &&
		e.CameraPreview == other.CameraPreview &&
		slices.Equal(e.Cameras, other.Cameras) &&
		e.DiscoverServices == other.DiscoverServices &&
		e.CanSendInput == other.CanSendInput &&
		e.WebInputFeatures == other.WebInputFeatures &&
		e.CanLockPointer == other.CanLockPointer &&
		e.CanLookUp == other.CanLookUp &&
		e.CanQuickLook == other.CanQuickLook &&
		e.CanDockPanels == other.CanDockPanels &&
		e.WindowCapabilities == other.WindowCapabilities &&
		e.CanSetWindowLevel == other.CanSetWindowLevel &&
		e.CanPlaceWindows == other.CanPlaceWindows &&
		e.CanSetWindowWorkspaces == other.CanSetWindowWorkspaces &&
		e.HasWebView == other.HasWebView &&
		e.HasIsolatedWebDataStore == other.HasIsolatedWebDataStore &&
		e.WebViewCapabilities == other.WebViewCapabilities &&
		e.SignInWithApple == other.SignInWithApple &&
		e.MiniProgramSignIn == other.MiniProgramSignIn &&
		e.MiniProgramAPIs == other.MiniProgramAPIs &&
		e.Purchases == other.Purchases &&
		e.AgeRange == other.AgeRange &&
		e.CanRequestReview == other.CanRequestReview &&
		e.CloudStorage == other.CloudStorage &&
		e.CanUseGameServices == other.CanUseGameServices &&
		e.ScheduledNotifications == other.ScheduledNotifications &&
		e.NotificationActions == other.NotificationActions &&
		e.NotificationReply == other.NotificationReply &&
		e.NotificationSound == other.NotificationSound &&
		e.NotificationIcon == other.NotificationIcon &&
		e.NotificationImage == other.NotificationImage &&
		e.CanMakeWindowsTransparent == other.CanMakeWindowsTransparent &&
		e.CanSkipTaskbar == other.CanSkipTaskbar &&
		e.CanExcludeFromCapture == other.CanExcludeFromCapture &&
		e.VerticalBarEdge == other.VerticalBarEdge &&
		e.InterfaceOrientation == other.InterfaceOrientation &&
		e.RTL == other.RTL &&
		e.PixelRatio == other.PixelRatio &&
		e.Locale == other.Locale &&
		e.LocaleSettings == other.LocaleSettings &&
		e.OS == other.OS &&
		e.OSVersion == other.OSVersion &&
		e.DisplayServer == other.DisplayServer &&
		e.Idiom == other.Idiom &&
		e.Pointer == other.Pointer &&
		e.Simulated == other.Simulated &&
		e.AppleKeyboard == other.AppleKeyboard &&
		e.HardwareKeyboard == other.HardwareKeyboard &&
		maps.Equal(e.KeyCodeNames, other.KeyCodeNames) &&
		e.HeaderHeight == other.HeaderHeight &&
		e.LargeHeaderHeight == other.LargeHeaderHeight &&
		e.Lifecycle == other.Lifecycle &&
		e.ThermalState == other.ThermalState &&
		e.LowPowerMode == other.LowPowerMode &&
		e.Battery == other.Battery &&
		e.AppClip == other.AppClip &&
		e.OpenedURL == other.OpenedURL &&
		e.InstallChannel == other.InstallChannel &&
		e.PageURL == other.PageURL &&
		e.PageBaseURL == other.PageBaseURL &&
		e.LaunchedAtLogin == other.LaunchedAtLogin &&
		e.FrontmostApp == other.FrontmostApp &&
		e.CanReadFrontmostApp == other.CanReadFrontmostApp &&
		e.CanReadIdleTime == other.CanReadIdleTime &&
		e.CanWatchPointer == other.CanWatchPointer &&
		e.CanStartDrag == other.CanStartDrag &&
		e.CustomCursor == other.CustomCursor &&
		e.CanRenderDrawings == other.CanRenderDrawings &&
		e.WideColor == other.WideColor &&
		e.WeakRandom == other.WeakRandom &&
		e.Lazy == other.Lazy
}

func sameDynamicColors(a, b *DynamicColors) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func sameNetwork(a, b *Network) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// VerticalBarEdge is the edge where the system places a vertical bar.
type VerticalBarEdge uint8

const (
	// VerticalBarUnspecified is a system without a preferred edge, or one that places no vertical bar.
	VerticalBarUnspecified VerticalBarEdge = iota
	VerticalBarLeading
	VerticalBarTrailing
)

// String returns the edge's name: "unspecified", "leading" or "trailing".
func (e VerticalBarEdge) String() string {
	switch e {
	case VerticalBarLeading:
		return "leading"
	case VerticalBarTrailing:
		return "trailing"
	}
	return "unspecified"
}

// LocaleSettings are the regional preferences the user set, in Intl's
// names: FirstDayOfWeek 1 for Monday to 7 for Sunday (ISO 8601),
// HourCycle "h11", "h12", "h23" or "h24", MeasurementSystem "metric",
// "us" or "uk", TemperatureUnit "celsius" or "fahrenheit"; zero where
// the platform does not say, which Region decides, else the locale's
// region (i18n.Regional). Region is the region whose formats the user
// chose apart from the language, such as Linux's LC_TIME, an ISO 3166
// code.
type LocaleSettings struct {
	FirstDayOfWeek    int
	HourCycle         string
	MeasurementSystem string
	TemperatureUnit   string
	Region            string
}

// Lifecycle is whether the app is in use, as NSH's lifecycle() reads it.
type Lifecycle uint8

const (
	// LifecycleActive is an app that shows and has the focus: on desktops
	// one of its windows is the active one.
	LifecycleActive Lifecycle = iota
	// LifecycleInactive is an app that shows without the focus, as behind
	// another app's window, an incoming call or the app switcher.
	LifecycleInactive
	// LifecycleBackground is an app none of which shows: hidden,
	// minimized, covered where the system reports it, or in the
	// background on phones.
	LifecycleBackground
)

// String returns the state's name in TSX: active, inactive or background.
func (l Lifecycle) String() string {
	switch l {
	case LifecycleInactive:
		return "inactive"
	case LifecycleBackground:
		return "background"
	}
	return "active"
}

// OS names the operating system the app runs on.
type OS string

const (
	OSMacOS   OS = "macos"
	OSIOS     OS = "ios"
	OSAndroid OS = "android"
	OSWindows OS = "windows"
	OSLinux   OS = "linux"
	OSWeb     OS = "web"
)

// Idiom is the kind of device, which decides how components present.
type Idiom uint8

const (
	IdiomPhone Idiom = iota
	IdiomTablet
	// IdiomDesktop is a desktop window, or a browser with a mouse and a
	// wide page.
	IdiomDesktop
	// IdiomMac is an iPhone or iPad app running on a Mac.
	IdiomMac
	// IdiomTV is a television, such as Android TV.
	IdiomTV
	// IdiomWatch is a watch: Apple Watch.
	IdiomWatch
)

// Pointer is the precision of the device's primary pointing device, matching
// CSS's pointer media feature (fine, coarse or none). The zero value derives
// it from Idiom.
type Pointer uint8

const (
	// PointerUnspecified derives the pointer precision from Idiom.
	PointerUnspecified Pointer = iota
	// PointerFine is an accurate pointing device, such as a mouse or trackpad.
	PointerFine
	// PointerCoarse is a limited-accuracy pointing device, such as a finger on a touchscreen.
	PointerCoarse
	// PointerNone is a device with no primary pointing device, such as a TV remote.
	PointerNone
)

// OSVersion is an operating system's version.
type OSVersion struct {
	Major, Minor int
}

// AtLeast reports whether v is major.minor or later.
func (v OSVersion) AtLeast(major, minor int) bool {
	return v.Major > major || v.Major == major && v.Minor >= minor
}

// String returns v as major.minor.
func (v OSVersion) String() string { return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) }

// Pinned is env as pin, a test's pinned preferences, has it, or env itself without a pin: what a backend renders with while it keeps the system's environment for later changes.
func Pinned(env Environment, pin func(Environment) Environment) Environment {
	if pin != nil {
		return pin(env)
	}
	return env
}
