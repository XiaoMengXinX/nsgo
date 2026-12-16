package core

import (
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// Env is the environment as signals, one per part, so a binding runs
// again only when a part it read changes.
type Env struct {
	owner                                          *Scope
	lazy, probed                                   driver.EnvLazy
	network                                        *networkState
	deviceName, deviceModel                        *Signal[string]
	hardwareConcurrency                            *Signal[int]
	deviceMemoryGB                                 *Signal[float32]
	window                                         *Signal[Size]
	safe, titleBar                                 *Signal[Edges]
	menuButton                                     *Signal[Bounds]
	maximized                                      *Signal[bool]
	fullScreen                                     *Signal[bool]
	canFullScreen                                  *Signal[bool]
	minimized                                      *Signal[bool]
	windowFrame                                    *Signal[WindowFrame]
	nativeWindow                                   *Signal[NativeHandle]
	portalParent                                   *Signal[string]
	keyboard                                       *Signal[Points]
	keyboardDuration                               *Signal[time.Duration]
	dark, reduce, reader                           *Signal[bool]
	contrast                                       *Signal[bool]
	captions, monoAudio, differentiateWithoutColor *Signal[bool]
	dimFlashingLights, switchControl               *Signal[bool]
	screenColor, speech                            *Signal[bool]
	audio, speak, gamepads                         *Signal[bool]
	gpu                                            *Signal[bool]
	audioSchedule                                  *Signal[bool]
	hapticPatterns                                 *Signal[bool]
	clipboardItems                                 *Signal[bool]
	clipboardFiles                                 *Signal[bool]
	nowPlaying                                     *Signal[bool]
	camera                                         *Signal[bool]
	scanCode                                       *Signal[bool]
	cameraPreview                                  *Signal[bool]
	cameras                                        *Signal[*cameraList]
	discoverServices                               *Signal[bool]
	canSendInput                                   *Signal[bool]
	webInputFeatures                               *Signal[driver.WebInputFeatures]
	canLockPointer                                 *Signal[bool]
	canLookUp                                      *Signal[bool]
	canQuickLook                                   *Signal[bool]
	canDockPanels                                  *Signal[bool]
	windowCapabilities                             *Signal[WindowCapabilities]
	level, place                                   *Signal[bool]
	workspaces                                     *Signal[bool]
	hasWebView                                     *Signal[bool]
	isolatedWebDataStore                           *Signal[bool]
	webViewCapabilities                            *Signal[WebViewCapabilities]
	configured                                     bool
	appleSignIn                                    *Signal[bool]
	miniSignIn                                     *Signal[bool]
	miniAPIs                                       *Signal[MiniProgramAPI]
	purchases                                      *Signal[bool]
	ageRange                                       *Signal[bool]
	canRequestReview                               *Signal[bool]
	gameServices                                   *Signal[bool]
	cloudStorage                                   *Signal[bool]
	scheduled                                      *Signal[bool]
	notificationActions                            *Signal[bool]
	notificationReply                              *Signal[bool]
	notificationSound                              *Signal[bool]
	notificationIcon, notificationImage            *Signal[bool]
	transparent, taskbar                           *Signal[bool]
	excludeCapture                                 *Signal[bool]
	fontScale, ratio                               *Signal[float32]
	// locale and systemRTL are the platform's or the host's; forced is
	// the locale Scope.SetLocale forces.
	locale, forced *Signal[string]
	settings       *Signal[LocaleSettings]
	displays       *Signal[*displayList]
	display        *Signal[DisplayInfo]
	systemRTL      *Signal[bool]
	language       *Memo[string]
	rtl            *Memo[bool]
	os             *Signal[OS]
	version        *Signal[OSVersion]
	displayServer  *Signal[string]
	idiom          *Signal[Idiom]
	pointer        *Signal[Pointer]
	lifecycle      *Signal[Lifecycle]
	systemWakes    *Signal[int]
	thermal        *Signal[ThermalState]
	lowPower       *Signal[LowPowerMode]
	battery        *Signal[Battery]
	appClip        *Signal[bool]
	openedURL      *Signal[string]
	installChannel *Signal[string]
	appearance     *Signal[Appearance]
	// accent is the system's accent color, 0 where the platform reports none.
	accent *Signal[Color]
	// dynamic is the system's dynamic colors, nil where it has none.
	dynamic *Signal[*DynamicColors]

	launchedAtLogin *Signal[bool]
	// frontmost is the application in front, and canReadFrontmost says the platform follows it, which only Scope.FrontmostApp and Scope.CanReadFrontmostApp read, as Access holds them; canReadIdleTime says the platform answers the user's idle time, which only Scope.IdleTime and Scope.CanReadIdleTime read; canWatchPointer says the platform observes global pointer events, which only Scope.WatchPointer and Scope.CanWatchPointer read.
	frontmost         *Signal[FrontmostAppInfo]
	canReadFrontmost  *Signal[bool]
	canReadIdleTime   *Signal[bool]
	canWatchPointer   *Signal[bool]
	canStartDrag      *Signal[bool]
	customCursor      *Signal[bool]
	canRenderDrawings *Signal[bool]
	wideColor         *Signal[bool]
	secureRandom      *Signal[bool]
	// systemDark is the system's appearance, which a forced one hides, except
	// when barAppearance is set (for a tray icon's view, which sits in the OS
	// menu bar, taskbar or top bar rather than the app's own chrome).
	systemDark       bool
	barAppearance    bool
	material         *Signal[WindowMaterial]
	appleKeys        *Signal[bool]
	hardwareKeyboard *Signal[bool]
	keyCodeNames     *Signal[map[string]string]
	tokens           *Signal[hostColors]
	// geometry is the fold geometry Tree.Resize sets; shown is it with each region's safe area.
	geometry             *Signal[Geometry]
	shown                *Memo[Geometry]
	verticalBar          *Signal[VerticalBarEdge]
	interfaceOrientation *Signal[Orientation]
	// clear is whether the window or panel draws nothing of its own now (WindowTransparent), apart from transparent, whether the platform can make the scope's window so.
	clear *Signal[bool]
	// headers are the system header's heights, which only the tree reads.
	headers [2]Points
	// simulated is whether the OS is one the platform imitates (driver.Environment.Simulated), settled as the app starts.
	simulated bool
	// i18nState holds per-surface runtime translation overlays managed by package i18n.
	i18nState any
}

type displayList struct{ values []DisplayInfo }

type cameraList struct{ values []CameraDevice }

//go:noinline
func newFalseSignal(cx *Scope) *Signal[bool] { return NewSignal(cx, false) }

// newEnv makes an environment owned by cx. A window's shares what the
// app sets for all of them with the first's, app.
func newEnv(cx *Scope, app *Env) *Env {
	f := func() *Signal[bool] { return newFalseSignal(cx) }
	e := &Env{
		owner:                     cx,
		deviceName:                NewSignal(cx, ""),
		deviceModel:               NewSignal(cx, ""),
		hardwareConcurrency:       NewSignal(cx, 0),
		deviceMemoryGB:            NewSignal(cx, float32(0)),
		window:                    NewSignal(cx, Size{}),
		geometry:                  NewSignalFunc(cx, driver.Divide(Size{}, nil), Geometry.Equal),
		verticalBar:               NewSignal(cx, VerticalBarUnspecified),
		interfaceOrientation:      NewSignal(cx, Orientation(0)),
		safe:                      NewSignal(cx, Edges{}),
		titleBar:                  NewSignal(cx, Edges{}),
		menuButton:                NewSignal(cx, Bounds{}),
		maximized:                 f(),
		fullScreen:                f(),
		canFullScreen:             f(),
		minimized:                 f(),
		windowFrame:               NewSignal(cx, WindowFrame{}),
		nativeWindow:              NewSignal(cx, NativeHandle{}),
		portalParent:              NewSignal(cx, ""),
		keyboard:                  NewSignal(cx, Points(0)),
		keyboardDuration:          NewSignal(cx, 250*time.Millisecond),
		dark:                      f(),
		reduce:                    f(),
		contrast:                  f(),
		systemRTL:                 f(),
		reader:                    f(),
		captions:                  f(),
		monoAudio:                 f(),
		differentiateWithoutColor: f(),
		dimFlashingLights:         f(),
		switchControl:             f(),
		screenColor:               f(),
		speech:                    f(),
		clipboardItems:            f(),
		clipboardFiles:            f(),
		audio:                     f(),
		audioSchedule:             f(),
		hapticPatterns:            f(),
		nowPlaying:                f(),
		speak:                     f(),
		gamepads:                  f(),
		gpu:                       f(),
		camera:                    f(),
		scanCode:                  f(),
		cameraPreview:             f(),
		cameras:                   NewSignal(cx, &cameraList{}),
		discoverServices:          f(),
		canSendInput:              f(),
		webInputFeatures:          NewSignal(cx, driver.WebInputFeatures(0)),
		canLockPointer:            f(),
		canLookUp:                 f(),
		canQuickLook:              f(),
		canDockPanels:             f(),
		windowCapabilities:        NewSignal(cx, WindowCapabilities{}),
		level:                     f(),
		place:                     f(),
		workspaces:                f(),
		hasWebView:                f(),
		isolatedWebDataStore:      f(),
		webViewCapabilities:       NewSignal(cx, WebViewCapabilities{}),
		appleSignIn:               f(),
		miniSignIn:                f(),
		miniAPIs:                  NewSignal(cx, MiniProgramAPI(0)),
		purchases:                 f(),
		ageRange:                  f(),
		canRequestReview:          f(),
		gameServices:              f(),
		cloudStorage:              f(),
		scheduled:                 f(),
		notificationActions:       f(),
		notificationReply:         f(),
		notificationSound:         f(),
		notificationIcon:          f(),
		notificationImage:         f(),
		transparent:               f(),
		taskbar:                   f(),
		excludeCapture:            f(),
		fontScale:                 NewSignal(cx, float32(1)),
		ratio:                     NewSignal(cx, float32(1)),
		locale:                    NewSignal(cx, ""),
		forced:                    NewSignal(cx, ""),
		settings:                  NewSignal(cx, LocaleSettings{}),
		displays:                  NewSignal(cx, &displayList{}),
		display:                   NewSignal(cx, DisplayInfo{}),
		os:                        NewSignal(cx, OS("")),
		version:                   NewSignal(cx, OSVersion{}),
		displayServer:             NewSignal(cx, ""),
		idiom:                     NewSignal(cx, IdiomPhone),
		pointer:                   NewSignal(cx, PointerCoarse),
		lifecycle:                 NewSignal(cx, LifecycleActive),
		thermal:                   NewSignal(cx, ThermalUnknown),
		lowPower:                  NewSignal(cx, LowPowerUnknown),
		battery:                   NewSignal(cx, Battery{}),
		appClip:                   f(),
		openedURL:                 NewSignal(cx, ""),
		installChannel:            NewSignal(cx, ""),
		launchedAtLogin:           f(),
		frontmost:                 NewSignal(cx, FrontmostAppInfo{}),
		canReadFrontmost:          f(),
		canReadIdleTime:           f(),
		canWatchPointer:           f(),
		canStartDrag:              f(),
		customCursor:              f(),
		canRenderDrawings:         f(),
		wideColor:                 f(),
		secureRandom:              NewSignal(cx, true),
		appearance:                NewSignal(cx, AppearanceSystem),
		accent:                    NewSignal(cx, Color(0)),
		dynamic:                   NewSignalFunc(cx, (*DynamicColors)(nil), sameDynamicColors),
		appleKeys:                 f(),
		hardwareKeyboard:          f(),
		keyCodeNames:              NewSignalFunc(cx, map[string]string(nil), maps.Equal[map[string]string]),
		material:                  NewSignal(cx, WindowMaterialNone),
		clear:                     f(),
		tokens:                    NewSignalFunc(cx, hostColors{}, nil),
	}
	if app != nil {
		e.forced, e.appearance, e.tokens = app.forced, app.appearance, app.tokens
		e.network = app.network
		e.systemWakes = app.systemWakes
	} else {
		e.network = newNetworkState(cx)
		e.systemWakes = NewSignal(cx, 0)
	}
	e.shown = NewMemoFunc(cx, func() Geometry {
		g := e.geometry.Get().Clone()
		safe, size := e.safe.Get(), e.window.Get()
		for i := range g.Regions {
			g.Regions[i].SafeArea = regionSafeArea(g.Regions[i].Frame, safe, size)
		}
		return g
	}, Geometry.Equal)
	e.language = NewMemo(cx, func() string {
		locale := e.Locale()
		if match := surfaceLanguageMatch.Load(); match != nil {
			return (*match)(e.owner, locale)
		}
		if match := languageMatch.Load(); match != nil {
			return (*match)(locale)
		}
		return ""
	})
	// The app lays out in the direction of the language it shows, else of
	// the locale it forces, else as the system does.
	e.rtl = NewMemo(cx, func() bool {
		if lang := e.language.Get(); lang != "" {
			return rightToLeft(lang)
		}
		if forced := e.forced.Get(); forced != "" {
			return rightToLeft(forced)
		}
		return e.systemRTL.Get()
	})
	return e
}

// Env returns the environment of the window cx is in: its size, scale
// and safe area are the window's, and what the app forces is every
// window's.
func (cx *Scope) Env() *Env {
	rt := cx.rt
	if rt.env == nil {
		root := cx
		for root.parent != nil {
			root = root.parent
		}
		rt.env = newEnv(root, nil)
	}
	if t := cx.surf; t != nil && t != rt.tree {
		if t.env == nil {
			t.env = newEnv(t.root, rt.env)
		}
		return t.env
	}
	return rt.env
}

func (e *Env) set(v Environment) {
	if v.FontScale <= 0 {
		v.FontScale = 1
	}
	if v.PixelRatio <= 0 {
		v.PixelRatio = 1
	}
	if v.KeyboardDuration <= 0 {
		v.KeyboardDuration = 250 * time.Millisecond
	}
	e.lazy = v.Lazy
	e.safe.Set(v.SafeArea)
	e.titleBar.Set(v.TitleBar)
	e.menuButton.Set(v.MenuButton)
	e.maximized.Set(v.Maximized)
	e.fullScreen.Set(v.FullScreen)
	e.canFullScreen.Set(v.CanFullScreen)
	e.minimized.Set(v.Minimized)
	e.windowFrame.Set(v.WindowFrame)
	e.nativeWindow.Set(v.NativeWindow)
	e.portalParent.Set(v.PortalParent)
	e.keyboard.Set(v.KeyboardHeight)
	e.keyCodeNames.Set(maps.Clone(v.KeyCodeNames))
	e.keyboardDuration.Set(v.KeyboardDuration)
	e.systemDark = v.Dark
	e.dark.Set(e.shownDark())
	e.accent.Set(v.AccentColor)
	var dynamic *DynamicColors
	if v.DynamicColors != nil {
		d := *v.DynamicColors
		dynamic = &d
	}
	e.dynamic.Set(dynamic)
	e.reduce.Set(v.ReduceMotion)
	e.contrast.Set(v.IncreaseContrast)
	e.systemRTL.Set(v.RTL)
	e.reader.Set(v.ScreenReader)
	e.captions.Set(v.Captions)
	e.monoAudio.Set(v.MonoAudio)
	e.differentiateWithoutColor.Set(v.DifferentiateWithoutColor)
	e.dimFlashingLights.Set(v.DimFlashingLights)
	e.switchControl.Set(v.SwitchControl)
	e.clipboardItems.Set(v.ClipboardItems)
	e.clipboardFiles.Set(v.ClipboardFiles)
	e.gamepads.Set(v.Gamepads)
	e.canSendInput.Set(v.CanSendInput)
	e.webInputFeatures.Set(v.WebInputFeatures)
	e.canLockPointer.Set(v.CanLockPointer)
	e.canLookUp.Set(v.CanLookUp)
	e.level.Set(v.CanSetWindowLevel)
	e.place.Set(v.CanPlaceWindows)
	var wc WindowCapabilities
	if !v.Simulated {
		wc = v.WindowCapabilities
		wc.DockPanels = v.CanDockPanels || v.WindowCapabilities.DockPanels
	}
	e.canDockPanels.Set(wc.DockPanels)
	e.windowCapabilities.Set(wc)
	e.workspaces.Set(v.CanSetWindowWorkspaces)
	e.configured = true
	e.hasWebView.Set(v.HasWebView)
	var wvc WebViewCapabilities
	if v.HasWebView {
		wvc = v.WebViewCapabilities
		wvc.IsolatedDataStore = v.HasIsolatedWebDataStore || v.WebViewCapabilities.IsolatedDataStore
	}
	e.isolatedWebDataStore.Set(wvc.IsolatedDataStore)
	e.webViewCapabilities.Set(wvc)
	e.appleSignIn.Set(v.SignInWithApple)
	e.miniSignIn.Set(v.MiniProgramSignIn)
	e.miniAPIs.Set(v.MiniProgramAPIs)
	e.transparent.Set(v.CanMakeWindowsTransparent)
	e.taskbar.Set(v.CanSkipTaskbar)
	e.excludeCapture.Set(v.CanExcludeFromCapture)
	e.fontScale.Set(v.FontScale)
	e.ratio.Set(v.PixelRatio)
	e.locale.Set(v.Locale)
	e.settings.Set(v.LocaleSettings)
	if !slices.Equal(e.displays.GetUntracked().values, v.Displays) {
		e.displays.Set(&displayList{values: slices.Clone(v.Displays)})
	}
	var display DisplayInfo
	if v.DisplayID != "" {
		if i := slices.IndexFunc(v.Displays, func(d DisplayInfo) bool { return d.ID == v.DisplayID }); i >= 0 {
			display = v.Displays[i]
		}
	}
	e.display.Set(display)
	e.os.Set(v.OS)
	e.version.Set(v.OSVersion)
	e.displayServer.Set(v.DisplayServer)
	e.appleKeys.Set(!v.Simulated && (v.OS == OSMacOS || v.OS == OSIOS) || v.AppleKeyboard)
	e.hardwareKeyboard.Set(hasHardwareKeyboard(v))
	e.idiom.Set(v.Idiom)
	e.pointer.Set(pointerOf(v))
	e.lifecycle.Set(v.Lifecycle)
	e.thermal.Set(v.ThermalState)
	e.lowPower.Set(v.LowPowerMode)
	e.appClip.Set(v.AppClip)
	e.openedURL.Set(v.OpenedURL)
	e.installChannel.Set(v.InstallChannel)
	e.launchedAtLogin.Set(v.LaunchedAtLogin)
	e.canReadFrontmost.Set(v.CanReadFrontmostApp)
	e.canReadIdleTime.Set(v.CanReadIdleTime && !v.Simulated)
	e.canWatchPointer.Set(v.CanWatchPointer && !v.Simulated)
	e.canStartDrag.Set(supportsDragSession(v))
	e.customCursor.Set(supportsCustomCursor(v))
	e.canRenderDrawings.Set(v.CanRenderDrawings)
	e.wideColor.Set(v.WideColor)
	e.secureRandom.Set(!v.WeakRandom)
	e.material.Set(v.WindowMaterial)
	e.clear.Set(v.WindowTransparent)
	e.verticalBar.Set(v.VerticalBarEdge)
	e.interfaceOrientation.Set(driver.SingleOrientation(v.InterfaceOrientation))
	e.headers = [2]Points{v.HeaderHeight, max(v.LargeHeaderHeight, v.HeaderHeight)}
	e.simulated = v.Simulated
	if eager := ^v.Lazy; eager != 0 {
		e.applyGroup(eager, v, false)
	}
}

func (e *Env) resolve(group driver.EnvLazy) {
	if e.lazy&group == 0 || e.probed&group != 0 {
		return
	}
	if e.owner == nil || e.owner.rt.envProbe == nil {
		return
	}
	e.probed |= group
	e.lazy &^= group
	var surfaceID uint32
	var v Environment
	t := e.owner.tree()
	if t != nil {
		surfaceID = t.id
		v = t.reported
	}
	e.owner.rt.envProbe.ProbeEnv(surfaceID, group, &v)
	if t != nil {
		t.reported.MergeLazy(group, v)
	}
	e.applyGroup(group, v, true)
}

func (e *Env) applyGroup(group driver.EnvLazy, v Environment, seed bool) {
	setBool := func(s *Signal[bool], val bool) {
		if seed {
			s.seed(val)
		} else {
			s.Set(val)
		}
	}
	if group&driver.EnvLazyDevice != 0 {
		if seed {
			e.deviceName.seed(v.DeviceName)
			e.deviceModel.seed(v.DeviceModel)
			e.hardwareConcurrency.seed(v.HardwareConcurrency)
			e.deviceMemoryGB.seed(v.DeviceMemoryGB)
		} else {
			e.deviceName.Set(v.DeviceName)
			e.deviceModel.Set(v.DeviceModel)
			e.hardwareConcurrency.Set(v.HardwareConcurrency)
			e.deviceMemoryGB.Set(v.DeviceMemoryGB)
		}
	}
	if group&driver.EnvLazyScreenColor != 0 {
		setBool(e.screenColor, v.ScreenColor)
	}
	if group&driver.EnvLazySpeech != 0 {
		setBool(e.speech, v.Speech)
		setBool(e.speak, v.Speak)
	}
	if group&driver.EnvLazyAudio != 0 {
		setBool(e.audio, v.Audio)
		setBool(e.audioSchedule, v.Audio && v.AudioSchedule)
		if seed && e.owner != nil && e.owner.rt.audio != nil {
			e.owner.rt.audio.otherAudio.seed(v.OtherAudioPlaying)
		}
	}
	if group&driver.EnvLazyMedia != 0 {
		setBool(e.hapticPatterns, v.HapticPatterns)
		setBool(e.nowPlaying, v.NowPlaying)
	}
	if group&driver.EnvLazyGPU != 0 {
		setBool(e.gpu, v.GPU)
	}
	if group&driver.EnvLazyCamera != 0 {
		setBool(e.camera, v.Camera)
		setBool(e.scanCode, v.ScanCode)
		setBool(e.cameraPreview, v.CameraPreview)
		if seed {
			e.cameras.seed(&cameraList{values: slices.Clone(v.Cameras)})
		} else if !slices.Equal(e.cameras.GetUntracked().values, v.Cameras) {
			e.cameras.Set(&cameraList{values: slices.Clone(v.Cameras)})
		}
	}
	if group&driver.EnvLazyDiscovery != 0 {
		setBool(e.discoverServices, v.DiscoverServices)
	}
	if group&driver.EnvLazyQuickLook != 0 {
		setBool(e.canQuickLook, v.CanQuickLook)
	}
	if group&driver.EnvLazyStore != 0 {
		setBool(e.purchases, v.Purchases)
		setBool(e.ageRange, v.AgeRange)
		setBool(e.canRequestReview, v.CanRequestReview)
		setBool(e.gameServices, v.CanUseGameServices)
	}
	if group&driver.EnvLazyCloud != 0 {
		setBool(e.cloudStorage, v.CloudStorage)
	}
	if group&driver.EnvLazyNotifications != 0 {
		setBool(e.scheduled, v.ScheduledNotifications)
		setBool(e.notificationActions, v.NotificationActions)
		setBool(e.notificationReply, v.NotificationReply)
		setBool(e.notificationSound, v.NotificationSound)
		setBool(e.notificationIcon, v.NotificationIcon)
		setBool(e.notificationImage, v.NotificationImage)
	}
	if group&driver.EnvLazyBattery != 0 {
		if seed {
			e.battery.seed(v.Battery)
		} else {
			e.battery.Set(v.Battery)
		}
	}
	if group&driver.EnvLazyFrontmost != 0 {
		if seed {
			e.frontmost.seed(v.FrontmostApp)
		} else {
			e.frontmost.Set(v.FrontmostApp)
		}
	}
}

// DeviceName returns the name the user gave the device, such as "Ada's MacBook Pro", as the system's settings show it; it is empty on the web and where the platform keeps it private, as iOS does from apps without Apple's user-assigned device name entitlement.
func (e *Env) DeviceName() string {
	e.resolve(driver.EnvLazyDevice)
	return e.deviceName.Get()
}

// DeviceModel returns the device's hardware model: its model identifier on Apple's platforms, such as "iPhone15,2" or "Mac15,7", its maker and model on Android, such as "Google Pixel 8", and the firmware's product name on Windows and Linux; it is empty on the web and where the hardware names none.
func (e *Env) DeviceModel() string {
	e.resolve(driver.EnvLazyDevice)
	return e.deviceModel.Get()
}

// HardwareConcurrency returns the number of logical CPU cores available to the device: runtime.NumCPU on native targets and navigator.hardwareConcurrency on the web, or 0 when unavailable.
func (e *Env) HardwareConcurrency() int {
	e.resolve(driver.EnvLazyDevice)
	return e.hardwareConcurrency.Get()
}

// DeviceMemoryGB returns the device's approximate physical memory in gigabytes: physical RAM in GiB on native targets and navigator.deviceMemory on the web, or 0 when unavailable.
func (e *Env) DeviceMemoryGB() float32 {
	e.resolve(driver.EnvLazyDevice)
	return e.deviceMemoryGB.Get()
}

// ThermalState returns the system's thermal pressure, or ThermalUnknown when the system does not report it.
func (e *Env) ThermalState() ThermalState { return e.thermal.Get() }

// LowPowerMode reports whether the system's energy-saving mode is on, or LowPowerUnknown when the system does not report it.
func (e *Env) LowPowerMode() LowPowerMode { return e.lowPower.Get() }

// Battery returns the device's charge and charging state, or a Battery whose State is BatteryUnknown where the system reports none. A view that reads it follows each change; Scope.OnBatteryChange reports them to a callback.
func (e *Env) Battery() Battery {
	e.resolve(driver.EnvLazyBattery)
	return e.battery.Get()
}

// Window returns the surface's size.
func (e *Env) Window() Size { return e.window.Get() }

// Geometry returns how a fold or hinge divides the surface: its usable regions, each with the safe area that falls in it, and the obstructions between them, in the surface's coordinates and measured at Window's size, which it changes with; and how far the device's hinge is open (State, Angle), whether or not an obstruction lies on the surface, as on a cover display or a screen opened flat. A surface without a fold, as on every target but Android and iOS 27.1, has one region, no obstructions and HingeUnknown. Core lays nothing out by it: an app or component reads it and chooses its own panes.
func (e *Env) Geometry() Geometry { return e.shown.Get().Clone() }

// VerticalBarEdge returns the edge the system chose for a vertical bar, such as a tab bar drawn down a side, where it may place one, as iOS 27.1 does; VerticalBarUnspecified elsewhere.
func (e *Env) VerticalBarEdge() VerticalBarEdge { return e.verticalBar.Get() }

// InterfaceOrientation returns the surface's current interface orientation:
// one of OrientationPortrait, OrientationPortraitUpsideDown,
// OrientationLandscapeLeft or OrientationLandscapeRight, or 0 where the
// platform reports none (as on desktops). Naming follows UIKit's
// UIInterfaceOrientation: OrientationLandscapeLeft has the device's natural
// bottom (home edge) on the left and natural top (camera/notch) on the right;
// OrientationLandscapeRight has the natural bottom on the right and natural top
// on the left. Bindings that read it update on rotation alongside Window and
// SafeArea.
func (e *Env) InterfaceOrientation() Orientation { return e.interfaceOrientation.Get() }

// regionSafeArea is the part of safe, the surface's safe area at size, that falls in a region's frame, as insets of the region.
func regionSafeArea(f Bounds, safe Edges, size Size) Edges {
	inset := func(v, length Points) Points { return min(max(v, 0), length) }
	return Edges{
		Top:    inset(safe.Top-f.Origin.Y, f.Size.Height),
		Right:  inset(f.Origin.X+f.Size.Width-(size.Width-safe.Right), f.Size.Width),
		Bottom: inset(f.Origin.Y+f.Size.Height-(size.Height-safe.Bottom), f.Size.Height),
		Left:   inset(safe.Left-f.Origin.X, f.Size.Width),
	}
}

// SafeArea returns the insets system UI covers on each edge.
func (e *Env) SafeArea() Edges { return e.safe.Get() }

// SupportsGPU reports whether this target and device can host a gpu.View
// (docs/architecture/gpu.md).
func (e *Env) SupportsGPU() bool {
	e.resolve(driver.EnvLazyGPU)
	return e.gpu.Get()
}

// KeyboardHeight returns how much of the bottom the keyboard covers.
func (e *Env) KeyboardHeight() Points { return e.keyboard.Get() }

// TitleBar returns what a hidden desktop title bar covers: the core's
// part of desktop.TitleBar, which apps use.
func (e *Env) TitleBar() Edges { return e.titleBar.Get() }

// MenuButton returns the frame of the buttons a mini game's host keeps over the screen, in the surface's points, or the zero Bounds where there are none: the core's part of miniprogram.MenuButton, which apps use.
func (e *Env) MenuButton() Bounds { return e.menuButton.Get() }

// Maximized reports whether the window is maximized or zoomed: the
// core's part of desktop.Maximized, which apps use.
func (e *Env) Maximized() bool { return e.maximized.Get() }

// FullScreen reports whether the window is in full screen: the core's
// part of desktop.FullScreen, which apps use.
func (e *Env) FullScreen() bool { return e.fullScreen.Get() }

// CanFullScreen reports whether SetFullScreen and ToggleFullScreen can put the surface in full screen: the core's part of desktop.CanFullScreen, which apps use.
func (e *Env) CanFullScreen() bool { return e.canFullScreen.Get() }

// Minimized reports whether the window is minimized: the core's part of desktop.Minimized, which apps use.
func (e *Env) Minimized() bool { return e.minimized.Get() }

// WindowFrame returns where the window is and how large: the core's part
// of desktop.Frame, which apps use.
func (e *Env) WindowFrame() WindowFrame { return e.windowFrame.Get() }

// NativeWindow returns the identity on its platform of the window cx is in, tracked, and false where it has none: the core's part of desktop.NativeWindow and Window.NativeHandle, which apps use.
func (e *Env) NativeWindow() (NativeHandle, bool) {
	h := e.nativeWindow.Get()
	return h, h.Kind != NativeHandleNone
}

// PortalParent returns the XDG desktop portal parent_window identifier of the window cx is in, tracked, or "" where none applies: the core's part of desktop.PortalParent and Window.PortalParent, which apps use.
func (e *Env) PortalParent() string { return e.portalParent.Get() }

// CanSetWindowLevel reports whether SetWindowLevel stacks the scope's desktop window: the core's part of desktop.CanSetWindowLevel, which apps use.
func (e *Env) CanSetWindowLevel() bool { return e.level.Get() }

// CanPlaceWindows reports whether SetWindowFrame places the scope's window where it says, an Android overlay's included: the core's part of desktop.CanPlaceWindows, which apps use.
func (e *Env) CanPlaceWindows() bool { return e.place.Get() }

// CanDockPanels reports whether desktop.PanelOptions.Dock can attach a panel to a display's usable edge. Wayland needs gtk4-layer-shell and a compositor implementing layer-shell; an explicit display must still be connected.
func (e *Env) CanDockPanels() bool { return e.canDockPanels.Get() }

// WindowCapabilities reports what desktop windows and panels the app opens can do on this platform and session, known from startup even in the app's own scope or a tray icon's before any window opens: the core's part of desktop.Capabilities, which apps use.
func (e *Env) WindowCapabilities() WindowCapabilities { return e.windowCapabilities.Get() }

// CanSetWindowWorkspaces reports whether SetWindowWorkspaces puts the scope's desktop window on the workspaces it names: the core's part of desktop.CanSetWindowWorkspaces, which apps use.
func (e *Env) CanSetWindowWorkspaces() bool { return e.workspaces.Get() }

// KeyboardDuration returns how long the keyboard takes to move.
func (e *Env) KeyboardDuration() time.Duration { return e.keyboardDuration.Get() }

// shownDark is whether the surface shows dark: a tray icon's view follows
// the bar it sits in as reported by the platform, while other surfaces
// follow SetAppearance when forced, else the system's appearance.
func (e *Env) shownDark() bool {
	if e.barAppearance {
		return e.systemDark
	}
	switch e.appearance.GetUntracked() {
	case AppearanceLight:
		return false
	case AppearanceDark:
		return true
	}
	return e.systemDark
}

// Dark reports whether the app shows dark: the appearance Scope.SetAppearance
// forces, else the system's.
func (e *Env) Dark() bool { return e.dark.Get() }

// AccentColor returns the system's accent color, or 0 where the platform
// reports none. It follows live system changes; DefaultTheme adopts it when
// an app sets no theme of its own.
func (e *Env) AccentColor() Color { return e.accent.Get() }

// DynamicColors returns the system's color scheme taken from the wallpaper, Material You's on Android 12 and later, in light and dark, and whether the device has one; elsewhere it has none. It follows a new wallpaper or system colors; a theme takes them with Theme.Dynamic.
func (e *Env) DynamicColors() (DynamicColors, bool) {
	if d := e.dynamic.Get(); d != nil {
		return *d, true
	}
	return DynamicColors{}, false
}

func sameDynamicColors(a, b *DynamicColors) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Appearance returns the appearance Scope.SetAppearance forces, or
// AppearanceSystem.
func (e *Env) Appearance() Appearance { return e.appearance.Get() }

// FontScale returns the user's text size multiplier.
func (e *Env) FontScale() float32 { return e.fontScale.Get() }

// ReduceMotion reports whether the user asked for less motion.
func (e *Env) ReduceMotion() bool { return e.reduce.Get() }

// IncreaseContrast reports whether the user asked the system for stronger contrast, such as macOS Increase Contrast or a Windows contrast theme.
func (e *Env) IncreaseContrast() bool { return e.contrast.Get() }

// ScreenReader reports whether a screen reader is running.
func (e *Env) ScreenReader() bool { return e.reader.Get() }

// Captions reports whether the user enabled closed captions or subtitles system-wide.
func (e *Env) Captions() bool { return e.captions.Get() }

// MonoAudio reports whether the user asked the system to combine stereo audio channels into mono.
func (e *Env) MonoAudio() bool { return e.monoAudio.Get() }

// DifferentiateWithoutColor reports whether the user asked apps not to rely on color alone to convey information.
func (e *Env) DifferentiateWithoutColor() bool { return e.differentiateWithoutColor.Get() }

// DimFlashingLights reports whether the user asked to dim or reduce flashing and strobing content.
func (e *Env) DimFlashingLights() bool { return e.dimFlashingLights.Get() }

// SwitchControl reports whether a switch control or switch access assistive service is running.
func (e *Env) SwitchControl() bool { return e.switchControl.Get() }

// CanPickScreenColor reports whether Scope.PickScreenColor works here:
// macOS, Windows, Linux where the desktop Screenshot portal is available,
// and browsers with an EyeDropper.
func (e *Env) CanPickScreenColor() bool {
	e.resolve(driver.EnvLazyScreenColor)
	return e.screenColor.Get()
}

// CanRecognizeSpeech reports whether Scope.StartSpeech recognizes speech
// here: macOS and iOS (not tvOS or watchOS).
func (e *Env) CanRecognizeSpeech() bool {
	e.resolve(driver.EnvLazySpeech)
	return e.speech.Get()
}

// CanPlayAudio reports whether the platform plays the audio package's sounds and players; elsewhere they fail with AudioUnavailable without asking it.
func (e *Env) CanPlayAudio() bool {
	e.resolve(driver.EnvLazyAudio)
	return e.audio.Get()
}

// CanScheduleAudio reports whether the platform schedules audio.Sound playback at a requested time.
func (e *Env) CanScheduleAudio() bool {
	e.resolve(driver.EnvLazyAudio)
	return e.audioSchedule.Get()
}

// CanPlayHapticPattern reports whether the platform can play timed haptics.
func (e *Env) CanPlayHapticPattern() bool {
	e.resolve(driver.EnvLazyMedia)
	return e.hapticPatterns.Get()
}

// CanShowNowPlaying reports whether the system presents the app's Now Playing information.
func (e *Env) CanShowNowPlaying() bool {
	e.resolve(driver.EnvLazyMedia)
	return e.nowPlaying.Get()
}

// CanSpeak reports whether Scope.Speak speaks text here: macOS, iOS, tvOS, watchOS, Android, Windows, the web where the browser has speechSynthesis, and Linux where speech-dispatcher is installed. Elsewhere an utterance fails with SpeakUnavailable without asking the platform.
func (e *Env) CanSpeak() bool {
	e.resolve(driver.EnvLazySpeech)
	return e.speak.Get()
}

// SupportsGamepads reports whether package gamepad reads game controllers here: macOS, iOS, Windows, Linux, Android and the web.
func (e *Env) SupportsGamepads() bool { return e.gamepads.Get() }

// CanTakePhoto reports whether Scope.TakePhoto shows a camera here: iOS and Android devices with one, HarmonyOS, mobile mini programs, browsers on touch screens, and the desktops where Scope.ScanCode has a camera: macOS and Windows machines with one, and Linux desktops with the Camera portal and GStreamer pipewiresrc.
func (e *Env) CanTakePhoto() bool {
	e.resolve(driver.EnvLazyCamera)
	return e.camera.Get()
}

// CanScanCode reports whether Scope.ScanCode shows a camera that reads codes here: macOS and iOS devices with a camera (not the simulator), Android devices with one whose app's manifest asks for CAMERA (nsgo.yaml's android.permissions), Windows machines with a camera, Linux desktops with the Camera portal and GStreamer pipewiresrc, and browsers with getUserMedia and BarcodeDetector.
func (e *Env) CanScanCode() bool {
	e.resolve(driver.EnvLazyCamera)
	return e.scanCode.Get()
}

// CanPreviewCamera reports whether CameraPreview shows a camera's live picture here: macOS machines with a camera. Elsewhere CameraPreview shows an empty box.
func (e *Env) CanPreviewCamera() bool {
	e.resolve(driver.EnvLazyCamera)
	return e.cameraPreview.Get()
}

// Cameras returns the cameras CameraPreview can show, in the platform's order, following devices as they connect and disconnect: macOS lists its built-in and external cameras, not Continuity or Desk View cameras, which need NSCameraUseContinuityCameraDeviceType. CameraPreview's Device "" shows the system's default camera, which may be one this list leaves out. It is empty where Env.CanPreviewCamera is false.
func (e *Env) Cameras() []CameraDevice {
	e.resolve(driver.EnvLazyCamera)
	return slices.Clone(e.cameras.Get().values)
}

// CanDiscoverServices reports whether this target supports local DNS-SD.
func (e *Env) CanDiscoverServices() bool {
	e.resolve(driver.EnvLazyDiscovery)
	return e.discoverServices.Get()
}

// CanSendInput reports whether Ref.SendInput can give a web view's page trusted input here: a primary click, text and a key without modifiers, on macOS, Windows, Linux on X11 with XTest, and iOS. CanSendWebInput says which other input it gives.
func (e *Env) CanSendInput() bool { return e.canSendInput.Get() }

// CanSendWebInput reports whether Ref.SendInput gives in to a web view's page here. macOS, Windows and Linux, where CanSendInput holds, give every input but the back and forward buttons, Linux turning the wheel in notches of 40 CSS pixels; iOS gives modifier keys with a key, and drags as a touch, but not other buttons, double clicks, hovering, the wheel or modifier keys with pointer input. It checks in as given, so a WebMove with no Button is a hover: check a drag's moves with the Button WebDown pressed, which SendInput gives them.
func (e *Env) CanSendWebInput(in WebInput) bool {
	return e.canSendInput.Get() && e.webInputFeatures.Get().Gives(in)
}

// CanLockPointer reports whether the surface supports Ref.LockPointer.
func (e *Env) CanLockPointer() bool { return e.canLockPointer.Get() }

// CanLookUp reports whether desktop.LookUp can show the system dictionary panel.
func (e *Env) CanLookUp() bool { return e.canLookUp.Get() }

// CanQuickLook reports whether desktop.QuickLook can show the system's file preview panel.
func (e *Env) CanQuickLook() bool {
	e.resolve(driver.EnvLazyQuickLook)
	return e.canQuickLook.Get()
}

// HasWebView reports whether this target provides the native or browser web
// view host used by WebView.
func (e *Env) HasWebView() bool { return e.hasWebView.Get() }

// HasIsolatedWebDataStore reports whether named WebView.DataStore profiles and
// named-store website data operations (Scope.SetWebCookiesIn, Scope.WebCookies
// with WebCookieFilter.DataStore, Scope.ClearWebsiteDataIn and
// Scope.DeleteWebsiteDataStore) isolate storage per name on this target: true
// on macOS 14+, iOS 17+, Windows and Linux; false on Android, HarmonyOS, the
// web, earlier Apple OS versions and targets without WebView. Where this is
// false, requesting a named DataStore fails closed with
// ErrWebDataStoreUnsupported (wrapping errors.ErrUnsupported) instead of
// sharing the app's default store.
func (e *Env) HasIsolatedWebDataStore() bool { return e.isolatedWebDataStore.Get() }

// WebViewCapabilities reports which WebView storage, navigation, subresource,
// custom-scheme and proxy security boundaries this target enforces. It is zero
// where HasWebView is false.
func (e *Env) WebViewCapabilities() WebViewCapabilities { return e.webViewCapabilities.Get() }

// CanSignInWithApple reports whether Scope.SignInWithApple and Scope.AppleCredentialState reach Sign in with Apple here: macOS, iOS and tvOS.
func (e *Env) CanSignInWithApple() bool { return e.appleSignIn.Get() }

// CanSignInMiniProgram reports whether SignInMiniProgram reaches the host login API.
func (e *Env) CanSignInMiniProgram() bool { return e.miniSignIn.Get() }

// HasMiniProgramAPI reports whether package miniprogram reaches every host API in api here: in a WeChat or Douyin mini program or mini game whose host has them, fewer in QQ's and Alipay's, none elsewhere, where its calls answer miniprogram.ErrUnsupported without asking the host.
func (e *Env) HasMiniProgramAPI(api MiniProgramAPI) bool {
	return api != 0 && e.miniAPIs.Get()&api == api
}

// CanPurchase reports whether Scope.Products, Purchase and the other in-app purchase services reach a store here: the App Store on macOS, iOS and tvOS, in a build nsgo.yaml's apple.purchases gives StoreKit.
func (e *Env) CanPurchase() bool {
	e.resolve(driver.EnvLazyStore)
	return e.purchases.Get()
}

// CanRequestAgeRange reports whether RequestAgeRange reaches a platform age-signals API here: Apple Declared Age Range on iOS 26+ when nsgo.yaml sets ios.declared_age_range, or Google Play Age Signals on Android when packaged.
func (e *Env) CanRequestAgeRange() bool {
	e.resolve(driver.EnvLazyStore)
	return e.ageRange.Get()
}

// CanRequestReview reports whether Scope.RequestReview can ask the platform's store for an in-app rating prompt here.
func (e *Env) CanRequestReview() bool {
	e.resolve(driver.EnvLazyStore)
	return e.canRequestReview.Get()
}

// CanUseGameServices reports whether package gameservices reaches a platform game service here: Game Center on macOS, iOS and tvOS where GameKit loads, and Google Play Games Services on Android where available. Elsewhere gameservices calls answer ErrUnsupported without asking the platform.
func (e *Env) CanUseGameServices() bool {
	e.resolve(driver.EnvLazyStore)
	return e.gameServices.Get()
}

// CanUseCloudStorage reports whether package cloud has an available cloud storage backend here: an Apple device signed into iCloud, Android with Google Play Games saved games, or a test app whose in-memory cloud store is enabled.
func (e *Env) CanUseCloudStorage() bool {
	e.resolve(driver.EnvLazyCloud)
	return e.cloudStorage.Get()
}

// CanScheduleNotifications reports whether a Notification with a later At or a Repeat is scheduled here: natively (also after the app closes) on macOS, iOS and watchOS in an app bundle, Android and Windows, and while the app or page runs on Linux and the web where Notification is available. Elsewhere (tvOS and mini programs) ShowNotification answers false for one without asking the platform.
func (e *Env) CanScheduleNotifications() bool {
	e.resolve(driver.EnvLazyNotifications)
	return e.scheduled.Get()
}

// CanNotificationActions reports whether a Notification's Actions show as its buttons: on macOS, iOS and watchOS in an app bundle, Android, Windows, and Linux where the notification server lists "actions" in its capabilities. Elsewhere (tvOS, the web and mini programs) a notification shows without them.
func (e *Env) CanNotificationActions() bool {
	e.resolve(driver.EnvLazyNotifications)
	return e.notificationActions.Get()
}

// CanNotificationReply reports whether a reply action (NotificationAction.Reply) takes typed text: on macOS, iOS and watchOS in an app bundle, Android, Windows, and Linux where the notification server lists "inline-reply" in its capabilities, as KDE Plasma's does. Elsewhere a reply action is a plain button, whose Text is "".
func (e *Env) CanNotificationReply() bool {
	e.resolve(driver.EnvLazyNotifications)
	return e.notificationReply.Get()
}

// CanNotificationSound reports whether a Notification's Sound plays: its File on macOS, iOS and watchOS in an app bundle, Android and Linux, and on Windows only in an MSIX package, its Name on Windows and Linux. Elsewhere (tvOS, the web and mini programs) a notification plays the system's default sound, if any.
func (e *Env) CanNotificationSound() bool {
	e.resolve(driver.EnvLazyNotifications)
	return e.notificationSound.Get()
}

// CanNotificationIcon reports whether a Notification's Icon shows: on macOS, iOS and watchOS in an app bundle, as its attachment when Image is empty, Android where the runtime supports it, Windows, Linux and the web where Notification is available. Elsewhere (tvOS, HarmonyOS, mini programs and the terminal) a notification shows without it.
func (e *Env) CanNotificationIcon() bool {
	e.resolve(driver.EnvLazyNotifications)
	return e.notificationIcon.Get()
}

// CanNotificationImage reports whether a Notification's Image shows: on macOS, iOS and watchOS in an app bundle, Android where the runtime supports it, Windows, and the web where the browser's Notification takes an image. Elsewhere (Linux, whose notifications have no place for one, tvOS, HarmonyOS, mini programs and the terminal) a notification shows without it.
func (e *Env) CanNotificationImage() bool {
	e.resolve(driver.EnvLazyNotifications)
	return e.notificationImage.Get()
}

// CanMakeWindowsTransparent reports whether the scope's desktop window shows what is behind it while transparent (WindowOptions.Transparent, SetWindowTransparent): the core's part of desktop.CanMakeWindowsTransparent, which apps use.
func (e *Env) CanMakeWindowsTransparent() bool { return e.transparent.Get() }

// CanSkipTaskbar reports whether WindowOptions.SkipTaskbar and SetSkipTaskbar keep the scope's desktop window off the taskbar: the core's part of desktop.CanSkipTaskbar, which apps use.
func (e *Env) CanSkipTaskbar() bool { return e.taskbar.Get() }

// CanExcludeWindowsFromCapture reports whether WindowOptions.ExcludeFromCapture, PanelOptions.ExcludeFromCapture and SetWindowExcludedFromCapture keep the scope's desktop window or panel out of screenshots, screen recordings and screen sharing: the core's part of desktop.CanExcludeWindowsFromCapture, which apps use.
func (e *Env) CanExcludeWindowsFromCapture() bool { return e.excludeCapture.Get() }

// SupportsCustomCursor reports whether the platform shows image-based custom
// cursors (Style.CursorImage): true on macOS, Windows, Linux and the web;
// false on touch platforms such as iOS and Android.
func (e *Env) SupportsCustomCursor() bool { return e.customCursor.Get() }

// CanRenderDrawings reports whether Scope.RenderDrawing plays a drawing into
// pixels off the screen here: macOS, iOS, tvOS, watchOS, Windows, Linux and
// the web. Elsewhere RenderDrawing fails with CodeUnavailable without asking
// the platform.
func (e *Env) CanRenderDrawings() bool { return e.canRenderDrawings.Get() }

// WideColor reports whether this surface can display colors outside sRGB (such
// as Display P3). It is false on Linux (Cairo is sRGB-only) and on displays or
// contexts limited to sRGB, so apps can convert wide-gamut images to sRGB
// instead of letting them clip silently.
func (e *Env) WideColor() bool { return e.wideColor.Get() }

// HasSecureRandom reports whether crypto/rand, and everything seeded from it (keys, nonces, tokens, math/rand/v2's default source), reads cryptographically secure bytes here. It is true on every target but a mini program or mini game on a host without a secure random source: Alipay, Douyin's sandbox, a Douyin base library before 2.87.0, and Douyin mini games, whose API documents none. There the app still starts, but crypto/rand serves ChaCha20 seeded from weak entropy (the time, performance.now and Math.random), which an attacker who can guess when the app started may reproduce; an app that makes secrets should make them on its server, or refuse the feature, when this is false.
func (e *Env) HasSecureRandom() bool { return e.secureRandom.Get() }

// CanStartDrag reports whether desktop.StartDrag can begin an explicit native
// desktop value drag session on this surface: true on macOS and Linux, false
// on Windows (pending OLE), mobile targets, the web and simulated environments.
func (e *Env) CanStartDrag() bool { return e.canStartDrag.Get() }

func supportsDragSession(v Environment) bool {
	if v.Simulated {
		return false
	}
	if v.CanStartDrag {
		return true
	}
	return v.OS == OSMacOS || v.OS == OSLinux
}

func supportsCustomCursor(v Environment) bool {
	if v.CustomCursor {
		return true
	}
	if v.Simulated {
		return false
	}
	switch v.OS {
	case OSMacOS, OSWindows, OSLinux, OSWeb:
		return true
	}
	return false
}

// RTL reports whether the app lays out right to left: as the language it
// shows is written (Language), else the locale it forces, else as the
// system lays out.
func (e *Env) RTL() bool { return e.rtl.Get() }

// PixelRatio returns device pixels per point.
func (e *Env) PixelRatio() float32 { return e.ratio.Get() }

// Locale returns the locale the app runs in, a BCP 47 tag: the one
// Scope.SetLocale forces, else the embedding host's, else the user's.
func (e *Env) Locale() string {
	if forced := e.forced.Get(); forced != "" {
		return forced
	}
	return e.locale.Get()
}

// LocaleSettings returns how the user reads weeks, times and measures,
// apart from the language, where the platform says: zero where it does
// not. Package i18n's Regional fills them in from the locale's region.
func (e *Env) LocaleSettings() LocaleSettings { return e.settings.Get() }

// Displays returns the reported displays in screen coordinates. Frame is the
// whole display, VisibleFrame is the area available to windows, Scale is
// device pixels per point, and Main marks the primary display. Each display's
// ID matches the platform identifier (decimal CGDirectDisplayID on macOS, GDI
// monitor device name on Windows, GDK connector name on Linux), which package
// screencapture and desktop.SetFullScreen also use. It is empty where the
// platform has no display information.
func (e *Env) Displays() []DisplayInfo { return slices.Clone(e.displays.Get().values) }

// Display reports the window's current display. Bindings that read it
// follow changes to that display and moves to a different one. It returns
// the zero DisplayInfo where the platform has no current display.
func (e *Env) Display() DisplayInfo { return e.display.Get() }

// Language returns the language the app shows: of its catalogs'
// languages, the one that suits Locale best, as SetLanguageMatch says;
// "" for an app without catalogs. Package i18n's Language, which apps use,
// reads it.
func (e *Env) Language() string { return e.language.Get() }

// shownLanguage is the language the platform says its menus in: the one
// the app shows, else the locale it runs in.
func (t *Tree) shownLanguage() string {
	e := t.root.Env()
	if lang := e.language.GetUntracked(); lang != "" {
		return lang
	}
	if forced := e.forced.GetUntracked(); forced != "" {
		return forced
	}
	return e.locale.GetUntracked()
}

var (
	languageMatch        atomic.Pointer[func(locale string) string]
	surfaceLanguageMatch atomic.Pointer[func(cx *Scope, locale string) string]
)

// SetLanguageMatch sets how the language the app shows follows its
// locale: package i18n's SetApp sets its catalog's match, nil none. It is
// set as the program initializes, for every app it runs.
func SetLanguageMatch(match func(locale string) string) {
	surfaceLanguageMatch.Store(nil)
	if match == nil {
		languageMatch.Store(nil)
		return
	}
	languageMatch.Store(&match)
}

// SetSurfaceLanguageMatch sets how the language each surface shows follows
// its locale: package i18n's SetApp sets its catalog's per-surface match,
// nil none. The callback receives the surface's root scope so runtime
// translations merged into one surface reactively update that surface's
// matched language without affecting other surfaces.
func SetSurfaceLanguageMatch(match func(cx *Scope, locale string) string) {
	languageMatch.Store(nil)
	if match == nil {
		surfaceLanguageMatch.Store(nil)
		return
	}
	surfaceLanguageMatch.Store(&match)
}

// I18nState returns the per-surface state stored on e by package i18n,
// calling init with the surface's root scope on first use if non-nil.
func (e *Env) I18nState(init func(owner *Scope) any) any {
	if e == nil {
		return nil
	}
	if e.i18nState == nil && init != nil {
		if e.owner != nil && e.owner.rt != nil {
			rt := e.owner.rt
			prev := rt.owner
			rt.owner = e.owner
			defer func() { rt.owner = prev }()
		}
		e.i18nState = init(e.owner)
	}
	return e.i18nState
}

// NotifyLanguageChanged marks e's surface changed so the next commit
// re-checks its shown language and layout direction. Package i18n calls it
// after merging runtime translations into a surface.
func (e *Env) NotifyLanguageChanged() {
	if e == nil || e.owner == nil {
		return
	}
	if t := e.owner.tree(); t != nil {
		t.changed = true
	}
}

// SetLocale makes the app run in locale, a BCP 47 tag, whatever the
// user's or the host's: the language it shows, its formats and its
// direction follow. "" follows theirs again. The app keeps the choice for
// later launches itself, as in its storage.
func (cx *Scope) SetLocale(locale string) {
	cx.Env().forced.Set(locale)
	if t := cx.tree(); t != nil {
		t.changed = true
	}
}

// rightToLeft reports whether lang, a BCP 47 tag, is written right to
// left: by its script when it names one, else by its language.
func rightToLeft(lang string) bool {
	parts := strings.Split(strings.ReplaceAll(lang, "_", "-"), "-")
	for _, p := range parts[1:] {
		if len(p) == 4 {
			switch strings.ToLower(p) {
			case "arab", "hebr", "syrc", "thaa", "nkoo", "adlm", "rohg", "mand", "samr", "mend", "yezi":
				return true
			}
			return false
		}
	}
	switch strings.ToLower(parts[0]) {
	case "ar", "arc", "ckb", "dv", "fa", "he", "iw", "ks", "ps", "sd", "syr", "ug", "ur", "yi", "lrc", "mzn", "glk":
		return true
	}
	return false
}

// OS returns the operating system.
func (e *Env) OS() OS { return e.os.Get() }

// Simulated reports whether the app runs as another OS than the platform's, as a web build does for --nsgo-os, or on an OS whose native parts it cannot reach, as a mini program does: OS is that one's, but none of its native parts are there, so the app's own views stand in for its system header, tab bar, menus and window.
func (e *Env) Simulated() bool { return e.simulated }

// host is the OS whose native parts the platform has, tracked as OS is: the web's while it simulates another. hostUntracked reads it without tracking.
func (e *Env) host() OS {
	os := e.os.Get()
	if e.simulated {
		return OSWeb
	}
	return os
}

// mobileBars reports whether the platform draws iOS's or Android's own navigation and tab bars: not on a watch, which reports iOS but draws neither, nor in a web build that runs as them.
func (e *Env) mobileBars() bool {
	os := e.host()
	return (os == OSIOS || os == OSAndroid) && e.Idiom() != IdiomWatch
}

func (e *Env) hostUntracked() OS {
	if e.simulated {
		return OSWeb
	}
	return e.os.GetUntracked()
}

// OSVersion returns the system's version: Android's API level as its
// major, zero on the web and on HarmonyOS (which reports OSAndroid without
// an Android API level).
func (e *Env) OSVersion() OSVersion { return e.version.Get() }

// DisplayServer returns the Linux display server GDK draws on: "x11" (Xwayland included) or "wayland", and "" off Linux or before a display is open.
func (e *Env) DisplayServer() string { return e.displayServer.Get() }

// Idiom returns the kind of device.
func (e *Env) Idiom() Idiom { return e.idiom.Get() }

// Pointer returns the precision of the primary pointing device, matching CSS's
// pointer media feature (PointerFine, PointerCoarse or PointerNone): what the
// platform reports directly, as the web's pointer media query does, else
// derived from Idiom (fine on desktops and Macs, none on TVs, coarse on touch
// devices).
func (e *Env) Pointer() Pointer { return e.pointer.Get() }

func pointerOf(v Environment) Pointer {
	if v.Pointer != PointerUnspecified {
		return v.Pointer
	}
	switch v.Idiom {
	case IdiomDesktop, IdiomMac:
		return PointerFine
	case IdiomTV:
		return PointerNone
	default:
		return PointerCoarse
	}
}

// Lifecycle returns whether the app is in use: active, inactive (shown without the focus) or in the background. On desktops it is the window's the scope is in, a minimized or covered window's in the background while the others show, and the app's own scope's is every window's together.
func (e *Env) Lifecycle() Lifecycle { return e.lifecycle.Get() }

// AppClip reports whether the app runs as an iOS App Clip: the core's
// part of mobile.IsAppClip, which apps use.
func (e *Env) AppClip() bool { return e.appClip.Get() }

// OpenedURL returns the link that last opened the app, "" when none did: the core's part of mobile.OpenedURL, which apps use.
func (e *Env) OpenedURL() string { return e.openedURL.Get() }

// InstallChannel returns the Android distribution channel stamped into the APK, "" when unstamped or on other platforms: the core's part of mobile.InstallChannel, which apps use.
func (e *Env) InstallChannel() string { return e.installChannel.Get() }

// LaunchedAtLogin reports whether the system started this run as a login item: the core's part of desktop.LaunchedAtLogin, which apps use.
func (e *Env) LaunchedAtLogin() bool { return e.launchedAtLogin.Get() }

// SystemWakes returns the number of times the system has woken from sleep since this app started: the core's part of desktop.SystemWakes, which apps use.
func (e *Env) SystemWakes() int { return e.systemWakes.Get() }

// AppleKeys reports whether shortcuts follow Apple's conventions: "mod"
// is Command and labels use ⌘.
func (e *Env) AppleKeys() bool { return e.appleKeys.Get() }

// HardwareKeyboard reports whether a physical keyboard is connected: always
// true on desktop platforms and Mac-idiom runs, following hardware keyboard
// attachment on iOS, iPadOS, tvOS and Android, and true on the web where
// navigator.keyboard is available or after a non-virtual keydown has been seen.
func (e *Env) HardwareKeyboard() bool { return e.hardwareKeyboard.Get() }

func hasHardwareKeyboard(v Environment) bool {
	if v.HardwareKeyboard {
		return true
	}
	if v.Simulated {
		return false
	}
	switch v.OS {
	case OSMacOS, OSWindows, OSLinux:
		return true
	}
	return v.Idiom == IdiomMac
}

// WindowMaterial returns the material behind the window's content, or
// WindowMaterialNone when the window is opaque: the core's part of
// desktop.ShowsMaterial, which apps use.
func (e *Env) WindowMaterial() WindowMaterial { return e.material.Get() }

// WindowTransparent reports whether the scope's window or panel draws nothing of its own now, no background, frame or shadow, so what is behind it shows wherever the content draws nothing: a panel opened with PanelOptions.Transparent, or a window opened with WindowOptions.Transparent or made so by SetWindowTransparent, where the platform could. It is the core's part of desktop.Transparent, which apps use. CanMakeWindowsTransparent is whether a window could be; this is whether it is. Where it is false, give the content a background of its own.
func (e *Env) WindowTransparent() bool { return e.clear.Get() }

// Desktop reports whether the device is a desktop.
func (e *Env) Desktop() bool { return e.idiom.Get() == IdiomDesktop }

// insetsKey is provided by screens, modals and what keeps part of the safe area clear itself, such as ui.TabShell's tab bar: the insets their content keeps clear of.
var insetsKey = NewKey[func() Edges]("insets", nil)

// Insets returns what content under cx must keep clear of: the insets of the nearest screen, modal or ProvideInsets, or the surface's safe area.
func Insets(cx *Scope) Edges { return InsetsFunc(cx)() }

// InsetsFunc returns what reads Insets of cx's place, found now and
// tracked as it is called, wherever that is.
func InsetsFunc(cx *Scope) func() Edges {
	if f := insetsKey.Use(cx); f != nil {
		return f
	}
	env := cx.Env()
	return env.SafeArea
}

// ProvideInsets makes insets, read tracked, what content built under cx keeps clear of (Insets, EnvSafeArea), screens below it included: a component that keeps its own part of the safe area clear, such as ui.TabShell's drawn tab bar, takes that part away from its content.
func ProvideInsets(cx *Scope, insets func() Edges) { insetsKey.Provide(cx, insets) }
