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
        @Override public void setInherited(View child, Object source) {
            if (child instanceof Container) {
                Backdrop.setInherited(((Container) child).state, source);
            }
        }
    }

    public static void main(String[] args) {
        testInheritedDropOnDirectInvalidation();
        testSiblingVisibilityShiftWithCachedDescendant();
        testForwardContainerBackgroundPreservesCachedSegment();
        testOpaqueContainerStartsItsBackdrops();
        testCoveredSiblingsAreNotDrawn();
        testOffScreenChildrenAreNotDrawn();
        testMovedCoverRedraws();
        System.out.println("ok");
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
            if (Backdrop.moved(row, row.state)) throw new AssertionError(name + ": an unmoved row must draw again");
            row.matrix.postTranslate(300, 0);
            if (!Backdrop.moved(row, row.state)) {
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
        if (Backdrop.moved(stack, stack.state)) throw new AssertionError("cover: an unmoved stack must draw again");
        page.matrix.postTranslate(40, 0);
        if (!Backdrop.moved(stack, stack.state)) {
            throw new AssertionError("cover: the top page moved and the page under it stays undrawn");
        }
        Box.covering.clear();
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
