package dev.oneo.nsgo;

import android.graphics.Canvas;
import android.graphics.ColorMatrix;
import android.graphics.ColorMatrixColorFilter;
import android.graphics.Matrix;
import android.graphics.Path;
import android.graphics.RecordingCanvas;
import android.graphics.Rect;
import android.graphics.RectF;
import android.graphics.RenderEffect;
import android.graphics.RenderNode;
import android.graphics.Shader;
import android.graphics.drawable.Drawable;
import android.os.Build;
import android.view.View;
import android.view.ViewGroup;
import java.util.ArrayList;
import java.util.Arrays;

/**
 * Draws views' BackdropFilters from Android 12 (API 31) through hardware RenderNodes and RenderEffects: each container holding a backdrop-filtered child or descendant notes what it drew before that child, draws again into a RenderNode only what of it lies near the child, runs the child's blur and color matrix RenderEffect over a padded region of that, and draws the result clipped to the child's rounded box before the child itself.
 *
 * Every RenderNode and RenderEffect reference lives in Api31, so earlier versions never resolve those classes and draw the view's own background alone.
 */
final class Backdrop {
    private Backdrop() {}

    /** Runtime queries a container uses during backdrop-aware drawing. */
    interface Host {
        /** The child's own backdrop filters, null for none. */
        BackdropMath.Spec backdrop(View child);

        Box backdropBox(View child);

        boolean hasBackdropDescendant(View child);

        void setInherited(View child, Object source);

        /**
         * The callbacks drawing child's children and foreground, so a blur
         * can draw child child by child, keeping only the children near its
         * region, as drawContainer draws it; null when child draws more than
         * its box, background, children and foreground, such as edge effects.
         */
        Callbacks descent(View child);
    }

    /** Hooks back into the ViewGroup's own super drawing methods. */
    interface Callbacks {
        void superDraw(Canvas canvas);

        boolean drawChild(Canvas canvas, View child, long drawingTime);

        void superOnDrawForeground(Canvas canvas);
    }

    /** Allocates opaque per-container backdrop state on API 31+, null on older APIs. */
    static Object createState() {
        return Build.VERSION.SDK_INT >= 31 ? new Api31.State() : null;
    }

    /** Stores a transient inherited backdrop source on state (API 31+ only). */
    static void setInherited(Object state, Object source) {
        if (Build.VERSION.SDK_INT >= 31 && state != null) {
            Api31.setInherited(state, source);
        }
    }

    /** Composes an inherited backdrop source through a pass-through child view, such as a scroll view forwarding into its Content, so coordinates stay aligned across scroll offsets and transforms. */
    static Object forward(Object source, View child) {
        if (Build.VERSION.SDK_INT >= 31 && source != null && child != null) {
            return Api31.forward(source, child);
        }
        return null;
    }

    /** Composes a container's inherited backdrop source and its own background into a source forwarded to child: ScrollEdges uses it while its edges own its draw pass and a descendant inside the scroller blurs what is behind it. */
    static Object forwardContainerBackground(ViewGroup container, Object state, View child) {
        if (Build.VERSION.SDK_INT >= 31 && state != null && child != null) {
            return Api31.forwardContainerBackground(container, (Api31.State) state, child);
        }
        return null;
    }

    /** Drops the source state inherited from its ancestors. */
    static void release(Object state) {
        if (Build.VERSION.SDK_INT >= 31 && state != null) {
            Api31.release(state);
        }
    }

    /** What moved answers: the container's last draw still holds, it must draw again, or it and the containers above it, which hand it what lies behind it, must. */
    static final int STILL = 0, REDRAW = 1, REDRAW_ABOVE = 2;

    /**
     * Whether container must draw again to show what its last draw left out,
     * as when the container or an ancestor moved without redrawing it: the
     * child it started from no longer hides those under it, or a child left
     * out off screen has come on screen, with the containers above it; or
     * what its blurs drew of what lies behind them moved, alone when it
     * still lies where the containers above it handed it down.
     */
    static int moved(ViewGroup container, Object state) {
        return Build.VERSION.SDK_INT >= 31 && state != null ? Api31.moved(container, (Api31.State) state) : STILL;
    }

    /** A nested blur can sample a bar's old RenderNode even when nothing
     * crossed its own sampling bounds. Refresh it with the bar. */
    static int redrawMoved(ViewGroup g, Object state, Iterable<ViewGroup> containers) {
        int change = moved(g, state);
        if (change == REDRAW_ABOVE || (change == REDRAW && ((Api31.State) state).nested)) {
            for (ViewGroup child : containers) {
                for (View v = child; v.getParent() instanceof ViewGroup; v = (ViewGroup) v.getParent()) {
                    if (v.getParent() == g) {
                        child.invalidate();
                        break;
                    }
                }
            }
        }
        if (change == REDRAW) g.invalidate();
        return change;
    }

    /** Draws container with its children's backdrop filters on hardware canvases from API 31; before it, on software canvases and when no child or descendant has a backdrop filter, it is cb.superDraw. */
    static void drawContainer(ViewGroup container, Canvas canvas, Host host, Callbacks cb, Object state) {
        if (Build.VERSION.SDK_INT < 31 || state == null) {
            cb.superDraw(canvas);
            return;
        }
        if (!canvas.isHardwareAccelerated() || host == null || !host.hasBackdropDescendant(container)) {
            Api31.clearCulled((Api31.State) state);
            cb.superDraw(canvas);
            return;
        }
        Api31.drawContainer(container, canvas, host, cb, (Api31.State) state);
    }

    /** API 31+ RenderNode / RenderEffect implementation, never loaded on API < 31. */
    private static final class Api31 {
        private Api31() {}

        /**
         * What a container drew, step by step: what its ancestors drew before
         * it (a Source), its background (BACKGROUND), its children (Views)
         * and the blurs it drew for its backdrop children (Blurs), in its
         * content coordinates.
         */
        static final class Drawn {
            final ViewGroup container;
            final Host host;
            final Callbacks cb;
            final long drawingTime;
            final ArrayList<Object> steps = new ArrayList<>();

            Drawn(ViewGroup container, Host host, Callbacks cb, long drawingTime) {
                this.container = container;
                this.host = host;
                this.cb = cb;
                this.drawingTime = drawingTime;
            }
        }

        static final Object BACKGROUND = new Object();

        /** A blur drawn for a backdrop child, clipped to its box, as drawClippedBlur draws it. */
        static final class Blur {
            final View child;
            final Box box;
            final Matrix childToParent, parentToChild;
            final RenderNode node;
            final int left, top;

            Blur(View child, Box box, Matrix childToParent, Matrix parentToChild, RenderNode node, int left, int top) {
                this.child = child;
                this.box = box;
                this.childToParent = childToParent;
                this.parentToChild = parentToChild;
                this.node = node;
                this.left = left;
                this.top = top;
            }
        }

        /** What an ancestor drew before a descendant container: the first count steps of drawn. */
        static final class Source {
            final Drawn drawn;
            final int count;
            /** Maps drawn's content space into the receiving container's content space. */
            final Matrix toLocal;
            /** Valid drawn bounds of drawn, in drawn's content space. */
            final RectF bounds;

            Source(Drawn drawn, int count, Matrix toLocal, RectF bounds) {
                this.drawn = drawn;
                this.count = count;
                this.toLocal = toLocal;
                this.bounds = bounds;
            }
        }

        /**
         * A blur's source: the steps of drawn it draws again, keeping what
         * lies near region, and the decisions and positions that took, which
         * moved compares with the views' current ones.
         */
        static final class Cull {
            final Drawn drawn;
            final int count;
            final RectF region;
            float[] noted;

            Cull(Drawn drawn, int count, RectF region) {
                this.drawn = drawn;
                this.count = count;
                this.region = region;
            }

            void draw(Canvas canvas) {
                Notes notes = new Notes(null);
                drawSteps(canvas, drawn, count, region, notes);
                noted = Arrays.copyOf(notes.values, notes.n);
            }

            /** Whether the views now give the decisions and positions draw took (STILL), or others (REDRAW), or the sources handed down no longer lie where they were (REDRAW_ABOVE). */
            int stale() {
                Notes notes = new Notes(noted);
                drawSteps(null, drawn, count, region, notes);
                if (notes.moved) return REDRAW_ABOVE;
                return notes.differs || notes.n != noted.length ? REDRAW : STILL;
            }
        }

        /** The decisions and positions a cull takes, noted when it draws and compared when it checks them again. */
        static final class Notes {
            final float[] check;
            float[] values;
            int n;
            boolean differs;
            /** Whether a source handed down no longer lies where it was, or a child it draws left its parent. */
            boolean moved;
            final float[] matrix = new float[9];

            Notes(float[] check) {
                this.check = check;
                values = check == null ? new float[64] : null;
            }

            void add(float v) {
                if (check != null) {
                    if (n >= check.length || check[n] != v) differs = true;
                    n++;
                    return;
                }
                if (n == values.length) values = Arrays.copyOf(values, n * 2);
                values[n++] = v;
            }
        }

        static final class State {
            boolean drawing;
            Source inherited;
            /** The source the containers above last handed down, which the container draws from when moved has it draw again alone. */
            Source retained;
            boolean alone;
            /** A descendant received a source containing one of this container's blurs. */
            boolean nested;
            final Path tempPath = new Path();
            final Rect tempBounds = new Rect();
            final RectF tempRect = new RectF();
            /** The child the last draw started from, hiding the children under it, or null. */
            View cover;
            /** The children the last draw left out as off screen. */
            final ArrayList<View> offScreen = new ArrayList<>();
            /** What the last draw's blurs drew of what lies behind them. */
            final ArrayList<Cull> culls = new ArrayList<>();
            /** The window's area in the container's child coordinates, and what finding it and a child's bounds there take. */
            final RectF window = new RectF();
            final RectF childBounds = new RectF();
            final Matrix childMatrix = new Matrix();
            final Matrix toWindow = new Matrix();
            final Matrix fromWindow = new Matrix();

            // Each draw pass records into fresh RenderNodes rather than pooling
            // across frames: an un-invalidated descendant keeps a cached
            // hardware RenderNode referencing the blur or segment it recorded
            // on an earlier frame, and reusing a pooled RenderNode would record
            // into a RenderNode a cached descendant still draws.
            static RenderNode newSegment(int w, int h) {
                RenderNode n = new RenderNode("nsgo-backdrop-seg");
                n.setPosition(0, 0, w, h);
                n.setClipToBounds(false);
                return n;
            }

            static RenderNode newBlur(int w, int h) {
                RenderNode n = new RenderNode("nsgo-backdrop-blur");
                n.setPosition(0, 0, w, h);
                n.setClipToBounds(true);
                return n;
            }

            void clearCulled() {
                cover = null;
                offScreen.clear();
                culls.clear();
            }

            void release() {
                inherited = null;
                retained = null;
                clearCulled();
            }
        }

        static void clearCulled(State state) {
            state.clearCulled();
        }

        static void setInherited(Object state, Object source) {
            ((State) state).inherited = (Source) source;
        }

        static Object forward(Object sourceObj, View child) {
            Source source = (Source) sourceObj;
            Matrix childToParent = new Matrix(child.getMatrix());
            childToParent.postTranslate(child.getLeft(), child.getTop());
            Matrix parentToChild = new Matrix();
            if (!childToParent.invert(parentToChild)) return null;
            int sx = child.getScrollX(), sy = child.getScrollY();
            if ((sx | sy) != 0) parentToChild.postTranslate(sx, sy);
            Matrix nextToLocal = new Matrix(source.toLocal);
            nextToLocal.postConcat(parentToChild);
            return new Source(source.drawn, source.count, nextToLocal, source.bounds);
        }

        static Object forwardContainerBackground(ViewGroup container, State state, View child) {
            state.clearCulled();
            Source inherited = Box.covers(container) ? null : state.inherited;
            Drawable bg = container.getBackground();
            if (bg == null) {
                return inherited != null ? forward(inherited, child) : null;
            }
            int w = container.getWidth(), h = container.getHeight();
            if (w <= 0 || h <= 0) {
                return inherited != null ? forward(inherited, child) : null;
            }
            RectF accumBounds = new RectF(0, 0, w, h);
            Drawn drawn = new Drawn(container, null, null, 0);
            if (inherited != null) {
                accumBounds.set(inheritedBounds(container, inherited, w, h));
                drawn.steps.add(inherited);
            }
            drawn.steps.add(BACKGROUND);
            return forward(new Source(drawn, drawn.steps.size(), new Matrix(), accumBounds), child);
        }

        /** The bounds what the ancestors drew covers in container's content space, joined with or clipped to the container's own. */
        private static RectF inheritedBounds(ViewGroup container, Source inherited, int w, int h) {
            RectF mapped = new RectF();
            inherited.toLocal.mapRect(mapped, inherited.bounds);
            if (container.getClipToOutline() || container.getClipChildren()) {
                if (!mapped.intersect(0, 0, w, h)) mapped.set(0, 0, w, h);
            } else {
                mapped.union(0, 0, w, h);
            }
            return mapped;
        }

        static void release(Object state) {
            ((State) state).release();
        }

        private static RenderEffect effectFor(BackdropMath.Spec spec, float sx, float sy) {
            float x = spec.blur * sx, y = spec.blur * sy;
            if (spec.effect == null || x != spec.effectX || y != spec.effectY) {
                spec.effect = createEffect(x, y, spec.colorMatrix);
                spec.effectX = x;
                spec.effectY = y;
            }
            return (RenderEffect) spec.effect;
        }

        /** Builds a backdrop filter's RenderEffect: a Gaussian blur with clamped edges, chained with a ColorMatrixColorFilter for color filters. */
        static RenderEffect createEffect(float blurX, float blurY, float[] colorMatrix) {
            RenderEffect effect = null;
            if (blurX > 0f && blurY > 0f && Float.isFinite(blurX) && Float.isFinite(blurY)) {
                effect = RenderEffect.createBlurEffect(blurX, blurY, Shader.TileMode.CLAMP);
            }
            if (colorMatrix != null) {
                ColorMatrixColorFilter cf = new ColorMatrixColorFilter(
                        new ColorMatrix(BackdropMath.colorMatrix255(colorMatrix)));
                effect = effect == null
                        ? RenderEffect.createColorFilterEffect(cf)
                        : RenderEffect.createColorFilterEffect(cf, effect);
            }
            return effect;
        }

        static void drawContainer(ViewGroup container, Canvas canvas, Host host, Callbacks cb, State state) {
            state.clearCulled();
            Source passed = state.inherited;
            if (passed != null) {
                state.retained = passed;
            } else if (state.alone) {
                passed = state.retained;
            }
            state.alone = false;
            state.nested = false;
            if (state.drawing) {
                // Re-entrancy guard: prevent any infinite recursion.
                cb.superDraw(canvas);
                return;
            }
            int w = container.getWidth(), h = container.getHeight();
            int count = container.getChildCount();
            if (w <= 0 || h <= 0 || count == 0) {
                cb.superDraw(canvas);
                return;
            }
            int[] order = childOrder(container, count);
            // Children under one that hides the whole container cannot be
            // seen: drawing them would still run their own backdrops on every
            // frame, such as those of the pages under a pushed page.
            int first = 0;
            if (container.getClipChildren() || Box.clips(container)) {
                for (int oi = count - 1; oi > 0; oi--) {
                    View child = container.getChildAt(order == null ? oi : order[oi]);
                    if (child.getVisibility() == View.VISIBLE && hides(child, container, w, h)) {
                        first = oi;
                        break;
                    }
                }
            }
            // Children wholly off screen, such as a pager's other pages, would
            // still be recorded into what every blur here draws.
            boolean cull = window(container, state);
            int lastNeed = -1;
            for (int oi = first; oi < count; oi++) {
                View child = container.getChildAt(order == null ? oi : order[oi]);
                if (child.getVisibility() == View.VISIBLE && !(cull && offScreen(child, state))
                        && (host.backdrop(child) != null || host.hasBackdropDescendant(child))) {
                    lastNeed = oi;
                }
            }
            if (lastNeed < 0) {
                cb.superDraw(canvas);
                return;
            }
            if (first > 0) state.cover = container.getChildAt(order == null ? first : order[first]);

            // This path bypasses both View.draw and dispatchDraw. Keep the outer decoration on the destination and clip each child recording inside the border.
            int body = Box.begin(canvas, container);
            state.drawing = true;
            try {
                long drawingTime = container.getDrawingTime();
                Drawn drawn = new Drawn(container, host, cb, drawingTime);
                RectF accumBounds = new RectF(0, 0, w, h);
                // An opaque background hides what the ancestors drew before the
                // container, so the backdrops inside start from it rather than
                // blur, on every frame, pages that cannot be seen.
                Source inherited = first > 0 || Box.covers(container) ? null : passed;
                if (inherited != null) {
                    accumBounds.set(inheritedBounds(container, inherited, w, h));
                    drawn.steps.add(inherited);
                }

                RenderNode openSeg = State.newSegment(w, h);
                RecordingCanvas rc = openSeg.beginRecording();
                if (first == 0 || body >= 0 || Box.bleeds(container)) {
                    drawBackground(container, rc);
                    drawn.steps.add(BACKGROUND);
                }
                int children = Box.children(rc, container);
                rc.enableZ();

                for (int oi = first; oi < count; oi++) {
                    View child = container.getChildAt(order == null ? oi : order[oi]);
                    if (child.getVisibility() != View.VISIBLE) continue;
                    if (cull && offScreen(child, state)) {
                        state.offScreen.add(child);
                        continue;
                    }
                    BackdropMath.Spec spec = host.backdrop(child);
                    boolean needsBlur = spec != null && spec.active();
                    boolean needsDesc = host.hasBackdropDescendant(child);

                    if (!needsBlur && !needsDesc) {
                        if (oi < lastNeed) {
                            cb.drawChild(rc, child, drawingTime);
                            drawn.steps.add(child);
                        } else {
                            canvas.enableZ();
                            cb.drawChild(canvas, child, drawingTime);
                            canvas.disableZ();
                        }
                        continue;
                    }

                    // Flush the open segment before this backdrop child or ancestor.
                    rc.disableZ();
                    if (children >= 0) rc.restoreToCount(children);
                    openSeg.endRecording();
                    canvas.drawRenderNode(openSeg);
                    int behind = drawn.steps.size();

                    // Render this child's backdrop filter over what lies behind it.
                    RenderNode childBlur = null;
                    Matrix childToParent = null;
                    Matrix parentToChild = null;
                    int blurLeft = 0, blurTop = 0;
                    if (needsBlur && child.getAlpha() > 0f && child.getWidth() > 0 && child.getHeight() > 0) {
                        childToParent = new Matrix(child.getMatrix());
                        childToParent.postTranslate(child.getLeft(), child.getTop());
                        parentToChild = new Matrix();
                        if (childToParent.invert(parentToChild)) {
                            state.tempRect.set(0, 0, child.getWidth(), child.getHeight());
                            childToParent.mapRect(state.tempRect);
                            int[] src = BackdropMath.paddedBounds(
                                    state.tempRect.left, state.tempRect.top,
                                    state.tempRect.right, state.tempRect.bottom,
                                    spec.blur,
                                    accumBounds.left, accumBounds.top,
                                    accumBounds.right, accumBounds.bottom);
                            if (src != null) {
                                blurLeft = src[0];
                                blurTop = src[1];
                                int bw = src[2] - src[0], bh = src[3] - src[1];
                                // A wide blur keeps no detail finer than a few pixels, so it
                                // blurs the backdrop drawn at a fraction of its size, which
                                // the outer node scales back up.
                                int down = BackdropMath.downsample(spec.blur);
                                int sw = down > 1 ? (bw + down - 1) / down : bw;
                                int sh = down > 1 ? (bh + down - 1) / down : bh;
                                boolean scaled = sw < bw || sh < bh;
                                float sx = scaled ? (float) sw / bw : 1f;
                                float sy = scaled ? (float) sh / bh : 1f;
                                RenderEffect effect = effectFor(spec, sx, sy);
                                if (effect != null) {
                                    childBlur = State.newBlur(bw, bh);
                                    RenderNode blurred = scaled ? State.newBlur(sw, sh) : childBlur;
                                    blurred.setRenderEffect(effect);
                                    RecordingCanvas bc = blurred.beginRecording();
                                    if (scaled) bc.scale(sx, sy);
                                    bc.translate(-blurLeft, -blurTop);
                                    // What lies beyond the padded region adds nothing to the
                                    // blur inside it, so its source keeps only what is near.
                                    Cull source = new Cull(drawn, behind, new RectF(src[0], src[1], src[2], src[3]));
                                    source.draw(bc);
                                    state.culls.add(source);
                                    blurred.endRecording();
                                    if (scaled) {
                                        RecordingCanvas oc = childBlur.beginRecording();
                                        oc.scale((float) bw / sw, (float) bh / sh);
                                        oc.drawRenderNode(blurred);
                                        childBlur.endRecording();
                                    }
                                    if (spec.glass != 0) {
                                        RenderNode pane = State.newBlur(child.getWidth(), child.getHeight());
                                        pane.setRenderEffect(Glass.effect(child, host.backdropBox(child), spec));
                                        RecordingCanvas surface = pane.beginRecording();
                                        surface.concat(parentToChild);
                                        surface.translate(blurLeft, blurTop);
                                        surface.drawRenderNode(childBlur);
                                        pane.endRecording();
                                        childBlur = pane;
                                    }
                                    childBlur.setAlpha(child.getAlpha());
                                }
                            }
                        }
                    }

                    Matrix sampleTransform = childBlur != null && spec.glass == 0 ? parentToChild : null;
                    if (childBlur != null) {
                        drawn.steps.add(new Blur(child, host.backdropBox(child), childToParent, sampleTransform,
                                childBlur, blurLeft, blurTop));
                    }

                    // If child holds nested backdrop descendants, pass what lies behind them down.
                    if (needsDesc) {
                        if (childToParent == null) {
                            childToParent = new Matrix(child.getMatrix());
                            childToParent.postTranslate(child.getLeft(), child.getTop());
                            parentToChild = new Matrix();
                            if (!childToParent.invert(parentToChild)) parentToChild = null;
                        }
                        if (parentToChild != null) {
                            Matrix toChildContent = new Matrix(parentToChild);
                            int csx = child.getScrollX(), csy = child.getScrollY();
                            if ((csx | csy) != 0) toChildContent.postTranslate(csx, csy);
                            if (!state.culls.isEmpty()) state.nested = true;
                            host.setInherited(child, new Source(drawn, drawn.steps.size(), toChildContent, new RectF(accumBounds)));
                        }
                    }

                    // Draw child's backdrop + child; if more backdrop children follow, keep recording.
                    if (oi < lastNeed) {
                        RenderNode childSeg = State.newSegment(w, h);
                        RecordingCanvas cs = childSeg.beginRecording();
                        int childClip = Box.children(cs, container);
                        if (childBlur != null) {
                            drawClippedBlur(cs, child, host.backdropBox(child),
                                    childToParent, sampleTransform, childBlur, blurLeft, blurTop,
                                    state.tempPath, state.tempBounds);
                        }
                        cs.enableZ();
                        try {
                            cb.drawChild(cs, child, drawingTime);
                        } finally {
                            if (needsDesc) host.setInherited(child, null);
                        }
                        cs.disableZ();
                        if (childClip >= 0) cs.restoreToCount(childClip);
                        childSeg.endRecording();
                        canvas.drawRenderNode(childSeg);
                        drawn.steps.add(child);

                        openSeg = State.newSegment(w, h);
                        rc = openSeg.beginRecording();
                        children = Box.children(rc, container);
                        rc.enableZ();
                    } else {
                        // The final backdrop and all remaining siblings draw directly to the destination.
                        children = Box.children(canvas, container);
                        if (childBlur != null) {
                            drawClippedBlur(canvas, child, host.backdropBox(child),
                                    childToParent, sampleTransform, childBlur, blurLeft, blurTop,
                                    state.tempPath, state.tempBounds);
                        }
                        canvas.enableZ();
                        try {
                            cb.drawChild(canvas, child, drawingTime);
                        } finally {
                            if (needsDesc) host.setInherited(child, null);
                        }
                        canvas.disableZ();
                        openSeg = null;
                        rc = null;
                    }
                }

                if (openSeg != null) {
                    rc.disableZ();
                    if (children >= 0) rc.restoreToCount(children);
                    openSeg.endRecording();
                    canvas.drawRenderNode(openSeg);
                } else if (children >= 0) {
                    canvas.restoreToCount(children);
                }
                cb.superOnDrawForeground(canvas);
            } finally {
                state.drawing = false;
                Box.end(canvas, container, body);
            }
        }

        /** Decisions a cull notes for each child it meets. */
        private static final float HIDDEN = 0, OUT = 1, WHOLE = 2, DESCEND = 3;

        /**
         * Draws the first count steps of drawn on canvas, in drawn's content
         * coordinates, leaving out the views wholly outside region; with a
         * null canvas it only takes the same decisions, into notes.
         */
        private static void drawSteps(Canvas canvas, Drawn drawn, int count, RectF region, Notes notes) {
            for (int i = 0; i < count && !notes.differs; i++) {
                Object step = drawn.steps.get(i);
                if (step instanceof Source) {
                    Source s = (Source) step;
                    if (canvas == null && !placed(s, drawn.container)) {
                        notes.moved = notes.differs = true;
                        return;
                    }
                    Matrix fromLocal = new Matrix();
                    if (!s.toLocal.invert(fromLocal)) continue;
                    RectF r = new RectF();
                    fromLocal.mapRect(r, region);
                    int save = canvas == null ? 0 : canvas.save();
                    if (canvas != null) canvas.concat(s.toLocal);
                    drawSteps(canvas, s.drawn, s.count, r, notes);
                    if (canvas != null) canvas.restoreToCount(save);
                } else if (step == BACKGROUND) {
                    if (canvas != null) drawBackground(drawn.container, canvas);
                } else if (step instanceof Blur) {
                    if (canvas == null) continue;
                    Blur b = (Blur) step;
                    int save = canvas.save();
                    Box.children(canvas, drawn.container);
                    drawClippedBlur(canvas, b.child, b.box, b.childToParent, b.parentToChild, b.node, b.left, b.top,
                            new Path(), new Rect());
                    canvas.restoreToCount(save);
                } else {
                    if (((View) step).getParent() != drawn.container) {
                        notes.moved = notes.differs = true;
                        return;
                    }
                    int save = canvas == null ? 0 : canvas.save();
                    if (canvas != null) {
                        Box.children(canvas, drawn.container);
                        canvas.enableZ();
                    }
                    drawCulled(canvas, drawn.host, drawn.container, drawn.cb, (View) step, region, notes, drawn.drawingTime);
                    if (canvas != null) {
                        canvas.disableZ();
                        canvas.restoreToCount(save);
                    }
                }
            }
        }

        /**
         * Draws child of parent, in parent's content coordinates, if it lies
         * near region: whole, or, when it spans past region and draws only
         * its box, background, children and foreground, child by child. A
         * view with no size may draw its children anywhere, so it is not
         * left out.
         */
        private static void drawCulled(Canvas canvas, Host host, ViewGroup parent, Callbacks cb, View child,
                RectF region, Notes notes, long drawingTime) {
            if (notes.differs) return;
            if (child.getVisibility() != View.VISIBLE || child.getAlpha() <= 0f) {
                notes.add(HIDDEN);
                return;
            }
            int w = child.getWidth(), h = child.getHeight();
            int left = child.getLeft(), top = child.getTop();
            // Most views move only by their position, which needs no matrix.
            Matrix transform = child.getMatrix();
            Matrix m = null;
            float l = left, t = top, r = left + w, b = top + h;
            if (!transform.isIdentity()) {
                m = new Matrix(transform);
                m.postTranslate(left, top);
                RectF mapped = new RectF(0, 0, w, h);
                m.mapRect(mapped);
                l = mapped.left;
                t = mapped.top;
                r = mapped.right;
                b = mapped.bottom;
            }
            boolean sized = w > 0 && h > 0;
            if (sized && (r <= region.left || l >= region.right || b <= region.top || t >= region.bottom)
                    && drawsWithinBounds(child)) {
                notes.add(OUT);
                return;
            }
            // Walking the children of a view no larger than twice the region
            // takes the UI thread longer than drawing it whole takes HWUI.
            boolean small = sized && (r - l) * (b - t) <= 2 * region.width() * region.height();
            Callbacks inner = small ? null : descent(host, child);
            Matrix fromChild = null;
            if (inner != null && m != null) {
                fromChild = new Matrix();
                if (!m.invert(fromChild)) inner = null;
            }
            if (inner == null) {
                notes.add(WHOLE);
                if (canvas != null) cb.drawChild(canvas, child, drawingTime);
                return;
            }
            ViewGroup g = (ViewGroup) child;
            int sx = g.getScrollX(), sy = g.getScrollY(), n = g.getChildCount();
            notes.add(DESCEND);
            notes.add(left);
            notes.add(top);
            notes.add(w);
            notes.add(h);
            notes.add(sx);
            notes.add(sy);
            notes.add(n);
            // The blur copies g's background, box and foreground, such as a scroll view's fading scroll bars, rather than drawing its RenderNode, so g drawing again (invalidated since, isDirty) must draw the blur again. A view still dirty when the blur draws, as one HWUI skipped is, never clears it, so only a change from then counts.
            notes.add(g.isDirty() ? 1 : 0);
            RectF inside = new RectF(region);
            if (m == null) {
                notes.add(0);
                inside.offset(sx - left, sy - top);
            } else {
                transform.getValues(notes.matrix);
                for (float v : notes.matrix) notes.add(v);
                fromChild.mapRect(inside, region);
                inside.offset(sx, sy);
            }
            int save = 0, body = -1, kids = 0;
            if (canvas != null) {
                save = canvas.save();
                if (m == null) canvas.translate(left, top);
                else canvas.concat(m);
                if (parent.getClipChildren()) canvas.clipRect(0, 0, w, h);
                canvas.translate(-sx, -sy);
                body = Box.begin(canvas, g);
                drawBackground(g, canvas);
                kids = canvas.save();
                Box.children(canvas, g);
                int pl = g.getPaddingLeft(), pt = g.getPaddingTop(), pr = g.getPaddingRight(), pb = g.getPaddingBottom();
                if (g.getClipToPadding() && (pl | pt | pr | pb) != 0) {
                    canvas.clipRect(sx + pl, sy + pt, sx + w - pr, sy + h - pb);
                }
                canvas.enableZ();
            }
            int[] order = childOrder(g, n);
            for (int i = 0; i < n; i++) {
                drawCulled(canvas, host, g, inner, g.getChildAt(order == null ? i : order[i]), inside, notes, drawingTime);
            }
            if (canvas != null) {
                canvas.disableZ();
                canvas.restoreToCount(kids);
                inner.superOnDrawForeground(canvas);
                Box.end(canvas, g, body);
                canvas.restoreToCount(save);
            }
        }

        /** Whether s, handed down to receiver, still maps its container's content onto receiver's as the two lie in the window now. */
        private static boolean placed(Source s, ViewGroup receiver) {
            Matrix from = contentToWindow(s.drawn.container);
            Matrix to = contentToWindow(receiver);
            Matrix toInverse = new Matrix();
            if (!to.invert(toInverse)) return false;
            from.postConcat(toInverse);
            float[] want = new float[9], have = new float[9];
            from.getValues(want);
            s.toLocal.getValues(have);
            for (int i = 0; i < 9; i++) {
                if (Math.abs(want[i] - have[i]) > 0.01f) return false;
            }
            return true;
        }

        private static Matrix contentToWindow(View view) {
            Matrix m = new Matrix();
            view.transformMatrixToGlobal(m);
            m.preTranslate(-view.getScrollX(), -view.getScrollY());
            return m;
        }

        /** The callbacks drawing child's children for a blur, or null when the view's render node changes how they show: a transparency, a layer, a filter, an elevation or an outline clip; or when it holds backdrops, whose blurs only its own drawContainer draws between its children. */
        private static Callbacks descent(Host host, View child) {
            if (!(child instanceof ViewGroup) || child.getAlpha() < 1f || child.getZ() != 0f
                    || child.getClipToOutline() || child.getLayerType() != View.LAYER_TYPE_NONE
                    || child.getAnimation() != null || Box.bleeds(child) || host.hasBackdropDescendant(child)) {
                return null;
            }
            return host.descent(child);
        }

        static int moved(ViewGroup container, State state) {
            if (state.cover == null && state.offScreen.isEmpty() && state.culls.isEmpty()) return STILL;
            int w = container.getWidth(), h = container.getHeight();
            if (!container.isShown() || w <= 0 || h <= 0) {
                state.clearCulled();
                return STILL;
            }
            View cover = state.cover;
            if (cover != null && (cover.getParent() != container || cover.getVisibility() != View.VISIBLE
                    || !hides(cover, container, w, h))) {
                state.clearCulled();
                return REDRAW_ABOVE;
            }
            if (!state.offScreen.isEmpty()) {
                if (!window(container, state)) {
                    state.clearCulled();
                    return REDRAW_ABOVE;
                }
                for (int i = 0, n = state.offScreen.size(); i < n; i++) {
                    View child = state.offScreen.get(i);
                    if (child.getParent() == container && child.getVisibility() == View.VISIBLE && !offScreen(child, state)) {
                        state.clearCulled();
                        return REDRAW_ABOVE;
                    }
                }
            }
            int stale = STILL;
            for (int i = 0, n = state.culls.size(); i < n && stale != REDRAW_ABOVE; i++) {
                stale = Math.max(stale, state.culls.get(i).stale());
            }
            if (stale != STILL) {
                state.clearCulled();
                state.alone = stale == REDRAW;
            }
            return stale;
        }

        /**
         * Puts in state.window the window's bounds in container's child
         * coordinates, through the transforms and scrolls of the container and
         * its ancestors; false when a transform there cannot be undone.
         */
        private static boolean window(ViewGroup container, State state) {
            View root = container.getRootView();
            Matrix m = state.toWindow;
            m.reset();
            root.transformMatrixToGlobal(m);
            RectF r = state.window;
            r.set(0, 0, root.getWidth(), root.getHeight());
            m.mapRect(r);
            m.reset();
            container.transformMatrixToGlobal(m);
            if (!m.invert(state.fromWindow)) return false;
            state.fromWindow.mapRect(r);
            r.offset(container.getScrollX(), container.getScrollY());
            return true;
        }

        private static boolean drawsWithinBounds(View child) {
            if (Box.bleeds(child) || child.getZ() > 0) return false;
            return !(child instanceof ViewGroup) || ((ViewGroup) child).getClipChildren() || Box.clips(child);
        }

        /** Whether child, drawing nothing outside its bounds, lies wholly outside state.window. */
        private static boolean offScreen(View child, State state) {
            if (!drawsWithinBounds(child)) return false;
            RectF b = state.childBounds;
            b.set(0, 0, child.getWidth(), child.getHeight());
            state.childMatrix.set(child.getMatrix());
            state.childMatrix.postTranslate(child.getLeft(), child.getTop());
            state.childMatrix.mapRect(b);
            RectF s = state.window;
            return b.right <= s.left || b.left >= s.right || b.bottom <= s.top || b.top >= s.bottom;
        }

        /** Whether child, untransformed and opaque, covers container's clipped viewport. */
        private static boolean hides(View child, ViewGroup container, int w, int h) {
            if (!container.getClipChildren() && !Box.clips(container)) return false;
            int sx = container.getScrollX(), sy = container.getScrollY();
            return child.getMatrix().isIdentity()
                    && child.getLeft() <= sx && child.getTop() <= sy
                    && child.getLeft() + child.getWidth() >= sx + w
                    && child.getTop() + child.getHeight() >= sy + h
                    && Box.covers(child);
        }

        private static void drawBackground(ViewGroup container, Canvas canvas) {
            Drawable bg = container.getBackground();
            if (bg == null) return;
            Rect b = bg.getBounds();
            if (b.isEmpty()) bg.setBounds(0, 0, container.getWidth(), container.getHeight());
            int sx = container.getScrollX(), sy = container.getScrollY();
            if ((sx | sy) != 0) canvas.translate(sx, sy);
            bg.draw(canvas);
            if ((sx | sy) != 0) canvas.translate(-sx, -sy);
        }

        private static void drawClippedBlur(Canvas canvas, View child, Box box,
                Matrix childToParent, Matrix parentToChild, RenderNode blurNode,
                int blurLeft, int blurTop, Path tempPath, Rect tempBounds) {
            int save = canvas.save();
            canvas.concat(childToParent);
            if (box != null) {
                tempBounds.set(0, 0, child.getWidth(), child.getHeight());
                canvas.clipPath(box.shape(tempBounds, tempPath));
            } else {
                canvas.clipRect(0, 0, child.getWidth(), child.getHeight());
            }
            // Glass has already sampled the padded backdrop in the child's own coordinates.
            if (parentToChild != null) {
                canvas.concat(parentToChild);
                canvas.translate(blurLeft, blurTop);
            }
            canvas.drawRenderNode(blurNode);
            canvas.restoreToCount(save);
        }

        /** Null when child order already matches ViewGroup's ascending Z order. */
        private static int[] childOrder(ViewGroup container, int count) {
            if (count < 2) return null;
            int at = 1;
            float prev = container.getChildAt(0).getZ();
            while (at < count) {
                float z = container.getChildAt(at).getZ();
                if (z < prev) break;
                prev = z;
                at++;
            }
            if (at == count) return null;
            int[] order = new int[count];
            for (int i = 0; i < count; i++) order[i] = i;
            // Stable insertion sort (count is small).
            for (int i = at; i < count; i++) {
                int idx = order[i];
                float z = container.getChildAt(idx).getZ();
                int j = i - 1;
                while (j >= 0 && container.getChildAt(order[j]).getZ() > z) {
                    order[j + 1] = order[j];
                    j--;
                }
                order[j + 1] = idx;
            }
            return order;
        }
    }
}
