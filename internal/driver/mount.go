package driver

import (
	"cmp"
	"fmt"
	"image"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// NodeID identifies a view of one tree. IDs start at 1, stay dense and
// are reused after a Delete.
type NodeID uint32

// ViewKind is the kind of native view a node mounts.
type ViewKind uint8

const (
	// KindView is a container: background, border, corners and presses.
	KindView ViewKind = iota + 1
	// KindText draws a TextLayout the engine prepared.
	KindText
	// KindInput is the platform's text field.
	KindInput
	// KindScroll scrolls its children; ItemScrollContent sizes them.
	KindScroll
	// KindImage shows an image the platform loads (ItemImage).
	KindImage
	// KindModal is a layer covering the root view or an outer modal,
	// presented when inserted and dismissed when removed (ItemModal).
	KindModal
	// KindCanvas plays a Drawing (ItemCanvas).
	KindCanvas
	// KindWeb hosts the platform's web view, filling it (ItemWeb).
	KindWeb
	// KindVideo hosts the platform's video player, filling it (ItemVideo).
	KindVideo
	// KindNative hosts a view of a component the app registered, filling
	// it (ItemNative).
	KindNative
	// KindShader fills itself with a fragment shader on the GPU
	// (ItemShader).
	KindShader
	// KindGPU hosts a native 3D GPU-backed surface (ItemGPU, docs/architecture/gpu.md).
	KindGPU
)

// ItemKind is what a mount item does.
type ItemKind uint8

const (
	// ItemCreate makes a detached view of Kind for ID.
	ItemCreate ItemKind = iota + 1
	// ItemInsert inserts or moves ID into Parent, below sibling Before
	// (on top when 0). Siblings rather than indices, so views a platform
	// adds of its own cannot shift positions.
	ItemInsert
	// ItemRemove detaches ID from its parent and keeps it.
	ItemRemove
	// ItemDelete detaches and destroys ID; its ID may be created again
	// later in the same batch.
	ItemDelete
	// ItemFrame moves and sizes ID relative to its parent (Frame).
	ItemFrame
	// ItemViewStyle sets what any view draws (ViewStyle).
	ItemViewStyle
	// ItemText sets a text view's content (Text).
	ItemText
	// ItemInput configures a text field (Input).
	ItemInput
	// ItemInputValue sets a text field's value (Value) unless the user
	// edited it after the edit numbered Count.
	ItemInputValue
	// ItemEvents sets which events the view reports (Events).
	ItemEvents
	// ItemViewProps sets accessibility and identity (ViewProps).
	ItemViewProps
	// ItemScrollConfig configures a scroll view (Scroll).
	ItemScrollConfig
	// ItemScrollContent sets the size of a scroll view's content (Size).
	ItemScrollContent
	// ItemFocus moves keyboard focus to ID.
	ItemFocus
	// ItemBlur takes keyboard focus away from ID.
	ItemBlur
	// ItemImage sets an image view's source and look (Image).
	ItemImage
	// ItemModal configures a modal (Modal).
	ItemModal
	// ItemAlert shows a native alert (Alert); the platform answers with
	// EventAlert.
	ItemAlert
	// ItemDismissKeyboard takes focus away from the focused text field.
	ItemDismissKeyboard
	// ItemScrollTo scrolls ID (a scroll view or multiline input) to Point (its content's offset, UIKit's contentOffset: ContentInset makes it negative at the start), animated when Animated; the platform clamps it and reports EventScroll. Platforms count the ItemScrollTo and ItemScrollBy items they applied to each view and report the count with
	// its offsets.
	ItemScrollTo
	// ItemCanvas replaces a canvas's drawing (Drawing), in the view's
	// coordinates.
	ItemCanvas
	// ItemSetClipboard puts Value on the clipboard. On marks it sensitive, a secret the platform keeps out of clipboard history, managers, other devices and its own previews where it can; Time, when positive, is how long until it expires, which platforms with a native expiration (iOS) set as well, while core sends ItemClearClipboard after it on every platform.
	ItemSetClipboard
	// ItemReadClipboard asks for what Clipboard names; the platform
	// answers with EventClipboard carrying Count.
	ItemReadClipboard
	// ItemAnnounce has the screen reader say Value.
	ItemAnnounce
	// ItemInputSource selects the keyboard input source named Value, or
	// with none goes back to the one it replaced, where the platform lets
	// an app.
	ItemInputSource
	// ItemKeymap replaces the surface's keyboard shortcuts (Keys), and whether it reports every key going down and up (HeldKeys); the platform consumes matching key presses and reports EventKey.
	ItemKeymap
	// ItemStatusBar sets the status bar (StatusBar): the layers of
	// settings merged.
	ItemStatusBar
	// ItemTitle sets the window's or page's title (Value).
	ItemTitle
	// ItemBackUnhandled says nothing took the last EventBack: Android
	// leaves the app, as its back button does; others ignore it.
	ItemBackUnhandled
	// ItemWindow asks the desktop window to change (Window); platforms
	// without one ignore it.
	ItemWindow
	// ItemMenu replaces the application menu (Menu; nil restores the
	// platform's); a chosen item is reported with EventMenu.
	ItemMenu
	// ItemWeb configures a web view (Web).
	ItemWeb
	// ItemWebCommand has a web view do WebCommand, with Value for the message or script and Data for commands such as WebLoad.
	ItemWebCommand
	// ItemVideo configures a video (Video).
	ItemVideo
	// ItemVideoSeek jumps a video to Time.
	ItemVideoSeek
	// ItemNative names a native view's component and sets its changed
	// props (Native).
	ItemNative
	// ItemNativeCommand has a native view's component run the command
	// Value with Data.
	ItemNativeCommand
	// ItemAnimation changes the native animation graph (Animation), after
	// the batch's views exist.
	ItemAnimation
	// ItemZoomTo zooms a zoomable scroll view (Zoom), animated when
	// Animated; the platform clamps it and reports EventScroll.
	ItemZoomTo
	// ItemImageInfo loads Image's Source, keeping its bytes for the views
	// that show it next; the platform answers with EventImageInfo carrying
	// Count.
	ItemImageInfo
	// ItemSelection selects Selection in text field ID, after the batch's
	// value; the platform clamps it to the text.
	ItemSelection
	// ItemScrollBy moves scroll view ID's offset by Point without
	// clamping it, carrying a drag or glide in flight along, so the
	// visible content stays in place as rows above it change size.
	ItemScrollBy
	// ItemStickyCells replaces the sticky cells of scroll view ID
	// (Sticky): on every scroll the platform moves each along the main
	// axis by clamp(offset - Start, 0, End - Start) from its frame.
	ItemStickyCells
	// ItemAccessibilityLabel changes the label (Value) of a view whose
	// ViewProps were sent before, and nothing else: a label following app
	// state changes alone, so the rest is not sent again.
	ItemAccessibilityLabel
	// ItemAccessibilityFocus moves the screen reader's focus to ID, or to
	// the CanvasNode whose ID matches Value when Value is non-empty.
	ItemAccessibilityFocus
	// ItemScreen configures a screen's system header (Screen) on the
	// platforms that report header heights, before the screen is
	// inserted and when it changes.
	ItemScreen
	// ItemOverflow gives the area ID's children cover outside its bounds by their layout frames (Frame, in its own coordinates), or zero Bounds when they stay inside, for platforms to look for a touch's target there; see Reach. Transformed says a child, or one of theirs, has been drawn transformed and may show anywhere, so a hit test looks in the children wherever the point is; see ReachView. Sent only when either changes.
	ItemOverflow
	// ItemBlockNative stops the scroll views around ID, the touch
	// responder, from taking the touches until they end, or lets them
	// again with no ID.
	ItemBlockNative
	// ItemShader sets a shader view's program and uniforms (Shader), or a
	// view's effect, transition or screen shader (Shader.Role), nil
	// Shader taking it away.
	ItemShader
	// ItemSetClipboardImage puts the encoded image Data ([]byte) on the
	// clipboard.
	ItemSetClipboardImage
	// ItemOpenURL opens Value outside the app; the platform answers with
	// EventOpenURL carrying Count.
	ItemOpenURL
	// ItemPickImages shows the system's photo picker for Pick; the
	// platform answers with EventPick carrying Count.
	ItemPickImages
	// ItemAppearance shows the app in Appearance whatever the system's,
	// native chrome included.
	ItemAppearance
	// ItemPopupMenu shows Menu as the platform's context menu at Point,
	// in the root's points; desktops report a chosen item with EventMenu
	// and answer with EventMenuClosed carrying Count.
	ItemPopupMenu
	// ItemQuit ends the app: desktops close the window and return from
	// Run, Android finishes its activity; iOS and the web ignore it. On
	// says the app restarts, which nsgo.Run does once Run returns.
	ItemQuit
	// ItemBackPreview answers EventBackStarted with the screen a back now
	// pops (ID), for the platform to move it with the gesture; 0 when back
	// goes elsewhere first or nothing pops. With Uncovered, ID is a view of
	// the app's own stack and Uncovered the one it uncovers.
	ItemBackPreview
	// ItemHistory is how many entries back can go through (Count): the
	// screens above each stack's first and the modals shown. The web
	// keeps that many browser history entries; others ignore it.
	ItemHistory
	// ItemPickFiles shows the system's file picker for Files; the
	// platform answers with EventFiles carrying Count.
	ItemPickFiles
	// ItemSaveFile shows the system's save dialog for Save and saves the
	// file where the user chose; the platform answers with EventFiles
	// carrying Count.
	ItemSaveFile
	// ItemDirection says whether the app lays out right to left (RTL), as
	// the language it shows is written, whatever the system's, and that
	// language (Language), and whether the app forces it (Forced,
	// Scope.SetLocale): on its first commit and when any changes.
	// Platforms whose own motion follows a direction, as iOS's navigation,
	// take it, those that draw menus label them in the language, and
	// standalone apps apply a forced one to what the system says in the
	// app (from the next launch on Apple platforms, and immediately on
	// Android 13+, Windows and Linux).
	ItemDirection
	// ItemPickScreenColor lets the user pick a color on the screen: the
	// system's color sampler or the browser's EyeDropper, answered with
	// EventFiles Count, Finished with the color in Data, a Color. Sent only
	// where the environment says ScreenColor.
	ItemPickScreenColor
	// ItemPickDirectories shows the system's folder picker for
	// Directories; the platform answers with EventFiles carrying Count.
	ItemPickDirectories
	// ItemOpenFile opens the file Open in the app the system associates
	// with it; the platform answers with EventFiles carrying Count.
	ItemOpenFile
	// ItemShare shows the system's share sheet for Share; the platform
	// answers with EventFiles carrying Count once it shows.
	ItemShare
	// ItemInstallPackage hands Open to the platform's package installer.
	// EventFiles carrying Count reports when Linux finishes or when
	// Android opens the system installer for the user to confirm.
	ItemInstallPackage
	// ItemCanInstallPackages asks whether the user lets the app install
	// packages; Android answers with EventFiles carrying Count.
	ItemCanInstallPackages
	// ItemInstallSettings opens the system's setting that lets the app
	// install packages; Android answers with EventFiles carrying Count.
	ItemInstallSettings
	// ItemOpenSurface opens a window, a panel or a tray icon's view
	// (Surface) for the tree the core numbered Surface.ID, which the
	// platform attaches to the engine (engine.Engine.Attach). Only the
	// app's own surface, the first, is sent it.
	ItemOpenSurface
	// ItemTray adds, changes or removes a tray icon (Tray); the app's own
	// surface is sent it, and EventTray reports its clicks.
	ItemTray
	// ItemTrayMenu shows Menu at the place of tray icon Tray.ID, numbered
	// Count as ItemPopupMenu's menus are.
	ItemTrayMenu
	// ItemHotKeys replaces the app's global shortcuts (Keys, each with its ID), which fire whichever app has the focus with EventHotKey. The platform answers each key with EventHotKeyState once it knows whether the key registered.
	ItemHotKeys
	// ItemDock shows the app in the Dock and the app switcher (On), or
	// leaves it to its tray icon and windows.
	ItemDock
	// ItemSetLaunchAtLogin has the system start the app as the user logs
	// in (On), or no more.
	ItemSetLaunchAtLogin
	// ItemLaunchAtLogin asks whether the system starts the app at login;
	// the platform answers with EventLaunchAtLogin carrying Count.
	ItemLaunchAtLogin
	// ItemShaderTransition starts view ID's shader transition, or a
	// page's or a dialog's (ShaderTransition, ShaderNav): it comes first in
	// its batch, so the platform pictures what the view shows before the
	// batch as the transition's first side.
	ItemShaderTransition
	// ItemShaderInput says what view ID's shader pictures changed in the
	// batch, so the platform pictures it again once the batch is applied:
	// an effect's or a transition's children, a screen shader's surface.
	ItemShaderInput
	// ItemSpeech starts, stops or aborts speech session Count (Speech);
	// the platform reports it with EventSpeech carrying Count.
	ItemSpeech
	// ItemTakePhoto shows the system's camera to take one photo, prepared
	// as Pick says; the platform answers with EventPick carrying Count,
	// Text saying what failed. Sent only where the environment says
	// Camera.
	ItemTakePhoto
	// ItemMatch has view ID, which the batch creates and inserts, move and
	// resize from the frame view Before shows, which the batch deletes,
	// on the batch's LayoutAnimation Update instead of appearing with its
	// Create; Before stops showing at once (View.MatchID). It comes after
	// the round's inserts and before its deletes, so both views are in
	// place, and only in a batch whose LayoutAnimation has an Update.
	ItemMatch
	// ItemCheckForUpdates asks the platform's updater for a newer version
	// of the app, in the background when On; the platform answers with
	// EventUpdate carrying Count.
	ItemCheckForUpdates
	// ItemHaptic plays haptic feedback Count (a Haptic) where the device
	// has it and the user allows it.
	ItemHaptic
	// ItemNotificationPermission asks whether the app may show
	// notifications, with the system's prompt when On; the platform
	// answers with EventNotification carrying Count and the permission as
	// Index (a NotificationPermission).
	ItemNotificationPermission
	// ItemShowNotification shows Notification, or schedules it for its At, replacing one of its ID, shown or pending; the platform answers with EventNotification carrying Count, Finished when the system took it.
	ItemShowNotification
	// ItemCloseNotification removes the notification whose ID is Value, shown or pending, and every notification ShowNotification showed when Value is empty (core.Scope.CloseNotifications).
	ItemCloseNotification
	// ItemBadge shows Count on the app's icon; 0 clears it.
	ItemBadge
	// ItemBiometricAvailability asks whether an enrolled biometric can be
	// used (On false), or whether a device credential is configured (On true);
	// the platform answers with EventBiometric and its kind (or 1/0) in Index.
	ItemBiometricAvailability
	// ItemBiometricAuthenticate asks the user to authenticate with the
	// reason in Value, allowing device credential fallback when On is true;
	// the platform answers with EventBiometric and its result in Index.
	ItemBiometricAuthenticate
	// ItemQuitResponse answers EventQuitRequest Count, after the kinds Android's Protocol.java mirrors so that they keep their values. On permits the platform's pending termination request; false cancels it.
	ItemQuitResponse
	// ItemOverlayPermission asks whether the app may show windows over other apps, Android's SYSTEM_ALERT_WINDOW, opening the system's setting for the app when On; the platform answers with EventOverlayPermission carrying Count and the permission as Index (an OverlayPermission), after the setting once the app is back in front.
	ItemOverlayPermission
	// ItemPermission, after the kinds Android's Protocol.java mirrors, carries Permission, a request numbered Count about one of the system's permissions; the platform answers each one but PermissionStopGuide with EventPermission carrying Count, the status as Index.
	ItemPermission
	// ItemRevealFile shows Open in the system file manager, selected.
	ItemRevealFile
	// ItemTrashFile moves Open to the system Trash or Recycle Bin.
	ItemTrashFile
	// ItemKeepAwake takes a power assertion described by Awake and identified
	// by Count; ItemReleaseAwake releases the assertion identified by Count.
	ItemKeepAwake
	ItemReleaseAwake
	// ItemTaskProgress, after the kinds Android's Protocol.java mirrors, sets the app's task progress bar to Progress.
	ItemTaskProgress
	// ItemAudio asks of sound or player Count what Audio says; the platform reports it with EventAudio carrying Count. The core sends none where the environment says no Audio.
	ItemAudio
	// ItemAuthSession asks of auth session Count what Auth says; the platform reports it with EventAuthSession carrying Count.
	ItemAuthSession
	// ItemSignInWithApple shows Sign in with Apple's sheet for AppleSignIn; the platform answers with EventSignInWithApple carrying Count, Data an *AppleCredential once the user signs in, else Text the AppleSignIn error. The core sends none where the environment says no SignInWithApple.
	ItemSignInWithApple
	// ItemAppleCredentialState asks the state of the Sign in with Apple credential of the user whose ID is Value; the platform answers with EventSignInWithApple carrying Count, Index the state (AppleCredentialAuthorized, ...), else Text the AppleSignIn error. The core sends none where the environment says no SignInWithApple.
	ItemAppleCredentialState
	// ItemDockMenu, after the kinds Android's Protocol.java mirrors, replaces the app icon's menu (Menu; nil removes it); a chosen item is reported with EventDockMenu.
	ItemDockMenu
	// ItemRecentFile records Value in the platform's recent documents, or clears the app's when On.
	ItemRecentFile
	// ItemSpeak asks the platform's speech synthesizer what Speak says, of utterance or request Count; the platform reports it with EventSpeak carrying Count. The core sends none where the environment says no Speak.
	ItemSpeak
	// ItemSensor starts, stops or queries sensor session Count.
	ItemSensor
	// ItemPurchase asks the platform's store what Purchase says; the platform answers with EventPurchase carrying Count and Data a *PurchaseAnswer. The core sends none where the environment says no Purchases.
	ItemPurchase
	// ItemWebCookies sets, lists or clears what Cookies asks of the persistent store the app's web views share; the platform answers with EventWebCookies carrying Count, Text why it failed and, for a list, Data.
	ItemWebCookies
	// ItemLookUp shows the platform's dictionary panel for Value, drawn over Frame, a box in the surface.
	ItemLookUp
	// ItemPictureInPicture configures a detached custom-content tree.
	ItemPictureInPicture
	// ItemPictureInPictureCommand starts, stops or acknowledges restoration.
	ItemPictureInPictureCommand
	// ItemScanCode shows the system's camera to read one code of the kinds Scan asks for; the platform answers with EventPick carrying Count and Data the *ScannedCode read, none when the user closed it, Text saying what failed. Sent only where the environment says ScanCode.
	ItemScanCode
	// ItemQuickLook shows the system's file preview panel on QuickLook's Paths, starting at its Index. Sent only where the environment says CanQuickLook.
	ItemQuickLook
	// ItemOrientation asks the app to use the Orientation mask in Count, or the platform default when zero.
	ItemOrientation

	// ItemKeepImage pins the canvas image cache entry named by Value
	// (ImageSource.Key) so it stays out of LRU eviction while kept;
	// ItemReleaseImage releases one pin of Value, letting it be evicted once
	// its count reaches zero.
	ItemKeepImage
	ItemReleaseImage
	// ItemReleaseOffscreen releases the cached offscreen surface for OffscreenID.
	ItemReleaseOffscreen
	// ItemRequestReview asks the platform's store to show an in-app rating prompt. Sent only where the environment says CanRequestReview.
	ItemRequestReview
	// ItemGPU configures a KindGPU view's swapchain color/depth formats and sample count (GPU).
	ItemGPU
	// ItemSavePreflightAnswer answers EventSavePreflight Count. On permits
	// the write, Value holds the reason for a refusal, and Data carries an
	// optional uint32 attempt number when non-zero.
	ItemSavePreflightAnswer
	// ItemSaveFilePreflight is ItemSaveFile with preflight on Android's pipe.
	// It keeps the existing save item's wire format unchanged.
	ItemSaveFilePreflight
	// ItemDiskSpace asks for the capacity of the volume containing Value, answered by EventDiskSpace carrying Count.
	ItemDiskSpace

	// ItemDiscovery starts or stops a DNS-SD operation numbered by Count.
	ItemDiscovery
	// ItemSystemGestures replaces the surface's gesture deferrals with SystemGestures.
	ItemSystemGestures
	// ItemCursorPoint asks for the desktop pointer position and receives EventCursorPoint with the same Count.
	ItemCursorPoint
	// ItemPointerLock captures relative motion for ID, numbered Count.
	// On requests a lock. A false On releases the matching request.
	ItemPointerLock
	// ItemHapticPattern replaces the current haptic pattern, or stops it when empty.
	ItemHapticPattern
	// ItemPageHead replaces the web document's scoped title and description. Sent only to a web backend; an embedded app leaves its host's head alone.
	ItemPageHead
	// ItemEditMenu opens or closes the platform's touch edit menu on input ID (UIEditMenuInteraction on iOS, a floating ActionMode on Android), anchored clear of Frame in the surface's points and offering the EditAction bits in Count; Count 0 closes any edit menu open on the input. Choosing Cut, Copy or Select All reports EventEditAction on ID with that action in Count; Paste runs the input's own paste (EventPaste).
	ItemEditMenu
	// ItemImageCacheLimit sets the maximum number of encoded image bytes kept in memory (Bytes). Negative values are clamped to zero by the core.
	ItemImageCacheLimit
	// ItemMiniProgramSignIn asks for a platform login code, answered by EventMiniProgramSignIn. On permits a host-account prompt on Douyin. Sent only where MiniProgramSignIn is available.
	ItemMiniProgramSignIn
	// ItemAppClipOverlay presents (On) or dismisses the calling scope's full-app recommendation. Count identifies its owner request and Value is bottom or bottom-raised. iOS App Clips alone send it.
	ItemAppClipOverlay
	// ItemSetClipboardItems replaces the clipboard with Data ([]ClipboardItem). When Count is nonzero, EventClipboard reports the outcome.
	ItemSetClipboardItems
	// ItemNowPlaying replaces the app's publication (NowPlaying), or clears it when nil.
	ItemNowPlaying
	// ItemCapture requests a PNG of ID, or of the surface for zero. EventFiles answers Count with the bytes.
	ItemCapture
	// ItemOpenDirectory reopens a persisted directory grant named by Value (Directory.Token as the platform made it, ParseDirectoryToken's), On saying the grant was made for writing. EventFiles answers Count with Data (a Directory) or Text explaining why reopening failed.
	ItemOpenDirectory
	// ItemReleaseDirectory releases a persisted directory grant named by Value and On as ItemOpenDirectory has them. EventFiles answers Count with Text empty on success or the reason for failure.
	ItemReleaseDirectory
	// ItemRenderDrawing plays RenderDrawing into an offscreen bitmap. EventFiles answers Count with *image.RGBA in Data.
	ItemRenderDrawing
	// ItemSavePhoto is ItemSaveFile targeting the photo library on Android's pipe.
	ItemSavePhoto
	// ItemSetClipboardFiles replaces the clipboard with the local files at Data ([]string, absolute paths), as a file manager's copy does. When Count is nonzero, EventClipboard reports the outcome in a ClipboardResult. Sent only where Environment.ClipboardFiles is set.
	ItemSetClipboardFiles
	// ItemIdleTime asks for the time since the user's last input in any app and receives EventIdleTime with the same Count.
	ItemIdleTime
	// ItemAgeRange asks the platform for the user's age range and verification or supervision status (AgeRange); the platform answers with EventAgeRange carrying Count and Data an *AgeRangeAnswer. Sent only where the environment says AgeRange.
	ItemAgeRange
	// ItemWatchPointer starts (On) or stops observing global pointer events outside the app's windows; the platform reports them with EventPointerWatch. Sent only where Environment.CanWatchPointer is set.
	ItemWatchPointer
	// ItemTrimMemory asks the platform to drop its rebuildable unkept caches (encoded/decoded image caches and canvas images) after memory pressure handlers return. Count carries the MemoryPressure level.
	ItemTrimMemory
	// ItemClearTextSelection clears any active selectable-text highlight and cancels an in-progress text-selection drag.
	ItemClearTextSelection
	// ItemClearClipboard empties the clipboard if it still holds the text Value that this platform's last ItemSetClipboard put there, unchanged since; anything copied after it, by this app or another, stays. Core sends it when an ItemSetClipboard's Time runs out.
	ItemClearClipboard
	// ItemInsertText replaces the selection in text field ID with Value, or
	// inserts Value at a collapsed caret, as one edit obeying the field's
	// single-line, MaxLength, Readonly and Disabled rules.
	ItemInsertText
	// ItemStartDrag begins an explicit desktop drag session configured by
	// DragSession (*DragSessionConfig). The platform reports completion once
	// with EventDragSessionEnd carrying the same SessionID.
	ItemStartDrag
	// ItemCancelDrag cancels the active desktop drag session identified by
	// DragSession (*DragSessionConfig, SessionID).
	ItemCancelDrag
)

// EditAction is an editing action of an input's touch edit menu (ItemEditMenu, EventEditAction).
type EditAction uint32

const (
	// EditCut cuts the selection.
	EditCut EditAction = 1 << iota
	// EditCopy copies the selection.
	EditCopy
	// EditPaste pastes from the clipboard through the input's own paste.
	EditPaste
	// EditSelectAll selects the whole document or field.
	EditSelectAll
)

// PageHead is the merged metadata of the visible web.Head components. An unset field restores the page's original value; a set empty one clears it.
type PageHead struct {
	Title, Description       string
	HasTitle, HasDescription bool
}

// DefaultImageCacheLimit is the default maximum number of encoded image bytes kept in memory by the image cache (32 MiB).
const DefaultImageCacheLimit int64 = 32 << 20

// AppleSignInRequest is an ItemSignInWithApple's request, as core.AppleSignInOptions: the scopes it asks for and Nonce, which the core hashes as the request carries it, "" for none.
type AppleSignInRequest struct {
	FullName, Email bool
	Nonce           string
}

// AppleCredential is what EventSignInWithApple answers a sign-in with, as core.AppleCredential.
type AppleCredential struct {
	User, IdentityToken, AuthorizationCode, Email                       string
	GivenName, FamilyName, MiddleName, NamePrefix, NameSuffix, Nickname string
}

// Why EventSignInWithApple's Text says a sign-in or a credential state failed, as core.AppleSignInError.
const (
	AppleSignInCancelled   = "cancelled"
	AppleSignInFailed      = "failed"
	AppleSignInUnavailable = "unavailable"
)

// The states of a Sign in with Apple credential, as core.AppleCredentialState.
const (
	AppleCredentialAuthorized = iota + 1
	AppleCredentialRevoked
	AppleCredentialNotFound
	AppleCredentialTransferred
)

// OverlayPermission is what EventOverlayPermission answers an ItemOverlayPermission with, as core's.
const (
	OverlayDenied = iota
	OverlayGranted
	OverlayUnavailable
)

// Why EventWindowEnded says the platform ended an overlay, as core's OverlayEnd.
const (
	OverlayEndDenied = iota + 1
	OverlayEndUnavailable
	OverlayEndRevoked
	OverlayEndRemoved
	OverlayEndFailed
)

// Biometric kinds, as reported by an availability request.
const (
	BiometricNone = iota
	BiometricFace
	BiometricFingerprint
	BiometricWindowsHello
)

// Biometric results, as reported by an authentication request.
const (
	BiometricSuccess = iota + 1
	BiometricFailure
	BiometricCancelled
	BiometricUnavailable
	BiometricLockedOut
)

// NoBiometric is how a platform without biometric authentication answers a biometric request: no kind for availability, unavailable for authentication.
func NoBiometric(it *MountItem) Event {
	result := BiometricNone
	if it.Kind == ItemBiometricAuthenticate {
		result = BiometricUnavailable
	}
	return Event{Kind: EventBiometric, Count: it.Count, Index: result}
}

// Notification is a system notification (ItemShowNotification), as core.Notification. At is when it shows, zero for now; core sends a later one only where Environment.ScheduledNotifications says so, and with Repeat, At is the first time it shows, after now, and its clock reading in At's location the time of day it shows again, in the device's time zone.
type Notification struct {
	ID, Title, Body string
	Icon, Image     ImageSource
	Silent          bool
	Sound           NotificationSound
	At              time.Time
	Repeat          NotificationRepeat
	Actions         []NotificationAction
}

// NotificationAction is a notification's button, as core's.
type NotificationAction struct {
	ID, Title        string
	Destructive      bool
	Reply            bool
	ReplyPlaceholder string
}

// NotificationResponse is EventNotificationPress's Data when the user chose one of the notification's actions: its ID, and the text typed into a reply action.
type NotificationResponse struct {
	ActionID, Text string
}

// NotificationSound is the sound a notification plays, as core's: File, a slash-separated path in the app's resources, or Name, the platform's own sound, both empty for the default.
type NotificationSound struct {
	File, Name string
}

// NotificationRepeat is how a scheduled notification shows again, as core's.
type NotificationRepeat uint8

const (
	NotificationOnce NotificationRepeat = iota
	NotificationDaily
	NotificationWeekly
)

// NotificationPermission is what EventNotification answers an
// ItemNotificationPermission with, as core's.
const (
	NotificationsNotAsked = iota
	NotificationsGranted
	NotificationsDenied
	NotificationsUnavailable
)

// NoNotification is how a platform that shows no notifications answers ItemNotificationPermission and ItemShowNotification: the permission is unavailable, and the notification is not shown.
func NoNotification(it *MountItem) Event {
	if it.Kind == ItemNotificationPermission {
		return Event{Kind: EventNotification, Count: it.Count, Index: NotificationsUnavailable}
	}
	return Event{Kind: EventNotification, Count: it.Count}
}

// Haptic is what ItemHaptic plays, as core.Haptic.
type Haptic = uint32

// The haptics, as core's.
const (
	HapticSelection Haptic = iota + 1
	HapticLight
	HapticMedium
	HapticHeavy
	HapticSoft
	HapticRigid
	HapticSuccess
	HapticWarning
	HapticError
)

// MountItem is one change to the native views. Kind says which fields
// are set; hot view payloads sit directly on the struct while rare
// service and command payloads share Payload so items stay compact and
// GC pointer scanning stays short.
type MountItem struct {
	// Pointer-bearing fields come first so Go's GC stops scanning at
	// the end of this prefix.
	Value     string // ItemInputValue, ItemTitle, ItemAccessibilityLabel, etc.
	Language  string // ItemDirection
	Payload   any    // rare item payloads; read through the typed accessors below
	ViewStyle *ViewStyle
	Text      *TextContent
	ViewProps *ViewProps
	Drawing   *Drawing

	// Pointer-free scalar fields.
	Frame       Bounds        // ItemFrame, ItemOverflow
	Size        Size          // ItemScrollContent
	Point       Point         // ItemScrollTo
	Selection   TextRange     // ItemSelection
	Events      EventMask     // ItemEvents
	Time        time.Duration // ItemVideoSeek
	OffscreenID uint64        // ItemReleaseOffscreen
	Bytes       int64         // ItemImageCacheLimit
	ID          NodeID
	Parent      NodeID // ItemInsert
	Before      NodeID // ItemInsert
	Uncovered   NodeID // ItemBackPreview
	Scrim       NodeID // ItemBackPreview
	Count       uint32 // ItemInputValue, ItemHistory, etc.

	Kind             ItemKind
	View             ViewKind      // ItemCreate
	Appearance       Appearance    // ItemAppearance
	Clipboard        ClipboardRead // ItemReadClipboard
	WebCommand       WebCommand    // ItemWebCommand
	Animated         bool          // ItemScrollTo
	Transformed      bool          // ItemOverflow
	RTL              bool          // ItemDirection
	Forced           bool          // ItemDirection
	BackTaken        bool          // ItemHistory
	HeldKeys         bool          // ItemKeymap
	HeldMouseButtons bool          // ItemKeymap
	On               bool          // ItemDock, ItemSetLaunchAtLogin, ItemCheckForUpdates, ItemOpenDirectory, ItemReleaseDirectory
}

func (m MountItem) Head() *PageHead               { v, _ := m.Payload.(*PageHead); return v }
func (m MountItem) Address() *PageAddress         { v, _ := m.Payload.(*PageAddress); return v }
func (m MountItem) Transition() *LayoutTransition { v, _ := m.Payload.(*LayoutTransition); return v }
func (m MountItem) Input() *InputConfig           { v, _ := m.Payload.(*InputConfig); return v }
func (m MountItem) Scroll() *ScrollConfig         { v, _ := m.Payload.(*ScrollConfig); return v }
func (m MountItem) Image() *ImageConfig           { v, _ := m.Payload.(*ImageConfig); return v }
func (m MountItem) Modal() *ModalConfig           { v, _ := m.Payload.(*ModalConfig); return v }
func (m MountItem) Alert() *AlertConfig           { v, _ := m.Payload.(*AlertConfig); return v }
func (m MountItem) Shader() *Shader               { v, _ := m.Payload.(*Shader); return v }
func (m MountItem) GPU() *GPUViewConfig           { v, _ := m.Payload.(*GPUViewConfig); return v }
func (m MountItem) Keys() []KeyBinding            { v, _ := m.Payload.([]KeyBinding); return v }
func (m MountItem) Window() *WindowCommand        { v, _ := m.Payload.(*WindowCommand); return v }
func (m MountItem) DragSession() *DragSessionConfig {
	v, _ := m.Payload.(*DragSessionConfig)
	return v
}

// TrayMenu is ItemTrayMenu's payload: the tray icon's identity and the menu to show.
type TrayMenu struct {
	Tray *TrayConfig
	Menu []MenuEntry
}

func (m MountItem) Menu() []MenuEntry {
	switch v := m.Payload.(type) {
	case []MenuEntry:
		return v
	case *TrayMenu:
		return v.Menu
	}
	return nil
}
func (m MountItem) Web() *WebConfig { v, _ := m.Payload.(*WebConfig); return v }
func (m MountItem) PictureInPicture() *PictureInPictureConfig {
	v, _ := m.Payload.(*PictureInPictureConfig)
	return v
}
func (m MountItem) Video() *VideoConfig           { v, _ := m.Payload.(*VideoConfig); return v }
func (m MountItem) Native() *NativeConfig         { v, _ := m.Payload.(*NativeConfig); return v }
func (m MountItem) Data() any                     { return m.Payload }
func (m MountItem) Animation() []AnimationOp      { v, _ := m.Payload.([]AnimationOp); return v }
func (m MountItem) Zoom() *ZoomRequest            { v, _ := m.Payload.(*ZoomRequest); return v }
func (m MountItem) Sticky() []StickyCell          { v, _ := m.Payload.([]StickyCell); return v }
func (m MountItem) StatusBar() *StatusBarConfig   { v, _ := m.Payload.(*StatusBarConfig); return v }
func (m MountItem) Screen() *ScreenConfig         { v, _ := m.Payload.(*ScreenConfig); return v }
func (m MountItem) Pick() *PickRequest            { v, _ := m.Payload.(*PickRequest); return v }
func (m MountItem) Scan() *ScanRequest            { v, _ := m.Payload.(*ScanRequest); return v }
func (m MountItem) Discovery() *DiscoveryRequest  { v, _ := m.Payload.(*DiscoveryRequest); return v }
func (m MountItem) Sensor() *SensorRequest        { v, _ := m.Payload.(*SensorRequest); return v }
func (m MountItem) Speech() *SpeechRequest        { v, _ := m.Payload.(*SpeechRequest); return v }
func (m MountItem) Audio() *AudioRequest          { v, _ := m.Payload.(*AudioRequest); return v }
func (m MountItem) HapticPattern() *HapticPattern { v, _ := m.Payload.(*HapticPattern); return v }
func (m MountItem) NowPlaying() *NowPlayingUpdate { v, _ := m.Payload.(*NowPlayingUpdate); return v }
func (m MountItem) Auth() *AuthRequest            { v, _ := m.Payload.(*AuthRequest); return v }
func (m MountItem) Cookies() *WebCookiesRequest   { v, _ := m.Payload.(*WebCookiesRequest); return v }
func (m MountItem) AppleSignIn() *AppleSignInRequest {
	v, _ := m.Payload.(*AppleSignInRequest)
	return v
}
func (m MountItem) Speak() *SpeakRequest           { v, _ := m.Payload.(*SpeakRequest); return v }
func (m MountItem) Purchase() *PurchaseRequest     { v, _ := m.Payload.(*PurchaseRequest); return v }
func (m MountItem) AgeRange() *AgeRangeRequest     { v, _ := m.Payload.(*AgeRangeRequest); return v }
func (m MountItem) Notification() *Notification    { v, _ := m.Payload.(*Notification); return v }
func (m MountItem) Permission() *PermissionRequest { v, _ := m.Payload.(*PermissionRequest); return v }
func (m MountItem) Awake() *KeepAwake              { v, _ := m.Payload.(*KeepAwake); return v }
func (m MountItem) Progress() *TaskProgress        { v, _ := m.Payload.(*TaskProgress); return v }
func (m MountItem) Files() *FilesRequest           { v, _ := m.Payload.(*FilesRequest); return v }
func (m MountItem) Save() *SaveRequest             { v, _ := m.Payload.(*SaveRequest); return v }
func (m MountItem) Directories() *DirectoriesRequest {
	v, _ := m.Payload.(*DirectoriesRequest)
	return v
}
func (m MountItem) Open() *SharedFile            { v, _ := m.Payload.(*SharedFile); return v }
func (m MountItem) QuickLook() *QuickLookRequest { v, _ := m.Payload.(*QuickLookRequest); return v }
func (m MountItem) SystemGestures() *SystemGestureOptions {
	v, _ := m.Payload.(*SystemGestureOptions)
	return v
}
func (m MountItem) Share() *ShareRequest    { v, _ := m.Payload.(*ShareRequest); return v }
func (m MountItem) Surface() *SurfaceConfig { v, _ := m.Payload.(*SurfaceConfig); return v }
func (m MountItem) Tray() *TrayConfig {
	switch v := m.Payload.(type) {
	case *TrayConfig:
		return v
	case *TrayMenu:
		return v.Tray
	}
	return nil
}
func (m MountItem) UpdatePreference() *UpdatePreference {
	v, _ := m.Payload.(*UpdatePreference)
	return v
}
func (m MountItem) Update() *UpdateRequest { v, _ := m.Payload.(*UpdateRequest); return v }
func (m MountItem) RenderDrawing() *RenderDrawingRequest {
	v, _ := m.Payload.(*RenderDrawingRequest)
	return v
}

// QuickLookRequest is an ItemQuickLook's files, regular files the core checked, and the index of the one shown first, within them.
type QuickLookRequest struct {
	Paths []string
	Index int
}

// StickyCell is a sticky list cell and its travel, in its scroll view's main-axis offsets: from Start it moves with the offset, as far as End (which may be infinite). End below Start pins to the viewport's end, with a negative shift back toward the content's start.
type StickyCell struct {
	Cell       NodeID
	Start, End Points
	// Node, when set, is the animated node the cell's inset from the
	// viewport's start follows, in place of Inset, which Start counts.
	Node  uint32
	Inset Points
}

// StickyShift is how far a sticky cell moves from its frame along the
// main axis at offset.
func (c StickyCell) StickyShift(offset Points) Points {
	travel := c.End - c.Start
	return min(max(offset-c.Start, min(travel, 0)), max(travel, 0))
}

// StickyShift is c.StickyShift with the cell's inset the value its node
// has, as backends place a cell bound to an animated node. A nil
// animator keeps the inset c was laid out with.
func (a *Animator) StickyShift(c StickyCell, offset Points) Points {
	if c.Node != 0 && a != nil {
		if v, _, ok := a.Value(c.Node); ok {
			offset += Points(v) - c.Inset
		}
	}
	return c.StickyShift(offset)
}

// MountBatch is one commit's changes, applied in order on the main thread.
// Root is the view the platform shows in its surface.
type MountBatch struct {
	Root  NodeID
	Items []MountItem
	// GeometryVersion identifies the committed tree for DevTools' native geometry snapshots. Zero when no displayed geometry was requested.
	GeometryVersion uint64
	// LayoutAnimation, when set, animates the batch's frame changes,
	// insertions and removals on the platform (Scope.AnimateLayout).
	LayoutAnimation *LayoutAnimation
	// Sent is when the engine handed the batch to the platform, for the
	// performance monitor's latency reading; the zero time when no monitor
	// measures.
	Sent time.Time
	// Causes are what the commit followed from, recorded while TraceCauses is set; nil otherwise.
	Causes *Causes
	// DevOnly is true when every item in the batch belongs to DevTools' own overlay (core.UpdateHighlights), so in-process DevTools profilers skip their own UI updates.
	DevOnly bool
	// ProgressOnly is true when the batch came from an engine pass that ran only periodic media playback progress events (a playing video's EventProgress or an audio player's AudioProgress) without layout animations, animations, alerts or surface lifecycle changes, so target-mode test settling applies the batch without resetting its quiet timer.
	ProgressOnly bool
}

// ViewStyle is everything a platform draws for a view itself.
type ViewStyle struct {
	Background Color
	// CornerRadius rounds every corner, unless Corners is set: then each
	// corner has its own radius. Platforms fit radii that do not fit
	// with Corners.Fit.
	CornerRadius Points
	Corners      Corners
	// ContinuousCorners eases the corners into the edges (RoundedRect)
	// instead of drawing quarter circles.
	ContinuousCorners bool
	// BorderWidth and BorderColor are the border on every side, unless
	// Borders is set: then each side has its width there and its color
	// in BorderColors.
	BorderWidth  Points
	BorderColor  Color
	Borders      Edges
	BorderColors EdgeColors
	// BorderStyle dashes or dots the border; 0 is solid.
	BorderStyle BorderStyle
	Outline     Outline
	Opacity     float32
	// Clip clips children to the padding box, inside the border, with its corners (ClipBox).
	Clip         bool
	ShadowColor  Color
	ShadowOffset Point
	ShadowRadius Points
	// TintColor recolors an image's opaque pixels; 0 keeps its colors.
	TintColor Color
	// Cursor is the pointer's look over the view; Auto inherits the
	// nearest ancestor's, and a pressable view's is a pointer on the web.
	Cursor Cursor
	// CursorImage is an optional custom cursor image over the view; it
	// travels behind a pointer so ViewStyle stays comparable, and the core
	// keeps the same pointer while Equal.
	CursorImage *CustomCursor
	// Transform moves, scales and rotates the view around its transform
	// origin without moving its children's frames; hit testing follows
	// it. The core has resolved its percentages.
	Transform Transform
	// Origin is where the transform acts, from the view's center, and
	// OriginZ how far toward the viewer.
	Origin  Point
	OriginZ Points
	// BackfaceHidden hides the view while its rotations turn its back to
	// the viewer.
	BackfaceHidden bool
	// ChildPerspective, when set, is the depth children's rotations out
	// of the plane are seen from, at the view's center (ChildPerspective
	// the function).
	ChildPerspective Points
	BlendMode        BlendMode
	// Material and Glass are how iOS draws a backdrop blur, and macOS one of a material other than BackdropUltraThin or of glass.
	Material BackdropMaterial
	// Elevation is Android's: how high the view floats, which casts the
	// system's shadow under it where the style casts none.
	Elevation Points
	Glass     GlassEffect
	// GlassInteractive lets Liquid Glass answer presses on platforms that support it (macOS 27 and iOS 26).
	GlassInteractive bool
	// Effects are shadows, gradients, filters and masks, nil without any.
	Effects *Effects
	// Transition, when it has a duration, animates the change from the
	// previous ViewStyle to this one.
	Transition Transition
	// Animation runs keyframes over the view while it is set; a change
	// starts it again.
	Animation KeyframeAnimation
	// Interaction holds pre-resolved visual-only overrides for hover and
	// active states that a platform main thread may apply immediately on
	// pointer enter/leave and press down/up before the engine commit arrives.
	Interaction *InteractionLook
	// Hidden hides the view and its children (display none, visibility
	// hidden).
	Hidden bool
}

// InteractionLook holds pre-resolved visual-only overrides for rest, hover
// and active states applied locally on the platform main thread before the
// engine commit arrives, eliminating input-to-photon round-trip latency.
type InteractionLook struct {
	Rest   *VisualPatch
	Hover  *VisualPatch
	Active *VisualPatch
}

// Equal reports whether a and b describe the same local interaction styles.
func (a *InteractionLook) Equal(b *InteractionLook) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Rest.Equal(b.Rest) && a.Hover.Equal(b.Hover) && a.Active.Equal(b.Active)
}

// Apply returns base with the local rest, hover or active visual patch
// overlaid according to the platform's immediate pointer state.
func (a *InteractionLook) Apply(base ViewStyle, hovered, active bool) ViewStyle {
	if a == nil {
		return base
	}
	if a.Rest != nil {
		base = a.Rest.Apply(base)
	}
	if hovered && a.Hover != nil {
		base = a.Hover.Apply(base)
	}
	if active && a.Active != nil {
		base = a.Active.Apply(base)
	}
	return base
}

// VisualPatch is a visual-only subset of ViewStyle applied locally on the
// platform main thread without relayout or text reshaping.
type VisualPatch struct {
	Background      Color
	HasBackground   bool
	BorderColor     Color
	HasBorderColor  bool
	BorderColors    EdgeColors
	HasBorderColors bool
	Opacity         float32
	HasOpacity      bool
	Transform       Transform
	HasTransform    bool
}

// Equal reports whether a and b describe the same visual patch.
func (a *VisualPatch) Equal(b *VisualPatch) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

// Apply overlays p's set fields onto base.
func (p *VisualPatch) Apply(base ViewStyle) ViewStyle {
	if p == nil {
		return base
	}
	if p.HasBackground {
		base.Background = p.Background
	}
	if p.HasBorderColor {
		base.BorderColor = p.BorderColor
	}
	if p.HasBorderColors {
		base.BorderColors = p.BorderColors
	}
	if p.HasOpacity {
		base.Opacity = p.Opacity
	}
	if p.HasTransform {
		base.Transform = p.Transform
	}
	return base
}

// DefaultViewStyle is the style of a view no style changes: opaque and
// nothing else. Backends create views in it, and the core sends a new
// view's style only when it differs, as it sends no empty ViewProps and
// no empty EventMask.
var DefaultViewStyle = ViewStyle{Opacity: 1}

// Radii returns the radius of each corner, fitted to size.
func (vs *ViewStyle) Radii(size Size) Corners {
	c := vs.Corners
	if c == (Corners{}) {
		c = AllCorners(vs.CornerRadius)
	}
	return c.Fit(size)
}

// Rounded reports whether some corner is rounded.
func (vs *ViewStyle) Rounded() bool { return vs.CornerRadius > 0 || vs.Corners != (Corners{}) }

// BorderWidths returns the border's width on each side.
func (vs *ViewStyle) BorderWidths() Edges {
	if vs.Borders != (Edges{}) {
		return vs.Borders
	}
	return All(vs.BorderWidth)
}

// ClipBox returns where Clip clips the children of a view of size: its padding box, inside its border, with the radii of its corners there, each the fitted radius less the widths of the sides it joins, elliptical where they differ, as CSS clips overflow (InnerRadii).
func (vs *ViewStyle) ClipBox(size Size) (x, y, w, h float64, radii [4][2]float64) {
	b := vs.BorderWidths()
	x, y = float64(b.Left), float64(b.Top)
	w, h = max(float64(size.Width)-x-float64(b.Right), 0), max(float64(size.Height)-y-float64(b.Bottom), 0)
	return x, y, w, h, InnerRadii(vs.Radii(size), b)
}

// Rim is how a rounded view with a fill and one solid border, either of
// them opaque, keeps the fill from showing past it. Drawn as CSS says, both reach the
// box's edge, and an edge pixel a curve covers partly takes the fill's
// color before the border's. So the fill stops inset under the border,
// and the border is rim, what it shows over the fill, the outer edge
// being the border's alone. Inset most of the border's width, a line one
// pixel wide keeps the two apart too, and the rest closes the seam
// inside. Browsers do the same for CSS; ok is false
// where nothing needs it or the border must let what is under it show.
func (vs *ViewStyle) Rim() (rim Color, inset Points, ok bool) {
	if !vs.Rounded() || vs.BorderWidth <= 0 || vs.Borders != (Edges{}) || vs.BorderColor&0xff == 0 || vs.Background&0xff == 0 ||
		vs.Background&0xff != 0xff && vs.BorderColor&0xff != 0xff || vs.BorderStyle == BorderDashed || vs.BorderStyle == BorderDotted || (vs.Effects != nil && len(vs.Effects.Gradients) > 0) {
		return 0, 0, false
	}
	return vs.BorderColor.Over(vs.Background), vs.BorderWidth * 3 / 4, true
}

// Matrix returns the view's transform for a box of size, around its
// origin.
func (vs *ViewStyle) Matrix(size Size) Matrix3D {
	m := vs.Transform.Matrix(Point{X: size.Width/2 + vs.Origin.X, Y: size.Height/2 + vs.Origin.Y})
	if z := float64(vs.OriginZ); z != 0 {
		m = Translate3D(0, 0, z).Mul(m).Mul(Translate3D(0, 0, -z))
	}
	return m
}

// ImageSampling selects how a raster image is sampled when scaled.
type ImageSampling uint8

const (
	ImageSamplingSmooth ImageSampling = iota
	ImageSamplingNearest
)

// ImageColorSpace selects the color space of an image source's pixels or a
// canvas image draw. The zero value is sRGB.
type ImageColorSpace uint8

const (
	// ImageColorSpaceSRGB is standard sRGB (the zero value).
	ImageColorSpaceSRGB ImageColorSpace = iota
	// ImageColorSpaceDisplayP3 is Display P3 primaries with the sRGB transfer function.
	ImageColorSpaceDisplayP3
	// ImageColorSpaceExtendedLinearSRGB is linear-light extended-range sRGB (scRGB).
	ImageColorSpaceExtendedLinearSRGB
)

// String returns a human-readable identifier for c.
func (c ImageColorSpace) String() string {
	switch c {
	case ImageColorSpaceSRGB:
		return "sRGB"
	case ImageColorSpaceDisplayP3:
		return "DisplayP3"
	case ImageColorSpaceExtendedLinearSRGB:
		return "ExtendedLinearSRGB"
	default:
		return "Unknown"
	}
}

// ImageConfig is an image view's source and look.
type ImageConfig struct {
	Source       ImageSource
	Placeholder  ImageSource
	ResizeMode   ResizeMode
	Sampling     ImageSampling
	BlurRadius   Points
	FadeDuration time.Duration
	MaxPixels    int
	// Still decodes only the first frame of animated images and plays no frame animation.
	Still        bool
	HitTestAlpha float32
	// Position is the style's ObjectPosition: where the fitted image sits
	// (ResizeMode.Fit). It travels with the image, not the ViewStyle.
	Position ObjectPosition
}

// ModalConfig is how a modal appears and goes.
type ModalConfig struct {
	Animation ModalAnimation
	// Presentation, NoCloseOnSwipe and Orientations are iOS's. A sheet
	// reports its size with EventModalSize, its swipes with
	// EventRequestClose.
	Presentation   ModalPresentation
	NoCloseOnSwipe bool
	Orientations   Orientation
	// NoCloseOnEscape and NoCloseOnBackdropPress are the app's: the
	// core and base keep the modal on those, and tests read them, as
	// StatusBarTranslucent, Android's, which the core lays the modal out
	// by.
	NoCloseOnEscape, NoCloseOnBackdropPress bool
	StatusBarTranslucent                    bool
}

// ScreenConfig is a screen's system header, which the platform draws
// over the top of the screen's view, HeaderHeight tall.
type ScreenConfig struct {
	Title string
	// HeaderHidden hides the header; HeaderHeight is then 0.
	HeaderHidden      bool
	HeaderTransparent bool
	LargeTitle        bool
	// TitleFont and LargeTitleFont override the native title fonts; zero fields keep their platform defaults.
	TitleFont, LargeTitleFont Font
	// RightWithLargeTitle moves Android's trailing view beside its large title, returning to the toolbar as the header collapses.
	RightWithLargeTitle bool
	// CanGoBack says a screen is below; BackHidden hides the back button
	// to it, and BackTitle is its label.
	CanGoBack  bool
	BackHidden bool
	BackTitle  string
	// OwnBackTitle is the screen's own HeaderBackTitle: the label of the
	// back button to it on the screen above, which that screen's
	// BackTitle shows.
	OwnBackTitle string
	// NoPopOnSwipe turns the swipe back off, as NoPopOnBack does with the
	// back button's popping: a press still reports EventBack.
	NoPopOnSwipe bool
	NoPopOnBack  bool
	// Background, TitleColor and TintColor are the header's colors; 0
	// keeps the platform's.
	Background, TitleColor, TintColor Color
	// Left, Right and TitleView are the header views, each a layout root that no view holds, or 0. Left and Right take their content's size; TitleView expands to fill the room between the bar's ends when TitleFills is set and otherwise takes its content's size bounded by that room.
	Left, Right, TitleView NodeID
	TitleFills             bool
	// Header is the screen's own header, which a platform without a
	// native one would show; the native header leaves it unused.
	Header NodeID
	// RightSystemItem, with a Right view, is the UIKit button iOS shows
	// in Right's place; a press on it presses Right's first view that
	// takes presses.
	RightSystemItem HeaderSystemItem
	// RightSymbols, with a Right view, are the UIKit buttons iOS shows in
	// its place, a line each of an SF Symbol's name, a tab and its label. A
	// press on one presses that of Right's views that take presses.
	RightSymbols string
	// HeaderHeight is the area the header covers from the screen's top:
	// the bar and the part of the status bar the screen reaches under.
	HeaderHeight Points
	// Animation is how the screen enters and leaves.
	Animation ScreenAnimation
	// Search, when non-nil, configures a native search field hosted in the
	// screen's header (UISearchController on iOS, NSSearchToolbarItem on macOS,
	// expandable SearchView in Android's top app bar).
	Search *ScreenSearchConfig
}

// ScreenSearchConfig configures a native search field hosted in a screen's
// navigation header (core.HeaderSearch).
type ScreenSearchConfig struct {
	Text              string
	Placeholder       string
	HideWhenScrolling bool
	Scopes            []string
	SelectedScope     int
	TestID            string
}

// Equal reports whether a and b describe the same header search configuration.
func (a *ScreenSearchConfig) Equal(b *ScreenSearchConfig) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Text == b.Text &&
		a.Placeholder == b.Placeholder &&
		a.HideWhenScrolling == b.HideWhenScrolling &&
		a.SelectedScope == b.SelectedScope &&
		a.TestID == b.TestID &&
		slices.Equal(a.Scopes, b.Scopes)
}

// Equal reports whether a and b describe the same screen header configuration.
func (a ScreenConfig) Equal(b ScreenConfig) bool {
	return a.Title == b.Title && a.HeaderHidden == b.HeaderHidden &&
		a.HeaderTransparent == b.HeaderTransparent && a.LargeTitle == b.LargeTitle &&
		a.TitleFont.Equal(b.TitleFont) && a.LargeTitleFont.Equal(b.LargeTitleFont) &&
		a.RightWithLargeTitle == b.RightWithLargeTitle && a.CanGoBack == b.CanGoBack &&
		a.BackHidden == b.BackHidden && a.BackTitle == b.BackTitle &&
		a.OwnBackTitle == b.OwnBackTitle && a.NoPopOnSwipe == b.NoPopOnSwipe &&
		a.NoPopOnBack == b.NoPopOnBack && a.Background == b.Background &&
		a.TitleColor == b.TitleColor && a.TintColor == b.TintColor &&
		a.Left == b.Left && a.Right == b.Right && a.TitleView == b.TitleView &&
		a.TitleFills == b.TitleFills && a.Header == b.Header &&
		a.RightSystemItem == b.RightSystemItem && a.RightSymbols == b.RightSymbols &&
		a.HeaderHeight == b.HeaderHeight && a.Animation == b.Animation &&
		a.Search.Equal(b.Search)
}

// HeaderSystemItem is a button iOS draws in a navigation bar in UIKit's
// own look, its symbol or label.
type HeaderSystemItem uint8

const (
	HeaderItemAdd HeaderSystemItem = iota + 1
	HeaderItemDone
	HeaderItemClose
	HeaderItemEdit
	HeaderItemCompose
	HeaderItemSearch
	HeaderItemShare
	HeaderItemTrash
	HeaderItemSave
	HeaderItemCancel
)

// TextContent is a text view's content, laid out by the engine.
type TextContent struct {
	// Text is the plain text, for accessibility.
	Text string
	// Layout is the platform's TextLayout, ready to draw. The platform
	// owns it from now on and releases the one it replaces.
	Layout TextLayout
	// Content is where Layout goes in the view: inside padding and border.
	Content Bounds
	// Style, Spans, Shadow, MaxLines and Ellipsize are the text's, as it
	// was prepared, for tests to read; platforms draw Layout and read
	// Spans' links for presses.
	Style     TextStyle
	Spans     []TextSpan
	Shadow    TextShadow
	MaxLines  int
	Ellipsize EllipsizeMode
}

// InputConfig is a text field's look and behavior.
type InputConfig struct {
	Style        TextStyle
	Placeholder  string
	Masked       bool
	Readonly     bool
	Disabled     bool
	KeyboardType KeyboardType
	// Content is where the text goes in the view: inside padding and border.
	Content Bounds
	// Padding surrounds Content inside the border. A multi-line editor
	// scrolls in the padding box, its text inset by Padding.
	Padding Edges
	// Accessory is the InputAccessoryView that rides above the keyboard
	// while the field has focus, or 0; AccessoryID is the ID the field
	// names it by, which tests read.
	Accessory   NodeID
	AccessoryID string
	// Multiline takes several lines in a multi-line control.
	Multiline bool
	// MaxLength caps what the user enters, in UTF-16 units; 0 sets none.
	MaxLength int
	// SubmitBehavior is as set; platforms read Submit.
	SubmitBehavior SubmitBehavior
	ReturnKey      ReturnKeyType
	AutoCapitalize AutoCapitalize
	NoAutoCorrect  bool
	AutoComplete   AutoComplete
	// KeyboardAppearance is iOS's.
	KeyboardAppearance KeyboardAppearance
	// PlaceholderColor is 0 for the platform's: the text color at half
	// strength where the platform styles placeholders itself.
	PlaceholderColor Color
	// SelectionColor colors the selection and CaretColor the caret, which
	// takes SelectionColor without one; 0 is the platform's.
	SelectionColor Color
	CaretColor     Color
	// AccentColor is the accent of the input's theme, for what the
	// platform draws around it, such as an input method's candidates.
	AccentColor Color
	HideCaret   bool
	// HideIndicator hides a multiline input's native scroll bar.
	HideIndicator bool
	// PasteBehavior says whether a paste inserts its text.
	PasteBehavior PasteBehavior
	// ReportTextCommands asks the backend to forward platform text-editing
	// commands (such as macOS Cocoa doCommandBySelector: actions) via
	// EventTextCommand rather than applying them to the native field's own buffer.
	ReportTextCommands bool
	// ReportCaretDrag asks the backend to report a keyboard's caret
	// control via EventCaretDrag rather than moving the field's selection.
	ReportCaretDrag bool
	// CompositionBox is where the app shows what an input method composes
	// in the field, in the view's points, or zero for where the field lays
	// it out; backends that support it place the input method's windows by
	// it (Input.CompositionBox).
	CompositionBox Bounds
}

// Equal reports whether a and b describe the same input configuration.
func (a InputConfig) Equal(b InputConfig) bool {
	return a.Style.Equal(b.Style) && a.Placeholder == b.Placeholder &&
		a.Masked == b.Masked && a.Readonly == b.Readonly && a.Disabled == b.Disabled &&
		a.KeyboardType == b.KeyboardType && a.Content == b.Content &&
		a.Padding == b.Padding && a.Accessory == b.Accessory &&
		a.AccessoryID == b.AccessoryID && a.Multiline == b.Multiline &&
		a.MaxLength == b.MaxLength && a.SubmitBehavior == b.SubmitBehavior &&
		a.ReturnKey == b.ReturnKey && a.AutoCapitalize == b.AutoCapitalize &&
		a.NoAutoCorrect == b.NoAutoCorrect && a.AutoComplete == b.AutoComplete &&
		a.KeyboardAppearance == b.KeyboardAppearance && a.PlaceholderColor == b.PlaceholderColor &&
		a.SelectionColor == b.SelectionColor && a.CaretColor == b.CaretColor &&
		a.AccentColor == b.AccentColor && a.HideCaret == b.HideCaret &&
		a.HideIndicator == b.HideIndicator && a.PasteBehavior == b.PasteBehavior &&
		a.ReportTextCommands == b.ReportTextCommands && a.ReportCaretDrag == b.ReportCaretDrag &&
		a.CompositionBox == b.CompositionBox
}

// KeyboardType picks a software keyboard.
type KeyboardType uint8

const (
	KeyboardDefault KeyboardType = iota
	KeyboardEmail
	KeyboardNumber
	KeyboardDecimal
	KeyboardPhone
	KeyboardURL
)

// ZeroViewStyle is the read-only zero value of ViewStyle, shared by backends
// for views whose style pointer is nil.
var ZeroViewStyle ViewStyle

// ZeroViewProps is the read-only zero value of ViewProps, shared by backends
// for views that have received no ItemViewProps.
var ZeroViewProps ViewProps

// ViewProps is a view's accessibility and identity.
type ViewProps struct {
	Role Role
	// Href is the browser address of a link; other backends ignore it.
	Href string
	// Level is a heading's or a tree item's level, from 1; 0 for none.
	Level int
	Label string
	// LabelledBy lists the visible elements naming this view. The slice is immutable, keeping ViewProps comparable. Label is the resolved name too, for backends without a native relationship API.
	LabelledBy *[]NodeID
	// LabelFor is the control this visible label activates. LabelPress says EventPress exists only to forward that activation: backends must not infer a button role or a Tab stop from it.
	LabelFor   NodeID
	LabelPress bool
	// ActiveDescendant is the live active item controlled by this view while
	// keyboard focus stays here (View.ActiveDescendant, Input.ActiveDescendant).
	ActiveDescendant NodeID
	// Controls lists the mounted elements this view controls, in declared order
	// (View.Controls, Input.Controls). The slice is immutable, keeping ViewProps
	// comparable; read it with ControlsList.
	Controls *[]NodeID
	// Description says more about the element, read after its name, as
	// ARIA's aria-description; Hint says what activating it does.
	Description string
	Hint        string
	Disabled    bool
	// Selected, Checked and Indeterminate (mixed) are reported to
	// assistive technology, and Expanded when Expandable.
	Selected bool
	// MultiSelectable says a RoleGrid, RoleListbox or RoleTree permits selecting more than one of its items.
	MultiSelectable bool
	// SelectionItem says the view is one item in a selectable collection; it stays true when the item is not currently selected.
	SelectionItem bool
	Checked       bool
	Indeterminate bool
	// Pressed is a toggle that is on and Busy an element still loading;
	// Invalid a field whose content the app rejected (aria-invalid).
	Pressed    bool
	Busy       bool
	Invalid    bool
	Expandable bool
	Expanded   bool
	// Position is where the view is among the rows or items around it.
	Position AccessibilityPosition
	// Value is a range's or a textual element's value.
	Value AccessibilityValue
	// Accessible makes the view one element, or none.
	Accessible Accessible
	// ElementsHidden hides the view and its subtree from assistive
	// technology.
	ElementsHidden bool
	LiveRegion     LiveRegion
	// Actions are the actions offered to assistive technology, reported
	// with EventAccessibilityAction. The list is shared and never changed,
	// so ViewProps stay comparable; read it with ActionList.
	Actions *[]AccessibilityAction
	TestID  string
	// WindowDrag, PanActivation and selections are decided on the main
	// thread.
	WindowDrag    WindowDrag
	PanActivation PanActivation
	// PanScrollHandoff: the view's pan shares a drag with the scroll view
	// inside it where the drag starts, on iOS and Android (View.PanScrollHandoff).
	PanScrollHandoff bool
	// ScrollTarget, when non-zero, names the scroll view that scrolls starting
	// on this view go to (View.ScrollTarget).
	ScrollTarget NodeID
	// SelectionArea is a view's, Selectable and SelectionColor a text's.
	SelectionArea  bool
	Selectable     Selectable
	SelectionColor Color
	// SelectionActions are custom actions offered in a SelectionArea's native selection menu, reported with
	// EventSelectionAction. The slice is shared and never mutated, keeping ViewProps comparable; read it with
	// SelectionActionList.
	SelectionActions *[]SelectionAction
	// NoFocus keeps a pressable view out of the Tab stops, and Focusable
	// makes a Tab stop of a view that takes no presses. FocusScope confines
	// Tab and directional focus navigation to this view's subtree while
	// focus is inside it, without blocking rendering or pointer input outside.
	NoFocus, Focusable, FocusScope bool
	// TabAfter is a shown dialog overlay's place in the Tab order, the
	// view it follows, before that view's children: the native view
	// right before it where the app put it, as WAI-ARIA's non-modal
	// popups follow their trigger. Backends that order Tab themselves
	// take it; the toolkits ordering it by their own trees (AppKit's key
	// view loop, the browser's DOM) leave the overlay where it is.
	TabAfter NodeID
	// Topmost marks a Topmost overlay hoisted above modals on its host.
	Topmost bool
	// BeyondWindow marks an anchored overlay of the root view that the core placed in the area its platform shows overlays in past the window (EventOverlayArea): a desktop shows it in a popup window of its own. OverlayAnchor and OverlaySide are where it goes then, for a platform that places it itself (OverlayPlacedByPlatform): on OverlaySide of OverlayAnchor, a box in the root view, centered across it, the box spanning the overlay across and reaching its edge along.
	BeyondWindow  bool
	OverlayAnchor Bounds
	OverlaySide   uint8
	// Appearance is the one its subtree forces (Scope.SetSubtreeAppearance),
	// for the platform's views in it; AppearanceSystem follows the window.
	Appearance Appearance
	// PointerEvents, HitSlop and DelayLongPress are the view's; a zero
	// DelayLongPress is the platform's 500 ms.
	PointerEvents  PointerEvents
	HitSlop        Edges
	DelayLongPress time.Duration
	// Ripple is Android's press ripple, nil for none. It is shared and
	// never changed, as Actions is.
	Ripple *Ripple
	// DragFiles are the absolute paths of the local files a drag on the view carries out of the app, on the desktops (core.DesktopViewProps.DragFiles), nil for none; the view's events then hold EventDragFilesEnd. The list is shared and never changed, as Actions is; read it with DragFileList. DragFilesMove lets the destination move them rather than copy them.
	DragFiles     *[]string
	DragFilesMove bool
	// AcceptsValueDrop reports whether the view accepts desktop value drops (core.DesktopViewProps.OnValueDrop != nil). DropValueTypes, when non-nil and non-empty, restricts accepted payload Type names; read it with DropValueTypeList. DropValueActions, when non-zero, restricts accepted DragActions.
	AcceptsValueDrop bool
	DropValueActions DragActions
	DropValueTypes   *[]string
}

// AccessibilityPosition is where a view is among others for assistive
// technology, each 0 for none, as virtualized rows and items say what
// is not rendered.
type AccessibilityPosition struct {
	// RowIndex is a row's place among its table's rows, from 1
	// (aria-rowindex); RowCount a table's or grid's rows, rendered or not
	// (aria-rowcount).
	RowIndex, RowCount int
	// PosInSet is an item's place among its siblings, from 1, and SetSize
	// their number (aria-posinset, aria-setsize): a tree item's or a tree
	// grid row's among those at its level under the same parent.
	PosInSet, SetSize int
}

// DragFileList returns the files a drag on the view carries out, or nil.
func (p *ViewProps) DragFileList() []string {
	if p.DragFiles == nil {
		return nil
	}
	return *p.DragFiles
}

// DragsFiles reports whether a drag on a view with events and props p starts a drag of files out of the app now: it offers files and is enabled. A backend starts it once the press moves past its drag distance, so a press that moves less stays a press.
func DragsFiles(events EventMask, p *ViewProps) bool {
	return events.Has(EventDragFilesEnd) && p.DragFiles != nil && len(*p.DragFiles) > 0 && !p.Disabled
}

// HelpText is what a platform with one place for what is read after the
// name reads there: the description, then the hint, each a sentence.
func (p *ViewProps) HelpText() string {
	switch {
	case p.Description == "":
		return p.Hint
	case p.Hint == "":
		return p.Description
	}
	d := p.Description
	if r, _ := utf8.DecodeLastRuneInString(d); unicode.IsLetter(r) || unicode.IsDigit(r) {
		d += "."
	}
	return d + " " + p.Hint
}

// Ripple is Android's ripple over a view while it is pressed.
type Ripple struct {
	// Color is the ripple's; 0 takes the theme's.
	Color Color
	// Borderless spreads it past the view's shape.
	Borderless bool
	// Radius is 0 for the platform's.
	Radius Points
	// Foreground draws it over the view's content, else behind it.
	Foreground bool
}

// Role is a view's accessibility role.
type Role uint8

const (
	RoleNone Role = iota
	RoleButton
	RoleLink
	RoleHeader
	RoleImage
	RoleCheckbox
	RoleSwitch
	RoleRadio
	RoleTab
	RoleText
	RoleTextField
	RoleRadioGroup
	RoleTabList
	RoleMenu
	RoleMenuItem
	RoleDialog
	RoleAlert
	// RoleAdjustable is a slider: its Value is a range that the
	// increment and decrement actions adjust.
	RoleAdjustable
	// RoleProgressBar shows progress, its Value a range.
	RoleProgressBar
	// RoleTable is a table of the app's rows; RoleGrid one whose cells
	// the user selects and moves between. RoleRowGroup holds a header's,
	// a body's or a footer's rows, RoleRow a row's cells, and
	// RoleColumnHeader and RoleCell are a row's cells.
	RoleTable
	RoleGrid
	RoleRowGroup
	RoleRow
	RoleColumnHeader
	RoleCell
	// RoleListbox holds RoleOptions the user picks from, as a select's
	// popup does.
	RoleListbox
	RoleOption
	// RoleGroup, RoleRegion and RoleNavigation are parts of a page, the
	// last two landmarks.
	RoleGroup
	RoleRegion
	RoleNavigation
	// RoleTree holds RoleTreeItems.
	RoleTree
	RoleTreeItem
	RoleToolbar
	// RoleMenuItemCheckbox and RoleMenuItemRadio are menu items with a
	// checked state.
	RoleMenuItemCheckbox
	RoleMenuItemRadio
	// RoleSpinButton is a field for a number: its Value is what it reads
	// as, between its bounds, and its actions step it.
	RoleSpinButton
	// RoleCombobox picks a value from a list it opens, as a select's
	// trigger.
	RoleCombobox
	// RoleAlertDialog is a dialog that asks for an answer to what it
	// says, as a confirmation, ARIA's alertdialog; RoleDialog is any
	// other.
	RoleAlertDialog
	// RoleStatus is advisory information that changes, such as "Saved" or "3 rows selected", ARIA's status; the core makes it a polite live region by default.
	RoleStatus
	// RoleSearchField is a text field used to filter or find content, ARIA's searchbox.
	RoleSearchField
	// RoleTreeGrid is a RoleGrid whose rows nest, expanding and
	// collapsing at their Level, ARIA's treegrid.
	RoleTreeGrid
	// RoleRowHeader is a row's cell that names it, ARIA's rowheader.
	RoleRowHeader
)

// ScrollConfig configures a scroll view.
type ScrollConfig struct {
	Horizontal bool
	// HideIndicator hides the scroll bar.
	HideIndicator bool
	Behavior      ScrollBehavior
	// HeaderInset is the part of Behavior.ContentInset's top that a
	// transparent or large system header covers, which a large title
	// collapses into as the content scrolls under it.
	HeaderInset Points
	// Refreshable says the app listens for EventRefresh: pulling the
	// content down past its top refreshes. Refreshing shows the spinner;
	// a config after EventRefresh says whether the app keeps it.
	Refreshable bool
	Refreshing  bool
	// MinZoomScale and MaxZoomScale bound pinches (1 and at least
	// MinZoomScale); the content zooms when Zooms. ZoomScale is the app's
	// scale, which the platform zooms to when it changes.
	MinZoomScale, MaxZoomScale float32
	ZoomScale                  float32
	// NoBouncesZoom stops pinches at the limits; NoPinchZoom ignores
	// pinches; CenterContent centers content smaller than the viewport.
	NoBouncesZoom bool
	NoPinchZoom   bool
	CenterContent bool
	// Edges are the effects at its sides, in the order of Edges: top,
	// right, bottom, left.
	Edges [4]ScrollEdge
	// VirtualTotal, when greater than 0, maps the scroll bar onto the
	// logical range [0, VirtualTotal] with Offset 0 at VirtualOrigin,
	// while the scroll view itself scrolls 1:1 within its own content size.
	VirtualTotal  float64
	VirtualOrigin float64
}

// TextEngine prepares text for layout. The engine calls it on its own
// goroutine, so implementations must not touch main-thread-only objects.
type TextEngine interface {
	// Prepare shapes text once; the result measures it at any number of
	// widths and lays it out at its final size.
	Prepare(text *AttributedText) PreparedText
}

// FontRegistrar is a TextEngine that registers fonts as the app runs, as a TSX module's imports do: RegisterFont makes the families of the font file data (TrueType, OpenType, a collection, WOFF 1.0 or WOFF2) available to the text it prepares from then on. A platform that loads a font later tells the engine (FontsChanged), which prepares its text and records its canvases again.
type FontRegistrar interface {
	RegisterFont(data []byte) error
}

// TextMeasureRequest is one text measurement in a TextBatcher batch.
type TextMeasureRequest struct {
	Prepared PreparedText
	MaxWidth Points
}

// TextLayoutRequest is one final text layout in a TextBatcher batch.
type TextLayoutRequest struct {
	Prepared PreparedText
	Size     Size
}

// TextBatcher is an optional TextEngine interface for backends that amortize
// cross-thread or cross-process round-trips by executing multiple independent
// measurements or layouts together (such as Linux's GTK main-thread Pango
// dispatcher). MeasureBatch returns results index-for-index with reqs and the
// number of prefix requests completed before any cancellation or surface close.
// LayoutBatch returns layouts index-for-index with reqs.
type TextBatcher interface {
	MeasureBatch(reqs []TextMeasureRequest) (sizes []Size, completed int)
	LayoutBatch(reqs []TextLayoutRequest) []TextLayout
}

// PreparedText is text a TextEngine shaped.
type PreparedText interface {
	// Measure returns the size of the text wrapped at maxWidth (Auto: no
	// wrapping).
	Measure(maxWidth Points) Size
	// Layout returns the text laid out in size, for the main thread to
	// draw.
	Layout(size Size) TextLayout
	// Release frees what the prepared text holds.
	Release()
}

// TextLayout is a platform's laid-out text, drawn on the main thread and
// released there when replaced or deleted.
type TextLayout interface {
	Release()
}

// Selectable says whether the user can select a text.
type Selectable uint8

// SelectionAction is a custom action added to a selection area's native
// selection menu; OnSelectionAction receives its Name.
type SelectionAction struct {
	// Name tells the action apart in OnSelectionAction.
	Name string
	// Label is what the menu shows; an action without one is left out.
	Label string
}

// SelectionActionList returns p's custom selection menu actions.
func (p *ViewProps) SelectionActionList() []SelectionAction {
	if p.SelectionActions == nil {
		return nil
	}
	return *p.SelectionActions
}

// HasSelectionAction reports whether p offers a selection action named name.
func (p *ViewProps) HasSelectionAction(name string) bool {
	return OffersSelectionAction(p.SelectionActionList(), name)
}

// OffersSelectionAction reports whether actions hold one named name that
// a menu shows: a named action with a Label.
func OffersSelectionAction(actions []SelectionAction, name string) bool {
	if name == "" {
		return false
	}
	for _, a := range actions {
		if a.Name == name && a.Label != "" {
			return true
		}
	}
	return false
}

const (
	// SelectableAuto selects the text with its selection area when it is
	// in one. Elsewhere only the web selects it, on desktops, as a page's
	// text.
	SelectableAuto Selectable = iota
	// SelectableOn selects the text, alone when it is in no area.
	SelectableOn
	// SelectableOff keeps the text out of selections, its area's too.
	SelectableOff
)

// Image load error kinds, mirroring core.ImageError.
const (
	ImageNetwork = "network"
	ImageDecode  = "decode"
)

// ImageSource is where an image comes from: a URI (https, file path, file:, data:), bytes, such as a file embedded with go:embed (including KTX2), a GPU block-compressed texture (Compressed), pixels the app draws (Pixels), or a retained offscreen canvas drawing (Offscreen).
type ImageSource struct {
	URI string
	// Headers supplies HTTP request headers when loading an HTTP or HTTPS URI on
	// Apple platforms, Windows, Linux and Android (ignored on the web, HarmonyOS
	// and mini programs, and for non-HTTP sources). Field names are
	// canonicalized, invalid or hop-by-hop headers are dropped, fields are copied
	// when mounted or prepared, and custom headers are stripped across
	// cross-origin redirects.
	Headers map[string]string
	Data    []byte
	// Compressed, when set, holds a GPU block-compressed 2D texture (BC1/BC3/BC7, ETC2, or ASTC 4x4). Backends that draw images on the GPU upload it natively when the device supports Format; other backends and devices without Format decode level 0 to premultiplied RGBA once and cache it.
	Compressed *CompressedImage
	// Pixels, when set, is the image itself, premultiplied as image.RGBA is: nothing loads or decodes, and the view fires no load events and fades nothing in. The core copies it when the commit that carries a new Pixels or Version runs, so the app may write the next frame into the same buffer from then on, from its next RequestAnimationFrame callback for one. Without Size it measures its pixels in points. An Image's Source, a canvas's images and a Shader's Images take pixels; a Placeholder, which shows while a source loads, ignores them.
	Pixels *image.RGBA
	// Frozen promises the app never writes Pixels again, as for a decoded image it caches: the core then sends the buffer itself instead of a copy each time a view mounts it, unless its rows need packing at the origin.
	Frozen bool
	// Offscreen, when set, is a recorded 2D drawing that platforms render once into a retained offscreen surface keyed by (ID, Version) and reuse across frames without re-executing its drawing operations. Like Pixels, it loads nothing and fires no load events.
	Offscreen *OffscreenCanvas
	// Version tells frames written into the same Pixels apart: the same Pixels with another Version is shown again in place, the previous frame staying until the new one is drawn. For Offscreen it mirrors Offscreen.Version.
	Version uint64
	// Size is the image's size in points, when known up front.
	Size Size
	// Scales are the pixel densities an "asset:" image ships in (a.png,
	// a@2x.png, ...): the core mounts the one for the screen's pixel
	// ratio. Empty for a single file.
	Scales ImageScales
	// Variants, for a source whose variants are not asset: files (a TSX
	// bundle's data: URLs), are the URIs of the scales past 1x by scale.
	Variants map[float32]string
	// ColorSpace declares the color space of this image source's pixels (zero value is ImageColorSpaceSRGB).
	// For Pixels buffers and canvas image draws, backends that support wide color tag the image with
	// this space; Linux (Cairo) draws sRGB only.
	ColorSpace ImageColorSpace
	// sourceCheck, when non-nil, validates HTTP redirect hops and local file
	// re-checks in imageload. Core sets it for restricted scopes via
	// SetImageSourceCheck.
	sourceCheck func(url string) error
	// svgKey identifies a normalized SVG document produced by driver.SVG on
	// js/wasm so web backends can cache it separately and skip byte hashing.
	svgKey string
}

// IsSVGSource reports whether s is a browser-rendered SVG document produced by
// driver.SVG on js/wasm.
func IsSVGSource(s ImageSource) bool { return s.svgKey != "" }

// Density returns the pixels a point of the image s names has: an
// offscreen canvas's backing scale, the density an "asset:" file's name
// gives (a@2x.png is 2), else 1.
func (s ImageSource) Density() float32 {
	if s.Offscreen != nil {
		return s.Offscreen.EffectiveScale()
	}
	if !strings.HasPrefix(s.URI, "asset:") {
		return 1
	}
	name := s.URI[strings.LastIndexByte(s.URI, '/')+1:]
	if dot := strings.LastIndexByte(name, '.'); dot > 0 {
		name = name[:dot]
	}
	at := strings.LastIndexByte(name, '@')
	if at < 0 || !strings.HasSuffix(name, "x") {
		return 1
	}
	d, err := strconv.ParseFloat(name[at+1:len(name)-1], 32)
	if err != nil || d <= 0 {
		return 1
	}
	return float32(d)
}

// Key returns a string naming the image s loads, for caches: its URI, a digest of its bytes or compressed blocks, an offscreen canvas's ID and version, or where its pixels are and their version. Bytes are named by what they hold, not where: a collected buffer's address can come back in a new buffer of the same length, which must not be handed the image cached for the old one (#738).
func (s ImageSource) Key() string {
	var key string
	switch {
	case s.svgKey != "":
		key = s.svgKey
	case s.Offscreen != nil:
		key = fmt.Sprintf("offscreen:%d:%d", s.Offscreen.ID, s.Offscreen.Version)
	case s.Pixels != nil:
		key = fmt.Sprintf("pixels:%p:%d", s.Pixels, s.Version)
	case s.Compressed != nil:
		key = s.Compressed.Key()
	case len(s.Data) > 0:
		key = fmt.Sprintf("data:%x", Sum256(s.Data))
	default:
		key = s.URI
		if HasSchemePrefix(key, "http") || HasSchemePrefix(key, "https") {
			if hk := ImageHeadersKey(s.Headers); hk != "" {
				key = fmt.Sprintf("%s|hdr:%s", key, hk)
			}
		}
	}
	if key != "" {
		if s.ColorSpace != ImageColorSpaceSRGB {
			key = fmt.Sprintf("%s|cs:%d", key, s.ColorSpace)
		}
		if len(s.Variants) > 0 {
			type variant struct {
				scale float32
				uri   string
			}
			variants := make([]variant, 0, len(s.Variants))
			for scale, uri := range s.Variants {
				if scale == 0 {
					scale = 0
				}
				variants = append(variants, variant{scale: scale, uri: uri})
			}
			slices.SortFunc(variants, func(a, b variant) int {
				if c := cmp.Compare(a.scale, b.scale); c != 0 {
					return c
				}
				return cmp.Compare(a.uri, b.uri)
			})
			var b strings.Builder
			b.WriteString(key)
			b.WriteString("|v:")
			for _, v := range variants {
				fmt.Fprintf(&b, "%g=%x;", v.scale, Sum256([]byte(v.uri)))
			}
			key = b.String()
		}
	}
	return key
}

// Same reports whether s and o load the same image: inline data must be the same bytes, not equal ones, compressed images the same descriptor and backing slices, pixels the same buffer at the same Version, and offscreen canvases the same ID and Version.
func (s ImageSource) Same(o ImageSource) bool {
	return s.URI == o.URI && SameImageHeaders(s.Headers, o.Headers) && s.Size == o.Size && s.Scales == o.Scales && len(s.Data) == len(o.Data) &&
		(len(s.Data) == 0 || &s.Data[0] == &o.Data[0]) && s.Compressed.Same(o.Compressed) &&
		s.Pixels == o.Pixels && s.Frozen == o.Frozen && s.Offscreen.Same(o.Offscreen) && s.Version == o.Version &&
		s.ColorSpace == o.ColorSpace && maps.Equal(s.Variants, o.Variants) &&
		(s.sourceCheck != nil) == (o.sourceCheck != nil) && s.svgKey == o.svgKey
}

// Empty reports whether s names no image.
func (s ImageSource) Empty() bool {
	return s.URI == "" && len(s.Data) == 0 && s.Compressed == nil && s.Pixels == nil && s.Offscreen == nil
}

// CloneImageSource snapshots mutable Data, Pixels, Variants and Headers fields of src.
func CloneImageSource(src ImageSource) ImageSource {
	src.Data = slices.Clone(src.Data)
	src.Pixels = CopyPixels(src.Pixels)
	src.Variants = maps.Clone(src.Variants)
	src.Headers = NormalizeImageHeaders(src.Headers)
	return src
}

// CopyPixels returns a copy of img's pixels in a buffer of its own, at the origin with rows of 4 bytes a pixel, as the core hands them to a platform; nil for nil.
func CopyPixels(img *image.RGBA) *image.RGBA {
	if img == nil {
		return nil
	}
	b := img.Rect
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	row := 4 * b.Dx()
	if img.Stride == row && len(img.Pix) >= row*b.Dy() {
		copy(out.Pix, img.Pix[:row*b.Dy()])
		return out
	}
	for y := range b.Dy() {
		at := img.PixOffset(b.Min.X, b.Min.Y+y)
		copy(out.Pix[y*row:(y+1)*row], img.Pix[at:at+row])
	}
	return out
}

// Packed reports whether img already sits at the origin with rows of 4 bytes a pixel, as CopyPixels returns them.
func Packed(img *image.RGBA) bool {
	b := img.Rect
	return b.Min == image.Point{} && img.Stride == 4*b.Dx() && len(img.Pix) >= img.Stride*b.Dy()
}

// ResizeMode fits an image or a video into its view. The zero value is
// the element's default: Cover for an image, Contain for a video, as in
// NSH. Platforms receive the resolved mode.
type ResizeMode uint8

const (
	// Cover fills the view, cropping what overflows.
	Cover ResizeMode = iota + 1
	// Contain fits the whole image, leaving space.
	Contain
	// Stretch fills the view, distorting the image.
	Stretch
	// Center keeps the image's natural size, cropped where it is larger
	// than the view (CSS's object-fit: none).
	Center
	// ScaleDown keeps the natural size, shrunk to fit where it is larger
	// than the view (CSS's object-fit: scale-down, React Native's center).
	ScaleDown
)

// ModalPresentation is how a modal covers the screen on iOS.
type ModalPresentation uint8

const (
	// ModalFullScreen covers the whole screen with the modal's own look.
	ModalFullScreen ModalPresentation = iota
	// ModalPageSheet is the system's sheet, which leaves the content
	// behind it in sight.
	ModalPageSheet
	// ModalFormSheet is a smaller sheet, centered on large screens.
	ModalFormSheet
)

// Orientation is a bitmask of interface orientations, named after UIKit's
// UIInterfaceOrientation. In UIKit, interface orientation describes how the
// interface is rotated relative to the device, which is opposite to
// UIDeviceOrientation for landscape: OrientationLandscapeLeft has the device's
// natural bottom (home edge) on the left and its natural top (camera/notch) on
// the right (device turned 90° clockwise from portrait);
// OrientationLandscapeRight has the natural bottom on the right and the natural
// top on the left (device turned 90° counter-clockwise from portrait).
type Orientation uint8

const (
	// OrientationPortrait is upright, with the device's natural top at the top
	// and its natural bottom at the bottom.
	OrientationPortrait Orientation = 1 << iota
	// OrientationPortraitUpsideDown is rotated 180°, with the device's natural
	// bottom at the top and its natural top at the bottom.
	OrientationPortraitUpsideDown
	// OrientationLandscapeLeft is landscape with the device's natural bottom
	// (home edge) on the left and its natural top (camera/notch) on the right
	// (UIKit UIInterfaceOrientationLandscapeLeft).
	OrientationLandscapeLeft
	// OrientationLandscapeRight is landscape with the device's natural bottom
	// (home edge) on the right and its natural top (camera/notch) on the left
	// (UIKit UIInterfaceOrientationLandscapeRight).
	OrientationLandscapeRight

	OrientationLandscape = OrientationLandscapeLeft | OrientationLandscapeRight
)

// SingleOrientation returns o if it names one of the four interface
// orientations, or 0 otherwise.
func SingleOrientation(o Orientation) Orientation {
	switch o {
	case OrientationPortrait, OrientationPortraitUpsideDown, OrientationLandscapeLeft, OrientationLandscapeRight:
		return o
	default:
		return 0
	}
}

// String returns the orientation's name, or "|" between names for a mask.
func (o Orientation) String() string {
	switch o {
	case 0:
		return "unknown"
	case OrientationPortrait:
		return "portrait"
	case OrientationPortraitUpsideDown:
		return "portrait-upside-down"
	case OrientationLandscapeLeft:
		return "landscape-left"
	case OrientationLandscapeRight:
		return "landscape-right"
	}
	var out string
	for _, part := range []struct {
		bit  Orientation
		name string
	}{
		{OrientationPortrait, "portrait"},
		{OrientationPortraitUpsideDown, "portrait-upside-down"},
		{OrientationLandscapeLeft, "landscape-left"},
		{OrientationLandscapeRight, "landscape-right"},
	} {
		if o&part.bit != 0 {
			if out != "" {
				out += "|"
			}
			out += part.name
		}
	}
	if out == "" {
		return "unknown"
	}
	return out
}

// ScreenAnimation is how a screen of a stack enters and leaves: a push
// takes the pushed screen's, a pop the popped one's. ScreenDefault is the
// platform's, a slide where it animates screens.
type ScreenAnimation uint8

const (
	ScreenDefault ScreenAnimation = iota
	ScreenSlide
	ScreenFade
	ScreenNone
)

// ModalAnimation is how a modal appears.
type ModalAnimation uint8

const (
	ModalSlide ModalAnimation = iota
	ModalFade
	ModalNone
)

// Duration is how long a modal takes to appear or go with a, as the
// platforms present it: what its component waits before it reports the
// modal shown or gone.
func (a ModalAnimation) Duration() time.Duration {
	switch a {
	case ModalSlide:
		return 300 * time.Millisecond
	case ModalFade:
		return 200 * time.Millisecond
	}
	return 0
}

// Same reports whether a and b show the same image the same way.
func (a ImageConfig) Same(b ImageConfig) bool {
	return a.Source.Same(b.Source) && a.Placeholder.Same(b.Placeholder) && a.ResizeMode == b.ResizeMode && a.Sampling == b.Sampling &&
		a.BlurRadius == b.BlurRadius && a.FadeDuration == b.FadeDuration && a.MaxPixels == b.MaxPixels && a.Still == b.Still && a.HitTestAlpha == b.HitTestAlpha && a.Position == b.Position
}

// ObjectPosition is where an image sits in its view once its ResizeMode
// has sized it, as CSS's object-position places it. The parts of a
// covering image that overflow are cropped. The zero value centers it.
type ObjectPosition struct {
	X, Y PositionAxis
}

// PositionAxis is an ObjectPosition along one axis: Offset from the start
// edge (left, top), or from the end edge (right, bottom) when FromEnd.
// A percentage is of the free space, the view's size less the image's, so
// Pct(0) is the start, Pct(50) the center and Pct(100) the end; an auto
// Offset, the zero value, is the center.
type PositionAxis struct {
	Offset  Length
	FromEnd bool
}

// Resolve returns where content starts along the axis, from the start
// edge, given the free space: the box's size less the content's.
func (a PositionAxis) Resolve(free Points) Points {
	var d Points
	switch a.Offset.unit {
	case unitPoints:
		d = Points(a.Offset.value)
	case unitPercent:
		d = free * Points(a.Offset.value) / 100
	default:
		d = free / 2
	}
	if a.FromEnd {
		return free - d
	}
	return d
}

// Place returns the top left corner of content of the given size placed
// in a box of size.
func (p ObjectPosition) Place(box, content Size) Point {
	return Point{X: p.X.Resolve(box.Width - content.Width), Y: p.Y.Resolve(box.Height - content.Height)}
}

// Fit returns where an image of natural size, in points, goes in a view
// of size box: scaled as m scales it (Center keeps the natural size, as
// CSS's none; ScaleDown shrinks an image larger than the box, as CSS's
// scale-down), then placed at pos. The rectangle may reach outside the
// box, which crops it. An image without a size fills the box. Every
// backend fits images and videos with it, as NSH's ResizeMode::fit.
func (m ResizeMode) Fit(natural, box Size, pos ObjectPosition) Bounds {
	nw, nh := natural.Width, natural.Height
	if nw <= 0 || nh <= 0 || m == Stretch {
		return Bounds{Size: box}
	}
	contain := min(box.Width/nw, box.Height/nh)
	var scale Points
	switch m {
	case Contain:
		scale = contain
	case Center:
		scale = 1
	case ScaleDown:
		scale = min(contain, 1)
	default: // Cover
		scale = max(box.Width/nw, box.Height/nh)
	}
	content := Size{Width: nw * scale, Height: nh * scale}
	return Bounds{Origin: pos.Place(box, content), Size: content}
}

// ImageScaleValues are the pixel densities an image asset can ship in, as
// its file name's suffix says ("@1.5x" to "@4x"; the file without one is
// 1x).
var ImageScaleValues = [...]float32{1, 1.5, 2, 3, 4}

// ImageScales is a set of ImageScaleValues: the variants an image asset
// ships in.
type ImageScales uint8

// Pick returns the scale to load at ratio, as React Native picks: the
// smallest at least the ratio, else the largest; 0 for an empty set.
func (set ImageScales) Pick(ratio float32) float32 {
	var pick float32
	for i, s := range ImageScaleValues {
		if set&(1<<i) != 0 {
			pick = s
			if s >= ratio {
				break
			}
		}
	}
	return pick
}

// StatusBarStyle is the color of a phone's status bar content.
type StatusBarStyle uint8

const (
	// StatusBarInherit keeps the style of the layers below.
	StatusBarInherit StatusBarStyle = iota
	// StatusBarAuto follows the appearance: dark content on light.
	StatusBarAuto
	StatusBarDark
	StatusBarLight
)

// StatusBarConfig is the status bar the platform shows (ItemStatusBar).
type StatusBarConfig struct {
	// Style is never StatusBarInherit.
	Style     StatusBarStyle
	Hidden    bool
	Animated  bool
	Immersive bool
}

// VideoConfig is everything a video plays with (ItemVideo), with the
// defaults applied: Volume in 0 to 1, Rate above 0, a ResizeMode and
// ProgressInterval at least 16 milliseconds.
type VideoConfig struct {
	Source               string
	Headers              *VideoHeaders
	Paused               bool
	Muted                bool
	Volume               float32
	Rate                 float32
	Repeat               bool
	ResizeMode           ResizeMode
	HitTestAlpha         float32
	Controls             bool
	PictureInPicture     bool
	AutoPictureInPicture bool
	ProgressInterval     time.Duration
	AudioSource          string
	AudioSession         AudioSession
	// PreserveState opts into checkpointing and restoring playback position, rate and play state across native surface detach/reattach on Android.
	PreserveState bool
}

// AudioSession is what a video's sound does to the rest of the device's
// audio while it plays, as NSH's audioSession.
type AudioSession uint8

const (
	// AudioSessionDefault leaves the app's audio settings to decide: on
	// iOS the device's silent mode silences it.
	AudioSessionDefault AudioSession = iota
	// AudioSessionPlayback plays in iOS's silent mode as speech, pausing
	// other apps' audio until it pauses, ends or goes; Android holds the
	// audio focus while it plays.
	AudioSessionPlayback
	// AudioSessionMixWithOthers plays in iOS's silent mode as speech, with
	// other apps' audio going on.
	AudioSessionMixWithOthers
	// AudioSessionVoiceChat configures bidirectional voice communication:
	// on iOS, AVAudioSessionCategoryPlayAndRecord with AVAudioSessionModeVoiceChat;
	// on Android, AudioManager.MODE_IN_COMMUNICATION and USAGE_VOICE_COMMUNICATION.
	AudioSessionVoiceChat
)
