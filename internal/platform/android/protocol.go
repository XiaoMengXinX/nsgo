package android

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/desktop/locales"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// This file holds what builds on every system: the protocol's encoding and
// the encoders of animations, so tests can check them against the Java
// runtime on a machine with a JDK.

// maxMessage is the largest payload Java's reader takes (Protocol.MAX_MESSAGE_SIZE); it ends the process on a longer one as on a corrupt pipe, so the writer refuses it instead.
const maxMessage = 64 << 20

// webProcessGoneDomain is the domain WebNode.java reports a web view's renderer process being gone under (WebNode.GONE_DOMAIN).
const webProcessGoneDomain = "android.webkit.RenderProcessGoneDetail"

// webEngineMissingDomain is the domain WebNode.java reports a system without a WebView provider under, with what it lacks as the text (WebNode.MISSING_DOMAIN).
const webEngineMissingDomain = "android.webkit.WebViewFactory"

// checkMessage reports an error for a message of kind whose payload is n bytes, more than Java reads.
func checkMessage(kind byte, n int) error {
	if n > maxMessage {
		return fmt.Errorf("a message (kind %d) of %d bytes is over the %d MiB the Android runtime reads", kind, n, maxMessage>>20)
	}
	return nil
}

// readFramePayload reads a size-byte message payload from r, reusing *scratch when
// scratch is non-nil, reuse is true, and size <= 4096.
func readFramePayload(r *bufio.Reader, size uint32, scratch *[]byte, reuse bool) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	var payload []byte
	if scratch != nil && reuse && size <= 4096 {
		if cap(*scratch) < int(size) {
			*scratch = make([]byte, size)
		}
		payload = (*scratch)[:size]
	} else {
		payload = make([]byte, size)
	}
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return payload, nil
}

// maxShaderPixels is the most bytes of shader pixels a batch carries, leaving room in its message for the rest of the batch (maxMessage). An image over it never goes.
const maxShaderPixels = maxMessage / 2

// shaderPixels says which images of a shader item send their bytes, given the copies Java holds (sent) and the bytes the batch has left for pixels (budget). It returns which images send their bytes, what Java holds after the batch, the remaining budget and whether a follow-up batch needs to send any new copy.
func shaderPixels(images []driver.ImageSource, sent []*image.RGBA, budget int) (fresh []bool, held []*image.RGBA, left int, deferred bool) {
	fresh = make([]bool, len(images))
	held = make([]*image.RGBA, len(images))
	for i, img := range images {
		var had *image.RGBA
		if i < len(sent) {
			had = sent[i]
		}
		px := img.Pixels
		held[i] = px
		if px == nil || px == had {
			continue
		}
		n := 4 * px.Rect.Dx() * px.Rect.Dy()
		if n > maxShaderPixels {
			// writeShader leaves it out and logs it.
			fresh[i] = true
			continue
		}
		if n > budget {
			held[i] = had
			deferred = true
			continue
		}
		fresh[i] = true
		budget -= n
	}
	return fresh, held, budget, deferred
}

// Native components on Android depart from NSH's, whose components are
// Java objects the embedding app registers: the Go process cannot make
// Android views, so a component's View returns the fully qualified name
// of an android.view.View subclass, such as "android.widget.SeekBar".
// The runtime builds it by reflection with its (Context) constructor,
// sets each prop by calling its public one-argument set method (prop
// "rating" calls setRating) with the JSON value coerced to the parameter,
// runs a command by calling the public method of that name with the
// arguments, reports the view's measured size as EventNativeSize and
// reports each callback of the listeners its class declares (its own
// setOn…Listener methods, not View's) as an event named after the
// callback, its arguments in a JSON array. The Go component sees every
// prop and command too, and may implement core.AndroidPropMapper and
// core.AndroidEventMapper to translate them.

// batchAnimation returns the layout animation of a batch for a runtime without featItemMotion, which reads it for the whole batch: what the first view to appear and the first to leave do, and an Update only where such a runtime needs one, to move a match or to follow the keyboard, as its frames carry their own transitions but it moves every frame on an Update.
func batchAnimation(items []driver.MountItem) *driver.LayoutAnimation {
	var a driver.LayoutAnimation
	for i := range items {
		it := &items[i]
		tr := it.Transition()
		if tr == nil {
			continue
		}
		switch {
		case it.Kind == driver.ItemInsert && a.Create == nil:
			a.Create = tr
		case it.Kind == driver.ItemDelete && a.Delete == nil:
			a.Delete = tr
		case it.Kind == driver.ItemMatch, it.Kind == driver.ItemFrame && tr.Curve == driver.LayoutKeyboard && a.Update == nil:
			a.Update = tr
		}
	}
	if a.Create == nil && a.Update == nil && a.Delete == nil {
		return nil
	}
	return &a
}

// writeLayoutAnimation writes a batch's layout animation: whether there
// is one, then each phase as LayoutTransition.read reads it.
func writeLayoutAnimation(w *writer, a *driver.LayoutAnimation) {
	if a == nil {
		w.byte(0)
		return
	}
	w.byte(1)
	for _, tr := range [...]*driver.LayoutTransition{a.Create, a.Update, a.Delete} {
		writeLayoutTransition(w, tr)
	}
}

// frameContinues stands for a frame's transition when the frame goes on with the motion its view is in (driver.LayoutContinue).
const frameContinues = 2

// writeLayoutTransition writes a layout animation's phase or an item's
// transition: whether there is one, then what LayoutTransition.read reads.
func writeLayoutTransition(w *writer, tr *driver.LayoutTransition) {
	if tr == nil {
		w.byte(0)
		return
	}
	w.byte(1)
	w.byte(byte(tr.Curve))
	w.float(tr.Damping)
	w.floats(tr.Bezier.X1, tr.Bezier.Y1, tr.Bezier.X2, tr.Bezier.Y2)
	w.byte(byte(tr.Property))
	w.u64(uint64(tr.Duration))
	w.u64(uint64(tr.Delay))
	w.u64(uint64(tr.Response))
	w.f64(tr.DampingRatio)
}

// writeKeyframes writes the steps that Keyframes.read loads and eases between,
// including the trailing frame-rate cap in Hz (0 for display rate).
func writeKeyframes(w *writer, a driver.KeyframeAnimation) {
	writeKeyframesWith(w, a, true, true)
}

// writeKeyframesWith writes a keyframe animation, appending a.FrameRate only
// when the runtime negotiated featKeyframeFrameRate so older prebuilt runtimes
// keep reading the prior wire format.
func writeKeyframesWith(w *writer, a driver.KeyframeAnimation, sendFrameRate, sendFill bool) {
	d, frames := a.Cycle()
	if len(frames) > 255 {
		last := frames[len(frames)-1]
		frames = append(frames[:254:254], last)
	}
	w.u32(uint32(max(d.Milliseconds(), 0)))
	w.u32(uint32(max(a.Delay.Milliseconds(), 0)))
	w.u32(uint32(max(a.Iterations, 0)))
	w.byte(byte(len(frames)))
	for _, k := range frames {
		w.floats(k.Offset, k.Opacity, k.Scale, k.Rotate, k.TranslateX, k.TranslateY, k.Easing.X1, k.Easing.Y1, k.Easing.X2, k.Easing.Y2)
	}
	if sendFrameRate {
		rate := float32(a.FrameRate)
		if !(rate > 0) || math.IsInf(float64(rate), 0) {
			rate = 0
		}
		w.float(rate)
	}
	if sendFill {
		w.byte(byte(a.Fill))
	}
}

// writeAnimation writes an ItemAnimation's ops as Animator.readOp reads
// them. Numbers stay float64, so Java computes what core.Animator would.
func writeAnimation(w *writer, ops []driver.AnimationOp) {
	w.u32(uint32(len(ops)))
	for i := range ops {
		o := &ops[i]
		w.byte(byte(o.Kind))
		w.u32(o.Node)
		switch o.Kind {
		case driver.AnimCreateValue, driver.AnimSet, driver.AnimSetOffset:
			w.f64(o.Value)
		case driver.AnimCreateInterpolate:
			w.u32(o.Input)
			writeInterpolation(w, o.Interpolation)
		case driver.AnimCreateMath:
			w.byte(byte(o.Math))
			w.u32(o.A.Node)
			w.f64(o.A.Const)
			w.u32(o.B.Node)
			w.f64(o.B.Const)
		case driver.AnimCreateDiffClamp:
			w.u32(o.Input)
			w.f64(o.Min)
			w.f64(o.Max)
			w.flags(o.Snap)
		case driver.AnimCreateRubberBand:
			w.u32(o.Input)
			w.f64(o.Min)
			w.f64(o.Max)
			w.f64(o.Value)
		case driver.AnimRead, driver.AnimStop, driver.AnimReset, driver.AnimForgetRun:
			w.u32(o.ID)
		case driver.AnimStart:
			w.u32(o.ID)
			w.flags(o.Animation != nil)
			if o.Animation != nil {
				writeSpec(w, o.Animation)
				w.f64(o.Animation.FrameRate)
			}
		case driver.AnimBind:
			w.u32(uint32(o.View))
			w.byte(byte(o.Prop))
		case driver.AnimBindPan, driver.AnimBindScroll:
			w.u32(uint32(o.View))
			w.u32(o.X)
			w.u32(o.Y)
		case driver.AnimBindPinch, driver.AnimBindRotation, driver.AnimBindPull:
			w.u32(uint32(o.View))
			w.u32(o.Node)
		}
	}
}

func writeInterpolation(w *writer, r *driver.Interpolation) {
	if r == nil {
		r = &driver.Interpolation{}
	}
	w.u32(uint32(len(r.Input)))
	for _, x := range r.Input {
		w.f64(x)
	}
	w.u32(uint32(len(r.Output)))
	for _, x := range r.Output {
		w.f64(x)
	}
	w.u32(uint32(len(r.Colors)))
	for _, c := range r.Colors {
		w.u32(uint32(c))
	}
	w.byte(byte(r.Extrapolate))
	w.byte(byte(r.ExtrapolateLeft))
	w.byte(byte(r.ExtrapolateRight))
	writeEasing(w, r.Easing)
}

func writeEasing(w *writer, e driver.Easing) {
	w.byte(byte(e.Kind))
	w.byte(byte(e.Mode))
	w.floats(e.Bezier.X1, e.Bezier.Y1, e.Bezier.X2, e.Bezier.Y2)
	w.f64(e.Param)
	w.byte(byte(e.Steps))
}

// writeSpec writes an animation tree as Animator.Spec.read reads it; a
// nil step is kind 0, which Java runs as an empty delay.
func writeSpec(w *writer, a *driver.Animation) {
	if a == nil {
		a = &driver.Animation{}
	}
	w.byte(byte(a.Kind))
	w.u32(a.Value)
	w.f64(a.To)
	w.u64(uint64(a.Timing.Duration))
	w.u64(uint64(a.Timing.Delay))
	writeEasing(w, a.Timing.Easing)
	sp, d := a.Spring, a.Decay
	w.f64(sp.Stiffness)
	w.f64(sp.Damping)
	w.f64(sp.Mass)
	w.f64(sp.Velocity)
	w.f64(d.Velocity)
	w.f64(d.Deceleration)
	w.flags(d.Clamp)
	w.f64(d.Min)
	w.f64(d.Max)
	w.f64(d.Bounce)
	w.u64(uint64(a.Delay))
	// A loop's iterations, its NoReset in the top bit.
	// Below 1 is forever, which 0 says.
	iterations := uint32(min(max(a.Iterations, 0), 1<<31-1))
	if a.NoReset {
		iterations |= 1 << 31
	}
	w.u32(iterations)
	w.u32(uint32(len(a.Steps)))
	for _, st := range a.Steps {
		writeSpec(w, st)
	}
}

// writeGradient writes a fill or stroke gradient as CanvasNode reads it:
// its kind, 0 linear, 1 radial and 2 conic, first.
func writeGradient(w *writer, g *driver.CanvasGradient) {
	if g == nil {
		g = &driver.CanvasGradient{}
	}
	switch {
	case g.Conic:
		w.byte(2)
	case g.Radial:
		w.byte(1)
	default:
		w.byte(0)
	}
	w.floats(g.X1, g.Y1, g.R1, g.X2, g.Y2, g.R2, g.Angle)
	w.floats(g.Transform[:]...)
	w.byte(byte(g.Spread))
	w.u32(uint32(len(g.Stops)))
	for _, st := range g.Stops {
		w.float(st.Offset)
		w.u32(uint32(st.Color))
	}
}

// What a msgSurface reports, after the surface's ID, as Protocol.java's SURFACE_*.
const (
	// surfaceState is the window's size and place in points, then the environment as msgEnvironment's; the first attaches the tree.
	surfaceState = 1
	// surfaceEnded is the end Java gave the overlay, an OverlayEnd* of driver's.
	surfaceEnded  = 2
	surfaceDetach = 3
	surfaceResync = 4
	// surfaceAttach registers or reattaches a surface with its 64-bit generation, initial size and environment.
	surfaceAttach = 5
)

// What writeWindow sends of an overlay's ItemWindow, as Protocol.java's WINDOW_*: the commands an overlay takes, and windowNone for the rest, which it ignores.
const (
	windowNone    = 0
	windowFrame   = 1
	windowShow    = 2
	windowHide    = 3
	windowFront   = 4
	windowDestroy = 5
)

// writeSurface writes an ItemOpenSurface as NsgoView reads it: the surface's ID, its size and place in points, then whether it is an overlay, the only kind Java opens, whether it is placed, hidden, focusable, passive and accessible.
func writeSurface(w *writer, c *driver.SurfaceConfig) {
	w.u32(c.ID)
	w.points(c.Width)
	w.points(c.Height)
	w.points(c.Frame.X)
	w.points(c.Frame.Y)
	w.flags(c.Kind == driver.SurfaceOverlay, c.Frame.Move, c.Hidden, c.Focusable, c.Passive, c.Accessible)
}

// writeWindow writes an ItemWindow as an overlay's view reads it: its command (windowFrame, ...), then the frame it sets in points, whether it moves and whether it resizes.
func writeWindow(w *writer, c *driver.WindowCommand) {
	op := byte(windowNone)
	switch c.Action {
	case driver.WindowSetFrame:
		op = windowFrame
	case driver.WindowShow:
		op = windowShow
	case driver.WindowHide:
		op = windowHide
	case driver.WindowOrderFront:
		op = windowFront
	case driver.WindowDestroy:
		op = windowDestroy
	}
	w.byte(op)
	f := c.Frame
	w.points(f.X)
	w.points(f.Y)
	w.points(f.Width)
	w.points(f.Height)
	w.flags(f.Move, f.Width > 0 && f.Height > 0)
}

// spoken returns the words TalkBack announces for the roles and states it has no word of its own for, in lang, by Protocol.java's SPOKEN_* indexes: Android's classes name buttons, checkboxes and fields in the system's language, but nothing names a link, a tab or a table, as Material's tabs name themselves from resources of their own.
func spoken(lang string) []string {
	m := locales.In(lang)
	return []string{
		m.RoleLink(), m.RoleTab(), m.RoleSearchBox(), m.RoleStatus(), m.RoleMenu(), m.RoleMenuItem(), m.RoleDialog(), m.RoleAlert(),
		m.RoleTable(), m.RoleGrid(), m.RoleRow(), m.RoleColumnHeader(), m.RoleCell(),
		m.StatePartiallyChecked(), m.StateExpanded(), m.StateCollapsed(), m.SpokenSeparator(),
		m.RoleSpinButton(), m.RoleHeadingLevel("{level}"), m.StateLevel("{level}"),
		m.RoleListBox(), m.RoleOption(), m.RoleComboBox(), m.RoleGroup(), m.RoleRegion(), m.RoleNavigation(),
		m.RoleTree(), m.RoleTreeItem(), m.RoleToolbar(),
		m.StatePressed(), m.StateBusy(), m.RoleTreeGrid(), m.RoleRowHeader(),
		m.StateCurrent(), m.StateCurrentPage(), m.StateCurrentStep(), m.StateCurrentLocation(), m.StateCurrentDate(), m.StateCurrentTime(),
	}
}

// writeStyle writes a text style in the format Text.Style reads, sending the full CSS fontFamily list for Java's Typeface.CustomFallbackBuilder chain. prepareSurface sets the flag (Protocol.TEXT_PREPARE_SURFACE) that tells TextCache a TEXT_PREPARE ends in its surface ID; only a prepare's base style sets it.
func writeStyle(w *writer, t *driver.TextStyle, prepareSurface bool) {
	w.str(t.Font.Family)
	w.str(t.Font.Language)
	w.points(t.Font.Size)
	w.u16(uint16(t.Font.Weight))
	w.u32(uint32(t.Color))
	w.points(t.LineHeight)
	w.points(t.LetterSpacing)
	w.byte(byte(t.Align))
	variations := driver.FontAndroidVariationSettings(t.Font)
	hasAxes := variations != ""
	hasFeatures := len(t.Font.Features) > 0
	w.flags(t.Font.Italic,
		t.Decoration&driver.TextDecorationUnderline != 0,
		t.Decoration&driver.TextDecorationLineThrough != 0, t.RTL, prepareSurface, hasAxes, hasFeatures, t.BaselineShift != 0)
	w.byte(byte(t.Font.Variant))
	if hasAxes {
		w.str(variations)
	}
	if hasFeatures {
		w.str(driver.FontAndroidFeatureSettings(t.Font))
	}
	if t.BaselineShift != 0 {
		w.points(t.BaselineShift)
	}
}

// writeViewProps writes a view's props as NsgoView.props reads it.
func writeViewProps(w *writer, p *driver.ViewProps) {
	writeViewPropsCaps(w, p, false, false)
}

func writeViewPropsWith(w *writer, p *driver.ViewProps, sendScrollTarget bool) {
	writeViewPropsCaps(w, p, sendScrollTarget, false)
}

func writeViewPropsCaps(w *writer, p *driver.ViewProps, sendScrollTarget, sendPanScrollHandoff bool) {
	writeViewPropsFull(w, p, sendScrollTarget, sendPanScrollHandoff, false, false)
}

func writeViewPropsFull(w *writer, p *driver.ViewProps, sendScrollTarget, sendPanScrollHandoff, sendActiveDescendant, sendDocument bool) {
	writeViewPropsWithFeatures(w, p, sendScrollTarget, sendPanScrollHandoff, sendActiveDescendant, sendDocument, false)
}

func writeViewPropsWithFeatures(w *writer, p *driver.ViewProps, sendScrollTarget, sendPanScrollHandoff, sendActiveDescendant, sendDocument, sendWheelActivation bool) {
	writeViewPropsWithCurrent(w, p, sendScrollTarget, sendPanScrollHandoff, sendActiveDescendant, sendDocument, sendWheelActivation, false)
}

func writeViewPropsWithCurrent(w *writer, p *driver.ViewProps, sendScrollTarget, sendPanScrollHandoff, sendActiveDescendant, sendDocument, sendWheelActivation, sendAccessibilityCurrent bool) {
	role := p.Role
	if role == driver.RoleAlertDialog {
		// The runtime knows a dialog, which names its pane alike.
		role = driver.RoleDialog
	}
	w.byte(byte(role))
	// Pressed and Busy take the byte's free bits 6 and 7, which a runtime that predates them ignores.
	w.flags(p.Disabled, p.Selected, p.Checked, p.Indeterminate, p.Focusable, p.NoFocus, p.Pressed, p.Busy)
	w.str(p.Label)
	w.str(p.TestID)
	// Java decides when a drag activates the pan.
	a := p.PanActivation
	w.points(a.ActiveOffsetX)
	w.points(a.ActiveOffsetY)
	w.points(a.FailOffsetX)
	w.points(a.FailOffsetY)
	// Accessibility beyond the role, label and states.
	w.str(p.HelpText())
	w.flags(p.Expandable, p.Expanded, p.ElementsHidden, p.Value.IsRange() && !p.Value.NoNow) // RangeInfo has no range without a value
	w.byte(byte(p.Accessible))
	w.byte(byte(p.LiveRegion))
	w.float(p.Value.Min)
	w.float(p.Value.Max)
	w.float(p.Value.Now)
	w.str(p.Value.Text)
	actions := p.ActionList()
	w.u32(uint32(len(actions)))
	for _, act := range actions {
		w.str(act.Name)
		w.str(act.Label)
	}
	// The runtime routes touches by them and times long presses.
	w.byte(byte(p.PointerEvents))
	w.points(p.HitSlop.Top)
	w.points(p.HitSlop.Right)
	w.points(p.HitSlop.Bottom)
	w.points(p.HitSlop.Left)
	w.u32(uint32(max(p.DelayLongPress.Milliseconds(), 0)))
	if r := p.Ripple; r != nil {
		w.flags(true, r.Borderless, r.Foreground)
		w.u32(uint32(r.Color))
		w.points(r.Radius)
	} else {
		w.byte(0)
	}
	// Selections run on the UI thread (Selection.java), highlighted in the
	// selection color's highlight, whose handles are its own.
	w.flags(p.SelectionArea)
	w.byte(byte(p.Selectable))
	w.u32(uint32(p.SelectionColor.SelectionHighlight(highlightTint)))
	// WheelNotches (Source == driver.WheelNotches) takes bit 2, ContinuesText bit 3
	// and TouchResponder bit 4 of this byte; runtimes predating featWheelActivation
	// still enforce WheelNotches from bit 2.
	w.flags(p.Invalid, p.LabelPress, p.WheelActivation.Source == driver.WheelNotches, p.ContinuesText, p.TouchResponder)
	w.u32(uint32(p.LabelFor))
	var labels []driver.NodeID
	if p.LabelledBy != nil {
		labels = *p.LabelledBy
	}
	w.u32(uint32(len(labels)))
	for _, id := range labels {
		w.u32(uint32(id))
	}
	w.u32(uint32(max(p.Level, 0)))
	if sendScrollTarget {
		w.u32(uint32(p.ScrollTarget))
	}
	if sendPanScrollHandoff {
		w.flags(p.PanScrollHandoff)
	}
	if sendActiveDescendant {
		w.u32(uint32(p.ActiveDescendant))
		controls := p.ControlsList()
		w.u32(uint32(len(controls)))
		for _, id := range controls {
			w.u32(uint32(id))
		}
	}
	if sendDocument {
		writeDocument(w, p.Document)
	}
	if sendWheelActivation {
		w.byte(byte(p.WheelActivation.Source))
		ratio := p.WheelActivation.MinHorizontalRatio
		if !(ratio > 0) || math.IsInf(float64(ratio), 0) {
			ratio = 0
		}
		w.float(ratio)
	}
	if sendAccessibilityCurrent {
		w.byte(byte(p.Current))
	}
	if w.selectionActions {
		// Those a menu shows: with a name and a label.
		var actions []driver.SelectionAction
		if p.SelectionArea {
			for _, a := range p.SelectionActionList() {
				if a.Name != "" && a.Label != "" {
					actions = append(actions, a)
				}
			}
		}
		w.u32(uint32(len(actions)))
		for _, a := range actions {
			w.str(a.Name)
			w.str(a.Label)
		}
	}
}

// writeDocument writes a custom editor's document after ActiveDescendant and Controls, for a runtime with capAccessibilityDocument: 0 for none, else 1, its text, its selection and its runs, each its document range, its view and its range of that view's text, all in UTF-16 units.
func writeDocument(w *writer, d *driver.AccessibilityDocument) {
	if d == nil {
		w.byte(0)
		return
	}
	w.byte(1)
	w.str(d.Text)
	w.u32(uint32(max(d.Selection.Start, 0)))
	w.u32(uint32(max(d.Selection.End, 0)))
	w.u32(uint32(len(d.Runs)))
	for _, r := range d.Runs {
		w.u32(uint32(max(r.Start, 0)))
		w.u32(uint32(max(r.End, 0)))
		w.u32(uint32(r.View))
		w.u32(uint32(max(r.From, 0)))
		w.u32(uint32(max(r.To, 0)))
	}
}

// forcedLanguage returns the BCP 47 tag to apply as Android 13's per-app
// locale, or "" when the app is not forcing a language or forces a pseudo
// locale (which has no system localization).
func forcedLanguage(it *driver.MountItem) string {
	if !it.Forced {
		return ""
	}
	lang := strings.ReplaceAll(strings.TrimSpace(it.Language), "_", "-")
	if strings.EqualFold(lang, "en-XA") || strings.EqualFold(lang, "ar-XB") {
		return ""
	}
	return lang
}

// writeDirection writes ItemDirection as NsgoView.apply reads it: the
// direction, the spoken words in the language the app shows, then the
// forced language for Android 13's per-app locale ("" when unforced).
func writeDirection(w *writer, it *driver.MountItem) {
	w.flags(it.RTL)
	words := spoken(it.Language)
	w.u32(uint32(len(words)))
	for _, s := range words {
		w.str(s)
	}
	w.str(forcedLanguage(it))
}

// writeAlert writes ItemAlert as NsgoView.alert reads it, with its text field after the flags when bit 1 of the last says so. When Actions is
// empty (for example from a direct driver.AlertConfig that bypassed
// core.ShowAlert), it supplies a localized dismissal action in lang and marks
// the alert cancelable so Android never presents a buttonless modal dialog.
func writeAlert(w *writer, a *driver.AlertConfig, lang string) {
	w.u32(a.ID)
	w.str(a.Title)
	w.str(a.Message)
	actions := a.Actions
	cancelable := a.Cancelable
	if len(actions) == 0 {
		actions = []driver.AlertAction{{Label: locales.In(lang).Ok(), Role: driver.AlertDefault}}
		cancelable = true
	}
	w.u32(uint32(len(actions)))
	for _, act := range actions {
		w.str(act.Label)
		w.byte(byte(act.Role))
	}
	w.flags(a.Sheet)
	in := a.Input
	if a.Sheet {
		in = nil
	}
	w.flags(cancelable, in != nil)
	if in != nil {
		w.str(in.Value)
		w.str(in.Placeholder)
		w.flags(in.SelectAll, in.Required, in.Secure)
	}
}

// withoutAlertInputs is b without its alerts' text fields that the runtime cannot show: all of them unless it shows fields (capAlertInput), and the secure ones, whose text it would show, unless it hides it (featSecureAlertInput). It is b itself when it leaves none out.
func withoutAlertInputs(b *driver.MountBatch, shows, showsSecure bool) *driver.MountBatch {
	var out *driver.MountBatch
	for i, it := range b.Items {
		if it.Kind != driver.ItemAlert || it.Alert() == nil || it.Alert().Input == nil || shows && (showsSecure || !it.Alert().Input.Secure) {
			continue
		}
		if out == nil {
			c := *b
			c.Items = slices.Clone(b.Items)
			out = &c
		}
		a := *it.Alert()
		a.Input = nil
		out.Items[i].Payload = &a
	}
	if out == nil {
		return b
	}
	return out
}

// writeMenuEntries writes a menu as NsgoView.readMenu reads it: the count, then each entry's ID, label, flags (disabled, checkable, checked, radio, separator), for a runtime with featMenuIcons its icon, whether the menu's text color tints it and its encoded image, empty for none, and its own entries.
func writeMenuEntries(w *writer, entries []driver.MenuEntry) {
	w.u32(uint32(len(entries)))
	for _, e := range entries {
		w.u32(e.ID)
		w.str(e.Label)
		w.flags(e.Disabled, e.Checkable, e.Checked, e.Radio, e.Separator)
		if w.menuIcon != nil {
			icon := w.menuIcon(e.Icon)
			w.flags(e.Icon.IsTemplate())
			w.str(string(icon))
		}
		writeMenuEntries(w, e.Items)
	}
}

// writePermission writes ItemPermission as NsgoView.apply reads it: the request's count, its command (PermissionCheck, ...) and the permission's key.
func writePermission(w *writer, count uint32, r *driver.PermissionRequest) {
	w.u32(count)
	w.byte(byte(r.Command))
	w.str(r.Name)
}

// writer and reader are the protocol's encoding: big-endian, lengths
// as uint32, points as float32, strings as a length and UTF-8 bytes and
// booleans as the bits of one byte, the first lowest.
type writer struct {
	buf []byte
	// audioMicros is set for a runtime that negotiated featAudioMicros (writeAudioTime).
	audioMicros bool
	// popupAnchor is set for a runtime that negotiated featPopupAnchor (ItemPopupMenu).
	popupAnchor bool
	// layoutContinue is set for a runtime that negotiated featLayoutContinue (ItemFrame).
	layoutContinue bool
	// itemMotion is set for a runtime that negotiated featItemMotion (ItemInsert, ItemDelete and ItemMatch).
	itemMotion bool
	// selectionActions is set for a runtime that negotiated featSelectionActions (ViewProps).
	selectionActions bool
	// menuIcon encodes a menu entry's icon for a runtime that negotiated featMenuIcons, else nil (writeMenuEntries).
	menuIcon func(driver.MenuIcon) []byte
	// selectionCount is set for a runtime that negotiated featShownText (ItemSelection).
	selectionCount bool
	// imageSize is set for a runtime that negotiated featImageSize (writeDrawImageFlags).
	imageSize bool
}

func (w *writer) byte(b byte)            { w.buf = append(w.buf, b) }
func (w *writer) u16(v uint16)           { w.buf = binary.BigEndian.AppendUint16(w.buf, v) }
func (w *writer) u32(v uint32)           { w.buf = binary.BigEndian.AppendUint32(w.buf, v) }
func (w *writer) u64(v uint64)           { w.buf = binary.BigEndian.AppendUint64(w.buf, v) }
func (w *writer) float(f float32)        { w.u32(math.Float32bits(f)) }
func (w *writer) f64(f float64)          { w.u64(math.Float64bits(f)) }
func (w *writer) points(p driver.Points) { w.float(float32(p)) }
func (w *writer) str(s string)           { w.u32(uint32(len(s))); w.buf = append(w.buf, s...) }

func (w *writer) floats(fs ...float32) {
	for _, f := range fs {
		w.float(f)
	}
}

func (w *writer) bounds(b driver.Bounds) {
	w.points(b.Origin.X)
	w.points(b.Origin.Y)
	w.points(b.Size.Width)
	w.points(b.Size.Height)
}

func (w *writer) flags(bits ...bool) {
	var b byte
	for i, on := range bits {
		if on {
			b |= 1 << i
		}
	}
	w.byte(b)
}

type reader struct{ buf []byte }

func (r *reader) byte() byte {
	if len(r.buf) < 1 {
		return 0
	}
	b := r.buf[0]
	r.buf = r.buf[1:]
	return b
}

func (r *reader) u32() uint32 {
	if len(r.buf) < 4 {
		return 0
	}
	v := binary.BigEndian.Uint32(r.buf)
	r.buf = r.buf[4:]
	return v
}

func (r *reader) u64() uint64 {
	if len(r.buf) < 8 {
		return 0
	}
	v := binary.BigEndian.Uint64(r.buf)
	r.buf = r.buf[8:]
	return v
}

func (r *reader) float() float32        { return math.Float32frombits(r.u32()) }
func (r *reader) points() driver.Points { return driver.Points(r.float()) }

// bytes reads a length and that many bytes.
func (r *reader) bytes() []byte {
	n := min(int(r.u32()), len(r.buf))
	b := r.buf[:n:n]
	r.buf = r.buf[n:]
	return b
}

func (r *reader) str() string {
	n := min(int(r.u32()), len(r.buf))
	s := string(r.buf[:n])
	r.buf = r.buf[n:]
	return s
}

// readResize reads a msgResize: the size and the geometry measured at it, then the environment that changed with them, nil if none did.
func readResize(r *reader) (driver.Size, driver.Geometry, *driver.Environment) {
	size, g, env, _ := readResizeEighth(r)
	return size, g, env
}

// readResizeEighth reads a msgResize together with the runtime's eighth capability byte when an environment payload is present.
func readResizeEighth(r *reader) (driver.Size, driver.Geometry, *driver.Environment, byte) {
	size, folds := readSize(r)
	g := foldGeometry(size, folds)
	if len(r.buf) == 0 {
		return size, g, nil, 0
	}
	env, eighth := readEnvironmentEighth(r)
	return size, g, &env, eighth
}

// readEnvironment reads the environment NsgoView.environment writes.
func readEnvironment(r *reader) driver.Environment {
	env, _ := readEnvironmentEighth(r)
	return env
}

// readEnvironmentEighth reads the environment NsgoView.environment writes together with its eighth capability byte.
func readEnvironmentEighth(r *reader) (driver.Environment, byte) {
	env, third, _ := readEnvironmentCapabilities(r)
	fifth := readFifthCapabilities(r)
	env.NowPlaying = nowPlayingSupported(third, fifth)
	env.AgeRange = ageSignalsSupported(third, fifth)
	env.HardwareKeyboard = fifth&capHardwareKeyboard != 0
	env.InterfaceOrientation = readInterfaceOrientation(r)
	readAccessibilityFlags(r, &env)
	env.OtherAudioPlaying = readAudioEnvironmentTail(r)
	sixth := readSixthCapabilities(r)
	env.WideColor = sixth&capWideColor != 0
	env.Purchases = purchasesSupported(third, sixth)
	readSeventhCapabilities(r)
	readEnvironmentAppearance(r, &env)
	eighth := readEighthCapabilities(r)
	env.ClipboardWriteResult = clipboardWriteResultSupported(third, eighth)
	env.TreeOrder = eighth&capTreeOrder != 0
	return env, eighth
}

// Both environment messages and resizes carry this optional tail. Older runtimes stop after the palette or an earlier capability byte.
func readEnvironmentAppearance(r *reader, env *driver.Environment) {
	env.DynamicColors = readDynamicColors(r)
	if colors := env.DynamicColors; colors != nil {
		env.AccentColor = colors.Light.Primary
		if env.Dark {
			env.AccentColor = colors.Dark.Primary
		}
	}
	if len(r.buf) >= 4 {
		env.LocaleSettings.ShortDatePattern = driver.CleanShortDatePattern(r.str())
	}
}

// The third capability byte's bits, kept in sync with Protocol.java's CAP_* constants.
const (
	// capExtendedMessages is set by a runtime that reads msgExtended messages (Protocol.CAP_EXTENDED_MESSAGES).
	capExtendedMessages = 1
	// capGPU is set where the device runs the OpenGL ES 3.0 GPU view (GpuView.java), env.GPU.
	capGPU = 4
)

// capDiscoverServices is the third capability byte's bit for a runtime that runs DNS-SD through NsdManager on extDiscovery messages (Protocol.CAP_DISCOVER_SERVICES).
const capDiscoverServices = 32

// capAudio is the third capability byte's bit for a runtime that plays sounds and players (Protocol.CAP_AUDIO): one built before Audio.java reads as having no audio.
const capAudio = 2

// capHapticPatterns is the third capability byte's bit for a device and runtime that play timed vibration patterns on ItemHapticPattern (Protocol.CAP_HAPTIC_PATTERNS).
const capHapticPatterns = 16

// capFetchToFile is the third capability byte's bit for a runtime that streams a msgFetch with fetchToFile to a file (Protocol.CAP_FETCH_TO_FILE): one built before it reads the destination as the header count, so Go asks it for the whole body instead.
const capFetchToFile = 64

// capPlayUpdates identifies a runtime that reads extPlayUpdate.
const capPlayUpdates = 128

// capSpeech is the third capability byte's bit for a device and runtime that recognize speech through SpeechRecognizer on ItemSpeech (Protocol.CAP_SPEECH): one built before Speech.java reads as having no speech recognition.
const capSpeech = 8

// capExtendedSensors is the fourth capability byte's bit for a runtime that reads the scoped sensor kinds and commands (steps, activity, pressure, regions, precise-location and fitness requests) on the existing sensor messages (Protocol.CAP_EXTENDED_SENSORS): one built before it would read them as location requests, so Go answers them unavailable instead.
const capExtendedSensors = 1

// capAuthSession is the fourth capability byte's bit for a runtime that reads ItemAuthSession and opens Custom Tabs for it (Protocol.CAP_AUTH_SESSION): mount items carry no length, so one built before AuthSession.java would misread the rest of the batch, and Go answers its sessions unavailable instead.
const capAuthSession = 2

// capVideoPiP is the fourth capability byte's bit for a runtime that answers native video PiP commands, sent as ItemNativeCommand, which an older runtime consumes and ignores (Protocol.CAP_VIDEO_PIP): without it Go reports PiP unsupported.
const capVideoPiP = 4

// capCapture is the fourth capability byte's bit for a runtime that reads ItemCapture and answers it with msgCaptureReply (Protocol.CAP_CAPTURE): mount items carry no length, so one built before SurfaceCapture.java would misread the rest of the batch, and Go answers its captures unavailable instead.
const capCapture = 8

// capWebSnapshot is the fifth capability byte's bit for a runtime that reads a WebSnapshot web command, its count and its flags, and answers it with msgCaptureReply (Protocol.CAP_WEB_SNAPSHOT): one built before it reads the command as one with a value it ignores and never answers, so Go answers its snapshots unavailable instead.
const capWebSnapshot = 1

// capWebSubresources is the fifth capability byte's bit for a runtime that reads WebConfig.Subresources after a web view's headers and refuses the requests it does not allow (Protocol.CAP_WEB_SUBRESOURCES): one built before it would misread the rest of the batch, so Go sends it no policy and the view no page (filterWebSubresources).
const capWebSubresources = 2

// capNowPlaying is the fifth capability byte's bit for a runtime that reads extNowPlaying and publishes through a MediaSession (Protocol.CAP_NOW_PLAYING): one built before it leaves the bit clear and reports Env.CanShowNowPlaying false.
const capNowPlaying = 4

// capAgeSignals is the fifth capability byte's bit for a runtime that reads extAgeSignals with Play's Age Signals SDK on the classpath (Protocol.CAP_AGE_SIGNALS): one built before it or without the SDK leaves the bit clear and reports Env.CanRequestAgeRange false.
const capAgeSignals = 8

// capAttest is the fifth capability byte's bit for a runtime that reads extAttest and has Play Integrity on the classpath with android.play_integrity_project configured (Protocol.CAP_ATTEST): one built before it leaves the bit clear so Go never sends extAttest to it.
const capAttest = 16

// capTrimMemory is the fifth capability byte's bit for a runtime that reads extTrimMemory (Protocol.CAP_TRIM_MEMORY).
const capTrimMemory = 32

// capHardwareKeyboard is the fifth capability byte's bit for a device whose
// Configuration reports an attached, unhidden QWERTY keyboard
// (Protocol.CAP_HARDWARE_KEYBOARD): one built before it leaves the bit clear
// and reports Env.HardwareKeyboard false.
const capHardwareKeyboard = 64

// capAudioEvents is the fifth capability byte's bit for a runtime that reads extAudioObserve and reports audio interruptions, route changes, other-app audio and player pause reasons (Protocol.CAP_AUDIO_EVENTS).
const capAudioEvents = 128

// readAudioEnvironmentTail reads the optional trailing byte after the accessibility preferences byte that reports AudioManager.isMusicActive (OtherAudioPlaying).
func readAudioEnvironmentTail(r *reader) bool {
	if len(r.buf) > 0 {
		return r.byte() != 0
	}
	return false
}

// capCompressedETC2 and capCompressedASTC are the sixth capability byte's bits for a runtime that uploads NSGC compressed canvas textures natively on OpenGL ES 3.0 (Protocol.CAP_COMPRESSED_ETC2, Protocol.CAP_COMPRESSED_ASTC); older runtimes receive CPU-decoded PNGs instead.
// capWideColor is the sixth capability byte's bit for a device whose screen reports wide color gamut support (Configuration.isScreenWideColorGamut, Protocol.CAP_WIDE_COLOR).
// capScrollTarget is the sixth capability byte's bit for a runtime that reads ViewProps.ScrollTarget after Level and forwards touch drags on Group to the target scroll view (Protocol.CAP_SCROLL_TARGET).
// capImageStill is the sixth capability byte's bit for a runtime that reads bit 1 of ITEM_IMAGE's flags byte as ImageConfig.Still and decodes only frame 0 when set (Protocol.CAP_IMAGE_STILL).
// capDeviceCredential is the sixth capability byte's bit for a runtime that reads the trailing flags byte on ITEM_BIOMETRIC_AVAILABILITY (device-credential availability) and ITEM_BIOMETRIC_AUTHENTICATE (allow device credential fallback) (Protocol.CAP_DEVICE_CREDENTIAL).
// capHeaderSearch is the sixth capability byte's bit for a runtime that reads bit 1 of ITEM_SCREEN's second flags byte and the trailing header search configuration for Header.java's expandable Material SearchView (Protocol.CAP_HEADER_SEARCH).
// capPurchases is the sixth capability byte's bit for an embedded runtime with an NsgoBillingBridge registered that reads extPurchase (Protocol.CAP_PURCHASES).
const (
	capCompressedETC2   = 1
	capCompressedASTC   = 2
	capWideColor        = 4
	capScrollTarget     = 8
	capImageStill       = 16
	capDeviceCredential = 32
	capHeaderSearch     = 64
	capPurchases        = 128
)

// filterDeviceCredentials keeps device-credential availability requests from a
// legacy runtime that does not advertise capDeviceCredential, answering false
// locally so the wire format stays backward-compatible.
func filterDeviceCredentials(capable bool, b *driver.MountBatch, dispatch func(driver.Event)) *driver.MountBatch {
	deviceCredAvail := func(it driver.MountItem) bool {
		return it.Kind == driver.ItemBiometricAvailability && it.On
	}
	if capable || !slices.ContainsFunc(b.Items, deviceCredAvail) {
		return b
	}
	for _, it := range b.Items {
		if deviceCredAvail(it) {
			dispatch(driver.Event{Kind: driver.EventBiometric, Count: it.Count, Index: driver.BiometricNone})
		}
	}
	out := *b
	out.Items = slices.DeleteFunc(slices.Clone(b.Items), deviceCredAvail)
	return &out
}

// writeBiometricAvailability encodes ItemBiometricAvailability's body. Older
// runtimes without capDeviceCredential read only Count (4 bytes).
func writeBiometricAvailability(w *writer, count uint32, deviceCredential, sendDeviceCredential bool) {
	w.u32(count)
	if sendDeviceCredential {
		w.flags(deviceCredential)
	}
}

// writeBiometricAuthenticate encodes ItemBiometricAuthenticate's body. Older
// runtimes without capDeviceCredential read only Count and reason.
func writeBiometricAuthenticate(w *writer, count uint32, reason string, allowDeviceCredential, sendDeviceCredential bool) {
	w.u32(count)
	w.str(reason)
	if sendDeviceCredential {
		w.flags(allowDeviceCredential)
	}
}

// writeHeaderFont keeps zero fields for the native header's defaults.
func writeHeaderFont(w *writer, f driver.Font) {
	w.str(firstFamily(f.Family))
	w.points(f.Size)
	w.u16(uint16(f.Weight))
	w.flags(f.Italic)
}

// writeScreenConfig encodes an ItemScreen payload as Header.java's configure
// reads it. Older runtimes without capHeaderSearch do not read the trailing
// search fields, so bit 1 of the second flags byte and the search payload are
// written only when sendHeaderSearch is true and c.Search is non-nil.
func writeScreenConfig(w *writer, c *driver.ScreenConfig, sendHeaderSearch bool) {
	w.str(c.Title)
	w.flags(c.HeaderHidden, c.HeaderTransparent, c.LargeTitle, c.CanGoBack, c.BackHidden, c.NoPopOnSwipe, c.NoPopOnBack, c.RightWithLargeTitle)
	hasSearch := sendHeaderSearch && c.Search != nil
	// The first byte is full: a second carries the flags added since.
	// Bit 2 carries HeaderBackgroundOnScroll; older runtimes read the byte and ignore spare bits.
	w.flags(c.TitleFills, hasSearch, c.HeaderBackgroundOnScroll)
	w.str(c.BackTitle)
	w.u32(uint32(c.Background))
	w.u32(uint32(c.TitleColor))
	w.u32(uint32(c.TintColor))
	w.u32(uint32(c.Left))
	w.u32(uint32(c.Right))
	w.u32(uint32(c.TitleView))
	w.points(c.HeaderHeight)
	writeHeaderFont(w, c.TitleFont)
	writeHeaderFont(w, c.LargeTitleFont)
	if hasSearch {
		sc := c.Search
		w.str(sc.Text)
		w.str(sc.Placeholder)
		w.flags(sc.HideWhenScrolling)
		w.u32(uint32(len(sc.Scopes)))
		for _, title := range sc.Scopes {
			w.str(title)
		}
		w.u32(uint32(sc.SelectedScope))
		w.str(sc.TestID)
	}
}

// writeImageFlags writes the ITEM_IMAGE flags byte. Older runtimes read this
// byte with DataInputStream.readBoolean() as nearest-neighbor sampling, so bit 1
// (Still) is only set when the runtime advertises capImageStill.
func writeImageFlags(w *writer, c *driver.ImageConfig, sendImageStill bool) {
	w.flags(c.Sampling == driver.ImageSamplingNearest, sendImageStill && c.Still)
}

// readSixthCapabilities reads the sixth capability byte after the trailing audio state byte; older runtimes leave it absent and read as 0.
func readSixthCapabilities(r *reader) byte {
	if len(r.buf) > 0 {
		return r.byte()
	}
	return 0
}

// capFolderWrite is the seventh capability byte's bit for a runtime that writes into picked document trees: folderCreate, folderOpenWrite, folderWrite, folderRename and folderDelete on msgFolder, pickDirWrite on ItemPickDirectories, and a picked or reopened folder's writable flag (Protocol.CAP_FOLDER_WRITE). One built before it would read those ops as stateless reads, so Go writes only when this bit is set.
const capFolderWrite = 1

// capNotificationImage is the seventh capability byte's bit for a runtime that reads extNotification with an optional encoded icon, shown with Notification.Builder.setLargeIcon, and image, shown with Notification.BigPictureStyle (Protocol.CAP_NOTIFICATION_IMAGE). Older prebuilt runtimes leave it clear, report Env.CanNotificationIcon and CanNotificationImage false, and keep receiving ITEM_SHOW_NOTIFICATION without either.
const capNotificationImage = 2

// capPanScrollHandoff is the seventh capability byte's bit for a runtime that reads ViewProps.PanScrollHandoff after ScrollTarget and shares vertical drags between an enclosing pan and an inner vertical Scroll or List (Protocol.CAP_PAN_SCROLL_HANDOFF).
const capPanScrollHandoff = 4

// capActiveDescendant is the seventh capability byte's bit for a runtime that reads ViewProps.ActiveDescendant and ViewProps.Controls after PanScrollHandoff and announces active-descendant changes without moving keyboard focus (Protocol.CAP_ACTIVE_DESCENDANT).
const capActiveDescendant = 8

// capImageFile is the seventh capability byte's bit for a runtime that reads a verified local file's path or an APK asset's name in place of an image's bytes, marked by imageFromFile or imageFromAsset on msgImage's part byte and on msgCanvasImage's flags, and decodes it itself (Protocol.CAP_IMAGE_FILE). One built before it is sent the bytes.
const capImageFile = 16

// capAlertInput is the seventh capability byte's bit for a runtime that reads bit 1 of ItemAlert's last flags byte and the text field that follows it, and answers with its text (Protocol.CAP_ALERT_INPUT). One built before it would misread the rest of the batch, so Go sends it alerts without their fields (withoutAlertInputs).
const capAlertInput = 32

// capAccessibilityDocument is the seventh capability byte's bit for a runtime that reads a custom editor's document after ActiveDescendant and Controls (writeDocument) and reports it as its field's text, selection and character locations (Protocol.CAP_ACCESSIBILITY_DOCUMENT).
const capAccessibilityDocument = 64

// capScrollFadingAndPin is the seventh capability byte's bit for a runtime that reads the bar insets and fading edge lengths at the end of ItemScrollConfig and the Pinned flag on each ItemStickyCells entry (Protocol.CAP_SCROLL_FADING_AND_PIN).
const capScrollFadingAndPin = 128

// Where a msgImage's or msgCanvasImage's payload comes from, which a runtime with capImageFile reads: OR'd onto msgImage's part byte, and as bits of msgCanvasImage's flags. Neither set: the image's bytes.
const (
	imageFromFile  = 0x10 // a verified local file's absolute path
	imageFromAsset = 0x20 // an asset's name in the APK, which Java opens through AssetManager
)

// readSeventhCapabilities reads the seventh capability byte, which follows the sixth, whose bits are all taken, and comes before the dynamic colors (readDynamicColors); older runtimes leave it absent and read as 0. Its bits: capFolderWrite, capNotificationImage, capPanScrollHandoff, capActiveDescendant, capImageFile, capAlertInput, capAccessibilityDocument.
func readSeventhCapabilities(r *reader) byte {
	if len(r.buf) > 0 {
		return r.byte()
	}
	return 0
}

// capClipboardWriteResult is the eighth capability byte's bit, written after the short date pattern, for a runtime that reads extClipboard's reply flag (bit 2) with its surface and count and answers clipboardSet in msgClipboardReply with whether ClipboardManager.setPrimaryClip took the text (Protocol.CAP_CLIPBOARD_WRITE_RESULT). Older prebuilt runtimes leave it absent so Env.ClipboardWriteResult stays false and SetClipboard answers ClipboardRequested immediately without waiting for a reply.
const capClipboardWriteResult = 1

// capAccessibilityCurrent is the eighth capability byte's bit for a runtime that reads ViewProps.Current after WheelActivation and reports its localized state word to TalkBack (Protocol.CAP_ACCESSIBILITY_CURRENT). Older prebuilt runtimes leave it clear so ViewProps keeps its legacy wire length.
const capAccessibilityCurrent = 2

// capTreeOrder is the eighth capability byte's bit for a runtime that reads ItemTreeOrder in mount batches and orders accessibility children in logical tree order (Protocol.CAP_TREE_ORDER). Older prebuilt runtimes leave it clear so Env.TreeOrder stays false and Go never writes ItemTreeOrder onto the pipe.
const capTreeOrder = 4

// capCanvasTextLanguage is the eighth capability byte's bit for a runtime whose CanvasNode, CanvasSplit and CanvasDamage read bit 4 of DrawFillText and DrawStrokeText's flags byte and the trailing language tag, applying it via Paint.setTextLocale (Protocol.CAP_CANVAS_TEXT_LANGUAGE). Older prebuilt runtimes leave it clear so Go omits the language tag and keeps the prior op encoding.
const capCanvasTextLanguage = 8

// readEighthCapabilities reads the eighth capability byte appended after the short date pattern; older runtimes stop earlier and read as 0.
func readEighthCapabilities(r *reader) byte {
	if len(r.buf) > 0 {
		return r.byte()
	}
	return 0
}

// clipboardWriteResultSupported reports whether a runtime with these third and eighth capability bytes answers extClipboard text writes in msgClipboardReply.
func clipboardWriteResultSupported(third, eighth byte) bool {
	return eighth&capClipboardWriteResult != 0 && third&capExtendedMessages != 0
}

// notificationImageSupported reports whether a runtime with these third and seventh capability bytes accepts extNotification with icon and image bytes.
func notificationImageSupported(third, seventh byte) bool {
	return seventh&capNotificationImage != 0 && third&capExtendedMessages != 0
}

// nowPlayingSupported reports whether a runtime with these third and fifth capability bytes publishes Now Playing: it reads extNowPlaying, an extended message, only when it also reads extended messages.
func nowPlayingSupported(third, fifth byte) bool {
	return fifth&capNowPlaying != 0 && third&capExtendedMessages != 0
}

// ageSignalsSupported reports whether a runtime with these third and fifth capability bytes answers extAgeSignals.
func ageSignalsSupported(third, fifth byte) bool {
	return fifth&capAgeSignals != 0 && third&capExtendedMessages != 0
}

// purchasesSupported reports whether an embedded runtime with these third and sixth capability bytes has a billing bridge and reads extPurchase.
func purchasesSupported(third, sixth byte) bool {
	return sixth&capPurchases != 0 && third&capExtendedMessages != 0
}

// attestSupported reports whether a runtime with these third and fifth capability bytes handles Play Integrity attestation over extAttest.
func attestSupported(third, fifth byte) bool {
	return fifth&capAttest != 0 && third&capExtendedMessages != 0
}

// trimMemorySupported reports whether a runtime with these third and fifth capability bytes reads extTrimMemory.
func trimMemorySupported(third, fifth byte) bool {
	return fifth&capTrimMemory != 0 && third&capExtendedMessages != 0
}

// readMemoryPressure reads a msgMemoryPressure payload: one MemoryPressure byte.
func readMemoryPressure(r *reader) (driver.MemoryPressure, bool) {
	if len(r.buf) == 0 {
		return 0, false
	}
	level := driver.MemoryPressure(r.byte())
	if level == driver.MemoryPressureWarning || level == driver.MemoryPressureCritical {
		return level, true
	}
	return 0, false
}

// readFifthCapabilities reads the fifth capability byte, which ends the environment after the fourth, whose bits are all taken; a runtime built before it, which ends at the fourth, reads as having none of its bits. Its bits: capWebSnapshot, capWebSubresources, capNowPlaying, capAgeSignals, capAttest, capTrimMemory and capHardwareKeyboard.
func readFifthCapabilities(r *reader) byte {
	if len(r.buf) > 0 {
		return r.byte()
	}
	return 0
}

// readInterfaceOrientation reads the interface orientation byte appended after
// the fifth capability byte; an older runtime that ends at the fifth byte
// reports 0.
func readInterfaceOrientation(r *reader) driver.Orientation {
	if len(r.buf) == 0 {
		return 0
	}
	return driver.SingleOrientation(driver.Orientation(r.byte()))
}

// Accessibility preference bits following the interface orientation byte (Protocol.A11Y_*).
const (
	a11yCaptions      = 1
	a11yMonoAudio     = 2
	a11ySwitchControl = 4
)

// readAccessibilityFlags reads the optional accessibility preferences byte following interface orientation; older runtimes leave it out.
func readAccessibilityFlags(r *reader, env *driver.Environment) {
	if len(r.buf) == 0 {
		return
	}
	flags := r.byte()
	env.Captions = flags&a11yCaptions != 0
	env.MonoAudio = flags&a11yMonoAudio != 0
	env.SwitchControl = flags&a11ySwitchControl != 0
}

// capFolderHandles is the fourth capability byte's bit for a runtime that keeps opened document descriptors across folder reads (Protocol.CAP_FOLDER_HANDLES): an older runtime treats every folder op other than folderList as a stateless folderRead, so Go opens handles only when this bit is set.
const capFolderHandles = 16

// capFolderPersist is the fourth capability byte's bit for a runtime that supports persistent directory grants: pickDirPersist on ItemPickDirectories and folderReopen / folderRelease on msgFolder (Protocol.CAP_FOLDER_PERSIST).
const capFolderPersist = 32

// pickDirPersist is bit 31 of ItemPickDirectories's limit word requesting a persistable SAF read grant (Protocol.PICK_DIR_PERSIST); older runtimes ignore the limit word.
const pickDirPersist = 1 << 31

// pickDirWrite is bit 30 of ItemPickDirectories's limit word asking for a grant that writes, persisted for writing too with pickDirPersist (Protocol.PICK_DIR_WRITE); older runtimes ignore it.
const pickDirWrite = 1 << 30

// capFetchNoRedirect is the fourth capability byte's bit for a runtime that honors fetchNoRedirect in Downloads.java without following HTTP redirects (Protocol.CAP_FETCH_NO_REDIRECT): without it, Go refuses checked image fetches rather than letting HttpURLConnection follow redirects unchecked.
const capFetchNoRedirect = 64

// capDataSync is the fourth capability byte's bit for a runtime that reads extDataSync and runs DataSyncService (Protocol.CAP_DATA_SYNC): Go sends extDataSync only when this bit is set.
const capDataSync = 128

// readEnvironmentCapabilities reads the environment as readEnvironment does, with the third and fourth capability bytes, which say what the runtime itself can do (cap* bits) rather than the device, so they stay out of driver.Environment.
func readEnvironmentCapabilities(r *reader) (driver.Environment, byte, byte) {
	env := driver.Environment{
		OS:                     driver.OSAndroid,
		CanvasBackend:          driver.CanvasBackendSkia,
		AccessibilityDocuments: true,
		HasWebView:             true,
		WebViewCapabilities:    driver.WebViewCapabilities{FilterNavigation: true},
		// ViewConfiguration.getDoubleTapTimeout's, the same on every device.
		DoubleClickInterval: 300 * time.Millisecond,
		SafeArea:            driver.Edges{Top: r.points(), Right: r.points(), Bottom: r.points(), Left: r.points()},
		KeyboardHeight:      r.points(),
		FontScale:           r.float(),
		PixelRatio:          r.float(),

		// The runtime's alarms show them, its receiver setting them again after a reboot.
		ScheduledNotifications: true,
		// Its notifications' actions, a reply's text through RemoteInput.
		NotificationActions: true,
		NotificationReply:   true,
		// A notification channel of each sound file's.
		NotificationSound: true,
		Gamepads:          true,
	}
	flags := r.byte()
	env.Dark = flags&1 != 0
	env.ReduceMotion = flags&2 != 0
	env.IncreaseContrast = flags&128 != 0
	env.ScreenReader = flags&4 != 0
	env.RTL = flags&8 != 0
	env.Camera = flags&64 != 0
	switch {
	case flags&32 != 0:
		env.Lifecycle = driver.LifecycleBackground
	case flags&16 != 0:
		env.Lifecycle = driver.LifecycleInactive
	}
	// The first byte's bits are all taken; a second holds what else the device can do.
	more := r.byte()
	env.Speak = more&1 != 0
	// A camera the app may read frames of: one the device has, and CAMERA in the app's manifest.
	env.ScanCode = more&2 != 0
	env.CanRequestReview = more&4 != 0
	if more&8 != 0 {
		env.Network = &driver.Network{Online: more&16 != 0, Expensive: more&32 != 0}
	}
	// Play Games Services available through the runtime reflection hook.
	env.CanUseGameServices = more&64 != 0
	// Google Play Games Services Snapshots client is present and signed in.
	env.CloudStorage = more&128 != 0
	env.Idiom = driver.Idiom(r.byte())
	env.Locale = r.str()
	env.DeviceName = r.str()
	env.DeviceModel = r.str()
	// The toolbar's heights, without and with a large title.
	env.HeaderHeight, env.LargeHeaderHeight = r.points(), r.points()
	env.OSVersion.Major = int(r.u32()) // the API level

	switch r.byte() {
	case 1: // none
		env.ThermalState = driver.ThermalNominal
	case 2, 3: // light, moderate
		env.ThermalState = driver.ThermalFair
	case 4: // severe
		env.ThermalState = driver.ThermalSerious
	case 5, 6, 7: // critical, emergency, shutdown
		env.ThermalState = driver.ThermalCritical
	}
	switch r.byte() {
	case 1:
		env.LowPowerMode = driver.LowPowerOff
	case 2:
		env.LowPowerMode = driver.LowPowerOn
	}
	var third byte
	if len(r.buf) > 0 {
		if first := int(r.byte()); first >= 1 && first <= 7 {
			env.LocaleSettings.FirstDayOfWeek = first
		}
		env.LocaleSettings.HourCycle = r.str()
		env.LocaleSettings.MeasurementSystem = r.str()
		env.LocaleSettings.TemperatureUnit = r.str()
		env.LocaleSettings.Region = r.str()
		// The second capability byte's bits are all taken too; a third follows the locale settings, before the display, so a runtime built before it, which ends here, reads as having none of them. Its bits: capGPU, capExtendedMessages, capAudio, capSpeech, capHapticPatterns, capDiscoverServices and capFetchToFile.
		if len(r.buf) > 0 {
			third = r.byte()
		}
	}
	// Discovery travels in extended messages, so it needs both bits.
	env.DiscoverServices = third&capDiscoverServices != 0 && third&capExtendedMessages != 0
	env.Audio = third&capAudio != 0
	env.AudioPlaybackControls = env.Audio
	env.HapticPatterns = third&capHapticPatterns != 0
	env.Speech = third&capSpeech != 0
	env.GPU = third&capGPU != 0
	// The display follows the third capability byte.
	if len(r.buf) > 0 && r.byte() != 0 && len(r.buf) >= 20 {
		id := r.u32()
		frame := driver.Bounds{Size: driver.Size{Width: r.points(), Height: r.points()}}
		env.DisplayID = strconv.FormatUint(uint64(id), 10)
		env.Displays = []driver.DisplayInfo{{ID: env.DisplayID, Frame: frame, VisibleFrame: frame,
			Scale: env.PixelRatio, Main: id == 0, RefreshRate: float64(r.float()), MaxRefreshRate: float64(r.float())}}
	}
	// Older runtimes end after the display; newer ones append the last accepted invocation so the first root render can read mobile.OpenedURL.
	if len(r.buf) > 0 {
		env.OpenedURL = r.str()
	}
	// The third capability byte's bits are all taken; a fourth ends the environment, so a runtime built before it, which ends at the opened URL, reads as having none of them. Its bits: capExtendedSensors, capAuthSession, capVideoPiP, capCapture and capFolderHandles.
	var fourth byte
	if len(r.buf) > 0 {
		fourth = r.byte()
	}
	env.InstallChannel = readInstallChannel()
	return env, third, fourth
}

// writeWebCookies writes a msgCookies as NsgoView.cookies reads it: the surface, the request's count and its op, then what the op takes: each cookie to set as a URL it goes to and its Set-Cookie value, which CookieManager.setCookie takes, the URL whose cookies to list, or nothing to clear.
func writeWebCookies(w *writer, surface, count uint32, r *driver.WebCookiesRequest) {
	w.u32(surface)
	w.u32(count)
	w.byte(byte(r.Op))
	switch r.Op {
	case driver.WebCookiesList:
		w.str(r.Filter.URL)
	case driver.WebCookiesSet:
		w.u32(uint32(len(r.Cookies)))
		for _, c := range r.Cookies {
			w.str(c.URL())
			w.str(c.SetCookie())
		}
	}
}

// readWebCookiesSet reads a msgCookiesSet: the surface and the count of the request it answers, an error, "" for none, and the request's op, which for a list is followed by its URL and the Cookie header CookieManager.getCookie gave for it.
func readWebCookiesSet(r *reader) (uint32, driver.Event) {
	surface, count := r.u32(), r.u32()
	ev := driver.Event{Kind: driver.EventWebCookies, Count: count, Text: r.str()}
	if driver.WebCookiesOp(r.byte()) == driver.WebCookiesList {
		u, header := r.str(), r.str()
		if ev.Text == "" {
			ev.Data = cookiesOfHeader(u, header)
		}
	}
	return surface, ev
}

// cookiesOfHeader returns the cookies of a Cookie header CookieManager gave for rawURL: names and values alone, for the URL's host, as CookieManager tells nothing else.
func cookiesOfHeader(rawURL, header string) []driver.WebCookie {
	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	cookies := []driver.WebCookie{}
	for pair := range strings.SplitSeq(header, ";") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		// Chromium writes a cookie without a name as its value alone.
		name, value, ok := strings.Cut(pair, "=")
		if !ok {
			name, value = "", pair
		}
		cookies = append(cookies, driver.WebCookie{Name: name, Value: value, Domain: host})
	}
	return cookies
}

// menuFromAccess is the text of an EventContextMenu assistive technology asked for (Protocol.MENU_FROM_ACCESS), whose point and size are the canvas node it is on.
const menuFromAccess = "access"

// readEvent reads a msgEvent as NsgoView.event writes it: the target surface,
// the event, its payload string and the optional v2 attachment generation.
func readEvent(r *reader, ids *eventIDs) (uint32, driver.Event, string, uint64) {
	// The surface the event is for: 0 for the activity's view, else an overlay's.
	from := r.u32()
	kind := driver.EventKind(r.byte())
	if ids != nil {
		kind = ids[kind]
	}
	ev := driver.Event{
		Kind:  kind,
		ID:    driver.NodeID(r.u32()),
		Count: r.u32(),
		Point: driver.Point{X: r.points(), Y: r.points()},
		Text:  r.str(),
		Size:  driver.Size{Width: r.points(), Height: r.points()},
		Index: int(int32(r.u32())),
		// A gesture's; zero for other events.
		Phase:    driver.GesturePhase(r.byte()),
		Velocity: driver.Point{X: r.points(), Y: r.points()},
		Value:    r.float(),
	}
	ev.Navigation = readNavigation(r)
	// A video's; zero for other events.
	ev.Time = time.Duration(r.u64()) * time.Millisecond
	ev.Duration = time.Duration(r.u64()) * time.Millisecond
	ev.Buffering = r.byte() != 0
	ev.RateChangeable = ev.Kind == driver.EventLoad
	// A native view's callback's arguments, as JSON, and whether
	// an animation finished.
	data := r.str()
	ev.Finished = r.byte() != 0
	// A pointer's position in its root view and modifier keys.
	ev.Page = driver.Point{X: r.points(), Y: r.points()}
	ev.Position = driver.Point{X: r.points(), Y: r.points()}
	if ev.Kind == driver.EventPan {
		// A pan's page point comes in the pointer's page slot.
		ev.PagePosition = ev.Page
		ev.ScreenPosition = ev.Page
		ev.Pointer = driver.PointerTouch
	}
	switch ev.Kind {
	case driver.EventPress, driver.EventPressDown, driver.EventPressUp, driver.EventLongPress:
		// Touch presses carry Count >= 1 and Index >= 0; keyboard activation
		// (Index == -1) and accessibility clicks (Count == 0) leave Pointer unset.
		if ev.Count > 0 && ev.Index >= 0 {
			ev.Pointer = driver.PointerTouch
		}
	}
	if ev.Kind == driver.EventScreenInsets {
		// A screen's insets come in the point (top, right) and size (bottom, left) slots.
		ev.Insets = driver.Edges{Top: ev.Point.X, Right: ev.Point.Y, Bottom: ev.Size.Width, Left: ev.Size.Height}
		ev.Point, ev.Size = driver.Point{}, driver.Size{}
	}
	if ev.Kind == driver.EventContextMenu && ev.Text == menuFromAccess {
		ev.Keyboard, ev.Bounds = true, driver.Bounds{Origin: ev.Point, Size: ev.Size}
		ev.Text, ev.Point, ev.Size = "", driver.Point{}, driver.Size{}
	}
	mods := r.byte()
	ev.Modifiers = driver.Modifiers{Control: mods&1 != 0, Alt: mods&2 != 0, Shift: mods&4 != 0, Platform: mods&8 != 0}
	ev.Button = driver.MouseButton(r.byte())
	if ev.Kind == driver.EventError && ev.Navigation != nil && data == webProcessGoneDomain {
		// A web view whose renderer process is gone carries why in text, "crashed" or "killed", and RenderProcessGoneDetail.didCrash in index.
		gone := driver.WebProcessGoneEvent(ev.Navigation.URL, data, ev.Index, ev.Text)
		ev.Text, ev.Data, ev.Index, data = gone.Text, gone.Data, 0, ""
	} else if ev.Kind == driver.EventError && ev.Navigation != nil && data == webEngineMissingDomain {
		ev.Data, data = &driver.WebFailure{Err: driver.WebEngineMissing(errors.New(ev.Text))}, ""
	} else if ev.Kind == driver.EventError && ev.Navigation != nil && data != "" {
		// A web view's platform failure carries its domain in data and its code in index.
		ev.Data, ev.Index, data = &driver.WebFailure{Domain: data, Code: ev.Index}, 0, ""
	}
	if ev.Kind == driver.EventNotificationPress && data != "" {
		// The choice of one of the notification's actions carries the action and the reply typed in data.
		if action, text, ok := parseNotificationPressJSON(data); ok && action != "" {
			ev.Data = &driver.NotificationResponse{ActionID: action, Text: text}
		}
		data = ""
	}
	if ev.Kind == driver.EventAccessibilityAction && data != "" {
		// A canvas node action carries its node ID in data and optional progress flag in finished.
		ev.CanvasNode, ev.HasValue, ev.Finished, data = data, ev.Finished, false, ""
	}
	if ev.Kind == driver.EventCompositionChange && data != "" {
		readComposition(&ev, data)
		data = ""
	}
	if ev.Kind == driver.EventSelectionChange {
		// A selection area's numbers are a space apart. A field's one number, and its text after a colon, are for shownTexts.
		if number, _, _ := strings.Cut(data, ":"); strings.Contains(number, " ") {
			readSelection(&ev, data)
			data = ""
		}
	}
	var gen uint64
	if len(r.buf) >= 8 {
		gen = r.u64()
	}
	return from, ev, data, gen
}

// readComposition reads the selection and clauses of a composition as ComposingSpans.describe writes them: numbers a space apart, the selection's start and end, -1 for none, then six for each clause.
func readComposition(ev *driver.Event, detail string) {
	var n []int
	for f := range strings.FieldsSeq(detail) {
		v, err := strconv.Atoi(f)
		if err != nil {
			return
		}
		n = append(n, v)
	}
	if len(n) < 2 {
		return
	}
	if n[0] >= 0 {
		ev.CompositionSelection, ev.HasCompositionSelection = driver.TextRange{Start: n[0], End: n[1]}, true
	}
	color := func(argb int) driver.Color {
		c := uint32(int32(argb))
		return driver.Color(c<<8 | c>>24)
	}
	for c := range slices.Chunk(n[2:], 6) {
		if len(c) < 6 {
			return
		}
		clause := driver.CompositionClause{Range: driver.TextRange{Start: c[0], End: c[1]}, Color: color(c[3]), Background: color(c[4]), LineColor: color(c[5])}
		if c[2] == 0 {
			clause.Underline = driver.CompositionUnderlineNone
		}
		ev.Clauses = append(ev.Clauses, clause)
	}
}

// readSelection reads what a selection area's texts have selected as Selection.Report.detail writes it: numbers a space apart, the box of the selected lines and the caret at the focus, x, y, width and height each, then the ID, start and end of each text.
func readSelection(ev *driver.Event, detail string) {
	f := strings.Fields(detail)
	if len(f) < 11 || (len(f)-8)%3 != 0 {
		return
	}
	var box [8]driver.Points
	for i := range box {
		v, err := strconv.ParseFloat(f[i], 32)
		if err != nil {
			return
		}
		box[i] = driver.Points(v)
	}
	ranges := make([]driver.SelectedRange, 0, (len(f)-8)/3)
	for r := range slices.Chunk(f[8:], 3) {
		id, err := strconv.ParseUint(r[0], 10, 32)
		start, err2 := strconv.Atoi(r[1])
		end, err3 := strconv.Atoi(r[2])
		if err != nil || err2 != nil || err3 != nil {
			return
		}
		ranges = append(ranges, driver.SelectedRange{ID: driver.NodeID(id), Start: start, End: end})
	}
	ev.Ranges = ranges
	ev.SelectionGeometry = &driver.SelectionGeometry{
		Range: driver.Bounds{Origin: driver.Point{X: box[0], Y: box[1]}, Size: driver.Size{Width: box[2], Height: box[3]}},
		Focus: driver.Bounds{Origin: driver.Point{X: box[4], Y: box[5]}, Size: driver.Size{Width: box[6], Height: box[7]}},
	}
}

// notificationActionsJSON is a notification's actions as Notifications.show reads and a scheduled one keeps them, "" for none.
func notificationActionsJSON(actions []driver.NotificationAction) string {
	if len(actions) == 0 {
		return ""
	}
	var b []byte
	b = append(b, '[')
	for i, a := range actions {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, `{"id":`...)
		b = appendWireJSONString(b, a.ID)
		b = append(b, `,"title":`...)
		b = appendWireJSONString(b, a.Title)
		if a.Destructive {
			b = append(b, `,"destructive":true`...)
		}
		if a.Reply {
			b = append(b, `,"reply":true`...)
		}
		if a.ReplyPlaceholder != "" {
			b = append(b, `,"placeholder":`...)
			b = appendWireJSONString(b, a.ReplyPlaceholder)
		}
		b = append(b, '}')
	}
	b = append(b, ']')
	return string(b)
}

// decodeWheelEvent unpacks EventWheel's Android wire layout: Delta travels in
// Velocity, touchpad release Velocity travels in Size, and Precise travels in
// Value.
func decodeWheelEvent(ev *driver.Event) {
	ev.Delta, ev.Velocity, ev.Size, ev.Precise, ev.Value =
		ev.Velocity, driver.Point{X: ev.Size.Width, Y: ev.Size.Height}, driver.Size{}, ev.Value != 0, 0
}

// readNavigation reads the web navigation state NsgoView.event writes
// last, nil for events without one.
func readNavigation(r *reader) *driver.WebNavigation {
	flags := r.byte()
	if flags&1 == 0 {
		return nil
	}
	return &driver.WebNavigation{
		Loading:      flags&2 != 0,
		CanGoBack:    flags&4 != 0,
		CanGoForward: flags&8 != 0,
		URL:          r.str(),
		Title:        r.str(),
	}
}

// autofillHints are Android's autofill hints of each AutoComplete, as
// NSH's: "" turns autofill off and "-" leaves it to the system.
var autofillHints = map[driver.AutoComplete]string{
	driver.AutoCompleteDefault: "-", driver.AutoCompleteOff: "",
	driver.AutoCompleteUsername: "username", driver.AutoCompletePassword: "password",
	driver.AutoCompleteNewPassword: "newPassword", driver.AutoCompleteOneTimeCode: "smsOTPCode",
	driver.AutoCompleteEmail: "emailAddress", driver.AutoCompleteTel: "phone", driver.AutoCompleteName: "personName",
	driver.AutoCompleteGivenName: "personGivenName", driver.AutoCompleteFamilyName: "personFamilyName",
	driver.AutoCompleteMiddleName: "personMiddleName", driver.AutoCompleteNickname: "nickname",
	driver.AutoCompleteOrganization: "organization", driver.AutoCompleteStreetAddress: "postalAddress",
	driver.AutoCompleteAddressLine1: "streetAddress", driver.AutoCompleteAddressLine2: "extendedAddress",
	driver.AutoCompleteCity: "addressLocality", driver.AutoCompleteRegion: "addressRegion",
	driver.AutoCompletePostalCode: "postalCode", driver.AutoCompleteCountry: "addressCountry",
	driver.AutoCompleteCreditCardNumber: "creditCardNumber", driver.AutoCompleteCreditCardExpiration: "creditCardExpirationDate",
	driver.AutoCompleteCreditCardSecurityCode: "creditCardSecurityCode", driver.AutoCompleteCreditCardName: "personName",
	driver.AutoCompleteURL: "url", driver.AutoCompleteBirthdate: "birthDateFull",
}

// writeEditing appends ItemInput's editing props, which the runtime's
// InputField reads after the accessory: multiline, maxLength, what Return
// does (InputConfig.Submit), the return key, capitalization, flags (no
// autocorrection, no caret), the autofill hint, the placeholder and caret
// colors (RGBA, 0 for the platform's), the PasteBehavior, the padding and,
// for a runtime that reads it (featSelectionHighlight), the highlight
// color, whose handles are its own.
func writeEditing(w *writer, in *driver.InputConfig, sendHighlight bool) {
	w.flags(in.Multiline)
	w.u32(uint32(max(in.MaxLength, 0)))
	w.byte(byte(in.Submit()))
	w.byte(byte(in.ReturnKey))
	w.byte(byte(in.AutoCapitalize))
	w.flags(in.NoAutoCorrect, in.HideCaret, in.HideIndicator)
	hint, ok := autofillHints[in.AutoComplete]
	if !ok {
		hint = "-"
	}
	w.str(hint)
	w.u32(uint32(in.PlaceholderColor))
	w.u32(uint32(in.Caret()))
	w.byte(byte(in.PasteBehavior))
	// Padding, top, right, bottom and left in points, as InputField reads
	// after the paste behavior: a multiline field scrolls under it.
	w.points(in.Padding.Top)
	w.points(in.Padding.Right)
	w.points(in.Padding.Bottom)
	w.points(in.Padding.Left)
	if sendHighlight {
		w.u32(uint32(in.SelectionColor.SelectionHighlight(highlightTint)))
	}
}

// highlightTint is the opacity Android draws an opaque selection color at,
// as its text views' highlight of the theme's accent.
const highlightTint float32 = 0.33

// writeScrollConfig writes scroll behavior, insets, zoom limits, the header inset and the edge effects in top, right, bottom, left order. Each edge has a mode (0 for none, 1 for soft, 2 for hard) and when drawn its extent in points and its tint and hairline colors (RGBA). The bundled Scrolling.Config.read stops there. Runtimes advertising capScrollFadingAndPin also read the four bar insets and two fading edge lengths.
func writeScrollConfig(w *writer, c *driver.ScrollConfig, sendScrollFadingAndPin bool) {
	b := &c.Behavior
	w.flags(c.Horizontal, c.HideIndicator)
	w.flags(b.Paging, b.DisableIntervalMomentum, b.NoScroll, b.NoBounces, c.Refreshable, c.Refreshing,
		c.NoBouncesZoom, c.NoPinchZoom)
	w.flags(c.CenterContent)
	w.points(b.SnapToInterval)
	w.byte(byte(b.SnapToAlignment))
	w.u32(uint32(len(b.SnapToOffsets)))
	for _, o := range b.SnapToOffsets {
		w.points(o)
	}
	w.float(b.Deceleration())
	in := b.ContentInset
	w.points(in.Top)
	w.points(in.Right)
	w.points(in.Bottom)
	w.points(in.Left)
	w.byte(byte(b.KeyboardDismissMode))
	w.byte(byte(b.KeyboardShouldPersistTaps))
	w.float(c.MinZoomScale)
	w.float(c.MaxZoomScale)
	w.float(c.ZoomScale)
	w.points(b.RefreshIndicator)
	w.points(c.HeaderInset)
	for i := range c.Edges {
		e := &c.Edges[i]
		switch e.Drawn() {
		case driver.EdgeEffectSoft:
			w.byte(1)
		case driver.EdgeEffectHard:
			w.byte(2)
		default:
			w.byte(0)
			continue
		}
		w.points(e.Extent)
		w.u32(uint32(e.Tint))
		w.u32(uint32(e.Line))
	}
	if sendScrollFadingAndPin {
		bar := b.BarInset()
		w.points(bar.Top)
		w.points(bar.Right)
		w.points(bar.Bottom)
		w.points(bar.Left)
		w.points(b.FadingEdge.Start)
		w.points(b.FadingEdge.End)
	}
}

// readPaste reads the paste an EventPaste carries in its data: lines of "html\t" and UTF-8 HTML in base64, "uri\t" and a file: URL, or "file\t", a MIME type, a tab and the bytes in base64.
func readPaste(text, data string) *driver.PasteEvent {
	p := &driver.PasteEvent{Text: text}
	for line := range strings.SplitSeq(data, "\n") {
		kind, rest, _ := strings.Cut(line, "\t")
		switch kind {
		case "html":
			if b, err := base64.StdEncoding.DecodeString(rest); err == nil {
				p.HTML += string(b)
			}
		case "uri":
			p.URIs = append(p.URIs, rest)
		case "file":
			mime, b64, _ := strings.Cut(rest, "\t")
			if b, err := base64.StdEncoding.DecodeString(b64); err == nil {
				p.Files = append(p.Files, driver.PastedFile{MIME: mime, Data: b})
			}
		}
	}
	return p
}

// readPicked reads the files an EventPick carries in its data, one per
// line: the name, the MIME type, the width, the height, the time it was
// last changed in milliseconds and the bytes: "file:" and the path of the
// file in Java's pick cache that holds them, which it removes, or base64,
// from a runtime older than the engine or on another machine. When
// maxFiles > 0, any extra records beyond the number of URIs picked are
// dropped.
func readPicked(data, cacheDir string, maxFiles int) []driver.PickedFile {
	var files []driver.PickedFile
	for line := range strings.SplitSeq(data, "\n") {
		if maxFiles > 0 && len(files) >= maxFiles {
			break
		}
		f := strings.Split(line, "\t")
		if len(f) != 6 {
			continue
		}
		var file driver.PickedFile
		if p, ok := strings.CutPrefix(f[5], "file:"); ok {
			if p, ok = pickedCachePath(cacheDir, p); !ok {
				continue
			}
			file, ok = driver.ReadPickedFile(p)
			os.Remove(p)
			os.Remove(path.Dir(p)) // fails until its last image is read
			if !ok {
				continue
			}
			file.Modified = time.Time{}
		} else if b, err := base64.StdEncoding.DecodeString(f[5]); err == nil {
			file.Data = b
		} else {
			continue
		}
		w, _ := strconv.Atoi(f[2])
		h, _ := strconv.Atoi(f[3])
		file.Name, file.MIME, file.Size = f[0], f[1], driver.Size{Width: driver.Points(w), Height: driver.Points(h)}
		if ms, _ := strconv.ParseInt(f[4], 10, 64); ms > 0 {
			file.Modified = time.UnixMilli(ms)
		}
		files = append(files, file)
	}
	return files
}

// readDropped reads the file: URLs of what an EventFileDrop drops from the
// paths of the copies Java made, one per line. A path outside
// <cacheDir>/nsgo-files/drop* is dropped.
func readDropped(data, cacheDir string) []string {
	var uris []string
	for line := range strings.SplitSeq(data, "\n") {
		if p, ok := copiedPath(cacheDir, "drop", line); ok {
			uris = append(uris, (&url.URL{Scheme: "file", Path: p}).String())
		}
	}
	return uris
}

// pickedCachePath verifies that p names a file directly inside Java's pick
// cache (<cacheDir>/nsgo-files/pick*/*) and returns its cleaned POSIX path.
func pickedCachePath(cacheDir, p string) (string, bool) {
	return copiedPath(cacheDir, "pick", p)
}

// copiedPath is p's cleaned path where it names a file directly inside a
// directory Java made for copies (<cacheDir>/nsgo-files/<prefix>*/*).
func copiedPath(cacheDir, prefix, p string) (string, bool) {
	if cacheDir == "" || p == "" || strings.ContainsAny(p, "\x00\r\n\t") || strings.ContainsAny(cacheDir, "\x00\r\n\t") {
		return "", false
	}
	if !path.IsAbs(cacheDir) || !path.IsAbs(p) {
		return "", false
	}
	base := path.Join(path.Clean(cacheDir), "nsgo-files")
	clean := path.Clean(p)
	rel, ok := strings.CutPrefix(clean, base+"/")
	if !ok {
		return "", false
	}
	sub, name, ok := strings.Cut(rel, "/")
	if !ok || !strings.HasPrefix(sub, prefix) || name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
		return "", false
	}
	return clean, true
}

// readFiles reads the files an EventFiles carries in its data, one per
// line: the name, the MIME type and the path of the copy Java made. Any
// record whose path lies outside <cacheDir>/nsgo-files/pick* is dropped,
// and when maxFiles > 0 any extra lines beyond the picked URI count are
// dropped.
func readFiles(data, cacheDir string, maxFiles int) []driver.File {
	var files []driver.File
	for line := range strings.SplitSeq(data, "\n") {
		if maxFiles > 0 && len(files) >= maxFiles {
			break
		}
		f := strings.Split(line, "\t")
		if len(f) != 3 {
			continue
		}
		clean, ok := pickedCachePath(cacheDir, f[2])
		if !ok {
			continue
		}
		files = append(files, driver.File{Name: f[0], MIME: f[1], Path: clean, Temporary: true})
	}
	return files
}

// writeWebConfig encodes an ItemWeb's fields in the order WebNode.configure reads them.
func writeWebConfig(w *writer, c *driver.WebConfig) {
	w.str(c.Source.Src)
	w.str(c.Source.HTML)
	w.str(c.Source.BaseURL)
	w.str(c.InjectedJavaScript)
	// WebNode runs its bridge first, so the app's script can post.
	w.str(c.InjectedJavaScriptBeforeContent)
	w.str(c.UserAgent)
	w.str(c.UserAgentSuffix)
	// Android has no back and forward swipes.
	w.flags(c.NoScroll, c.NoJavaScript, c.Restricted, c.Incognito, c.Media&driver.WebMicrophone != 0, c.Media&driver.WebCamera != 0, c.PinchZoom, c.Subresources != nil)
	w.str(c.Hosts)
	w.str(c.Schemes)
	w.str(c.DownloadDir)
	w.u32(uint32(len(c.Headers)))
	for name, value := range c.Headers {
		w.str(name)
		w.str(value)
	}
	// Only a runtime that sets capWebSubresources reads the policy, which the flags' eighth bit says follows (filterWebSubresources).
	if p := c.Subresources; p != nil {
		w.str(strings.Join(p.Hosts, " "))
		w.str(strings.Join(p.Schemes, " "))
	}
}

// writeWebConfigWith encodes an ItemWeb's fields and, when sendCheckpoint is
// true (protocol feature featNativeCheckpoint), appends the opt-in checkpoint flag, whether the page is inspectable and whether the app says where downloads go, which a runtime built before the latter two does not look at.
func writeWebConfigWith(w *writer, c *driver.WebConfig, sendCheckpoint bool) {
	writeWebConfig(w, c)
	if sendCheckpoint {
		w.flags(c.PreserveState, c.Inspectable, c.DownloadStart)
	}
}

// readWebDownload decodes a JSON payload written by WebNode.reportDownload into a WebDownload.
func readWebDownload(data string) *driver.WebDownload {
	var download driver.WebDownload
	if json.Unmarshal([]byte(data), &download) != nil {
		return nil
	}
	return &download
}

// readWebDownloadRequest decodes a JSON payload written by WebNode.start into a WebDownloadRequest.
func readWebDownloadRequest(data string) *driver.WebDownloadRequest {
	var request driver.WebDownloadRequest
	if json.Unmarshal([]byte(data), &request) != nil {
		return nil
	}
	return &request
}

// writeTextPrepare writes the body of a TEXT_PREPARE message (after the text ID) as TextCache.prepare reads it, ending in the ID of the surface whose cache and density the text belongs to (0: the first).
func writeTextPrepare(w *writer, t *driver.AttributedText, surface uint32) {
	w.str(t.Text)
	writeStyle(w, &t.Style, true)
	w.u32(uint32(t.MaxLines))
	w.u32(uint32(len(t.Spans)))
	for _, sp := range t.Spans {
		w.u32(uint32(sp.Start)) // UTF-8 offsets; Java converts them
		w.u32(uint32(sp.End))
		writeStyle(w, &sp.Style, false)
		w.u32(uint32(sp.Background.Color)) // 0: none
		w.points(sp.Background.Radius)
		writeBackgroundInset(w, sp.Background.Top)
		writeBackgroundInset(w, sp.Background.Bottom)
	}
	// Java sizes each placeholder and places it in its line as core.TextAttachment.Ascent and Extent say.
	w.u32(uint32(len(t.Attachments)))
	for _, a := range t.Attachments {
		w.u32(uint32(a.Offset))
		w.points(a.Size.Width)
		w.points(a.Size.Height)
		w.byte(byte(a.Align))
		w.points(a.Descent)
	}
	// Where the line limit cuts, the shadow, then the decorations' styles, colors, thicknesses and underline offsets (NaN: the font's) of the text and each span.
	w.byte(byte(t.Ellipsize))
	w.u32(uint32(t.Shadow.Color)) // 0: none
	w.points(t.Shadow.Offset.X)
	w.points(t.Shadow.Offset.Y)
	w.points(t.Shadow.Radius)
	writeDecoration(w, &t.Style)
	for _, sp := range t.Spans {
		writeDecoration(w, &sp.Style)
	}
	// Last, one byte per span saying whether it is hidden or a link-only press target: the payload is length-framed, so a runtime that predates them stops before these and draws every span.
	for i := range t.Spans {
		sp := &t.Spans[i]
		w.flags(sp.Hidden, sp.LinkOnly())
	}
	// A first-line indent and then where lines break follow them only when the text has either, so a runtime that predates them reads every other text unchanged.
	if t.Style.Indent > 0 || t.Style.LineBreak != 0 {
		w.points(max(t.Style.Indent, 0))
	}
	if t.Style.LineBreak != 0 {
		w.byte(byte(t.Style.LineBreak))
	}
	// The surface ID comes after everything else, which a runtime that predates it never reads; the base style's flag says it is there.
	w.u32(surface)
}

// writeBackgroundInset writes either points or a fraction of the box's height.
func writeBackgroundInset(w *writer, inset driver.Length) {
	if percent, ok := inset.Percent(); ok {
		w.byte(1)
		w.float(percent / 100)
		return
	}
	points, _ := inset.Points()
	w.byte(0)
	w.points(points)
}

// writeDecoration writes how a text style's decoration lines are drawn, which Text.Style.readDecoration reads.
func writeDecoration(w *writer, t *driver.TextStyle) {
	w.byte(byte(t.DecorationStyle))
	w.u32(uint32(t.DecorationColor))
	w.points(t.DecorationThickness)
	offset := driver.Auto
	if o, ok := t.UnderlineOffset.Points(); ok {
		offset = o
	}
	w.points(offset)
}
