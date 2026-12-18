package dev.oneo.nsgo;

import android.graphics.Canvas;
import android.graphics.RenderNode;
import android.graphics.drawable.Drawable;
import android.view.View;
import android.view.ViewGroup;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * Run by backdrop_test.go: exercises Backdrop.drawContainer and
 * Backdrop.forwardContainerBackground across multiple frames when a container
 * redraws while a backdrop-holding descendant keeps its cached RenderNode,
 * verifying that the recorded RenderNode graph never forms a cycle and never
 * discards a display list still referenced by a cached descendant.
 */
public final class BackdropCycleCheck {
    private static final class Container extends ViewGroup {
        final Object state = Backdrop.createState();
        final Backdrop.Host host;
        final Backdrop.Callbacks callbacks = new Backdrop.Callbacks() {
            @Override public void superDraw(Canvas canvas) { Container.super.draw(canvas); }
            @Override public boolean drawChild(Canvas canvas, View child, long drawingTime) {
                return Container.super.drawChild(canvas, child, drawingTime);
            }
            @Override public void superOnDrawForeground(Canvas canvas) { Container.super.onDrawForeground(canvas); }
        };

        Container(String tag, int left, int top, int width, int height, Backdrop.Host host) {
            super(tag, left, top, width, height);
            this.host = host;
        }

        @Override
        public void draw(Canvas canvas) {
            Backdrop.drawContainer(this, canvas, host, callbacks, state);
        }
    }

    private static final class TestHost implements Backdrop.Host {
        final Map<View, BackdropMath.Spec> specs = new HashMap<>();
        final Set<View> ancestors = new HashSet<>();

        @Override public BackdropMath.Spec backdrop(View child) { return specs.get(child); }
        @Override public Box backdropBox(View child) { return null; }
        @Override public boolean hasBackdropDescendant(View child) { return ancestors.contains(child); }
        @Override public Backdrop.Callbacks descent(View child) {
            return child instanceof Rows ? ((Rows) child).callbacks : null;
        }
        @Override public void setInherited(View child, Object source) {
            if (child instanceof Container) {
                Backdrop.setInherited(((Container) child).state, source);
            }
        }
    }

    private static boolean moved(ViewGroup container, Object state) {
        return Backdrop.moved(container, state) != Backdrop.STILL;
    }

    public static void main(String[] args) {
        testInheritedDropOnDirectInvalidation();
        testSiblingVisibilityShiftWithCachedDescendant();
        testForwardContainerBackgroundPreservesCachedSegment();
        testOpaqueContainerStartsItsBackdrops();
        testCoveredSiblingsAreNotDrawn();
        testOffScreenChildrenAreNotDrawn();
        testMovedCoverRedraws();
        testDownsampledBlurScaling();
        testBlurFollowsZOrder();
        testMovedStaleStateAndNoLoop();
        testCoverPreservesBleedingContainerBackground();
        testUnclippedContainerDoesNotSkipEarlierSiblings();
        testClippedBackdropChildren();
        testGlassInChildCoordinates();
        testCoverAccountsForScrollOffset();
        testOffScreenUnclippedViewGroupChild();
        testBlurDrawsOnlyRowsNearIt();
        testNestedBlurFollowsBar();
        testBlurFollowsWhatItWalkedInto();
        System.out.println("ok");
    }

    private static void testGlassInChildCoordinates() {
        TestHost host = new TestHost();
        Container group = new Container("group", 0, 0, 300, 240, host);
        View glass = new View("glass", 30, 20, 180, 80);
        group.addView(new View("source", 0, 0, 300, 240));
        group.addView(glass);
        host.ancestors.add(group);
        BackdropMath.Spec spec = new BackdropMath.Spec(null, 36f, 1, true, 3f);
        host.specs.put(glass, spec);
        class Capture extends Canvas {
            int panes;
            @Override public void drawRenderNode(RenderNode node) {
                if (node.renderEffect != null) {
                    if (node.right != 180 || node.bottom != 80 || node.children.size() != 1) throw new AssertionError("glass must sample a padded blur at the child's resolution");
                    panes++;
                }
                super.drawRenderNode(node);
            }
        }
        Capture canvas = new Capture();
        group.draw(canvas);
        spec.press = 1;
        group.draw(canvas);
        if (canvas.panes != 2) throw new AssertionError("expected glass before and during a press");
    }

    private static void testClippedBackdropChildren() {
        TestHost host = new TestHost();
        Container group = new Container("group", 0, 0, 100, 100, host);
        group.clipChildren = false;
        View source = new View("source", 0, -30, 100, 80);
        View blur = new View("blur", 0, 0, 100, 100);
        View header = new View("header", 0, -20, 100, 40);
        group.addView(source);
        group.addView(blur);
        group.addView(header);
        host.specs.put(blur, new BackdropMath.Spec(null, 10f));
        host.ancestors.add(group);
        Box.clipping.add(group);
        class Capture extends Canvas {
            int depth;
            boolean sawHeader, sawSource;
            @Override public int save() { return depth++; }
            @Override public void restoreToCount(int n) { depth = n; }
            @Override public void drawRenderNode(RenderNode node) {
                if (node.children.contains(source.displayList)) {
                    sawSource = true;
                    if (depth == 0) throw new AssertionError("recorded source outside the body clip");
                }
                if (node == header.displayList) {
                    sawHeader = true;
                    if (depth != 2) throw new AssertionError("overflowing header outside the padding clip");
                }
                super.drawRenderNode(node);
            }
        }
        Capture canvas = new Capture();
        group.draw(canvas);
        if (!canvas.sawSource || !canvas.sawHeader || canvas.depth != 0) {
            throw new AssertionError("the backdrop must draw both siblings and restore the ancestor clip");
        }
        Box.reset();
    }

    /**
     * Frame 1 draws outer -> appRoot -> midContainer -> leafBlur so appRoot
     * receives a non-null inherited source and midContainer caches a RenderNode
     * referencing appRoot's accumulated segment. Frame 2 invalidates only appRoot
     * (like adding or animating a sibling overlay), so appRoot redraws with
     * inherited == null while midContainer stays clean and emits its cached
     * RenderNode.
     */
    private static void testInheritedDropOnDirectInvalidation() {
        TestHost host = new TestHost();
        BackdropMath.Spec blur = new BackdropMath.Spec(null, 24f);

        Container outer = new Container("outer", 0, 0, 1200, 2664, host);
        View video = new View("video", 0, 0, 1, 1);
        Container appRoot = new Container("app-root", 0, 0, 1200, 2664, host);
        View bg = new View("bg", 0, 0, 1200, 2664);
        Container mid = new Container("mid", 0, 2200, 1200, 200, host);
        View leafBlur = new View("leaf-blur", 12, 0, 1176, 180);
        View navBlur = new View("nav-blur", 0, 2400, 1200, 200);

        mid.addView(leafBlur);
        appRoot.addView(bg);
        appRoot.addView(mid);
        appRoot.addView(navBlur);
        outer.addView(video);
        outer.addView(appRoot);

        host.specs.put(leafBlur, blur);
        host.specs.put(navBlur, blur);
        host.ancestors.add(outer);
        host.ancestors.add(appRoot);
        host.ancestors.add(mid);

        // Frame 1: full draw from outer; appRoot receives inherited != null.
        verifyAcyclic("inherited-drop frame 1", outer.updateDisplayListIfDirty());

        // Frame 2: only appRoot redraws (e.g. a sibling overlay mounts/animates);
        // outer and mid keep their cached display lists, so appRoot draws with
        // inherited == null.
        View overlay = new View("overlay", 0, 0, 1200, 2664);
        appRoot.addView(overlay);
        appRoot.invalidate();
        verifyAcyclic("inherited-drop frame 2", appRoot.updateDisplayListIfDirty());
        verifyAcyclic("inherited-drop frame 2 outer", outer.displayList);
    }

    /**
     * Removing or hiding an earlier backdrop sibling shifts segment counts on
     * the next draw while a later backdrop-holding descendant remains cached.
     */
    private static void testSiblingVisibilityShiftWithCachedDescendant() {
        TestHost host = new TestHost();
        BackdropMath.Spec blur = new BackdropMath.Spec(null, 16f);

        Container root = new Container("root", 0, 0, 1000, 2000, host);
        View bg = new View("bg", 0, 0, 1000, 2000);
        View earlyBlur = new View("early-blur", 0, 0, 1000, 100);
        Container mid = new Container("mid", 0, 200, 1000, 200, host);
        View midLeaf = new View("mid-leaf", 0, 0, 1000, 200);
        View lateBlur = new View("late-blur", 0, 1800, 1000, 200);

        mid.addView(midLeaf);
        root.addView(bg);
        root.addView(earlyBlur);
        root.addView(mid);
        root.addView(lateBlur);

        host.specs.put(earlyBlur, blur);
        host.specs.put(midLeaf, blur);
        host.specs.put(lateBlur, blur);
        host.ancestors.add(root);
        host.ancestors.add(mid);

        verifyAcyclic("sibling-shift frame 1", root.updateDisplayListIfDirty());

        // Hide earlyBlur and redraw root alone while mid stays cached.
        earlyBlur.visibility = View.GONE;
        root.invalidate();
        verifyAcyclic("sibling-shift frame 2", root.updateDisplayListIfDirty());
    }

    /**
     * forwardContainerBackground returns a RenderNode referenced by a child's
     * cached display list; a subsequent call when the background is cleared must
     * not discard the earlier RenderNode out from under that child.
     */
    private static void testForwardContainerBackgroundPreservesCachedSegment() {
        TestHost host = new TestHost();
        Container scrollerHost = new Container("scroll-edges", 0, 0, 1000, 1000, host);
        scrollerHost.background = new Drawable();
        Container content = new Container("content", 0, 0, 1000, 1000, host);
        View blurChild = new View("blur-child", 0, 0, 1000, 100);
        content.addView(blurChild);
        scrollerHost.addView(content);

        host.specs.put(blurChild, new BackdropMath.Spec(null, 12f));
        host.ancestors.add(scrollerHost);
        host.ancestors.add(content);

        Object forwarded = Backdrop.forwardContainerBackground(scrollerHost, scrollerHost.state, content);
        Backdrop.setInherited(content.state, forwarded);
        verifyAcyclic("forward frame 1", content.updateDisplayListIfDirty());
        Backdrop.setInherited(content.state, null);

        // Background removed on frame 2; content stays cached and must still hold
        // valid, non-discarded RenderNodes.
        scrollerHost.background = null;
        Backdrop.forwardContainerBackground(scrollerHost, scrollerHost.state, content);
        verifyAcyclic("forward frame 2", content.displayList);
    }

    /**
     * A page drawn over another blurs what lies under its bar only when its
     * background lets that show: an opaque page starts its backdrops from its
     * own background, so the blur no longer draws the page beneath.
     */
    private static void testOpaqueContainerStartsItsBackdrops() {
        for (boolean opaque : new boolean[] {false, true}) {
            TestHost host = new TestHost();
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            View under = new View("under", 0, 0, 1000, 2000);
            // Shorter than the stack, the page leaves the one under it drawn.
            Container page = new Container("page", 0, 100, 1000, 1900, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(stack);
            host.ancestors.add(page);
            Box.covering.clear();
            if (opaque) Box.covering.add(page);

            RenderNode root = stack.updateDisplayListIfDirty();
            verifyAcyclic("opaque " + opaque, root);
            RenderNode blur = find(root, "nsgo-backdrop-blur", new IdentityHashMap<>());
            if (blur == null) throw new AssertionError("opaque " + opaque + ": no blur recorded");
            if (reaches(blur, under.displayList, new IdentityHashMap<>()) == opaque) {
                throw new AssertionError("opaque " + opaque + ": the bar's blur "
                        + (opaque ? "still draws" : "lost") + " the page under its container");
            }
        }
        Box.covering.clear();
    }

    /**
     * A page that covers the stack hides the page under it, whose own
     * backdrops then go undrawn; while the page still slides in, the one
     * under it shows and is drawn.
     */
    private static void testCoveredSiblingsAreNotDrawn() {
        for (boolean sliding : new boolean[] {false, true}) {
            TestHost host = new TestHost();
            BackdropMath.Spec blur = new BackdropMath.Spec(null, 24f);
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            Container under = new Container("under", 0, 0, 1000, 2000, host);
            View underBar = new View("under-bar", 0, 0, 1000, 120);
            Container page = new Container("page", 0, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            under.addView(underBar);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            host.specs.put(underBar, blur);
            host.specs.put(bar, blur);
            host.ancestors.add(stack);
            host.ancestors.add(under);
            host.ancestors.add(page);
            Box.covering.clear();
            Box.covering.add(page);
            if (sliding) page.matrix.postTranslate(300, 0);

            RenderNode root = stack.updateDisplayListIfDirty();
            verifyAcyclic("sliding " + sliding, root);
            if (reaches(root, under.displayList, new IdentityHashMap<>()) != sliding) {
                throw new AssertionError("sliding " + sliding + ": the page under the top one is "
                        + (sliding ? "missing while it shows" : "drawn while hidden"));
            }
        }
        Box.covering.clear();
    }

    /**
     * A pager shows one of its pages: the pages off screen beside it are left
     * out of what the shown page's blur draws, and the shown one is drawn.
     * Once the row moves a left-out page on screen without drawing again,
     * the row reports it must draw again.
     */
    private static void testOffScreenChildrenAreNotDrawn() {
        for (boolean scrolled : new boolean[] {false, true}) {
            String name = scrolled ? "off screen, scrolled" : "off screen";
            TestHost host = new TestHost();
            ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
            // The row shows its middle page by its position or by its scroll.
            Container row = new Container("row", scrolled ? 0 : -1000, 0, 3000, 2000, host);
            if (scrolled) row.scrollX = 1000;
            View left = new View("left-page", 0, 0, 1000, 2000);
            Container shownPage = new Container("shown-page", 1000, 0, 1000, 2000, host);
            View list = new View("list", 0, 0, 1000, 2000);
            View bar = new View("filters", 0, 0, 1000, 120);
            View right = new View("right-page", 2000, 0, 1000, 2000);
            shownPage.addView(list);
            shownPage.addView(bar);
            row.addView(left);
            row.addView(shownPage);
            row.addView(right);
            window.addView(row);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(row);
            host.ancestors.add(shownPage);

            RenderNode root = row.updateDisplayListIfDirty();
            verifyAcyclic(name, root);
            if (reaches(root, left.displayList, new IdentityHashMap<>()) || reaches(root, right.displayList, new IdentityHashMap<>())) {
                throw new AssertionError(name + ": a page beside the shown one is drawn");
            }
            if (!reaches(root, list.displayList, new IdentityHashMap<>())) {
                throw new AssertionError(name + ": the shown page lost its list");
            }
            if (moved(row, row.state)) throw new AssertionError(name + ": an unmoved row must draw again");
            row.matrix.postTranslate(300, 0);
            if (!moved(row, row.state)) {
                throw new AssertionError(name + ": the row moved the left page on screen and keeps it left out");
            }
        }
    }

    /** A page covering the stack that starts to move, as in a back gesture, makes the stack draw the page under it again. */
    private static void testMovedCoverRedraws() {
        TestHost host = new TestHost();
        ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
        Container stack = new Container("stack", 0, 0, 1000, 2000, host);
        View under = new View("under", 0, 0, 1000, 2000);
        Container page = new Container("page", 0, 0, 1000, 2000, host);
        View bar = new View("bar", 0, 0, 1000, 120);
        page.addView(bar);
        stack.addView(under);
        stack.addView(page);
        window.addView(stack);
        host.specs.put(bar, new BackdropMath.Spec(null, 24f));
        host.ancestors.add(stack);
        host.ancestors.add(page);
        Box.covering.clear();
        Box.covering.add(page);

        stack.updateDisplayListIfDirty();
        if (moved(stack, stack.state)) throw new AssertionError("cover: an unmoved stack must draw again");
        page.matrix.postTranslate(40, 0);
        if (!moved(stack, stack.state)) {
            throw new AssertionError("cover: the top page moved and the page under it stays undrawn");
        }
        Box.reset();
    }

    /**
     * Wide blurs (blur >= 32 px, downsample > 1) blur into a smaller RenderNode
     * scaled by exact (sw/bw, sh/bh) and upscale by (bw/sw, bh/sh) with blur
     * radii scaled per axis, avoiding unpainted transparent edge bands when
     * dimensions are not divisible by the downsample factor.
     */
    private static void testDownsampledBlurScaling() {
        Box.reset();
        TestHost host = new TestHost();
        // 101x53 is not divisible by downsample(48f) == 3 on either axis.
        Container root = new Container("root", 0, 0, 101, 53, host);
        View bg = new View("bg", 0, 0, 101, 53);
        View bar = new View("bar", 0, 0, 101, 53);
        root.addView(bg);
        root.addView(bar);
        host.specs.put(bar, new BackdropMath.Spec(null, 48f));
        host.ancestors.add(root);

        RenderNode dl = root.updateDisplayListIfDirty();
        verifyAcyclic("downsampled blur", dl);

        RenderNode outerBlur = find(dl, "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (outerBlur == null) throw new AssertionError("downsampled blur: outer blur node missing");
        if (outerBlur.right - outerBlur.left != 101 || outerBlur.bottom - outerBlur.top != 53) {
            throw new AssertionError("downsampled blur: outer size " + (outerBlur.right - outerBlur.left)
                    + "x" + (outerBlur.bottom - outerBlur.top) + ", want 101x53");
        }
        if (outerBlur.renderEffect != null) {
            throw new AssertionError("downsampled blur: effect should live on inner node, not outer");
        }
        if (outerBlur.children.size() != 1 || !outerBlur.children.get(0).name.startsWith("nsgo-backdrop-blur")) {
            throw new AssertionError("downsampled blur: expected single inner blur child");
        }
        RenderNode innerBlur = outerBlur.children.get(0);
        int sw = (101 + 3 - 1) / 3; // 34
        int sh = (53 + 3 - 1) / 3;  // 18
        if (innerBlur.right - innerBlur.left != sw || innerBlur.bottom - innerBlur.top != sh) {
            throw new AssertionError("downsampled blur: inner size " + (innerBlur.right - innerBlur.left)
                    + "x" + (innerBlur.bottom - innerBlur.top) + ", want " + sw + "x" + sh);
        }
        float wantDownX = (float) sw / 101f, wantDownY = (float) sh / 53f;
        float wantUpX = 101f / sw, wantUpY = 53f / sh;
        if (Math.abs(innerBlur.scaleX - wantDownX) > 1e-5f || Math.abs(innerBlur.scaleY - wantDownY) > 1e-5f) {
            throw new AssertionError("downsampled blur: inner scale " + innerBlur.scaleX + "," + innerBlur.scaleY
                    + ", want " + wantDownX + "," + wantDownY);
        }
        if (Math.abs(outerBlur.scaleX - wantUpX) > 1e-5f || Math.abs(outerBlur.scaleY - wantUpY) > 1e-5f) {
            throw new AssertionError("downsampled blur: outer scale " + outerBlur.scaleX + "," + outerBlur.scaleY
                    + ", want " + wantUpX + "," + wantUpY);
        }
        if (innerBlur.renderEffect == null
                || Math.abs(innerBlur.renderEffect.blurX - 48f * wantDownX) > 1e-4f
                || Math.abs(innerBlur.renderEffect.blurY - 48f * wantDownY) > 1e-4f) {
            throw new AssertionError("downsampled blur: effect blur mismatch");
        }

        root.invalidate();
        RenderNode next = find(root.updateDisplayListIfDirty(), "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (next == outerBlur || next.children.get(0).renderEffect != innerBlur.renderEffect) {
            throw new AssertionError("expected a fresh blur node with the same filter");
        }
        root.width = 99;
        root.invalidate();
        RenderNode resized = find(root.updateDisplayListIfDirty(), "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (Math.abs(resized.children.get(0).renderEffect.blurX - 16f) > 1e-4f) {
            throw new AssertionError("expected the filter to follow the new sampling scale");
        }
    }

    private static void testBlurFollowsZOrder() {
        Box.reset();
        TestHost host = new TestHost();
        Container root = new Container("root", 0, 0, 100, 100, host);
        View raised = new View("raised", 0, 0, 100, 100);
        View bar = new View("bar", 0, 0, 100, 100);
        View behind = new View("behind", 0, 0, 100, 100);
        raised.z = 2;
        bar.z = 1;
        root.addView(raised);
        root.addView(bar);
        root.addView(behind);
        host.specs.put(bar, new BackdropMath.Spec(null, 10f));
        host.ancestors.add(root);
        RenderNode blur = find(root.updateDisplayListIfDirty(), "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (!reaches(blur, behind.displayList, new IdentityHashMap<>())
                || reaches(blur, raised.displayList, new IdentityHashMap<>())) {
            throw new AssertionError("blur must sample only the view below it in Z order");
        }
    }

    /**
     * Hidden or zero-sized containers and early-returning drawContainer calls
     * clear stale cover/offScreen state so moved() never loops invalidate()
     * every frame; a singular ancestor matrix triggers at most one redraw.
     */
    private static void testMovedStaleStateAndNoLoop() {
        Box.reset();
        // 1. Hidden container (GONE, INVISIBLE, or hidden ancestor) clears state and returns false.
        for (int mode = 0; mode < 3; mode++) {
            TestHost host = new TestHost();
            ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            View under = new View("under", 0, 0, 1000, 2000);
            Container page = new Container("page", 0, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            window.addView(stack);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(stack);
            host.ancestors.add(page);
            Box.covering.add(page);

            stack.updateDisplayListIfDirty();
            if (mode == 0) stack.visibility = View.GONE;
            else if (mode == 1) stack.visibility = View.INVISIBLE;
            else window.visibility = View.GONE;
            page.matrix.postTranslate(40, 0);
            if (moved(stack, stack.state)) {
                throw new AssertionError("hidden mode " + mode + ": moved() must not invalidate hidden container");
            }
            // Even if made visible again without redraw, stale cover was cleared.
            stack.visibility = View.VISIBLE;
            window.visibility = View.VISIBLE;
            if (moved(stack, stack.state)) {
                throw new AssertionError("hidden mode " + mode + ": stale cover was not cleared");
            }
            Box.reset();
        }

        // 2. Zero-size container clears stale state in moved() and returns false.
        {
            TestHost host = new TestHost();
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            View under = new View("under", 0, 0, 1000, 2000);
            Container page = new Container("page", 0, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(stack);
            host.ancestors.add(page);
            Box.covering.add(page);

            stack.updateDisplayListIfDirty();
            stack.width = 0;
            page.matrix.postTranslate(40, 0);
            if (moved(stack, stack.state)) {
                throw new AssertionError("zero-size: moved() must not invalidate collapsed container");
            }
            stack.width = 1000;
            if (moved(stack, stack.state)) {
                throw new AssertionError("zero-size: stale cover was not cleared");
            }
            Box.reset();
        }

        // 3. drawContainer early returns (zero size, empty children, software canvas, no backdrop) clear stale state.
        for (int kind = 0; kind < 4; kind++) {
            TestHost host = new TestHost();
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            View under = new View("under", 0, 0, 1000, 2000);
            Container page = new Container("page", 0, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(stack);
            host.ancestors.add(page);
            Box.covering.add(page);

            stack.updateDisplayListIfDirty();
            if (kind == 0) {
                stack.width = 0;
                stack.invalidate();
                stack.updateDisplayListIfDirty();
                stack.width = 1000;
            } else if (kind == 1) {
                stack.removeAllViews();
                stack.invalidate();
                stack.updateDisplayListIfDirty();
                stack.addView(under);
                stack.addView(page);
            } else if (kind == 2) {
                Canvas sw = new Canvas();
                sw.hardwareAccelerated = false;
                stack.draw(sw);
            } else {
                host.ancestors.remove(stack);
                stack.invalidate();
                stack.updateDisplayListIfDirty();
                host.ancestors.add(stack);
            }
            page.matrix.postTranslate(40, 0);
            if (moved(stack, stack.state)) {
                throw new AssertionError("early return " + kind + ": stale cover survived drawContainer");
            }
            Box.reset();
        }

        // 4. Singular ancestor matrix (scale 0) triggers at most one invalidation, never an infinite loop.
        {
            TestHost host = new TestHost();
            ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
            Container row = new Container("row", -1000, 0, 3000, 2000, host);
            View left = new View("left", 0, 0, 1000, 2000);
            Container shown = new Container("shown", 1000, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            shown.addView(bar);
            row.addView(left);
            row.addView(shown);
            window.addView(row);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(row);
            host.ancestors.add(shown);

            row.updateDisplayListIfDirty();
            window.matrix.setScale(0f, 1f);
            if (!moved(row, row.state)) {
                throw new AssertionError("singular matrix: expected first moved() to invalidate once");
            }
            // If row cannot draw while ancestor has scale 0, subsequent frames must not keep invalidating.
            if (moved(row, row.state)) {
                throw new AssertionError("singular matrix: repeated moved() would loop invalidate() every frame");
            }
            Box.reset();
        }
    }

    /**
     * When first > 0 and the container bleeds outside its bounds (outer shadow
     * or outline), drawContainer must still draw the container's background.
     */
    private static void testCoverPreservesBleedingContainerBackground() {
        for (boolean bleeds : new boolean[] {false, true}) {
            Box.reset();
            TestHost host = new TestHost();
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            Drawable bg = new Drawable();
            stack.background = bg;
            View under = new View("under", 0, 0, 1000, 2000);
            Container page = new Container("page", 0, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(stack);
            host.ancestors.add(page);
            Box.covering.add(page);
            if (bleeds) Box.bleeding.add(stack);

            RenderNode root = stack.updateDisplayListIfDirty();
            verifyAcyclic("bleeds " + bleeds, root);
            if (reaches(root, under.displayList, new IdentityHashMap<>())) {
                throw new AssertionError("bleeds " + bleeds + ": covered sibling should still be skipped");
            }
            int wantDraws = bleeds ? 1 : 0;
            if (bg.draws != wantDraws) {
                throw new AssertionError("bleeds " + bleeds + ": container background draws = "
                        + bg.draws + ", want " + wantDraws);
            }
        }
        Box.reset();
    }

    /**
     * Only a container that clips its children (clipChildren or Box.clips) may
     * skip earlier siblings under a covering child; an unclipped container must
     * draw them so overflowing content and outer shadows stay visible.
     */
    private static void testUnclippedContainerDoesNotSkipEarlierSiblings() {
        for (boolean boxClips : new boolean[] {false, true}) {
            Box.reset();
            TestHost host = new TestHost();
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            stack.clipChildren = false;
            View under = new View("under", -50, 0, 1100, 2000);
            Container page = new Container("page", 0, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(stack);
            host.ancestors.add(page);
            Box.covering.add(page);
            if (boxClips) Box.clipping.add(stack);

            RenderNode root = stack.updateDisplayListIfDirty();
            verifyAcyclic("boxClips " + boxClips, root);
            boolean underDrawn = reaches(root, under.displayList, new IdentityHashMap<>());
            if (underDrawn == boxClips) {
                throw new AssertionError("boxClips " + boxClips + ": earlier sibling was "
                        + (underDrawn ? "drawn despite Box.clips" : "dropped in unclipped container"));
            }
        }
        Box.reset();
    }

    /**
     * hides() compares the covering child against [scrollX, scrollY, scrollX+w, scrollY+h],
     * matching the container's scrolled viewport.
     */
    private static void testCoverAccountsForScrollOffset() {
        for (boolean aligned : new boolean[] {false, true}) {
            Box.reset();
            TestHost host = new TestHost();
            Container stack = new Container("stack", 0, 0, 1000, 2000, host);
            stack.scrollX = 500;
            stack.scrollY = 200;
            View under = new View("under", 500, 200, 1000, 2000);
            // When aligned == false, page covers [0,0,1000,2000], missing [1000,1500]x[2000,2200].
            Container page = new Container("page", aligned ? 500 : 0, aligned ? 200 : 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            page.addView(bar);
            stack.addView(under);
            stack.addView(page);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(stack);
            host.ancestors.add(page);
            Box.covering.add(page);

            RenderNode root = stack.updateDisplayListIfDirty();
            verifyAcyclic("scroll cover aligned " + aligned, root);
            boolean underDrawn = reaches(root, under.displayList, new IdentityHashMap<>());
            if (underDrawn == aligned) {
                throw new AssertionError("scroll cover aligned " + aligned + ": under sibling was "
                        + (underDrawn ? "drawn while covered" : "dropped while exposed by scroll"));
            }
            if (aligned) {
                if (moved(stack, stack.state)) {
                    throw new AssertionError("scroll cover: unmoved scrolled stack reported moved");
                }
                stack.scrollX = 550;
                if (!moved(stack, stack.state)) {
                    throw new AssertionError("scroll cover: scroll exposing edge did not trigger redraw");
                }
            }
        }
        Box.reset();
    }

    /**
     * An off-screen ViewGroup child whose children are unclipped (and not
     * clipped by Box.clips) must not be culled, because its descendants may
     * extend onto the screen; a clipped one is culled as before.
     */
    private static void testOffScreenUnclippedViewGroupChild() {
        for (int mode = 0; mode < 4; mode++) {
            // mode 0: unclipped ViewGroup -> drawn
            // mode 1: clipChildren == true ViewGroup -> culled
            // mode 2: clipChildren == false, Box.clips == true ViewGroup -> culled
            // mode 3: clipped ViewGroup with Box.bleeds == true -> drawn
            Box.reset();
            TestHost host = new TestHost();
            ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
            Container row = new Container("row", -1000, 0, 3000, 2000, host);
            ViewGroup leftGroup = new ViewGroup("left-group", 0, 0, 1000, 2000);
            leftGroup.clipChildren = (mode == 1 || mode == 3);
            if (mode == 2) Box.clipping.add(leftGroup);
            if (mode == 3) Box.bleeding.add(leftGroup);
            Container shown = new Container("shown", 1000, 0, 1000, 2000, host);
            View bar = new View("bar", 0, 0, 1000, 120);
            shown.addView(bar);
            row.addView(leftGroup);
            row.addView(shown);
            window.addView(row);
            host.specs.put(bar, new BackdropMath.Spec(null, 24f));
            host.ancestors.add(row);
            host.ancestors.add(shown);

            RenderNode root = row.updateDisplayListIfDirty();
            verifyAcyclic("offscreen group mode " + mode, root);
            boolean drawn = reaches(root, leftGroup.displayList, new IdentityHashMap<>());
            boolean wantDrawn = (mode == 0 || mode == 3);
            if (drawn != wantDrawn) {
                throw new AssertionError("offscreen group mode " + mode + ": drawn = " + drawn + ", want " + wantDrawn);
            }
        }
        Box.reset();
    }

    /** A scroll view's content that draws as drawContainer does, so a blur may draw it row by row. */
    private static final class Rows extends ViewGroup {
        final Backdrop.Callbacks callbacks = new Backdrop.Callbacks() {
            @Override public void superDraw(Canvas canvas) { Rows.super.draw(canvas); }
            @Override public boolean drawChild(Canvas canvas, View child, long drawingTime) {
                return Rows.super.drawChild(canvas, child, drawingTime);
            }
            @Override public void superOnDrawForeground(Canvas canvas) { Rows.super.onDrawForeground(canvas); }
        };

        Rows(String tag, int left, int top, int width, int height) {
            super(tag, left, top, width, height);
        }
    }

    /**
     * A bar over a long list blurs only the rows near it; the list keeps
     * drawing every row on screen. Once the list scrolls or a row moves
     * near the bar, the container holding the bar reports it must draw
     * again.
     */
    private static void testBlurDrawsOnlyRowsNearIt() {
        Box.reset();
        TestHost host = new TestHost();
        ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
        Container page = new Container("page", 0, 0, 1000, 2000, host);
        Rows list = new Rows("list", 0, 0, 1000, 2000);
        list.clipChildren = false;
        View[] rows = new View[10];
        for (int i = 0; i < rows.length; i++) {
            rows[i] = new View("row-" + i, 0, i * 200, 1000, 200);
            list.addView(rows[i]);
        }
        ViewGroup overflow = new ViewGroup("overflow", 0, 200, 1000, 100);
        overflow.clipChildren = false;
        View raised = new View("raised", 0, -100, 100, 50);
        overflow.addView(raised);
        list.addView(overflow);
        View shadow = new View("shadow", 0, 181, 100, 50);
        Box.bleeding.add(shadow);
        list.addView(shadow);
        Container header = new Container("header", 0, 0, 1000, 150, host);
        View bar = new View("bar", 0, 0, 1000, 150);
        header.addView(bar);
        page.addView(list);
        page.addView(header);
        window.addView(page);
        host.specs.put(bar, new BackdropMath.Spec(null, 10f));
        host.ancestors.add(page);
        host.ancestors.add(header);

        RenderNode root = page.updateDisplayListIfDirty();
        verifyAcyclic("near rows", root);
        RenderNode blur = find(root, "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (blur == null) throw new AssertionError("near rows: no blur recorded");
        // The bar spans 0-150 and its blur reads 30 pixels past it.
        for (View ink : new View[]{raised, shadow}) {
            if (!reaches(blur, ink.displayList, new IdentityHashMap<>())) {
                throw new AssertionError("near rows: the blur lost " + ink.tag + " outside its box");
            }
        }
        if (!reaches(blur, rows[0].displayList, new IdentityHashMap<>())) {
            throw new AssertionError("near rows: the row under the bar is missing from its blur");
        }
        for (int i = 1; i < rows.length; i++) {
            if (reaches(blur, rows[i].displayList, new IdentityHashMap<>())) {
                throw new AssertionError("near rows: the blur draws row " + i + ", far from the bar");
            }
        }
        if (reaches(blur, list.displayList, new IdentityHashMap<>())) {
            throw new AssertionError("near rows: the blur draws the whole list");
        }
        for (View row : rows) {
            if (!reaches(root, row.displayList, new IdentityHashMap<>())) {
                throw new AssertionError("near rows: the list lost " + row.tag);
            }
        }
        if (moved(header, header.state)) throw new AssertionError("near rows: an unmoved list must draw again");

        list.scrollY = 300;
        if (Backdrop.moved(header, header.state) != Backdrop.REDRAW) {
            throw new AssertionError("near rows: the list scrolled and the bar does not draw its blur again alone");
        }
        // The bar draws again alone, from what the page last handed it.
        header.invalidate();
        RenderNode alone = header.updateDisplayListIfDirty();
        verifyAcyclic("near rows alone", alone);
        RenderNode scrolledBlur = find(alone, "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (scrolledBlur == null || !reaches(scrolledBlur, rows[1].displayList, new IdentityHashMap<>())
                || reaches(scrolledBlur, rows[0].displayList, new IdentityHashMap<>())) {
            throw new AssertionError("near rows: the bar drawn alone does not blur the rows scrolled under it");
        }
        if (moved(header, header.state)) throw new AssertionError("near rows: a redrawn bar must draw again");
        header.matrix.postTranslate(0, 40);
        if (Backdrop.moved(header, header.state) != Backdrop.REDRAW_ABOVE) {
            throw new AssertionError("near rows: the bar moved over the page and draws alone from where it was");
        }
        header.matrix.postTranslate(0, -40);
        list.scrollY = 0;
        list.invalidate();
        page.invalidate();
        header.invalidate();
        page.updateDisplayListIfDirty();
        if (moved(header, header.state)) throw new AssertionError("near rows: a redrawn bar must draw again");
        rows[5].matrix.postTranslate(0, -950);
        if (!moved(header, header.state)) {
            throw new AssertionError("near rows: a row moved under the bar and its blur leaves it out");
        }
        Box.reset();
    }

    /**
     * A blur that walks into a container copies its background and scroll
     * bars, so the container drawing again makes the blur draw again; a
     * container holding backdrops of its own draws their blurs only in its
     * own draw, so a blur draws it whole.
     */
    private static void testBlurFollowsWhatItWalkedInto() {
        for (boolean holdsBackdrop : new boolean[] {false, true}) {
            String name = holdsBackdrop ? "walk into backdrops" : "walk into repaint";
            Box.reset();
            TestHost host = new TestHost();
            ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
            Container page = new Container("page", 0, 0, 1000, 2000, host);
            Rows list = new Rows("list", 0, 0, 1000, 2000);
            for (int i = 0; i < 10; i++) list.addView(new View("row-" + i, 0, i * 200, 1000, 200));
            Container header = new Container("header", 0, 0, 1000, 150, host);
            View bar = new View("bar", 0, 0, 1000, 150);
            header.addView(bar);
            page.addView(list);
            page.addView(header);
            window.addView(page);
            host.specs.put(bar, new BackdropMath.Spec(null, 10f));
            host.ancestors.add(page);
            host.ancestors.add(header);
            if (holdsBackdrop) host.ancestors.add(list);

            RenderNode root = page.updateDisplayListIfDirty();
            verifyAcyclic(name, root);
            RenderNode blur = find(root, "nsgo-backdrop-blur", new IdentityHashMap<>());
            if (blur == null) throw new AssertionError(name + ": no blur recorded");
            boolean whole = reaches(blur, list.displayList, new IdentityHashMap<>());
            if (whole != holdsBackdrop) {
                throw new AssertionError(name + (holdsBackdrop
                        ? ": the blur walks into a container whose own draw holds blurs"
                        : ": the blur draws the whole list"));
            }
            if (moved(header, header.state)) throw new AssertionError(name + ": an unchanged list must draw again");
            if (holdsBackdrop) continue;
            // The list repaints, as a background color or a fading scroll bar does.
            list.invalidate();
            if (Backdrop.moved(header, header.state) != Backdrop.REDRAW) {
                throw new AssertionError(name + ": the list drew again and the blur keeps its old copy");
            }
            page.invalidate();
            header.invalidate();
            page.updateDisplayListIfDirty();
            if (moved(header, header.state)) throw new AssertionError(name + ": a redrawn bar must draw again");
        }
        Box.reset();
    }

    // A row leaves the bar's blur without crossing the smaller blur's own
    // sampling bounds. The smaller blur still samples the bar's recording.
    private static void testNestedBlurFollowsBar() {
        Box.reset();
        TestHost host = new TestHost();
        ViewGroup window = new ViewGroup("window", 0, 0, 1000, 2000);
        Container page = new Container("page", 0, 0, 1000, 2000, host);
        Rows list = new Rows("list", 0, 0, 1000, 2000);
        View row = new View("row", 0, 0, 1000, 60);
        Container header = new Container("header", 0, 0, 1000, 160, host);
        View bar = new View("bar", 0, 0, 1000, 160);
        Container inner = new Container("inner", 0, 80, 1000, 60, host);
        View button = new View("button", 0, 0, 1000, 60);
        window.addView(page);
        page.addView(list);
        list.addView(row);
        page.addView(header);
        header.addView(bar);
        header.addView(inner);
        inner.addView(button);
        host.specs.put(bar, new BackdropMath.Spec(null, 10f));
        host.specs.put(button, new BackdropMath.Spec(null, 4f));
        host.ancestors.add(page);
        host.ancestors.add(header);
        host.ancestors.add(inner);
        page.updateDisplayListIfDirty();
        RenderNode old = find(header.displayList, "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (!reaches(inner.displayList, old, new IdentityHashMap<>())
                || !reaches(old, row.displayList, new IdentityHashMap<>())) {
            throw new AssertionError("nested blur did not start with the row under the bar");
        }

        row.matrix.postTranslate(0, -200);
        if (Backdrop.redrawMoved(header, header.state, java.util.Arrays.asList(page, header, inner)) != Backdrop.REDRAW
                || page.isDirty()) {
            throw new AssertionError("the bar should refresh without redrawing the page");
        }
        header.updateDisplayListIfDirty();
        RenderNode current = find(header.displayList, "nsgo-backdrop-blur", new IdentityHashMap<>());
        if (current == old || reaches(current, row.displayList, new IdentityHashMap<>())) {
            throw new AssertionError("bar still draws the row that moved away");
        }
        if (!reaches(inner.displayList, current, new IdentityHashMap<>())
                || reaches(inner.displayList, old, new IdentityHashMap<>())) {
            throw new AssertionError("nested blur kept the previous bar recording");
        }
        Box.reset();
    }

    private static RenderNode find(RenderNode node, String prefix, IdentityHashMap<RenderNode, Boolean> seen) {
        if (seen.put(node, true) != null) return null;
        if (node.name.startsWith(prefix)) return node;
        for (RenderNode child : node.children) {
            RenderNode found = find(child, prefix, seen);
            if (found != null) return found;
        }
        return null;
    }

    private static boolean reaches(RenderNode node, RenderNode target, IdentityHashMap<RenderNode, Boolean> seen) {
        if (node == target) return true;
        if (seen.put(node, true) != null) return false;
        for (RenderNode child : node.children) {
            if (reaches(child, target, seen)) return true;
        }
        return false;
    }

    private static void verifyAcyclic(String label, RenderNode root) {
        IdentityHashMap<RenderNode, Integer> state = new IdentityHashMap<>();
        List<String> path = new ArrayList<>();
        dfs(label, root, state, path);
    }

    private static void dfs(String label, RenderNode node, IdentityHashMap<RenderNode, Integer> state, List<String> path) {
        if (node.discarded) {
            throw new AssertionError(label + ": reachable discarded RenderNode " + node.name + " via " + path);
        }
        Integer st = state.get(node);
        if (st != null && st == 1) {
            throw new AssertionError(label + ": RenderNode cycle at " + node.name + " via " + path);
        }
        if (st != null && st == 2) {
            return;
        }
        state.put(node, 1);
        path.add(node.name);
        for (RenderNode child : node.children) {
            dfs(label, child, state, path);
        }
        path.remove(path.size() - 1);
        state.put(node, 2);
    }
}
