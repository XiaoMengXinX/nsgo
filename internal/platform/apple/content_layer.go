//go:build darwin

package apple

import (
	"math"
	"time"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

var (
	selLayerActions            = Sel("setActions:")
	selLayerDelegate           = Sel("setDelegate:")
	selLayerContentsScale      = Sel("setContentsScale:")
	selLayerZPosition          = Sel("setZPosition:")
	selLayerFrame              = Sel("setFrame:")
	selLayerRelease            = Sel("release")
	selLayerNew                = Sel("new")
	selLayerContents           = Sel("setContents:")
	selLayerNeedsDisplay       = Sel("setNeedsDisplay")
	selLayerNeedsDisplayResize = Sel("setNeedsDisplayOnBoundsChange:")
	selLayerContentsFlipped    = Sel("contentsAreFlipped")
	selLayerDrawsAsync         = Sel("setDrawsAsynchronously:")
)

// RectToBounds converts a CoreGraphics CGRect into driver.Bounds.
func RectToBounds(r CGRect) driver.Bounds {
	return driver.Bounds{
		Origin: driver.Point{X: driver.Points(r.Origin.X), Y: driver.Points(r.Origin.Y)},
		Size:   driver.Size{Width: driver.Points(r.Size.Width), Height: driver.Points(r.Size.Height)},
	}
}

// NewContentLayer allocates and configures a CALayer for text or canvas drawing
// and attaches it through attach. The layer starts synchronous
// (drawsAsynchronously == false) and with needsDisplayOnBoundsChange == false
// until MarkContentLayerDisplayed registers it.
func NewContentLayer(
	actions, delegate objc.ID,
	scale float64,
	isText bool,
	drawing *driver.Drawing,
	z float64,
	frame CGRect,
	attach func(objc.ID),
) objc.ID {
	layer := objc.ID(Msg(objc.ID(Class("CALayer")), selLayerNew))
	Msg(layer, selLayerActions, uintptr(actions))
	Msg(layer, selLayerDelegate, uintptr(delegate))
	MsgSetFloat64(layer, selLayerContentsScale, scale)
	if isText {
		SetContentsFormatRGBA8(layer)
	}
	if drawing != nil {
		StretchCanvas(layer, drawing)
	}
	MsgSetFloat64(layer, selLayerZPosition, z)
	MsgRect(layer, selLayerFrame, frame)
	attach(layer)
	Msg(layer, selLayerRelease) // its host superlayer retains it
	return layer
}

// DiscardContentLayer drops a content layer's backing store and stops bounds
// changes from re-rasterizing it while offscreen.
func DiscardContentLayer(layer objc.ID) {
	Msg(layer, selLayerNeedsDisplayResize, 0)
	Msg(layer, selLayerContents, 0)
}

// MarkContentLayerDisplayed enables bounds-change redisplay when a content
// layer becomes actively displayed.
func MarkContentLayerDisplayed(layer objc.ID) {
	Msg(layer, selLayerNeedsDisplayResize, 1)
}

// DisplayContentLayer schedules Core Animation to redraw layer.
func DisplayContentLayer(layer objc.ID) {
	Msg(layer, selLayerNeedsDisplay)
}

// CanDisplayContent reports whether a text or canvas view can currently
// populate its content layer: it must be shown, and if it is an oversized text
// view eligible for viewport clipping, it must have a non-empty visible clip
// slice. Scale and clip eligibility can walk the whole ancestor chain.
// Only query them when the layer needs a size or clipping decision.
func CanDisplayContent(
	shown, hasLayout, hasLayer, oversized bool,
	contentFrame func() CGRect,
	scale func() float64,
	canClip func() bool,
	visibleClip func() (driver.Bounds, bool),
) bool {
	if !shown {
		return false
	}
	if hasLayout {
		if !hasLayer {
			oversized = NeedsClippedContent(RectToBounds(contentFrame()), scale())
		}
		if oversized && canClip() {
			_, ok := visibleClip()
			return ok
		}
	}
	return true
}

// PlanContentLayerFrame chooses the target CALayer frame for a text or canvas
// view, returning whether the text exceeds the unclipped pixel budget
// (oversized), whether the target is viewport-clipped, and whether a non-empty
// visible slice exists (ok).
func PlanContentLayerFrame(
	full CGRect,
	viewSize driver.Size,
	scale float64,
	hasLayout, rounded, isClipped, canClip, hasLaid bool,
	laid CGRect,
	visibleClip func() (driver.Bounds, bool),
) (target CGRect, oversized, clipped, ok bool) {
	if !hasLayout {
		return full, false, false, true
	}
	fullBounds := RectToBounds(full)
	oversized = NeedsClippedContent(fullBounds, scale)
	var visible driver.Bounds
	var hasVisible bool
	if canClip && oversized {
		visible, hasVisible = visibleClip()
	}
	keeps := !rounded && !isClipped
	planned, clipped, ok := PlanTextContentFrame(
		fullBounds, viewSize, scale, canClip,
		visible, hasVisible, RectToBounds(laid), hasLaid, keeps,
	)
	if !ok {
		return CGRect{}, oversized, clipped, false
	}
	return BoundsRect(planned), oversized, clipped, true
}

// SizeContentLayer updates a content layer's frame for canvas or text views,
// returning whether the caller should schedule a redraw.
func SizeContentLayer(
	layer objc.ID,
	hasLayout, rounded, displayed, prevClipped bool,
	needFrame, laidFrame *CGRect,
	oversized *bool,
	setClipped func(bool),
	contentFrame func() CGRect,
	plan func(hasLaid bool) (target, full CGRect, clipped, ok bool),
) (needRedraw bool) {
	if layer == 0 {
		return false
	}
	if !hasLayout {
		*oversized = false
		setClipped(false)
		f := contentFrame()
		if f == *needFrame && f == *laidFrame {
			return false
		}
		*needFrame = f
		if f != *laidFrame {
			*laidFrame = f
			MsgRect(layer, selLayerFrame, f)
		}
		return false
	}
	prevLaid := *laidFrame
	target, full, clipped, ok := plan(displayed)
	if !clipped && !prevClipped && full == *needFrame && (!rounded || full == prevLaid) {
		return false
	}
	*needFrame = full
	if !ok {
		return false
	}
	setClipped(clipped)
	if target == prevLaid {
		return !clipped && !prevClipped && !rounded
	}
	*laidFrame = target
	MsgRect(layer, selLayerFrame, target)
	return target.Origin != prevLaid.Origin || clipped != prevClipped
}

// SyncClippedContentLayer updates an already-displayed oversized text layer as
// its viewport moves, evicting its backing store if it is no longer visible.
func SyncClippedContentLayer(
	layer objc.ID,
	hasLayout bool,
	needFrame, laidFrame *CGRect,
	plan func(hasLaid bool) (target, full CGRect, clipped, ok bool),
	canDiscard func() bool,
	onEvict func(),
	setClipped func(bool),
) {
	if layer == 0 || !hasLayout {
		return
	}
	target, full, clipped, ok := plan(true)
	*needFrame = full
	if !ok {
		if canDiscard() {
			DiscardContentLayer(layer)
			onEvict()
		}
		return
	}
	setClipped(clipped)
	if target != *laidFrame {
		*laidFrame = target
		MsgRect(layer, selLayerFrame, target)
		DisplayContentLayer(layer)
	}
}

// DrawContent draws either a canvas (when paintCanvas != nil) or a text layout
// into layer's CoreGraphics context ctx, flipped top-down and translated by
// -frame.Origin so viewport-clipped slices render at the layer's origin.
func DrawContent(
	layer objc.ID,
	ctx uintptr,
	frame CGRect,
	viewHeight float64,
	box driver.Bounds,
	layout *Layout,
	animated driver.AnimatedValues,
	paintCanvas func(baseUp bool),
) {
	if ctx == 0 || frame.Size.Width <= 0 || frame.Size.Height <= 0 {
		return
	}
	flipped := MsgBool(layer, selLayerContentsFlipped)
	if paintCanvas == nil && !flipped && !animated.Has(driver.PropTextColor) {
		if layout.DrawDirect(ctx, frame.Size.Height, frame.Origin.X, frame.Origin.Y, BoundsRect(box)) {
			return
		}
	}
	DrawTopDown(ctx, frame.Size.Height, !flipped, func(baseUp bool) {
		if frame.Origin.X != 0 || frame.Origin.Y != 0 {
			TranslateCTM(ctx, -frame.Origin.X, -frame.Origin.Y)
		}
		if paintCanvas != nil {
			paintCanvas(baseUp)
			return
		}
		layout.Draw(ctx, viewHeight, BoundsRect(box), baseUp)
		if animated.Has(driver.PropTextColor) {
			// A bound color paints over the whole text.
			Tint(ctx, frame, animated.TextColor)
		}
	})
}

// CanvasPaint combines CanvasAsyncPolicy with a cached static CGLayer for a
// macOS or iOS canvas view.
type CanvasPaint struct {
	Policy CanvasAsyncPolicy
	layer  *CanvasLayer
}

// Set resets cached layer and policy state for a new drawing, or nil when the
// view is released.
func (c *CanvasPaint) Set(d *driver.Drawing) {
	c.layer.Release()
	c.layer = nil
	c.Policy.Set(d)
}

// Paint plays d's ops into ctx (using a cached static CGLayer when stable) and
// updates layer's drawsAsynchronously flag according to paint frequency.
func (c *CanvasPaint) Paint(
	ctx uintptr,
	layer objc.ID,
	d *driver.Drawing,
	ops []driver.DrawOp,
	w, h, scale float64,
	host CanvasHost,
) {
	c.Policy.RecordPaint(time.Now())
	if kept := c.staticLayer(ctx, d, ops, w, h, scale, host); kept != nil {
		kept.Draw(ctx, w, h)
		PlayOver(ctx, d, ops, c.Policy.Split, host)
	} else {
		Play(ctx, d, ops, host)
	}
	if async, changed := c.Policy.NextAsync(); changed {
		layer.Send(selLayerDrawsAsync, async)
	}
}

func (c *CanvasPaint) staticLayer(
	ctx uintptr,
	d *driver.Drawing,
	ops []driver.DrawOp,
	w, h, scale float64,
	host CanvasHost,
) *CanvasLayer {
	if c.Policy.Split.At == 0 || c.Policy.Split.At >= len(ops) {
		return nil
	}
	pw, ph := int(math.Ceil(w*scale)), int(math.Ceil(h*scale))
	if l := c.layer; l != nil && l.Drawing == d && l.Width == pw && l.Height == ph {
		return l
	}
	c.layer.Release()
	c.layer = nil
	if !c.Policy.ShouldCreateStaticLayer() {
		return nil
	}
	c.layer = NewCanvasLayer(ctx, d, ops, c.Policy.Split, w, h, scale, host)
	return c.layer
}
