//go:build darwin && !ios

package macos

import (
	"slices"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// rootHitTest is AppKit's hit test of a surface's root view: it picks the
// target in Go from the view tree, as NSH's root view does (view.rs
// root_hit). It never calls super; on no target it returns the root itself, inside its bounds while it shows, and nil elsewhere.
// Plain views have no Go hitTest: override, so AppKit's own walk over them
// stays in C and no view calls Go for each view it tests.
func rootHitTest(self objc.ID, cmd objc.SEL, p apple.CGPoint) objc.ID {
	v := views[self]
	if v == nil || v.surface == nil {
		return self
	}
	s := v.surface
	if s.kind == driver.SurfaceTrayIcon {
		return 0 // the status item's button takes the clicks
	}
	up := objc.ID(apple.Msg(self, selSuperview))
	pt := p
	if up != 0 {
		// The children's frames are in the root view's coordinates.
		pt = objc.Send[apple.CGPoint](self, selConvertPoint, p, up)
	}
	if hit, local, ok := pickSurface(s, pt); ok {
		return resolveHit(self, hit, local, rawHit)
	}
	// With nothing of the tree under the point, the root takes it only inside its bounds and while it shows, as AppKit's hitTest: does, so a host's view beside or under an NSGo view still gets its clicks.
	if objc.Send[bool](self, selIsHidden) || !rectContains(objc.Send[apple.CGRect](self, selBounds), pt) {
		return 0
	}
	return self
}

var selIsHidden = objc.RegisterName("isHidden")

// rectContains reports whether p lies in r, its far edges excluded, as NSPointInRect does.
func rectContains(r apple.CGRect, p apple.CGPoint) bool {
	return p.X >= r.Origin.X && p.X < r.Origin.X+r.Size.Width && p.Y >= r.Origin.Y && p.Y < r.Origin.Y+r.Size.Height
}

// overlayHostHitTest is NSH's root_hit for an overlay panel's host view: a
// popup is its own window, so AppKit hit-tests its host directly, as it does
// a surface root (view.rs root_hit serves a surface or a window's root).
func overlayHostHitTest(self objc.ID, cmd objc.SEL, p apple.CGPoint) objc.ID {
	var panel *overlayPanel
	for _, q := range overlayPanels {
		if q.host == self {
			panel = q
			break
		}
	}
	if panel == nil || panel.v == nil {
		return self
	}
	up := objc.ID(apple.Msg(self, selSuperview))
	pt := p
	if up != 0 {
		pt = objc.Send[apple.CGPoint](self, selConvertPoint, p, up)
	}
	if hit := hitView(panel.v, panel.v.native, pt, rawHit); hit != 0 {
		return hit
	}
	return self
}

// hitView answers the hit test of the Go view root at p, a point in its
// superview's coordinates, as its root's hitTest: does.
func hitView(root *view, rootNative objc.ID, p apple.CGPoint, raw bool) objc.ID {
	if hit, local, ok := pickView(root, p); ok {
		return resolveHit(rootNative, hit, local, raw)
	}
	return 0
}

// pickSurface picks among the surface's top-level views, whose frames are in
// the surface's coordinates.
func pickSurface(s *surface, p apple.CGPoint) (*view, apple.CGPoint, bool) {
	if s.native == 0 {
		return nil, apple.CGPoint{}, false
	}
	return pickSubviews(s.native, p, nil)
}

// pickView returns the deepest Go view at p, a point in v's superview's
// coordinates, by its pointer events, hit slop and overflow, as core.Reach
// and NSH's root_hit say. It follows no AppKit hitTest: into Go views, so a
// pick crosses into Go once.
func pickView(v *view, p apple.CGPoint) (*view, apple.CGPoint, bool) {
	if v.viewStyle().Hidden || v.nsHidden {
		return nil, apple.CGPoint{}, false
	}
	frame := v.nativeFrame()
	local, mapped := driver.IntoView(frame, v.pointerMatrix(), driver.Point{X: driver.Points(p.X), Y: driver.Points(p.Y)})
	if !mapped {
		return nil, apple.CGPoint{}, false
	}
	own, children := driver.ReachView(frame.Size, v.viewProps(), v.overflow, v.transformedKids, local)
	if own && v.surface != nil && v.surface.pointer.mode == driver.WindowPointerPainted {
		switch {
		case v.image != nil:
			hit, animated := v.image.HitTest(local)
			own = hit || driver.Painted(driver.KindView, v.viewStyle(), 0, 0)
			v.surface.pointer.animatedImage = v.surface.pointer.animatedImage || animated
		case v.video != nil:
			own = v.video.HitTestAlpha(local) || driver.Painted(driver.KindView, v.viewStyle(), 0, 0)
		}
	}
	lp := apple.CGPoint{X: float64(local.X), Y: float64(local.Y)}
	if children {
		host := v.childHost()
		if host != 0 {
			cp := lp
			switch {
			case v.kind == driver.KindScroll && v.sc != nil:
				// The container's bounds carry the committed scroll offset and zoom, as AppKit converts them.
				z := v.sc.zoomed
				if z <= 0 {
					z = 1
				}
				cp = apple.CGPoint{X: (float64(v.sc.committed.X) + cp.X) / z, Y: (float64(v.sc.committed.Y) + cp.Y) / z}
			case v.glassHolds && host == v.glassContent:
				cp = objc.Send[apple.CGPoint](v.glassContent, selConvertPoint, cp, v.native)
			}
			if hit, hl, ok := pickSubviews(host, cp, v); ok {
				return hit, hl, true
			}
		}
	}
	if own {
		return v, lp, true
	}
	return nil, apple.CGPoint{}, false
}

// pickSubviews picks from the Go views among host's subviews, topmost first.
// parent is nil for the surface's top-level views.
func pickSubviews(host objc.ID, p apple.CGPoint, parent *view) (*view, apple.CGPoint, bool) {
	subs := apple.Subviews(host)
	for _, sub := range slices.Backward(subs) {
		w := views[sub]
		if w == nil || w.native != sub {
			continue
		}
		if parent != nil && w.up != parent {
			continue
		}
		if hit, local, ok := pickView(w, p); ok {
			return hit, local, true
		}
	}
	return nil, apple.CGPoint{}, false
}

// resolveHit turns the picked Go view into the native view AppKit should hand
// the event to, keeping the press-through rules hitTest: had: text and plain
// containers pass to the nearest pressable ancestor, while editors, scroll,
// web and video controls keep the deepest native view, and interactive glass
// answers with its content view.
func resolveHit(rootNative objc.ID, hit *view, local apple.CGPoint, raw bool) objc.ID {
	deepest := hit.native
	if hn := hit.hostedNative(local); hn != 0 {
		deepest = hn
	}
	if raw {
		return deepest
	}
	stop := objc.ID(apple.Msg(rootNative, selSuperview))
	for n := deepest; n != 0 && n != stop; n = objc.ID(apple.Msg(n, selSuperview)) {
		if v := views[n]; v != nil {
			if v.isEditor(n) || v.kind == driver.KindScroll || v.kind == driver.KindWeb {
				return deepest
			}
			if v.kind == driver.KindVideo && v.native != n {
				return deepest // the player's controls
			}
			if (v.pressable() || v.events.Has(driver.EventPan) || v.dragsFiles()) && v.native == n {
				if v.glassInteractive && v.glassContent != 0 {
					return v.glassContent
				}
				return n
			}
		}
	}
	return deepest
}

// hostedNative returns the deepest native view of v's hosted AppKit content
// at local, a point in v's coordinates, or 0 for none.
func (v *view) hostedNative(local apple.CGPoint) objc.ID {
	var host objc.ID
	switch v.kind {
	case driver.KindInput:
		if v.input != nil {
			host = v.input.host
			if host == 0 {
				host = v.input.field
			}
		}
	case driver.KindWeb:
		if v.web != nil {
			host = v.web.View()
		}
	case driver.KindVideo:
		if v.video != nil {
			host = v.video.View()
		}
	case driver.KindNative:
		if v.componentView != 0 && v.componentView != ^objc.ID(0) {
			host = v.componentView
		}
	}
	if host == 0 {
		return 0
	}
	// NSH's root_hit converts the point into the hosted view's holder (its
	// superview) before asking it, as the holder may have moved on a reparent.
	q := local
	if holder := objc.ID(apple.Msg(host, selSuperview)); holder != 0 && v.native != 0 {
		q = objc.Send[apple.CGPoint](v.native, sel("convertPoint:toView:"), local, holder)
	}
	return apple.MsgPointID(host, selHitTest, q)
}
