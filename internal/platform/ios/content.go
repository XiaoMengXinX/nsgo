//go:build ios

package ios

import (
	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// Text and canvas views draw into a content layer of their own, as on
// macOS: a plain CALayer whose delegate draws in drawLayer:inContext:,
// below the view's sublayers as a backing store's contents would be. The
// layers a style adds under the children (gradients, fills of shaped
// corners) then sit under the text too, where drawRect: would have drawn
// below them.

var (
	contentDrawer  objc.ID
	contentActions objc.ID
	// drawers maps content layers to their views.
	drawers = map[objc.ID]*view{}

	selSetContentsScale      = sel("setContentsScale:")
	selSetNeedsDisplayInRect = sel("setNeedsDisplayInRect:")
)

// contentZ puts a content layer below the view's other sublayers;
// selectionZ places text selection highlights below glyphs and above inline
// span backgrounds (textBgZ) and view backgrounds.
const (
	contentZ   = -1
	selectionZ = -2
	textBgZ    = -3
)

func registerContent() {
	drawer := register("NsgoContentDrawer", apple.Class("NSObject"), nil, []objc.MethodDef{{
		Cmd: sel("drawLayer:inContext:"),
		Fn:  drawContent,
	}})
	contentDrawer = objc.ID(drawer).Send(selNew)
	null := objc.ID(apple.Class("NSNull")).Send(sel("null"))
	dict := objc.ID(apple.Class("NSMutableDictionary")).Send(selNew)
	for _, k := range []string{"contents", "bounds", "position", "frame", "hidden", "contentsScale",
		"onOrderIn", "onOrderOut", "sublayers", "path", "fillColor"} {
		dict.Send(sel("setObject:forKey:"), null, apple.NSString(k))
	}
	contentActions = dict
}

// drawContent draws a view's text or canvas into its content layer, top
// down.
// nsgo:allow-duplicate The native view type belongs to its backend; top-down drawing and tinting live in apple.DrawContent.
func drawContent(_ objc.ID, _ objc.SEL, layer objc.ID, ctx uintptr) {
	v := drawers[layer]
	if v == nil || ctx == 0 {
		return
	}
	v.drawMu.Lock()
	hasDrawing := v.drawing != nil
	v.drawMu.Unlock()
	if v.layout == nil && !hasDrawing {
		return
	}
	// The layer holds the view and the ink of its text past it, and a
	// text's may be larger still (sizeContent) or clipped to a visible slice.
	h, f := float64(v.frame.Size.Height), v.contentFrame()
	if v.layout != nil {
		f = v.laidFrame
	}
	var paint func(bool)
	if hasDrawing {
		paint = func(baseUp bool) {
			if ch := canvases.Load(); ch != nil {
				ch.paint(v, ctx, layer, baseUp)
			}
		}
	}
	apple.DrawContent(layer, ctx, f, h, v.box, v.layout, v.animated, paint)
}

// redraw draws v's content again: now if some of v can be seen, else once it
// shows (surface.revisit). Lists keep rows out of sight, and hidden tabs and
// screens stay mounted.
func (v *view) redraw() {
	if v.contentLayer == 0 && v.layout == nil && v.drawing == nil {
		return
	}
	if v.canDisplay() {
		v.display()
		return
	}
	v.surface.content.Defer(v)
}

// redrawAnimated draws again what a canvas's animated arguments changed,
// as on macOS: the area apple.Damaged finds, or all of it.
// nsgo:allow-duplicate The native view type belongs to its backend; damage detection lives in apple.Damaged.
func (v *view) redrawAnimated() {
	if v.drawing == nil || len(v.played) == 0 || !v.surface.content.IsDisplayed(v) || v.surface.content.IsStale(v) || !v.shown() {
		v.redraw()
		return
	}
	area, whole := apple.Damaged(v.drawing, v.played, v.surface.animator.CanvasOps(v.id, v.drawing))
	switch {
	case whole:
		v.display()
	case area.Size.Width > 0:
		v.drawLayer().Send(selSetNeedsDisplayInRect, area)
	}
}

// drawLayer returns v's content layer, made on first use at v's size.
// nsgo:allow-duplicate The native view type belongs to its backend; layer creation lives in apple.NewContentLayer.
func (v *view) drawLayer() objc.ID {
	if v.contentLayer != 0 {
		return v.contentLayer
	}
	frame, full, clipped, ok := v.planContentFrame(false)
	if !ok {
		frame = apple.CGRect{}
	}
	v.laidFrame = frame
	v.needFrame = full
	v.surface.content.SetClipped(v, ok && clipped)
	layer := apple.NewContentLayer(
		contentActions, contentDrawer, v.contentScale(),
		v.kind == driver.KindText, v.drawing, apple.Z(contentZ),
		v.laidFrame, v.attachContentLayer,
	)
	v.contentLayer = layer
	drawers[layer] = v
	return layer
}

// nsgo:allow-duplicate The native view type belongs to its backend.
func contentParent(v *view) (*view, bool) {
	if v.up == nil {
		return nil, false
	}
	return v.up, true
}

func (v *view) contentNodeInfo() apple.ContentNodeInfo {
	s := v.surface
	vs := v.viewStyle()
	zooms := v.sc != nil && (v.sc.config.Zooms() || v.sc.zoom != 0)
	blocksEvict := v.transformBlocksClip() || zooms
	var at driver.Point
	if v.sc != nil {
		at = v.sc.at
	}
	alive := false
	root := false
	hidden := vs.Hidden
	if s != nil {
		alive = int(v.id) < len(s.views) && s.views[v.id] == v
		root = v.id == s.root || v.sheet != nil || v.headerWrap != 0 || v.pip != nil || s.accessories[v.id] != nil
		if hidden && s.inSlide(v) {
			hidden = false
		}
	}
	return apple.ContentNodeInfo{
		Alive:       alive,
		Root:        root,
		Hidden:      hidden,
		Frame:       v.frame,
		Shift:       v.shift,
		Clip:        vs.Clip,
		Scroll:      v.sc != nil,
		ScrollAt:    at,
		BlocksClip:  blocksEvict,
		BlocksEvict: blocksEvict,
	}
}

// shown reports whether some of v can be seen: in the tree, neither it nor an
// ancestor hidden, and not outside what the scroll views around it show.
func (v *view) shown() bool {
	return apple.IsVisible(v, contentParent, (*view).contentNodeInfo)
}

func (v *view) visibleClipRect() (driver.Bounds, bool) {
	return apple.VisiblePart(v, true, contentParent, (*view).contentNodeInfo)
}

func (v *view) transformBlocksClip() bool {
	return v.transformed || v.bound&driver.AnimatedTransformMask != 0
}

func (v *view) hasAncestor(ancestor *view) bool {
	return apple.HasAncestor(v, ancestor, contentParent)
}

// unclipSubtree restores full content layers (and wakes clip-deferred stale
// layers) under v once v gains a transform or bound transform animation.
// nsgo:allow-duplicate The native view type belongs to its backend; subtree unclipping lives in apple.ContentTracker.UnclipSubtree.
func (v *view) unclipSubtree() {
	s := v.surface
	if s == nil {
		return
	}
	s.content.UnclipSubtree(
		func(w *view) bool { return w.hasAncestor(v) },
		(*view).syncClippedContent,
		func(w *view) bool { return int(w.id) < len(s.views) && s.views[w.id] == w },
		(*view).canDisplay,
		(*view).display,
	)
}

// nsgo:allow-duplicate The native view type belongs to its backend; clip eligibility lives in apple.CanClipContent.
func (v *view) canClipContent() bool {
	if v.layout == nil {
		return false
	}
	return apple.CanClipContent(v, contentParent, (*view).contentNodeInfo)
}

func (v *view) canDisplay() bool {
	return apple.CanDisplayContent(
		v.shown(), v.layout != nil, v.contentLayer != 0, v.oversizedText,
		v.contentFrame, v.contentScale, v.canClipContent, v.visibleClipRect,
	)
}

// nsgo:allow-duplicate The native view type belongs to its backend; frame planning lives in apple.PlanContentLayerFrame.
func (v *view) planContentFrame(hasLaid bool) (frame, full apple.CGRect, clipped, ok bool) {
	full = v.contentFrame()
	frame, v.oversizedText, clipped, ok = apple.PlanContentLayerFrame(
		full, v.frame.Size, v.contentScale(), v.layout != nil,
		v.viewStyle().Rounded(), v.surface.content.IsClipped(v),
		v.canClipContent(), hasLaid, v.laidFrame, v.visibleClipRect,
	)
	return frame, full, clipped, ok
}

// revisit frees the backing stores of content that left the viewport, shifts
// viewport-clipped large text layers as they scroll, and schedules a draw for
// views that show again after a batch, scroll or layout animation.
func (s *surface) revisit() {
	s.content.Revisit(apple.ContentRevisitOps[*view]{
		Alive:      func(v *view) bool { return int(v.id) < len(s.views) && s.views[v.id] == v },
		CanDisplay: (*view).canDisplay,
		CanDiscard: (*view).canDiscardContent,
		NeedsClipSync: func(v *view) bool {
			return s.content.IsClipped(v) || v.oversizedText
		},
		Evict:       func(v *view) { apple.DiscardContentLayer(v.contentLayer) },
		SyncClipped: (*view).syncClippedContent,
		Display:     (*view).display,
	})
}

func (v *view) syncClippedContent() {
	apple.SyncClippedContentLayer(
		v.contentLayer, v.layout != nil, &v.needFrame, &v.laidFrame,
		v.planContentFrame, v.canDiscardContent,
		func() {
			v.surface.content.ClearDisplayed(v)
			v.surface.content.SetClipped(v, false)
			v.surface.content.Defer(v)
		},
		func(clipped bool) { v.surface.content.SetClipped(v, clipped) },
	)
}

func (v *view) canDiscardContent() bool {
	return apple.CanDiscardContent(v, contentParent, (*view).contentNodeInfo)
}

// nsgo:allow-duplicate The native view type belongs to its backend; span background grouping and layer sync live in apple.UpdateTextBackgroundLayers.
func (v *view) updateTextBackgrounds() {
	v.bgLayout, v.bgBox = v.layout, v.box
	if len(v.bgLayers) == 0 && !v.layout.HasBackgrounds() {
		return
	}
	apple.UpdateTextBackgroundLayers(&v.bgLayers, v.layout, boxRect(v.box), v.attachContentLayer, contentActions, textBgZ, v.contentScale)
}

// display draws v's content, which can be seen, when Core Animation next
// displays.
func (v *view) display() {
	if v.layout != nil && (v.bgLayout != v.layout || v.bgBox != v.box) {
		v.updateTextBackgrounds()
	}
	fresh := v.contentLayer == 0
	layer := v.drawLayer()
	displayed := v.surface.content.IsDisplayed(v)
	if !fresh && v.layout != nil {
		target, full, clipped, ok := v.planContentFrame(displayed)
		v.needFrame = full
		if !ok {
			return
		}
		v.surface.content.SetClipped(v, clipped)
		if target != v.laidFrame {
			v.laidFrame = target
			layer.Send(selSetFrame, target)
		}
	}
	if v.surface.content.MarkDisplayed(v) {
		apple.MarkContentLayerDisplayed(layer)
	}
	apple.DisplayContentLayer(layer)
}

// sizeContent fits v's content layer to its frame and its text's ink, clipping
// oversized text layers to a padded window around their visible slice.
func (v *view) sizeContent() {
	if apple.SizeContentLayer(
		v.contentLayer, v.layout != nil, v.viewStyle().Rounded(),
		v.surface.content.IsDisplayed(v), v.surface.content.IsClipped(v),
		&v.needFrame, &v.laidFrame, &v.oversizedText,
		func(clipped bool) { v.surface.content.SetClipped(v, clipped) },
		v.contentFrame, v.planContentFrame,
	) {
		v.redraw()
	}
}

// contentFrame is the frame of v's content layer: its bounds, grown to
// hold its text's ink past them.
func (v *view) contentFrame() apple.CGRect {
	w, h := float64(v.frame.Size.Width), float64(v.frame.Size.Height)
	if v.layout == nil {
		return apple.Rect(0, 0, w, h)
	}
	b := v.box
	return v.layout.ContentFrame(w, h, apple.Rect(float64(b.Origin.X), float64(b.Origin.Y), float64(b.Size.Width), float64(b.Size.Height)))
}

// rescale draws every content layer again at the surface's pixel scale.
// nsgo:allow-duplicate The native view type belongs to its backend; shader, GPU, and content scale updates follow the same walk as macOS.
func (s *surface) rescale() {
	for _, v := range s.views {
		if v != nil && v.shader != nil {
			if sh := shaders.Load(); sh != nil {
				sh.sizeShader(v)
			}
		}
		if g := gpus.Load(); g != nil && v != nil && v.gpu != nil {
			g.sizeView(v)
		}
		if v == nil {
			continue
		}
		if v.selectionLayer != 0 {
			v.selectionLayer.Send(selSetContentsScale, v.contentScale())
		}
		for _, l := range v.bgLayers {
			l.Send(selSetContentsScale, v.contentScale())
		}
		if v.contentLayer == 0 {
			continue
		}
		v.contentLayer.Send(selSetContentsScale, v.contentScale())
		v.sizeContent()
		v.redraw()
	}
}

// forgetContent clears Go references to v's content, selection, and span
// background layers, which stay attached to their native view and go with it
// (including through exit ghosts and navigation pop transitions).
// nsgo:allow-duplicate The native view type belongs to its backend; tracker cleanup lives in apple.ContentTracker.Forget.
func (v *view) forgetContent() {
	v.selectionLayer = 0
	v.bgLayers = nil
	v.bgLayout = nil
	v.oversizedText = false
	v.surface.content.Forget(v)
	if v.contentLayer != 0 {
		delete(drawers, v.contentLayer)
		v.contentLayer = 0
	}
}

// nsgo:allow-duplicate The native view type belongs to its backend; paint policy and static layer live in apple.CanvasPaint.
func (v *view) canvasState() *apple.CanvasPaint {
	cp, _ := v.canvas.(*apple.CanvasPaint)
	if cp == nil {
		cp = &apple.CanvasPaint{}
		v.canvas = cp
	}
	return cp
}

// paintCanvas plays v's drawing into ctx, its content layer's top-down
// context, over the layer of its static part where it keeps one, and
// sets where the next paint happens.
// nsgo:allow-duplicate The native view type belongs to its backend; painting and async gating live in apple.CanvasPaint.Paint.
func (v *view) paintCanvas(ctx uintptr, layer objc.ID, baseUp bool) {
	v.drawMu.Lock()
	d := v.drawing
	d.Retain()
	v.drawMu.Unlock()
	if d == nil {
		return
	}
	defer d.Release()
	c := v.canvasState()
	ops := v.surface.animator.CanvasOps(v.id, d)
	scale := v.contentScale()
	host := apple.CanvasHost{Ratio: scale, Redraw: v.redraw, Owner: v, BaseUp: baseUp}
	w, h := float64(v.frame.Size.Width), float64(v.frame.Size.Height)
	c.Paint(ctx, layer, d, ops, w, h, scale, host)
	v.played = append(v.played[:0], ops...)
}

// A view's backdrop is a UIVisualEffectView under its children with the
// system material its style names for a plain blur or a named material,
// Liquid Glass on iOS 26 and later when it asks for glass, or a
// CABackdropLayer with Core Animation's gaussianBlur and colorMatrix filters
// when color filters are set alone or over an unnamed-material blur, matching
// macOS. The background shows over the backdrop, where CSS has it, in a tint
// view over the CABackdropLayer (and left out of the view's own layer, which
// the backdrop layer would otherwise filter) or in UIVisualEffectView's
// contentView.

// hasGlass reports whether UIKit has Liquid Glass (iOS 26 and later).
func hasGlass() bool { return apple.Class("UIGlassEffect") != 0 }

// fitBackdrop lays v's backdrop out for style vs at size w by h.
func (v *view) fitBackdrop(vs *driver.ViewStyle, w, h float64) {
	apple.FitBackdrop(v.backdrop, vs, w, h)
	if v.backdropLayer != 0 || v.tintView != 0 {
		bounds := objc.Send[apple.CGRect](v.backdrop, selBounds)
		if v.backdropLayer != 0 {
			// A layer of its own would ease to its frame on its own.
			apple.WithoutAnimation(func() { v.backdropLayer.Send(selSetFrame, bounds) })
		}
		if v.tintView != 0 {
			v.tintView.Send(selSetFrame, bounds)
		}
	}
}

var selSetInteractive = sel("setInteractive:")

// tintLayer is the CALayer that draws v's background above its backdrop (UIVisualEffectView's contentView layer for backdropMaterial, or tintView's layer over CABackdropLayer for backdropFiltered), or 0 when v has no tinted backdrop.
func (v *view) tintLayer() objc.ID {
	if v.backdrop == 0 {
		return 0
	}
	switch v.backdropKind {
	case backdropMaterial:
		return v.backdrop.Send(sel("contentView")).Send(selLayer)
	case backdropFiltered:
		return v.tintView.Send(selLayer)
	default:
		return 0
	}
}

// styleTint draws the background above the backdrop on tintLayer(), with the same transition and presentation-value retargeting as the view's own layer. Only color changes touch it, so frames moving other properties leave a tint's transition alone. A background binding takes over immediately.
func (v *view) styleTint(vs *driver.ViewStyle) {
	v.backdropTint.Style(v.tintLayer(), vs, v.animated.Has(driver.PropBackground))
}

// setBackdrop gives v the backdrop its style asks for, or takes it away.
func (v *view) setBackdrop(vs *driver.ViewStyle) {
	prev := v.backdropKind
	next := chooseBackdrop(vs, hasGlass())
	plan := planBackdropTransition(prev, next, vs, v.animated.Has(driver.PropBackground))
	if plan.handoffToOuter {
		apple.HandoffBackground(v.tintLayer(), v.native.Send(selLayer))
	}
	if plan.recreate {
		if v.backdrop != 0 {
			apple.MoveBorders(v.native.Send(selLayer), 0)
			v.backdrop.Send(sel("removeFromSuperview"))
			v.backdrop, v.backdropLayer, v.tintView = 0, 0, 0
		}
		v.backdropKind = backdropNone
		v.glassInteractive = false
		v.backdropTint.Reset()
	}
	if next == backdropNone {
		return
	}
	const flexible = 2 | 16 // width and height
	if next == backdropFiltered {
		if v.backdrop == 0 {
			v.backdrop = objc.ID(apple.Class("UIView")).Send(selAlloc).Send(sel("initWithFrame:"), objc.Send[apple.CGRect](v.native, selBounds))
			v.backdrop.Send(sel("setAutoresizingMask:"), flexible)
			v.backdrop.Send(sel("setUserInteractionEnabled:"), false)
			v.backdrop.Send(selSetOpaque, false)
			v.backdropLayer = objc.ID(apple.Class("CABackdropLayer")).Send(selNew)
			v.backdrop.Send(selLayer).Send(sel("addSublayer:"), v.backdropLayer)
			v.backdropLayer.Send(selRelease)
			v.tintView = objc.ID(apple.Class("UIView")).Send(selAlloc).Send(sel("initWithFrame:"), objc.Send[apple.CGRect](v.backdrop, selBounds))
			v.tintView.Send(sel("setAutoresizingMask:"), flexible)
			v.tintView.Send(sel("setUserInteractionEnabled:"), false)
			v.tintView.Send(selSetOpaque, false)
			v.backdrop.Send(selAddSubview, v.tintView)
			v.tintView.Send(selRelease)
			v.native.Send(sel("insertSubview:atIndex:"), v.backdrop, 0)
			v.backdrop.Send(selRelease)
			v.backdropKind = next
		}
		if plan.clearOuterAnim {
			apple.ClearBackgroundAnimation(v.native.Send(selLayer))
		}
		apple.WithoutAnimation(func() {
			v.backdropLayer.Send(sel("setFilters:"), apple.BackdropFilters(vs.Effects.BackdropFilters))
		})
		b := objc.Send[apple.CGRect](v.native, selBounds)
		v.fitBackdrop(vs, b.Size.Width, b.Size.Height)
		apple.MoveBorders(v.native.Send(selLayer), v.borderHost())
		return
	}
	var effect objc.ID
	interactive := false
	if next == backdropGlass {
		effect = objc.ID(apple.Class("UIGlassEffect")).Send(sel("effectWithStyle:"), int(vs.Glass)-1)
		if objc.Send[bool](effect, sel("respondsToSelector:"), selSetInteractive) {
			interactive = vs.GlassInteractive
			effect.Send(selSetInteractive, interactive)
		}
	} else {
		effect = objc.ID(apple.Class("UIBlurEffect")).Send(sel("effectWithStyle:"), blurStyle(vs.Material))
	}
	if v.backdrop == 0 {
		v.backdrop = objc.ID(apple.Class("UIVisualEffectView")).Send(selAlloc).Send(sel("initWithEffect:"), effect)
		v.backdrop.Send(selSetFrame, objc.Send[apple.CGRect](v.native, selBounds))
		v.backdrop.Send(sel("setAutoresizingMask:"), flexible)
		v.native.Send(sel("insertSubview:atIndex:"), v.backdrop, 0)
		v.backdrop.Send(selRelease)
		v.backdropKind = next
	} else {
		v.backdrop.Send(sel("setEffect:"), effect)
	}
	v.glassInteractive = interactive
	v.backdrop.Send(sel("setUserInteractionEnabled:"), interactive)
	if plan.clearOuterAnim {
		apple.ClearBackgroundAnimation(v.native.Send(selLayer))
	}
	b := objc.Send[apple.CGRect](v.native, selBounds)
	v.fitBackdrop(vs, b.Size.Width, b.Size.Height)
	apple.MoveBorders(v.native.Send(selLayer), v.borderHost())
}

// borderHost is the layer v's per-side borders go in, above its backdrop and below its children: the glass's own layer, the tint over a filter backdrop, else the blur's content view, which draws the background; zero, v's own layer, without a backdrop.
func (v *view) borderHost() objc.ID {
	switch v.backdropKind {
	case backdropGlass:
		return objc.ID(apple.Msg(v.backdrop, selLayer))
	case backdropFiltered:
		return objc.ID(apple.Msg(v.tintView, selLayer))
	case backdropMaterial:
		return objc.ID(apple.Msg(objc.ID(apple.Msg(v.backdrop, sel("contentView"))), selLayer))
	}
	return 0
}
