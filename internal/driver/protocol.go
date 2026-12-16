package driver

import (
	"errors"
	"fmt"
	"strconv"
)

// ProtocolDomain classifies a MountItem's responsibility so rendering, input,
// surface management, and system services evolve independently.
type ProtocolDomain uint8

const (
	// DomainRender covers the native view tree, geometry, styles, text,
	// images, media, canvases, shaders, GPU surfaces, scrolling, caches,
	// and native animations.
	DomainRender ProtocolDomain = iota + 1
	// DomainInput covers focus, text editing, IME, keyboard/pointer routing,
	// hit-test touch blocking, system gesture deferrals, and accessibility focus.
	DomainInput
	// DomainSurface covers windows, surfaces, trays, menus, modals, screens,
	// navigation chrome, status bars, appearance, direction, orientation,
	// document metadata, picture-in-picture, and app lifecycle.
	DomainSurface
	// DomainService covers OS and platform services such as clipboard,
	// pickers, files, alerts, notifications, audio, speech, biometrics,
	// sensors, purchases, cookies, discovery, haptics, and updates.
	DomainService
)

// String returns the domain's name.
func (d ProtocolDomain) String() string {
	switch d {
	case DomainRender:
		return "render"
	case DomainInput:
		return "input"
	case DomainSurface:
		return "surface"
	case DomainService:
		return "service"
	default:
		return "ProtocolDomain(" + strconv.Itoa(int(d)) + ")"
	}
}

// ProtocolVersions identifies the wire-compatibility version of each
// ProtocolDomain. Cross-process transports such as Android's pipe handshake
// negotiate compatibility per domain so evolving one domain (for example,
// adding a system service) does not invalidate unrelated rendering codecs.
type ProtocolVersions struct {
	Render  uint16
	Input   uint16
	Surface uint16
	Service uint16
}

// CurrentProtocolVersions is the wire-protocol version of each domain defined
// by this driver package.
var CurrentProtocolVersions = ProtocolVersions{
	Render:  1,
	Input:   1,
	Surface: 1,
	Service: 1,
}

// Version returns the wire-protocol version for domain d, or 0 for an unknown
// domain.
func (v ProtocolVersions) Version(d ProtocolDomain) uint16 {
	switch d {
	case DomainRender:
		return v.Render
	case DomainInput:
		return v.Input
	case DomainSurface:
		return v.Surface
	case DomainService:
		return v.Service
	default:
		return 0
	}
}

// Domain returns the protocol domain k belongs to, or 0 for an unknown kind.
func (k ItemKind) Domain() ProtocolDomain {
	return itemSpecs[k].domain
}

// Domain returns the protocol domain of m's Kind, or 0 for an unknown kind.
func (m MountItem) Domain() ProtocolDomain {
	return itemSpecs[m.Kind].domain
}

// HasDomain reports whether b contains at least one item belonging to d.
func (b *MountBatch) HasDomain(d ProtocolDomain) bool {
	if b == nil || d == 0 {
		return false
	}
	for i := range b.Items {
		if itemSpecs[b.Items[i].Kind].domain == d {
			return true
		}
	}
	return false
}

// payloadKind identifies the Payload type contract for an ItemKind.
// Validation uses a switch over these compact constants so valid batches
// execute with zero heap allocations and no runtime reflection.
type payloadKind uint8

const (
	payloadNone payloadKind = iota
	payloadAny
	payloadPageHead
	payloadPageAddressOptional
	payloadLayoutTransitionOptional
	payloadInputConfig
	payloadScrollConfig
	payloadImageConfig
	payloadModalConfig
	payloadAlertConfig
	payloadShaderOptional
	payloadGPUViewConfig
	payloadKeyBindingsOptional
	payloadWindowCommand
	payloadMenuEntries
	payloadMenuEntriesOptional
	payloadTrayMenu
	payloadWebConfig
	payloadWebCommand
	payloadPictureInPictureConfig
	payloadVideoConfig
	payloadNativeConfig
	payloadAnimationOps
	payloadZoomRequest
	payloadStickyCellsOptional
	payloadStatusBarConfig
	payloadScreenConfig
	payloadPickRequest
	payloadScanRequest
	payloadDiscoveryRequest
	payloadSensorRequest
	payloadSpeechRequest
	payloadAudioRequest
	payloadHapticPatternOptional
	payloadNowPlayingOptional
	payloadAuthRequest
	payloadWebCookiesRequest
	payloadAppleSignInRequest
	payloadSpeakRequest
	payloadPurchaseRequest
	payloadAgeRangeRequest
	payloadNotification
	payloadPermissionRequest
	payloadKeepAwake
	payloadTaskProgress
	payloadFilesRequest
	payloadSaveRequest
	payloadDirectoriesRequest
	payloadSharedFile
	payloadQuickLookRequest
	payloadSystemGestureOptions
	payloadShareRequest
	payloadSurfaceConfig
	payloadTrayConfig
	payloadUpdate
	payloadRenderDrawingRequest
	payloadBytes
	payloadClipboardItems
	payloadStrings
	payloadUint32Optional
	payloadDragSessionConfig
)

// itemSpec defines the protocol domain and payload contract of one ItemKind.
type itemSpec struct {
	domain  ProtocolDomain
	payload payloadKind
}

// itemSpecs is indexed directly by ItemKind (uint8) for O(1) bounds-check-free
// lookup. Every ItemKind declared in mount.go must have a non-zero domain entry;
// TestItemSpecsExhaustive enforces completeness against the AST of mount.go.
var itemSpecs = [256]itemSpec{
	// Render domain: view tree, geometry, styles, media, shaders, GPU, scrolling, caches, animation.
	ItemCreate:             {DomainRender, payloadNone},
	ItemInsert:             {DomainRender, payloadNone},
	ItemRemove:             {DomainRender, payloadNone},
	ItemDelete:             {DomainRender, payloadNone},
	ItemFrame:              {DomainRender, payloadLayoutTransitionOptional},
	ItemViewStyle:          {DomainRender, payloadNone},
	ItemText:               {DomainRender, payloadNone},
	ItemViewProps:          {DomainRender, payloadNone},
	ItemAccessibilityLabel: {DomainRender, payloadNone},
	ItemOverflow:           {DomainRender, payloadNone},
	ItemScrollConfig:       {DomainRender, payloadScrollConfig},
	ItemScrollContent:      {DomainRender, payloadNone},
	ItemScrollTo:           {DomainRender, payloadNone},
	ItemScrollBy:           {DomainRender, payloadNone},
	ItemZoomTo:             {DomainRender, payloadZoomRequest},
	ItemStickyCells:        {DomainRender, payloadStickyCellsOptional},
	ItemImage:              {DomainRender, payloadImageConfig},
	ItemKeepImage:          {DomainRender, payloadNone},
	ItemReleaseImage:       {DomainRender, payloadNone},
	ItemImageCacheLimit:    {DomainRender, payloadNone},
	ItemReleaseOffscreen:   {DomainRender, payloadNone},
	ItemTrimMemory:         {DomainRender, payloadNone},
	ItemCanvas:             {DomainRender, payloadNone},
	ItemRenderDrawing:      {DomainRender, payloadRenderDrawingRequest},
	ItemShader:             {DomainRender, payloadShaderOptional},
	ItemShaderTransition:   {DomainRender, payloadNone},
	ItemShaderInput:        {DomainRender, payloadNone},
	ItemGPU:                {DomainRender, payloadGPUViewConfig},
	ItemWeb:                {DomainRender, payloadWebConfig},
	ItemWebCommand:         {DomainRender, payloadWebCommand},
	ItemVideo:              {DomainRender, payloadVideoConfig},
	ItemVideoSeek:          {DomainRender, payloadNone},
	ItemNative:             {DomainRender, payloadNativeConfig},
	ItemNativeCommand:      {DomainRender, payloadAny},
	ItemAnimation:          {DomainRender, payloadAnimationOps},
	ItemMatch:              {DomainRender, payloadNone},

	// Input domain: focus, text fields, IME, shortcuts, pointer & touch routing, accessibility focus.
	ItemInput:              {DomainInput, payloadInputConfig},
	ItemInputValue:         {DomainInput, payloadNone},
	ItemSelection:          {DomainInput, payloadNone},
	ItemInsertText:         {DomainInput, payloadNone},
	ItemEditMenu:           {DomainInput, payloadNone},
	ItemEvents:             {DomainInput, payloadNone},
	ItemFocus:              {DomainInput, payloadNone},
	ItemBlur:               {DomainInput, payloadNone},
	ItemDismissKeyboard:    {DomainInput, payloadNone},
	ItemClearTextSelection: {DomainInput, payloadNone},
	ItemInputSource:        {DomainInput, payloadNone},
	ItemKeymap:             {DomainInput, payloadKeyBindingsOptional},
	ItemHotKeys:            {DomainInput, payloadKeyBindingsOptional},
	ItemBlockNative:        {DomainInput, payloadNone},
	ItemAccessibilityFocus: {DomainInput, payloadNone},
	ItemSystemGestures:     {DomainInput, payloadSystemGestureOptions},
	ItemCursorPoint:        {DomainInput, payloadNone},
	ItemPointerLock:        {DomainInput, payloadNone},
	ItemIdleTime:           {DomainInput, payloadNone},
	ItemWatchPointer:       {DomainInput, payloadNone},
	ItemStartDrag:          {DomainInput, payloadDragSessionConfig},
	ItemCancelDrag:         {DomainInput, payloadDragSessionConfig},

	// Surface domain: windows, surfaces, trays, menus, modals, screens, navigation, chrome, lifecycle.
	ItemOpenSurface:             {DomainSurface, payloadSurfaceConfig},
	ItemWindow:                  {DomainSurface, payloadWindowCommand},
	ItemTitle:                   {DomainSurface, payloadNone},
	ItemAppearance:              {DomainSurface, payloadNone},
	ItemDirection:               {DomainSurface, payloadNone},
	ItemOrientation:             {DomainSurface, payloadNone},
	ItemStatusBar:               {DomainSurface, payloadStatusBarConfig},
	ItemScreen:                  {DomainSurface, payloadScreenConfig},
	ItemModal:                   {DomainSurface, payloadModalConfig},
	ItemBackUnhandled:           {DomainSurface, payloadNone},
	ItemBackPreview:             {DomainSurface, payloadNone},
	ItemHistory:                 {DomainSurface, payloadPageAddressOptional},
	ItemPageHead:                {DomainSurface, payloadPageHead},
	ItemMenu:                    {DomainSurface, payloadMenuEntriesOptional},
	ItemDockMenu:                {DomainSurface, payloadMenuEntriesOptional},
	ItemPopupMenu:               {DomainSurface, payloadMenuEntries},
	ItemTray:                    {DomainSurface, payloadTrayConfig},
	ItemTrayMenu:                {DomainSurface, payloadTrayMenu},
	ItemDock:                    {DomainSurface, payloadNone},
	ItemTaskProgress:            {DomainSurface, payloadTaskProgress},
	ItemPictureInPicture:        {DomainSurface, payloadPictureInPictureConfig},
	ItemPictureInPictureCommand: {DomainSurface, payloadNone},
	ItemAppClipOverlay:          {DomainSurface, payloadNone},
	ItemQuit:                    {DomainSurface, payloadNone},
	ItemQuitResponse:            {DomainSurface, payloadNone},

	// Service domain: clipboard, pickers, files, alerts, notifications, audio, speech, sensors, etc.
	ItemAlert:                  {DomainService, payloadAlertConfig},
	ItemAnnounce:               {DomainService, payloadNone},
	ItemSetClipboard:           {DomainService, payloadNone},
	ItemReadClipboard:          {DomainService, payloadNone},
	ItemClearClipboard:         {DomainService, payloadNone},
	ItemSetClipboardImage:      {DomainService, payloadBytes},
	ItemSetClipboardItems:      {DomainService, payloadClipboardItems},
	ItemSetClipboardFiles:      {DomainService, payloadStrings},
	ItemImageInfo:              {DomainService, payloadImageConfig},
	ItemOpenURL:                {DomainService, payloadNone},
	ItemPickImages:             {DomainService, payloadPickRequest},
	ItemTakePhoto:              {DomainService, payloadPickRequest},
	ItemScanCode:               {DomainService, payloadScanRequest},
	ItemPickFiles:              {DomainService, payloadFilesRequest},
	ItemSaveFile:               {DomainService, payloadSaveRequest},
	ItemSavePreflightAnswer:    {DomainService, payloadUint32Optional},
	ItemSaveFilePreflight:      {DomainService, payloadSaveRequest},
	ItemSavePhoto:              {DomainService, payloadSaveRequest},
	ItemPickScreenColor:        {DomainService, payloadNone},
	ItemPickDirectories:        {DomainService, payloadDirectoriesRequest},
	ItemOpenDirectory:          {DomainService, payloadNone},
	ItemReleaseDirectory:       {DomainService, payloadNone},
	ItemOpenFile:               {DomainService, payloadSharedFile},
	ItemRevealFile:             {DomainService, payloadSharedFile},
	ItemTrashFile:              {DomainService, payloadSharedFile},
	ItemShare:                  {DomainService, payloadShareRequest},
	ItemInstallPackage:         {DomainService, payloadSharedFile},
	ItemCanInstallPackages:     {DomainService, payloadNone},
	ItemInstallSettings:        {DomainService, payloadNone},
	ItemQuickLook:              {DomainService, payloadQuickLookRequest},
	ItemRecentFile:             {DomainService, payloadNone},
	ItemLookUp:                 {DomainService, payloadNone},
	ItemSetLaunchAtLogin:       {DomainService, payloadNone},
	ItemLaunchAtLogin:          {DomainService, payloadNone},
	ItemSpeech:                 {DomainService, payloadSpeechRequest},
	ItemSpeak:                  {DomainService, payloadSpeakRequest},
	ItemAudio:                  {DomainService, payloadAudioRequest},
	ItemNowPlaying:             {DomainService, payloadNowPlayingOptional},
	ItemSensor:                 {DomainService, payloadSensorRequest},
	ItemDiscovery:              {DomainService, payloadDiscoveryRequest},
	ItemHaptic:                 {DomainService, payloadNone},
	ItemHapticPattern:          {DomainService, payloadHapticPatternOptional},
	ItemNotificationPermission: {DomainService, payloadNone},
	ItemShowNotification:       {DomainService, payloadNotification},
	ItemCloseNotification:      {DomainService, payloadNone},
	ItemBadge:                  {DomainService, payloadNone},
	ItemBiometricAvailability:  {DomainService, payloadNone},
	ItemBiometricAuthenticate:  {DomainService, payloadNone},
	ItemOverlayPermission:      {DomainService, payloadNone},
	ItemPermission:             {DomainService, payloadPermissionRequest},
	ItemKeepAwake:              {DomainService, payloadKeepAwake},
	ItemReleaseAwake:           {DomainService, payloadNone},
	ItemAuthSession:            {DomainService, payloadAuthRequest},
	ItemSignInWithApple:        {DomainService, payloadAppleSignInRequest},
	ItemAppleCredentialState:   {DomainService, payloadNone},
	ItemPurchase:               {DomainService, payloadPurchaseRequest},
	ItemWebCookies:             {DomainService, payloadWebCookiesRequest},
	ItemCheckForUpdates:        {DomainService, payloadUpdate},
	ItemRequestReview:          {DomainService, payloadNone},
	ItemDiskSpace:              {DomainService, payloadNone},
	ItemMiniProgramSignIn:      {DomainService, payloadNone},
	ItemCapture:                {DomainService, payloadNone},
	ItemAgeRange:               {DomainService, payloadAgeRangeRequest},
}

// validViewKind reports whether k is a known ViewKind.
func validViewKind(k ViewKind) bool {
	return k >= KindView && k <= KindGPU
}

// ValidateBatch checks every item in b against its ItemKind protocol contract.
// A nil or empty batch is valid. Valid batches execute with zero allocations.
func ValidateBatch(b *MountBatch) error {
	if b == nil {
		return nil
	}
	for i := range b.Items {
		if err := validateItem(&b.Items[i]); err != nil {
			return fmt.Errorf("mount batch item %d: %w", i, err)
		}
	}
	return nil
}

// ValidateItem checks m against its ItemKind protocol contract, verifying that
// Kind is known, direct pointer fields match Kind, and Payload carries the
// exact expected concrete type (or nil where permitted). Valid items execute
// with zero allocations.
func ValidateItem(m MountItem) error {
	return validateItem(&m)
}

func validateItem(m *MountItem) error {
	spec := itemSpecs[m.Kind]
	if spec.domain == 0 {
		return fmt.Errorf("unknown ItemKind(%d)", m.Kind)
	}

	// Verify direct pointer fields and ItemCreate's ViewKind.
	switch m.Kind {
	case ItemCreate:
		if !validViewKind(m.View) {
			return fmt.Errorf("%s: invalid ViewKind(%d)", m.Kind, m.View)
		}
		if m.ViewStyle != nil || m.Text != nil || m.ViewProps != nil || m.Drawing != nil {
			return unexpectedDirectFieldError(m)
		}
	case ItemViewStyle:
		if m.ViewStyle == nil {
			return fmt.Errorf("%s: ViewStyle must be non-nil", m.Kind)
		}
		if m.Text != nil || m.ViewProps != nil || m.Drawing != nil {
			return unexpectedDirectFieldError(m)
		}
	case ItemText:
		if m.Text == nil {
			return fmt.Errorf("%s: Text must be non-nil", m.Kind)
		}
		if m.ViewStyle != nil || m.ViewProps != nil || m.Drawing != nil {
			return unexpectedDirectFieldError(m)
		}
	case ItemViewProps:
		if m.ViewProps == nil {
			return fmt.Errorf("%s: ViewProps must be non-nil", m.Kind)
		}
		if m.ViewStyle != nil || m.Text != nil || m.Drawing != nil {
			return unexpectedDirectFieldError(m)
		}
	case ItemCanvas:
		if m.Drawing == nil {
			return fmt.Errorf("%s: Drawing must be non-nil", m.Kind)
		}
		if m.ViewStyle != nil || m.Text != nil || m.ViewProps != nil {
			return unexpectedDirectFieldError(m)
		}
	default:
		if m.ViewStyle != nil || m.Text != nil || m.ViewProps != nil || m.Drawing != nil {
			return unexpectedDirectFieldError(m)
		}
	}

	return validatePayload(m, spec.payload)
}

func unexpectedDirectFieldError(m *MountItem) error {
	switch {
	case m.ViewStyle != nil && m.Kind != ItemViewStyle:
		return fmt.Errorf("%s: unexpected non-nil ViewStyle", m.Kind)
	case m.Text != nil && m.Kind != ItemText:
		return fmt.Errorf("%s: unexpected non-nil Text", m.Kind)
	case m.ViewProps != nil && m.Kind != ItemViewProps:
		return fmt.Errorf("%s: unexpected non-nil ViewProps", m.Kind)
	case m.Drawing != nil && m.Kind != ItemCanvas:
		return fmt.Errorf("%s: unexpected non-nil Drawing", m.Kind)
	default:
		return errors.New("unexpected direct pointer field")
	}
}

func payloadMismatch(kind ItemKind, want string, got any) error {
	if got == nil {
		return fmt.Errorf("%s: missing required Payload of type %s", kind, want)
	}
	return fmt.Errorf("%s: invalid Payload type %T, want %s", kind, got, want)
}

func validatePayload(m *MountItem, pk payloadKind) error {
	p := m.Payload
	switch pk {
	case payloadNone:
		if p != nil {
			return fmt.Errorf("%s: unexpected non-nil Payload of type %T", m.Kind, p)
		}
		return nil
	case payloadAny:
		return nil
	case payloadPageHead:
		if v, ok := p.(*PageHead); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.PageHead", p)
		}
	case payloadPageAddressOptional:
		if p != nil {
			if _, ok := p.(*PageAddress); !ok {
				return payloadMismatch(m.Kind, "nil or *driver.PageAddress", p)
			}
		}
	case payloadLayoutTransitionOptional:
		if p != nil {
			if _, ok := p.(*LayoutTransition); !ok {
				return payloadMismatch(m.Kind, "nil or *driver.LayoutTransition", p)
			}
		}
	case payloadInputConfig:
		if v, ok := p.(*InputConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.InputConfig", p)
		}
	case payloadScrollConfig:
		if v, ok := p.(*ScrollConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.ScrollConfig", p)
		}
	case payloadImageConfig:
		if v, ok := p.(*ImageConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.ImageConfig", p)
		}
	case payloadModalConfig:
		if v, ok := p.(*ModalConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.ModalConfig", p)
		}
	case payloadAlertConfig:
		if v, ok := p.(*AlertConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.AlertConfig", p)
		}
	case payloadShaderOptional:
		if p != nil {
			if _, ok := p.(*Shader); !ok {
				return payloadMismatch(m.Kind, "nil or *driver.Shader", p)
			}
		}
	case payloadGPUViewConfig:
		if v, ok := p.(*GPUViewConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.GPUViewConfig", p)
		}
	case payloadKeyBindingsOptional:
		if p != nil {
			if _, ok := p.([]KeyBinding); !ok {
				return payloadMismatch(m.Kind, "nil or []driver.KeyBinding", p)
			}
		}
	case payloadWindowCommand:
		if v, ok := p.(*WindowCommand); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.WindowCommand", p)
		}
	case payloadMenuEntries:
		if _, ok := p.([]MenuEntry); !ok {
			return payloadMismatch(m.Kind, "[]driver.MenuEntry", p)
		}
	case payloadMenuEntriesOptional:
		if p != nil {
			if _, ok := p.([]MenuEntry); !ok {
				return payloadMismatch(m.Kind, "nil or []driver.MenuEntry", p)
			}
		}
	case payloadTrayMenu:
		v, ok := p.(*TrayMenu)
		if !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.TrayMenu", p)
		}
		if v.Tray == nil {
			return fmt.Errorf("%s: TrayMenu.Tray must be non-nil", m.Kind)
		}
	case payloadWebConfig:
		if v, ok := p.(*WebConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.WebConfig", p)
		}
	case payloadWebCommand:
		return validateWebCommandPayload(m)
	case payloadPictureInPictureConfig:
		if v, ok := p.(*PictureInPictureConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.PictureInPictureConfig", p)
		}
	case payloadVideoConfig:
		if v, ok := p.(*VideoConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.VideoConfig", p)
		}
	case payloadNativeConfig:
		if v, ok := p.(*NativeConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.NativeConfig", p)
		}
	case payloadAnimationOps:
		if _, ok := p.([]AnimationOp); !ok {
			return payloadMismatch(m.Kind, "[]driver.AnimationOp", p)
		}
	case payloadZoomRequest:
		if v, ok := p.(*ZoomRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.ZoomRequest", p)
		}
	case payloadStickyCellsOptional:
		if p != nil {
			if _, ok := p.([]StickyCell); !ok {
				return payloadMismatch(m.Kind, "nil or []driver.StickyCell", p)
			}
		}
	case payloadStatusBarConfig:
		if v, ok := p.(*StatusBarConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.StatusBarConfig", p)
		}
	case payloadScreenConfig:
		if v, ok := p.(*ScreenConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.ScreenConfig", p)
		}
	case payloadPickRequest:
		if v, ok := p.(*PickRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.PickRequest", p)
		}
	case payloadScanRequest:
		if v, ok := p.(*ScanRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.ScanRequest", p)
		}
	case payloadDiscoveryRequest:
		if v, ok := p.(*DiscoveryRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.DiscoveryRequest", p)
		}
	case payloadSensorRequest:
		if v, ok := p.(*SensorRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.SensorRequest", p)
		}
	case payloadSpeechRequest:
		if v, ok := p.(*SpeechRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.SpeechRequest", p)
		}
	case payloadAudioRequest:
		if v, ok := p.(*AudioRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.AudioRequest", p)
		}
	case payloadHapticPatternOptional:
		if p != nil {
			if _, ok := p.(*HapticPattern); !ok {
				return payloadMismatch(m.Kind, "nil or *driver.HapticPattern", p)
			}
		}
	case payloadNowPlayingOptional:
		if p != nil {
			if _, ok := p.(*NowPlayingUpdate); !ok {
				return payloadMismatch(m.Kind, "nil or *driver.NowPlayingUpdate", p)
			}
		}
	case payloadAuthRequest:
		if v, ok := p.(*AuthRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.AuthRequest", p)
		}
	case payloadWebCookiesRequest:
		if v, ok := p.(*WebCookiesRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.WebCookiesRequest", p)
		}
	case payloadAppleSignInRequest:
		if v, ok := p.(*AppleSignInRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.AppleSignInRequest", p)
		}
	case payloadSpeakRequest:
		if v, ok := p.(*SpeakRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.SpeakRequest", p)
		}
	case payloadPurchaseRequest:
		if v, ok := p.(*PurchaseRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.PurchaseRequest", p)
		}
	case payloadAgeRangeRequest:
		if v, ok := p.(*AgeRangeRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.AgeRangeRequest", p)
		}
	case payloadNotification:
		if v, ok := p.(*Notification); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.Notification", p)
		}
	case payloadPermissionRequest:
		if v, ok := p.(*PermissionRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.PermissionRequest", p)
		}
	case payloadKeepAwake:
		if v, ok := p.(*KeepAwake); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.KeepAwake", p)
		}
	case payloadTaskProgress:
		if v, ok := p.(*TaskProgress); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.TaskProgress", p)
		}
	case payloadFilesRequest:
		if v, ok := p.(*FilesRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.FilesRequest", p)
		}
	case payloadSaveRequest:
		if v, ok := p.(*SaveRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.SaveRequest", p)
		}
	case payloadDirectoriesRequest:
		if v, ok := p.(*DirectoriesRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.DirectoriesRequest", p)
		}
	case payloadSharedFile:
		if v, ok := p.(*SharedFile); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.SharedFile", p)
		}
	case payloadQuickLookRequest:
		if v, ok := p.(*QuickLookRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.QuickLookRequest", p)
		}
	case payloadDragSessionConfig:
		if v, ok := p.(*DragSessionConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.DragSessionConfig", p)
		}
	case payloadSystemGestureOptions:
		if v, ok := p.(*SystemGestureOptions); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.SystemGestureOptions", p)
		}
	case payloadShareRequest:
		if v, ok := p.(*ShareRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.ShareRequest", p)
		}
	case payloadSurfaceConfig:
		if v, ok := p.(*SurfaceConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.SurfaceConfig", p)
		}
	case payloadTrayConfig:
		if v, ok := p.(*TrayConfig); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.TrayConfig", p)
		}
	case payloadUpdate:
		if p == nil {
			return nil
		}
		switch v := p.(type) {
		case *UpdateRequest:
			if v == nil {
				return payloadMismatch(m.Kind, "nil, *driver.UpdateRequest, or *driver.UpdatePreference", p)
			}
		case *UpdatePreference:
			if v == nil {
				return payloadMismatch(m.Kind, "nil, *driver.UpdateRequest, or *driver.UpdatePreference", p)
			}
		default:
			return payloadMismatch(m.Kind, "nil, *driver.UpdateRequest, or *driver.UpdatePreference", p)
		}
	case payloadRenderDrawingRequest:
		if v, ok := p.(*RenderDrawingRequest); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.RenderDrawingRequest", p)
		}
	case payloadBytes:
		if _, ok := p.([]byte); !ok {
			return payloadMismatch(m.Kind, "[]byte", p)
		}
	case payloadClipboardItems:
		if _, ok := p.([]ClipboardItem); !ok {
			return payloadMismatch(m.Kind, "[]driver.ClipboardItem", p)
		}
	case payloadStrings:
		if _, ok := p.([]string); !ok {
			return payloadMismatch(m.Kind, "[]string", p)
		}
	case payloadUint32Optional:
		if p != nil {
			if _, ok := p.(uint32); !ok {
				return payloadMismatch(m.Kind, "nil or uint32", p)
			}
		}
	default:
		return fmt.Errorf("%s: unknown payload spec (%d)", m.Kind, pk)
	}
	return nil
}

func validateWebCommandPayload(m *MountItem) error {
	p := m.Payload
	switch m.WebCommand {
	case WebReload, WebGoBack, WebGoForward, WebStopLoading, WebPostMessage, WebInjectJavaScript:
		if p != nil {
			return fmt.Errorf("%s(%d): unexpected non-nil Payload of type %T", m.Kind, m.WebCommand, p)
		}
		return nil
	case WebLoad:
		if v, ok := p.(*WebSource); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.WebSource", p)
		}
		return nil
	case WebSendInput:
		if v, ok := p.(*WebInput); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.WebInput", p)
		}
		return nil
	case WebSnapshotPage:
		if v, ok := p.(*WebSnapshot); !ok || v == nil {
			return payloadMismatch(m.Kind, "*driver.WebSnapshot", p)
		}
		return nil
	default:
		return fmt.Errorf("%s: unknown WebCommand(%d)", m.Kind, m.WebCommand)
	}
}

// Typed constructors for payload-bearing and direct-pointer MountItems.
// Using these helpers enforces Kind/Payload type consistency at compile time
// while constructing MountItem values directly without extra heap allocations.

// NewViewStyleItem builds an ItemViewStyle mount item.
func NewViewStyleItem(id NodeID, style *ViewStyle) MountItem {
	return MountItem{Kind: ItemViewStyle, ID: id, ViewStyle: style}
}

// NewTextItem builds an ItemText mount item.
func NewTextItem(id NodeID, text *TextContent) MountItem {
	return MountItem{Kind: ItemText, ID: id, Text: text}
}

// NewViewPropsItem builds an ItemViewProps mount item.
func NewViewPropsItem(id NodeID, props *ViewProps) MountItem {
	return MountItem{Kind: ItemViewProps, ID: id, ViewProps: props}
}

// NewCanvasItem builds an ItemCanvas mount item.
func NewCanvasItem(id NodeID, drawing *Drawing) MountItem {
	return MountItem{Kind: ItemCanvas, ID: id, Drawing: drawing}
}

// NewFrameItem builds an ItemFrame mount item with an optional transition.
func NewFrameItem(id NodeID, frame Bounds, tr *LayoutTransition) MountItem {
	it := MountItem{Kind: ItemFrame, ID: id, Frame: frame}
	if tr != nil {
		it.Payload = tr
	}
	return it
}

// NewInputItem builds an ItemInput mount item.
func NewInputItem(id NodeID, cfg *InputConfig) MountItem {
	return MountItem{Kind: ItemInput, ID: id, Payload: cfg}
}

// NewScrollConfigItem builds an ItemScrollConfig mount item.
func NewScrollConfigItem(id NodeID, cfg *ScrollConfig) MountItem {
	return MountItem{Kind: ItemScrollConfig, ID: id, Payload: cfg}
}

// NewImageItem builds an ItemImage mount item.
func NewImageItem(id NodeID, cfg *ImageConfig) MountItem {
	return MountItem{Kind: ItemImage, ID: id, Payload: cfg}
}

// NewImageInfoItem builds an ItemImageInfo mount item.
func NewImageInfoItem(count uint32, cfg *ImageConfig) MountItem {
	return MountItem{Kind: ItemImageInfo, Count: count, Payload: cfg}
}

// NewModalItem builds an ItemModal mount item.
func NewModalItem(id NodeID, cfg *ModalConfig) MountItem {
	return MountItem{Kind: ItemModal, ID: id, Payload: cfg}
}

// NewAlertItem builds an ItemAlert mount item.
func NewAlertItem(cfg *AlertConfig) MountItem {
	return MountItem{Kind: ItemAlert, Payload: cfg}
}

// NewWindowItem builds an ItemWindow mount item.
func NewWindowItem(cmd *WindowCommand) MountItem {
	return MountItem{Kind: ItemWindow, Payload: cmd}
}

// NewStatusBarItem builds an ItemStatusBar mount item.
func NewStatusBarItem(cfg *StatusBarConfig) MountItem {
	return MountItem{Kind: ItemStatusBar, Payload: cfg}
}

// NewScreenItem builds an ItemScreen mount item.
func NewScreenItem(id NodeID, cfg *ScreenConfig) MountItem {
	return MountItem{Kind: ItemScreen, ID: id, Payload: cfg}
}

// NewMenuItem builds an ItemMenu mount item (nil entries restores the platform menu).
func NewMenuItem(entries []MenuEntry) MountItem {
	it := MountItem{Kind: ItemMenu}
	if entries != nil {
		it.Payload = entries
	}
	return it
}

// NewDockMenuItem builds an ItemDockMenu mount item (nil entries removes the dock menu).
func NewDockMenuItem(entries []MenuEntry) MountItem {
	it := MountItem{Kind: ItemDockMenu}
	if entries != nil {
		it.Payload = entries
	}
	return it
}

// NewPopupMenuItem builds an ItemPopupMenu mount item.
func NewPopupMenuItem(count uint32, at Point, entries []MenuEntry) MountItem {
	return MountItem{Kind: ItemPopupMenu, Count: count, Point: at, Payload: entries}
}

// NewTrayItem builds an ItemTray mount item.
func NewTrayItem(cfg *TrayConfig) MountItem {
	return MountItem{Kind: ItemTray, Payload: cfg}
}

// NewTrayMenuItem builds an ItemTrayMenu mount item.
func NewTrayMenuItem(count uint32, menu *TrayMenu) MountItem {
	return MountItem{Kind: ItemTrayMenu, Count: count, Payload: menu}
}

// NewOpenSurfaceItem builds an ItemOpenSurface mount item.
func NewOpenSurfaceItem(cfg *SurfaceConfig) MountItem {
	return MountItem{Kind: ItemOpenSurface, Payload: cfg}
}

// NewPageHeadItem builds an ItemPageHead mount item.
func NewPageHeadItem(head *PageHead) MountItem {
	return MountItem{Kind: ItemPageHead, Payload: head}
}

// NewHistoryItem builds an ItemHistory mount item with an optional page address.
func NewHistoryItem(depth uint32, backTaken bool, addr *PageAddress) MountItem {
	it := MountItem{Kind: ItemHistory, Count: depth, BackTaken: backTaken}
	if addr != nil {
		it.Payload = addr
	}
	return it
}

// NewPictureInPictureItem builds an ItemPictureInPicture mount item.
func NewPictureInPictureItem(id NodeID, cfg *PictureInPictureConfig) MountItem {
	return MountItem{Kind: ItemPictureInPicture, ID: id, Payload: cfg}
}

// NewTaskProgressItem builds an ItemTaskProgress mount item.
func NewTaskProgressItem(progress *TaskProgress) MountItem {
	return MountItem{Kind: ItemTaskProgress, Payload: progress}
}

// NewWebItem builds an ItemWeb mount item.
func NewWebItem(id NodeID, cfg *WebConfig) MountItem {
	return MountItem{Kind: ItemWeb, ID: id, Payload: cfg}
}

// NewWebLoadItem builds an ItemWebCommand(WebLoad) mount item.
func NewWebLoadItem(id NodeID, src *WebSource) MountItem {
	return MountItem{Kind: ItemWebCommand, ID: id, WebCommand: WebLoad, Payload: src}
}

// NewWebSendInputItem builds an ItemWebCommand(WebSendInput) mount item.
func NewWebSendInputItem(id NodeID, in *WebInput) MountItem {
	return MountItem{Kind: ItemWebCommand, ID: id, WebCommand: WebSendInput, Payload: in}
}

// NewWebSnapshotItem builds an ItemWebCommand(WebSnapshotPage) mount item.
func NewWebSnapshotItem(id NodeID, count uint32, opts *WebSnapshot) MountItem {
	return MountItem{Kind: ItemWebCommand, ID: id, Count: count, WebCommand: WebSnapshotPage, Payload: opts}
}

// NewVideoItem builds an ItemVideo mount item.
func NewVideoItem(id NodeID, cfg *VideoConfig) MountItem {
	return MountItem{Kind: ItemVideo, ID: id, Payload: cfg}
}

// NewNativeItem builds an ItemNative mount item.
func NewNativeItem(id NodeID, cfg *NativeConfig) MountItem {
	return MountItem{Kind: ItemNative, ID: id, Payload: cfg}
}

// NewNativeCommandItem builds an ItemNativeCommand mount item.
func NewNativeCommandItem(id NodeID, name string, args any) MountItem {
	return MountItem{Kind: ItemNativeCommand, ID: id, Value: name, Payload: args}
}

// NewAnimationItem builds an ItemAnimation mount item.
func NewAnimationItem(ops []AnimationOp) MountItem {
	return MountItem{Kind: ItemAnimation, Payload: ops}
}

// NewZoomToItem builds an ItemZoomTo mount item.
func NewZoomToItem(id NodeID, req *ZoomRequest, animated bool) MountItem {
	return MountItem{Kind: ItemZoomTo, ID: id, Payload: req, Animated: animated}
}

// NewStickyCellsItem builds an ItemStickyCells mount item.
func NewStickyCellsItem(id NodeID, cells []StickyCell) MountItem {
	return MountItem{Kind: ItemStickyCells, ID: id, Payload: cells}
}

// NewShaderItem builds an ItemShader mount item (nil clears the view's shader).
func NewShaderItem(id NodeID, shader *Shader) MountItem {
	it := MountItem{Kind: ItemShader, ID: id}
	if shader != nil {
		it.Payload = shader
	}
	return it
}

// NewGPUItem builds an ItemGPU mount item.
func NewGPUItem(id NodeID, cfg *GPUViewConfig) MountItem {
	return MountItem{Kind: ItemGPU, ID: id, Payload: cfg}
}

// NewRenderDrawingItem builds an ItemRenderDrawing mount item.
func NewRenderDrawingItem(count uint32, req *RenderDrawingRequest) MountItem {
	return MountItem{Kind: ItemRenderDrawing, Count: count, Payload: req}
}

// NewKeymapItem builds an ItemKeymap mount item.
func NewKeymapItem(keys []KeyBinding, heldKeys, heldMouseButtons bool) MountItem {
	return MountItem{Kind: ItemKeymap, Payload: keys, HeldKeys: heldKeys, HeldMouseButtons: heldMouseButtons}
}

// NewHotKeysItem builds an ItemHotKeys mount item.
func NewHotKeysItem(keys []KeyBinding) MountItem {
	return MountItem{Kind: ItemHotKeys, Payload: keys}
}

// NewSystemGesturesItem builds an ItemSystemGestures mount item.
func NewSystemGesturesItem(opts *SystemGestureOptions) MountItem {
	return MountItem{Kind: ItemSystemGestures, Payload: opts}
}

// NewPickImagesItem builds an ItemPickImages mount item.
func NewPickImagesItem(count uint32, req *PickRequest) MountItem {
	return MountItem{Kind: ItemPickImages, Count: count, Payload: req}
}

// NewTakePhotoItem builds an ItemTakePhoto mount item.
func NewTakePhotoItem(count uint32, req *PickRequest) MountItem {
	return MountItem{Kind: ItemTakePhoto, Count: count, Payload: req}
}

// NewScanCodeItem builds an ItemScanCode mount item.
func NewScanCodeItem(count uint32, req *ScanRequest) MountItem {
	return MountItem{Kind: ItemScanCode, Count: count, Payload: req}
}

// NewPickFilesItem builds an ItemPickFiles mount item.
func NewPickFilesItem(count uint32, req *FilesRequest) MountItem {
	return MountItem{Kind: ItemPickFiles, Count: count, Payload: req}
}

// NewSaveFileItem builds an ItemSaveFile mount item.
func NewSaveFileItem(count uint32, req *SaveRequest) MountItem {
	return MountItem{Kind: ItemSaveFile, Count: count, Payload: req}
}

// NewSavePreflightAnswerItem builds an ItemSavePreflightAnswer mount item.
// When attempt is non-zero, it is carried in Payload as uint32.
func NewSavePreflightAnswerItem(count, attempt uint32, allow bool, reason string) MountItem {
	it := MountItem{Kind: ItemSavePreflightAnswer, Count: count, On: allow, Value: reason}
	if attempt != 0 {
		it.Payload = attempt
	}
	return it
}

// NewPickDirectoriesItem builds an ItemPickDirectories mount item.
func NewPickDirectoriesItem(count uint32, req *DirectoriesRequest) MountItem {
	return MountItem{Kind: ItemPickDirectories, Count: count, Payload: req}
}

// NewOpenFileItem builds an ItemOpenFile mount item.
func NewOpenFileItem(count uint32, file *SharedFile) MountItem {
	return MountItem{Kind: ItemOpenFile, Count: count, Payload: file}
}

// NewRevealFileItem builds an ItemRevealFile mount item.
func NewRevealFileItem(count uint32, file *SharedFile) MountItem {
	return MountItem{Kind: ItemRevealFile, Count: count, Payload: file}
}

// NewTrashFileItem builds an ItemTrashFile mount item.
func NewTrashFileItem(count uint32, file *SharedFile) MountItem {
	return MountItem{Kind: ItemTrashFile, Count: count, Payload: file}
}

// NewShareItem builds an ItemShare mount item.
func NewShareItem(count uint32, req *ShareRequest) MountItem {
	return MountItem{Kind: ItemShare, Count: count, Payload: req}
}

// NewInstallPackageItem builds an ItemInstallPackage mount item.
func NewInstallPackageItem(count uint32, file *SharedFile) MountItem {
	return MountItem{Kind: ItemInstallPackage, Count: count, Payload: file}
}

// NewQuickLookItem builds an ItemQuickLook mount item.
func NewQuickLookItem(req *QuickLookRequest) MountItem {
	return MountItem{Kind: ItemQuickLook, Payload: req}
}

// NewDiscoveryItem builds an ItemDiscovery mount item.
func NewDiscoveryItem(count uint32, req *DiscoveryRequest) MountItem {
	return MountItem{Kind: ItemDiscovery, Count: count, Payload: req}
}

// NewSpeechItem builds an ItemSpeech mount item.
func NewSpeechItem(count uint32, req *SpeechRequest) MountItem {
	return MountItem{Kind: ItemSpeech, Count: count, Payload: req}
}

// NewSpeakItem builds an ItemSpeak mount item.
func NewSpeakItem(count uint32, req *SpeakRequest) MountItem {
	return MountItem{Kind: ItemSpeak, Count: count, Payload: req}
}

// NewAudioItem builds an ItemAudio mount item.
func NewAudioItem(count uint32, req *AudioRequest) MountItem {
	return MountItem{Kind: ItemAudio, Count: count, Payload: req}
}

// NewSensorItem builds an ItemSensor mount item.
func NewSensorItem(count uint32, req *SensorRequest) MountItem {
	return MountItem{Kind: ItemSensor, Count: count, Payload: req}
}

// NewAuthSessionItem builds an ItemAuthSession mount item.
func NewAuthSessionItem(count uint32, req *AuthRequest) MountItem {
	return MountItem{Kind: ItemAuthSession, Count: count, Payload: req}
}

// NewSignInWithAppleItem builds an ItemSignInWithApple mount item.
func NewSignInWithAppleItem(count uint32, req *AppleSignInRequest) MountItem {
	return MountItem{Kind: ItemSignInWithApple, Count: count, Payload: req}
}

// NewPurchaseItem builds an ItemPurchase mount item.
func NewPurchaseItem(count uint32, req *PurchaseRequest) MountItem {
	return MountItem{Kind: ItemPurchase, Count: count, Payload: req}
}

// NewWebCookiesItem builds an ItemWebCookies mount item.
func NewWebCookiesItem(count uint32, req *WebCookiesRequest) MountItem {
	return MountItem{Kind: ItemWebCookies, Count: count, Payload: req}
}

// NewAgeRangeItem builds an ItemAgeRange mount item.
func NewAgeRangeItem(count uint32, req *AgeRangeRequest) MountItem {
	return MountItem{Kind: ItemAgeRange, Count: count, Payload: req}
}

// NewShowNotificationItem builds an ItemShowNotification mount item.
func NewShowNotificationItem(count uint32, n *Notification) MountItem {
	return MountItem{Kind: ItemShowNotification, Count: count, Payload: n}
}

// NewPermissionItem builds an ItemPermission mount item.
func NewPermissionItem(count uint32, req *PermissionRequest) MountItem {
	return MountItem{Kind: ItemPermission, Count: count, Payload: req}
}

// NewKeepAwakeItem builds an ItemKeepAwake mount item.
func NewKeepAwakeItem(count uint32, req *KeepAwake) MountItem {
	return MountItem{Kind: ItemKeepAwake, Count: count, Payload: req}
}

// NewHapticPatternItem builds an ItemHapticPattern mount item (nil stops the pattern).
func NewHapticPatternItem(pattern *HapticPattern) MountItem {
	it := MountItem{Kind: ItemHapticPattern}
	if pattern != nil {
		it.Payload = pattern
	}
	return it
}

// NewNowPlayingItem builds an ItemNowPlaying mount item (nil clears publication).
func NewNowPlayingItem(revision uint32, update *NowPlayingUpdate) MountItem {
	it := MountItem{Kind: ItemNowPlaying, Count: revision}
	if update != nil {
		it.Payload = update
	}
	return it
}

// NewUpdateCheckItem builds an ItemCheckForUpdates mount item for an update check.
func NewUpdateCheckItem(count uint32, background bool, req *UpdateRequest) MountItem {
	it := MountItem{Kind: ItemCheckForUpdates, Count: count, On: background}
	if req != nil {
		it.Payload = req
	}
	return it
}

// NewUpdatePreferenceItem builds an ItemCheckForUpdates mount item that updates
// a platform updater preference.
func NewUpdatePreferenceItem(pref *UpdatePreference) MountItem {
	return MountItem{Kind: ItemCheckForUpdates, Payload: pref}
}

// NewSetClipboardImageItem builds an ItemSetClipboardImage mount item.
func NewSetClipboardImageItem(data []byte) MountItem {
	return MountItem{Kind: ItemSetClipboardImage, Payload: data}
}

// NewSetClipboardItemsItem builds an ItemSetClipboardItems mount item.
func NewSetClipboardItemsItem(count uint32, items []ClipboardItem) MountItem {
	return MountItem{Kind: ItemSetClipboardItems, Count: count, Payload: items}
}

// NewSetClipboardFilesItem builds an ItemSetClipboardFiles mount item.
func NewSetClipboardFilesItem(count uint32, paths []string) MountItem {
	return MountItem{Kind: ItemSetClipboardFiles, Count: count, Payload: paths}
}
