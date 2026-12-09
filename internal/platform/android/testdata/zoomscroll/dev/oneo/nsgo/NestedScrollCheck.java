package dev.oneo.nsgo;

import android.content.Context;
import android.graphics.Matrix;
import android.view.View;
import android.view.ViewGroup;
import android.widget.FrameLayout;
import java.util.HashMap;
import java.util.Map;

/**
 * Exercises HScroll.canScrollHorizontally / VScroll.canScrollVertically with
 * NoScroll, and nested scroll-before-pan hit-testing via matrix-aware
 * fromView + touchHit + Scrolling.canScrollUnder.
 */
public final class NestedScrollCheck {
    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private static final class SilentHost implements Scrolling.Host {
        @Override public void scrollEvent(int kind, float x, float y, float zoom) {}
        @Override public void scrolled(float x, float y, float zoom) {}
        @Override public boolean dismissKeyboard() { return false; }
        @Override public boolean onInput(float rawX, float rawY) { return false; }
        @Override public boolean handlesTap(float rawX, float rawY) { return false; }
    }

    private static final class Node {
        final View view;
        View scroller;
        int pointerEvents;
        float[] slop;

        Node(View view) {
            this.view = view;
        }
    }

    /** Mirrors NsgoView's matrix-aware intoChild / fromView / touchHit / innerScrolls wiring. */
    private static final class Harness {
        final FrameLayout surface;
        final Map<View, Node> byView = new HashMap<>();
        final float density = 1f;

        Harness(Context ctx, int width, int height) {
            surface = new FrameLayout(ctx);
            surface.setFrame(0, 0, width, height);
            surface.setClipChildren(false);
        }

        Node register(View v) {
            Node n = new Node(v);
            byView.put(v, n);
            return n;
        }

        private static float[] intoChild(ViewGroup parent, View child, float x, float y) {
            float[] p = {x + parent.getScrollX() - child.getLeft(), y + parent.getScrollY() - child.getTop()};
            Matrix inverse = new Matrix();
            if (!child.getMatrix().invert(inverse)) return null;
            inverse.mapPoints(p);
            return p;
        }

        private static float[] fromView(View ancestor, View v, float x, float y) {
            if (v == ancestor) return new float[] {x, y};
            if (v.getParent() instanceof ViewGroup) {
                ViewGroup parent = (ViewGroup) v.getParent();
                float[] p = fromView(ancestor, parent, x, y);
                return p == null ? null : intoChild(parent, v, p[0], p[1]);
            }
            return null;
        }

        private Node touchHit(View view, float x, float y) {
            if (view.getVisibility() != View.VISIBLE) return null;
            Node n = byView.get(view);
            if (n != null && n.pointerEvents == Protocol.POINTER_EVENTS_NONE) return null;
            boolean inside = x >= 0 && y >= 0 && x < view.getWidth() && y < view.getHeight();
            boolean slop = n != null && n.slop != null
                    && x >= -n.slop[3] * density && y >= -n.slop[0] * density
                    && x < view.getWidth() + n.slop[1] * density && y < view.getHeight() + n.slop[2] * density;
            if (view instanceof ViewGroup && (n == null || n.pointerEvents != Protocol.POINTER_EVENTS_BOX_ONLY)) {
                ViewGroup group = (ViewGroup) view;
                if (inside || !group.getClipChildren()) {
                    for (int i = group.getChildCount() - 1; i >= 0; i--) {
                        View child = group.getChildAt(i);
                        float[] p = intoChild(group, child, x, y);
                        if (p == null) continue;
                        Node hit = touchHit(child, p[0], p[1]);
                        if (hit != null) return hit;
                    }
                }
            }
            return n != null && (inside || slop) && n.pointerEvents != Protocol.POINTER_EVENTS_BOX_NONE ? n : null;
        }

        boolean innerScrolls(View root, float downX, float downY, float dx, float dy) {
            float[] p = fromView(surface, root, downX, downY);
            if (p == null) return false;
            Node hit = touchHit(root, p[0], p[1]);
            if (hit == null) return false;
            View scroller = null;
            if (hit.scroller != null) {
                float[] sp = fromView(root, hit.scroller, p[0], p[1]);
                if (sp != null && sp[0] >= 0 && sp[1] >= 0
                        && sp[0] < hit.scroller.getWidth() && sp[1] < hit.scroller.getHeight()) {
                    scroller = hit.scroller;
                }
            }
            return Scrolling.canScrollUnder(root, hit.view, scroller, hit.pointerEvents, dx, dy);
        }
    }

    private static Scrolling.Config scrollConfig(boolean horizontal, boolean noScroll) {
        Scrolling.Config cfg = new Scrolling.Config();
        cfg.horizontal = horizontal;
        cfg.noScroll = noScroll;
        cfg.minZoom = cfg.zoom = 1f;
        cfg.maxZoom = 1f;
        return cfg;
    }

    private static void checkScrollAbilityAndNoScroll(Context ctx) {
        SilentHost host = new SilentHost();

        // HScroll: overflowing content respects edges and NoScroll.
        FrameLayout hFrame = new FrameLayout(ctx);
        FrameLayout hContent = new FrameLayout(ctx);
        hContent.setSize(1000, 100);
        Scrolling.HScroll hScroll = new Scrolling.HScroll(ctx, host, 1f, hContent, hFrame);
        hScroll.setSize(300, 100);
        hScroll.addView(hContent);
        hFrame.addView(hScroll);
        hScroll.configure(scrollConfig(true, false));

        check(hScroll.canScrollHorizontally(1), "HScroll at start must scroll forward");
        check(!hScroll.canScrollHorizontally(-1), "HScroll at start cannot scroll backward");
        hScroll.scrollTo(200, 0);
        check(hScroll.canScrollHorizontally(1) && hScroll.canScrollHorizontally(-1), "HScroll mid-range must scroll both ways");
        hScroll.scrollTo(700, 0);
        check(!hScroll.canScrollHorizontally(1) && hScroll.canScrollHorizontally(-1), "HScroll at end can only scroll backward");

        hScroll.scrollTo(200, 0);
        hScroll.configure(scrollConfig(true, true));
        check(!hScroll.canScrollHorizontally(1) && !hScroll.canScrollHorizontally(-1), "HScroll with NoScroll must not scroll");
        hScroll.configure(scrollConfig(true, false));
        check(hScroll.canScrollHorizontally(1) && hScroll.canScrollHorizontally(-1), "HScroll after clearing NoScroll must scroll again");

        hContent.setSize(200, 100);
        hScroll.scrollTo(0, 0);
        check(!hScroll.canScrollHorizontally(1) && !hScroll.canScrollHorizontally(-1), "HScroll with non-overflowing content cannot scroll");

        // VScroll: overflowing content respects edges and NoScroll.
        FrameLayout vFrame = new FrameLayout(ctx);
        FrameLayout vContent = new FrameLayout(ctx);
        vContent.setSize(300, 1200);
        Scrolling.VScroll vScroll = new Scrolling.VScroll(ctx, host, 1f, vContent, vFrame);
        vScroll.setSize(300, 400);
        vScroll.addView(vContent);
        vFrame.addView(vScroll);
        vScroll.configure(scrollConfig(false, false));

        check(vScroll.canScrollVertically(1), "VScroll at top must scroll down");
        check(!vScroll.canScrollVertically(-1), "VScroll at top cannot scroll up");
        vScroll.scrollTo(0, 300);
        check(vScroll.canScrollVertically(1) && vScroll.canScrollVertically(-1), "VScroll mid-range must scroll both ways");
        vScroll.scrollTo(0, 800);
        check(!vScroll.canScrollVertically(1) && vScroll.canScrollVertically(-1), "VScroll at bottom can only scroll up");

        vScroll.scrollTo(0, 300);
        vScroll.configure(scrollConfig(false, true));
        check(!vScroll.canScrollVertically(1) && !vScroll.canScrollVertically(-1), "VScroll with NoScroll must not scroll");
        vScroll.configure(scrollConfig(false, false));
        check(vScroll.canScrollVertically(1) && vScroll.canScrollVertically(-1), "VScroll after clearing NoScroll must scroll again");

        vContent.setSize(300, 300);
        vScroll.scrollTo(0, 0);
        check(!vScroll.canScrollVertically(1) && !vScroll.canScrollVertically(-1), "VScroll with non-overflowing content cannot scroll");

        // ZoomScroll also respects NoScroll on both axes.
        FrameLayout zContent = new FrameLayout(ctx);
        zContent.setSize(1000, 1000);
        Scrolling.ZoomScroll zScroll = new Scrolling.ZoomScroll(ctx, host, 1f, zContent);
        zScroll.setSize(300, 400);
        zScroll.addView(zContent);
        Scrolling.Config zCfg = scrollConfig(false, false);
        zCfg.maxZoom = 3f;
        zScroll.configure(zCfg);
        check(zScroll.canScrollHorizontally(1) && zScroll.canScrollVertically(1), "ZoomScroll should scroll when enabled");
        zCfg = scrollConfig(false, true);
        zCfg.maxZoom = 3f;
        zScroll.configure(zCfg);
        check(!zScroll.canScrollHorizontally(1) && !zScroll.canScrollVertically(1), "ZoomScroll with NoScroll must not scroll");
    }

    private static void checkHitTestingAndPointerEvents(Context ctx) {
        SilentHost host = new SilentHost();
        Harness h = new Harness(ctx, 400, 600);

        FrameLayout panRoot = new FrameLayout(ctx);
        panRoot.setFrame(0, 0, 400, 600);
        panRoot.setClipChildren(false);
        h.surface.addView(panRoot);
        h.register(panRoot);

        // Horizontal scroll node inside panRoot, with a chip child on the left half and empty space on the right half.
        FrameLayout scrollFrame = new FrameLayout(ctx);
        scrollFrame.setFrame(20, 100, 300, 80);
        scrollFrame.setClipChildren(false);
        FrameLayout content = new FrameLayout(ctx);
        content.setFrame(0, 0, 900, 80);
        content.setClipChildren(false);
        Scrolling.HScroll hScroll = new Scrolling.HScroll(ctx, host, 1f, content, scrollFrame);
        hScroll.setFrame(0, 0, 300, 80);
        hScroll.configure(scrollConfig(true, false));

        FrameLayout chip = new FrameLayout(ctx);
        chip.setFrame(10, 10, 100, 60);
        content.addView(chip);
        hScroll.addView(content);
        scrollFrame.addView(hScroll);
        panRoot.addView(scrollFrame);

        Node scrollNode = h.register(scrollFrame);
        scrollNode.scroller = hScroll;
        Node chipNode = h.register(chip);

        // 1. Touch on chip inside HScroll: drag left yields to HScroll; drag right at start edge activates pan.
        check(h.innerScrolls(panRoot, 60, 140, -24, 0), "drag left on chip inside HScroll must yield");
        check(!h.innerScrolls(panRoot, 60, 140, 24, 0), "drag right at start edge must not yield");
        check(!h.innerScrolls(panRoot, 60, 140, -5, -24), "vertical drag over HScroll must not yield");
        check(!h.innerScrolls(panRoot, 60, 140, 0, 0), "zero drag must not yield");

        // 2. Touch on empty space inside scroll node itself (hit == scrollNode -> hit.scroller checked).
        check(h.innerScrolls(panRoot, 250, 140, -24, 0), "drag left on empty space of HScroll must yield via hit.scroller");
        check(!h.innerScrolls(panRoot, 250, 140, 24, 0), "drag right at edge on empty space must not yield");

        // Mid-scroll yields in both directions; at far edge yields only rightward drag.
        hScroll.scrollTo(200, 0);
        check(h.innerScrolls(panRoot, 250, 140, 24, 0), "drag right mid-scroll must yield");
        hScroll.scrollTo(600, 0);
        check(!h.innerScrolls(panRoot, 250, 140, -24, 0), "drag left at far edge must not yield");
        hScroll.scrollTo(0, 0);

        // 3. NoScroll disables yielding on both child hit and empty-space scroll-node hit.
        hScroll.configure(scrollConfig(true, true));
        check(!h.innerScrolls(panRoot, 60, 140, -24, 0), "NoScroll chip hit must not yield");
        check(!h.innerScrolls(panRoot, 250, 140, -24, 0), "NoScroll empty-space hit must not yield");
        hScroll.configure(scrollConfig(true, false));

        // 4. Child with POINTER_EVENTS_BOX_ONLY still yields to its ancestor HScroll.
        chipNode.pointerEvents = Protocol.POINTER_EVENTS_BOX_ONLY;
        check(h.innerScrolls(panRoot, 60, 140, -24, 0), "BOX_ONLY child inside HScroll must still yield to ancestor HScroll");
        chipNode.pointerEvents = 0;

        // 5. Scroll node with POINTER_EVENTS_BOX_ONLY intercepts before hit.scroller sees touches -> must not deadlock pan.
        scrollNode.pointerEvents = Protocol.POINTER_EVENTS_BOX_ONLY;
        check(!h.innerScrolls(panRoot, 60, 140, -24, 0), "BOX_ONLY scroll node on child coordinates must not yield");
        check(!h.innerScrolls(panRoot, 250, 140, -24, 0), "BOX_ONLY scroll node on empty space must not yield");
        scrollNode.pointerEvents = 0;

        // 6. Scroll node with POINTER_EVENTS_NONE is transparent to touches -> must not deadlock pan.
        scrollNode.pointerEvents = Protocol.POINTER_EVENTS_NONE;
        check(!h.innerScrolls(panRoot, 60, 140, -24, 0), "NONE scroll node must not yield");
        scrollNode.pointerEvents = 0;

        // 7. Scroll node hit only via its own hit slop outside scroller bounds must not yield (scroller won't see touch).
        scrollNode.slop = new float[] {20, 0, 0, 0};
        check(!h.innerScrolls(panRoot, 250, 90, -24, 0), "scroll node hit only via slop outside scroller must not yield");
        scrollNode.slop = null;

        // 8. Covering sibling on top of HScroll.
        FrameLayout cover = new FrameLayout(ctx);
        cover.setFrame(20, 100, 300, 80);
        cover.setClipChildren(false);
        FrameLayout coverChild = new FrameLayout(ctx);
        coverChild.setFrame(0, 0, 120, 80);
        cover.addView(coverChild);
        panRoot.addView(cover);
        Node coverNode = h.register(cover);
        h.register(coverChild);

        // Opaque covering sibling blocks HScroll -> outer pan must not deadlock.
        check(!h.innerScrolls(panRoot, 250, 140, -24, 0), "opaque covering sibling must block HScroll from yielding");

        // POINTER_EVENTS_NONE covering sibling lets touches reach HScroll underneath.
        coverNode.pointerEvents = Protocol.POINTER_EVENTS_NONE;
        check(h.innerScrolls(panRoot, 250, 140, -24, 0), "NONE covering sibling must pass through to HScroll");

        // POINTER_EVENTS_BOX_NONE covering sibling passes through empty area, blocks on its own child.
        coverNode.pointerEvents = Protocol.POINTER_EVENTS_BOX_NONE;
        check(h.innerScrolls(panRoot, 250, 140, -24, 0), "BOX_NONE covering sibling empty area must pass through to HScroll");
        check(!h.innerScrolls(panRoot, 60, 140, -24, 0), "BOX_NONE covering sibling child must block HScroll");

        // Hit slop on a front sibling overlapping HScroll steals the hit -> must not deadlock pan.
        coverNode.pointerEvents = 0;
        cover.setFrame(20, 20, 300, 70); // sits above scrollFrame (y 20..90)
        coverNode.slop = new float[] {0, 0, 30, 0}; // bottom slop reaches y 90..120 over scrollFrame
        check(!h.innerScrolls(panRoot, 250, 110, -24, 0), "front sibling hit slop over HScroll must not yield");
        check(h.innerScrolls(panRoot, 250, 150, -24, 0), "below front sibling slop must still hit HScroll");
        panRoot.removeView(cover);

        // 9. Container with POINTER_EVENTS_BOX_ONLY wrapping HScroll blocks touches from reaching HScroll.
        panRoot.removeView(scrollFrame);
        FrameLayout wrapper = new FrameLayout(ctx);
        wrapper.setFrame(0, 0, 400, 300);
        wrapper.setClipChildren(false);
        wrapper.addView(scrollFrame);
        panRoot.addView(wrapper);
        Node wrapperNode = h.register(wrapper);
        wrapperNode.pointerEvents = Protocol.POINTER_EVENTS_BOX_ONLY;
        check(!h.innerScrolls(panRoot, 60, 140, -24, 0), "BOX_ONLY wrapper around HScroll must not yield");
        wrapperNode.pointerEvents = 0;
        check(h.innerScrolls(panRoot, 60, 140, -24, 0), "AUTO wrapper around HScroll must yield");
    }

    private static void checkTransformsOuterScrollAndNesting(Context ctx) {
        SilentHost host = new SilentHost();
        Harness h = new Harness(ctx, 500, 600);

        // 1. Scale + rotation transforms: panRoot shifted and scaled 0.5x; scrollFrame rotated 90deg around (50, 50).
        FrameLayout panRoot = new FrameLayout(ctx);
        panRoot.setFrame(100, 100, 400, 400);
        panRoot.setScaleX(0.5f);
        panRoot.setScaleY(0.5f);
        panRoot.setPivotX(0f);
        panRoot.setPivotY(0f);
        panRoot.setClipChildren(false);
        h.surface.addView(panRoot);
        h.register(panRoot);

        // Untransformed scrollFrame in panRoot: x in [0, 200], y in [0, 60].
        // Rotated 90deg clockwise around pivot (0, 0): local (lx, ly) -> panRoot (-ly, lx),
        // then translated (+100, 0) -> panRoot x in [40, 100], y in [0, 200].
        // In surface coords (panRoot at 100,100 scaled 0.5 around 0,0):
        // x in [100 + 20, 100 + 50] = [120, 150], y in [100 + 0, 100 + 100] = [100, 200].
        FrameLayout scrollFrame = new FrameLayout(ctx);
        scrollFrame.setFrame(0, 0, 200, 60);
        scrollFrame.setPivotX(0f);
        scrollFrame.setPivotY(0f);
        scrollFrame.setRotation(90f);
        scrollFrame.setTranslationX(100f);
        scrollFrame.setClipChildren(false);
        FrameLayout content = new FrameLayout(ctx);
        content.setFrame(0, 0, 600, 60);
        Scrolling.HScroll hScroll = new Scrolling.HScroll(ctx, host, 1f, content, scrollFrame);
        hScroll.setFrame(0, 0, 200, 60);
        hScroll.configure(scrollConfig(true, false));
        hScroll.addView(content);
        scrollFrame.addView(hScroll);
        panRoot.addView(scrollFrame);
        Node scrollNode = h.register(scrollFrame);
        scrollNode.scroller = hScroll;

        // Point inside transformed rect: surface (135, 150) -> panRoot (70, 100) -> local (100, 30) inside [0..200, 0..60].
        check(h.innerScrolls(panRoot, 135, 150, -24, 0), "touch inside scaled+rotated HScroll must yield");
        // Point inside untransformed rect (panRoot (180, 30) -> surface (190, 115)), outside rotated rect -> must NOT yield.
        check(!h.innerScrolls(panRoot, 190, 115, -24, 0), "touch outside rotated HScroll must not deadlock pan");

        // 2. Outer scroll view ABOVE panRoot: ancestor walk must stop at panRoot and never see outer VScroll.
        Harness outerH = new Harness(ctx, 400, 600);
        FrameLayout outerScrollFrame = new FrameLayout(ctx);
        outerScrollFrame.setFrame(0, 0, 400, 600);
        FrameLayout outerContent = new FrameLayout(ctx);
        outerContent.setFrame(0, 0, 400, 1500);
        Scrolling.VScroll outerVScroll = new Scrolling.VScroll(ctx, host, 1f, outerContent, outerScrollFrame);
        outerVScroll.setFrame(0, 0, 400, 600);
        outerVScroll.configure(scrollConfig(false, false));

        FrameLayout innerPan = new FrameLayout(ctx);
        innerPan.setFrame(0, 0, 400, 200);
        FrameLayout leaf = new FrameLayout(ctx);
        leaf.setFrame(20, 20, 100, 100);
        innerPan.addView(leaf);
        outerContent.addView(innerPan);
        outerVScroll.addView(outerContent);
        outerScrollFrame.addView(outerVScroll);
        outerH.surface.addView(outerScrollFrame);
        Node outerNode = outerH.register(outerScrollFrame);
        outerNode.scroller = outerVScroll;
        outerH.register(innerPan);
        outerH.register(leaf);

        check(!outerH.innerScrolls(innerPan, 50, 50, 0, -24), "inner pan must not yield to outer VScroll above root");

        // 3. Nested scrolls: HScroll inside VScroll inside panRoot.
        Harness nestedH = new Harness(ctx, 400, 600);
        FrameLayout root = new FrameLayout(ctx);
        root.setFrame(0, 0, 400, 600);
        FrameLayout vFrame = new FrameLayout(ctx);
        vFrame.setFrame(0, 0, 400, 400);
        FrameLayout vContent = new FrameLayout(ctx);
        vContent.setFrame(0, 0, 400, 1200);
        Scrolling.VScroll vScroll = new Scrolling.VScroll(ctx, host, 1f, vContent, vFrame);
        vScroll.setFrame(0, 0, 400, 400);
        vScroll.configure(scrollConfig(false, false));

        FrameLayout innerHFrame = new FrameLayout(ctx);
        innerHFrame.setFrame(0, 50, 400, 100);
        FrameLayout innerHContent = new FrameLayout(ctx);
        innerHContent.setFrame(0, 0, 1000, 100);
        Scrolling.HScroll innerHScroll = new Scrolling.HScroll(ctx, host, 1f, innerHContent, innerHFrame);
        innerHScroll.setFrame(0, 0, 400, 100);
        innerHScroll.configure(scrollConfig(true, false));

        innerHScroll.addView(innerHContent);
        innerHFrame.addView(innerHScroll);
        vContent.addView(innerHFrame);
        vScroll.addView(vContent);
        vFrame.addView(vScroll);
        root.addView(vFrame);
        nestedH.surface.addView(root);
        nestedH.register(root);
        nestedH.register(vFrame).scroller = vScroll;
        nestedH.register(innerHFrame).scroller = innerHScroll;

        check(nestedH.innerScrolls(root, 100, 80, -24, 0), "horizontal drag over nested HScroll must yield");
        check(nestedH.innerScrolls(root, 100, 80, 0, -24), "vertical drag over empty space of nested HScroll must still yield to enclosing VScroll");
        innerHScroll.scrollTo(600, 0);
        check(!nestedH.innerScrolls(root, 100, 80, -24, 0), "horizontal drag at nested HScroll far edge must let outer pan activate");
        check(nestedH.innerScrolls(root, 100, 80, 0, -24), "vertical drag must still yield to enclosing VScroll when nested HScroll is at edge");
    }

    public static void main(String[] args) {
        Context ctx = new Context();
        checkScrollAbilityAndNoScroll(ctx);
        checkHitTestingAndPointerEvents(ctx);
        checkTransformsOuterScrollAndNesting(ctx);
    }
}
