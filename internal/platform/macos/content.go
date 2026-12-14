//go:build darwin && !ios

package macos

import (
	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// Text and canvas views draw into a content layer of their own: a plain
// CALayer whose delegate draws in drawLayer:inContext:, below the view's
// sublayers as a backing store's contents would be. No view implements
// drawRect:, so AppKit gives none a backing store and never asks one to
// draw. AppKit's display pass recorded every drawRect: into a display list
// and replayed it, and scrolling a clip view marked every drawRect: view
// of its document for display. A content layer draws again only when its
// content or its size changes, and only while some of it can be seen.

var (
	// contentDrawer is the delegate of every content layer, which does
	// not retain it.
	contentDrawer objc.ID
	// contentActions turns off implicit animations of content layers.
	contentActions objc.ID
	// drawers maps content layers to their views.
	drawers = map[objc.ID]*view{}

	selSetContentsScale         = sel("setContentsScale:")
	selSetNeedsDisplayInRect    = sel("setNeedsDisplayInRect:")
	selSetZPosition, selActions = sel("setZPosition:"), sel("setActions:")
	classCALayer                objc.ID
)

// contentZ puts a content layer below the view's other sublayers (its
// children and its border rings), where a backing store's contents draw.
// selectionZ places text selection highlights below text glyphs yet above
// inline span backgrounds (textBgZ), background fills (zFill = -1020), and
// inset shadows (zInset = -1000).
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
	keys := []string{"contents", "bounds", "position", "frame", "hidden", "contentsScale",
		"onOrderIn", "onOrderOut", "sublayers", "path", "fillColor"}
	dict := objc.ID(apple.Class("NSMutableDictionary")).Send(selNew)
	for _, k := range keys {
		dict.Send(sel("setObject:forKey:"), null, apple.NSString(k))
	}
	contentActions = dict
}

// drawContent draws a view's text or canvas into its content layer, top
// down as a flipped view's drawRect: did.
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

// redraw draws v's content again: now if some of v can be seen, else
// once it shows (surface.revisit). Lists keep rows out of sight, and
// hidden screens stay mounted.
func (v *view) redraw() {
	if v.contentLayer == 0 && v.layout == nil && v.drawing == nil && v.shader == nil {
		return
	}
	if v.canDisplay() {
		v.display()
		return
	}
	v.surface.content.Defer(v)
}

// redrawAnimated draws again what a canvas's animated arguments changed,
// as NSH's partial redraws: the area they cover in the ops it last drew
// and in those it plays now (apple.Damaged), or all of it where that
// cannot tell. Core Animation clips the replay of the whole drawing to
// the area, so the pixels are a full redraw's.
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
	zooms := v.sc != nil && (v.zooms() || v.sc.zoom != 1)
	blocksEvict := v.transformBlocksClip() || zooms
	var at driver.Point
	if v.sc != nil {
		at = v.sc.at
	}
	return apple.ContentNodeInfo{
		Alive:       s != nil && int(v.id) < len(s.views) && s.views[v.id] == v,
		Root:        s != nil && v.id == s.root,
		Hidden:      vs.Hidden,
		Frame:       v.frame,
		Shift:       v.shift,
		Clip:        vs.Clip,
		Scroll:      v.sc != nil,
		ScrollAt:    at,
		BlocksClip:  blocksEvict || v.viewProps().BeyondWindow || overlayPanelOf(v) != nil,
		BlocksEvict: blocksEvict,
	}
}

// shown reports whether some of v can be seen: in the tree, neither it
// nor an ancestor hidden, and not outside what the scroll views around it
// show. It reads the batches' state, as NSH's does, rather than ask
// AppKit for a window, hidden ancestors and a visible CGRect for every
// text a frame changes. Transforms are left out: one at most draws a view
// early or late.
func (v *view) shown() bool {
	return apple.IsVisible(v, contentParent, (*view).contentNodeInfo)
}

// shownPart is the part of v that can be seen, in v's own points, as
// shown finds it: the scroll views' offsets are those they show, which
// AppKit's geometry takes only once they commit.
func (v *view) shownPart() (driver.Bounds, bool) {
	return apple.VisiblePart(v, false, contentParent, (*view).contentNodeInfo)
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

// A transform or zoomable scroll view may place content within sight even when
// shown's unscaled layout bounds fall outside the scroll viewport.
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

// display draws v's content, which can be seen: a content layer when Core
// Animation next displays, a shader once the batch or the frame is
// applied.
func (v *view) display() {
	if v.shader != nil {
		if sh := shaders.Load(); sh != nil {
			sh.shadeLater(v.surface, v)
		}
		return
	}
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
			apple.MsgRect(layer, selSetFrame, target)
		}
	}
	if v.surface.content.MarkDisplayed(v) {
		apple.MarkContentLayerDisplayed(layer)
	}
	apple.DisplayContentLayer(layer)
}

// sizeContent keeps v's content layer over its bounds; a new size draws
// it again (needsDisplayOnBoundsChange). A frame as before is not sent:
// a table's cells keep theirs as their texts change, and the CGRect costs
// purego a reflected call each time. A text's layer keeps a larger frame
// (apple.KeptContent) and draws again within it, unless its view is
// rounded: Core Animation then blends the corners' edges a level apart.
// Oversized text layers render only a padded window around their visible slice.
func (v *view) sizeContent() {
	if v.shader != nil {
		if sh := shaders.Load(); sh != nil {
			sh.sizeShader(v)
		}
	}
	if g := gpus.Load(); g != nil && v.gpu != nil {
		g.sizeView(v)
	}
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

// rescale draws every content layer again at the window's backing scale.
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
// (including through exit fade/shrink ghosts).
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
