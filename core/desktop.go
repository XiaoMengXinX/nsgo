package core

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

var (
	// ErrFullScreenNotAllowed reports that the platform or browser refused a full-screen request, such as without user activation or inside an iframe without allow="fullscreen". It is the core's part of desktop.ErrFullScreenNotAllowed.
	ErrFullScreenNotAllowed = errors.New("full screen: not allowed")
	// ErrFullScreenUnsupported reports that full screen is unavailable on this platform or browser. It wraps errors.ErrUnsupported. It is the core's part of desktop.ErrFullScreenUnsupported.
	ErrFullScreenUnsupported = fmt.Errorf("full screen: %w", errors.ErrUnsupported)
	// ErrDragUnsupported reports that explicit desktop drag sessions are unavailable on this platform or surface. It wraps errors.ErrUnsupported. It is the core's part of desktop.ErrDragUnsupported.
	ErrDragUnsupported = fmt.Errorf("drag session: %w", errors.ErrUnsupported)
	// ErrDragInvalid reports invalid DragOptions passed to desktop.StartDrag (such as an empty Type). It is the core's part of desktop.ErrDragInvalid.
	ErrDragInvalid = errors.New("drag session: invalid options")
)

type screenErrorHandler struct {
	owner *Scope
	fn    func(error)
}

func screenRequestError(kind int, detail string, notAllowed, unsupported error) error {
	switch kind {
	case driver.ScreenErrorNotAllowed:
		if detail == "" {
			detail = notAllowed.Error()
		}
		return &Error{Code: CodeDenied, Message: detail, Err: notAllowed}
	case driver.ScreenErrorUnsupported:
		if detail == "" {
			detail = unsupported.Error()
		}
		return &Error{Code: CodeUnavailable, Message: detail, Err: unsupported}
	default:
		if detail == "" {
			detail = "request failed"
		}
		return errors.New(detail)
	}
}

// Desktop windows with the platform's native chrome and their menus: the
// core's part of package desktop, which apps use. Platforms without
// desktop windows ignore all of it.

func (cx *Scope) window(c driver.WindowCommand) {
	if t := cx.tree(); t != nil {
		t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemWindow, Payload: &c})
		t.changed = true
	}
}

// emitWindowBackground sends WindowSetBackground when the color along the top of the window's content changed, which a default title bar blends with. Platforms without desktop windows ignore it.
func (t *Tree) emitWindowBackground() {
	if c := t.view.topBackground(); c != t.topBackground {
		t.topBackground = c
		t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemWindow, Payload: &driver.WindowCommand{Action: driver.WindowSetBackground, Color: c}})
	}
}

// topBackground returns the opaque color that n, as the platform was last sent it, shows along its whole top edge: its own background when that is a solid opaque color, else that of the topmost child that spans the edge (skipping hoisted overlays and modals, and transparent pass-through siblings), or 0 when none does or something between, such as an opacity, a transform, a gradient or a material, changes what shows.
func (n *node) topBackground() Color {
	c, _ := n.topBackgroundAt(64)
	return c
}

// topBackgroundAt walks n's top edge up to depth levels deep, returning the opaque color showing along n's whole top edge and whether n covers or alters that edge so siblings behind n cannot show cleanly through.
func (n *node) topBackgroundAt(depth int) (Color, bool) {
	if depth <= 0 {
		return 0, true
	}
	vs := n.sent.viewStyle
	if vs.Hidden || vs.Opacity <= 0 {
		return 0, false
	}
	width := n.sent.frame.Size.Width
	if width <= 0 || n.sent.frame.Size.Height <= 0 {
		return 0, false
	}
	if vs.Opacity < 1 || vs.Transform != (driver.Transform{}) || vs.Material != 0 || vs.Glass != 0 ||
		vs.Effects != nil && (len(vs.Effects.Gradients) > 0 || len(vs.Effects.Filters) > 0 || len(vs.Effects.BackdropFilters) > 0) {
		return 0, true
	}
	if vs.Background&0xff == 0xff {
		return vs.Background, true
	}
	for _, c := range slices.Backward(n.sent.children) {
		if c.deleted || c.sent.viewStyle.Hidden {
			continue
		}
		if c.hoist != nil && (c.hoist.overlay != nil || c.hoist.modal != nil) {
			continue
		}
		f := c.sent.frame
		if f.Origin.X <= 0 && f.Origin.Y <= 0 && f.Origin.X+f.Size.Width >= width && f.Origin.Y+f.Size.Height > 0 {
			if col, stops := c.topBackgroundAt(depth - 1); stops {
				return col, true
			}
		}
	}
	if vs.Background&0xff != 0 {
		return 0, true
	}
	if n.kind != driver.KindView && n.kind != driver.KindScroll && n.kind != driver.KindText {
		return 0, true
	}
	return 0, false
}

// SetTitleBar is the core's part of desktop.SetTitleBar, which apps use.
func (cx *Scope) SetTitleBar(style TitleBarStyle, height Points) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetTitleBar, TitleBar: style, Height: titleBarHeight(height)})
}

// titleBarHeight keeps an app's title bar height within what the platforms center their controls in: 0, the platform's, to 200 points.
func titleBarHeight(height Points) Points { return min(max(height, 0), 200) }

// MinimizeWindow is the core's part of desktop.MinimizeWindow, which apps use.
func (cx *Scope) MinimizeWindow() { cx.window(driver.WindowCommand{Action: driver.WindowMinimize}) }

// ToggleMaximize is the core's part of desktop.ToggleMaximize, which apps use.
func (cx *Scope) ToggleMaximize() {
	cx.window(driver.WindowCommand{Action: driver.WindowToggleMaximize})
}

// SetMaximized is the core's part of desktop.SetMaximized, which apps use.
func (cx *Scope) SetMaximized(on bool) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetMaximized, On: on})
}

// ToggleFullScreen is the core's part of desktop.ToggleFullScreen, which apps use.
func (cx *Scope) ToggleFullScreen() {
	cx.window(driver.WindowCommand{Action: driver.WindowToggleFullScreen})
}

// SetFullScreen is the core's part of desktop.SetFullScreen, which apps use.
func (cx *Scope) SetFullScreen(on bool, displayID ...string) {
	c := driver.WindowCommand{Action: driver.WindowSetFullScreen, On: on}
	if on && len(displayID) != 0 {
		c.DisplayID = displayID[0]
	}
	cx.window(c)
}

// OnFullScreenError is the core's part of desktop.OnFullScreenError, which apps use.
func (cx *Scope) OnFullScreenError(fn func(error)) {
	if fn == nil {
		return
	}
	t := cx.tree()
	owner := cx.current()
	if t == nil || owner.Disposed() {
		return
	}
	h := &screenErrorHandler{owner: owner, fn: fn}
	t.fullScreenErrors = append(t.fullScreenErrors, h)
	owner.addCleanup(func() {
		t.fullScreenErrors = slices.DeleteFunc(t.fullScreenErrors, func(o *screenErrorHandler) bool { return o == h })
	})
}

// CloseWindow is the core's part of desktop.CloseWindow, which apps use.
func (cx *Scope) CloseWindow() { cx.window(driver.WindowCommand{Action: driver.WindowClose}) }

// SetWindowFrame is the core's part of desktop.SetWindowFrame, which apps use.
func (cx *Scope) SetWindowFrame(f WindowFrame) {
	f.Width, f.Height = max(f.Width, 0), max(f.Height, 0)
	if w := cx.CurrentWindow(); w != nil && w.edgeDocked {
		if f.Width == 0 && f.Height == 0 {
			return
		}
		size := cx.Env().Window()
		if f.Width == 0 {
			f.Width = size.Width
		}
		if f.Height == 0 {
			f.Height = size.Height
		}
		cx.window(driver.WindowCommand{Action: driver.WindowFitSize, Frame: WindowFrame{Width: f.Width, Height: f.Height, Animated: f.Animated}})
		return
	} else if w != nil && w.kind == driver.SurfacePanel && f.Move {
		w.anchorBounds, w.placement = Bounds{}, driver.WindowPlaceDefault
	}
	cx.window(driver.WindowCommand{Action: driver.WindowSetFrame, Frame: f})
}

// SetWindowLevel is the core's part of desktop.SetWindowLevel, which apps use.
func (cx *Scope) SetWindowLevel(level WindowLevel) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetLevel, Level: level})
}

// SetWindowWorkspaces is the core's part of desktop.SetWindowWorkspaces, which apps use.
func (cx *Scope) SetWindowWorkspaces(w WindowWorkspaces) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetWorkspaces, Workspaces: w})
}

// SetWindowPointerEvents is the core's part of desktop.SetWindowPointerEvents, which apps use.
func (cx *Scope) SetWindowPointerEvents(p WindowPointerEvents) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetPointerEvents, PointerEvents: cx.windowPointer(p)})
}

// windowPointer is p as code using cx may set it: a window that lets the pointer through to other apps, as an overlay does, takes AccessOverlay, as NSH's windows capability's overlay grants it; without it the window takes the pointer.
func (cx *Scope) windowPointer(p WindowPointerEvents) WindowPointerEvents {
	if p == WindowPointerAuto || p > WindowPointerPainted || cx.denied(serviceOverlay, "pointerEvents") {
		return WindowPointerAuto
	}
	return p
}

// SetWindowConstraints is the core's part of desktop.SetWindowConstraints, which apps use.
func (cx *Scope) SetWindowConstraints(c WindowConstraints) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetConstraints, Constraints: c.Normalized()})
}

// OrderFront is the core's part of desktop.OrderFront, which apps use.
func (cx *Scope) OrderFront() {
	c := driver.WindowCommand{Action: driver.WindowOrderFront}
	if t := cx.tree(); t != nil && t.window != nil && t.window.kind == driver.SurfacePanel {
		c.BlurTray = cx.rt.clickingTray
	}
	cx.window(c)
}

// CursorPoint is the core's part of desktop.CursorPoint, which apps use
// to read the pointer in desktop screen coordinates.
func (cx *Scope) CursorPoint(done func(Point, bool)) {
	if done == nil {
		return
	}
	t := cx.rt.tree
	if t != nil && !t.reported.Simulated && !cx.denied(serviceCursorPoint, "") {
		switch t.reported.OS {
		case OSMacOS, OSWindows, OSLinux:
			t.request(cx, driver.MountItem{Kind: driver.ItemCursorPoint}, func(ev driver.Event) {
				done(ev.Point, ev.Finished)
			})
			return
		}
	}
	done(Point{}, false)
}

// IdleTime is the core's part of desktop.IdleTime, which apps use: it calls done once with the time since the user's last input in any app, false where the platform gives none (CanReadIdleTime) or the current owner's Access refuses AccessIdleTime.
func (cx *Scope) IdleTime(done func(time.Duration, bool)) {
	if done == nil {
		return
	}
	t := cx.rt.tree
	if t != nil && Untracked(cx, cx.Env().canReadIdleTime.Get) && !cx.denied(serviceIdleTime, "") {
		t.request(cx, driver.MountItem{Kind: driver.ItemIdleTime}, func(ev driver.Event) {
			done(max(ev.Duration, 0), ev.Finished)
		})
		return
	}
	done(0, false)
}

// CanReadIdleTime is the core's part of desktop.CanReadIdleTime, which apps use: whether IdleTime answers, read tracked, false where the platform gives no idle time or the current owner's Access refuses AccessIdleTime. Asking logs no refusal.
func (cx *Scope) CanReadIdleTime() bool {
	if cx.gate(serviceIdleTime, "") != nil {
		return false
	}
	return cx.Env().canReadIdleTime.Get()
}

// PointerEventKind is the core's part of desktop.PointerEventKind: what
// happened to the pointer outside the app's windows.
type PointerEventKind uint8

const (
	// PointerMove is the core's part of desktop.PointerMove.
	PointerMove PointerEventKind = iota + 1
	// PointerDown is the core's part of desktop.PointerDown.
	PointerDown
	// PointerUp is the core's part of desktop.PointerUp.
	PointerUp
	// PointerDrag is the core's part of desktop.PointerDrag.
	PointerDrag
	// PointerScroll is the core's part of desktop.PointerScroll.
	PointerScroll
)

// String names the pointer event kind for logs and diagnostics.
func (k PointerEventKind) String() string {
	return driver.PointerEventKind(k).String()
}

// PointerEvent is the core's part of desktop.PointerEvent: one global pointer
// event observed outside the app's windows. Point is in desktop screen points,
// Delta is the scroll delta for PointerScroll and zero otherwise, and Time is
// monotonic in the platform's event clock.
type PointerEvent struct {
	Kind   PointerEventKind
	Button MouseButton
	Clicks int
	Point  Point
	Delta  Point
	Time   time.Duration
}

func pointerEventFromDriver(ev driver.PointerEvent) PointerEvent {
	return PointerEvent{
		Kind:   PointerEventKind(ev.Kind),
		Button: ev.Button,
		Clicks: ev.Clicks,
		Point:  ev.Point,
		Delta:  ev.Delta,
		Time:   ev.Time,
	}
}

type pointerWatcher struct {
	owner   *Scope
	fn      func(PointerEvent)
	stopped bool
}

// CanWatchPointer is the core's part of desktop.CanWatchPointer, which apps use: whether WatchPointer observes global pointer events across other apps, read tracked, false where the platform does not allow it (such as Wayland, phones and the web) or the current owner's Access refuses AccessWatchPointer. Asking logs no refusal.
func (cx *Scope) CanWatchPointer() bool {
	if cx.gate(serviceWatchPointer, "") != nil {
		return false
	}
	return cx.Env().canWatchPointer.Get()
}

// WatchPointer is the core's part of desktop.WatchPointer, which apps use: fn hears global pointer events outside the app's windows until stop runs or the current owner is disposed. All active observers share one platform hook. Where CanWatchPointer is false or Access refuses AccessWatchPointer, WatchPointer installs no hook and returns a no-op stop function.
func (cx *Scope) WatchPointer(fn func(PointerEvent)) (stop func()) {
	rt := cx.rt
	rt.check()
	if fn == nil || cx.denied(serviceWatchPointer, "") {
		return func() {}
	}
	t := rt.tree
	if t == nil || !Untracked(cx, cx.Env().canWatchPointer.Get) {
		return func() {}
	}
	w := &pointerWatcher{owner: cx.current(), fn: fn}
	rt.pointerWatchers = append(rt.pointerWatchers, w)
	rt.syncPointerWatch()
	remove := func() {
		if w.stopped {
			return
		}
		w.stopped = true
		rt.pointerWatchers = slices.DeleteFunc(rt.pointerWatchers, func(o *pointerWatcher) bool { return o == w })
		if !rt.root.Disposed() {
			rt.syncPointerWatch()
		}
	}
	w.owner.addCleanup(remove)
	return func() {
		rt.check()
		remove()
	}
}

func (rt *runtime) syncPointerWatch() {
	want := len(rt.pointerWatchers) > 0
	if want == rt.pointerWatchOn {
		return
	}
	rt.pointerWatchOn = want
	t := rt.tree
	if t == nil {
		return
	}
	// If an opposite uncommitted toggle is queued in this batch, cancel it instead of sending both.
	if i := slices.IndexFunc(t.commands, func(it driver.MountItem) bool {
		return it.Kind == driver.ItemWatchPointer && it.On != want
	}); i >= 0 {
		t.commands = slices.Delete(t.commands, i, i+1)
		return
	}
	t.commands = slices.DeleteFunc(t.commands, func(it driver.MountItem) bool { return it.Kind == driver.ItemWatchPointer })
	t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemWatchPointer, On: want})
	t.changed = true
}

func (rt *runtime) pointerEvent(ev PointerEvent) {
	if len(rt.pointerWatchers) == 0 || rt.tree == nil {
		return
	}
	for _, w := range slices.Clone(rt.pointerWatchers) {
		if !w.stopped && !w.owner.Disposed() {
			rt.tree.within(w.owner, func() { w.fn(ev) })
		}
	}
}

// DragSession owns an in-progress desktop value drag started with
// desktop.StartDrag. Its lifecycle is independent of any view: OnEnd fires
// exactly once even if the view or window that started the drag is removed
// during drop. It is the core's part of desktop.DragSession.
type DragSession struct {
	rt         *runtime
	tree       *Tree
	owner      *Scope
	id         DragSessionID
	typ        string
	data       []byte
	value      any
	actions    DragActions
	onEnd      func(DragResult)
	cancelling bool
	ended      bool
}

// ID returns the session's unique in-process identifier.
func (s *DragSession) ID() DragSessionID {
	if s == nil {
		return 0
	}
	return s.id
}

// Cancel cancels the drag session if it is still active. Calling Cancel on a
// nil or already-ended session is a no-op.
func (s *DragSession) Cancel() {
	if s == nil {
		return
	}
	s.rt.check()
	if s.ended || s.cancelling {
		return
	}
	s.cancelling = true
	t := s.tree
	if t == nil || t.closed {
		t = s.rt.tree
	}
	if t != nil && !t.closed {
		t.commands = append(t.commands, driver.MountItem{
			Kind:    driver.ItemCancelDrag,
			Payload: &driver.DragSessionConfig{SessionID: uint64(s.id)},
		})
		t.changed = true
	}
}

// CanStartDrag is the core's part of desktop.CanStartDrag, which apps use:
// whether StartDrag can start an explicit native desktop value drag on cx's
// surface, read tracked.
func (cx *Scope) CanStartDrag() bool {
	t := cx.tree()
	if t == nil || t.closed || (t.rt.windows != nil && t.id == 0) {
		return false
	}
	return cx.Env().CanStartDrag()
}

// StartDrag is the core's part of desktop.StartDrag, which apps use: begins an
// explicit native desktop value drag session on cx's window surface and returns
// the DragSession owning its completion lifecycle.
func (cx *Scope) StartDrag(opts DragOptions) (*DragSession, error) {
	rt := cx.rt
	rt.check()
	if opts.Type == "" {
		return nil, ErrDragInvalid
	}
	t := cx.tree()
	if t == nil || t.closed || (t.rt.windows != nil && t.id == 0) || !Untracked(cx, cx.Env().CanStartDrag) {
		return nil, ErrDragUnsupported
	}
	owner := cx.current()
	img := cloneImageSource(opts.Image)
	if len(img.Data) > 0 {
		img.Data = bytes.Clone(img.Data)
	}
	if img.Pixels != nil {
		b := img.Pixels.Bounds()
		if !b.Empty() {
			cp := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			for y := range b.Dy() {
				srcOff := img.Pixels.PixOffset(b.Min.X, b.Min.Y+y)
				dstOff := cp.PixOffset(0, y)
				copy(cp.Pix[dstOff:dstOff+b.Dx()*4], img.Pixels.Pix[srcOff:srcOff+b.Dx()*4])
			}
			img.Pixels = cp
		} else {
			img.Pixels = nil
		}
	}
	if rt.restricted && owner != nil {
		img = t.pickScale(img)
		t.refuseImageOwner(owner, &img)
	}

	rt.nextDragSession++
	id := DragSessionID(rt.nextDragSession)
	actions := driver.EffectiveDragActions(driver.DragActions(opts.Actions))
	data := bytes.Clone(opts.Data)

	sess := &DragSession{
		rt:      rt,
		tree:    t,
		owner:   owner,
		id:      id,
		typ:     opts.Type,
		data:    data,
		value:   opts.Value,
		actions: DragActions(actions),
		onEnd:   opts.OnEnd,
	}
	if rt.dragSessions == nil {
		rt.dragSessions = make(map[DragSessionID]*DragSession)
	}
	rt.dragSessions[id] = sess

	t.commands = append(t.commands, driver.MountItem{
		Kind: driver.ItemStartDrag,
		Payload: &driver.DragSessionConfig{
			SessionID: uint64(id),
			Type:      opts.Type,
			Data:      data,
			Actions:   actions,
			Image:     img,
			Hotspot:   opts.Hotspot,
		},
	})
	t.changed = true
	return sess, nil
}

func (rt *runtime) dragSessionEnd(end driver.DragSessionEnd) {
	id := DragSessionID(end.SessionID)
	sess := rt.dragSessions[id]
	if sess == nil || sess.ended {
		return
	}
	sess.ended = true
	delete(rt.dragSessions, id)
	if sess.tree != nil && !sess.tree.closed {
		// The native drag took the primary button release; clear held-button
		// state silently without synthesizing OnMouseUp on any view.
		sess.tree.holdMouseButton(driver.MouseButtonLeft, false)
	}
	if sess.onEnd == nil {
		return
	}
	onEnd := sess.onEnd
	sess.onEnd = nil
	res := DragResult{
		Operation: DragOperation(end.Operation),
		Reason:    DragEndReason(end.Reason),
	}
	o := sess.owner
	for o != nil && o.Disposed() {
		o = o.parent
	}
	if o == nil || o.Disposed() {
		o = rt.root
	}
	if o != nil && !o.Disposed() {
		rt.run(o, func() { onEnd(res) })
	}
}

// FrontmostApp is the core's part of desktop.FrontmostApp, which apps use: the application in front, read tracked, zero where the platform does not follow it (CanReadFrontmostApp) or the current owner's Access refuses AccessFrontmostApp.
func (cx *Scope) FrontmostApp() FrontmostAppInfo {
	if cx.denied(serviceFrontmostApp, "") {
		return FrontmostAppInfo{}
	}
	if env := cx.Env(); env.canReadFrontmost.Get() {
		env.resolve(driver.EnvLazyFrontmost)
		return env.frontmost.Get()
	}
	return FrontmostAppInfo{}
}

// CanReadFrontmostApp is the core's part of desktop.CanReadFrontmostApp, which apps use: whether FrontmostApp follows the application in front, read tracked, false where the platform does not or the current owner's Access refuses AccessFrontmostApp. Asking logs no refusal.
func (cx *Scope) CanReadFrontmostApp() bool {
	if cx.gate(serviceFrontmostApp, "") != nil {
		return false
	}
	return cx.Env().canReadFrontmost.Get()
}

// SetMenuBar is the core's part of desktop.SetMenuBar, which apps use.
func (cx *Scope) SetMenuBar(mode MenuBarMode) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetMenuBar, MenuBar: mode})
}

// SetWindowControls is the core's part of desktop.SetWindowControls, which apps use.
func (cx *Scope) SetWindowControls(c WindowControls) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetControls, Controls: c})
}

// SetWindowMaterial is the core's part of desktop.SetWindowMaterial, which apps use.
func (cx *Scope) SetWindowMaterial(m WindowMaterial) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetMaterial, Material: m})
}

// SetWindowTransparent is the core's part of desktop.SetWindowTransparent, which apps use.
func (cx *Scope) SetWindowTransparent(on bool) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetTransparent, On: on})
}

// SetWindowShadow is the core's part of desktop.SetWindowShadow, which apps use.
func (cx *Scope) SetWindowShadow(on bool) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetShadow, On: on})
}

// SetSkipTaskbar is the core's part of desktop.SetSkipTaskbar, which apps use.
func (cx *Scope) SetSkipTaskbar(on bool) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetSkipTaskbar, On: on})
}

// SetWindowExcludedFromCapture is the core's part of desktop.SetWindowExcludedFromCapture, which apps use.
func (cx *Scope) SetWindowExcludedFromCapture(on bool) {
	cx.window(driver.WindowCommand{Action: driver.WindowSetExcludedFromCapture, On: on})
}

// MenuItem is one item of a menu: an action, a submenu when it has
// Items, or a line between groups when Separator. Apps name it
// desktop.MenuItem.
type MenuItem struct {
	Label string
	// Icon is an optional icon shown beside the item in native menus on macOS, Windows and Linux.
	Icon MenuIcon
	// Shortcut is in OnKey's form, such as "mod+n".
	Shortcut  string
	Role      MenuRole
	Disabled  bool
	Checkable bool
	Checked   bool
	// Radio makes the item checkable and shows it as one of a group of choices, a radio on Windows and Linux; the app still says which item is Checked.
	Radio     bool
	Separator bool
	Items     []MenuItem
	// When says whether the shortcut chooses the item while a text input
	// or a web view has the keyboard focus.
	When MenuWhen
	// OnSelect runs when the item is chosen, by a click or its shortcut. An editing Role (MenuUndo through MenuSelectAll, MenuPasteAndMatchStyle and MenuDelete) goes to the focused field or web view first, and Copy and Select All to selected text, so OnSelect runs when none of them takes it: Select All selecting the app's own items, as Finder's does. For every other Role, OnSelect replaces the standard role action, so an item with MenuQuit or MenuMinimize and OnSelect runs the callback without quitting or minimizing.
	OnSelect func()
}

// MenuWhen says when a menu item's shortcut chooses it while a text
// input or a web view has the keyboard focus.
type MenuWhen uint8

const (
	// MenuAlways chooses it there too.
	MenuAlways MenuWhen = iota
	// MenuAuto leaves the input the keys it uses itself (EditsText).
	MenuAuto
	// MenuNotEditing never chooses it there.
	MenuNotEditing
)

type menuAction struct {
	owner *Scope
	fn    func()
}

// SetApplicationMenu is the core's part of desktop.SetApplicationMenu, which apps use.
func (cx *Scope) SetApplicationMenu(items []MenuItem) {
	t := cx.tree()
	if t == nil {
		return
	}
	t.menuGen++
	gen := t.menuGen
	t.menuActions = map[uint32]menuAction{}
	owner := cx.current()
	var entries []driver.MenuEntry
	if items != nil {
		entries = t.menuEntries(items, owner, t.menuActions)
		owner.addCleanup(func() {
			if t.menuGen == gen {
				t.menuActions, t.menu = nil, nil
				t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemMenu})
				t.menuSent()
			}
		})
	}
	// Bindings that yield to the menu (KeyOptions.YieldsToMenu) come and go with its shortcuts.
	t.menu = entries
	t.menuSent()
	// It replaces a menu not sent yet, such as the default one the
	// cleanup of the effect setting it again asked for, which would show
	// for a moment.
	t.commands = slices.DeleteFunc(t.commands, func(it driver.MountItem) bool { return it.Kind == driver.ItemMenu })
	t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemMenu, Payload: entries})
	t.changed = true
}

// keepShownMenu leaves out of the commit an application menu the
// platform already shows: an effect that sets the menu again for a change
// the menu doesn't show sends the same items under new IDs, which a
// platform would rebuild its menu bar for. The new items' actions take the
// shown items' IDs instead.
func (t *Tree) keepShownMenu() {
	last := -1
	for i, it := range t.commands {
		if it.Kind == driver.ItemMenu {
			last = i
		}
	}
	if last < 0 {
		return
	}
	next := t.commands[last].Menu()
	if t.menuShown != nil && next != nil && t.rt.menuShown == t && t.rt.menuBar == t && sameMenu(t.menuShown, next) {
		actions := make(map[uint32]menuAction, len(t.menuActions))
		moveMenuActions(t.menuShown, next, t.menuActions, actions)
		t.menuActions, t.menu = actions, t.menuShown
		t.commands = slices.DeleteFunc(t.commands, func(it driver.MountItem) bool { return it.Kind == driver.ItemMenu })
		return
	}
	t.menuShown = next
	t.rt.menuShown = t
}

// sameMenu reports whether menus a and b show the same items, whatever
// IDs their actions have.
func sameMenu(a, b []driver.MenuEntry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := &a[i], &b[i]
		if (x.ID == 0) != (y.ID == 0) || x.Label != y.Label || x.Shortcut != y.Shortcut || x.Role != y.Role ||
			x.Disabled != y.Disabled || x.Checkable != y.Checkable || x.Checked != y.Checked || x.Radio != y.Radio ||
			x.Separator != y.Separator || x.NotInText != y.NotInText || !x.Icon.Equal(y.Icon) || !sameMenu(x.Items, y.Items) {
			return false
		}
	}
	return true
}

// moveMenuActions files the actions that from holds under next's IDs in
// to under shown's IDs: shown and next show the same items.
func moveMenuActions(shown, next []driver.MenuEntry, from, to map[uint32]menuAction) {
	for i := range next {
		if id := next[i].ID; id != 0 {
			to[shown[i].ID] = from[id]
		}
		moveMenuActions(shown[i].Items, next[i].Items, from, to)
	}
}

// menuSent follows the application menu the tree sent: bindings that yield to the menu (KeyOptions.YieldsToMenu) come and go with its shortcuts, in every surface on macOS, whose one menu bar shows the menu a surface sent last.
func (t *Tree) menuSent() {
	t.rt.menuOrder++
	t.menuOrder = t.rt.menuOrder
	t.rt.menuBar = t
	t.keysChanged = true
	t.changed = true
	if t.root.Env().hostUntracked() != OSMacOS {
		return
	}
	for _, o := range append([]*Tree{t.rt.tree}, t.rt.surfaces...) {
		if o != nil && !o.closed {
			o.keysChanged = true
			o.changed = true
		}
	}
}

// menuClosed restores the last menu sent by a surface that is still open. Closing the current menu owner must also make every tree recompute keys that yield to the menu, as menuSent does.
func (t *Tree) menuClosed() {
	if t.rt.menuBar != t {
		return
	}
	var bar *Tree
	for _, o := range append([]*Tree{t.rt.tree}, t.rt.surfaces...) {
		if o != nil && !o.closed && (bar == nil || o.menuOrder > bar.menuOrder) {
			bar = o
		}
	}
	t.rt.menuBar = bar
	for _, o := range append([]*Tree{t.rt.tree}, t.rt.surfaces...) {
		if o != nil && !o.closed {
			o.keysChanged = true
			o.changed = true
		}
	}
}

// dockMenu is the app icon's menu (SetDockMenu). It belongs to the app rather than a surface, as the platform has one, so it is the one a surface set last, and its tasks, named by their labels, reach it from any surface.
type dockMenu struct {
	tree    *Tree
	gen     uint32
	entries []driver.MenuEntry
	// actions are nil while no menu is set.
	actions map[uint32]menuAction
	// pending are the labels of tasks chosen before the app set a menu, as the one a Windows Jump List started the app with; set is whether it has set one.
	pending []string
	set     bool
}

// SetDockMenu is the core's part of desktop.SetDockMenu, which apps use. The menu belongs to the current owner, and replaces the one any surface set before.
func (cx *Scope) SetDockMenu(items []MenuItem) {
	t := cx.tree()
	if t == nil {
		return
	}
	d := &cx.rt.dock
	// The engine commits the app surface before its windows, regardless of which scope set the menu last. Drop an earlier surface's pending menu before changing ownership, so it cannot mount after the replacement.
	if previous := d.tree; previous != nil && previous != t {
		previous.commands = slices.DeleteFunc(previous.commands, func(it driver.MountItem) bool { return it.Kind == driver.ItemDockMenu })
	}
	d.gen++
	gen := d.gen
	d.tree, d.entries, d.actions = t, nil, nil
	owner := cx.current()
	if items != nil {
		d.set = true
		d.actions = map[uint32]menuAction{}
		d.entries = t.menuEntries(items, owner, d.actions)
		owner.addCleanup(func() {
			if d.gen == gen {
				d.entries, d.actions = nil, nil
				t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemDockMenu})
				t.changed = true
			}
		})
	}
	// It replaces a menu not sent yet, as SetApplicationMenu's does.
	t.commands = slices.DeleteFunc(t.commands, func(it driver.MountItem) bool { return it.Kind == driver.ItemDockMenu })
	t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemDockMenu, Payload: d.entries})
	t.changed = true
	if pending := d.pending; d.actions != nil && len(pending) > 0 {
		d.pending = nil
		// Not while the caller builds its menu: the item may well change what it lists.
		owner.Post(func() {
			for _, label := range pending {
				t.chooseDockTask(label)
			}
		})
	}
}

// AddRecentFile is the core's part of desktop.AddRecentFile, which apps use. A relative path is taken from the working directory.
func (cx *Scope) AddRecentFile(path string) {
	t := cx.tree()
	if t == nil || path == "" {
		return
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemRecentFile, Value: path})
	t.changed = true
}

// ClearRecentFiles is the core's part of desktop.ClearRecentFiles, which apps use.
func (cx *Scope) ClearRecentFiles() {
	if t := cx.tree(); t != nil {
		t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemRecentFile, On: true})
		t.changed = true
	}
}

// popupMenu is the context menu PopupMenu shows: one at a time.
type popupMenu struct {
	id      uint32
	actions map[uint32]menuAction
	owner   *Scope
	closed  func()
}

// PopupMenu is the core's part of desktop.PopupMenu, which apps use. A confined owner shows one only as Scope.Confine allows, else closed runs at once.
func (cx *Scope) PopupMenu(items []MenuItem, at Point, closed func()) {
	t := cx.tree()
	if t == nil {
		return
	}
	owner := cx.current()
	if os := cx.Env().hostUntracked(); os != OSMacOS && os != OSWindows && os != OSLinux ||
		!t.confinedMay(owner, refusedPresent, askedToPresent) {
		if closed != nil {
			t.within(owner, closed)
		}
		return
	}
	t.popupClosed(t.popup.id, false)
	t.alertID++
	// The menu before it can no longer report a choice.
	t.popup = popupMenu{id: t.alertID, actions: map[uint32]menuAction{}, owner: owner, closed: closed}
	entries := t.menuEntries(items, owner, t.popup.actions)
	t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemPopupMenu, Payload: entries, Point: at,
		Count: t.popup.id})
	t.changed = true
}

// popupClosed runs the closed callback of context menu id once it closed: by the user when the platform reports it, else as another menu replaces it. Its items stay choosable until another menu replaces it, so a platform may report the item chosen after the menu closed.
func (t *Tree) popupClosed(id uint32, user bool) {
	p := t.popup
	if id == 0 || p.id != id {
		return
	}
	t.popup.id, t.popup.closed = 0, nil
	if p.closed != nil {
		owner := p.owner
		if owner.Disposed() {
			owner = t.root
		}
		if user {
			// The user closed it, choosing or not (mayMoveFocus); a menu replacing it is not the user's input on its owner's views.
			t.activated = owner
		}
		t.within(owner, p.closed)
	}
}

func (t *Tree) menuEntries(items []MenuItem, owner *Scope, actions map[uint32]menuAction) []driver.MenuEntry {
	out := make([]driver.MenuEntry, 0, len(items))
	for _, it := range items {
		icon := it.Icon.Clone()
		if !icon.Empty() {
			enableService(t, driver.MenuIconEnabler.EnableMenuIcons)
		}
		if !icon.Source.Empty() {
			icon.Source = t.pickScale(icon.Source)
			t.refuseImageOwner(owner, &icon.Source)
		}
		e := driver.MenuEntry{Label: it.Label, Icon: icon, Shortcut: it.Shortcut, Role: it.Role, Disabled: it.Disabled,
			Checkable: it.Checkable || it.Checked || it.Radio, Checked: it.Checked, Radio: it.Radio, Separator: it.Separator}
		if e.Label == "" {
			e.Label = it.Role.Label()
		}
		if e.Shortcut != "" {
			e.Shortcut = driver.NormalizeKey(e.Shortcut)
		}
		shortcut := e.Shortcut
		if shortcut == "" && it.Role != MenuRoleNone {
			shortcut = driver.NormalizeKey(it.Role.Shortcut(false))
		}
		e.NotInText = it.When == MenuNotEditing || it.When == MenuAuto && shortcut != "" && EditsText(shortcut)
		if len(it.Items) > 0 {
			e.Items = t.menuEntries(it.Items, owner, actions)
		}
		if it.OnSelect != nil {
			t.menuID++
			e.ID = t.menuID
			actions[e.ID] = menuAction{owner, it.OnSelect}
		}
		out = append(out, e)
	}
	return out
}

func (t *Tree) chooseMenu(id uint32) {
	a, ok := t.menuActions[id]
	if !ok {
		a, ok = t.popup.actions[id]
	}
	if ok && !a.owner.Disposed() {
		// Choosing it is the user's input on its owner's views (mayMoveFocus).
		t.activated = a.owner
		t.within(a.owner, a.fn)
	}
}

// chooseDockMenu runs the app icon menu's item ev names: by its ID (Count) on the surface that set the menu, as macOS's Dock menu reports it, or, for a task the platform keeps apart from the app, as a Windows Jump List's, by its label (Text) on any surface.
func (t *Tree) chooseDockMenu(ev driver.Event) {
	if ev.Text != "" {
		t.chooseDockTask(ev.Text)
		return
	}
	d := &t.rt.dock
	if d.tree != t {
		return
	}
	if a, ok := d.actions[ev.Count]; ok && !a.owner.Disposed() {
		d.tree.activated = a.owner
		d.tree.within(a.owner, a.fn)
	}
}

// chooseDockTask runs the first enabled top-level action labeled label of the app icon's menu, or keeps the label for the first menu the app sets when it has set none yet. A label the menu lacks, or one chosen after the menu went, as from a Jump List Windows kept, does nothing.
func (t *Tree) chooseDockTask(label string) {
	d := &t.rt.dock
	if d.actions == nil {
		if !d.set {
			d.pending = append(d.pending, label)
		}
		return
	}
	for _, e := range d.entries {
		if e.Label != label || e.ID == 0 || e.Disabled || len(e.Items) > 0 {
			continue
		}
		if a, ok := d.actions[e.ID]; ok && !a.owner.Disposed() {
			d.tree.activated = a.owner
			d.tree.within(a.owner, a.fn)
		}
		return
	}
}
