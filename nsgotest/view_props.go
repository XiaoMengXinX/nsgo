package nsgotest

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// ViewProps records a mounted view's identity, accessibility and interaction settings.
type ViewProps struct {
	Role core.Role
	// Href is the browser address of a link; other backends ignore it.
	Href string
	// Level is a heading's or a tree item's level, from 1; 0 for none.
	Level int
	Label string
	// LabelledBy lists the visible elements naming this view. The model
	// owns a copy; a pointer keeps ViewProps comparable. Label holds the
	// resolved name too.
	LabelledBy *[]core.NodeID
	// LabelFor is the control this visible label activates. LabelPress
	// marks a press handler that forwards activation to that control.
	LabelFor   core.NodeID
	LabelPress bool
	// ActiveDescendant is the live active item controlled by this view while
	// keyboard focus stays here.
	ActiveDescendant core.NodeID
	// Controls lists the mounted elements this view controls, in declared
	// order. The model owns a copy; a pointer keeps ViewProps comparable.
	// Read it with ControlsList.
	Controls *[]core.NodeID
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
	Position core.AccessibilityPosition
	// Value is a range's or a textual element's value.
	Value core.AccessibilityValue
	// Accessible makes the view one element, or none.
	Accessible core.Accessible
	// ElementsHidden hides the view and its subtree from assistive
	// technology.
	ElementsHidden bool
	LiveRegion     core.LiveRegion
	// Actions are the actions offered to assistive technology, reported
	// with EventAccessibilityAction. The model owns a copy; a pointer
	// keeps ViewProps comparable. Read it with ActionList.
	Actions *[]core.AccessibilityAction
	TestID  string
	// WindowDrag, PanActivation and selections are decided on the main
	// thread.
	WindowDrag    core.WindowDrag
	PanActivation core.PanActivation
	// PanScrollHandoff: the view's pan shares a drag with the scroll view
	// inside it where the drag starts, on iOS and Android (core.View.PanScrollHandoff).
	PanScrollHandoff bool
	// SelectionArea is a view's, Selectable and SelectionColor a text's.
	SelectionArea    bool
	Selectable       core.Selectable
	SelectionColor   core.Color
	SelectionActions *[]core.SelectionAction
	// NoFocus keeps a pressable view out of the Tab stops, Focusable
	// makes a Tab stop of a view that takes no presses, and FocusScope
	// confines Tab and directional focus navigation to this view's subtree
	// while focus is inside it.
	NoFocus, Focusable, FocusScope bool
	// TabAfter is a shown dialog overlay's place in the Tab order, the
	// view it follows, before that view's children: the native view
	// right before it where the app put it, as WAI-ARIA's non-modal
	// popups follow their trigger. Backends that order Tab themselves
	// take it; the toolkits ordering it by their own trees (AppKit's key
	// view loop, the browser's DOM) leave the overlay where it is.
	TabAfter core.NodeID
	// Topmost marks a Topmost overlay hoisted above modals on its host.
	Topmost bool
	// Appearance is the one its subtree forces (core.Scope.SetSubtreeAppearance),
	// for the platform's views in it; AppearanceSystem follows the window.
	Appearance core.Appearance
	// PointerEvents, HitSlop and DelayLongPress are the view's; a zero
	// DelayLongPress is the platform's 500 ms.
	PointerEvents  core.PointerEvents
	HitSlop        core.Edges
	DelayLongPress time.Duration
	// Ripple is Android's press ripple, nil for none. The model owns a copy.
	Ripple *core.Ripple
	// DragFiles are the paths a drag on the view carries out of the app (core.DesktopViewProps.DragFiles), nil for none. The model owns a copy; read it with DragFileList. DragFilesMove lets the destination move them.
	DragFiles     *[]string
	DragFilesMove bool
	// AcceptsValueDrop reports whether the view accepts desktop value drops (core.DesktopViewProps.OnValueDrop != nil). DropValueTypes, when non-nil and non-empty, restricts accepted types; read it with DropValueTypeList. DropValueActions restricts accepted DragActions (zero accepts any offered action).
	AcceptsValueDrop bool
	DropValueActions core.DragActions
	DropValueTypes   *[]string
}

// DragFileList returns the paths a drag on the view carries out of the app, or nil.
func (p ViewProps) DragFileList() []string {
	if p.DragFiles == nil {
		return nil
	}
	return *p.DragFiles
}

// DropValueTypeList returns the payload Type names the view accepts, or nil when any type is accepted.
func (p ViewProps) DropValueTypeList() []string {
	if p.DropValueTypes == nil {
		return nil
	}
	return *p.DropValueTypes
}

func viewProps(p driver.ViewProps) ViewProps {
	var labelledBy *[]core.NodeID
	if p.LabelledBy != nil {
		ids := slices.Clone(*p.LabelledBy)
		labelledBy = &ids
	}
	var controls *[]core.NodeID
	if p.Controls != nil {
		ids := slices.Clone(*p.Controls)
		controls = &ids
	}
	var actions *[]core.AccessibilityAction
	if p.Actions != nil {
		list := slices.Clone(*p.Actions)
		actions = &list
	}
	var selectionActions *[]core.SelectionAction
	if p.SelectionActions != nil {
		list := slices.Clone(*p.SelectionActions)
		selectionActions = &list
	}
	var ripple *core.Ripple
	if p.Ripple != nil {
		copy := *p.Ripple
		ripple = &copy
	}
	var dragFiles *[]string
	if p.DragFiles != nil {
		files := slices.Clone(*p.DragFiles)
		dragFiles = &files
	}
	var dropValueTypes *[]string
	if p.DropValueTypes != nil {
		types := slices.Clone(*p.DropValueTypes)
		dropValueTypes = &types
	}
	return ViewProps{
		Role:             p.Role,
		Level:            p.Level,
		Label:            p.Label,
		Href:             p.Href,
		LabelledBy:       labelledBy,
		LabelFor:         p.LabelFor,
		LabelPress:       p.LabelPress,
		ActiveDescendant: p.ActiveDescendant,
		Controls:         controls,
		Description:      p.Description,
		Hint:             p.Hint,
		Disabled:         p.Disabled,
		Selected:         p.Selected,
		MultiSelectable:  p.MultiSelectable,
		SelectionItem:    p.SelectionItem,
		Checked:          p.Checked,
		Indeterminate:    p.Indeterminate,
		Pressed:          p.Pressed,
		Busy:             p.Busy,
		Invalid:          p.Invalid,
		Expandable:       p.Expandable,
		Expanded:         p.Expanded,
		Position:         p.Position,
		Value:            p.Value,
		Accessible:       p.Accessible,
		ElementsHidden:   p.ElementsHidden,
		LiveRegion:       p.LiveRegion,
		Actions:          actions,
		TestID:           p.TestID,
		WindowDrag:       p.WindowDrag,
		PanActivation:    p.PanActivation,
		PanScrollHandoff: p.PanScrollHandoff,
		SelectionArea:    p.SelectionArea,
		Selectable:       p.Selectable,
		SelectionColor:   p.SelectionColor,
		SelectionActions: selectionActions,
		NoFocus:          p.NoFocus,
		Focusable:        p.Focusable,
		FocusScope:       p.FocusScope,
		TabAfter:         p.TabAfter,
		Topmost:          p.Topmost,
		Appearance:       p.Appearance,
		PointerEvents:    p.PointerEvents,
		HitSlop:          p.HitSlop,
		DelayLongPress:   p.DelayLongPress,
		Ripple:           ripple,
		DragFiles:        dragFiles,
		DragFilesMove:    p.DragFilesMove,
		AcceptsValueDrop: p.AcceptsValueDrop,
		DropValueActions: core.DragActions(p.DropValueActions),
		DropValueTypes:   dropValueTypes,
	}
}

func (p ViewProps) driverProps() driver.ViewProps {
	return driver.ViewProps{
		Role:             p.Role,
		Level:            p.Level,
		Label:            p.Label,
		Href:             p.Href,
		LabelledBy:       p.LabelledBy,
		LabelFor:         p.LabelFor,
		LabelPress:       p.LabelPress,
		ActiveDescendant: p.ActiveDescendant,
		Controls:         p.Controls,
		Description:      p.Description,
		Hint:             p.Hint,
		Disabled:         p.Disabled,
		Selected:         p.Selected,
		MultiSelectable:  p.MultiSelectable,
		SelectionItem:    p.SelectionItem,
		Checked:          p.Checked,
		Indeterminate:    p.Indeterminate,
		Pressed:          p.Pressed,
		Busy:             p.Busy,
		Invalid:          p.Invalid,
		Expandable:       p.Expandable,
		Expanded:         p.Expanded,
		Position:         p.Position,
		Value:            p.Value,
		Accessible:       p.Accessible,
		ElementsHidden:   p.ElementsHidden,
		LiveRegion:       p.LiveRegion,
		Actions:          p.Actions,
		TestID:           p.TestID,
		WindowDrag:       p.WindowDrag,
		PanActivation:    p.PanActivation,
		PanScrollHandoff: p.PanScrollHandoff,
		SelectionArea:    p.SelectionArea,
		Selectable:       p.Selectable,
		SelectionColor:   p.SelectionColor,
		SelectionActions: p.SelectionActions,
		NoFocus:          p.NoFocus,
		Focusable:        p.Focusable,
		FocusScope:       p.FocusScope,
		TabAfter:         p.TabAfter,
		Topmost:          p.Topmost,
		Appearance:       p.Appearance,
		PointerEvents:    p.PointerEvents,
		HitSlop:          p.HitSlop,
		DelayLongPress:   p.DelayLongPress,
		Ripple:           p.Ripple,
		DragFiles:        p.DragFiles,
		DragFilesMove:    p.DragFilesMove,
		AcceptsValueDrop: p.AcceptsValueDrop,
		DropValueActions: driver.DragActions(p.DropValueActions),
		DropValueTypes:   p.DropValueTypes,
	}
}

// HelpText joins the description and hint as the platform reads them.
func (p *ViewProps) HelpText() string {
	native := p.driverProps()
	return native.HelpText()
}

// HasAction reports whether the view offers name to assistive technology.
func (p *ViewProps) HasAction(name string) bool {
	native := p.driverProps()
	return native.HasAction(name)
}

// ActionList returns the recorded accessibility actions.
func (p *ViewProps) ActionList() []core.AccessibilityAction {
	native := p.driverProps()
	return native.ActionList()
}

// ControlsList returns the recorded controlled target node IDs, in declared order.
func (p *ViewProps) ControlsList() []core.NodeID {
	native := p.driverProps()
	return native.ControlsList()
}

// SelectionActionList returns the recorded custom selection menu actions.
func (p *ViewProps) SelectionActionList() []core.SelectionAction {
	native := p.driverProps()
	return native.SelectionActionList()
}

// HasSelectionAction reports whether the view offers a custom selection menu action named name.
func (p *ViewProps) HasSelectionAction(name string) bool {
	native := p.driverProps()
	return native.HasSelectionAction(name)
}

// FocusStop reports whether a visible, mounted non-input view takes keyboard focus.
func (p *ViewProps) FocusStop(events EventMask) bool {
	native := p.driverProps()
	return native.FocusStop(events)
}
