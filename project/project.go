// Package project loads and validates an NSGo app's nsgo.yaml configuration,
// applying the same schema, validation and defaults as the nsgo tool without
// making network or Git calls.
package project

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/targets"
	"go.yaml.in/yaml/v3"
)

// Distribution channels accepted by updates.channel and returned by Config.Channel.
const (
	ChannelDirect = "direct"
	ChannelStore  = "store"
	ChannelSteam  = "steam"
	ChannelNone   = "none"
)

// Config is nsgo.yaml as the nsgo tool reads it: the same fields, YAML tags,
// validation and defaults.
type Config struct {
	// Dir is the absolute directory containing nsgo.yaml.
	Dir string `yaml:"-"`

	Name string `yaml:"name"`
	ID   string `yaml:"id"`
	// Package overrides PackageSlug for installer filenames, Linux package names,
	// and /opt/<slug> or /usr/bin/<slug> launcher paths. When empty, PackageSlug
	// derives the slug from Name, else the last part of ID, else "app".
	Package string `yaml:"package"`
	Version string `yaml:"version"`
	// Game covers the app's game classification and system Game Mode metadata.
	Game bool `yaml:"game"`
	// Gamepad declares support for an optional extended game controller.
	Gamepad bool `yaml:"gamepad"`
	// Copyright is the app's copyright notice, such as "© 2026 Example": its
	// Windows executables' LegalCopyright and its installer's, and the
	// NSHumanReadableCopyright of its macOS Info.plist, which the About panel shows.
	Copyright string        `yaml:"copyright"`
	Licenses  LicensePolicy `yaml:"licenses"`
	// BuildNumber numbers builds of a version, as stores want each upload
	// numbered: CFBundleVersion and Android's versionCode. Without it they come
	// from Version.
	BuildNumber int `yaml:"build_number"`
	// Appearance starts the app light or dark whatever the system's, its launch
	// screen and window included; empty follows the system.
	Appearance string `yaml:"appearance"`
	// LaunchScreen gives standalone iOS and Android apps their launch artwork, and the web its loading page.
	LaunchScreen *LaunchScreen `yaml:"launch_screen"`
	// Window is no longer nsgo.yaml's: Go code sizes windows.
	Window any `yaml:"window"`
	// Widget is the app's home-screen card on HarmonyOS: the title it shows.
	Widget *Widget `yaml:"widget"`
	// Icon names the app's icons; Load fills in the defaults under assets.
	Icon Icons     `yaml:"icon"`
	Dev  DevConfig `yaml:"dev"`
	// Capabilities, Theme, Tailwind and StatusBar are no longer nsgo.yaml's:
	// nsgo-tsx's plugin settings hold them.
	Capabilities any `yaml:"capabilities"`
	Theme        any `yaml:"theme"`
	Tailwind     any `yaml:"tailwind"`
	StatusBar    any `yaml:"status_bar"`
	// Registries maps @name prefixes to custom registry YAML URLs or paths
	// relative to nsgo.yaml.
	Registries yaml.Node `yaml:"registries"`
	// Plugins enables tool plugins, the Go tools go.mod declares that nsgo runs at points of build, dev, check and test, by package path, each with the settings it reads (ParsePlugins).
	Plugins map[string]yaml.Node `yaml:"plugins"`
	// I18n is the app's catalogs: Dir, relative to nsgo.yaml, holds a YAML file
	// per language, Source's with every message. Their languages are the ones the
	// app shows.
	I18n I18nConfig `yaml:"i18n"`
	// Components configures where copied components are placed: Dir, relative to
	// nsgo.yaml, holds copies written by nsgo add (default: components).
	Components ComponentsConfig `yaml:"components"`
	// Web is the web target's configuration.
	Web WebConfig `yaml:"web"`
	// Wasm is the shared WebAssembly splitting configuration for the web,
	// mini program, mini game and HarmonyOS targets.
	Wasm WasmConfig `yaml:"wasm"`
	// MiniProgram is the mini program targets' configuration.
	MiniProgram MiniProgramConfig `yaml:"miniprogram"`
	// MiniGame is the mini game targets' configuration.
	MiniGame MiniGameConfig `yaml:"minigame"`
	// Apple is the macOS and iOS targets' configuration.
	Apple AppleConfig `yaml:"apple"`
	// IOS is the iOS target's configuration.
	IOS IOSConfig `yaml:"ios"`
	// Cloud configures cloud storage entitlements, such as Apple iCloud key-value
	// store and ubiquity containers.
	Cloud CloudConfig `yaml:"cloud"`
	// ICloud is a top-level alias for Cloud for Apple iCloud entitlements.
	ICloud CloudConfig `yaml:"icloud"`
	// FileTypes are the kinds of documents the app opens, which desktop and full
	// iOS packages register.
	FileTypes []FileType `yaml:"file_types"`
	// URLSchemes are the schemes of the app's own links, which its desktop, iOS
	// and Android packages register.
	URLSchemes []string `yaml:"url_schemes"`
	// AppLinks are the HTTPS hosts associated with the full app on iOS and
	// Android; the app's server supplies their association files.
	AppLinks []string `yaml:"app_links"`
	// Commands are command-line programs the app's desktop packages ship beside
	// its executable.
	Commands []Command `yaml:"commands"`
	// Widgets are the kinds of the app's widgets, which nsgo build puts into its
	// macOS and iOS packages as a widget extension.
	Widgets []WidgetKind `yaml:"widgets"`
	// LiveActivities turns on the app's Live Activities, which the iOS widget
	// extension draws and Android shows as notifications.
	LiveActivities LiveActivities `yaml:"live_activities"`
	// AppClip is the app's App Clip, which nsgo build nests in its iOS package.
	AppClip *AppClip `yaml:"app_clip"`
	// QuickLook is the app's macOS QuickLook Preview Extension
	// (com.apple.quicklook.preview), embedded in Contents/PlugIns.
	QuickLook *QuickLook `yaml:"quicklook"`
	// QuickLookThumbnail is the app's macOS QuickLook Thumbnail Extension
	// (com.apple.quicklook.thumbnail), embedded in Contents/PlugIns.
	QuickLookThumbnail *QuickLook `yaml:"quicklook_thumbnail"`
	// Keyboard is the app's system keyboard extension or input method,
	// packaged for iOS (com.apple.keyboard-service), macOS (InputMethodKit)
	// and Linux (IBus).
	Keyboard *Keyboard `yaml:"keyboard"`
	// Android is the Android target's configuration.
	Android    AndroidConfig   `yaml:"android"`
	Compliance StoreCompliance `yaml:"compliance"`
	// Harmonyos is the harmonyos target's configuration.
	Harmonyos HarmonyConfig `yaml:"harmonyos"`
	// MacOS is the macOS target's configuration.
	MacOS MacOSConfig `yaml:"macos"`
	// Windows is the Windows target's configuration.
	Windows WindowsConfig `yaml:"windows"`
	// Linux is the Linux target's configuration.
	Linux LinuxConfig `yaml:"linux"`
	// Releases is where the app is published.
	Releases ReleaseConfig `yaml:"release"`
	// Updates configures how the app updates.
	Updates UpdatesConfig `yaml:"updates"`
	Steam   SteamConfig   `yaml:"steam"`
	// Store names where the app's text-based store listings live.
	Store StoreConfig `yaml:"store"`
	Itch  ItchConfig  `yaml:"itch"`
	// Mobile is the iOS and Android targets' shared configuration.
	Mobile MobileConfig `yaml:"mobile"`
	Sign   Signing      `yaml:"sign"`
	Build  BuildConfig  `yaml:"build"`

	idDefault  bool
	allTargets bool
}

// Registry is one custom registry entry declared under nsgo.yaml's registries map.
type Registry struct {
	Name string // prefixed with '@', e.g. "@acme"
	Raw  string // URL or relative path as written in nsgo.yaml
	URL  string // non-empty for remote registries
	Path string // absolute path on disk for local file registries
	Line int    // line in nsgo.yaml
}

// Widget is an app's home-screen card on HarmonyOS: what its 2x2 card says.
type Widget struct {
	Title string `yaml:"title"`
}

// LicensePolicy configures third-party license notice checks during builds.
type LicensePolicy struct {
	Unknown  string   `yaml:"unknown"`
	Copyleft string   `yaml:"copyleft"`
	Allow    []string `yaml:"allow"`
}

// LaunchScreen configures standalone iOS and Android launch screen artwork and the web's loading page.
type LaunchScreen struct {
	LaunchAppearance `yaml:",inline"`
	Dark             LaunchAppearance `yaml:"dark"`
}

// LaunchAppearance is one appearance's launch screen background color and image, and the color of the web loading page's progress bar.
type LaunchAppearance struct {
	Background string `yaml:"background"`
	Image      string `yaml:"image"`
	Progress   string `yaml:"progress"`
}

// Color returns Background as an opaque ARGB uint32 (0xFFRRGGBB), or 0 when
// Background is unset or not a valid #RRGGBB color.
func (a LaunchAppearance) Color() uint32 {
	c, ok := parseLaunchColor(a.Background)
	if !ok {
		return 0
	}
	return c
}

func parseLaunchColor(bg string) (uint32, bool) {
	if !strings.HasPrefix(bg, "#") {
		return 0, false
	}
	rgb, err := hex.DecodeString(bg[1:])
	if err != nil || len(rgb) != 3 {
		return 0, false
	}
	return 0xff000000 | uint32(rgb[0])<<16 | uint32(rgb[1])<<8 | uint32(rgb[2]), true
}

// Icons names an app's icon files across platforms.
type Icons struct {
	// Apple is an Icon Composer .icon for macOS, iOS and an Apple Watch without
	// an icon of its own, or an .icns for macOS.
	Apple string `yaml:"apple"`
	// PNG is the shared square-image fallback for targets without their own
	// artwork, including Apple targets Apple does not cover.
	PNG string `yaml:"png"`
	// Windows and Linux replace PNG for their packages, store assets and installers.
	Windows string `yaml:"windows"`
	Linux   string `yaml:"linux"`
	// TVOS is the Apple TV's: Xcode's .brandassets with its layered icon and top
	// shelf images, or a wide image that fills them. Without it the PNG layers as
	// the app icon and top shelf images.
	TVOS string `yaml:"tvos"`
	// WatchOS is the Apple Watch's: an Icon Composer .icon drawn in circles, or a
	// square image. Without it Apple is used, then PNG.
	WatchOS string `yaml:"watchos"`
	// Android is the adaptive launcher icon's foreground, background and optional
	// themed monochrome layer.
	Android *AndroidIcon `yaml:"android"`
}

// AndroidIcon configures an Android bitmap or adaptive launcher icon.
type AndroidIcon struct {
	// PNG replaces icon.png for Android bitmap icons; adaptive layers remain optional.
	PNG        string `yaml:"png"`
	Foreground string `yaml:"foreground"`
	Background string `yaml:"background"`
	Monochrome string `yaml:"monochrome"`
}

// DevConfig is nsgo.yaml's dev section.
type DevConfig struct {
	Target string `yaml:"target"`
	// Icon replaces Icon in nsgo dev's builds, field by field.
	Icon Icons `yaml:"icon"`
	// HotReload rebuilds and restarts the app when a watched file changes; it defaults to true.
	HotReload *bool `yaml:"hot_reload"`
	// FPS is no longer nsgo.yaml's: apps take --nsgo-fps.
	FPS any `yaml:"fps"`
	// Services are the processes nsgo dev starts on this machine, in order, before it builds the app, such as a database and the app's own server, and stops when it ends.
	Services []DevService `yaml:"services"`
	// Env is added to the environment of the apps nsgo dev starts on this machine, such as the address of a server Services start; -services=false drops it with them.
	Env map[string]string `yaml:"env"`
}

// DevService is one of nsgo.yaml's dev.services.
type DevService struct {
	// Name prefixes the service's output and names it in nsgo dev's messages.
	Name string `yaml:"name"`
	// Run is the command line, run by sh -c, or cmd /C on Windows, in the project's directory.
	Run string `yaml:"run"`
	// Ready is what answers once the service is up: a host:port that accepts TCP connections, an http or https URL that answers below 400, or a command line, told apart by its spaces and run as Run is, that exits 0. Without it the next service starts at once.
	Ready string `yaml:"ready"`
	// Watch are files or directories, relative to the project, whose Go and YAML files restart the service when they change.
	Watch []string `yaml:"watch"`
}

// I18nConfig is nsgo.yaml's i18n section.
type I18nConfig struct {
	Dir    string `yaml:"dir"`
	Source string `yaml:"source"`
	// Coverage is warn (default) or off for dependency translations.
	Coverage string `yaml:"coverage"`
}

// ComponentsConfig is nsgo.yaml's components section.
type ComponentsConfig struct {
	Dir string `yaml:"dir"`
}

// WebConfig is nsgo.yaml's web section.
type WebConfig struct {
	Host    string           `yaml:"host"`
	Offline WebOfflineConfig `yaml:"offline"`
	// Base fixes assets to an absolute deployment path for deep links.
	Base string `yaml:"base"`
	// Storage is localstorage (default) or indexeddb.
	Storage string `yaml:"storage"`
	// URL is the canonical http or https URL of the published site (canonical link, og:url, and base for og:image).
	URL string `yaml:"url"`
	// Description is the page's static description for search engines and link previews.
	Description string `yaml:"description"`
	// Image is the share preview image (PNG, JPEG, WebP or GIF), relative to nsgo.yaml.
	Image string `yaml:"image"`
	// Locale is the Open Graph locale, such as en_US or zh_CN.
	Locale string `yaml:"locale"`
	// Orientation is the installed web app's manifest orientation: any, portrait or landscape.
	Orientation string `yaml:"orientation"`
	// Compress selects the client-decoded compressed wasm copy for static
	// hosts without encoding negotiation: gzip (default), brotli, or off.
	Compress string `yaml:"compress"`
	// Head lists custom tags inserted at the start of <head> in release and dev builds.
	Head []WebHeadTag `yaml:"head"`
}

// WasmConfig is nsgo.yaml's wasm section: post-link WebAssembly splitting
// shared by web, mini program, mini game and HarmonyOS targets.
type WasmConfig struct {
	// Split controls splitting: auto (default: splits automatically when a mini
	// program module passes the 2 MB package limit or when lazy chunks are
	// declared), always, or off.
	Split string `yaml:"split"`
	// Mode selects the cross-instance state sharing level: shared (default,
	// Level 3: Memory + Table + mutable Globals), memregs (Level 2: Memory +
	// Table with Go's 8 registers lowered to linear memory), or data (Level 1:
	// single Wasm module with externalized linear-memory data chunks).
	Mode string `yaml:"mode"`
	// MaxChunkBytes is an optional soft uncompressed byte budget per emitted
	// .wasm module chunk (zero uses each target's default).
	MaxChunkBytes int `yaml:"max_chunk_bytes"`
	// ExternalizeData moves linear-memory data segments out of primary.wasm
	// into separate NSGD data chunks even in shared or memregs mode.
	ExternalizeData bool `yaml:"externalize_data"`
	// Chunks declares named lazy WebAssembly chunks loaded on demand via
	// core.Deferred or core.LoadChunk.
	Chunks []WasmChunk `yaml:"chunks"`
}

// WasmChunk is one of nsgo.yaml's wasm.chunks entries.
type WasmChunk struct {
	// Name is the chunk identifier passed to core.Deferred or core.LoadChunk:
	// letters, digits, _ and -, starting with a letter or digit, at most 64 chars.
	Name string `yaml:"name"`
	// Packages lists Go import path prefixes assigned to this lazy chunk.
	Packages []string `yaml:"packages"`
	// Symbols lists Go symbol names or prefixes assigned to this lazy chunk.
	Symbols []string `yaml:"symbols"`
	// Subpackage optionally names a miniprogram.subpackages or
	// minigame.subpackages entry to co-locate this chunk's .wasm.br beside its
	// resources so one loadSubpackage loads both code and assets together.
	Subpackage string `yaml:"subpackage"`
}

// MiniProgramConfig is nsgo.yaml's miniprogram section.
type MiniProgramConfig struct {
	AppID              map[string]string `yaml:"appid"`
	CustomNavigation   bool              `yaml:"custom_navigation"`
	WeChatSpeechPlugin string            `yaml:"wechat_speech_plugin"`
	// Subpackages move resources out of the main package, which the platforms hold to 2 MB, into subpackages of their own, each loaded before the app starts or the first time something reads one of its files.
	Subpackages []Subpackage `yaml:"subpackages"`
}

// MiniGameConfig is nsgo.yaml's minigame section.
type MiniGameConfig struct {
	// AppID is each platform's mini game AppID (wechat, douyin), which differs from its mini program's; a platform it leaves out keeps the AppID its developer tool wrote, else takes miniprogram.appid's with a warning.
	AppID map[string]string `yaml:"appid"`
	// Orientation is the screen's: portrait (the default) or landscape.
	Orientation string `yaml:"orientation"`
	// IOSHighPerformance runs a WeChat mini game in WeChat's high-performance mode on iOS, which gives WebAssembly a JIT but holds the game to a lower memory ceiling; the AppID must have the mode enabled on the WeChat MP platform first.
	IOSHighPerformance bool `yaml:"ios_high_performance"`
	// WebGL decides whether the game's screen draws through WebGL 2 with the shader compilers built in. Unset, the build decides from the packages the game links: package gpu, or a package outside NSGo's that calls one of core's shader compilers. False keeps the 2D screen and builds with nsgo_noshader whatever the game links; true takes WebGL 2 where the host has it even for a game that compiles no shader.
	WebGL *bool `yaml:"webgl"`
	// Subpackages move resources out of the main package, which the platforms hold to 4 MB, into subpackages of their own, each loaded before the game starts or the first time something reads one of its files.
	Subpackages []Subpackage `yaml:"subpackages"`
	// FriendRanking declares the open data context NSGo's friend ranking draws in (game.json's openDataContext), which package miniprogram's ShowRanking needs. The platforms then forbid toDataURL and toTempFilePath on the game's own canvases, so it is off unless a game shows a ranking.
	FriendRanking bool `yaml:"friend_ranking"`
}

// Subpackage is one of nsgo.yaml's miniprogram.subpackages or minigame.subpackages.
type Subpackage struct {
	// Name names the subpackage in app.json or game.json and its folder, subpackages/<name>/: letters, digits, _ and -, starting with a letter or digit, at most 64 characters.
	Name string `yaml:"name"`
	// Resources are the files it holds, as paths under resources/: a file, a folder and everything in it, or a path.Match pattern, which also takes everything in a folder it matches.
	Resources []string `yaml:"resources"`
	// Preload loads the subpackage before the app's Go code starts, as the module's own subpackage loads; otherwise it loads the first time something reads one of its files.
	Preload bool `yaml:"preload"`
}

// Matches reports whether rel, a slash-separated path under resources/, is one of s's resources.
func (s Subpackage) Matches(rel string) bool {
	for _, pattern := range s.Resources {
		if MatchSubpackageResource(pattern, rel) {
			return true
		}
	}
	return false
}

// MatchSubpackageResource reports whether rel, a slash-separated path under resources/, is pattern or lies in a folder pattern names or matches.
func MatchSubpackageResource(pattern, rel string) bool {
	pattern = strings.TrimSuffix(pattern, "/")
	for p := rel; ; {
		if ok, _ := path.Match(pattern, p); ok {
			return true
		}
		i := strings.LastIndexByte(p, '/')
		if i < 0 {
			return false
		}
		p = p[:i]
	}
}

// AppleConfig is nsgo.yaml's apple section.
type AppleConfig struct {
	Info map[string]any `yaml:"info"`
	// ShareTypes are the UTIs the iOS share extension accepts.
	ShareTypes []string `yaml:"share_types"`
	// ShareOpenApp has the share extension open the app through its first URL scheme, <scheme>://nsgo-share, once a share is saved, rather than say to open it; this calls UIApplication from the extension, outside Apple's extension APIs.
	ShareOpenApp bool `yaml:"share_open_app"`
	// RequiresFullScreen is the iOS package's UIRequiresFullScreen, true unless
	// set; false lets an iPad run the app in Split View, Slide Over and Stage Manager.
	RequiresFullScreen *bool `yaml:"requires_full_screen"`
	// MultipleScenes is the iOS package's UIApplicationSupportsMultipleScenes,
	// false unless set; true lets the system create more than one scene session.
	MultipleScenes *bool `yaml:"multiple_scenes"`
	// Orientations are the iPad's UISupportedInterfaceOrientations~ipad, of
	// portrait, portrait_upside_down, landscape_left and landscape_right.
	Orientations []string `yaml:"orientations"`
	// AppGroup is the app group an iOS app shares with its widgets, group.<id> by
	// default. Setting it explicitly with app_clip also shares persistent data
	// and storage with the App Clip.
	AppGroup string `yaml:"app_group"`
	// KeychainAccessGroups are the keychain access groups an iOS, tvOS or
	// watchOS bundle claims in its keychain-access-groups entitlement in
	// addition to its own <TEAM>.<bundle id> (added first unless listed).
	// Entries may be bare suffixes (dev.example.shared),
	// $(AppIdentifierPrefix)-prefixed, or explicit <TEAM>.<group> values; "*"
	// (or <TEAM>.*) keeps access to the team wildcard group during a migration
	// from earlier wildcard-signed IPAs.
	KeychainAccessGroups []string `yaml:"keychain_access_groups"`
	// SignInWithApple claims com.apple.developer.applesignin for iOS, tvOS and
	// Mac App Store packages.
	SignInWithApple bool `yaml:"sign_in_with_apple"`
	// AppAttest claims com.apple.developer.devicecheck.appattest-environment
	// ("development" or "production") for iOS, tvOS and Mac App Store packages.
	AppAttest string `yaml:"app_attest"`
	// ServicesID is the Apple Developer Portal Services ID used for Sign in with
	// Apple on the web and non-Apple platforms (e.g. com.example.app.web).
	ServicesID string `yaml:"services_id"`
	// Purchases puts StoreKit's library into macOS, iOS and tvOS packages.
	Purchases bool `yaml:"purchases"`
	// ICloud configures Apple iCloud key-value store and ubiquity document
	// containers; top-level cloud: is its provider-neutral alias.
	ICloud CloudConfig `yaml:"icloud"`
	// Privacy adds the app's required-reason APIs, tracking settings and
	// collected data to PrivacyInfo.xcprivacy.
	Privacy PrivacySettings `yaml:"privacy"`
	// TestFlight configures TestFlight distribution during nsgo publish ios|macos.
	TestFlight TestFlightConfig `yaml:"testflight"`
}

// TestFlightConfig is nsgo.yaml's apple.testflight section.
type TestFlightConfig struct {
	// Groups names TestFlight beta groups (names or IDs) to distribute uploaded builds to.
	Groups []string `yaml:"groups"`
	// Testers lists individual TestFlight tester email addresses to assign to uploaded builds.
	Testers []string `yaml:"testers"`
	// File points to a TestFlight YAML file declaring beta groups and testers
	// to sync idempotently before distribution (relative to nsgo.yaml).
	File string `yaml:"file"`
	// UsesNonExemptEncryption answers App Store Connect export compliance
	// (builds.usesNonExemptEncryption) when ITSAppUsesNonExemptEncryption is
	// absent from the bundle's Info.plist.
	UsesNonExemptEncryption *bool `yaml:"uses_non_exempt_encryption"`
	// SubmitForReview controls whether builds distributed to external groups are
	// submitted for Beta App Review (true by default when external groups are used).
	SubmitForReview *bool `yaml:"submit_for_review"`
	// Notify controls whether TestFlight automatically notifies testers when the
	// build is ready (true by default when omitted).
	Notify *bool `yaml:"notify"`
	// FeedbackEmail is the default TestFlight beta app feedback email when not
	// overridden per locale in store listings.
	FeedbackEmail string `yaml:"feedback_email"`
	// Review holds Beta App Review contact, notes and demo account metadata.
	// The demo account password is read from NSGO_BETA_DEMO_PASSWORD, never YAML.
	Review TestFlightReviewConfig `yaml:"review"`
}

// TestFlightReviewConfig holds App Store Connect betaAppReviewDetails fields.
type TestFlightReviewConfig struct {
	ContactFirstName    string `yaml:"contact_first_name"`
	ContactLastName     string `yaml:"contact_last_name"`
	ContactEmail        string `yaml:"contact_email"`
	ContactPhone        string `yaml:"contact_phone"`
	Notes               string `yaml:"notes"`
	DemoAccountRequired *bool  `yaml:"demo_account_required"`
	DemoAccountName     string `yaml:"demo_account_name"`
}

// IOSConfig is nsgo.yaml's ios section.
type IOSConfig struct {
	// DeclaredAgeRange claims com.apple.developer.declared-age-range and bundles NSGo's Declared Age Range helper framework into iOS packages (iOS 26+).
	DeclaredAgeRange bool `yaml:"declared_age_range"`
}

// PrivacySettings holds Apple PrivacyInfo.xcprivacy declarations.
type PrivacySettings struct {
	AccessedAPIs    map[string][]string `yaml:"accessed_apis"`
	CollectedData   []map[string]any    `yaml:"collected_data"`
	Tracking        *bool               `yaml:"tracking"`
	TrackingDomains []string            `yaml:"tracking_domains"`
}

// CloudConfig configures cloud storage entitlements, such as Apple iCloud
// key-value store and ubiquity document containers.
type CloudConfig struct {
	KVStore    bool     `yaml:"kv_store"`
	Containers []string `yaml:"containers"`
}

// FileType is a kind of document the app opens, registered by desktop and iOS
// packages.
type FileType struct {
	// Name is what the Finder, Explorer and Linux file managers call such a file.
	Name       string   `yaml:"name"`
	Extensions []string `yaml:"extensions"`
	// MIME names existing media types.
	MIME []string `yaml:"mime"`
	// ID is its uniform type identifier: <app id>.<first extension> by default.
	ID string `yaml:"id"`
	// Icon is an .icns or a square PNG for its macOS files, relative to nsgo.yaml.
	Icon string `yaml:"icon"`
	// Role is editor, the default, or viewer.
	Role string `yaml:"role"`
	// Conforms are the types it is a kind of: public.data by default.
	Conforms []string `yaml:"conforms"`
	// Folders registers the app as opening folders (macOS public.folder with
	// Alternate rank so AddRecentFile keeps folders, and Linux inode/directory).
	// A folder entry needs no extensions.
	Folders bool `yaml:"folders"`
}

// Command is one of nsgo.yaml's commands shipped beside desktop executables.
type Command struct {
	Name    string   `yaml:"name"`
	Package string   `yaml:"package"`
	LDFlags []string `yaml:"ldflags"`
}

// WidgetKind is a kind of the app's widgets in nsgo.yaml.
type WidgetKind struct {
	Kind        string   `yaml:"kind"`
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Families    []string `yaml:"families"`
}

// LiveActivities is nsgo.yaml's live_activities section.
type LiveActivities struct {
	Enabled         bool `yaml:"enabled"`
	FrequentUpdates bool `yaml:"frequent_updates"`
}

// AppClip is nsgo.yaml's app_clip section.
type AppClip struct {
	Name          string   `yaml:"name"`
	ID            string   `yaml:"id"`
	Main          string   `yaml:"main"`
	Minimum       string   `yaml:"minimum"`
	Domains       []string `yaml:"domains"`
	Notifications bool     `yaml:"notifications"`
	Location      bool     `yaml:"location"`
}

// QuickLook is nsgo.yaml's quicklook and quicklook_thumbnail sections: a
// macOS QuickLook Preview Extension (com.apple.quicklook.preview) or
// Thumbnail Extension (com.apple.quicklook.thumbnail) embedded in
// Contents/PlugIns.
type QuickLook struct {
	// Main is the Go main package path of the extension, such as
	// ./cmd/quicklook.
	Main string `yaml:"main"`
	// ID is the extension's bundle identifier: <app id>.quicklook for the
	// preview and <app id>.thumbnail for the thumbnail by default.
	ID string `yaml:"id"`
	// Types are the UTIs the extension previews or draws thumbnails of
	// (QLSupportedContentTypes).
	// When omitted, all UTIs declared in file_types are used.
	Types []string `yaml:"types"`
	// Resources lists globs relative to resources/ (such as "fonts/**" or
	// "icons/*.png") copied into the extension's Contents/Resources. When
	// omitted (nil), all of resources/ is copied; an explicit empty list
	// (`resources: []`) copies no app resources, leaving only what NSGo
	// writes there (such as the privacy manifest).
	Resources []string `yaml:"resources"`
}

// IncludesResource reports whether rel (a slash-separated path relative to
// resources/) should be copied into the QuickLook extension's bundle.
func (q *QuickLook) IncludesResource(rel string) bool {
	if q == nil || q.Resources == nil {
		return true
	}
	for _, pattern := range q.Resources {
		if MatchWebOfflineGlob(pattern, rel) {
			return true
		}
	}
	return false
}

// Keyboard is nsgo.yaml's keyboard section: a system keyboard extension or
// input method packaged on iOS (PlugIns/Keyboard.appex), macOS
// (InputMethodKit .app bundle) and Linux (IBus component).
type Keyboard struct {
	// Main is the Go main package path calling keyboard.Run, such as
	// ./cmd/keyboard (or "." for a standalone desktop input method).
	Main string `yaml:"main"`
	// ID is the extension's bundle or engine identifier (<app id>.keyboard by
	// default).
	ID string `yaml:"id"`
	// Name is the keyboard's display name (<app name> by default).
	Name string `yaml:"name"`
	// Language is the primary BCP 47 language tag (such as "zh-Hans" or "en");
	// defaults to "mul".
	Language string `yaml:"language"`
	// OpenAccess sets RequestsOpenAccess in iOS's Info.plist, allowing network
	// and App Group access when enabled by the user in Settings.
	OpenAccess bool `yaml:"open_access"`
	// ASCIICapable sets IsASCIICapable in iOS's Info.plist (true when omitted).
	ASCIICapable *bool `yaml:"ascii_capable"`
	// Layout is the Linux IBus keyboard layout ("default" when omitted).
	Layout string `yaml:"layout"`
	// Symbol is the short indicator label shown in Linux IBus's panel.
	Symbol string `yaml:"symbol"`
	// Description describes the input method in Linux IBus's component XML.
	Description string `yaml:"description"`
}

// IsASCIICapable reports whether the keyboard can input ASCII characters
// (true when ascii_capable is omitted).
func (k *Keyboard) IsASCIICapable() bool {
	return k == nil || k.ASCIICapable == nil || *k.ASCIICapable
}

// AndroidConfig is nsgo.yaml's android section.
type AndroidConfig struct {
	Permissions         []string `yaml:"permissions"`
	TargetSDK           int      `yaml:"target_sdk"`
	Recording           bool     `yaml:"recording"`
	BackgroundMotion    bool     `yaml:"background_motion"`
	Classes             []string `yaml:"classes"`
	ShareTypes          []string `yaml:"share_types"`
	BackgroundDownloads bool     `yaml:"background_downloads"`
	// DataSync declares the runtime's generic dataSync foreground service (mobile.StartDataSync) and its permissions.
	DataSync bool `yaml:"data_sync"`
	// MediaPlayback declares the runtime's mediaPlayback foreground service (MediaPlaybackService) for Now Playing and background media playback.
	MediaPlayback        bool `yaml:"media_playback"`
	LoopbackCleartext    bool `yaml:"loopback_cleartext"`
	UsesCleartextTraffic bool `yaml:"uses_cleartext_traffic"`
	// PlayIntegrityProject is the Google Cloud project number used by
	// attest.IntegrityToken (Google Play Integrity Standard API), written to
	// AndroidManifest.xml as dev.oneo.nsgo.play_integrity_project.
	PlayIntegrityProject int64 `yaml:"play_integrity_project"`
	// PlayGames configures Google Play Games Services on Android.
	PlayGames AndroidPlayGamesConfig    `yaml:"play_games"`
	Channels  map[string]AndroidChannel `yaml:"channels"`
}

// AndroidPlayGamesConfig is nsgo.yaml's android.play_games section.
type AndroidPlayGamesConfig struct {
	// ServerClientID is the OAuth 2.0 web application client ID passed to
	// GamesSignInClient.requestServerSideAccess by gameservices.IdentityProof.
	ServerClientID string `yaml:"server_client_id"`
}

// AndroidChannel configures one per-store Android APK variant under android.channels.
type AndroidChannel struct {
	// MinSDK raises the channel APK's minSdkVersion above the runtime's floor (28).
	MinSDK int `yaml:"min_sdk"`
	// TargetSDK overrides android.target_sdk for this channel APK when positive.
	TargetSDK int `yaml:"target_sdk"`
	// ExcludeResources leaves the listed files or directories under resources/
	// out of this channel APK, in addition to mobile.exclude_resources.
	ExcludeResources []string `yaml:"exclude_resources"`
	// AppID is the store's app identifier for publishing this channel (for
	// example, AppGallery Connect's appId).
	AppID string `yaml:"app_id"`
}

// StoreCompliance records whether the app's store questionnaires are complete.
type StoreCompliance struct {
	AppStore   AppStoreCompliance   `yaml:"app_store"`
	GooglePlay GooglePlayCompliance `yaml:"google_play"`
	Steam      SteamCompliance      `yaml:"steam"`
}

// AppStoreCompliance holds App Store questionnaire progress.
type AppStoreCompliance struct {
	AgeRating *bool `yaml:"age_rating"`
}

// GooglePlayCompliance holds Google Play questionnaire progress and preflight acknowledgements.
type GooglePlayCompliance struct {
	DataSafety   *bool             `yaml:"data_safety"`
	Acknowledged map[string]string `yaml:"acknowledged"`
}

// SteamCompliance holds Steamworks questionnaire progress.
type SteamCompliance struct {
	ContentSurvey *bool `yaml:"content_survey"`
}

// HarmonyConfig is nsgo.yaml's harmonyos section.
type HarmonyConfig struct {
	Permissions []string        `yaml:"permissions"`
	Signing     *HarmonySigning `yaml:"signing"`
}

// HarmonySigning names the AppGallery Connect materials for a HarmonyOS HAP.
// Paths are relative to the app's nsgo.yaml unless absolute.
type HarmonySigning struct {
	Keystore    string `yaml:"keystore"`
	KeyAlias    string `yaml:"key_alias"`
	Certificate string `yaml:"certificate"`
	Profile     string `yaml:"profile"`
}

// MacOSConfig is nsgo.yaml's macos section.
type MacOSConfig struct {
	DMGBackground string         `yaml:"dmg_background"`
	DMGIcon       string         `yaml:"dmg_icon"`
	Category      string         `yaml:"category"`
	Entitlements  map[string]any `yaml:"entitlements"`
}

// WindowsConfig is nsgo.yaml's windows section.
type WindowsConfig struct {
	CommandLine     bool   `yaml:"command_line"`
	Path            bool   `yaml:"path"`
	Publisher       string `yaml:"publisher"`
	InstallerIcon   string `yaml:"installer_icon"`
	UninstallerIcon string `yaml:"uninstaller_icon"`
	// BeforeUninstall are the arguments the uninstaller runs the installed app with before it removes anything, such as [--restore].
	BeforeUninstall    []string           `yaml:"before_uninstall"`
	DeviceCapabilities []string           `yaml:"device_capabilities"`
	Store              WindowsStoreConfig `yaml:"store"`
}

// WindowsStoreConfig is the Microsoft Store identity and Partner Center ID in windows.store.
type WindowsStoreConfig struct {
	AppID         string `yaml:"app_id"`
	Identity      string `yaml:"identity"`
	Publisher     string `yaml:"publisher"`
	PublisherName string `yaml:"publisher_name"`
}

// LinuxConfig is nsgo.yaml's linux section.
type LinuxConfig struct {
	Categories     []string  `yaml:"categories"`
	AppImageUpdate *string   `yaml:"appimage_update"`
	Maintainer     string    `yaml:"maintainer"`
	Summary        string    `yaml:"summary"`
	License        string    `yaml:"license"`
	FlatpakRuntime string    `yaml:"flatpak_runtime"`
	Depends        LinuxDeps `yaml:"depends"`
	Recommends     LinuxDeps `yaml:"recommends"`
	Share          string    `yaml:"share"`
}

// LinuxDeps lists packages for each Linux package format.
type LinuxDeps struct {
	Deb  []string `yaml:"deb"`
	Arch []string `yaml:"arch"`
}

// ReleaseConfig is nsgo.yaml's release section.
type ReleaseConfig struct {
	GitHub    string  `yaml:"github"`
	TagPrefix *string `yaml:"tag_prefix"`
}

// UpdatesConfig is nsgo.yaml's updates section.
type UpdatesConfig struct {
	Key                string   `yaml:"key"`
	Feed               string   `yaml:"feed"`
	Mirrors            []string `yaml:"mirrors"`
	Automatic          *bool    `yaml:"automatic"`
	AutomaticDownloads bool     `yaml:"automatic_downloads"`
	Channel            string   `yaml:"channel"`
	// Interval is how long automatic checks leave between them, a Go duration such as 6h of at least MinUpdatesInterval; "" for a day.
	Interval string `yaml:"interval"`
}

// MinUpdatesInterval is the shortest updates.interval, as Sparkle and WinSparkle check at most hourly.
const MinUpdatesInterval = time.Hour

// SteamConfig is nsgo.yaml's steam section.
type SteamConfig struct {
	// AppID is the Steamworks App ID for native development outside Steam and SteamPipe uploads.
	AppID uint32 `yaml:"app_id"`
	// Depots maps concrete desktop build targets (such as macos_universal, windows_x64, linux_x64) to Steamworks depot IDs.
	Depots map[string]uint32 `yaml:"depots"`
}

// StoreConfig is nsgo.yaml's store section: where store listing files live
// and optional post-release vitals thresholds.
type StoreConfig struct {
	// Dir is the directory holding listing.yaml and per-locale directories,
	// relative to nsgo.yaml (default: "store" in publish commands).
	Dir string `yaml:"dir"`
	// DataSafety is the optional path to Google Play's Data safety CSV export,
	// relative to nsgo.yaml. When unset, publish uses data_safety.csv inside
	// the store listings directory when present.
	DataSafety string `yaml:"data_safety"`
	// AppStore holds App Store Connect release defaults for nsgo publish release.
	AppStore AppStoreReleaseConfig `yaml:"app_store"`
	// GooglePlay holds Google Play release defaults for nsgo publish release.
	GooglePlay GooglePlayReleaseConfig `yaml:"google_play"`
	Vitals     StoreVitalsConfig       `yaml:"vitals"`
}

// AppStoreReleaseConfig is nsgo.yaml's store.app_store section.
type AppStoreReleaseConfig struct {
	AppID    string `yaml:"app_id"`
	Platform string `yaml:"platform"`
	Submit   bool   `yaml:"submit"`
}

// GooglePlayReleaseConfig is nsgo.yaml's store.google_play section.
type GooglePlayReleaseConfig struct {
	Track                   string   `yaml:"track"`
	Rollout                 *float64 `yaml:"rollout"`
	ReleaseName             string   `yaml:"release_name"`
	InAppUpdatePriority     *int     `yaml:"in_app_update_priority"`
	ChangesNotSentForReview bool     `yaml:"changes_not_sent_for_review"`
}

// StoreVitalsConfig sets post-release vitals thresholds for nsgo publish vitals.
type StoreVitalsConfig struct {
	// CrashRate is the maximum Google Play crash rate as a fraction in [0, 1) (e.g. 0.02 for 2%).
	CrashRate *float64 `yaml:"crash_rate"`
	// ANRRate is the maximum Google Play ANR rate as a fraction in [0, 1) (e.g. 0.01 for 1%).
	ANRRate *float64 `yaml:"anr_rate"`
	// MaxCrashes is the maximum TestFlight crash count for a beta build.
	MaxCrashes *int `yaml:"max_crashes"`
	// MaxRegressions is the maximum App Store performance or diagnostic regression count.
	MaxRegressions *int `yaml:"max_regressions"`
}

// ItchConfig is nsgo.yaml's itch section.
type ItchConfig struct {
	Project  string            `yaml:"project"`
	Channels map[string]string `yaml:"channels"`
}

// MobileConfig is nsgo.yaml's mobile section.
type MobileConfig struct {
	ExcludeResources []string    `yaml:"exclude_resources"`
	AssetPacks       []AssetPack `yaml:"asset_packs"`
}

// AssetPack is one entry in mobile.asset_packs.
type AssetPack struct {
	Name     string `yaml:"name"`
	Dir      string `yaml:"dir"`
	Delivery string `yaml:"delivery"`
}

// Signing is nsgo.yaml's sign section: what release packages are signed with.
type Signing struct {
	Identity          string `yaml:"identity"`
	Profile           string `yaml:"profile"`
	WatchProfile      string `yaml:"watch_profile"`
	WidgetsProfile    string `yaml:"widgets_profile"`
	ShareProfile      string `yaml:"share_profile"`
	AssetPacksProfile string `yaml:"asset_packs_profile"`
	ClipProfile       string `yaml:"clip_profile"`
	QuickLookProfile  string `yaml:"quicklook_profile"`
	// QuickLookThumbnailProfile signs the Mac App Store QuickLook thumbnail extension.
	QuickLookThumbnailProfile string `yaml:"quicklook_thumbnail_profile"`
	// KeyboardProfile signs the iOS keyboard extension (PlugIns/Keyboard.appex).
	KeyboardProfile string `yaml:"keyboard_profile"`
	MacOSProfile    string `yaml:"macos_profile"`
	Installer       string `yaml:"installer"`
	Keystore        string `yaml:"keystore"`
	KeyAlias        string `yaml:"key_alias"`
	Notarize        string `yaml:"notarize"`
	Certificate     string `yaml:"certificate"`
	SignCommand     string `yaml:"sign_command"`
	TimestampURL    string `yaml:"timestamp_url"`
}

// BuildConfig is nsgo.yaml's build section.
type BuildConfig struct {
	Output           string   `yaml:"output"`
	Targets          []string `yaml:"targets"`
	LDFlags          []string `yaml:"ldflags"`
	Tags             []string `yaml:"tags"`
	ReleaseTags      []string `yaml:"release_tags"`
	Open             *bool    `yaml:"open"`
	FPS              any      `yaml:"fps"`
	Installers       *bool    `yaml:"installers"`
	SkipInstallers   []string `yaml:"skip_installers"`
	Jobs             int      `yaml:"jobs"`
	HarmonyosBundles string   `yaml:"harmonyos_bundles"`

	// AllowResources lists exact project-relative files and dot-directories
	// to include despite the default resource packaging checks.
	AllowResources []string `yaml:"allow_resources"`
}

// Load reads dir's nsgo.yaml strictly, refuses what nsgo build refuses with
// the same errors, and fills the documented defaults. Load makes no network or
// Git calls.
func Load(dir string) (*Config, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(abs, "nsgo.yaml"))
	if err != nil {
		return nil, err
	}
	c := &Config{Dir: abs}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(c); err != nil {
		return nil, fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.Validate(); err != nil {
		// Reserve os.ErrNotExist for a missing nsgo.yaml so callers that fall
		// back to a bare directory do not hide missing assets named in it.
		return nil, fmt.Errorf("%s", err)
	}
	return c, nil
}

// LoadPlugins reads only the plugins of dir's nsgo.yaml, ignoring fields this version does not know, as a newer NSGo's template writes, and checking nothing else.
func LoadPlugins(dir string) (*Config, error) {
	data, err := os.ReadFile(filepath.Join(dir, "nsgo.yaml"))
	if err != nil {
		return nil, err
	}
	var file struct {
		Plugins map[string]yaml.Node `yaml:"plugins"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("nsgo.yaml: %w", err)
	}
	return &Config{Dir: dir, Plugins: file.Plugins}, nil
}

// Validate checks c against nsgo.yaml's rules and fills defaults and resolved
// paths without making network or Git calls.
func (c *Config) Validate() error {
	if c.Name == "" {
		return fmt.Errorf("nsgo.yaml: name is required")
	}
	if err := c.validateAppleMinimums(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateIPadMultitasking(); err != nil {
		return err
	}
	if err := c.validateAssetPacks(); err != nil {
		return err
	}
	if strings.Contains(c.Name, "'") && strings.Contains(c.Name, `"`) {
		return fmt.Errorf("nsgo.yaml: name %q has both a single and a double quote, which go build cannot pass to the app; use one kind", c.Name)
	}
	for _, moved := range []struct {
		key   string
		value any
	}{{"capabilities", c.Capabilities}, {"theme", c.Theme}, {"tailwind", c.Tailwind}, {"status_bar", c.StatusBar}} {
		if moved.value != nil {
			return fmt.Errorf("nsgo.yaml: %s is nsgo-tsx's plugin setting now: move it under plugins' github.com/nsgo-dev/nsgo-tsx/cmd/nsgo-tsx", moved.key)
		}
	}
	if _, err := c.ParseRegistries(); err != nil {
		return err
	}
	if _, err := c.ParsePlugins(); err != nil {
		return err
	}
	if err := c.validateLicenses(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateCompliance(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateStoreVitals(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if c.ID == "" {
		c.ID = GeneratedID(c.Name)
		c.idDefault = true
	}
	if c.Version == "" {
		c.Version = "0.0.0"
	}
	switch c.Appearance {
	case "", "light", "dark":
	default:
		return fmt.Errorf("nsgo.yaml: appearance is %q; use light, dark or leave it out", c.Appearance)
	}
	if err := c.validateWeb(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	switch c.Web.Orientation {
	case "", "any", "portrait", "landscape":
	default:
		return fmt.Errorf("nsgo.yaml: web.orientation is %q; use any, portrait or landscape", c.Web.Orientation)
	}
	switch c.Web.Compress {
	case "", "gzip", "brotli", "off":
	default:
		return fmt.Errorf("nsgo.yaml: web.compress is %q; use gzip, brotli or off", c.Web.Compress)
	}
	if err := c.validateLaunchScreen(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if c.Window != nil {
		return fmt.Errorf("nsgo.yaml: window is set in Go now: nsgo.Run(Root, nsgo.WindowSize(width, height)), or desktop.WindowOptions")
	}
	if c.Dev.FPS != nil || c.Build.FPS != nil {
		return fmt.Errorf("nsgo.yaml: fps is gone: start the app with --nsgo-fps, or run nsgo dev -fps")
	}
	if owner, name, ok := strings.Cut(c.Releases.GitHub, "/"); c.Releases.GitHub != "" && (!ok || owner == "" || name == "" || strings.Contains(name, "/")) {
		return fmt.Errorf("nsgo.yaml: release.github %q is not owner/name", c.Releases.GitHub)
	}
	if c.Linux.AppImageUpdate != nil {
		if err := ValidateAppImageUpdate(*c.Linux.AppImageUpdate); err != nil {
			return fmt.Errorf("nsgo.yaml: linux.appimage_update: %w", err)
		}
	}
	if err := ValidateSkipInstallers(c.Build.SkipInstallers); err != nil {
		return fmt.Errorf("nsgo.yaml: build.skip_installers: %w", err)
	}
	if err := validateAllowResources(c.Build.AllowResources); err != nil {
		return err
	}
	switch c.MiniGame.Orientation {
	case "", "portrait", "landscape":
	default:
		return fmt.Errorf("nsgo.yaml: minigame.orientation %q must be portrait or landscape", c.MiniGame.Orientation)
	}
	if err := validateSubpackages("minigame.subpackages", c.MiniGame.Subpackages); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := validateSubpackages("miniprogram.subpackages", c.MiniProgram.Subpackages); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateWasm(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if c.MiniProgram.WeChatSpeechPlugin != "" {
		v := strings.TrimSpace(c.MiniProgram.WeChatSpeechPlugin)
		if v == "" || strings.ContainsAny(v, " \t\r\n") {
			return fmt.Errorf("nsgo.yaml: miniprogram.wechat_speech_plugin %q must be a plugin version such as 0.3.5", c.MiniProgram.WeChatSpeechPlugin)
		}
		c.MiniProgram.WeChatSpeechPlugin = v
	}
	for _, field := range []struct {
		name string
		tags []string
	}{{"build.tags", c.Build.Tags}, {"build.release_tags", c.Build.ReleaseTags}} {
		for _, tag := range field.tags {
			if !ValidTag(tag) {
				return fmt.Errorf("nsgo.yaml: %s has %q; a build tag is letters, digits, underscores and dots, one to an item", field.name, tag)
			}
		}
	}
	if c.Dev.Target == "" {
		c.Dev.Target = "native"
	}
	if c.Build.Output == "" {
		c.Build.Output = "dist"
	}
	c.Build.Output = c.Resolve(c.Build.Output)
	for i, perm := range c.Android.Permissions {
		if !strings.Contains(perm, ".") {
			c.Android.Permissions[i] = "android.permission." + perm
		}
	}
	for i, perm := range c.Harmonyos.Permissions {
		if !strings.Contains(perm, ".") {
			c.Harmonyos.Permissions[i] = "ohos.permission." + perm
		}
	}
	if c.I18n.Dir == "" {
		c.I18n.Dir = "locales"
	}
	c.I18n.Dir = c.Resolve(c.I18n.Dir)
	if c.Store.Dir != "" {
		c.Store.Dir = c.Resolve(c.Store.Dir)
	}
	if err := c.validateStore(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if c.Store.DataSafety != "" {
		trimmed := strings.TrimSpace(c.Store.DataSafety)
		if trimmed == "" {
			return fmt.Errorf("nsgo.yaml: store.data_safety must not be blank")
		}
		c.Store.DataSafety = c.Resolve(trimmed)
	}
	if c.I18n.Source == "" {
		c.I18n.Source = "en"
	}
	switch c.I18n.Coverage {
	case "", "warn", "off":
	default:
		return fmt.Errorf("nsgo.yaml: i18n.coverage is %q; use warn or off", c.I18n.Coverage)
	}
	if err := c.validateFileTypes(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateURLSchemes(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateBeforeUninstall(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateAppLinks(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validatePackage(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateCommands(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateDevServices(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateAndroidShareTypes(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateAndroidPlayGames(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateAndroidChannels(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateIOSShareTypes(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateWidgets(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateKeychainAccessGroups(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateAppClip(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateQuickLook(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateKeyboard(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validatePrivacy(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateTestFlight(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateCloud(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateAttest(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateUpdates(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateSteam(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := ValidateLinuxDeps("linux", c.Linux.Depends, c.Linux.Recommends); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.validateLinuxCategories(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if c.Linux.Share != "" {
		c.Linux.Share = c.Resolve(c.Linux.Share)
	}
	for _, path := range []*string{
		&c.Sign.Profile, &c.Sign.WatchProfile, &c.Sign.WidgetsProfile, &c.Sign.ShareProfile,
		&c.Sign.AssetPacksProfile, &c.Sign.ClipProfile, &c.Sign.QuickLookProfile, &c.Sign.QuickLookThumbnailProfile, &c.Sign.KeyboardProfile, &c.Sign.MacOSProfile,
		&c.Sign.Keystore, &c.Sign.Certificate,
	} {
		if *path != "" {
			*path = c.Resolve(*path)
		}
	}
	if len(c.Build.Targets) == 0 {
		c.Build.Targets = []string{"macos_" + goArchName(runtime.GOARCH)}
	}
	if slices.Contains(c.Build.Targets, "all") {
		c.allTargets = true
	}
	expanded, err := targets.Expand(c.Build.Targets)
	if err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	c.Build.Targets = expanded
	if err := c.resolveIcons(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	if err := c.resolveInstallerFiles(); err != nil {
		return fmt.Errorf("nsgo.yaml: %w", err)
	}
	return nil
}

// Channel is the channel the builds are handed out through: updates.channel,
// else "direct" when updates.key is set, else "none".
func (c *Config) Channel() string {
	switch {
	case c.Updates.Channel != "":
		return c.Updates.Channel
	case c.Updates.Key != "":
		return ChannelDirect
	}
	return ChannelNone
}

// BundleVersion is the build's number: BuildNumber when positive, else Version.
func (c *Config) BundleVersion() string {
	if c.BuildNumber > 0 {
		return strconv.Itoa(c.BuildNumber)
	}
	return c.Version
}

// VersionCode numbers the build as Android's versionCode does: BuildNumber, else VersionCode of Version.
func (c *Config) VersionCode() int {
	if c.BuildNumber > 0 {
		return c.BuildNumber
	}
	return VersionCode(c.Version)
}

// VersionCode turns a version like 1.2.3 into Android's integer code, 10203. A
// version that is not dotted numbers codes as 1.
func VersionCode(version string) int {
	parts := strings.Split(version, ".")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	code := 0
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return 1
		}
		code = code*100 + n
	}
	for i := len(parts); i < 3; i++ {
		code *= 100
	}
	if code > 2100000000 {
		return 2100000000
	}
	if code < 1 {
		return 1
	}
	return code
}

// Resolve makes a path from nsgo.yaml absolute against Dir.
func (c *Config) Resolve(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(c.Dir, path)
}

// DefaultID reports whether ID was generated from Name because nsgo.yaml gave
// no id.
func (c *Config) DefaultID() bool { return c.idDefault }

// AllTargets reports whether nsgo.yaml's build.targets listed "all" before
// target expansion.
func (c *Config) AllTargets() bool { return c.allTargets }

// OpenOutput reports whether nsgo build opens its output directory.
func (c *Config) OpenOutput() bool { return c.Build.Open != nil && *c.Build.Open }

// HotReload reports whether nsgo dev rebuilds the app on changes (true by default).
func (c *Config) HotReload() bool { return c.Dev.HotReload == nil || *c.Dev.HotReload }

// UpdatesAutomatic reports whether the app checks for updates on its own (true by default).
func (c *Config) UpdatesAutomatic() bool {
	return c.Updates.Automatic == nil || *c.Updates.Automatic
}

// UpdatesInterval is how long automatic update checks leave between them: updates.interval, else a day.
func (c *Config) UpdatesInterval() time.Duration {
	if d, err := time.ParseDuration(c.Updates.Interval); err == nil && c.Updates.Interval != "" {
		return d
	}
	return 24 * time.Hour
}

// TagPrefix is what a release's tag adds before the version, "v" by default.
func (c *Config) TagPrefix() string {
	if c.Releases.TagPrefix != nil {
		return *c.Releases.TagPrefix
	}
	return "v"
}

// IOSRequiresFullScreen is the iOS package's UIRequiresFullScreen value.
func (c *Config) IOSRequiresFullScreen() bool {
	return c.Apple.RequiresFullScreen == nil || *c.Apple.RequiresFullScreen
}

// IOSSupportsMultipleScenes is the iOS package's UIApplicationSupportsMultipleScenes value.
func (c *Config) IOSSupportsMultipleScenes() bool {
	return c.Apple.MultipleScenes != nil && *c.Apple.MultipleScenes
}

// IOSHasIPadOrientations says whether the iOS package declares iPad orientations.
func (c *Config) IOSHasIPadOrientations() bool {
	return len(c.Apple.Orientations) > 0 || !c.IOSRequiresFullScreen()
}

// MacOSCategory returns the bundle's category, with Games as the default for a
// project marked as a game when neither macos.category nor
// apple.info.LSApplicationCategoryType is set.
func (c *Config) MacOSCategory() string {
	_, custom := c.Apple.Info["LSApplicationCategoryType"]
	if c.MacOS.Category == "" && c.Game && !custom {
		return "public.app-category.games"
	}
	return c.MacOS.Category
}

// LinuxCategories returns Linux.Categories, adding "Game" when Game is true.
func (c *Config) LinuxCategories() []string {
	categories := c.Linux.Categories
	if c.Game && !slices.Contains(categories, "Game") {
		return append(slices.Clone(categories), "Game")
	}
	return categories
}

// PackageSlug is what the files of an app's installers and its Linux packages
// are named by: explicit Package when set, else its name in lowercase ASCII
// words joined by hyphens, else the last part of its ID for a name with no
// such words, else "app".
func (c *Config) PackageSlug() string {
	if c.Package != "" {
		return c.Package
	}
	if s := slug(c.Name); s != "" {
		return s
	}
	id := c.ID
	if i := strings.LastIndexByte(id, '.'); i >= 0 {
		id = id[i+1:]
	}
	if s := slug(id); s != "" {
		return s
	}
	return "app"
}

// ParseRegistries reads and validates nsgo.yaml's registries mapping strictly,
// returning entries sorted by Name, or nil when none are configured.
func (c *Config) ParseRegistries() ([]Registry, error) {
	return parseRegistries(&c.Registries, c.Dir)
}

// GeneratedID is the bundle ID of a project whose nsgo.yaml gives none, made
// from its name: "dev.nsgo." and the name's ASCII letters and digits, after
// "app" when they are none or start with a digit.
func GeneratedID(name string) string {
	part := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, name)
	if part == "" || part[0] >= '0' && part[0] <= '9' {
		part = "app" + part
	}
	return "dev.nsgo." + part
}

func slug(s string) string {
	var b strings.Builder
	hyphen := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if hyphen && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			hyphen = false
		} else {
			hyphen = true
		}
	}
	return b.String()
}

func goArchName(arch string) string {
	if arch == "amd64" {
		return "x64"
	}
	return arch
}
