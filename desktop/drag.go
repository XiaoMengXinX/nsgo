package desktop

import "github.com/nsgo-dev/nsgo/core"

type (
	// DragActions is a bitmask of operations a desktop drag source offers
	// (DragOptions.Actions) or a drop target accepts
	// (core.DesktopViewProps.DropValueActions).
	DragActions = core.DragActions
	// DragOperation is the single operation a drop target performed.
	DragOperation = core.DragOperation
	// DragSessionID uniquely identifies an in-process desktop drag session.
	// Zero means the drag came from another process.
	DragSessionID = core.DragSessionID
	// DragEndReason reports why a desktop drag session ended.
	DragEndReason = core.DragEndReason
	// DragResult reports the outcome of a desktop drag session.
	DragResult = core.DragResult
	// DragOptions configures a native desktop value drag started with StartDrag.
	DragOptions = core.DragOptions
	// DragSession is a handle to an active desktop value drag started with StartDrag.
	DragSession = core.DragSession
)

const (
	// DragActionCopy offers or accepts copying the dragged value.
	DragActionCopy = core.DragActionCopy
	// DragActionMove offers or accepts moving the dragged value.
	DragActionMove = core.DragActionMove
	// DragActionLink offers or accepts linking to the dragged value.
	DragActionLink = core.DragActionLink
)

const (
	// DragCancelled reports that no target completed the drag.
	DragCancelled = core.DragCancelled
	// DragCopied reports that a target copied the dragged value.
	DragCopied = core.DragCopied
	// DragMoved reports that a target moved the dragged value.
	DragMoved = core.DragMoved
	// DragLinked reports that a target linked to the dragged value.
	DragLinked = core.DragLinked
)

const (
	// DragEndCompleted means a drop target accepted and completed the drag.
	DragEndCompleted = core.DragEndCompleted
	// DragEndNoTarget means the drag ended where no target accepted it.
	DragEndNoTarget = core.DragEndNoTarget
	// DragEndCancelled means the user cancelled the drag (for example, Escape)
	// or the app called DragSession.Cancel.
	DragEndCancelled = core.DragEndCancelled
	// DragEndFailed means the platform could not start or complete the drag.
	DragEndFailed = core.DragEndFailed
)

var (
	// ErrDragUnsupported reports that desktop drag sessions are unavailable on
	// this platform or surface. It wraps errors.ErrUnsupported.
	ErrDragUnsupported = core.ErrDragUnsupported
	// ErrDragInvalid reports invalid DragOptions passed to StartDrag (such as
	// an empty Type).
	ErrDragInvalid = core.ErrDragInvalid
)

// CanStartDrag reports whether StartDrag can begin an explicit native desktop
// value drag session on cx's window surface, tracked.
func CanStartDrag(cx *core.Scope) bool { return cx.CanStartDrag() }

// StartDrag begins an explicit native desktop value drag session on cx's window
// surface from the app's own pointer gesture. The returned DragSession owns
// completion independently of any view: DragOptions.OnEnd runs once even if the
// source view or window is deleted during drop.
//
// Returns ErrDragInvalid when opts.Type is empty, and ErrDragUnsupported on
// platforms or surfaces that do not support desktop drag sessions (non-desktop
// targets, simulated environments, and non-windowed scopes).
func StartDrag(cx *core.Scope, opts DragOptions) (*DragSession, error) {
	return cx.StartDrag(opts)
}
