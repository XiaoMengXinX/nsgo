package nsgotest

import (
	"bytes"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// ValueDrag drives an active headless desktop value drag session started by
// desktop.StartDrag across views and windows. Retrieve the active session with
// App.ValueDrag or App.ActiveValueDrag (or Surface equivalents), move it over
// targets with MoveTo, MoveToPoint or Leave, and finish with DropOn, DropAt,
// DropOutside, Cancel or Fail.
type ValueDrag struct {
	source    *App
	owner     *App
	sessionID core.DragSessionID
	typ       string
	data      []byte
	actions   core.DragActions
	image     core.ImageSource
	hotspot   core.Point
	overApp   *App
	overID    core.NodeID
	overOp    core.DragOperation
	lastLocal core.Point
	lastPage  core.Point
	ended     bool
}

// SessionID returns the in-process DragSessionID of this drag session.
func (d *ValueDrag) SessionID() core.DragSessionID { return d.sessionID }

// Type returns the dragged payload type (DragOptions.Type).
func (d *ValueDrag) Type() string { return d.typ }

// Data returns a copy of the dragged payload bytes (DragOptions.Data).
func (d *ValueDrag) Data() []byte { return bytes.Clone(d.data) }

// Actions returns the bitmask of offered operations (DragOptions.Actions).
func (d *ValueDrag) Actions() core.DragActions { return d.actions }

// Image returns the drag icon image source configured on DragOptions.
func (d *ValueDrag) Image() core.ImageSource { return d.image }

// Hotspot returns the drag icon hotspot configured on DragOptions.
func (d *ValueDrag) Hotspot() core.Point { return d.hotspot }

func (a *App) dragOwner() *App {
	if a.owner != nil {
		return a.owner
	}
	return a
}

func (a *App) startDragSession(cfg *driver.DragSessionConfig) {
	if cfg == nil || cfg.SessionID == 0 {
		return
	}
	owner := a.dragOwner()
	// Silently clear held mouse buttons without synthesizing EventMouseUp(Clicks==0),
	// matching Linux GdkDrag and macOS NSDraggingSession handoff behavior.
	clear(a.heldButtons)
	owner.activeDrag = &ValueDrag{
		source:    a,
		owner:     owner,
		sessionID: core.DragSessionID(cfg.SessionID),
		typ:       cfg.Type,
		data:      bytes.Clone(cfg.Data),
		actions:   core.DragActions(driver.EffectiveDragActions(cfg.Actions)),
		image:     cfg.Image,
		hotspot:   cfg.Hotspot,
	}
}

func (a *App) cancelDragSession(cfg *driver.DragSessionConfig) {
	if cfg == nil || cfg.SessionID == 0 {
		return
	}
	owner := a.dragOwner()
	d := owner.activeDrag
	if d == nil || d.ended || uint64(d.sessionID) != cfg.SessionID {
		return
	}
	d.leaveCurrent()
	d.ended = true
	owner.activeDrag = nil
	// Post asynchronously because ItemCancelDrag arrived during commit/apply.
	endEv := driver.Event{
		Kind: driver.EventDragSessionEnd,
		Data: &driver.DragSessionEnd{
			SessionID: uint64(d.sessionID),
			Operation: driver.DragOperationNone,
			Reason:    driver.DragEndCancelled,
		},
	}
	switch {
	case d.source.tree != nil && !d.source.tree.Closed():
		d.source.post(endEv)
	case d.owner.tree != nil && !d.owner.tree.Closed():
		d.owner.post(endEv)
	}
}

// ActiveValueDrag returns the currently active headless desktop value drag
// session started by desktop.StartDrag, or nil when none is active.
func (a *App) ActiveValueDrag() *ValueDrag {
	a.t.Helper()
	if a.target != nil {
		a.t.Skipf("nsgotest: ActiveValueDrag models headless desktop drag sessions")
	}
	d := a.dragOwner().activeDrag
	if d == nil || d.ended {
		return nil
	}
	return d
}

// ValueDrag returns the currently active headless desktop value drag session
// started by desktop.StartDrag, failing the test if none is active.
func (a *App) ValueDrag() *ValueDrag {
	a.t.Helper()
	d := a.ActiveValueDrag()
	if d == nil {
		a.t.Fatalf("nsgotest: no active desktop value drag session (call desktop.StartDrag first)")
	}
	return d
}

// DropValue simulates a cross-process desktop value drop (SessionID 0) directly
// onto the view selector matches (or the nearest enabled ancestor accepting
// valueType and offered actions within its modal), delivering enter, drop and
// leave events. Optional actions defaults to core.DragActionCopy.
func (a *App) DropValue(selector string, valueType string, data []byte, actions ...core.DragActions) {
	a.t.Helper()
	a.step("dropValue(%s)", selector)
	if a.target != nil {
		a.t.Skipf("nsgotest: the test reports what a platform would (%s): it runs headless only", a.stepName)
	}
	if valueType == "" {
		a.t.Fatalf("nsgotest: DropValue requires a non-empty valueType")
	}
	var offered core.DragActions
	if len(actions) > 0 {
		offered = actions[0]
	}
	offeredDriver := driver.EffectiveDragActions(driver.DragActions(offered))
	var negotiated driver.DragActions
	v := a.pick(selector, "view hearing value drops", func(m *View) (*View, bool) {
		target, act, enabled := matchValueDropAncestor(m, valueType, core.DragActions(offeredDriver))
		if target != nil && enabled {
			negotiated = act
		}
		return target, enabled
	})
	op := driver.DragActionOperation(negotiated)
	local, page := v.center()
	enterPayload := &driver.ValueDragPayload{Actions: offeredDriver, Operation: op}
	dropPayload := &driver.ValueDragPayload{Data: bytes.Clone(data), Actions: offeredDriver, Operation: op}
	a.dispatch(driver.Event{Kind: driver.EventValueDragEnter, ID: v.ID, Text: valueType, Data: enterPayload, Point: local, Page: page})
	a.dispatch(driver.Event{Kind: driver.EventValueDrop, ID: v.ID, Text: valueType, Data: dropPayload, Point: local, Page: page})
	a.dispatch(driver.Event{Kind: driver.EventValueDragLeave, ID: v.ID, Text: valueType, Data: enterPayload, Point: local, Page: page})
}

// MoveTo moves the drag to the center of the view selector matches in target
// (or the source's surface when target is nil), delivering leave/enter/move
// events as the accepting target changes.
func (d *ValueDrag) MoveTo(target *Surface, selector string) {
	d.source.t.Helper()
	d.ensureActive("MoveTo")
	dstApp := d.surfaceApp(target)
	dstApp.step("valueDrag.moveTo(%s)", selector)
	matched := d.findExact(dstApp, selector)
	local, page := matched.center()
	d.moveAt(dstApp, matched, local, page)
}

// MoveToPoint moves the drag to local coordinates inside the view selector
// matches in target (or the source's surface when target is nil), delivering
// leave/enter/move events as the accepting target changes.
func (d *ValueDrag) MoveToPoint(target *Surface, selector string, local core.Point) {
	d.source.t.Helper()
	d.ensureActive("MoveToPoint")
	dstApp := d.surfaceApp(target)
	dstApp.step("valueDrag.moveToPoint(%s)", selector)
	matched := d.findExact(dstApp, selector)
	page := matched.pagePoint(local)
	d.moveAt(dstApp, matched, local, page)
}

// Leave moves the drag off any currently hovered target view, delivering
// OnValueDragLeave if one was entered.
func (d *ValueDrag) Leave() {
	d.source.t.Helper()
	d.ensureActive("Leave")
	d.leaveCurrent()
}

// DropOn moves the drag to the center of selector in target (or the source's
// surface when target is nil) and drops it there. If an enabled view accepting
// the payload's Type and offered Actions is reached, it delivers OnValueDrop
// and OnValueDragLeave to that target and ends the session with the negotiated
// operation and core.DragEndCompleted. Otherwise it leaves any hovered target
// and ends the session with core.DragCancelled and core.DragEndNoTarget.
func (d *ValueDrag) DropOn(target *Surface, selector string) core.DragResult {
	d.source.t.Helper()
	d.ensureActive("DropOn")
	dstApp := d.surfaceApp(target)
	dstApp.step("valueDrag.dropOn(%s)", selector)
	matched := d.findExact(dstApp, selector)
	local, page := matched.center()
	return d.dropAt(dstApp, matched, local, page)
}

// DropAt drops the drag at local coordinates inside the view selector matches
// in target (or the source's surface when target is nil).
func (d *ValueDrag) DropAt(target *Surface, selector string, local core.Point) core.DragResult {
	d.source.t.Helper()
	d.ensureActive("DropAt")
	dstApp := d.surfaceApp(target)
	dstApp.step("valueDrag.dropAt(%s)", selector)
	matched := d.findExact(dstApp, selector)
	page := matched.pagePoint(local)
	return d.dropAt(dstApp, matched, local, page)
}

// DropOutside releases the drag where no target accepts it, leaving any hovered
// target and ending the session with core.DragCancelled and core.DragEndNoTarget.
func (d *ValueDrag) DropOutside() core.DragResult {
	d.source.t.Helper()
	d.ensureActive("DropOutside")
	d.source.step("valueDrag.dropOutside()")
	d.leaveCurrent()
	return d.finish(core.DragCancelled, core.DragEndNoTarget)
}

// Cancel simulates user cancellation (such as Escape), leaving any hovered
// target and ending the session with core.DragCancelled and core.DragEndCancelled.
func (d *ValueDrag) Cancel() core.DragResult {
	d.source.t.Helper()
	d.ensureActive("Cancel")
	d.source.step("valueDrag.cancel()")
	d.leaveCurrent()
	return d.finish(core.DragCancelled, core.DragEndCancelled)
}

// Fail simulates a platform drag error, leaving any hovered target and ending
// the session with core.DragCancelled and core.DragEndFailed.
func (d *ValueDrag) Fail() core.DragResult {
	d.source.t.Helper()
	d.ensureActive("Fail")
	d.source.step("valueDrag.fail()")
	d.leaveCurrent()
	return d.finish(core.DragCancelled, core.DragEndFailed)
}

func (d *ValueDrag) ensureActive(method string) {
	d.source.t.Helper()
	if d.ended {
		d.source.t.Fatalf("nsgotest: ValueDrag.%s called after drag session already ended", method)
	}
}

func (d *ValueDrag) surfaceApp(target *Surface) *App {
	d.source.t.Helper()
	if target == nil {
		return d.source
	}
	return target.open()
}

func (d *ValueDrag) findExact(dstApp *App, selector string) *View {
	dstApp.t.Helper()
	sel, err := parseSelector(selector)
	if err != nil {
		dstApp.t.Fatalf("nsgotest: %v", err)
	}
	vs := dstApp.resolve(sel)
	if len(vs) != 1 {
		dstApp.failWithDumpf("nsgotest: %d views match %q", len(vs), selector)
	}
	return vs[0]
}

// matchValueDropAncestor walks upward from m within its modal scope and
// returns the innermost view that matches valueType and offered actions, along
// with its negotiated single action and whether it is enabled.
func matchValueDropAncestor(m *View, valueType string, offered core.DragActions) (*View, driver.DragActions, bool) {
	for p := m; p != nil; p = p.Parent {
		dp := p.Props.driverProps()
		if act, ok := driver.MatchesValueDrop(&dp, valueType, driver.DragActions(offered)); ok {
			return p, act, !p.disabled(nil)
		}
		if p.Kind == KindModal {
			break
		}
	}
	return nil, 0, false
}

// topModalView returns the newest visible modal on dstApp, or nil if none.
func topModalView(dstApp *App) *View {
	root := dstApp.views[dstApp.rootID]
	if root == nil {
		return nil
	}
	var top *View
	var walk func(v *View)
	walk = func(v *View) {
		if v == nil || v.Style.Hidden || v.Style.Opacity <= 0 {
			return
		}
		if v.Kind == KindModal {
			top = v
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(root)
	return top
}

// resolveDropTarget finds the accepting enabled target ancestor of matched,
// respecting the topmost modal on dstApp, and returns the negotiated single
// action and local coordinates inside that target.
func (d *ValueDrag) resolveDropTarget(dstApp *App, matched *View, page core.Point) (*View, driver.DragActions, core.Point) {
	if modal := topModalView(dstApp); modal != nil && !matched.within(modal) {
		return nil, 0, core.Point{}
	}
	target, act, enabled := matchValueDropAncestor(matched, d.typ, d.actions)
	if target == nil || !enabled || act == 0 {
		return nil, 0, core.Point{}
	}
	return target, act, target.localPoint(page)
}

func (d *ValueDrag) payload(op int, includeData bool) *driver.ValueDragPayload {
	var data []byte
	if includeData && len(d.data) > 0 {
		data = bytes.Clone(d.data)
	}
	return &driver.ValueDragPayload{
		SessionID: uint64(d.sessionID),
		Data:      data,
		Actions:   driver.DragActions(d.actions),
		Operation: op,
	}
}

func (d *ValueDrag) moveAt(dstApp *App, matched *View, _ core.Point, page core.Point) {
	target, act, targetLocal := d.resolveDropTarget(dstApp, matched, page)
	if target == nil {
		d.leaveCurrent()
		return
	}
	op := driver.DragActionOperation(act)
	if d.overApp == dstApp && d.overID == target.ID {
		d.overOp = core.DragOperation(op)
		d.lastLocal = targetLocal
		d.lastPage = page
		dstApp.dispatch(driver.Event{
			Kind:  driver.EventValueDragMove,
			ID:    target.ID,
			Text:  d.typ,
			Data:  d.payload(op, true),
			Point: targetLocal,
			Page:  page,
		})
		return
	}
	d.leaveCurrent()
	d.overApp = dstApp
	d.overID = target.ID
	d.overOp = core.DragOperation(op)
	d.lastLocal = targetLocal
	d.lastPage = page
	dstApp.dispatch(driver.Event{
		Kind:  driver.EventValueDragEnter,
		ID:    target.ID,
		Text:  d.typ,
		Data:  d.payload(op, true),
		Point: targetLocal,
		Page:  page,
	})
}

func (d *ValueDrag) dropAt(dstApp *App, matched *View, _ core.Point, page core.Point) core.DragResult {
	target, act, targetLocal := d.resolveDropTarget(dstApp, matched, page)
	if target == nil {
		d.leaveCurrent()
		return d.finish(core.DragCancelled, core.DragEndNoTarget)
	}
	op := driver.DragActionOperation(act)
	if d.overApp != dstApp || d.overID != target.ID {
		d.leaveCurrent()
		d.overApp = dstApp
		d.overID = target.ID
		d.overOp = core.DragOperation(op)
		d.lastLocal = targetLocal
		d.lastPage = page
		dstApp.dispatch(driver.Event{
			Kind:  driver.EventValueDragEnter,
			ID:    target.ID,
			Text:  d.typ,
			Data:  d.payload(op, true),
			Point: targetLocal,
			Page:  page,
		})
	} else {
		d.overOp = core.DragOperation(op)
		d.lastLocal = targetLocal
		d.lastPage = page
	}
	dstApp.dispatch(driver.Event{
		Kind:  driver.EventValueDrop,
		ID:    target.ID,
		Text:  d.typ,
		Data:  d.payload(op, true),
		Point: targetLocal,
		Page:  page,
	})
	d.leaveCurrent()
	return d.finish(core.DragOperation(op), core.DragEndCompleted)
}

func (d *ValueDrag) leaveCurrent() {
	if d.overApp == nil || d.overID == 0 {
		return
	}
	app, id := d.overApp, d.overID
	local, page, op := d.lastLocal, d.lastPage, d.overOp
	d.overApp, d.overID, d.overOp = nil, 0, core.DragCancelled
	if app.tree != nil && !app.tree.Closed() {
		app.dispatch(driver.Event{
			Kind:  driver.EventValueDragLeave,
			ID:    id,
			Text:  d.typ,
			Data:  d.payload(int(op), false),
			Point: local,
			Page:  page,
		})
	}
}

func (d *ValueDrag) finish(op core.DragOperation, reason core.DragEndReason) core.DragResult {
	res := core.DragResult{Operation: op, Reason: reason}
	if d.ended {
		return res
	}
	d.ended = true
	if d.owner.activeDrag == d {
		d.owner.activeDrag = nil
	}
	endEv := driver.Event{
		Kind: driver.EventDragSessionEnd,
		Data: &driver.DragSessionEnd{
			SessionID: uint64(d.sessionID),
			Operation: int(op),
			Reason:    driver.DragEndReason(reason),
		},
	}
	switch {
	case d.source.tree != nil && !d.source.tree.Closed():
		d.source.dispatch(endEv)
	case d.owner.tree != nil && !d.owner.tree.Closed():
		d.owner.dispatch(endEv)
	}
	return res
}
