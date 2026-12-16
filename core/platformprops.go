package core

import "strings"

// Props only one platform has are grouped in a field named after it, as
// NSH's ios, android and desktop objects: other platforms ignore them.
// What two platforms have stays a field of the element.

// IOSViewProps are a View's props only iOS has.
type IOSViewProps struct {
	// BackdropMaterial is the system material iOS draws the view's backdrop blur with. macOS draws its closest material for one other than BackdropUltraThin, and blurs by the radius for that; in a transparent window or panel, that material frosts the desktop and the windows behind it, even over the app's own drawing there, within the view's corner radius, every corner rounded by the top-left one.
	BackdropMaterial BackdropMaterial
}

// AndroidViewProps are a View's props only Android has.
type AndroidViewProps struct {
	// Ripple spreads from the touch while the view is pressed; it shows
	// on views that take presses. Keep one value for the view's life.
	Ripple *Ripple
	// Elevation lifts the view, which casts the system's shadow below it.
	Elevation Points
}

// DesktopViewProps are a View's props only the desktops have.
type DesktopViewProps struct {
	// WindowDrag makes the view a handle that moves the desktop window.
	WindowDrag WindowDrag
	// DragFiles returns the absolute paths of local files a drag on the view carries out of the app, to Finder, Explorer, a file manager or another app that takes files, on macOS, Windows and Linux; the files dropped back on an OnFileDrop view arrive as its file: URLs. The drag starts once the press moves past the platform's drag distance, the view's PanActivation on macOS and Windows and GTK's threshold on Linux, so a press that moves less stays a press, and it takes the pointer from OnPan; mobile platforms and the web ignore it. While it returns none, or the view is Disabled, a drag on the view drags nothing out. Give the view a press, menu or keyboard path to the same action, such as desktop.RevealFile, for those who cannot drag.
	DragFiles func() []string
	// DragFilesMove lets the destination move the files rather than copy them, as Finder and Explorer do within one volume; otherwise they are copied.
	DragFilesMove bool
	// OnDragFilesEnd receives what the destination did with the files once a drag DragFiles started ends, DragCancelled when nothing took them.
	OnDragFilesEnd func(DragOperation)
	// DropValueTypes lists the payload Type names (desktop.DragOptions.Type)
	// this view accepts when OnValueDrop is set. When empty, the view accepts
	// any dragged value type.
	DropValueTypes []string
	// DropValueActions restricts which operations this view accepts when
	// OnValueDrop is set. Zero accepts any offered action, selecting a single
	// negotiated operation (Move only when offered, otherwise Copy, then Link).
	DropValueActions DragActions
	// OnValueDragEnter, OnValueDragMove, OnValueDragLeave and OnValueDrop
	// follow a desktop value drag started with desktop.StartDrag (or dragged
	// from another NSGo process) over and onto this view across or within
	// desktop windows. The innermost enabled view under the pointer with
	// OnValueDrop whose DropValueTypes and DropValueActions match takes the
	// drop, bounded by the topmost modal.
	OnValueDragEnter func(ValueDropEvent)
	OnValueDragMove  func(ValueDropEvent)
	OnValueDragLeave func(ValueDropEvent)
	OnValueDrop      func(ValueDropEvent)
}

// DragActions is a bitmask of operations a desktop drag source offers
// (desktop.DragOptions.Actions) or a drop target accepts
// (DesktopViewProps.DropValueActions).
type DragActions uint8

const (
	// DragActionCopy offers or accepts copying the dragged value.
	DragActionCopy DragActions = 1 << iota
	// DragActionMove offers or accepts moving the dragged value.
	DragActionMove
	// DragActionLink offers or accepts linking to the dragged value.
	DragActionLink
)

// String returns the action mask's names joined by "|", or "none" when zero.
func (a DragActions) String() string {
	var parts []string
	if a&DragActionCopy != 0 {
		parts = append(parts, "copy")
	}
	if a&DragActionMove != 0 {
		parts = append(parts, "move")
	}
	if a&DragActionLink != 0 {
		parts = append(parts, "link")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "|")
}

// DragSessionID uniquely identifies an in-process desktop drag session started
// by desktop.StartDrag. Zero means the drag originated outside the process.
type DragSessionID uint64

// DragEndReason reports why a desktop drag session ended (DragResult.Reason).
type DragEndReason uint8

const (
	// DragEndCompleted means a drop target accepted and completed the drag.
	DragEndCompleted DragEndReason = iota
	// DragEndNoTarget means the drag was released where no target accepted it.
	DragEndNoTarget
	// DragEndCancelled means the user cancelled the drag (for example with
	// Escape) or the app called DragSession.Cancel.
	DragEndCancelled
	// DragEndFailed means the platform could not start or complete the drag.
	DragEndFailed
)

// String returns the reason's name.
func (r DragEndReason) String() string {
	switch r {
	case DragEndCompleted:
		return "completed"
	case DragEndNoTarget:
		return "no-target"
	case DragEndCancelled:
		return "cancelled"
	case DragEndFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// DragResult reports how a desktop drag session started by desktop.StartDrag
// ended (DragOptions.OnEnd). It is the core's part of desktop.DragResult.
type DragResult struct {
	// Operation is the single operation the drop target performed, or
	// DragCancelled when the drag did not complete on a target.
	Operation DragOperation
	// Reason distinguishes a completed drop from no accepting target, user or
	// programmatic cancellation, or platform failure.
	Reason DragEndReason
}

// DragOptions configures an explicit desktop value drag session started by
// desktop.StartDrag. It is the core's part of desktop.DragOptions.
type DragOptions struct {
	// Type identifies the payload kind (for example "myapp.tab"). Required;
	// an empty Type fails StartDrag with ErrDragInvalid.
	Type string
	// Data carries the cross-process payload bytes published over the
	// platform's native drag protocol. For in-process drags it is also
	// delivered synchronously on enter, move and drop.
	Data []byte
	// Value carries an optional typed Go value for in-process drop targets
	// (delivered synchronously on ValueDropEvent.Value during enter, move and
	// drop). Cross-process drags leave Value nil.
	Value any
	// Actions is the bitmask of operations offered to drop targets. Zero
	// defaults to DragActionCopy. Set a single flag (such as DragActionMove)
	// when the drag only supports one operation.
	Actions DragActions
	// Image is an optional drag icon displayed under the pointer while
	// dragging.
	Image ImageSource
	// Hotspot is the pointer offset inside Image in logical points from its
	// top-left corner.
	Hotspot Point
	// OnEnd runs once on the engine goroutine when the drag session finishes,
	// even if the view or scope that started the drag was removed during drop.
	OnEnd func(DragResult)
}

// ValueDropEvent describes a desktop value drag entering, moving over, leaving
// or dropping on a view (DesktopViewProps.OnValueDragEnter, OnValueDragMove,
// OnValueDragLeave, OnValueDrop).
type ValueDropEvent struct {
	// SessionID identifies the in-process drag session, or 0 for a drag from
	// another process.
	SessionID DragSessionID
	// Type identifies the dragged payload (desktop.DragOptions.Type).
	Type string
	// Data carries the payload bytes. For in-process drags, Data is populated
	// synchronously on enter, move and drop. For cross-process drags, Data is
	// populated on drop and nil on enter, move and leave.
	Data []byte
	// Value carries the optional typed in-process payload
	// (desktop.DragOptions.Value) synchronously on enter, move and drop, and
	// is nil for cross-process drags or on leave.
	Value any
	// Actions is the bitmask of operations offered by the drag source.
	Actions DragActions
	// Operation is the negotiated single operation for this target (for
	// example DragMoved or DragCopied), or DragCancelled when none matched.
	Operation DragOperation
	// Position is the pointer position in the target view's local coordinates
	// (its last known position on leave). Note that on Wayland an initial
	// enter may report (0, 0) before the first motion event arrives.
	Position Point
	// PagePosition is the pointer position in the root view (the surface, or
	// its modal).
	PagePosition Point
}

// DragOperation is what the destination of a drag of files out of the app did with them.
type DragOperation uint8

const (
	// DragCancelled is a drag cancelled, or dropped where nothing took the files.
	DragCancelled DragOperation = iota
	// DragCopied, DragMoved and DragLinked are files the destination copied, moved, or linked to (an alias or a shortcut).
	DragCopied
	DragMoved
	DragLinked
)

// String returns the operation's name.
func (o DragOperation) String() string {
	switch o {
	case DragCopied:
		return "copied"
	case DragMoved:
		return "moved"
	case DragLinked:
		return "linked"
	}
	return "cancelled"
}

// WebViewProps are a View's props only the web has.
type WebViewProps struct {
	// Href gives a link its browser address. Ordinary presses still use OnPress; a middle click or modified click opens the browser's link.
	Href     string
	HrefFunc func() string
}

func (p WebViewProps) href(owner *Scope) string {
	// A confined plugin cannot turn a native browser link into a path around its host's OpenURL access checks. Its OnPress remains scoped.
	if p.HrefFunc != nil && p.Href != "" {
		panic("core.View.Web sets both Href and HrefFunc, which replaces it")
	}
	if confinement(owner) != nil {
		return ""
	}
	if p.HrefFunc != nil {
		return p.HrefFunc()
	}
	return p.Href
}

// IOSInputProps are an Input's props only iOS has.
type IOSInputProps struct {
	// KeyboardAppearance picks iOS's light or dark keyboard.
	KeyboardAppearance KeyboardAppearance
}

// IOSModalProps are a Modal's props only iOS has.
type IOSModalProps struct {
	// SupportedOrientations are the orientations iOS allows while the
	// modal shows; 0 keeps the app's.
	SupportedOrientations Orientation
}

// IOSScreenProps are a Screen's props only iOS has.
type IOSScreenProps struct {
	// HeaderRightSystemItem shows UIKit's own bar button, in the system's
	// look, at the header's end in place of HeaderRight's views. A press
	// on it presses HeaderRight's first view that takes presses, so keep
	// one there; it is what the other platforms show.
	HeaderRightSystemItem HeaderSystemItem
	// HeaderRightSymbols shows UIKit's own bar buttons, each on glass of
	// its own, in place of HeaderRight's views, none while it returns none.
	// A press on one presses that of HeaderRight's views that take presses,
	// in order: keep one there for each.
	HeaderRightSymbols func() []HeaderSymbol
}

// AndroidScreenProps are base.NavPage's Android header options, carried by Screen.
type AndroidScreenProps struct {
	// HeaderRightWithLargeTitle places HeaderRight beside the expanded title, moving it into the compact bar as the large title collapses.
	HeaderRightWithLargeTitle bool
}

// HeaderSymbol is a button of iOS's header: Name is its SF Symbol, and Label
// what assistive technology reads.
type HeaderSymbol struct{ Name, Label string }

// AndroidModalProps are a Modal's props only Android has.
type AndroidModalProps struct {
	// StatusBarTranslucent lets the content reach under Android's status
	// bar; otherwise the modal starts below it.
	StatusBarTranslucent bool
}
