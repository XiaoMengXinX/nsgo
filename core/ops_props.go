package core

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// ElementProp is a single property update for an Element (matching NSH's
// ops.rs Prop and Listen operations). Construct values with the Prop*
// functions and pass them to Element.SetProp or Element.SetProps.
//
// Scalar, string, pointer and function props store their payload inline
// without heap allocation.
type ElementProp struct {
	kind elemPropKind
	num  uint64
	str  string
	val  any
}

type elemPropKind uint8

const (
	epNone elemPropKind = iota

	// Style and classes.
	epStyle
	epSharedStyle
	epStateStyle
	epSharedStateStyle
	epClass
	epClassList

	// Common identity, ref and accessibility.
	epRef
	epTestID
	epRole
	epLabel
	epHint
	epAccessibilityDescription
	epAccessibilityLevel
	epAccessibilityPosition
	epAccessibilityValue
	epAccessibilityActions
	epAccessible
	epImportantForAccessibility
	epAccessibilityElementsHidden
	epLiveRegion
	epLabelFor
	epLabelledBy
	epDescribedBy
	epActiveDescendant
	epControls
	epDisabled
	epSelected
	epSelectionItem
	epMultiSelectable
	epChecked
	epIndeterminate
	epExpanded
	epExpandable
	epPressed
	epBusy
	epInvalid
	epPartStates
	epShowsExpanded

	// View interaction, layout and platform props.
	epPointerEvents
	epHitSlop
	epDelayLongPress
	epNoFocus
	epFocusable
	epFocusableAuto
	epFocusScope
	epNoScrollAnchor
	epMatchID
	epResponder
	epPanActivation
	epPanScrollHandoff
	epPanValues
	epPinchValue
	epRotationValue
	epSelectableView
	epSelectionActions
	epSelectionBlock
	epTooltip
	epEdgeBar
	epWebHref
	epIOSBackdropMaterial
	epAndroidRipple
	epAndroidElevation
	epDesktopWindowDrag
	epDesktopDragFiles
	epDesktopDropValueTypes
	epDesktopDropValueActions

	// Event handlers (NSH's Op::Listen).
	epOnPress
	epOnLongPress
	epOnPressDown
	epOnPressUp
	epOnMouseEnter
	epOnMouseLeave
	epOnMouseMove
	epOnMouseDown
	epOnMouseUp
	epOnPointerDelta
	epOnPointerUnlock
	epOnContextMenu
	epOnTouch
	epOnTouchCapture
	epOnFocus
	epOnBlur
	epOnFocusIn
	epOnFocusOut
	epOnKeyDown
	epOnKeyUp
	epOnLayout
	epOnTransitionEnd
	epOnPan
	epOnPinch
	epOnRotation
	epOnWheel
	epOnFileDrop
	epOnFileDragEnter
	epOnFileDragLeave
	epOnTextSelection
	epOnSelectionAction
	epOnAccessibilityAction
	epOnDragFilesEnd
	epOnValueDragEnter
	epOnValueDragMove
	epOnValueDragLeave
	epOnValueDrop

	// Text props.
	epText
	epSpans
	epMaxLines
	epEllipsizeMode
	epNoFontScaling
	epMaxFontSizeMultiplier
	epAdjustsFontSizeToFit
	epMinimumFontScale
	epSelectableText
	epOnTextLayout

	// Scroll props.
	epHorizontal
	epNoShrink
	epHideIndicator
	epScrollbar
	epScrollBehavior
	epContentOffset
	epAnchorContent
	epEdgeEffects
	epRefreshing
	epMinZoomScale
	epMaxZoomScale
	epZoomScale
	epNoBouncesZoom
	epNoPinchZoom
	epCenterContent
	epScrollOffsetValues
	epPullValue
	epScrollEventThrottle
	epOnScroll
	epOnScrollDragStart
	epOnScrollDragEnd
	epOnMomentumStart
	epOnMomentumEnd
	epOnScrollEnd
	epOnRefresh

	// Input props.
	epInputValue
	epInputUncontrolled
	epDefaultValue
	epPlaceholder
	epMasked
	epReadonly
	epKeyboardType
	epKeyboardAppearance
	epAutoFocus
	epMultiline
	epMaxLength
	epReturnKeyType
	epSubmitBehavior
	epAutoCapitalize
	epNoAutoCorrect
	epAutoComplete
	epInputSource
	epHideCaret
	epCompositionBox
	epSelectedRange
	epInputAccessoryViewID
	epSuggest
	epPasteBehavior
	epOnChange
	epOnSubmit
	epOnSelectionChange
	epOnKeyPress
	epOnCompositionChange
	epOnContentSizeChange
	epOnCaretMove
	epOnPaste
	epOnEditAction
	epOnTextCommand
	epOnCaretDrag

	// Image props.
	epImageSource
	epImagePlaceholder
	epResizeMode
	epImageSampling
	epBlurRadius
	epFadeDuration
	epMaxPixels
	epStill
	epHitTestAlpha
	epOnLoadStart
	epOnProgress
	epOnLoad
	epOnError
	epOnLoadEnd
)

func boolNum(v bool) uint64 {
	if v {
		return 1
	}
	return 0
}

// Style & class ElementProp constructors.

// PropStyle sets or clears (when s is nil) the element's inline Style.
func PropStyle(s *Style) ElementProp { return ElementProp{kind: epStyle, val: s} }

// PropSharedStyle sets or clears (when s is nil) the element's inline Style from an immutable SharedStyle.
func PropSharedStyle(s *SharedStyle) ElementProp { return ElementProp{kind: epSharedStyle, val: s} }

// PropStateStyle sets or clears (when s is nil) one state style slot on the element.
func PropStateStyle(state StyleState, s *Style) ElementProp {
	return ElementProp{kind: epStateStyle, num: uint64(state), val: s}
}

// PropSharedStateStyle sets or clears (when s is nil) one state style slot from an immutable SharedStyle.
func PropSharedStateStyle(state StyleState, s *SharedStyle) ElementProp {
	return ElementProp{kind: epSharedStateStyle, num: uint64(state), val: s}
}

// PropClass sets the element's Tailwind classes, preserving SetClassList.
func PropClass(class string) ElementProp { return ElementProp{kind: epClass, str: class} }

// PropClassList sets the element's conditional Tailwind classes, preserving SetClass.
func PropClassList(classes string) ElementProp { return ElementProp{kind: epClassList, str: classes} }

// Common identity, ref and accessibility ElementProp constructors.

func PropRef(r *Ref) ElementProp         { return ElementProp{kind: epRef, val: r} }
func PropTestID(id string) ElementProp   { return ElementProp{kind: epTestID, str: id} }
func PropRole(role Role) ElementProp     { return ElementProp{kind: epRole, num: uint64(role)} }
func PropLabel(label string) ElementProp { return ElementProp{kind: epLabel, str: label} }
func PropHint(hint string) ElementProp   { return ElementProp{kind: epHint, str: hint} }
func PropAccessibilityDescription(d string) ElementProp {
	return ElementProp{kind: epAccessibilityDescription, str: d}
}
func PropAccessibilityLevel(level int) ElementProp {
	return ElementProp{kind: epAccessibilityLevel, num: uint64(level)}
}
func PropAccessibilityPosition(pos AccessibilityPosition) ElementProp {
	return ElementProp{kind: epAccessibilityPosition, val: pos}
}
func PropAccessibilityValue(val AccessibilityValue) ElementProp {
	return ElementProp{kind: epAccessibilityValue, val: val}
}
func PropAccessibilityActions(actions []AccessibilityAction) ElementProp {
	return ElementProp{kind: epAccessibilityActions, val: actions}
}
func PropAccessible(v bool) ElementProp { return ElementProp{kind: epAccessible, num: boolNum(v)} }
func PropImportantForAccessibility(v Importance) ElementProp {
	return ElementProp{kind: epImportantForAccessibility, num: uint64(v)}
}
func PropAccessibilityElementsHidden(hidden bool) ElementProp {
	return ElementProp{kind: epAccessibilityElementsHidden, num: boolNum(hidden)}
}
func PropLiveRegion(r LiveRegion) ElementProp { return ElementProp{kind: epLiveRegion, num: uint64(r)} }
func PropLabelFor(ref *Ref) ElementProp       { return ElementProp{kind: epLabelFor, val: ref} }
func PropLabelledBy(refs []*Ref) ElementProp  { return ElementProp{kind: epLabelledBy, val: refs} }
func PropDescribedBy(refs []*Ref) ElementProp { return ElementProp{kind: epDescribedBy, val: refs} }
func PropActiveDescendant(ref *Ref) ElementProp {
	return ElementProp{kind: epActiveDescendant, val: ref}
}
func PropControls(refs []*Ref) ElementProp { return ElementProp{kind: epControls, val: refs} }
func PropDisabled(v bool) ElementProp      { return ElementProp{kind: epDisabled, num: boolNum(v)} }
func PropSelected(v bool) ElementProp      { return ElementProp{kind: epSelected, num: boolNum(v)} }
func PropSelectionItem(v bool) ElementProp {
	return ElementProp{kind: epSelectionItem, num: boolNum(v)}
}
func PropMultiSelectable(v bool) ElementProp {
	return ElementProp{kind: epMultiSelectable, num: boolNum(v)}
}
func PropChecked(v bool) ElementProp { return ElementProp{kind: epChecked, num: boolNum(v)} }
func PropIndeterminate(v bool) ElementProp {
	return ElementProp{kind: epIndeterminate, num: boolNum(v)}
}
func PropExpanded(expanded bool) ElementProp {
	return ElementProp{kind: epExpanded, num: boolNum(expanded)}
}
func PropExpandable(expandable bool) ElementProp {
	return ElementProp{kind: epExpandable, num: boolNum(expandable)}
}
func PropPressed(v bool) ElementProp          { return ElementProp{kind: epPressed, num: boolNum(v)} }
func PropBusy(v bool) ElementProp             { return ElementProp{kind: epBusy, num: boolNum(v)} }
func PropInvalid(v bool) ElementProp          { return ElementProp{kind: epInvalid, num: boolNum(v)} }
func PropPartStates(p PartStates) ElementProp { return ElementProp{kind: epPartStates, val: p} }
func PropShowsExpanded(v bool) ElementProp {
	return ElementProp{kind: epShowsExpanded, num: boolNum(v)}
}

// View interaction, layout and platform ElementProp constructors.

func PropPointerEvents(pe PointerEvents) ElementProp {
	return ElementProp{kind: epPointerEvents, num: uint64(pe)}
}
func PropHitSlop(edges Edges) ElementProp { return ElementProp{kind: epHitSlop, val: edges} }
func PropDelayLongPress(d time.Duration) ElementProp {
	return ElementProp{kind: epDelayLongPress, num: uint64(d)}
}
func PropNoFocus(v bool) ElementProp    { return ElementProp{kind: epNoFocus, num: boolNum(v)} }
func PropFocusable(v bool) ElementProp  { return ElementProp{kind: epFocusable, num: boolNum(v)} }
func PropFocusableAuto() ElementProp    { return ElementProp{kind: epFocusableAuto} }
func PropFocusScope(v bool) ElementProp { return ElementProp{kind: epFocusScope, num: boolNum(v)} }
func PropNoScrollAnchor(v bool) ElementProp {
	return ElementProp{kind: epNoScrollAnchor, num: boolNum(v)}
}
func PropMatchID(id string) ElementProp      { return ElementProp{kind: epMatchID, str: id} }
func PropResponder(r *Responder) ElementProp { return ElementProp{kind: epResponder, val: r} }
func PropPanActivation(pa PanActivation) ElementProp {
	return ElementProp{kind: epPanActivation, val: pa}
}
func PropPanScrollHandoff(v bool) ElementProp {
	return ElementProp{kind: epPanScrollHandoff, num: boolNum(v)}
}
func PropPanValues(xy AnimatedXY) ElementProp { return ElementProp{kind: epPanValues, val: xy} }
func PropPinchValue(v *AnimatedValue) ElementProp {
	return ElementProp{kind: epPinchValue, val: v}
}
func PropRotationValue(v *AnimatedValue) ElementProp {
	return ElementProp{kind: epRotationValue, val: v}
}
func PropSelectableView(v bool) ElementProp {
	return ElementProp{kind: epSelectableView, num: boolNum(v)}
}
func PropSelectionActions(actions []SelectionAction) ElementProp {
	return ElementProp{kind: epSelectionActions, val: actions}
}
func PropSelectionBlock(block *SelectionBlock) ElementProp {
	return ElementProp{kind: epSelectionBlock, val: block}
}
func PropTooltip(tip Node) ElementProp    { return ElementProp{kind: epTooltip, val: tip} }
func PropEdgeBar(bar EdgeBar) ElementProp { return ElementProp{kind: epEdgeBar, val: bar} }
func PropWebHref(href string) ElementProp { return ElementProp{kind: epWebHref, str: href} }
func PropIOSBackdropMaterial(m BackdropMaterial) ElementProp {
	return ElementProp{kind: epIOSBackdropMaterial, num: uint64(m)}
}
func PropAndroidRipple(r *Ripple) ElementProp { return ElementProp{kind: epAndroidRipple, val: r} }
func PropAndroidElevation(e Points) ElementProp {
	return ElementProp{kind: epAndroidElevation, num: uint64(math.Float32bits(float32(e)))}
}
func PropDesktopWindowDrag(d WindowDrag) ElementProp {
	return ElementProp{kind: epDesktopWindowDrag, num: uint64(d)}
}
func PropDesktopDragFiles(files []string, move bool) ElementProp {
	return ElementProp{kind: epDesktopDragFiles, num: boolNum(move), val: files}
}
func PropDesktopDropValueTypes(types []string) ElementProp {
	return ElementProp{kind: epDesktopDropValueTypes, val: types}
}
func PropDesktopDropValueActions(actions DragActions) ElementProp {
	return ElementProp{kind: epDesktopDropValueActions, num: uint64(actions)}
}

// Event handler ElementProp constructors (matching NSH's Op::Listen).

func PropOnPress(fn func(PressEvent)) ElementProp { return ElementProp{kind: epOnPress, val: fn} }
func PropOnLongPress(fn func(PressEvent)) ElementProp {
	return ElementProp{kind: epOnLongPress, val: fn}
}
func PropOnPressDown(fn func(PressEvent)) ElementProp {
	return ElementProp{kind: epOnPressDown, val: fn}
}
func PropOnPressUp(fn func(PressEvent)) ElementProp { return ElementProp{kind: epOnPressUp, val: fn} }
func PropOnMouseEnter(fn func(MouseEvent)) ElementProp {
	return ElementProp{kind: epOnMouseEnter, val: fn}
}
func PropOnMouseLeave(fn func(MouseEvent)) ElementProp {
	return ElementProp{kind: epOnMouseLeave, val: fn}
}
func PropOnMouseMove(fn func(MouseEvent)) ElementProp {
	return ElementProp{kind: epOnMouseMove, val: fn}
}
func PropOnMouseDown(fn func(MouseButtonEvent)) ElementProp {
	return ElementProp{kind: epOnMouseDown, val: fn}
}
func PropOnMouseUp(fn func(MouseButtonEvent)) ElementProp {
	return ElementProp{kind: epOnMouseUp, val: fn}
}
func PropOnPointerDelta(fn func(dx, dy float64)) ElementProp {
	return ElementProp{kind: epOnPointerDelta, val: fn}
}
func PropOnPointerUnlock(fn func()) ElementProp { return ElementProp{kind: epOnPointerUnlock, val: fn} }
func PropOnContextMenu(fn func(ContextMenuEvent)) ElementProp {
	return ElementProp{kind: epOnContextMenu, val: fn}
}
func PropOnTouch(fn func(TouchEvent)) ElementProp { return ElementProp{kind: epOnTouch, val: fn} }
func PropOnTouchCapture(fn func(TouchEvent)) ElementProp {
	return ElementProp{kind: epOnTouchCapture, val: fn}
}
func PropOnFocus(fn func()) ElementProp    { return ElementProp{kind: epOnFocus, val: fn} }
func PropOnBlur(fn func()) ElementProp     { return ElementProp{kind: epOnBlur, val: fn} }
func PropOnFocusIn(fn func()) ElementProp  { return ElementProp{kind: epOnFocusIn, val: fn} }
func PropOnFocusOut(fn func()) ElementProp { return ElementProp{kind: epOnFocusOut, val: fn} }
func PropOnKeyDown(fn func(KeyEvent) bool) ElementProp {
	return ElementProp{kind: epOnKeyDown, val: fn}
}
func PropOnKeyUp(fn func(KeyEvent)) ElementProp     { return ElementProp{kind: epOnKeyUp, val: fn} }
func PropOnLayout(fn func(Bounds)) ElementProp      { return ElementProp{kind: epOnLayout, val: fn} }
func PropOnTransitionEnd(fn func()) ElementProp     { return ElementProp{kind: epOnTransitionEnd, val: fn} }
func PropOnPan(fn func(PanEvent)) ElementProp       { return ElementProp{kind: epOnPan, val: fn} }
func PropOnPinch(fn func(GestureEvent)) ElementProp { return ElementProp{kind: epOnPinch, val: fn} }
func PropOnRotation(fn func(GestureEvent)) ElementProp {
	return ElementProp{kind: epOnRotation, val: fn}
}
func PropOnWheel(fn func(WheelEvent)) ElementProp  { return ElementProp{kind: epOnWheel, val: fn} }
func PropOnFileDrop(fn func([]string)) ElementProp { return ElementProp{kind: epOnFileDrop, val: fn} }
func PropOnFileDragEnter(fn func()) ElementProp    { return ElementProp{kind: epOnFileDragEnter, val: fn} }
func PropOnFileDragLeave(fn func()) ElementProp    { return ElementProp{kind: epOnFileDragLeave, val: fn} }
func PropOnTextSelection(fn func(TextSelection)) ElementProp {
	return ElementProp{kind: epOnTextSelection, val: fn}
}
func PropOnSelectionAction(fn func(string)) ElementProp {
	return ElementProp{kind: epOnSelectionAction, val: fn}
}
func PropOnAccessibilityAction(fn func(string)) ElementProp {
	return ElementProp{kind: epOnAccessibilityAction, val: fn}
}
func PropOnDragFilesEnd(fn func(DragOperation)) ElementProp {
	return ElementProp{kind: epOnDragFilesEnd, val: fn}
}
func PropOnValueDragEnter(fn func(ValueDropEvent)) ElementProp {
	return ElementProp{kind: epOnValueDragEnter, val: fn}
}
func PropOnValueDragMove(fn func(ValueDropEvent)) ElementProp {
	return ElementProp{kind: epOnValueDragMove, val: fn}
}
func PropOnValueDragLeave(fn func(ValueDropEvent)) ElementProp {
	return ElementProp{kind: epOnValueDragLeave, val: fn}
}
func PropOnValueDrop(fn func(ValueDropEvent)) ElementProp {
	return ElementProp{kind: epOnValueDrop, val: fn}
}

// Text ElementProp constructors.

func PropText(content string) ElementProp { return ElementProp{kind: epText, str: content} }
func PropSpans(spans []Span) ElementProp  { return ElementProp{kind: epSpans, val: spans} }
func PropMaxLines(n int) ElementProp      { return ElementProp{kind: epMaxLines, num: uint64(n)} }
func PropEllipsizeMode(m EllipsizeMode) ElementProp {
	return ElementProp{kind: epEllipsizeMode, num: uint64(m)}
}
func PropNoFontScaling(v bool) ElementProp {
	return ElementProp{kind: epNoFontScaling, num: boolNum(v)}
}
func PropMaxFontSizeMultiplier(m float32) ElementProp {
	return ElementProp{kind: epMaxFontSizeMultiplier, num: uint64(math.Float32bits(m))}
}
func PropAdjustsFontSizeToFit(v bool) ElementProp {
	return ElementProp{kind: epAdjustsFontSizeToFit, num: boolNum(v)}
}
func PropMinimumFontScale(s float32) ElementProp {
	return ElementProp{kind: epMinimumFontScale, num: uint64(math.Float32bits(s))}
}
func PropSelectableText(s Selectable) ElementProp {
	return ElementProp{kind: epSelectableText, num: uint64(s)}
}
func PropOnTextLayout(fn func([]TextLine)) ElementProp {
	return ElementProp{kind: epOnTextLayout, val: fn}
}

// Scroll ElementProp constructors.

func PropHorizontal(v bool) ElementProp { return ElementProp{kind: epHorizontal, num: boolNum(v)} }
func PropNoShrink(v bool) ElementProp   { return ElementProp{kind: epNoShrink, num: boolNum(v)} }
func PropHideIndicator(v bool) ElementProp {
	return ElementProp{kind: epHideIndicator, num: boolNum(v)}
}
func PropScrollbar(bar ScrollbarMaker) ElementProp {
	return ElementProp{kind: epScrollbar, val: bar}
}
func PropScrollBehavior(b ScrollBehavior) ElementProp {
	return ElementProp{kind: epScrollBehavior, val: b}
}
func PropContentOffset(pt Point) ElementProp { return ElementProp{kind: epContentOffset, val: pt} }
func PropAnchorContent(v bool) ElementProp {
	return ElementProp{kind: epAnchorContent, num: boolNum(v)}
}
func PropEdgeEffects(e EdgeEffects) ElementProp {
	return ElementProp{kind: epEdgeEffects, val: e}
}
func PropRefreshing(v bool) ElementProp { return ElementProp{kind: epRefreshing, num: boolNum(v)} }
func PropMinZoomScale(s float32) ElementProp {
	return ElementProp{kind: epMinZoomScale, num: uint64(math.Float32bits(s))}
}
func PropMaxZoomScale(s float32) ElementProp {
	return ElementProp{kind: epMaxZoomScale, num: uint64(math.Float32bits(s))}
}
func PropZoomScale(s float32) ElementProp {
	return ElementProp{kind: epZoomScale, num: uint64(math.Float32bits(s))}
}
func PropNoBouncesZoom(v bool) ElementProp {
	return ElementProp{kind: epNoBouncesZoom, num: boolNum(v)}
}
func PropNoPinchZoom(v bool) ElementProp { return ElementProp{kind: epNoPinchZoom, num: boolNum(v)} }
func PropCenterContent(v bool) ElementProp {
	return ElementProp{kind: epCenterContent, num: boolNum(v)}
}
func PropScrollOffsetValues(xy AnimatedXY) ElementProp {
	return ElementProp{kind: epScrollOffsetValues, val: xy}
}
func PropPullValue(v *AnimatedValue) ElementProp { return ElementProp{kind: epPullValue, val: v} }
func PropScrollEventThrottle(d time.Duration) ElementProp {
	return ElementProp{kind: epScrollEventThrottle, num: uint64(d)}
}
func PropOnScroll(fn func(ScrollEvent)) ElementProp { return ElementProp{kind: epOnScroll, val: fn} }
func PropOnScrollDragStart(fn func(ScrollEvent)) ElementProp {
	return ElementProp{kind: epOnScrollDragStart, val: fn}
}
func PropOnScrollDragEnd(fn func(ScrollEvent)) ElementProp {
	return ElementProp{kind: epOnScrollDragEnd, val: fn}
}
func PropOnMomentumStart(fn func(ScrollEvent)) ElementProp {
	return ElementProp{kind: epOnMomentumStart, val: fn}
}
func PropOnMomentumEnd(fn func(ScrollEvent)) ElementProp {
	return ElementProp{kind: epOnMomentumEnd, val: fn}
}
func PropOnScrollEnd(fn func(ScrollEvent)) ElementProp {
	return ElementProp{kind: epOnScrollEnd, val: fn}
}
func PropOnRefresh(fn func()) ElementProp { return ElementProp{kind: epOnRefresh, val: fn} }

// Input ElementProp constructors.

func PropInputValue(val string) ElementProp   { return ElementProp{kind: epInputValue, str: val} }
func PropInputUncontrolled() ElementProp      { return ElementProp{kind: epInputUncontrolled} }
func PropDefaultValue(val string) ElementProp { return ElementProp{kind: epDefaultValue, str: val} }
func PropPlaceholder(text string) ElementProp { return ElementProp{kind: epPlaceholder, str: text} }
func PropMasked(v bool) ElementProp           { return ElementProp{kind: epMasked, num: boolNum(v)} }
func PropReadonly(v bool) ElementProp         { return ElementProp{kind: epReadonly, num: boolNum(v)} }
func PropKeyboardType(kt KeyboardType) ElementProp {
	return ElementProp{kind: epKeyboardType, num: uint64(kt)}
}
func PropKeyboardAppearance(ka KeyboardAppearance) ElementProp {
	return ElementProp{kind: epKeyboardAppearance, num: uint64(ka)}
}
func PropAutoFocus(v bool) ElementProp { return ElementProp{kind: epAutoFocus, num: boolNum(v)} }
func PropMultiline(v bool) ElementProp { return ElementProp{kind: epMultiline, num: boolNum(v)} }
func PropMaxLength(n int) ElementProp  { return ElementProp{kind: epMaxLength, num: uint64(n)} }
func PropReturnKeyType(rk ReturnKeyType) ElementProp {
	return ElementProp{kind: epReturnKeyType, num: uint64(rk)}
}
func PropSubmitBehavior(sb SubmitBehavior) ElementProp {
	return ElementProp{kind: epSubmitBehavior, num: uint64(sb)}
}
func PropAutoCapitalize(ac AutoCapitalize) ElementProp {
	return ElementProp{kind: epAutoCapitalize, num: uint64(ac)}
}
func PropNoAutoCorrect(v bool) ElementProp {
	return ElementProp{kind: epNoAutoCorrect, num: boolNum(v)}
}
func PropAutoComplete(ac AutoComplete) ElementProp {
	return ElementProp{kind: epAutoComplete, num: uint64(ac)}
}
func PropInputSource(source string, keep bool) ElementProp {
	return ElementProp{kind: epInputSource, str: source, num: boolNum(keep)}
}
func PropHideCaret(v bool) ElementProp { return ElementProp{kind: epHideCaret, num: boolNum(v)} }
func PropCompositionBox(b Bounds) ElementProp {
	return ElementProp{kind: epCompositionBox, val: b}
}
func PropSelectedRange(r TextRange) ElementProp { return ElementProp{kind: epSelectedRange, val: r} }
func PropInputAccessoryViewID(id string) ElementProp {
	return ElementProp{kind: epInputAccessoryViewID, str: id}
}
func PropSuggest(s *Suggest) ElementProp { return ElementProp{kind: epSuggest, val: s} }
func PropPasteBehavior(pb PasteBehavior) ElementProp {
	return ElementProp{kind: epPasteBehavior, num: uint64(pb)}
}
func PropOnChange(fn func(string)) ElementProp { return ElementProp{kind: epOnChange, val: fn} }
func PropOnSubmit(fn func(string)) ElementProp { return ElementProp{kind: epOnSubmit, val: fn} }
func PropOnSelectionChange(fn func(TextRange)) ElementProp {
	return ElementProp{kind: epOnSelectionChange, val: fn}
}
func PropOnKeyPress(fn func(string)) ElementProp { return ElementProp{kind: epOnKeyPress, val: fn} }
func PropOnCompositionChange(fn func(Composition)) ElementProp {
	return ElementProp{kind: epOnCompositionChange, val: fn}
}
func PropOnContentSizeChange(fn func(Size)) ElementProp {
	return ElementProp{kind: epOnContentSizeChange, val: fn}
}
func PropOnCaretMove(fn func(CaretEvent)) ElementProp {
	return ElementProp{kind: epOnCaretMove, val: fn}
}
func PropOnPaste(fn func(PasteEvent)) ElementProp { return ElementProp{kind: epOnPaste, val: fn} }
func PropOnEditAction(fn func(EditAction)) ElementProp {
	return ElementProp{kind: epOnEditAction, val: fn}
}
func PropOnTextCommand(fn func(string)) ElementProp {
	return ElementProp{kind: epOnTextCommand, val: fn}
}
func PropOnCaretDrag(fn func(CaretDrag)) ElementProp {
	return ElementProp{kind: epOnCaretDrag, val: fn}
}

// Image ElementProp constructors.

func PropImageSource(src ImageSource) ElementProp {
	return ElementProp{kind: epImageSource, val: src}
}
func PropImagePlaceholder(src ImageSource) ElementProp {
	return ElementProp{kind: epImagePlaceholder, val: src}
}
func PropResizeMode(m ResizeMode) ElementProp { return ElementProp{kind: epResizeMode, num: uint64(m)} }
func PropImageSampling(s ImageSampling) ElementProp {
	return ElementProp{kind: epImageSampling, num: uint64(s)}
}
func PropBlurRadius(r Points) ElementProp {
	return ElementProp{kind: epBlurRadius, num: uint64(math.Float32bits(float32(r)))}
}
func PropFadeDuration(d time.Duration) ElementProp {
	return ElementProp{kind: epFadeDuration, num: uint64(d)}
}
func PropMaxPixels(n int) ElementProp { return ElementProp{kind: epMaxPixels, num: uint64(n)} }
func PropStill(v bool) ElementProp    { return ElementProp{kind: epStill, num: boolNum(v)} }
func PropHitTestAlpha(a float32) ElementProp {
	return ElementProp{kind: epHitTestAlpha, num: uint64(math.Float32bits(a))}
}
func PropOnLoadStart(fn func()) ElementProp { return ElementProp{kind: epOnLoadStart, val: fn} }
func PropOnProgress(fn func(loaded, total int64)) ElementProp {
	return ElementProp{kind: epOnProgress, val: fn}
}
func PropOnLoad(fn func(Size)) ElementProp   { return ElementProp{kind: epOnLoad, val: fn} }
func PropOnError(fn func(error)) ElementProp { return ElementProp{kind: epOnError, val: fn} }
func PropOnLoadEnd(fn func()) ElementProp    { return ElementProp{kind: epOnLoadEnd, val: fn} }

// Direct hot-path methods on *Element (matching NSH's Op variants).

// SetStyle replaces e's inline Style (nil clears it) while preserving classes,
// state style overrides, props and event handlers (NSH's Op::SetStyle). The
// style is interned per engine so identical styles share one read-only copy.
func (e *Element) SetStyle(s *Style) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 {
		return
	}
	e.t.within(e.owner, func() {
		if e.t.setElementStyle(e.n, s) {
			e.t.restyled(e.n)
			e.t.restyleGroup(e.n)
		}
	})
}

// SetSharedStyle replaces e's inline Style with an immutable SharedStyle
// (nil clears it) in O(1) without copying or re-interning, while preserving
// classes, state style overrides, props and event handlers.
func (e *Element) SetSharedStyle(s *SharedStyle) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 {
		return
	}
	e.t.within(e.owner, func() {
		if e.t.setElementSharedStyle(e.n, s) {
			e.t.restyled(e.n)
			e.t.restyleGroup(e.n)
		}
	})
}

// SetStateStyle sets or clears (when s is nil) one state style override on e
// (NSH's hoverStyle, activeStyle, focusStyle, ...), without replacing the
// inline style or other state styles.
func (e *Element) SetStateStyle(state StyleState, s *Style) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 {
		return
	}
	e.t.within(e.owner, func() {
		var ptr *Style
		if s != nil && !isZeroStyle(s) {
			if ci := cloneCursorHeaders(s.CursorImage); ci != s.CursorImage {
				cp := *s
				cp.CursorImage = ci
				s = &cp
			}
			ptr = e.t.internStyle(s)
		}
		if e.t.setElementStateStyle(e.n, state, ptr) {
			e.t.restyled(e.n)
			e.t.restyleGroup(e.n)
		}
	})
}

// SetSharedStateStyle sets or clears (when s is nil) one state style override
// from an immutable SharedStyle without copying or re-interning.
func (e *Element) SetSharedStateStyle(state StyleState, s *SharedStyle) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 {
		return
	}
	e.t.within(e.owner, func() {
		if e.t.setElementStateStyle(e.n, state, s.ptr()) {
			e.t.restyled(e.n)
			e.t.restyleGroup(e.n)
		}
	})
}

// SetClass sets e's Tailwind classes (NSH's Prop::Class), preserving any
// classes set with SetClassList.
func (e *Element) SetClass(class string) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 {
		return
	}
	e.t.within(e.owner, func() {
		if e.t.setElementClass(e.n, class) {
			e.t.restyled(e.n)
			e.t.restyleGroup(e.n)
		}
	})
}

// SetClassList sets e's conditional Tailwind classes (NSH's Prop::ClassList),
// applied after SetClass and updated independently of it.
func (e *Element) SetClassList(classes string) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 {
		return
	}
	e.t.within(e.owner, func() {
		if e.t.setElementClassList(e.n, classes) {
			e.t.restyled(e.n)
			e.t.restyleGroup(e.n)
		}
	})
}

// SetText replaces the plain text content of a Text element without touching
// its style, classes, props or event handlers (NSH's Op::SetText).
func (e *Element) SetText(content string) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind != driver.KindText {
		return
	}
	e.t.within(e.owner, func() {
		e.t.setElementText(e.n, content)
	})
}

// SetSpans replaces the rich spans of a Text element without touching its
// style, classes, props or event handlers.
func (e *Element) SetSpans(spans []Span) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind != driver.KindText {
		return
	}
	e.t.within(e.owner, func() {
		e.t.setElementSpans(e.owner, e.n, spans)
	})
}

// SetProp applies a single property update to e (NSH's Op::SetProp and
// Op::Listen). Props that do not apply to e's ElementKind are ignored.
func (e *Element) SetProp(prop ElementProp) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 || prop.kind == epNone {
		return
	}
	e.t.within(e.owner, func() {
		if flags := e.t.applyElementProp(e.owner, e.n, prop); flags != 0 {
			e.t.finishElementProps(e.n, flags)
		}
	})
}

// SetProps applies props to e in order within one owner turn, coalescing
// restyle work when several style-affecting props change together.
func (e *Element) SetProps(props ...ElementProp) {
	if e == nil || e.n == nil || e.n.deleted || e.n.kind == 0 || len(props) == 0 {
		return
	}
	e.t.within(e.owner, func() {
		var flags elemDirty
		for _, p := range props {
			if p.kind != epNone {
				flags |= e.t.applyElementProp(e.owner, e.n, p)
			}
		}
		if flags != 0 {
			e.t.finishElementProps(e.n, flags)
		}
	})
}

type elemDirty uint8

const (
	edTouch elemDirty = 1 << iota
	edRestyle
	edRestyleGroup
	edRestyleExpanded
	edLayout
)

func (t *Tree) finishElementProps(n *node, flags elemDirty) {
	if flags&edRestyle != 0 {
		t.restyled(n)
	} else if flags&edTouch != 0 {
		t.touch(n)
	}
	if flags&edLayout != 0 {
		t.markLayout(n)
	}
	if flags&edRestyleExpanded != 0 {
		t.restyleExpanded(n)
	}
	if flags&edRestyleGroup != 0 {
		t.restyleGroup(n)
	}
}

func (t *Tree) syncElementBase(n *node) {
	es := n.elemState
	if es == nil {
		return
	}
	inline := es.inline
	if inline == nil {
		inline = &zeroStyle
	}
	if !es.noShrink && es.hasStates == 0 {
		n.flags &^= flagBaseOwned
		n.base = inline
		return
	}
	s := *inline
	if es.noShrink {
		s = Style{FlexShrink: NoShrink}.Merge(s)
	}
	if es.hasStates != 0 {
		st := s.states()
		for i := range stateCount {
			if es.hasStates&(1<<i) != 0 {
				*st.slots[i] = es.states[i]
			}
		}
	}
	n.setBase(t, &s)
}

func (t *Tree) setElementStyle(n *node, s *Style) bool {
	var base *Style
	if s == nil || isZeroStyle(s) {
		base = &zeroStyle
	} else {
		if ci := cloneCursorHeaders(s.CursorImage); ci != s.CursorImage {
			cp := *s
			cp.CursorImage = ci
			s = &cp
		}
		base = t.internStyle(s)
	}
	if n.elemState == nil {
		if n.base == base && !n.hasFlag(flagBaseOwned) {
			return false
		}
		n.flags &^= flagBaseOwned
		n.base = base
		return true
	}
	if n.elemState.inline == base {
		return false
	}
	n.elemState.inline = base
	t.syncElementBase(n)
	return true
}

func (t *Tree) setElementSharedStyle(n *node, ss *SharedStyle) bool {
	base := ss.ptr()
	if n.elemState == nil {
		if n.base == base && !n.hasFlag(flagBaseOwned) {
			return false
		}
		n.setSharedBase(ss)
		return true
	}
	if n.elemState.inline == base {
		return false
	}
	n.elemState.inline = base
	t.syncElementBase(n)
	return true
}

func (t *Tree) setElementStateStyle(n *node, state StyleState, ptr *Style) bool {
	if !state.valid() {
		return false
	}
	if ptr == &zeroStyle {
		ptr = nil
	}
	if ptr == nil && (n.elemState == nil || n.elemState.hasStates&(1<<state) == 0) {
		return false
	}
	es := n.ownElemState()
	if es.states[state] == ptr && (ptr != nil) == (es.hasStates&(1<<state) != 0) {
		return false
	}
	es.states[state] = ptr
	if ptr != nil {
		es.hasStates |= 1 << state
	} else {
		es.hasStates &^= 1 << state
	}
	t.syncElementBase(n)
	return true
}

func (t *Tree) setElementClass(n *node, class string) bool {
	if n.elemState == nil || !n.elemState.hasClassList {
		before := n.cls
		var beforeList *classList
		if before != nil {
			beforeList = before.list
		}
		t.setClasses(n, class)
		if n.cls == before && (n.cls == nil || n.cls.list == beforeList) {
			return false
		}
		return true
	}
	if n.elemState.class == class {
		return false
	}
	n.elemState.class = class
	t.setClasses(n, joinClasses(n.elemState.class, n.elemState.classList))
	return true
}

func (t *Tree) setElementClassList(n *node, classes string) bool {
	if classes == "" && (n.elemState == nil || !n.elemState.hasClassList) {
		return false
	}
	es := n.ownElemState()
	if !es.hasClassList {
		if n.cls != nil && n.cls.list != nil {
			es.class = strings.TrimSpace(n.cls.list.class)
		}
		es.hasClassList = true
	}
	if es.classList == classes {
		return false
	}
	es.classList = classes
	t.setClasses(n, joinClasses(es.class, es.classList))
	return true
}

func (t *Tree) setElementText(n *node, content string) {
	tn := n.text
	if tn == nil {
		tn = &textNode{minWidth: -1}
		n.text = tn
	}
	hadSpans := len(tn.spans) > 0 || len(n.children) > 0
	if tn.content == content && !hadSpans {
		return
	}
	if hadSpans {
		t.clearTextSpans(n, tn)
	}
	tn.content = content
	tn.stale = true
	if hadSpans {
		t.markResolve(n)
	} else {
		t.markTextResolve(n)
	}
}

func (t *Tree) setElementSpans(cx *Scope, n *node, spans []Span) {
	tn := n.text
	if tn == nil {
		tn = &textNode{minWidth: -1}
		n.text = tn
	}
	if len(spans) == 0 && len(tn.spans) == 0 && len(n.children) == 0 {
		return
	}
	t.setTextSpans(cx, n, tn, spans)
	tn.stale = true
	t.followSpanClasses(n)
	t.markResolve(n)
}

func (n *node) syncGestureFlags() {
	var panBound AnimatedXY
	var pinchBound, rotBound *AnimatedValue
	if n.bound != nil {
		panBound, pinchBound, rotBound = n.bound.pan, n.bound.pinch, n.bound.rotation
	}
	_, panClaim := n.responder.panClaim()
	n.panning = n.h.pan != nil || panBound != (AnimatedXY{}) || panClaim
	n.pinching = n.h.pinch != nil || pinchBound != nil
	n.rotating = n.h.rotation != nil || rotBound != nil
}

func (t *Tree) syncInputFocusHandlers(n *node) {
	es := n.elemState
	if es == nil {
		return
	}
	focus, blur := es.inputFocus, es.inputBlur
	if es.inputSource != "" {
		src, keep, onFocus, onBlur := es.inputSource, es.keepInputSource, focus, blur
		focus = func() {
			t.selectInputSource(src)
			if onFocus != nil {
				onFocus()
			}
		}
		blur = func() {
			if !keep {
				t.selectInputSource("")
			}
			if onBlur != nil {
				onBlur()
			}
		}
	}
	if focus == nil && blur == nil && n.h == &noHandlers {
		return
	}
	h := n.ownHandlers()
	h.focus, h.blur = focus, blur
	if h.empty() {
		n.h = &noHandlers
	}
}

func (t *Tree) applyElementProp(cx *Scope, n *node, prop ElementProp) elemDirty {
	switch prop.kind {
	case epStyle:
		s, _ := prop.val.(*Style)
		if t.setElementStyle(n, s) {
			return edRestyle | edRestyleGroup
		}
		return 0
	case epSharedStyle:
		ss, _ := prop.val.(*SharedStyle)
		if t.setElementSharedStyle(n, ss) {
			return edRestyle | edRestyleGroup
		}
		return 0
	case epStateStyle:
		s, _ := prop.val.(*Style)
		var ptr *Style
		if s != nil && !isZeroStyle(s) {
			if ci := cloneCursorHeaders(s.CursorImage); ci != s.CursorImage {
				cp := *s
				cp.CursorImage = ci
				s = &cp
			}
			ptr = t.internStyle(s)
		}
		if t.setElementStateStyle(n, StyleState(prop.num), ptr) {
			return edRestyle | edRestyleGroup
		}
		return 0
	case epSharedStateStyle:
		ss, _ := prop.val.(*SharedStyle)
		if t.setElementStateStyle(n, StyleState(prop.num), ss.ptr()) {
			return edRestyle | edRestyleGroup
		}
		return 0
	case epClass:
		if t.setElementClass(n, prop.str) {
			return edRestyle | edRestyleGroup
		}
		return 0
	case epClassList:
		if t.setElementClassList(n, prop.str) {
			return edRestyle | edRestyleGroup
		}
		return 0

	// Identity, ref and accessibility.
	case epRef:
		r, _ := prop.val.(*Ref)
		t.setRef(n, r)
		return 0
	case epTestID:
		if n.props.TestID == prop.str {
			return 0
		}
		n.ownProps().TestID = prop.str
		return edTouch
	case epRole:
		role := Role(prop.num)
		if role == RoleNone {
			switch n.kind {
			case driver.KindText:
				role = RoleText
			case driver.KindInput:
				role = RoleTextField
			case driver.KindImage:
				role = RoleImage
			}
		}
		if n.props.Role == role {
			return 0
		}
		p := n.ownProps()
		p.Role = role
		if role == RoleStatus && p.LiveRegion == LiveRegionNone {
			p.LiveRegion = LiveRegionPolite
		}
		return edRestyle | edRestyleGroup
	case epLabel:
		if n.props.Label == prop.str {
			return 0
		}
		n.ownProps().Label = prop.str
		return edTouch
	case epHint:
		if n.props.Hint == prop.str {
			return 0
		}
		n.ownProps().Hint = prop.str
		return edTouch
	case epAccessibilityDescription:
		if n.props.Description == prop.str {
			return 0
		}
		n.ownProps().Description = prop.str
		return edTouch
	case epAccessibilityLevel:
		level := int(prop.num)
		if n.props.Level == level {
			return 0
		}
		n.ownProps().Level = level
		return edTouch
	case epAccessibilityPosition:
		pos, _ := prop.val.(AccessibilityPosition)
		if n.props.Position == pos {
			return 0
		}
		n.ownProps().Position = pos
		return edTouch
	case epAccessibilityValue:
		val, _ := prop.val.(AccessibilityValue)
		if n.props.Value == val {
			return 0
		}
		n.ownProps().Value = val
		return edTouch
	case epAccessibilityActions:
		actions, _ := prop.val.([]AccessibilityAction)
		t.updateAccessibilityActions(n, actions)
		return 0
	case epAccessible:
		v := prop.num != 0
		want := driver.Accessible(0)
		if v {
			want = AccessibleYes
			t.hasGroups = true
		}
		if n.props.Accessible == want {
			return 0
		}
		n.ownProps().Accessible = want
		return edTouch
	case epImportantForAccessibility:
		imp := Importance(prop.num)
		var acc driver.Accessible
		switch imp {
		case ImportantNo, ImportantNoHideDescendants:
			acc = driver.AccessibleNo
		case ImportantYes:
			acc = AccessibleYes
			t.hasGroups = true
		}
		hide := imp == ImportantNoHideDescendants
		if n.props.Accessible == acc && n.props.ElementsHidden == hide {
			return 0
		}
		p := n.ownProps()
		p.Accessible = acc
		p.ElementsHidden = hide
		return edTouch
	case epAccessibilityElementsHidden:
		v := prop.num != 0
		if n.props.ElementsHidden == v {
			return 0
		}
		n.ownProps().ElementsHidden = v
		return edTouch
	case epLiveRegion:
		lr := liveRegion(n.props.Role, LiveRegion(prop.num))
		if n.props.LiveRegion == lr {
			return 0
		}
		n.ownProps().LiveRegion = lr
		return edTouch
	case epLabelFor:
		ref, _ := prop.val.(*Ref)
		var by []*Ref
		if n.labels != nil {
			by = n.labels.by
		}
		t.setLabels(n, ref, by)
		return 0
	case epLabelledBy:
		refs, _ := prop.val.([]*Ref)
		var target *Ref
		if n.labels != nil {
			target = n.labels.forRef
		}
		t.setLabels(n, target, refs)
		return 0
	case epDescribedBy:
		refs, _ := prop.val.([]*Ref)
		t.setDescribedBy(n, refs)
		return 0
	case epActiveDescendant:
		ref, _ := prop.val.(*Ref)
		t.setActiveDescendant(n, ref)
		return 0
	case epControls:
		refs, _ := prop.val.([]*Ref)
		t.setControls(n, refs)
		return 0
	case epDisabled:
		v := prop.num != 0
		if n.kind == driver.KindInput {
			if n.input.config.Disabled == v {
				return 0
			}
			n.input.config.Disabled = v
			return edTouch
		}
		if n.props.Disabled == v {
			return 0
		}
		n.ownProps().Disabled = v
		return edRestyle | edRestyleGroup
	case epSelected:
		v := prop.num != 0
		if n.props.Selected == v {
			return 0
		}
		n.ownProps().Selected = v
		return edRestyle | edRestyleGroup
	case epSelectionItem:
		v := prop.num != 0
		if n.props.SelectionItem == v {
			return 0
		}
		n.ownProps().SelectionItem = v
		return edTouch
	case epMultiSelectable:
		v := prop.num != 0
		if n.props.MultiSelectable == v {
			return 0
		}
		n.ownProps().MultiSelectable = v
		return edTouch
	case epChecked:
		v := prop.num != 0
		if n.props.Checked == v {
			return 0
		}
		n.ownProps().Checked = v
		return edRestyle | edRestyleGroup
	case epIndeterminate:
		v := prop.num != 0
		if n.props.Indeterminate == v {
			return 0
		}
		n.ownProps().Indeterminate = v
		return edRestyle | edRestyleGroup
	case epExpanded:
		v := prop.num != 0
		if n.props.Expandable && n.props.Expanded == v {
			return 0
		}
		p := n.ownProps()
		p.Expandable, p.Expanded = true, v
		return edRestyle | edRestyleExpanded | edRestyleGroup
	case epExpandable:
		v := prop.num != 0
		if n.props.Expandable == v && (v || !n.props.Expanded) {
			return 0
		}
		p := n.ownProps()
		p.Expandable = v
		if !v {
			p.Expanded = false
		}
		return edRestyle | edRestyleExpanded | edRestyleGroup
	case epPressed:
		v := prop.num != 0
		if n.props.Pressed == v {
			return 0
		}
		n.ownProps().Pressed = v
		return edRestyle | edRestyleGroup
	case epBusy:
		v := prop.num != 0
		if n.props.Busy == v {
			return 0
		}
		n.ownProps().Busy = v
		return edRestyle | edRestyleGroup
	case epInvalid:
		v := prop.num != 0
		if n.props.Invalid == v {
			return 0
		}
		n.ownProps().Invalid = v
		return edRestyle | edRestyleGroup
	case epPartStates:
		p, _ := prop.val.(PartStates)
		t.partStates(n, p)
		return edRestyle | edRestyleGroup
	case epShowsExpanded:
		v := prop.num != 0
		if n.showsExpanded == v {
			return 0
		}
		n.showsExpanded = v
		return edRestyle | edRestyleExpanded

	// View interaction, layout and platform props.
	case epPointerEvents:
		pe := PointerEvents(prop.num)
		if n.ownPointer == pe && n.props.PointerEvents == pe {
			return 0
		}
		n.ownPointer = pe
		n.ownProps().PointerEvents = pe
		t.pointersMoved = t.pointerStyled
		return edTouch
	case epHitSlop:
		e, _ := prop.val.(Edges)
		if n.props.HitSlop == e {
			return 0
		}
		n.ownProps().HitSlop = e
		return edTouch
	case epDelayLongPress:
		d := time.Duration(prop.num)
		if n.props.DelayLongPress == d {
			return 0
		}
		n.ownProps().DelayLongPress = d
		return edTouch
	case epNoFocus:
		v := prop.num != 0
		if n.props.NoFocus == v && !n.props.Focusable {
			return 0
		}
		p := n.ownProps()
		p.NoFocus = v
		p.Focusable = false
		return edTouch
	case epFocusable:
		v := prop.num != 0
		if n.props.Focusable == v && n.props.NoFocus == !v {
			return 0
		}
		p := n.ownProps()
		p.Focusable = v
		p.NoFocus = !v
		return edRestyle
	case epFocusableAuto:
		if !n.props.Focusable && !n.props.NoFocus {
			return 0
		}
		p := n.ownProps()
		p.Focusable = false
		p.NoFocus = false
		return edRestyle
	case epFocusScope:
		v := prop.num != 0
		if n.props.FocusScope == v {
			return 0
		}
		n.ownProps().FocusScope = v
		return edTouch
	case epNoScrollAnchor:
		v := prop.num != 0
		n.noScrollAnchor = v
		return 0
	case epMatchID:
		if prop.str == "" && n.nodeExtra == &zeroExtra {
			return 0
		}
		if n.match == prop.str {
			return 0
		}
		n.ownExtra().match = prop.str
		return edTouch
	case epResponder:
		r, _ := prop.val.(*Responder)
		if r == nil && n.nodeExtra == &zeroExtra {
			return 0
		}
		if n.responder == r {
			return 0
		}
		n.ownExtra().responder = r
		if r == nil && t.touches.responder == n {
			t.releaseResponder()
		}
		n.syncGestureFlags()
		return edTouch
	case epPanActivation:
		pa, _ := prop.val.(PanActivation)
		if n.props.PanActivation == pa {
			return 0
		}
		n.ownProps().PanActivation = pa
		return edTouch
	case epPanScrollHandoff:
		v := prop.num != 0
		if n.props.PanScrollHandoff == v {
			return 0
		}
		n.ownProps().PanScrollHandoff = v
		return edTouch
	case epPanValues:
		xy, _ := prop.val.(AnimatedXY)
		var b boundValues
		if n.bound != nil {
			b = *n.bound
		}
		b.pan = xy
		t.rebind(n, b)
		n.syncGestureFlags()
		return edTouch
	case epPinchValue:
		v, _ := prop.val.(*AnimatedValue)
		var b boundValues
		if n.bound != nil {
			b = *n.bound
		}
		b.pinch = v
		t.rebind(n, b)
		n.syncGestureFlags()
		return edTouch
	case epRotationValue:
		v, _ := prop.val.(*AnimatedValue)
		var b boundValues
		if n.bound != nil {
			b = *n.bound
		}
		b.rotation = v
		t.rebind(n, b)
		n.syncGestureFlags()
		return edTouch
	case epSelectableView:
		v := prop.num != 0
		if n.props.SelectionArea == v {
			return 0
		}
		n.ownProps().SelectionArea = v
		return edTouch
	case epSelectionActions:
		actions, _ := prop.val.([]SelectionAction)
		t.updateSelectionActions(n, actions)
		return 0
	case epSelectionBlock:
		block, _ := prop.val.(*SelectionBlock)
		setSelectionBlock(n, block, nil)
		return 0
	case epTooltip:
		tip, _ := prop.val.(Node)
		if tip == nil {
			t.clearTooltip(n)
			return 0
		}
		t.clearTooltip(n)
		tipScope := cx.Child()
		t.mountTooltip(tipScope, n, tip)
		if n.tip != nil {
			n.tip.cx = tipScope
		}
		return edTouch
	case epEdgeBar:
		bar, _ := prop.val.(EdgeBar)
		if bar.Scroll == nil {
			if n.nodeExtra != &zeroExtra && n.nodeExtra.edgeBar != nil {
				n.nodeExtra.edgeBar = nil
				return edTouch
			}
			return 0
		}
		cp := bar
		n.ownExtra().edgeBar = &cp
		if !slices.Contains(t.edgeBars, n) {
			t.edgeBars = append(t.edgeBars, n)
		}
		return edTouch
	case epWebHref:
		href := (WebViewProps{Href: prop.str}).href(n.owner)
		if n.props.Href == href {
			return 0
		}
		n.ownProps().Href = href
		return edTouch
	case epIOSBackdropMaterial:
		m := driver.BackdropMaterial(prop.num)
		if m == 0 && n.nodeExtra == &zeroExtra {
			return 0
		}
		if n.material == m {
			return 0
		}
		n.ownExtra().material = m
		return edTouch
	case epAndroidRipple:
		r, _ := prop.val.(*Ripple)
		if n.props.Ripple == r {
			return 0
		}
		n.ownProps().Ripple = r
		return edTouch
	case epAndroidElevation:
		e := Points(math.Float32frombits(uint32(prop.num)))
		if e == 0 && n.nodeExtra == &zeroExtra {
			return 0
		}
		if n.elevation == e {
			return 0
		}
		n.ownExtra().elevation = e
		return edTouch
	case epDesktopWindowDrag:
		d := WindowDrag(prop.num)
		if n.props.WindowDrag == d {
			return 0
		}
		n.ownProps().WindowDrag = d
		return edTouch
	case epDesktopDragFiles:
		files, _ := prop.val.([]string)
		move := prop.num != 0
		t.setDragFiles(n, files)
		if n.props.DragFilesMove != move {
			n.ownProps().DragFilesMove = move
			return edTouch
		}
		return 0
	case epDesktopDropValueTypes:
		types, _ := prop.val.([]string)
		var ptr *[]string
		if len(types) > 0 {
			cp := slices.Clone(types)
			ptr = &cp
		}
		n.ownProps().DropValueTypes = ptr
		return edTouch
	case epDesktopDropValueActions:
		a := driver.DragActions(prop.num)
		if n.props.DropValueActions == a {
			return 0
		}
		n.ownProps().DropValueActions = a
		return edTouch

	// Event handlers.
	case epOnPress:
		fn, _ := prop.val.(func(PressEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.press = fn })
	case epOnLongPress:
		fn, _ := prop.val.(func(PressEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.longPress = fn })
	case epOnPressDown:
		fn, _ := prop.val.(func(PressEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.pressDown = fn })
	case epOnPressUp:
		fn, _ := prop.val.(func(PressEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.pressUp = fn })
	case epOnMouseEnter:
		fn, _ := prop.val.(func(MouseEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.mouseEnter = fn })
	case epOnMouseLeave:
		fn, _ := prop.val.(func(MouseEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.mouseLeave = fn })
	case epOnMouseMove:
		fn, _ := prop.val.(func(MouseEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.mouseMove = fn })
	case epOnMouseDown:
		fn, _ := prop.val.(func(MouseButtonEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.mouseDown = fn })
	case epOnMouseUp:
		fn, _ := prop.val.(func(MouseButtonEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.mouseUp = fn })
	case epOnPointerDelta:
		fn, _ := prop.val.(func(dx, dy float64))
		return setHandler(n, fn == nil, func(h *handlers) { h.pointerDelta = fn })
	case epOnPointerUnlock:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.pointerUnlock = fn })
	case epOnContextMenu:
		fn, _ := prop.val.(func(ContextMenuEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.contextMenu = fn })
	case epOnTouch:
		fn, _ := prop.val.(func(TouchEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.touch = fn })
	case epOnTouchCapture:
		fn, _ := prop.val.(func(TouchEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.touchCapture = fn })
	case epOnFocus:
		fn, _ := prop.val.(func())
		if n.kind == driver.KindInput && n.elemState != nil && n.elemState.inputSource != "" {
			n.elemState.inputFocus = fn
			t.syncInputFocusHandlers(n)
			return edTouch
		}
		if n.kind == driver.KindInput && n.elemState != nil {
			n.elemState.inputFocus = fn
		}
		return setHandler(n, fn == nil, func(h *handlers) { h.focus = fn })
	case epOnBlur:
		fn, _ := prop.val.(func())
		if n.kind == driver.KindInput && n.elemState != nil && n.elemState.inputSource != "" {
			n.elemState.inputBlur = fn
			t.syncInputFocusHandlers(n)
			return edTouch
		}
		if n.kind == driver.KindInput && n.elemState != nil {
			n.elemState.inputBlur = fn
		}
		return setHandler(n, fn == nil, func(h *handlers) { h.blur = fn })
	case epOnFocusIn:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.focusIn = fn })
	case epOnFocusOut:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.focusOut = fn })
	case epOnKeyDown:
		fn, _ := prop.val.(func(KeyEvent) bool)
		return setHandler(n, fn == nil, func(h *handlers) { h.keyDown = fn })
	case epOnKeyUp:
		fn, _ := prop.val.(func(KeyEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.keyUp = fn })
	case epOnLayout:
		fn, _ := prop.val.(func(Bounds))
		return setHandler(n, fn == nil, func(h *handlers) { h.layout = fn })
	case epOnTransitionEnd:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.transitionEnd = fn })
	case epOnPan:
		fn, _ := prop.val.(func(PanEvent))
		d := setHandler(n, fn == nil, func(h *handlers) { h.pan = fn })
		n.syncGestureFlags()
		return d
	case epOnPinch:
		fn, _ := prop.val.(func(GestureEvent))
		d := setHandler(n, fn == nil, func(h *handlers) { h.pinch = fn })
		n.syncGestureFlags()
		return d
	case epOnRotation:
		fn, _ := prop.val.(func(GestureEvent))
		d := setHandler(n, fn == nil, func(h *handlers) { h.rotation = fn })
		n.syncGestureFlags()
		return d
	case epOnWheel:
		fn, _ := prop.val.(func(WheelEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.wheel = fn })
	case epOnFileDrop:
		fn, _ := prop.val.(func([]string))
		return setHandler(n, fn == nil, func(h *handlers) { h.fileDrop = fn })
	case epOnFileDragEnter:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.fileEnter = fn })
	case epOnFileDragLeave:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.fileLeave = fn })
	case epOnTextSelection:
		fn, _ := prop.val.(func(TextSelection))
		return setHandler(n, fn == nil, func(h *handlers) { h.textSelection = fn })
	case epOnSelectionAction:
		fn, _ := prop.val.(func(string))
		return setHandler(n, fn == nil, func(h *handlers) { h.selectionAction = fn })
	case epOnAccessibilityAction:
		fn, _ := prop.val.(func(string))
		return setHandler(n, fn == nil, func(h *handlers) { h.action = fn })
	case epOnDragFilesEnd:
		fn, _ := prop.val.(func(DragOperation))
		return setHandler(n, fn == nil, func(h *handlers) { h.dragFilesEnd = fn })
	case epOnValueDragEnter:
		fn, _ := prop.val.(func(ValueDropEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.valueEnter = fn })
	case epOnValueDragMove:
		fn, _ := prop.val.(func(ValueDropEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.valueMove = fn })
	case epOnValueDragLeave:
		fn, _ := prop.val.(func(ValueDropEvent))
		return setHandler(n, fn == nil, func(h *handlers) { h.valueLeave = fn })
	case epOnValueDrop:
		fn, _ := prop.val.(func(ValueDropEvent))
		d := setHandler(n, fn == nil, func(h *handlers) { h.valueDrop = fn })
		accepts := fn != nil
		if n.props.AcceptsValueDrop != accepts {
			n.ownProps().AcceptsValueDrop = accepts
			d |= edTouch
		}
		return d

	// Text props.
	case epText:
		if n.kind != driver.KindText {
			return 0
		}
		t.setElementText(n, prop.str)
		return 0
	case epSpans:
		if n.kind != driver.KindText {
			return 0
		}
		spans, _ := prop.val.([]Span)
		t.setElementSpans(cx, n, spans)
		return 0
	case epMaxLines:
		if n.kind != driver.KindText {
			return 0
		}
		v := int(prop.num)
		if n.text.maxLines == v {
			return 0
		}
		n.text.maxLines = v
		n.text.stale = true
		t.markResolve(n)
		return 0
	case epEllipsizeMode:
		if n.kind != driver.KindText {
			return 0
		}
		m := EllipsizeMode(prop.num)
		if n.text.ellipsize == m {
			return 0
		}
		n.text.ellipsize = m
		n.text.stale = true
		t.markResolve(n)
		return 0
	case epNoFontScaling:
		v := prop.num != 0
		switch n.kind {
		case driver.KindText:
			if n.text.noScale == v {
				return 0
			}
			n.text.noScale = v
			n.text.stale = true
			t.markResolve(n)
		case driver.KindInput:
			if n.input.noScale == v {
				return 0
			}
			n.input.noScale = v
			t.markResolve(n)
		}
		return 0
	case epMaxFontSizeMultiplier:
		m := math.Float32frombits(uint32(prop.num))
		switch n.kind {
		case driver.KindText:
			if n.text.maxScale == m {
				return 0
			}
			n.text.maxScale = m
			n.text.stale = true
			t.markResolve(n)
		case driver.KindInput:
			if n.input.maxScale == m {
				return 0
			}
			n.input.maxScale = m
			t.markResolve(n)
		}
		return 0
	case epAdjustsFontSizeToFit:
		if n.kind != driver.KindText {
			return 0
		}
		v := prop.num != 0
		if n.text.fit == v {
			return 0
		}
		n.text.fit = v
		if n.text.minScale == 0 {
			n.text.minScale = 0.1
		}
		n.text.dropTextLayout()
		n.text.resent = true
		n.text.stale = true
		t.markResolve(n)
		return 0
	case epMinimumFontScale:
		if n.kind != driver.KindText {
			return 0
		}
		s := max(math.Float32frombits(uint32(prop.num)), 0.1)
		if n.text.minScale == s {
			return 0
		}
		n.text.minScale = s
		n.text.dropTextLayout()
		n.text.resent = true
		n.text.stale = true
		t.markResolve(n)
		return 0
	case epSelectableText:
		if n.kind != driver.KindText {
			return 0
		}
		s := Selectable(prop.num)
		if n.text.selectable == s && n.props.Selectable == s {
			return 0
		}
		n.text.selectable = s
		n.ownProps().Selectable = s
		return edTouch
	case epOnTextLayout:
		if n.kind != driver.KindText {
			return 0
		}
		fn, _ := prop.val.(func([]TextLine))
		n.text.lines = fn
		return edTouch

	// Scroll props.
	case epHorizontal:
		if n.kind != driver.KindScroll {
			return 0
		}
		v := prop.num != 0
		if n.scroll.config.Horizontal == v {
			return 0
		}
		n.scroll.config.Horizontal = v
		return edRestyle | edLayout
	case epNoShrink:
		if n.kind != driver.KindScroll {
			return 0
		}
		v := prop.num != 0
		if !v && (n.elemState == nil || !n.elemState.noShrink) {
			return 0
		}
		es := n.ownElemState()
		if es.noShrink == v {
			return 0
		}
		es.noShrink = v
		t.syncElementBase(n)
		return edRestyle | edRestyleGroup
	case epHideIndicator:
		v := prop.num != 0
		switch n.kind {
		case driver.KindScroll:
			sc := n.scroll
			sc.hideIndicator = v
			sc.config.HideIndicator = v || sc.config.HideIndicator && sc.barHost != nil
			t.refreshBar(n)
			return edTouch
		case driver.KindInput:
			in := n.input
			in.hideIndicator = v
			in.config.HideIndicator = in.config.Multiline && (v || in.config.HideIndicator && in.barHost != nil)
			t.refreshBar(n)
			return edTouch
		}
		return 0
	case epScrollbar:
		bar, _ := prop.val.(ScrollbarMaker)
		switch n.kind {
		case driver.KindScroll:
			n.scroll.ownBar = bar
			t.refreshBar(n)
			return edTouch
		case driver.KindInput:
			n.input.ownBar = bar
			t.refreshBar(n)
			return edTouch
		}
		return 0
	case epScrollBehavior:
		if n.kind != driver.KindScroll {
			return 0
		}
		b, _ := prop.val.(ScrollBehavior)
		if b.Equal(&n.scroll.config.Behavior) {
			return 0
		}
		n.scroll.config.Behavior = b
		return edTouch
	case epContentOffset:
		if n.kind != driver.KindScroll {
			return 0
		}
		pt, _ := prop.val.(Point)
		if n.created || pt == n.scroll.start {
			return 0
		}
		n.scroll.start = pt
		if pt != (Point{}) {
			t.scrollTo(n, pt, false)
		}
		return 0
	case epAnchorContent:
		if n.kind != driver.KindScroll {
			return 0
		}
		v := prop.num != 0
		if v {
			if !slices.Contains(t.anchoredScrolls, n) {
				t.anchoredScrolls = append(t.anchoredScrolls, n)
			}
		} else {
			for i, s := range t.anchoredScrolls {
				if s == n {
					t.anchoredScrolls = append(t.anchoredScrolls[:i], t.anchoredScrolls[i+1:]...)
					break
				}
			}
		}
		return 0
	case epEdgeEffects:
		if n.kind != driver.KindScroll {
			return 0
		}
		e, _ := prop.val.(EdgeEffects)
		if n.scroll.effects == e {
			return 0
		}
		n.scroll.effects = e
		return edTouch
	case epRefreshing:
		if n.kind != driver.KindScroll {
			return 0
		}
		v := prop.num != 0
		if n.scroll.config.Refreshing == v {
			return 0
		}
		n.scroll.config.Refreshing = v
		return edTouch
	case epMinZoomScale:
		if n.kind != driver.KindScroll {
			return 0
		}
		c := &n.scroll.config
		c.MinZoomScale = zoomOr(math.Float32frombits(uint32(prop.num)), 1)
		c.MaxZoomScale = max(c.MaxZoomScale, c.MinZoomScale)
		c.ZoomScale = c.ClampZoom(c.ZoomScale)
		n.scroll.zoom = c.ZoomScale
		return edTouch
	case epMaxZoomScale:
		if n.kind != driver.KindScroll {
			return 0
		}
		c := &n.scroll.config
		c.MaxZoomScale = max(zoomOr(math.Float32frombits(uint32(prop.num)), 1), c.MinZoomScale)
		c.ZoomScale = c.ClampZoom(c.ZoomScale)
		n.scroll.zoom = c.ZoomScale
		return edTouch
	case epZoomScale:
		if n.kind != driver.KindScroll {
			return 0
		}
		c := &n.scroll.config
		z := c.ClampZoom(zoomOr(math.Float32frombits(uint32(prop.num)), 1))
		if c.ZoomScale == z {
			return 0
		}
		c.ZoomScale = z
		n.scroll.zoom = z
		return edTouch
	case epNoBouncesZoom:
		if n.kind != driver.KindScroll {
			return 0
		}
		v := prop.num != 0
		if n.scroll.config.NoBouncesZoom == v {
			return 0
		}
		n.scroll.config.NoBouncesZoom = v
		return edTouch
	case epNoPinchZoom:
		if n.kind != driver.KindScroll {
			return 0
		}
		v := prop.num != 0
		if n.scroll.config.NoPinchZoom == v {
			return 0
		}
		n.scroll.config.NoPinchZoom = v
		return edTouch
	case epCenterContent:
		if n.kind != driver.KindScroll {
			return 0
		}
		v := prop.num != 0
		if n.scroll.config.CenterContent == v {
			return 0
		}
		n.scroll.config.CenterContent = v
		return edTouch
	case epScrollOffsetValues:
		if n.kind != driver.KindScroll {
			return 0
		}
		xy, _ := prop.val.(AnimatedXY)
		var b boundValues
		if n.bound != nil {
			b = *n.bound
		}
		b.scroll = xy
		t.rebind(n, b)
		return edTouch
	case epPullValue:
		if n.kind != driver.KindScroll {
			return 0
		}
		v, _ := prop.val.(*AnimatedValue)
		var b boundValues
		if n.bound != nil {
			b = *n.bound
		}
		b.pull = v
		t.rebind(n, b)
		return edTouch
	case epScrollEventThrottle:
		if n.kind != driver.KindScroll {
			return 0
		}
		n.scroll.on.throttle = time.Duration(prop.num)
		return 0
	case epOnScroll:
		fn, _ := prop.val.(func(ScrollEvent))
		switch n.kind {
		case driver.KindScroll:
			n.scroll.on.onScroll = fn
			var wrapped func(Point)
			if fn != nil {
				wrapped = func(p Point) { fn(n.scrollEvent(p)) }
			}
			return setHandler(n, wrapped == nil, func(h *handlers) { h.scroll = wrapped })
		case driver.KindInput:
			n.input.onScroll = fn
			return edTouch
		}
		return 0
	case epOnScrollDragStart:
		if n.kind != driver.KindScroll {
			return 0
		}
		n.scroll.on.onDragStart, _ = prop.val.(func(ScrollEvent))
		return edTouch
	case epOnScrollDragEnd:
		if n.kind != driver.KindScroll {
			return 0
		}
		n.scroll.on.onDragEnd, _ = prop.val.(func(ScrollEvent))
		return edTouch
	case epOnMomentumStart:
		if n.kind != driver.KindScroll {
			return 0
		}
		n.scroll.on.onMomentum, _ = prop.val.(func(ScrollEvent))
		return edTouch
	case epOnMomentumEnd:
		if n.kind != driver.KindScroll {
			return 0
		}
		n.scroll.on.onMomentumEnd, _ = prop.val.(func(ScrollEvent))
		return edTouch
	case epOnScrollEnd:
		if n.kind != driver.KindScroll {
			return 0
		}
		n.scroll.on.onScrollEnd, _ = prop.val.(func(ScrollEvent))
		return edTouch
	case epOnRefresh:
		if n.kind != driver.KindScroll {
			return 0
		}
		fn, _ := prop.val.(func())
		n.scroll.on.onRefresh = fn
		n.scroll.config.Refreshable = fn != nil
		return edTouch

	// Input props.
	case epInputValue:
		if n.kind != driver.KindInput {
			return 0
		}
		in := n.input
		val := prop.str
		in.value = val
		in.valueFn = func() string { return val }
		if in.suggest != nil {
			in.suggest.sync(in.value)
		}
		t.markResolve(n)
		return edTouch
	case epInputUncontrolled:
		if n.kind != driver.KindInput {
			return 0
		}
		n.input.valueFn = nil
		return edTouch
	case epDefaultValue:
		if n.kind != driver.KindInput || n.created {
			return 0
		}
		if n.input.valueFn == nil {
			n.input.value = prop.str
			if n.input.suggest != nil {
				n.input.suggest.sync(n.input.value)
			}
			t.markResolve(n)
			return edTouch
		}
		return 0
	case epPlaceholder:
		if n.kind != driver.KindInput {
			return 0
		}
		if n.input.config.Placeholder == prop.str {
			return 0
		}
		n.input.config.Placeholder = prop.str
		t.markResolve(n)
		return edTouch
	case epMasked:
		if n.kind != driver.KindInput {
			return 0
		}
		v := prop.num != 0
		if n.input.config.Masked == v {
			return 0
		}
		n.input.config.Masked = v
		return edTouch
	case epReadonly:
		if n.kind != driver.KindInput {
			return 0
		}
		v := prop.num != 0
		if n.input.config.Readonly == v {
			return 0
		}
		n.input.config.Readonly = v
		return edTouch
	case epKeyboardType:
		if n.kind != driver.KindInput {
			return 0
		}
		kt := KeyboardType(prop.num)
		if n.input.config.KeyboardType == kt {
			return 0
		}
		n.input.config.KeyboardType = kt
		return edTouch
	case epKeyboardAppearance:
		if n.kind != driver.KindInput {
			return 0
		}
		ka := KeyboardAppearance(prop.num)
		if n.input.config.KeyboardAppearance == ka {
			return 0
		}
		n.input.config.KeyboardAppearance = ka
		return edTouch
	case epAutoFocus:
		if n.kind != driver.KindInput || n.created {
			return 0
		}
		n.input.autoFocus = prop.num != 0
		return edTouch
	case epMultiline:
		if n.kind != driver.KindInput {
			return 0
		}
		v := prop.num != 0
		in := n.input
		if in.config.Multiline == v {
			return 0
		}
		in.config.Multiline = v
		in.config.HideIndicator = v && (in.hideIndicator || in.config.HideIndicator && in.barHost != nil)
		t.refreshBar(n)
		t.markResolve(n)
		return edTouch | edLayout
	case epMaxLength:
		if n.kind != driver.KindInput {
			return 0
		}
		ml := max(int(prop.num), 0)
		if n.input.config.MaxLength == ml {
			return 0
		}
		n.input.config.MaxLength = ml
		return edTouch
	case epReturnKeyType:
		if n.kind != driver.KindInput {
			return 0
		}
		rk := ReturnKeyType(prop.num)
		if n.input.config.ReturnKey == rk {
			return 0
		}
		n.input.config.ReturnKey = rk
		return edTouch
	case epSubmitBehavior:
		if n.kind != driver.KindInput {
			return 0
		}
		sb := SubmitBehavior(prop.num)
		if n.input.config.SubmitBehavior == sb {
			return 0
		}
		n.input.config.SubmitBehavior = sb
		return edTouch
	case epAutoCapitalize:
		if n.kind != driver.KindInput {
			return 0
		}
		ac := AutoCapitalize(prop.num)
		if n.input.config.AutoCapitalize == ac {
			return 0
		}
		n.input.config.AutoCapitalize = ac
		return edTouch
	case epNoAutoCorrect:
		if n.kind != driver.KindInput {
			return 0
		}
		v := prop.num != 0
		if n.input.config.NoAutoCorrect == v {
			return 0
		}
		n.input.config.NoAutoCorrect = v
		return edTouch
	case epAutoComplete:
		if n.kind != driver.KindInput {
			return 0
		}
		ac := AutoComplete(prop.num)
		if n.input.config.AutoComplete == ac {
			return 0
		}
		n.input.config.AutoComplete = ac
		return edTouch
	case epInputSource:
		if n.kind != driver.KindInput {
			return 0
		}
		keep := prop.num != 0
		if prop.str == "" && !keep && n.elemState == nil {
			return 0
		}
		es := n.ownElemState()
		if es.inputSource == "" && n.h != &noHandlers {
			es.inputFocus, es.inputBlur = n.h.focus, n.h.blur
		}
		es.inputSource, es.keepInputSource = prop.str, keep
		t.syncInputFocusHandlers(n)
		return edTouch
	case epHideCaret:
		if n.kind != driver.KindInput {
			return 0
		}
		v := prop.num != 0
		if n.input.config.HideCaret == v {
			return 0
		}
		n.input.config.HideCaret = v
		return edTouch
	case epCompositionBox:
		if n.kind != driver.KindInput {
			return 0
		}
		b, _ := prop.val.(Bounds)
		if n.input.config.CompositionBox == b {
			return 0
		}
		n.input.config.CompositionBox = b
		return edTouch
	case epSelectedRange:
		if n.kind != driver.KindInput {
			return 0
		}
		r, _ := prop.val.(TextRange)
		t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemSelection, ID: n.id, Selection: r})
		t.changed = true
		return 0
	case epInputAccessoryViewID:
		if n.kind != driver.KindInput {
			return 0
		}
		if n.input.accessory == prop.str {
			return 0
		}
		n.input.accessory = prop.str
		return edTouch
	case epSuggest:
		if n.kind != driver.KindInput {
			return 0
		}
		s, _ := prop.val.(*Suggest)
		in := n.input
		if was := in.suggest; was != nil && was != s {
			was.unbind(n)
		}
		in.suggest = s
		if s != nil {
			s.bind(t, n)
			if in.selection == nil {
				in.selection = func(TextRange) {}
			}
			if in.caret == nil {
				in.caret = func(CaretEvent) {}
			}
			if in.composition == nil {
				in.composition = func(Composition) {}
			}
			s.sync(in.value)
		}
		return edTouch
	case epPasteBehavior:
		if n.kind != driver.KindInput {
			return 0
		}
		pb := PasteBehavior(prop.num)
		if n.input.config.PasteBehavior == pb {
			return 0
		}
		n.input.config.PasteBehavior = pb
		return edTouch
	case epOnChange:
		if n.kind != driver.KindInput {
			return 0
		}
		fn, _ := prop.val.(func(string))
		return setHandler(n, fn == nil, func(h *handlers) { h.change = fn })
	case epOnSubmit:
		if n.kind != driver.KindInput {
			return 0
		}
		fn, _ := prop.val.(func(string))
		return setHandler(n, fn == nil, func(h *handlers) { h.submit = fn })
	case epOnSelectionChange:
		if n.kind != driver.KindInput {
			return 0
		}
		fn, _ := prop.val.(func(TextRange))
		if fn == nil && n.input.suggest != nil {
			fn = func(TextRange) {}
		}
		n.input.selection = fn
		return edTouch
	case epOnKeyPress:
		if n.kind != driver.KindInput {
			return 0
		}
		n.input.keyPress, _ = prop.val.(func(string))
		return edTouch
	case epOnCompositionChange:
		if n.kind != driver.KindInput {
			return 0
		}
		fn, _ := prop.val.(func(Composition))
		if fn == nil && n.input.suggest != nil {
			fn = func(Composition) {}
		}
		n.input.composition = fn
		return edTouch
	case epOnContentSizeChange:
		if n.kind != driver.KindInput {
			return 0
		}
		n.input.contentSize, _ = prop.val.(func(Size))
		return edTouch
	case epOnCaretMove:
		if n.kind != driver.KindInput {
			return 0
		}
		fn, _ := prop.val.(func(CaretEvent))
		if fn == nil && n.input.suggest != nil {
			fn = func(CaretEvent) {}
		}
		n.input.caret = fn
		return edTouch
	case epOnPaste:
		if n.kind != driver.KindInput {
			return 0
		}
		n.input.paste, _ = prop.val.(func(PasteEvent))
		return edTouch
	case epOnEditAction:
		if n.kind != driver.KindInput {
			return 0
		}
		n.input.editAction, _ = prop.val.(func(EditAction))
		return edTouch
	case epOnTextCommand:
		if n.kind != driver.KindInput {
			return 0
		}
		fn, _ := prop.val.(func(string))
		n.input.textCommand = fn
		n.input.config.ReportTextCommands = fn != nil
		return edTouch
	case epOnCaretDrag:
		if n.kind != driver.KindInput {
			return 0
		}
		fn, _ := prop.val.(func(CaretDrag))
		n.input.caretDrag = fn
		n.input.config.ReportCaretDrag = fn != nil
		return edTouch

	// Image props.
	case epImageSource:
		if n.kind != driver.KindImage {
			return 0
		}
		src, _ := prop.val.(ImageSource)
		src = cloneImageSource(src)
		var dirty elemDirty = edTouch
		if naturalOf(src) != naturalOf(n.image.config.Source) {
			dirty |= edLayout
		}
		n.image.config.Source = src
		return dirty
	case epImagePlaceholder:
		if n.kind != driver.KindImage {
			return 0
		}
		src, _ := prop.val.(ImageSource)
		n.image.config.Placeholder = cloneImageSource(src)
		return edTouch
	case epResizeMode:
		if n.kind != driver.KindImage {
			return 0
		}
		m := ResizeMode(prop.num)
		if n.image.config.ResizeMode == m {
			return 0
		}
		n.image.config.ResizeMode = m
		return edTouch
	case epImageSampling:
		if n.kind != driver.KindImage {
			return 0
		}
		s := ImageSampling(prop.num)
		if n.image.config.Sampling == s {
			return 0
		}
		n.image.config.Sampling = s
		return edTouch
	case epBlurRadius:
		if n.kind != driver.KindImage {
			return 0
		}
		r := Points(math.Float32frombits(uint32(prop.num)))
		if n.image.config.BlurRadius == r {
			return 0
		}
		n.image.config.BlurRadius = r
		return edTouch
	case epFadeDuration:
		if n.kind != driver.KindImage {
			return 0
		}
		d := time.Duration(prop.num)
		if n.image.config.FadeDuration == d {
			return 0
		}
		n.image.config.FadeDuration = d
		return edTouch
	case epMaxPixels:
		if n.kind != driver.KindImage {
			return 0
		}
		mp := int(prop.num)
		if n.image.config.MaxPixels == mp {
			return 0
		}
		n.image.config.MaxPixels = mp
		return edTouch
	case epStill:
		if n.kind != driver.KindImage {
			return 0
		}
		v := prop.num != 0
		if n.image.config.Still == v {
			return 0
		}
		n.image.config.Still = v
		return edTouch
	case epHitTestAlpha:
		if n.kind != driver.KindImage {
			return 0
		}
		a := alphaThreshold(math.Float32frombits(uint32(prop.num)))
		if n.image.config.HitTestAlpha == a {
			return 0
		}
		n.image.config.HitTestAlpha = a
		return edTouch
	case epOnLoadStart:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.loadStart = fn })
	case epOnProgress:
		fn, _ := prop.val.(func(int64, int64))
		return setHandler(n, fn == nil, func(h *handlers) { h.progress = fn })
	case epOnLoad:
		fn, _ := prop.val.(func(Size))
		return setHandler(n, fn == nil, func(h *handlers) { h.load = fn })
	case epOnError:
		fn, _ := prop.val.(func(error))
		return setHandler(n, fn == nil, func(h *handlers) { h.loadError = fn })
	case epOnLoadEnd:
		fn, _ := prop.val.(func())
		return setHandler(n, fn == nil, func(h *handlers) { h.loadEnd = fn })
	}
	return 0
}

func setHandler(n *node, clearing bool, set func(*handlers)) elemDirty {
	if clearing && n.h == &noHandlers {
		return 0
	}
	h := n.ownHandlers()
	set(h)
	if h.empty() {
		n.h = &noHandlers
	}
	return edTouch
}
