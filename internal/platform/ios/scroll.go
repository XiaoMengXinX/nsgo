//go:build ios

package ios

import (
	"math"

	"github.com/ebitengine/purego/objc"

	"github.com/nsgo-dev/nsgo/internal/platform/apple"
)

// Nested scroll views: a drag scrolls the innermost scroll view that can
// move its content the way the finger goes. One at its edge that way lets
// its pan fail, so the scroll views around it take the drag, and those
// wait for the pans of the scroll views inside them to fail, so two never
// scroll together. A drag keeps the scroll view it began with.

var (
	selPanRecognizer = sel("panGestureRecognizer")
	selTranslation   = sel("translationInView:")
	selVelocity      = sel("velocityInView:")
	selIsKindOf      = sel("isKindOfClass:")
	selIsDescendant  = sel("isDescendantOfView:")
)

var classZoomPanYield objc.Class

func registerScrollGestures() {
	no := func(objc.ID, objc.SEL, objc.ID) bool { return false }
	classZoomPanYield = register("NsgoZoomPanYield", apple.Class("UIPanGestureRecognizer"),
		[]*objc.Protocol{objc.GetProtocol("UIGestureRecognizerDelegate")}, []objc.MethodDef{
			{Cmd: sel("shouldBeRequiredToFailByGestureRecognizer:"), Fn: zoomPanYieldRequired},
			{Cmd: sel("gestureRecognizerShouldBegin:"), Fn: zoomPanYieldShouldBegin},
			{Cmd: sel("canPreventGestureRecognizer:"), Fn: no},
			{Cmd: sel("canBePreventedByGestureRecognizer:"), Fn: no},
		})
}

// A zooming UIScrollView's pan can stay possible until lift rather than
// ask to begin when it can't move along the drag. Its ancestors would
// wait for it the entire time. A plain pan knows the direction at its
// own native slop, even when the scroll pan never asks. It recognizes
// only to fail its own scroll pan, never to scroll or cancel touches.
func addZoomPanYield(scroll objc.ID) objc.ID {
	r := objc.ID(classZoomPanYield).Send(selAlloc).Send(sel("initWithTarget:action:"), objc.ID(0), objc.SEL(0))
	r.Send(selSetDeleg, r)
	r.Send(sel("setMaximumNumberOfTouches:"), 1)
	r.Send(sel("setCancelsTouchesInView:"), false)
	r.Send(sel("setDelaysTouchesEnded:"), false)
	scroll.Send(sel("addGestureRecognizer:"), r)
	r.Send(selRelease)
	return r
}

func zoomPanYieldRequired(self objc.ID, _ objc.SEL, other objc.ID) bool {
	// UIKit can establish failure dependencies before either recognizer
	// has a translation. Link the two pans without deciding who wins yet.
	s := self.Send(selView)
	return s != 0 && other == s.Send(selPanRecognizer) && anyScrollableAncestor(s, nil)
}

func zoomPanYieldShouldBegin(self objc.ID, _ objc.SEL, r objc.ID) bool {
	return scrollPanYields(self.Send(selView), r, true)
}

func scrollMethods() []objc.MethodDef {
	return []objc.MethodDef{
		{Cmd: sel("gestureRecognizerShouldBegin:"), Fn: scrollPanShouldBegin},
		{Cmd: sel("gestureRecognizer:shouldRequireFailureOfGestureRecognizer:"), Fn: scrollPanWaits},
		{Cmd: selCanBecomeFocused, Fn: scrollCanBecomeFocused},
		{Cmd: sel("didUpdateFocusInContext:withAnimationCoordinator:"), Fn: scrollDidUpdateFocus},
	}
}

// scrollPanShouldBegin lets a scroll view's pan begin unless the drag
// goes past its edge and a scroll view around it can move that way.
func scrollPanShouldBegin(self objc.ID, cmd objc.SEL, r objc.ID) bool {
	if r != self.Send(selPanRecognizer) {
		return apple.SendSuper[bool](self, cmd, r)
	}
	if v := scrollView(self); v != nil && v.handleBlocksPan(r) {
		return false
	}
	return !scrollPanYields(self, r, false) && apple.SendSuper[bool](self, cmd, r)
}

func scrollPanYields(s, r objc.ID, horizontalOnly bool) bool {
	d := objc.Send[apple.CGPoint](r, selTranslation, s)
	if d == (apple.CGPoint{}) {
		d = objc.Send[apple.CGPoint](r, selVelocity, s)
	}
	if math.Abs(d.Y) > math.Abs(d.X) && !canScroll(s, false, d.Y) {
		for parent := s.Send(selSuperview); parent != 0; parent = parent.Send(selSuperview) {
			if overlay := views[parent]; overlay != nil && overlay.hand != nil && overlay.scrollTarget() != nil {
				return true
			}
		}
	}
	return panYieldsToAncestor(d.X, d.Y, horizontalOnly, func(horizontal bool, delta float64) bool {
		return canScroll(s, horizontal, delta)
	}, func(horizontal bool, delta float64) bool {
		return anyScrollableAncestor(s, func(p objc.ID) bool { return canScroll(p, horizontal, delta) })
	})
}

func anyScrollableAncestor(s objc.ID, accepts func(objc.ID) bool) bool {
	scrollClass := apple.Class("UIScrollView")
	for p := s.Send(selSuperview); p != 0; p = p.Send(selSuperview) {
		if objc.Send[bool](p, selIsKindOf, scrollClass) && objc.Send[bool](p, sel("isScrollEnabled")) &&
			(accepts == nil || accepts(p)) {
			return true
		}
	}
	return false
}

// scrollPanWaits makes a scroll view's pan wait for the pans of the
// scroll views inside it, and for the swipe back of the screen around it,
// which fails at once away from the screen's edge: an edge drag goes back
// instead of scrolling.
func scrollPanWaits(self objc.ID, cmd objc.SEL, r, other objc.ID) bool {
	if r == self.Send(selPanRecognizer) {
		if v := scrollView(self); v != nil && v.sc.handle.gesture != 0 && other == v.sc.handle.gesture {
			return true
		}
		inner := other.Send(selView)
		if inner != 0 && inner != self && objc.Send[bool](inner, selIsKindOf, apple.Class("UIScrollView")) &&
			inner.Send(selPanRecognizer) == other && objc.Send[bool](inner, selIsDescendant, self) {
			return true
		}
		if inner != 0 && objc.Send[bool](other, selIsKindOf, apple.Class("UIScreenEdgePanGestureRecognizer")) &&
			objc.Send[bool](self, selIsDescendant, inner) {
			return true
		}
	}
	if objc.Send[bool](objc.ID(apple.Class("UIScrollView")), sel("instancesRespondToSelector:"), cmd) {
		return apple.SendSuper[bool](self, cmd, r, other)
	}
	return false
}

// canScroll reports whether s can move its content as a finger moves by
// delta along the chosen axis.
func canScroll(s objc.ID, horizontal bool, delta float64) bool {
	at := objc.Send[apple.CGPoint](s, selContentOffset)
	size := objc.Send[apple.CGSize](s, sel("contentSize"))
	in := objc.Send[edgeInsets](s, sel("adjustedContentInset"))
	seen := objc.Send[apple.CGRect](s, selBounds).Size
	if horizontal {
		return scrollAxisCanMove(at.X, -in.Left, size.Width+in.Right-seen.Width, delta)
	}
	return scrollAxisCanMove(at.Y, -in.Top, size.Height+in.Bottom-seen.Height, delta)
}
