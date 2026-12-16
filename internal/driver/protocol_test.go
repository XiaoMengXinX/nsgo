package driver

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"
)

// parseMountDeclNames parses mount.go and returns all exported ItemKind names,
// ViewKind names, and MountItem accessor method names (methods with no arguments
// and one return value, excluding Domain/String).
func parseMountDeclNames(t *testing.T) (itemKinds, viewKinds, accessors []string) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "mount.go", nil, 0)
	if err != nil {
		t.Fatalf("parse mount.go: %v", err)
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok != token.CONST {
				continue
			}
			currentType := ""
			for _, spec := range d.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				if vs.Type != nil {
					if id, ok := vs.Type.(*ast.Ident); ok {
						currentType = id.Name
					} else {
						currentType = ""
					}
				} else if len(vs.Values) > 0 {
					currentType = ""
				}
				switch currentType {
				case "ItemKind":
					for _, n := range vs.Names {
						if ast.IsExported(n.Name) {
							itemKinds = append(itemKinds, n.Name)
						}
					}
				case "ViewKind":
					for _, n := range vs.Names {
						if ast.IsExported(n.Name) {
							viewKinds = append(viewKinds, n.Name)
						}
					}
				}
			}
		case *ast.FuncDecl:
			if d.Recv == nil || len(d.Recv.List) != 1 || !ast.IsExported(d.Name.Name) {
				continue
			}
			ident, ok := d.Recv.List[0].Type.(*ast.Ident)
			if !ok || ident.Name != "MountItem" {
				continue
			}
			if d.Type.Params.NumFields() == 0 && d.Type.Results.NumFields() == 1 {
				accessors = append(accessors, d.Name.Name)
			}
		}
	}
	return itemKinds, viewKinds, accessors
}

func TestItemSpecsExhaustive(t *testing.T) {
	astItemNames, astViewNames, astAccessors := parseMountDeclNames(t)
	if len(astItemNames) == 0 {
		t.Fatal("parsed zero ItemKind constants from mount.go")
	}
	if len(astViewNames) == 0 {
		t.Fatal("parsed zero ViewKind constants from mount.go")
	}
	if len(astAccessors) == 0 {
		t.Fatal("parsed zero MountItem accessor methods from mount.go")
	}

	// Build reverse map from name -> ItemKind using generated itemKindNames.
	nameToKind := make(map[string]ItemKind, len(itemKindNames))
	for k, name := range itemKindNames {
		nameToKind[name] = k
	}

	// 1. Every ItemKind constant in mount.go must be registered in itemSpecs with a valid domain.
	knownKinds := make(map[ItemKind]string, len(astItemNames))
	domainCounts := map[ProtocolDomain]int{}
	for _, name := range astItemNames {
		k, ok := nameToKind[name]
		if !ok {
			t.Errorf("ItemKind %s is missing from kindnames_gen.go (run go generate ./internal/driver)", name)
			continue
		}
		knownKinds[k] = name
		spec := itemSpecs[k]
		if spec.domain == 0 {
			t.Errorf("ItemKind %s (%d) is missing from itemSpecs", name, k)
			continue
		}
		if strings.HasPrefix(spec.domain.String(), "ProtocolDomain(") {
			t.Errorf("ItemKind %s has unknown ProtocolDomain(%d)", name, spec.domain)
		}
		if k.Domain() != spec.domain {
			t.Errorf("ItemKind(%s).Domain() = %v, want %v", name, k.Domain(), spec.domain)
		}
		domainCounts[spec.domain]++
	}

	// Verify all 4 domains are populated.
	for _, d := range []ProtocolDomain{DomainRender, DomainInput, DomainSurface, DomainService} {
		if domainCounts[d] == 0 {
			t.Errorf("ProtocolDomain %s has zero registered ItemKinds", d)
		}
	}

	// 2. No orphan entries in itemSpecs outside declared ItemKind constants.
	for raw := range len(itemSpecs) {
		k := ItemKind(raw)
		if itemSpecs[k].domain != 0 {
			if _, ok := knownKinds[k]; !ok {
				t.Errorf("itemSpecs[%d] has domain %v but is not a declared ItemKind constant", raw, itemSpecs[k].domain)
			}
		}
	}

	// 3. Every ViewKind constant must satisfy validViewKind.
	if len(astViewNames) != int(KindGPU-KindView+1) {
		t.Errorf("mount.go declares %d ViewKinds, validViewKind range covers %d", len(astViewNames), int(KindGPU-KindView+1))
	}
	for vk := KindView; vk <= KindGPU; vk++ {
		if !validViewKind(vk) {
			t.Errorf("validViewKind(%d) = false, want true", vk)
		}
	}
	if validViewKind(0) || validViewKind(KindGPU+1) {
		t.Error("validViewKind accepted out-of-range ViewKind")
	}

	// 4. Every MountItem typed accessor method in mount.go must be exercised and match a validated ItemKind.
	accessorSamples := map[string]struct {
		item  MountItem
		check func(MountItem) bool
	}{
		"Head":             {NewPageHeadItem(&PageHead{Title: "t"}), func(m MountItem) bool { return m.Head() != nil && m.Head().Title == "t" }},
		"Address":          {NewHistoryItem(1, false, &PageAddress{URL: "/a"}), func(m MountItem) bool { return m.Address() != nil && m.Address().URL == "/a" }},
		"Transition":       {NewFrameItem(1, Bounds{}, &LayoutTransition{Curve: LayoutLinear}), func(m MountItem) bool { return m.Transition() != nil }},
		"Input":            {NewInputItem(1, &InputConfig{Placeholder: "p"}), func(m MountItem) bool { return m.Input() != nil && m.Input().Placeholder == "p" }},
		"Scroll":           {NewScrollConfigItem(1, &ScrollConfig{Horizontal: true}), func(m MountItem) bool { return m.Scroll() != nil && m.Scroll().Horizontal }},
		"Image":            {NewImageItem(1, &ImageConfig{Source: ImageSource{URI: "a"}}), func(m MountItem) bool { return m.Image() != nil }},
		"Modal":            {NewModalItem(1, &ModalConfig{}), func(m MountItem) bool { return m.Modal() != nil }},
		"Alert":            {NewAlertItem(&AlertConfig{Title: "a"}), func(m MountItem) bool { return m.Alert() != nil }},
		"Shader":           {NewShaderItem(1, &Shader{}), func(m MountItem) bool { return m.Shader() != nil }},
		"GPU":              {NewGPUItem(1, &GPUViewConfig{}), func(m MountItem) bool { return m.GPU() != nil }},
		"Keys":             {NewKeymapItem([]KeyBinding{{ID: 1}}, false, false), func(m MountItem) bool { return len(m.Keys()) == 1 }},
		"Window":           {NewWindowItem(&WindowCommand{Action: WindowDestroy}), func(m MountItem) bool { return m.Window() != nil }},
		"Menu":             {NewMenuItem([]MenuEntry{{Label: "File"}}), func(m MountItem) bool { return len(m.Menu()) == 1 }},
		"Web":              {NewWebItem(1, &WebConfig{}), func(m MountItem) bool { return m.Web() != nil }},
		"PictureInPicture": {NewPictureInPictureItem(1, &PictureInPictureConfig{}), func(m MountItem) bool { return m.PictureInPicture() != nil }},
		"Video":            {NewVideoItem(1, &VideoConfig{Source: "v"}), func(m MountItem) bool { return m.Video() != nil }},
		"Native":           {NewNativeItem(1, &NativeConfig{Component: "c"}), func(m MountItem) bool { return m.Native() != nil }},
		"Data":             {NewSetClipboardImageItem([]byte{1, 2}), func(m MountItem) bool { b, ok := m.Data().([]byte); return ok && len(b) == 2 }},
		"Animation":        {NewAnimationItem([]AnimationOp{{}}), func(m MountItem) bool { return len(m.Animation()) == 1 }},
		"Zoom":             {NewZoomToItem(1, &ZoomRequest{Scale: 2}, false), func(m MountItem) bool { return m.Zoom() != nil }},
		"Sticky":           {NewStickyCellsItem(1, []StickyCell{{Cell: 1}}), func(m MountItem) bool { return len(m.Sticky()) == 1 }},
		"StatusBar":        {NewStatusBarItem(&StatusBarConfig{}), func(m MountItem) bool { return m.StatusBar() != nil }},
		"Screen":           {NewScreenItem(1, &ScreenConfig{Title: "s"}), func(m MountItem) bool { return m.Screen() != nil }},
		"Pick":             {NewPickImagesItem(1, &PickRequest{}), func(m MountItem) bool { return m.Pick() != nil }},
		"Scan":             {NewScanCodeItem(1, &ScanRequest{}), func(m MountItem) bool { return m.Scan() != nil }},
		"Discovery":        {NewDiscoveryItem(1, &DiscoveryRequest{}), func(m MountItem) bool { return m.Discovery() != nil }},
		"Sensor":           {NewSensorItem(1, &SensorRequest{}), func(m MountItem) bool { return m.Sensor() != nil }},
		"Speech":           {NewSpeechItem(1, &SpeechRequest{}), func(m MountItem) bool { return m.Speech() != nil }},
		"Audio":            {NewAudioItem(1, &AudioRequest{}), func(m MountItem) bool { return m.Audio() != nil }},
		"HapticPattern":    {NewHapticPatternItem(&HapticPattern{{Intensity: 1}}), func(m MountItem) bool { return m.HapticPattern() != nil }},
		"NowPlaying":       {NewNowPlayingItem(1, &NowPlayingUpdate{}), func(m MountItem) bool { return m.NowPlaying() != nil }},
		"Auth":             {NewAuthSessionItem(1, &AuthRequest{}), func(m MountItem) bool { return m.Auth() != nil }},
		"Cookies":          {NewWebCookiesItem(1, &WebCookiesRequest{}), func(m MountItem) bool { return m.Cookies() != nil }},
		"AppleSignIn":      {NewSignInWithAppleItem(1, &AppleSignInRequest{}), func(m MountItem) bool { return m.AppleSignIn() != nil }},
		"Speak":            {NewSpeakItem(1, &SpeakRequest{}), func(m MountItem) bool { return m.Speak() != nil }},
		"Purchase":         {NewPurchaseItem(1, &PurchaseRequest{}), func(m MountItem) bool { return m.Purchase() != nil }},
		"AgeRange":         {NewAgeRangeItem(1, &AgeRangeRequest{Gates: []int{13}}), func(m MountItem) bool { return m.AgeRange() != nil }},
		"Notification":     {NewShowNotificationItem(1, &Notification{ID: "n"}), func(m MountItem) bool { return m.Notification() != nil }},
		"Permission":       {NewPermissionItem(1, &PermissionRequest{}), func(m MountItem) bool { return m.Permission() != nil }},
		"Awake":            {NewKeepAwakeItem(1, &KeepAwake{Reason: "r"}), func(m MountItem) bool { return m.Awake() != nil }},
		"Progress":         {NewTaskProgressItem(&TaskProgress{}), func(m MountItem) bool { return m.Progress() != nil }},
		"Files":            {NewPickFilesItem(1, &FilesRequest{}), func(m MountItem) bool { return m.Files() != nil }},
		"Save":             {NewSaveFileItem(1, &SaveRequest{}), func(m MountItem) bool { return m.Save() != nil }},
		"Directories":      {NewPickDirectoriesItem(1, &DirectoriesRequest{}), func(m MountItem) bool { return m.Directories() != nil }},
		"Open":             {NewOpenFileItem(1, &SharedFile{Path: "/a"}), func(m MountItem) bool { return m.Open() != nil }},
		"QuickLook":        {NewQuickLookItem(&QuickLookRequest{Paths: []string{"/a"}}), func(m MountItem) bool { return m.QuickLook() != nil }},
		"SystemGestures":   {NewSystemGesturesItem(&SystemGestureOptions{}), func(m MountItem) bool { return m.SystemGestures() != nil }},
		"Share":            {NewShareItem(1, &ShareRequest{}), func(m MountItem) bool { return m.Share() != nil }},
		"Surface":          {NewOpenSurfaceItem(&SurfaceConfig{ID: 1}), func(m MountItem) bool { return m.Surface() != nil }},
		"Tray":             {NewTrayItem(&TrayConfig{ID: 1}), func(m MountItem) bool { return m.Tray() != nil }},
		"UpdatePreference": {NewUpdatePreferenceItem(&UpdatePreference{}), func(m MountItem) bool { return m.UpdatePreference() != nil }},
		"Update":           {NewUpdateCheckItem(1, false, &UpdateRequest{}), func(m MountItem) bool { return m.Update() != nil }},
		"RenderDrawing":    {NewRenderDrawingItem(1, &RenderDrawingRequest{}), func(m MountItem) bool { return m.RenderDrawing() != nil }},
		"DragSession":      {MountItem{Kind: ItemStartDrag, Payload: &DragSessionConfig{SessionID: 1, Type: "app.tab"}}, func(m MountItem) bool { return m.DragSession() != nil && m.DragSession().SessionID == 1 }},
	}

	for _, name := range astAccessors {
		sample, ok := accessorSamples[name]
		if !ok {
			t.Errorf("MountItem accessor %s() in mount.go is not covered by protocol validation tests", name)
			continue
		}
		if err := ValidateItem(sample.item); err != nil {
			t.Errorf("accessor %s(): sample item failed ValidateItem: %v", name, err)
		}
		if !sample.check(sample.item) {
			t.Errorf("accessor %s(): returned unexpected zero/mismatched value for %s", name, sample.item.Kind)
		}
	}
	if len(accessorSamples) != len(astAccessors) {
		t.Errorf("accessorSamples has %d entries, mount.go declares %d accessors", len(accessorSamples), len(astAccessors))
	}
}

// containsPointer reports whether t contains any GC-scannable pointer.
func containsPointer(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.UnsafePointer, reflect.String, reflect.Slice,
		reflect.Map, reflect.Chan, reflect.Func, reflect.Interface:
		return true
	case reflect.Array:
		return containsPointer(t.Elem())
	case reflect.Struct:
		for field := range t.Fields() {
			if containsPointer(field.Type) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// TestMountItemPointerPrefixLayout verifies that all pointer-bearing fields of
// MountItem precede all pointer-free scalar fields so Go's GC stops scanning
// early.
func TestMountItemPointerPrefixLayout(t *testing.T) {
	rt := reflect.TypeFor[MountItem]()
	seenScalar := false
	for f := range rt.Fields() {
		hasPtr := containsPointer(f.Type)
		if !hasPtr {
			seenScalar = true
			continue
		}
		if seenScalar {
			t.Errorf("MountItem.%s (%s) is pointer-bearing after scalar fields; keep pointer-bearing fields in the prefix for low GC scan cost", f.Name, f.Type)
		}
	}
}

// validSampleFor returns a valid MountItem for any declared ItemKind.
func validSampleFor(k ItemKind) MountItem {
	switch k {
	case ItemCreate:
		return MountItem{Kind: ItemCreate, ID: 1, View: KindView}
	case ItemViewStyle:
		return NewViewStyleItem(1, &DefaultViewStyle)
	case ItemText:
		return NewTextItem(1, &TextContent{Text: "hi"})
	case ItemViewProps:
		return NewViewPropsItem(1, &ZeroViewProps)
	case ItemCanvas:
		return NewCanvasItem(1, &Drawing{})
	}
	switch itemSpecs[k].payload {
	case payloadNone:
		return MountItem{Kind: k, ID: 1}
	case payloadAny:
		return NewNativeCommandItem(1, "cmd", "arg")
	case payloadPageHead:
		return NewPageHeadItem(&PageHead{Title: "title"})
	case payloadPageAddressOptional:
		return NewHistoryItem(1, true, &PageAddress{URL: "/"})
	case payloadLayoutTransitionOptional:
		return NewFrameItem(1, Bounds{}, &LayoutTransition{Curve: LayoutLinear})
	case payloadInputConfig:
		return NewInputItem(1, &InputConfig{})
	case payloadScrollConfig:
		return NewScrollConfigItem(1, &ScrollConfig{})
	case payloadImageConfig:
		return MountItem{Kind: k, ID: 1, Payload: &ImageConfig{}}
	case payloadModalConfig:
		return NewModalItem(1, &ModalConfig{})
	case payloadAlertConfig:
		return NewAlertItem(&AlertConfig{})
	case payloadShaderOptional:
		return NewShaderItem(1, &Shader{})
	case payloadGPUViewConfig:
		return NewGPUItem(1, &GPUViewConfig{})
	case payloadKeyBindingsOptional:
		return MountItem{Kind: k, Payload: []KeyBinding{{ID: 1}}}
	case payloadWindowCommand:
		return NewWindowItem(&WindowCommand{Action: WindowClose})
	case payloadMenuEntries, payloadMenuEntriesOptional:
		return MountItem{Kind: k, Payload: []MenuEntry{{Label: "Item"}}}
	case payloadTrayMenu:
		return NewTrayMenuItem(1, &TrayMenu{Tray: &TrayConfig{ID: 1}, Menu: []MenuEntry{{Label: "Open"}}})
	case payloadWebConfig:
		return NewWebItem(1, &WebConfig{})
	case payloadWebCommand:
		return NewWebLoadItem(1, &WebSource{Src: "https://example.com"})
	case payloadPictureInPictureConfig:
		return NewPictureInPictureItem(1, &PictureInPictureConfig{})
	case payloadVideoConfig:
		return NewVideoItem(1, &VideoConfig{})
	case payloadNativeConfig:
		return NewNativeItem(1, &NativeConfig{Component: "comp"})
	case payloadAnimationOps:
		return NewAnimationItem([]AnimationOp{{}})
	case payloadZoomRequest:
		return NewZoomToItem(1, &ZoomRequest{Scale: 1}, false)
	case payloadStickyCellsOptional:
		return NewStickyCellsItem(1, []StickyCell{{Cell: 1}})
	case payloadStatusBarConfig:
		return NewStatusBarItem(&StatusBarConfig{})
	case payloadScreenConfig:
		return NewScreenItem(1, &ScreenConfig{})
	case payloadPickRequest:
		return MountItem{Kind: k, Count: 1, Payload: &PickRequest{}}
	case payloadScanRequest:
		return NewScanCodeItem(1, &ScanRequest{})
	case payloadDiscoveryRequest:
		return NewDiscoveryItem(1, &DiscoveryRequest{})
	case payloadSensorRequest:
		return NewSensorItem(1, &SensorRequest{})
	case payloadSpeechRequest:
		return NewSpeechItem(1, &SpeechRequest{})
	case payloadAudioRequest:
		return NewAudioItem(1, &AudioRequest{})
	case payloadHapticPatternOptional:
		return NewHapticPatternItem(&HapticPattern{{Intensity: 0.5}})
	case payloadNowPlayingOptional:
		return NewNowPlayingItem(1, &NowPlayingUpdate{})
	case payloadAuthRequest:
		return NewAuthSessionItem(1, &AuthRequest{})
	case payloadWebCookiesRequest:
		return NewWebCookiesItem(1, &WebCookiesRequest{})
	case payloadAppleSignInRequest:
		return NewSignInWithAppleItem(1, &AppleSignInRequest{})
	case payloadSpeakRequest:
		return NewSpeakItem(1, &SpeakRequest{})
	case payloadPurchaseRequest:
		return NewPurchaseItem(1, &PurchaseRequest{})
	case payloadAgeRangeRequest:
		return NewAgeRangeItem(1, &AgeRangeRequest{Gates: []int{13}})
	case payloadNotification:
		return NewShowNotificationItem(1, &Notification{ID: "n1"})
	case payloadPermissionRequest:
		return NewPermissionItem(1, &PermissionRequest{})
	case payloadKeepAwake:
		return NewKeepAwakeItem(1, &KeepAwake{Reason: "busy"})
	case payloadTaskProgress:
		return NewTaskProgressItem(&TaskProgress{})
	case payloadFilesRequest:
		return NewPickFilesItem(1, &FilesRequest{})
	case payloadSaveRequest:
		return MountItem{Kind: k, Count: 1, Payload: &SaveRequest{}}
	case payloadDirectoriesRequest:
		return NewPickDirectoriesItem(1, &DirectoriesRequest{})
	case payloadSharedFile:
		return MountItem{Kind: k, Count: 1, Payload: &SharedFile{Path: "/tmp/a"}}
	case payloadQuickLookRequest:
		return NewQuickLookItem(&QuickLookRequest{Paths: []string{"/tmp/a"}})
	case payloadDragSessionConfig:
		return MountItem{Kind: k, Payload: &DragSessionConfig{SessionID: 1, Type: "app.tab"}}
	case payloadSystemGestureOptions:
		return NewSystemGesturesItem(&SystemGestureOptions{})
	case payloadShareRequest:
		return NewShareItem(1, &ShareRequest{})
	case payloadSurfaceConfig:
		return NewOpenSurfaceItem(&SurfaceConfig{ID: 2})
	case payloadTrayConfig:
		return NewTrayItem(&TrayConfig{ID: 1})
	case payloadUpdate:
		return NewUpdateCheckItem(1, false, &UpdateRequest{})
	case payloadRenderDrawingRequest:
		return NewRenderDrawingItem(1, &RenderDrawingRequest{})
	case payloadBytes:
		return NewSetClipboardImageItem([]byte{0x89, 0x50})
	case payloadClipboardItems:
		return NewSetClipboardItemsItem(1, []ClipboardItem{{}})
	case payloadStrings:
		return NewSetClipboardFilesItem(1, []string{"/tmp/a"})
	case payloadUint32Optional:
		return NewSavePreflightAnswerItem(1, 2, true, "")
	default:
		panic("unhandled payloadKind in validSampleFor")
	}
}

func TestValidateItemAllDeclaredKinds(t *testing.T) {
	for k := range itemKindNames {
		item := validSampleFor(k)
		if err := ValidateItem(item); err != nil {
			t.Errorf("ValidateItem(%s) = %v, want nil", k, err)
		}
		if item.Domain() == 0 || item.Domain() != k.Domain() {
			t.Errorf("%s: MountItem.Domain() = %v, ItemKind.Domain() = %v", k, item.Domain(), k.Domain())
		}
	}

	// Verify optional nil payloads (both untyped nil and typed nil where emitted by core).
	var nilShader *Shader
	var nilHaptic *HapticPattern
	var nilNowPlaying *NowPlayingUpdate
	var nilTransition *LayoutTransition
	var nilAddr *PageAddress
	optionalValid := []MountItem{
		{Kind: ItemFrame, ID: 1},
		{Kind: ItemFrame, ID: 1, Payload: nilTransition},
		{Kind: ItemHistory, Count: 2},
		{Kind: ItemHistory, Count: 2, Payload: nilAddr},
		{Kind: ItemShader, ID: 1},
		{Kind: ItemShader, ID: 1, Payload: nilShader},
		{Kind: ItemHapticPattern},
		{Kind: ItemHapticPattern, Payload: nilHaptic},
		{Kind: ItemNowPlaying, Count: 1},
		{Kind: ItemNowPlaying, Count: 1, Payload: nilNowPlaying},
		{Kind: ItemKeymap},
		{Kind: ItemKeymap, Payload: []KeyBinding(nil)},
		{Kind: ItemHotKeys},
		{Kind: ItemMenu},
		{Kind: ItemDockMenu},
		{Kind: ItemStickyCells, ID: 1},
		{Kind: ItemNativeCommand, ID: 1, Value: "activate"},
		NewSavePreflightAnswerItem(1, 0, true, ""),
		NewSavePreflightAnswerItem(1, 2, false, "denied"),
		{Kind: ItemCheckForUpdates, Count: 1},
		NewUpdatePreferenceItem(&UpdatePreference{}),
		{Kind: ItemWebCommand, ID: 1, WebCommand: WebReload},
		{Kind: ItemWebCommand, ID: 1, WebCommand: WebGoBack},
		{Kind: ItemWebCommand, ID: 1, WebCommand: WebGoForward},
		{Kind: ItemWebCommand, ID: 1, WebCommand: WebStopLoading},
		{Kind: ItemWebCommand, ID: 1, WebCommand: WebPostMessage, Value: "msg"},
		{Kind: ItemWebCommand, ID: 1, WebCommand: WebInjectJavaScript, Value: "1+1"},
		NewWebSendInputItem(1, &WebInput{Kind: WebInputClick}),
		NewWebSnapshotItem(1, 7, &WebSnapshot{FullPage: true}),
	}
	for i, it := range optionalValid {
		if err := ValidateItem(it); err != nil {
			t.Errorf("optionalValid[%d] (%s): ValidateItem = %v, want nil", i, it.Kind, err)
		}
	}
}

func TestValidateItemRejectsInvalid(t *testing.T) {
	type bogusPayload struct{}

	// 1. Unknown ItemKind.
	for _, k := range []ItemKind{0, 200, 255} {
		if err := ValidateItem(MountItem{Kind: k}); err == nil {
			t.Errorf("ValidateItem(ItemKind(%d)) = nil, want error", k)
		}
		if k.Domain() != 0 {
			t.Errorf("ItemKind(%d).Domain() = %v, want 0", k, k.Domain())
		}
	}

	// 2. Wrong Payload type on EVERY declared ItemKind except ItemNativeCommand (which allows any).
	for k := range itemKindNames {
		if k == ItemNativeCommand {
			continue
		}
		it := validSampleFor(k)
		it.Payload = bogusPayload{}
		if err := ValidateItem(it); err == nil {
			t.Errorf("ValidateItem(%s with bogusPayload) = nil, want error", k)
		}
	}

	// 3. Missing required Payload (untyped nil and typed nil) & cross-type mismatches.
	var nilInput *InputConfig
	var nilWindow *WindowCommand
	var nilUpdateReq *UpdateRequest
	var nilUpdatePref *UpdatePreference
	var nilWebSrc *WebSource
	var nilWebIn *WebInput
	var nilWebSnap *WebSnapshot

	invalidCases := []struct {
		name string
		item MountItem
	}{
		{"create invalid view kind 0", MountItem{Kind: ItemCreate, ID: 1, View: 0}},
		{"create invalid view kind 99", MountItem{Kind: ItemCreate, ID: 1, View: 99}},
		{"view style nil", MountItem{Kind: ItemViewStyle, ID: 1}},
		{"text nil", MountItem{Kind: ItemText, ID: 1}},
		{"view props nil", MountItem{Kind: ItemViewProps, ID: 1}},
		{"canvas drawing nil", MountItem{Kind: ItemCanvas, ID: 1}},
		{"unexpected ViewStyle on ItemInsert", MountItem{Kind: ItemInsert, ID: 1, ViewStyle: &DefaultViewStyle}},
		{"unexpected Text on ItemFrame", MountItem{Kind: ItemFrame, ID: 1, Text: &TextContent{}}},
		{"unexpected ViewProps on ItemFocus", MountItem{Kind: ItemFocus, ID: 1, ViewProps: &ZeroViewProps}},
		{"unexpected Drawing on ItemTitle", MountItem{Kind: ItemTitle, Drawing: &Drawing{}}},
		{"unexpected Drawing on ItemViewStyle", MountItem{Kind: ItemViewStyle, ID: 1, ViewStyle: &DefaultViewStyle, Drawing: &Drawing{}}},
		{"unexpected Payload on ItemFocus", MountItem{Kind: ItemFocus, ID: 1, Payload: &InputConfig{}}},
		{"unexpected Payload on ItemTitle", MountItem{Kind: ItemTitle, Value: "t", Payload: "extra"}},
		{"unexpected Payload on ItemSetClipboard", MountItem{Kind: ItemSetClipboard, Value: "x", Payload: []byte{1}}},
		{"missing required InputConfig", MountItem{Kind: ItemInput, ID: 1}},
		{"typed-nil InputConfig", MountItem{Kind: ItemInput, ID: 1, Payload: nilInput}},
		{"missing required WindowCommand", MountItem{Kind: ItemWindow}},
		{"typed-nil WindowCommand", MountItem{Kind: ItemWindow, Payload: nilWindow}},
		{"mismatched ScrollConfig on ItemInput", MountItem{Kind: ItemInput, ID: 1, Payload: &ScrollConfig{}}},
		{"mismatched InputConfig on ItemScrollConfig", MountItem{Kind: ItemScrollConfig, ID: 1, Payload: &InputConfig{}}},
		{"mismatched AlertConfig on ItemModal", MountItem{Kind: ItemModal, ID: 1, Payload: &AlertConfig{}}},
		{"tray menu nil tray", MountItem{Kind: ItemTrayMenu, Payload: &TrayMenu{Menu: []MenuEntry{{Label: "x"}}}}},
		{"popup menu untyped nil", MountItem{Kind: ItemPopupMenu}},
		{"animation untyped nil", MountItem{Kind: ItemAnimation}},
		{"clipboard image untyped nil", MountItem{Kind: ItemSetClipboardImage}},
		{"clipboard items untyped nil", MountItem{Kind: ItemSetClipboardItems}},
		{"clipboard files untyped nil", MountItem{Kind: ItemSetClipboardFiles}},
		{"update typed-nil request", MountItem{Kind: ItemCheckForUpdates, Payload: nilUpdateReq}},
		{"update typed-nil preference", MountItem{Kind: ItemCheckForUpdates, Payload: nilUpdatePref}},
		{"update wrong payload type", MountItem{Kind: ItemCheckForUpdates, Payload: &AlertConfig{}}},
		{"web command unknown", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: 0}},
		{"web reload unexpected payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebReload, Payload: &WebSource{}}},
		{"web load missing payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebLoad}},
		{"web load typed-nil payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebLoad, Payload: nilWebSrc}},
		{"web load wrong payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebLoad, Payload: &WebInput{}}},
		{"web send input missing payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebSendInput}},
		{"web send input typed-nil payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebSendInput, Payload: nilWebIn}},
		{"web snapshot missing payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebSnapshotPage}},
		{"web snapshot typed-nil payload", MountItem{Kind: ItemWebCommand, ID: 1, WebCommand: WebSnapshotPage, Payload: nilWebSnap}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateItem(tc.item); err == nil {
				t.Errorf("ValidateItem(%+v) = nil, want error", tc.item)
			}
		})
	}
}

func TestValidateBatchAndDomains(t *testing.T) {
	if err := ValidateBatch(nil); err != nil {
		t.Fatalf("ValidateBatch(nil) = %v, want nil", err)
	}
	if err := ValidateBatch(&MountBatch{}); err != nil {
		t.Fatalf("ValidateBatch(empty) = %v, want nil", err)
	}
	if (*MountBatch)(nil).HasDomain(DomainRender) {
		t.Fatal("nil batch reported HasDomain(DomainRender) = true")
	}

	b := &MountBatch{
		Root: 1,
		Items: []MountItem{
			{Kind: ItemCreate, ID: 1, View: KindView},
			NewViewStyleItem(1, &DefaultViewStyle),
			NewFrameItem(1, Bounds{Size: Size{Width: 100, Height: 40}}, nil),
			{Kind: ItemFocus, ID: 1},
			NewWindowItem(&WindowCommand{Action: WindowMinimize}),
		},
	}
	if err := ValidateBatch(b); err != nil {
		t.Fatalf("ValidateBatch(valid) = %v, want nil", err)
	}
	if !b.HasDomain(DomainRender) || !b.HasDomain(DomainInput) || !b.HasDomain(DomainSurface) {
		t.Fatal("HasDomain missed a present domain")
	}
	if b.HasDomain(DomainService) || b.HasDomain(0) {
		t.Fatal("HasDomain reported an absent or zero domain")
	}

	// Inject an invalid item at index 3 and confirm ValidateBatch reports the index.
	b.Items[3] = MountItem{Kind: ItemInput, ID: 1, Payload: &ScrollConfig{}}
	err := ValidateBatch(b)
	if err == nil {
		t.Fatal("ValidateBatch(invalid) = nil, want error")
	}
	if !strings.Contains(err.Error(), "mount batch item 3:") {
		t.Errorf("ValidateBatch error = %q, want item index 3", err)
	}
}

func TestProtocolVersions(t *testing.T) {
	for _, d := range []ProtocolDomain{DomainRender, DomainInput, DomainSurface, DomainService} {
		if v := CurrentProtocolVersions.Version(d); v == 0 {
			t.Errorf("CurrentProtocolVersions.Version(%s) = 0, want > 0", d)
		}
	}
	if v := CurrentProtocolVersions.Version(0); v != 0 {
		t.Errorf("CurrentProtocolVersions.Version(0) = %d, want 0", v)
	}
	if v := CurrentProtocolVersions.Version(99); v != 0 {
		t.Errorf("CurrentProtocolVersions.Version(99) = %d, want 0", v)
	}
}

func TestTypedConstructors(t *testing.T) {
	items := []MountItem{
		NewViewStyleItem(1, &DefaultViewStyle),
		NewTextItem(1, &TextContent{Text: "hello"}),
		NewViewPropsItem(1, &ZeroViewProps),
		NewCanvasItem(1, &Drawing{}),
		NewFrameItem(1, Bounds{}, nil),
		NewFrameItem(1, Bounds{}, &LayoutTransition{Curve: LayoutLinear}),
		NewInputItem(1, &InputConfig{}),
		NewScrollConfigItem(1, &ScrollConfig{}),
		NewImageItem(1, &ImageConfig{}),
		NewImageInfoItem(1, &ImageConfig{}),
		NewModalItem(1, &ModalConfig{}),
		NewAlertItem(&AlertConfig{}),
		NewWindowItem(&WindowCommand{Action: WindowDestroy}),
		NewStatusBarItem(&StatusBarConfig{}),
		NewScreenItem(1, &ScreenConfig{}),
		NewMenuItem(nil),
		NewMenuItem([]MenuEntry{{Label: "File"}}),
		NewDockMenuItem(nil),
		NewDockMenuItem([]MenuEntry{{Label: "New"}}),
		NewPopupMenuItem(1, Point{}, []MenuEntry{{Label: "Copy"}}),
		NewTrayItem(&TrayConfig{ID: 1}),
		NewTrayMenuItem(1, &TrayMenu{Tray: &TrayConfig{ID: 1}}),
		NewOpenSurfaceItem(&SurfaceConfig{ID: 2}),
		NewPageHeadItem(&PageHead{Title: "Page"}),
		NewHistoryItem(1, false, nil),
		NewHistoryItem(1, true, &PageAddress{URL: "/home"}),
		NewPictureInPictureItem(1, &PictureInPictureConfig{}),
		NewTaskProgressItem(&TaskProgress{}),
		NewWebItem(1, &WebConfig{}),
		NewWebLoadItem(1, &WebSource{Src: "https://example.com"}),
		NewWebSendInputItem(1, &WebInput{Kind: WebInputClick}),
		NewWebSnapshotItem(1, 1, &WebSnapshot{}),
		NewVideoItem(1, &VideoConfig{}),
		NewNativeItem(1, &NativeConfig{Component: "map"}),
		NewNativeCommandItem(1, "ping", nil),
		NewAnimationItem([]AnimationOp{}),
		NewZoomToItem(1, &ZoomRequest{Scale: 1.5}, true),
		NewStickyCellsItem(1, nil),
		NewShaderItem(1, nil),
		NewShaderItem(1, &Shader{}),
		NewGPUItem(1, &GPUViewConfig{}),
		NewRenderDrawingItem(1, &RenderDrawingRequest{}),
		NewKeymapItem(nil, false, false),
		NewHotKeysItem(nil),
		NewSystemGesturesItem(&SystemGestureOptions{}),
		NewPickImagesItem(1, &PickRequest{}),
		NewTakePhotoItem(1, &PickRequest{}),
		NewScanCodeItem(1, &ScanRequest{}),
		NewPickFilesItem(1, &FilesRequest{}),
		NewSaveFileItem(1, &SaveRequest{}),
		NewSavePreflightAnswerItem(1, 0, true, ""),
		NewSavePreflightAnswerItem(1, 2, false, "denied"),
		NewPickDirectoriesItem(1, &DirectoriesRequest{}),
		NewOpenFileItem(1, &SharedFile{Path: "/a"}),
		NewRevealFileItem(1, &SharedFile{Path: "/a"}),
		NewTrashFileItem(1, &SharedFile{Path: "/a"}),
		NewShareItem(1, &ShareRequest{}),
		NewInstallPackageItem(1, &SharedFile{Path: "/a.apk"}),
		NewQuickLookItem(&QuickLookRequest{Paths: []string{"/a"}}),
		NewDiscoveryItem(1, &DiscoveryRequest{}),
		NewSpeechItem(1, &SpeechRequest{}),
		NewSpeakItem(1, &SpeakRequest{}),
		NewAudioItem(1, &AudioRequest{}),
		NewSensorItem(1, &SensorRequest{}),
		NewAuthSessionItem(1, &AuthRequest{}),
		NewSignInWithAppleItem(1, &AppleSignInRequest{}),
		NewPurchaseItem(1, &PurchaseRequest{}),
		NewWebCookiesItem(1, &WebCookiesRequest{}),
		NewAgeRangeItem(1, &AgeRangeRequest{Gates: []int{13}}),
		NewShowNotificationItem(1, &Notification{ID: "1"}),
		NewPermissionItem(1, &PermissionRequest{}),
		NewKeepAwakeItem(1, &KeepAwake{Reason: "work"}),
		NewHapticPatternItem(nil),
		NewHapticPatternItem(&HapticPattern{{Intensity: 1}}),
		NewNowPlayingItem(1, nil),
		NewNowPlayingItem(2, &NowPlayingUpdate{}),
		NewUpdateCheckItem(1, true, nil),
		NewUpdateCheckItem(2, false, &UpdateRequest{}),
		NewUpdatePreferenceItem(&UpdatePreference{}),
		NewSetClipboardImageItem([]byte{1, 2, 3}),
		NewSetClipboardItemsItem(1, []ClipboardItem{{}}),
		NewSetClipboardFilesItem(1, []string{"/a"}),
	}
	if err := ValidateBatch(&MountBatch{Root: 1, Items: items}); err != nil {
		t.Fatalf("typed constructor batch failed ValidateBatch: %v", err)
	}
}

func makeBenchmarkBatch() *MountBatch {
	style := &DefaultViewStyle
	props := &ZeroViewProps
	text := &TextContent{Text: "Row"}
	scrollCfg := &ScrollConfig{}
	inputCfg := &InputConfig{}
	tr := &LayoutTransition{Curve: LayoutLinear}
	items := make([]MountItem, 0, 120)
	for i := range 20 {
		id := NodeID(i + 1)
		items = append(items,
			MountItem{Kind: ItemCreate, ID: id, View: KindView},
			NewViewStyleItem(id, style),
			NewViewPropsItem(id, props),
			NewFrameItem(id, Bounds{Size: Size{Width: 100, Height: 24}}, tr),
			NewTextItem(id, text),
			MountItem{Kind: ItemInsert, ID: id, Parent: 1},
		)
	}
	items[len(items)-2] = NewScrollConfigItem(1, scrollCfg)
	items[len(items)-1] = NewInputItem(2, inputCfg)
	return &MountBatch{Root: 1, Items: items}
}

func TestValidateBatchZeroAllocs(t *testing.T) {
	b := makeBenchmarkBatch()
	if err := ValidateBatch(b); err != nil {
		t.Fatalf("ValidateBatch failed: %v", err)
	}
	allocs := testing.AllocsPerRun(100, func() {
		if err := ValidateBatch(b); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("ValidateBatch allocated %.2f times/op, want 0", allocs)
	}
}

func BenchmarkValidateBatch(b *testing.B) {
	batch := makeBenchmarkBatch()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := ValidateBatch(batch); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMountBatchConstruction(b *testing.B) {
	style := &DefaultViewStyle
	props := &ZeroViewProps
	text := &TextContent{Text: "Row"}
	buf := make([]MountItem, 0, 120)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		buf = buf[:0]
		for i := range 20 {
			id := NodeID(i + 1)
			buf = append(buf,
				MountItem{Kind: ItemCreate, ID: id, View: KindView},
				NewViewStyleItem(id, style),
				NewViewPropsItem(id, props),
				NewFrameItem(id, Bounds{Size: Size{Width: 100, Height: 24}}, nil),
				NewTextItem(id, text),
				MountItem{Kind: ItemInsert, ID: id, Parent: 1},
			)
		}
		batch := MountBatch{Root: 1, Items: buf}
		if len(batch.Items) != 120 {
			b.Fatal("unexpected length")
		}
	}
}
