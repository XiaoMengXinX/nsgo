package dev.oneo.nsgo;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.PorterDuff;
import android.graphics.PorterDuffXfermode;
import android.graphics.Rect;
import android.graphics.Shader;
import android.os.SystemClock;
import android.view.Gravity;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.ViewGroup;
import android.widget.FrameLayout;
import android.widget.HorizontalScrollView;
import android.widget.OverScroller;
import android.widget.ProgressBar;
import android.widget.ScrollView;

import java.io.DataInputStream;
import java.io.IOException;
import java.util.ArrayList;
import java.util.function.BiConsumer;
import java.util.function.IntConsumer;
import java.util.function.Predicate;

/**
 * Scroll views, as NSH's ScrollBox scrolls: Android's ScrollView and
 * HorizontalScrollView, whose flings glide with OverScroller's spline
 * (its friction scaled by core.ScrollBehavior's deceleration) or end at
 * the snap point ScrollPhysics.snapTarget
 * picks; drag and momentum events; the content inset as padding;
 * keyboard dismissal on drags and taps; pull to refresh with a spinner,
 * or the app's own indicator, above the content; and ZoomScroll, which a
 * zoomable view switches to: it scales the content around its top left and
 * scrolls both ways itself.
 */
final class Scrolling {
    private Scrolling() {}

    /** How far past the top a pull refreshes, and the spinner's room, in points. */
    static final float REFRESH_PULL = 64, REFRESH_SPACE = 56;
    /** Speed threshold (5x this, in points per millisecond) below which a release does not glide. */
    private static final float STOP = 0.01f;
    /** Default DecelerationRate (core.DecelerationNormal), velocity kept per millisecond. */
    private static final float NORMAL = 0.998f;
    /** Duration of animated scrolls, in milliseconds. */
    private static final long ANIMATION = 300;

    /**
     * Whether a touch that hit hitView inside root belongs to a scroll view
     * that can still scroll its content the way a drag of (dx, dy) moves it,
     * along the drag's main axis. When the scroll node itself was hit, checks
     * hitScroller unless POINTER_EVENTS_BOX_ONLY intercepts touches before it;
     * then walks hitView's ancestor chain up to root.
     */
    static boolean canScrollUnder(View root, View hitView, View hitScroller, int hitPointerEvents, float dx, float dy) {
        if (hitView == null) return false;
        boolean horizontal = Math.abs(dx) >= Math.abs(dy);
        int direction = (int) -Math.signum(horizontal ? dx : dy);
        if (direction == 0) return false;
        if (hitScroller != null && hitPointerEvents != Protocol.POINTER_EVENTS_BOX_ONLY
                && hitScroller.getVisibility() == View.VISIBLE
                && canScroll(hitScroller, horizontal, direction)) {
            return true;
        }
        for (View v = hitView; v != null && v != root; v = v.getParent() instanceof View ? (View) v.getParent() : null) {
            if (canScroll(v, horizontal, direction)) return true;
        }
        return false;
    }

    /** The driver of a scroll view a ScrollTarget moves, null for other views. */
    static Driver driver(View view) {
        return view instanceof VScroll ? ((VScroll) view).d : view instanceof HScroll ? ((HScroll) view).d : null;
    }

    private static boolean canScroll(View view, boolean horizontal, int direction) {
        return horizontal ? view.canScrollHorizontally(direction) : view.canScrollVertically(direction);
    }

    /** A scroll view's configuration (core.ScrollConfig), lengths in points. */
    static final class Config {
        boolean horizontal, hideIndicator, paging, oneStep, noScroll, noBounces, refreshable, refreshing;
        boolean noBouncesZoom, noPinchZoom, centerContent;
        float interval, rate = NORMAL;
        int alignment, dismiss, taps;
        float[] offsets = new float[0];
        float insetTop, insetRight, insetBottom, insetLeft;
        /** The part of insetTop a transparent or large system header covers. */
        float headerInset;
        float minZoom = 1, maxZoom = 1, zoom = 1;
        /** The height of the app's own refresh indicator; 0 shows the spinner. */
        float refreshIndicator;
        /** Drawn scroll edge effects for top, right, bottom, left; null entries draw nothing. */
        final Edge[] edges = new Edge[4];
        /** ScrollbarInset, in points, none below 0: how far the scroll bar keeps from each edge. */
        float barTop, barRight, barBottom, barLeft;
        /** FadingEdge lengths, in points (start: top/left, end: bottom/right). */
        float fadeStart, fadeEnd;

        boolean hasFadingEdge() {
            return fadeStart > 0f || fadeEnd > 0f;
        }

        boolean barInset() {
            return barTop != 0 || barRight != 0 || barBottom != 0 || barLeft != 0;
        }

        /** One side's drawn scroll edge effect, colors in ARGB. */
        static final class Edge {
            int effect;
            float extent;
            int tint, line;
        }

        boolean snaps() {
            return paging || interval > 0 || offsets.length > 0;
        }

        boolean zooms() {
            return maxZoom > minZoom;
        }

        /** How far past the top a released pull refreshes, in points. */
        float refreshPull() {
            return refreshIndicator > 0 ? refreshIndicator : REFRESH_PULL;
        }

        /** The room kept above the content while it refreshes, in points. */
        float refreshSpace() {
            return refreshIndicator > 0 ? refreshIndicator : REFRESH_SPACE;
        }

        /** Reads ItemScrollConfig as internal/platform/android/android.go writes it. */
        static Config read(DataInputStream in) throws IOException {
            Config c = new Config();
            int flags = in.readUnsignedByte();
            c.horizontal = Protocol.flag(flags, 0);
            c.hideIndicator = Protocol.flag(flags, 1);
            flags = in.readUnsignedByte();
            c.paging = Protocol.flag(flags, 0);
            c.oneStep = Protocol.flag(flags, 1);
            c.noScroll = Protocol.flag(flags, 2);
            c.noBounces = Protocol.flag(flags, 3);
            c.refreshable = Protocol.flag(flags, 4);
            c.refreshing = Protocol.flag(flags, 5);
            c.noBouncesZoom = Protocol.flag(flags, 6);
            c.noPinchZoom = Protocol.flag(flags, 7);
            c.centerContent = Protocol.flag(in.readUnsignedByte(), 0);
            c.interval = in.readFloat();
            c.alignment = in.readUnsignedByte();
            c.offsets = new float[in.readInt()];
            for (int i = 0; i < c.offsets.length; i++) c.offsets[i] = in.readFloat();
            java.util.Arrays.sort(c.offsets);
            c.rate = in.readFloat();
            c.insetTop = in.readFloat();
            c.insetRight = in.readFloat();
            c.insetBottom = in.readFloat();
            c.insetLeft = in.readFloat();
            c.dismiss = in.readUnsignedByte();
            c.taps = in.readUnsignedByte();
            c.minZoom = in.readFloat();
            c.maxZoom = in.readFloat();
            c.zoom = in.readFloat();
            c.refreshIndicator = in.readFloat();
            c.headerInset = in.readFloat();
            for (int i = 0; i < 4; i++) {
                int effect = in.readUnsignedByte();
                if (effect != 0) {
                    Edge e = new Edge();
                    e.effect = effect;
                    e.extent = in.readFloat();
                    int tint = in.readInt();
                    e.tint = (tint >>> 8) | (tint << 24);
                    int line = in.readInt();
                    e.line = (line >>> 8) | (line << 24);
                    c.edges[i] = e;
                }
            }
            c.barTop = in.readFloat();
            c.barRight = in.readFloat();
            c.barBottom = in.readFloat();
            c.barLeft = in.readFloat();
            c.fadeStart = in.readFloat();
            c.fadeEnd = in.readFloat();
            return c;
        }
    }

    /**
     * Draws a scroll view's children wrapped in a viewport-sized saveLayer with
     * DST_OUT linear gradients for {@link FadingEdges} when active. Built-in
     * pinned scroll bars are lifted to the outer {@link ScrollEdges} frame and
     * Android's native indicators draw in {@code onDrawForeground}, so neither
     * is faded.
     */
    static final class FadingDrawer {
        private final float[] edges = new float[4];
        private final Paint paint = new Paint();

        FadingDrawer() {
            paint.setXfermode(new PorterDuffXfermode(PorterDuff.Mode.DST_OUT));
        }

        void draw(Canvas canvas, ViewGroup view, boolean horizontal, Config config, float density, float totalPx, float offsetPx, Runnable drawChildren) {
            if (!config.hasFadingEdge()) {
                drawChildren.run();
                return;
            }
            int w = view.getWidth(), h = view.getHeight();
            float viewport = horizontal ? w : h;
            if (viewport <= 0f) {
                drawChildren.run();
                return;
            }
            FadingEdges.edges(config.fadeStart * density, config.fadeEnd * density, viewport, totalPx, offsetPx, edges);
            boolean hasStart = FadingEdges.visible(edges, FadingEdges.START_LENGTH);
            boolean hasEnd = FadingEdges.visible(edges, FadingEdges.END_LENGTH);
            if (!hasStart && !hasEnd) {
                drawChildren.run();
                return;
            }
            float sx = view.getScrollX(), sy = view.getScrollY();
            int save = canvas.saveLayer(sx, sy, sx + w, sy + h, null);
            drawChildren.run();
            if (hasStart) {
                float len = edges[FadingEdges.START_LENGTH];
                int alpha = Math.round(edges[FadingEdges.START_STRENGTH] * 255f) << 24;
                if (horizontal) {
                    paint.setShader(new LinearGradient(sx, 0, sx + len, 0, alpha, 0, Shader.TileMode.CLAMP));
                    canvas.drawRect(sx, sy, sx + len, sy + h, paint);
                } else {
                    paint.setShader(new LinearGradient(0, sy, 0, sy + len, alpha, 0, Shader.TileMode.CLAMP));
                    canvas.drawRect(sx, sy, sx + w, sy + len, paint);
                }
            }
            if (hasEnd) {
                float len = edges[FadingEdges.END_LENGTH];
                int alpha = Math.round(edges[FadingEdges.END_STRENGTH] * 255f) << 24;
                if (horizontal) {
                    float from = sx + w - len;
                    paint.setShader(new LinearGradient(from, 0, sx + w, 0, 0, alpha, Shader.TileMode.CLAMP));
                    canvas.drawRect(from, sy, sx + w, sy + h, paint);
                } else {
                    float from = sy + h - len;
                    paint.setShader(new LinearGradient(0, from, 0, sy + h, 0, alpha, Shader.TileMode.CLAMP));
                    canvas.drawRect(sx, from, sx + w, sy + h, paint);
                }
            }
            paint.setShader(null);
            canvas.restoreToCount(save);
        }
    }

    /** How long (ms) an eased move of distance starting at velocity takes, as NSH's snap_duration. */
    static long snapDuration(float distance, float velocity) {
        if (Math.abs(distance) < 0.5f) return 0;
        if (velocity * distance > 0) return (long) Math.min(Math.max(3 * Math.abs(distance) / Math.abs(velocity), 180), 600);
        return ANIMATION;
    }

    /** The rubber band of iOS: how far content pulled over points past an edge of a dim-point viewport moves. */
    static float rubber(float over, float dim) {
        dim = Math.max(dim, 1);
        return (1 - 1 / (over * 0.55f / dim + 1)) * dim;
    }

    /** What a scroll view asks of its runtime. */
    interface Host {
        /** Reports kind with the offset (points, UIKit's contentOffset) and zoom, if the node listens. */
        void scrollEvent(int kind, float x, float y, float zoom);

        /** The offset moved: values bound to it follow, and EventScroll goes out. */
        void scrolled(float x, float y, float zoom);

        /** Takes keyboard focus away, hiding the keyboard; false when nothing had it. */
        boolean dismissKeyboard();

        /** Whether a tap at the raw screen point lands on a text field. */
        boolean onInput(float rawX, float rawY);

        /** Whether a tap at the raw screen point lands on a view that takes presses. */
        boolean handlesTap(float rawX, float rawY);

        /** The scroll view's zoom scale changed; texts and canvases inside may need sharper pixels. */
        default void zoomChanged(float zoom) {}

        /** The vertical viewport height the current layout is moving toward, in pixels. */
        default int scrollTargetHeight() { return Integer.MAX_VALUE; }

        /** Credits completed scroll commands before reporting their new offset. */
        default void scrollApplied(int count) {}

        /** Whether PointerEventsBoxNone disables the scroll view itself while keeping children interactive. */
        default boolean boxNone() { return false; }

        /** Reports a touch the scroll view itself took (not a child inside) for press forwarding (#6129). */
        default void scrollTouch(MotionEvent e, boolean scrolled) {}
    }

    /** A tap while the keyboard shows dismisses it, as KeyboardShouldPersistTaps says. */
    private static void tapped(Config config, Host host, MotionEvent e) {
        float x = e.getRawX(), y = e.getRawY();
        if (config.taps == 1 || host.onInput(x, y)) return; // always
        if (config.taps == 2 && host.handlesTap(x, y)) return; // handled
        host.dismissKeyboard();
    }

    /** A scroll view of the runtime: VScroll, HScroll or ZoomScroll. */
    interface Scroller {
        void configure(Config c);

        /** Scrolls to the offset in points (UIKit's contentOffset), clamped. */
        void scrollToPoints(float x, float y, boolean animated);

        /**
         * Moves the offset by points, carrying a glide or snap in flight
         * along: the core keeps the visible content in place as rows above
         * it change size.
         */
        void scrollByPoints(float dx, float dy);

        float offsetX();

        float offsetY();

        /** How far the view is pulled past its top, its refresh room included, in points. */
        float pulled();

        /** Releases any sibling overlay views attached to the outer frame before replacing the scroller. */
        default void detach() {}

        /** Sets the backdrop source the scroll view's frame passes down while it draws, null for none, and pass, which hands its content the source forwarded through the scroll offset, or null. */
        void setInheritedBackdrop(Object source, BiConsumer<View, Object> pass);

        /** Whether the view draws only its children and foreground, so a blur may draw it child by child: not while it rests at one of its ends, where a drag may stretch its render node. */
        default boolean drawsPlainly() {
            return false;
        }

        /** Draws child as the view's dispatchDraw does. */
        default boolean drawChildPlainly(Canvas canvas, View child, long drawingTime) {
            return false;
        }
    }

    /** The backdrop source a scroll view's frame passes down while it draws, from Android 12. */
    static final class InheritedBackdrop {
        private Object source;
        private BiConsumer<View, Object> pass;

        void set(Object source, BiConsumer<View, Object> pass) {
            this.source = source;
            this.pass = pass;
        }

        /** Runs dispatch, the scroller's own child drawing, with the source passed to its content. */
        void dispatch(ViewGroup scroller, Runnable dispatch) {
            if (source == null || pass == null || scroller.getChildCount() == 0) {
                dispatch.run();
                return;
            }
            View child = scroller.getChildAt(0);
            pass.accept(child, source);
            try {
                dispatch.run();
            } finally {
                pass.accept(child, null);
            }
        }
    }

    /**
     * What VScroll and HScroll share: the drag and its events, the glide
     * or snap after a fling, the pull to refresh and the keyboard.
     */
    static final class Driver {
        final FrameLayout view;
        final boolean horizontal;
        final Host host;
        final float density;
        final View content;
        final ViewGroup frame;
        /** The platform scroll view's own onTouchEvent, which throws when a finger it did not hear land lifts. */
        private final Predicate<MotionEvent> platform;
        /** The platform scroll view's own fling. */
        private final IntConsumer platformFling;
        /** Whether the platform's fling runs, from an edge, for its edge effect. */
        boolean absorbing;
        Config config = new Config();
        private final int slop;
        private final OverScroller flinger;
        // The touch: where it went down, and whether it dragged.
        private float downX, downY, lastY;
        private int pointer;
        private boolean touching, dragging, flung, fromChild;
        /** Whether the touch stopped a glide, a snap or an eased move, and did not drag since. */
        private boolean braked;
        /** Whether this scroll view itself (not a child inside) took ACTION_DOWN for press forwarding. */
        boolean ownDown;
        // One touch moves the view at a time: the down time of the one that has it (NONE: none has), and the view that leads it, whose ScrollTarget this is, or null for fingers on the view itself.
        private static final long NONE = -1;
        private long touch = NONE;
        private View leader;
        /** Whether NoScroll or PointerEventsBoxNone kept an event of the touch from the view. */
        private boolean skipping;
        // The glide or eased move running, with its momentum events.
        private Runnable motion;
        private boolean momentum;
        // What ItemScrollBy moved the motion running by, in pixels.
        private int carry;
        private int resizeTarget, resizeCommands;
        // The pull to refresh, in pixels, and its spinner.
        private float pull, pullTarget;
        /** The finger's place from which it pulls: where the content came to its top. */
        private float pullY;
        /** The refresh room, in pixels, that the scroll range has below the content, which the pull moves down by it. */
        private int room;
        /** Whether the content closing a pull the user let go is a scroll that has yet to end. */
        private boolean ending;
        private boolean pulling, refreshing;
        boolean suppressPull;
        private boolean suppressOverScroll;
        private ProgressBar spinner;
        private final View.OnLayoutChangeListener layoutListener;

        Driver(FrameLayout view, boolean horizontal, Host host, float density, View content, ViewGroup frame, Predicate<MotionEvent> platform, IntConsumer platformFling) {
            this.view = view;
            this.platform = platform;
            this.platformFling = platformFling;
            this.horizontal = horizontal;
            this.host = host;
            this.density = density;
            this.content = content;
            this.frame = frame;
            slop = ViewConfiguration.get(view.getContext()).getScaledTouchSlop();
            flinger = new OverScroller(view.getContext());
            layoutListener = (v, l, t, r, b, ol, ot, or, ob) -> followResize();
            view.addOnLayoutChangeListener(layoutListener);
            content.addOnLayoutChangeListener(layoutListener);
        }

        int pos() {
            return horizontal ? view.getScrollX() : view.getScrollY();
        }

        /** The offset's range in pixels: the content and its padding (the inset) less the viewport. */
        int range() {
            if (horizontal) return Math.max(content.getWidth() + view.getPaddingLeft() + view.getPaddingRight() - view.getWidth(), 0);
            return Math.max(content.getHeight() + view.getPaddingTop() + view.getPaddingBottom() - view.getHeight(), 0);
        }

        /** Where offset 0 is in the range, in pixels: below the leading inset and what the pull keeps above the content. */
        private float lead() {
            return horizontal ? config.insetLeft * density : config.insetTop * density + pull;
        }

        float offsetX() {
            return view.getScrollX() / density - config.insetLeft;
        }

        float offsetY() {
            return (view.getScrollY() - pull) / density - config.insetTop;
        }

        float pulled() {
            return horizontal ? 0 : Math.max(pull - view.getScrollY(), 0) / density;
        }

        /** What the keyboard covers of the view, added to its bottom inset, in pixels. */
        private int keyboardPad;

        void configure(Config c) {
            config = c;
            pad();
            view.setClipToPadding(false);
            updateOverScrollMode();
            view.setVerticalScrollBarEnabled(!c.hideIndicator && !horizontal);
            view.setHorizontalScrollBarEnabled(!c.hideIndicator && horizontal);
            setRefreshing(c.refreshing && !horizontal);
            placeSpinner();
        }

        void detach() {
            view.removeOnLayoutChangeListener(layoutListener);
            content.removeOnLayoutChangeListener(layoutListener);
            showSpinner(false);
        }

        /**
         * Moves the platform's scroll bar from the track its paddings leave (the content inset and the keyboard's
         * room) to the one ScrollbarInset leaves below the system header, by mapping the canvas along the bar's
         * axis and shifting it across, so the bar keeps the platform's look. Returns the save count to restore after
         * drawing the bars, or -1 when the tracks are the same. The mapping scales the thumb's ends too; the inset is
         * small next to the track.
         */
        int insetBars(Canvas canvas) {
            Config c = config;
            if (!c.barInset() && room == 0) return -1;
            // The system header covers its part of the content inset still.
            int barTop = Math.round((c.barTop + c.headerInset) * density), barRight = Math.round(c.barRight * density);
            int barBottom = Math.round(c.barBottom * density), barLeft = Math.round(c.barLeft * density);
            int padStart = horizontal ? view.getPaddingLeft() : view.getPaddingTop();
            int padEnd = horizontal ? view.getPaddingRight() : view.getPaddingBottom();
            int start = horizontal ? barLeft : barTop;
            int end = horizontal ? barRight : barBottom + keyboardPad;
            // How far to move the bar across, towards the content: the horizontal bar sits at the bottom, the
            // vertical one on the side the platform puts it (the left in a right-to-left layout).
            int shift;
            if (!c.barInset()) {
                // Only the refresh room is no part of the platform's track.
                start = padStart;
                end = padEnd - room;
                shift = 0;
            } else if (horizontal) {
                shift = view.getPaddingBottom() - (barBottom + keyboardPad);
            } else if (barOnLeft(view)) {
                shift = barLeft - view.getPaddingLeft();
            } else {
                shift = view.getPaddingRight() - barRight;
            }
            if (padStart == start && padEnd == end && shift == 0) return -1;
            int length = horizontal ? view.getWidth() : view.getHeight();
            float from = length - padStart - padEnd, to = length - start - end;
            int save = canvas.save();
            if (from <= 0 || to <= 0) {
                canvas.clipRect(0, 0, 0, 0); // no room for it between the insets
                return save;
            }
            float k = to / from;
            if (horizontal) {
                int x = view.getScrollX();
                canvas.translate(x + start, shift);
                canvas.scale(k, 1);
                canvas.translate(-(x + padStart), 0);
            } else {
                int y = view.getScrollY();
                canvas.translate(shift, y + start);
                canvas.scale(1, k);
                canvas.translate(0, -(y + padStart));
            }
            return save;
        }

        /** Whether the platform draws v's vertical scroll bar on its left, as it does by default when RTL. */
        private static boolean barOnLeft(View v) {
            int position = v.getVerticalScrollbarPosition();
            if (position == View.SCROLLBAR_POSITION_DEFAULT) return v.getLayoutDirection() == View.LAYOUT_DIRECTION_RTL;
            return position == View.SCROLLBAR_POSITION_LEFT;
        }

        private void pad() {
            Config c = config;
            view.setPadding(Math.round(c.insetLeft * density), Math.round(c.insetTop * density),
                    Math.round(c.insetRight * density), Math.round(c.insetBottom * density) + keyboardPad + room);
        }

        /**
         * Keeps field clear of the keyboard whose top is at keyboardTop in
         * the window: what it covers of the view adds to the bottom inset,
         * and the view scrolls the field above it. A null field gives the
         * inset back.
         */
        void keepClear(View field, int keyboardTop) {
            int[] at = new int[2];
            int covered = 0;
            if (field != null) {
                view.getLocationInWindow(at);
                covered = Math.max(0, at[1] + view.getHeight() - keyboardTop);
            }
            if (covered != keyboardPad) {
                keyboardPad = covered;
                pad();
            }
            if (field == null || horizontal) return;
            field.getLocationInWindow(at);
            int margin = Math.round(8 * density);
            int over = at[1] + field.getHeight() + margin - keyboardTop;
            if (over > 0) {
                stop();
                // The new inset takes a layout pass to widen the range.
                view.post(() -> ease(Math.min(pos() + over, range()), ANIMATION, false));
            }
        }

        void scrollTo(float x, float y, boolean animated) {
            stop();
            int target = Math.max(0, Math.round((horizontal ? x : y) * density + lead()));
            int end = range();
            if (!animated && target > end && shrinking()) {
                // The core uses the final layout, but Android clamps against the
                // frame currently on screen. Finish the command as the range grows.
                resizeTarget = target;
                resizeCommands = 1;
                move(end);
                return;
            }
            host.scrollApplied(1);
            target = Math.min(target, end);
            if (animated) ease(target, ANIMATION, false);
            else {
                int before = pos();
                move(target);
                if (pos() != before) event(Protocol.EVENT_SCROLL_END);
            }
        }

        private boolean shrinking() {
            return !horizontal && view.getHeight() > host.scrollTargetHeight();
        }

        private void followResize() {
            if (resizeCommands == 0) return;
            int target = Math.min(resizeTarget, range());
            boolean finished = target == resizeTarget || !shrinking();
            if (finished) finishResize();
            if (pos() != target) {
                move(target);
                if (finished) event(Protocol.EVENT_SCROLL_END);
            } else if (finished) host.scrolled(offsetX(), offsetY(), 1);
        }

        private void finishResize() {
            host.scrollApplied(resizeCommands);
            resizeCommands = 0;
        }

        void move(int px) {
            if (horizontal) view.scrollTo(px, 0);
            else view.scrollTo(0, px);
        }

        /** ItemScrollBy: a motion in flight carries the shift along; a drag goes on from where it is. */
        void scrollBy(float dx, float dy) {
            int d = Math.round((horizontal ? dx : dy) * density);
            if (resizeCommands != 0) {
                resizeTarget = Math.max(0, resizeTarget + d);
                resizeCommands++;
                followResize();
                return;
            }
            host.scrollApplied(1);
            if (d == 0) return;
            if (motion != null) carry += d;
            move(pos() + d);
        }

        /** Moves the view as the pull takes or gives room above the content, which stays where it is; a motion in flight or a command goes along. */
        private void shift(int d) {
            if (d == 0) return;
            if (resizeCommands != 0) resizeTarget = Math.max(0, resizeTarget + d);
            if (motion != null) carry += d;
            move(pos() + d);
        }

        void event(int kind) {
            host.scrollEvent(kind, offsetX(), offsetY(), 1);
        }

        /** Stops a glide or an eased move, which ends its momentum. */
        void stop() {
            if (resizeCommands != 0) {
                finishResize();
                // A tap can cancel the command without moving the view again.
                host.scrolled(offsetX(), offsetY(), 1);
            }
            flinger.forceFinished(true);
            if (motion != null) {
                view.removeCallbacks(motion);
                motion = null;
            }
            if (momentum) {
                momentum = false;
                event(Protocol.EVENT_MOMENTUM_END);
            }
        }

        /** Whether a glide or an eased move is running, which a finger landing brakes. */
        boolean moving() {
            return motion != null || momentum;
        }

        /**
         * Gives the view to the touch e is of, led by from, or by fingers on the view when null. Those take it from a
         * view that leads, whose drag then moves nothing more; a view leads only while nothing else on screen has it.
         */
        boolean take(MotionEvent e, View from) {
            if (from != null && touch == e.getDownTime()) return false;
            // A touch whose end never reached the view, or that another view leads, is over.
            if (touch != NONE) cancel(e);
            touch = e.getDownTime();
            leader = from;
            return true;
        }

        boolean leads(View from) {
            return leader == from;
        }

        void release() {
            touch = NONE;
            leader = null;
        }

        /** Whether the view leaves the touch alone: from when NoScroll or PointerEventsBoxNone is set, which ends a drag, until the next touch. */
        boolean skips(MotionEvent e) {
            boolean down = e.getActionMasked() == MotionEvent.ACTION_DOWN;
            if (down) skipping = false;
            if ((config.noScroll || host.boxNone()) && !skipping) {
                skipping = true;
                if (!down) cancel(e);
            }
            return skipping;
        }

        /** Follows an event of the view's touch, which the platform's scroll view hears unless the pull to refresh takes it. */
        boolean follow(MotionEvent e) {
            if (before(e)) {
                // The pull keeps the lift, and a drag the platform's view took part in would go on into the next touch.
                if (e.getActionMasked() != MotionEvent.ACTION_MOVE) send(e, MotionEvent.ACTION_CANCEL, platform);
                return true;
            }
            // ScrollView resets its last Y on either pointer change, even during a pull.
            boolean handled = pulling ? platformAtTop(e) : platform.test(e);
            after(e);
            return handled;
        }

        /** Has the platform's scroll view hear the fingers of e, a touch it did not follow so far, as if they just landed. */
        void land(MotionEvent e) {
            send(e, MotionEvent.ACTION_DOWN, platform);
        }

        /** Ends the touch the view follows. */
        private void cancel(MotionEvent e) {
            send(e, MotionEvent.ACTION_CANCEL, this::follow);
        }

        private static void send(MotionEvent e, int action, Predicate<MotionEvent> to) {
            MotionEvent as = MotionEvent.obtain(e);
            as.setAction(action);
            to.test(as);
            as.recycle();
        }

        private boolean platformAtTop(MotionEvent e) {
            MotionEvent top = MotionEvent.obtainNoHistory(e);
            top.offsetLocation(0, pullY - lastY);
            boolean handled = platform.test(top);
            top.recycle();
            return handled;
        }

        private void trackPointer(MotionEvent e, int i) {
            pointer = e.getPointerId(i);
            float y = e.getY(i);
            if (pulling) pullY += y - lastY;
            else {
                downX = e.getX(i);
                downY = y;
                pullY = y + (dragging ? 0 : slop);
            }
            lastY = y;
        }

        private void pointerUp(MotionEvent e, boolean intercepting) {
            int up = e.getActionIndex();
            // While a child owns the touch, ScrollView only follows a lift of the active finger.
            if (e.getPointerId(up) == pointer) trackPointer(e, up == 0 ? 1 : 0);
            else if (!intercepting) trackPointer(e, e.findPointerIndex(pointer));
        }

        /** Whether the view takes the touch: a vertical refreshable view pulled down at its top. */
        boolean intercept(MotionEvent e) {
            if (e.getActionMasked() == MotionEvent.ACTION_POINTER_UP) pointerUp(e, true);
            if (e.getActionMasked() != MotionEvent.ACTION_MOVE) return false;
            int i = e.findPointerIndex(pointer);
            if (i < 0) return false;
            fromChild = true;
            lastY = e.getY(i);
            return pullable() && view.getScrollY() <= 0 && lastY - downY > slop
                    && Math.abs(lastY - downY) > Math.abs(e.getX(i) - downX);
        }

        void setSuppressOverScroll(boolean on) {
            if (suppressOverScroll == on) return;
            suppressOverScroll = on;
            updateOverScrollMode();
        }

        private void updateOverScrollMode() {
            view.setOverScrollMode(config.noBounces || suppressOverScroll
                    ? View.OVER_SCROLL_NEVER : View.OVER_SCROLL_IF_CONTENT_SCROLLS);
        }

        private boolean pullable() {
            return !horizontal && config.refreshable && !refreshing && !config.noScroll && !suppressPull;
        }

        /**
         * Follows the view's touches before ScrollView sees them; true
         * when the pull to refresh takes this one.
         */
        boolean before(MotionEvent e) {
            switch (e.getActionMasked()) {
                case MotionEvent.ACTION_DOWN:
                    braked = moving();
                    absorbing = false; // the platform ends its fling too
                    stop();
                    touching = true;
                    dragging = flung = fromChild = false;
                    trackPointer(e, 0);
                    return false;
                case MotionEvent.ACTION_POINTER_DOWN:
                    trackPointer(e, e.getActionIndex());
                    return false;
                case MotionEvent.ACTION_POINTER_UP:
                    pointerUp(e, false);
                    return false;
                case MotionEvent.ACTION_MOVE: {
                    int i = e.findPointerIndex(pointer);
                    if (i < 0) return false;
                    float y = e.getY(i), dy = y - lastY;
                    // ScrollView takes slop only on a drag it starts. An intercepted drag starts at the intercepting move.
                    if (view.getScrollY() > 0) pullY = (dragging || fromChild ? lastY : downY + slop) + view.getScrollY();
                    lastY = y;
                    if (pulling || pullable() && dy > 0 && y > pullY) {
                        if (!pulling) {
                            // Give ScrollView only the part of this move up to the top. It measures the
                            // first move back from the last Y it saw, and stretches for any excess.
                            if (view.getScrollY() > 0) {
                                platformAtTop(e);
                                if (view.getScrollY() > 0) return false; // a nested parent took some of the move
                            }
                            pulling = true;
                            content.animate().cancel();
                            if (!dragging) dragStart();
                        }
                        pull = Math.max(rubber(Math.max(y - pullY, 0) / density, view.getHeight() / density) * density, 0);
                        content.setTranslationY(pull);
                        showSpinner(pull > 0);
                        host.scrolled(offsetX(), offsetY(), 1);
                        if (pull <= 0 && dy < 0) pulling = false; // back to scrolling
                        return pulling;
                    }
                    return false;
                }
                case MotionEvent.ACTION_UP:
                case MotionEvent.ACTION_CANCEL:
                    if (!pulling) return false;
                    pulling = touching = false;
                    dragging = false;
                    event(Protocol.EVENT_SCROLL_DRAG_END);
                    ending = true;
                    if (pull >= config.refreshPull() * density && e.getActionMasked() == MotionEvent.ACTION_UP) {
                        // Shown right away; the next config says whether the app keeps it.
                        event(Protocol.EVENT_REFRESH);
                        refreshing = false;
                        setRefreshing(true);
                    } else {
                        settlePull(0);
                    }
                    return true;
            }
            return false;
        }

        /** Follows the view's touches after ScrollView handled them. */
        void after(MotionEvent e) {
            switch (e.getActionMasked()) {
                case MotionEvent.ACTION_MOVE:
                    if (!dragging && touching) {
                        int i = e.findPointerIndex(pointer);
                        if (i >= 0 && Math.hypot(e.getX(i) - downX, e.getY(i) - downY) > slop) dragStart();
                    }
                    break;
                case MotionEvent.ACTION_UP:
                case MotionEvent.ACTION_CANCEL:
                    boolean tap = touching && !dragging && !flung && e.getActionMasked() == MotionEvent.ACTION_UP;
                    touching = false;
                    if (braked && config.snaps()) {
                        // Let go where the touch stopped it, it goes on to a snap point.
                        settle(0);
                        if (!momentum) event(Protocol.EVENT_SCROLL_END);
                    }
                    braked = false;
                    if (dragging) {
                        dragging = false;
                        if (!flung) {
                            event(Protocol.EVENT_SCROLL_DRAG_END);
                            settle(0);
                            if (!momentum) event(Protocol.EVENT_SCROLL_END);
                        }
                    }
                    if (tap) tapped(config, host, e);
                    break;
            }
        }

        private void dragStart() {
            dragging = true;
            braked = ending = false;
            event(Protocol.EVENT_SCROLL_DRAG_START);
            if (config.dismiss != 0) host.dismissKeyboard();
        }

        /** ScrollView flings at velocity, in pixels per second as the offset grows. */
        void fling(int velocity) {
            flung = true;
            if (dragging) {
                dragging = false;
                event(Protocol.EVENT_SCROLL_DRAG_END);
            }
            settle(velocity / 1000f / density);
            if (!momentum) event(Protocol.EVENT_SCROLL_END);
        }

        /** The user let go at v points per millisecond: a snap, a glide or nothing. */
        void settle(float v) {
            float pos = pos() / density;
            float max = range() / density;
            if (config.snaps()) {
                float lead = lead() / density;
                float viewport = (horizontal ? view.getWidth() : view.getHeight()) / density;
                float length = max + viewport - lead; // the content and its trailing inset
                float to = ScrollPhysics.snapTarget(config.interval, config.alignment, config.offsets, config.paging, config.oneStep,
                        pos - lead, ScrollPhysics.projected(pos, v, config.rate) - lead, v, viewport, length);
                if (!Float.isNaN(to)) {
                    int target = Math.min(Math.max(Math.round((to + lead) * density), 0), range());
                    long duration = snapDuration(target / density - pos, v);
                    if (duration > 0) {
                        momentum = true;
                        event(Protocol.EVENT_MOMENTUM_START);
                        ease(target, duration, true);
                    }
                    return;
                }
            }
            if (Math.abs(v) > STOP * 5 && (v > 0 && pos < max || v < 0 && pos > 0)) glide(v);
        }

        private void glide(float velocity) {
            momentum = true;
            event(Protocol.EVENT_MOMENTUM_START);
            carry = 0;
            float friction = ViewConfiguration.getScrollFriction();
            if (config.rate > 0f && config.rate < 1f && config.rate != NORMAL) {
                friction *= (float) Math.pow(Math.log(config.rate) / Math.log(NORMAL), 1.358);
            }
            flinger.setFriction(friction);
            flinger.forceFinished(true);
            final int start = pos();
            final int vpx = Math.round(velocity * density * 1000f);
            flinger.fling(0, 0, 0, vpx, 0, 0, Integer.MIN_VALUE, Integer.MAX_VALUE);
            motion = new Runnable() {
                @Override
                public void run() {
                    if (motion != this) return;
                    boolean active = flinger.computeScrollOffset();
                    int max = range();
                    int to = start + flinger.getCurrY() + carry, at = Math.min(Math.max(to, 0), max);
                    move(at);
                    if (to != at) absorb(vpx > 0 ? flinger.getCurrVelocity() : -flinger.getCurrVelocity());
                    boolean done = !active || flinger.isFinished() || (vpx > 0 ? at >= max : at <= 0);
                    if (done) {
                        flinger.forceFinished(true);
                        finish();
                    } else {
                        view.postOnAnimation(this);
                    }
                }
            };
            view.postOnAnimation(motion);
        }

        /**
         * Hands what a glide that met the edge has left, in pixels per second, to the platform's edge effect, which
         * only the platform's own fling reaches: one from the edge tells it as it computes its first frame past it.
         */
        private void absorb(float velocity) {
            if (view.getOverScrollMode() == View.OVER_SCROLL_NEVER) return;
            absorbing = true;
            platformFling.accept(Math.round(velocity));
        }

        private void ease(int target, long duration, boolean isMomentum) {
            final int from = pos();
            final long start = SystemClock.uptimeMillis();
            carry = 0;
            motion = new Runnable() {
                @Override
                public void run() {
                    if (motion != this) return;
                    float t = Math.min((SystemClock.uptimeMillis() - start) / (float) duration, 1);
                    float k = 1 - (1 - t) * (1 - t) * (1 - t);
                    move(Math.round(from + carry + (target - from) * k));
                    if (t >= 1) finish();
                    else view.postOnAnimation(this);
                }
            };
            view.postOnAnimation(motion);
        }

        /** A glide, a snap or an eased scroll ran to its end: the view is at rest. */
        private void finish() {
            motion = null;
            if (momentum) {
                momentum = false;
                event(Protocol.EVENT_MOMENTUM_END);
            }
            event(Protocol.EVENT_SCROLL_END);
        }

        /** Shows the spinner, or the app's indicator, and its room above the content, or takes them away. */
        void setRefreshing(boolean on) {
            int space = Math.round(config.refreshSpace() * density);
            if (on == refreshing && !(on && !pulling && pullTarget != space)) return;
            refreshing = on;
            if (pulling) return;
            settlePull(on ? space : 0);
        }

        /** Leaves to pixels above the content. It slides there when that shows; further down, where the room is out of sight, it stays. */
        private void settlePull(int to) {
            pullTarget = to;
            content.animate().cancel();
            if (room != to) {
                room = to;
                pad();
            }
            // The part of the change scrolled out of sight.
            int change = to > pull ? pos() > 0 ? Math.round(to - pull) : 0 : -Math.min(pos(), (int) (pull - to));
            if (change != 0) {
                pull += change;
                content.setTranslationY(pull);
                shift(change);
            }
            showSpinner(to > 0 || pull > 0);
            content.animate().translationY(to).setDuration(ANIMATION).setUpdateListener(a -> {
                pull = content.getTranslationY();
                host.scrolled(offsetX(), offsetY(), 1);
            }).withEndAction(() -> {
                pull = to;
                if (to == 0) showSpinner(false);
                host.scrolled(offsetX(), offsetY(), 1);
                if (ending) {
                    ending = false;
                    event(Protocol.EVENT_SCROLL_END);
                }
            }).start();
        }

        private int spinnerTop(int side) {
            return Math.round((config.refreshSpace() * density - side) / 2 + config.insetTop * density);
        }

        /** Keeps a spinner in the middle of its room as the top inset changes and the room scrolls. */
        void placeSpinner() {
            if (spinner == null) return;
            spinner.setTranslationY(-pos());
            FrameLayout.LayoutParams lp = (FrameLayout.LayoutParams) spinner.getLayoutParams();
            int top = spinnerTop(lp.height);
            // Nothing else clips it at the view's top, which it scrolls past.
            int cut = Math.min(pos() - top, lp.height);
            spinner.setClipBounds(cut > 0 ? new Rect(0, cut, lp.width, lp.height) : null);
            if (top == lp.topMargin) return;
            lp.topMargin = top;
            spinner.setLayoutParams(lp);
        }

        private void showSpinner(boolean on) {
            on = on && config.refreshIndicator <= 0;
            if (on && spinner == null) {
                spinner = new ProgressBar(view.getContext());
                spinner.setIndeterminate(true);
                int side = Math.round(28 * density);
                FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(side, side, Gravity.TOP | Gravity.CENTER_HORIZONTAL);
                lp.topMargin = spinnerTop(side);
                frame.addView(spinner, lp);
                placeSpinner();
            } else if (!on && spinner != null) {
                frame.removeView(spinner);
                spinner = null;
            }
        }
    }

    /** A vertical scroll view. */
    static final class VScroll extends ScrollView implements Scroller {
        final Driver d;
        /** True only while ScrollView itself is calling requestDisallowInterceptTouchEvent during interception or touch handling. */
        boolean claimingDisallow;
        private final InheritedBackdrop backdrop = new InheritedBackdrop();
        private final FadingDrawer fader = new FadingDrawer();

        VScroll(Context context, Host host, float density, View content, ViewGroup frame) {
            super(context);
            d = new Driver(this, false, host, density, content, frame, this::superTouch, v -> super.fling(v));
        }

        private boolean superTouch(MotionEvent e) {
            boolean prev = claimingDisallow;
            claimingDisallow = true;
            try {
                return super.onTouchEvent(e);
            } finally {
                claimingDisallow = prev;
            }
        }

        @Override
        public void requestDisallowInterceptTouchEvent(boolean disallow) {
            boolean prev = claimingDisallow;
            claimingDisallow = false;
            try {
                super.requestDisallowInterceptTouchEvent(disallow);
            } finally {
                claimingDisallow = prev;
            }
        }

        @Override
        public void setInheritedBackdrop(Object source, BiConsumer<View, Object> pass) {
            backdrop.set(source, pass);
        }

        @Override
        protected void dispatchDraw(Canvas canvas) {
            backdrop.dispatch(this, () -> {
                float total = d.content.getHeight() + getPaddingTop() + getPaddingBottom();
                fader.draw(canvas, this, false, d.config, d.density, total - d.room, Math.max(getScrollY() - d.pull, 0), () -> super.dispatchDraw(canvas));
            });
        }

        @Override
        public void onDrawForeground(Canvas canvas) {
            int save = d.insetBars(canvas);
            super.onDrawForeground(canvas);
            if (save >= 0) canvas.restoreToCount(save);
        }

        @Override
        public boolean drawsPlainly() {
            boolean back = super.canScrollVertically(-1), forth = super.canScrollVertically(1);
            return back == forth || d.config.noScroll || getOverScrollMode() == OVER_SCROLL_NEVER;
        }

        @Override
        public boolean drawChildPlainly(Canvas canvas, View child, long drawingTime) {
            return drawChild(canvas, child, drawingTime);
        }

        @Override
        protected void onScrollChanged(int l, int t, int oldl, int oldt) {
            super.onScrollChanged(l, t, oldl, oldt);
            if (d != null) d.placeSpinner();
        }

        @Override
        public boolean dispatchTouchEvent(MotionEvent e) {
            int action = e.getActionMasked();
            boolean gliding = false;
            // A consuming child can keep DOWN out of onTouchEvent, so stop our own glide and remember the drag's origin before dispatching it. A touch that brakes a glide or an eased move is the view's, as on platform lists: the child under the finger never sees it, so lifting presses nothing and moving drags the view. ScrollView's own onTouchEvent takes that DOWN, as before() has followed it already; with no touch target, ViewGroup hands the view the rest of the touch. A view that does not scroll leaves the touch alone, as its onTouchEvent does.
            if (action == MotionEvent.ACTION_DOWN) {
                d.ownDown = false;
                d.take(e, null);
                if (!d.skips(e)) {
                    gliding = d.moving();
                    d.before(e);
                    if (gliding) return superTouch(e);
                }
            }
            boolean handled = super.dispatchTouchEvent(e);
            if (action == MotionEvent.ACTION_DOWN) {
                if (d.ownDown && !gliding && handled) d.host.scrollTouch(e, false);
                else d.ownDown = false;
            } else if (d.ownDown) {
                boolean scrolled = d.dragging || d.pulling || action == MotionEvent.ACTION_POINTER_DOWN;
                d.host.scrollTouch(e, scrolled);
                if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) d.ownDown = false;
            }
            // A child may consume UP, bypassing onTouchEvent. after() clears touching, so the view-owned path can safely have called it already.
            if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                d.after(e);
                d.release();
            }
            return handled;
        }

        @Override
        public boolean canScrollVertically(int direction) {
            return !d.config.noScroll && super.canScrollVertically(direction);
        }

        @Override
        public boolean onInterceptTouchEvent(MotionEvent e) {
            if (d.skips(e)) return false;
            boolean pull = d.intercept(e);
            boolean prev = claimingDisallow;
            claimingDisallow = true;
            try {
                if (super.onInterceptTouchEvent(e)) return true;
            } finally {
                claimingDisallow = prev;
            }
            // ScrollView notes no finger of a touch on content too short to scroll, and throws when one lifts from a touch handed to it later: the pull starts one for it.
            if (pull) d.land(e);
            return pull;
        }

        @Override
        public boolean onTouchEvent(MotionEvent e) {
            if (d.skips(e)) return false;
            boolean r = d.follow(e);
            if (e.getActionMasked() == MotionEvent.ACTION_DOWN && r) d.ownDown = true;
            return r;
        }

        @Override
        protected void onOverScrolled(int x, int y, boolean clampedX, boolean clampedY) {
            // The fling that reaches the edge effect moves nothing and is over once it did.
            boolean fling = d.absorbing;
            d.absorbing = false;
            super.onOverScrolled(fling ? getScrollX() : x, fling ? getScrollY() : y, clampedX || fling, clampedY || fling);
        }

        @Override
        public void fling(int velocityY) {
            d.fling(velocityY);
        }

        @Override
        public void configure(Config c) {
            d.configure(c);
        }

        @Override
        public void scrollToPoints(float x, float y, boolean animated) {
            d.scrollTo(x, y, animated);
        }

        @Override
        public void scrollByPoints(float dx, float dy) {
            d.scrollBy(dx, dy);
        }

        @Override
        public float offsetX() {
            return d.offsetX();
        }

        @Override
        public float offsetY() {
            return d.offsetY();
        }

        @Override
        public void detach() {
            d.detach();
        }

        @Override
        public float pulled() {
            return d.pulled();
        }
    }

    /** A horizontal scroll view. */
    static final class HScroll extends HorizontalScrollView implements Scroller {
        final Driver d;
        private boolean keepFocus;
        private final InheritedBackdrop backdrop = new InheritedBackdrop();
        private final FadingDrawer fader = new FadingDrawer();

        HScroll(Context context, Host host, float density, View content, ViewGroup frame) {
            super(context);
            d = new Driver(this, true, host, density, content, frame, e -> super.onTouchEvent(e), this::superFling);
        }

        @Override
        public void setInheritedBackdrop(Object source, BiConsumer<View, Object> pass) {
            backdrop.set(source, pass);
        }

        @Override
        protected void dispatchDraw(Canvas canvas) {
            backdrop.dispatch(this, () -> {
                float total = d.content.getWidth() + getPaddingLeft() + getPaddingRight();
                fader.draw(canvas, this, true, d.config, d.density, total, getScrollX(), () -> super.dispatchDraw(canvas));
            });
        }

        @Override
        public void onDrawForeground(Canvas canvas) {
            int save = d.insetBars(canvas);
            super.onDrawForeground(canvas);
            if (save >= 0) canvas.restoreToCount(save);
        }

        @Override
        public boolean drawsPlainly() {
            boolean back = super.canScrollHorizontally(-1), forth = super.canScrollHorizontally(1);
            return back == forth || d.config.noScroll || getOverScrollMode() == OVER_SCROLL_NEVER;
        }

        @Override
        public boolean drawChildPlainly(Canvas canvas, View child, long drawingTime) {
            return drawChild(canvas, child, drawingTime);
        }

        @Override
        public boolean dispatchTouchEvent(MotionEvent e) {
            int action = e.getActionMasked();
            boolean gliding = false;
            if (action == MotionEvent.ACTION_DOWN) {
                d.ownDown = false;
                d.take(e, null);
                if (!d.skips(e)) {
                    gliding = d.moving();
                    d.before(e);
                    if (gliding) return super.onTouchEvent(e);
                }
            }
            boolean handled = super.dispatchTouchEvent(e);
            if (action == MotionEvent.ACTION_DOWN) {
                if (d.ownDown && !gliding && handled) d.host.scrollTouch(e, false);
                else d.ownDown = false;
            } else if (d.ownDown) {
                boolean scrolled = d.dragging || d.pulling || action == MotionEvent.ACTION_POINTER_DOWN;
                d.host.scrollTouch(e, scrolled);
                if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) d.ownDown = false;
            }
            // A child may consume UP, bypassing onTouchEvent. after() clears touching, so the view-owned path can safely have called it already.
            if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) {
                d.after(e);
                d.release();
            }
            return handled;
        }

        @Override
        public boolean canScrollHorizontally(int direction) {
            return !d.config.noScroll && super.canScrollHorizontally(direction);
        }

        @Override
        public boolean onInterceptTouchEvent(MotionEvent e) {
            if (d.skips(e)) return false;
            d.intercept(e);
            return super.onInterceptTouchEvent(e);
        }

        @Override
        public boolean onTouchEvent(MotionEvent e) {
            if (d.skips(e)) return false;
            boolean r = d.follow(e);
            if (e.getActionMasked() == MotionEvent.ACTION_DOWN && r) d.ownDown = true;
            return r;
        }

        @Override
        protected void onOverScrolled(int x, int y, boolean clampedX, boolean clampedY) {
            // The fling that reaches the edge effect moves nothing and is over once it did.
            boolean fling = d.absorbing;
            d.absorbing = false;
            super.onOverScrolled(fling ? getScrollX() : x, fling ? getScrollY() : y, clampedX || fling, clampedY || fling);
        }

        /** The platform's fling, which would also move the focus to what it scrolls into view. */
        private void superFling(int velocityX) {
            keepFocus = true;
            try {
                super.fling(velocityX);
            } finally {
                keepFocus = false;
            }
        }

        @Override
        public ArrayList<View> getFocusables(int direction) {
            return keepFocus ? new ArrayList<>() : super.getFocusables(direction);
        }

        @Override
        public boolean requestFocus(int direction, Rect previouslyFocusedRect) {
            return !keepFocus && super.requestFocus(direction, previouslyFocusedRect);
        }

        @Override
        public void fling(int velocityX) {
            d.fling(velocityX);
        }

        @Override
        public void configure(Config c) {
            d.configure(c);
        }

        @Override
        public void scrollToPoints(float x, float y, boolean animated) {
            d.scrollTo(x, y, animated);
        }

        @Override
        public void scrollByPoints(float dx, float dy) {
            d.scrollBy(dx, dy);
        }

        @Override
        public float offsetX() {
            return d.offsetX();
        }

        @Override
        public float offsetY() {
            return d.offsetY();
        }

        @Override
        public void detach() {
            d.detach();
        }

        @Override
        public float pulled() {
            return 0;
        }
    }

    /**
     * A zoomable scroll view: Android has none, so it scales its content
     * around its top left and scrolls both ways itself, pinched around the
     * fingers' middle, panned with any number of fingers and flung with an
     * OverScroller. Pinches past the limits spring back unless
     * NoBouncesZoom.
     *
     * It reads pinches from the fingers' spread itself: ScaleGestureDetector
     * ends a pinch once the fingers come closer than its minimum span, about
     * 27mm, which stops a pinch in halfway.
     */
    static final class ZoomScroll extends FrameLayout implements Scroller {
        private final Host host;
        private final float density;
        private final View content;
        private final OverScroller flinger;
        private final android.view.VelocityTracker[] tracker = {null};
        private final int slop;
        private Config config = new Config();
        private float zoom = 1;
        private float notifiedZoom = 1;
        private float lastX, lastY, downX, downY;
        // The fingers' spread at the last event, and where a pinch starts from.
        private float lastSpan, pinchFrom;
        private boolean dragging, pinching, momentum, tapping, ownDown;
        /** The eased zoom or scroll running, until a touch, a scroll or another zoom takes over. */
        private Runnable motion;
        // Pixels a ScrollBy moved the view while it eased.
        private int carryX, carryY;
        private final InheritedBackdrop backdrop = new InheritedBackdrop();
        private final FadingDrawer fader = new FadingDrawer();

        ZoomScroll(Context context, Host host, float density, View content) {
            super(context);
            this.host = host;
            this.density = density;
            this.content = content;
            content.setPivotX(0);
            content.setPivotY(0);
            flinger = new OverScroller(context);
            slop = ViewConfiguration.get(context).getScaledTouchSlop();
            setClipChildren(true);
        }

        private void event(int kind) {
            host.scrollEvent(kind, offsetX(), offsetY(), zoom);
        }

        private float limit(float z, boolean rubber) {
            float lo = config.minZoom, hi = config.maxZoom;
            if (z > hi) return rubber && !config.noBouncesZoom ? hi * (float) Math.pow(z / hi, 0.3) : hi;
            if (z < lo) return rubber && !config.noBouncesZoom ? lo * (float) Math.pow(z / lo, 0.3) : lo;
            return z;
        }

        /** Where the content starts: inside the inset, centered while smaller than the viewport. */
        private float originX() {
            float in = config.insetLeft * density;
            if (!config.centerContent) return in;
            float free = getWidth() - in - config.insetRight * density - content.getWidth() * zoom;
            return in + Math.max(free / 2, 0);
        }

        private float originY() {
            float in = config.insetTop * density;
            if (!config.centerContent) return in;
            float free = getHeight() - in - config.insetBottom * density - content.getHeight() * zoom;
            return in + Math.max(free / 2, 0);
        }

        private int maxX() {
            return (int) Math.max(content.getWidth() * zoom + (config.insetLeft + config.insetRight) * density - getWidth(), 0);
        }

        private int maxY() {
            return (int) Math.max(content.getHeight() * zoom + (config.insetTop + config.insetBottom) * density - getHeight(), 0);
        }

        private void place() {
            content.setScaleX(zoom);
            content.setScaleY(zoom);
            content.setTranslationX(originX());
            content.setTranslationY(originY());
            if (zoom != notifiedZoom) {
                notifiedZoom = zoom;
                host.zoomChanged(zoom);
            }
        }

        private void moveTo(int x, int y) {
            scrollTo(Math.min(Math.max(x, 0), maxX()), Math.min(Math.max(y, 0), maxY()));
        }

        @Override
        protected void onScrollChanged(int l, int t, int oldl, int oldt) {
            super.onScrollChanged(l, t, oldl, oldt);
            host.scrolled(offsetX(), offsetY(), zoom);
        }

        @Override
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            super.onLayout(changed, l, t, r, b);
            place();
            moveTo(getScrollX(), getScrollY());
        }

        /** Zooms to z keeping the content under the focal point fx, fy (in the view) in place. */
        private void zoomAround(float z, float fx, float fy) {
            float cx = (getScrollX() + fx - originX()) / zoom, cy = (getScrollY() + fy - originY()) / zoom;
            zoom = z;
            place();
            moveTo(Math.round(cx * zoom + originX() - fx), Math.round(cy * zoom + originY() - fy));
            host.scrolled(offsetX(), offsetY(), zoom);
        }

        private boolean moving() {
            return motion != null || momentum || !flinger.isFinished();
        }

        /** Stops a fling, an eased zoom or an eased scroll where it is. */
        private void stop() {
            flinger.forceFinished(true);
            motion = null;
            endMomentum();
        }

        void zoomTo(float z, boolean hasCenter, float x, float y, boolean animated) {
            stop();
            final float target = limit(z, false);
            final float fx = getWidth() / 2f, fy = getHeight() / 2f;
            final float cx = hasCenter ? x * density : (getScrollX() + fx - originX()) / zoom;
            final float cy = hasCenter ? y * density : (getScrollY() + fy - originY()) / zoom;
            if (!animated) {
                zoomCentered(target, cx, cy);
                return;
            }
            final float z0 = zoom;
            final float x0 = (getScrollX() + fx - originX()) / zoom, y0 = (getScrollY() + fy - originY()) / zoom;
            final long start = SystemClock.uptimeMillis();
            motion = new Runnable() {
                @Override
                public void run() {
                    if (motion != this) return;
                    float t = Math.min((SystemClock.uptimeMillis() - start) / 250f, 1);
                    float k = 1 - (1 - t) * (1 - t) * (1 - t);
                    zoomCentered(z0 + (target - z0) * k, x0 + (cx - x0) * k, y0 + (cy - y0) * k);
                    if (t < 1) postOnAnimation(this);
                    else motion = null;
                }
            };
            postOnAnimation(motion);
        }

        /** Zooms to z with content point cx, cy (pixels, unzoomed) in the middle. */
        private void zoomCentered(float z, float cx, float cy) {
            zoom = z;
            place();
            moveTo(Math.round(cx * zoom + originX() - getWidth() / 2f), Math.round(cy * zoom + originY() - getHeight() / 2f));
            host.scrolled(offsetX(), offsetY(), zoom);
        }

        /**
         * Content that pans keeps the drag from a scroll view around it,
         * which takes what is left at its edges.
         */
        private void nest() {
            if (maxX() > 0 || maxY() > 0) startNestedScroll(SCROLL_AXIS_HORIZONTAL | SCROLL_AXIS_VERTICAL);
        }

        @Override
        public boolean canScrollHorizontally(int direction) {
            if (config.noScroll) return false;
            return direction > 0 ? getScrollX() < maxX() : getScrollX() > 0;
        }

        @Override
        public boolean canScrollVertically(int direction) {
            if (config.noScroll) return false;
            return direction > 0 ? getScrollY() < maxY() : getScrollY() > 0;
        }

        @Override
        public boolean dispatchTouchEvent(MotionEvent e) {
            int action = e.getActionMasked();
            boolean gliding = false;
            if (action == MotionEvent.ACTION_DOWN) {
                ownDown = false;
                gliding = moving();
                tapping = !config.noScroll && !gliding;
                downX = e.getX();
                downY = e.getY();
            } else if (action == MotionEvent.ACTION_MOVE) {
                if (Math.hypot(e.getX() - downX, e.getY() - downY) > slop) tapping = false;
            } else if (action == MotionEvent.ACTION_POINTER_DOWN || action == MotionEvent.ACTION_CANCEL) {
                tapping = false;
            }
            boolean handled = super.dispatchTouchEvent(e);
            if (action == MotionEvent.ACTION_DOWN) {
                if (ownDown && !gliding && handled) host.scrollTouch(e, false);
                else ownDown = false;
            } else if (ownDown) {
                boolean scrolled = dragging || pinching || !tapping || action == MotionEvent.ACTION_POINTER_DOWN;
                host.scrollTouch(e, scrolled);
                if (action == MotionEvent.ACTION_UP || action == MotionEvent.ACTION_CANCEL) ownDown = false;
            }
            // The child can own the entire tap; panning and pinching are not taps.
            if (action == MotionEvent.ACTION_UP) {
                boolean tap = tapping;
                tapping = false;
                if (tap) tapped(config, host, e);
            }
            return handled;
        }

        @Override
        public boolean onInterceptTouchEvent(MotionEvent e) {
            if (config.noScroll || host.boxNone()) return false;
            switch (e.getActionMasked()) {
                case MotionEvent.ACTION_DOWN:
                    downX = lastX = e.getX();
                    downY = lastY = e.getY();
                    // A touch that brakes a fling, a zoom or an eased scroll is the view's, as in VScroll and HScroll: the child under the finger never sees it, so lifting presses nothing and moving pans the view.
                    if (moving()) {
                        stop();
                        return true;
                    }
                    nest();
                    return false;
                case MotionEvent.ACTION_POINTER_DOWN:
                    // The view takes the touch at this event, which onTouchEvent
                    // then never sees: the pan and pinch go on from the fingers'.
                    lastX = middleX(e, -1);
                    lastY = middleY(e, -1);
                    lastSpan = pinchFrom = span(e, -1, lastX, lastY);
                    return true;
                case MotionEvent.ACTION_MOVE:
                    return Math.hypot(e.getX() - downX, e.getY() - downY) > slop;
            }
            return false;
        }

        /** The middle of e's fingers but the one at index skip (-1 for none). */
        private static float middleX(MotionEvent e, int skip) {
            float sum = 0;
            int n = 0;
            for (int i = 0; i < e.getPointerCount(); i++) {
                if (i != skip) {
                    sum += e.getX(i);
                    n++;
                }
            }
            return sum / n;
        }

        private static float middleY(MotionEvent e, int skip) {
            float sum = 0;
            int n = 0;
            for (int i = 0; i < e.getPointerCount(); i++) {
                if (i != skip) {
                    sum += e.getY(i);
                    n++;
                }
            }
            return sum / n;
        }

        /** Twice the fingers' mean distance from their middle x, y, but the one at index skip; 0 for one finger. */
        private static float span(MotionEvent e, int skip, float x, float y) {
            float sum = 0;
            int n = 0;
            for (int i = 0; i < e.getPointerCount(); i++) {
                if (i != skip) {
                    sum += (float) Math.hypot(e.getX(i) - x, e.getY(i) - y);
                    n++;
                }
            }
            return n < 2 ? 0 : 2 * sum / n;
        }

        @Override
        public boolean onTouchEvent(MotionEvent e) {
            if (config.noScroll || host.boxNone()) return false;
            if (tracker[0] == null) tracker[0] = android.view.VelocityTracker.obtain();
            tracker[0].addMovement(e);
            // The fingers' middle pans while they pinch. A finger going up is
            // still in its event: the middle of those that stay is where the
            // next move goes on from, or the content jumps by half the
            // fingers' spread as one lifts.
            int up = e.getActionMasked() == MotionEvent.ACTION_POINTER_UP ? e.getActionIndex() : -1;
            float x = middleX(e, up), y = middleY(e, up);
            switch (e.getActionMasked()) {
                case MotionEvent.ACTION_DOWN:
                    downX = lastX = x;
                    downY = lastY = y;
                    ownDown = true;
                    nest(); // View's dispatch stopped the one onInterceptTouchEvent started
                    return true;
                case MotionEvent.ACTION_POINTER_DOWN:
                case MotionEvent.ACTION_POINTER_UP:
                    lastX = x;
                    lastY = y;
                    lastSpan = pinchFrom = span(e, up, x, y);
                    return true;
                case MotionEvent.ACTION_MOVE:
                    pinch(span(e, -1, x, y), x, y);
                    if (!dragging && Math.hypot(x - downX, y - downY) > slop) {
                        dragging = true;
                        event(Protocol.EVENT_SCROLL_DRAG_START);
                        if (config.dismiss != 0) host.dismissKeyboard();
                        if (getParent() != null) getParent().requestDisallowInterceptTouchEvent(true);
                    }
                    if (dragging) {
                        int fromX = getScrollX(), fromY = getScrollY();
                        int dx = Math.round(-(x - lastX)), dy = Math.round(-(y - lastY));
                        moveTo(fromX + dx, fromY + dy);
                        int movedX = getScrollX() - fromX, movedY = getScrollY() - fromY;
                        dispatchNestedScroll(movedX, movedY, dx - movedX, dy - movedY, null);
                    }
                    lastX = x;
                    lastY = y;
                    return true;
                case MotionEvent.ACTION_UP:
                case MotionEvent.ACTION_CANCEL:
                    stopNestedScroll();
                    tracker[0].computeCurrentVelocity(1000);
                    float vx = tracker[0].getXVelocity(), vy = tracker[0].getYVelocity();
                    tracker[0].recycle();
                    tracker[0] = null;
                    if (pinching) {
                        pinching = false;
                        float settled = limit(zoom, false);
                        if (settled != zoom) zoomTo(settled, false, 0, 0, true);
                    }
                    if (dragging) {
                        dragging = false;
                        event(Protocol.EVENT_SCROLL_DRAG_END);
                        // A pinch let go past the zoom limits eases back to them instead.
                        if (e.getActionMasked() == MotionEvent.ACTION_UP && motion == null) {
                            flinger.fling(getScrollX(), getScrollY(), -Math.round(vx), -Math.round(vy), 0, maxX(), 0, maxY());
                        }
                        if (!flinger.isFinished()) {
                            momentum = true;
                            event(Protocol.EVENT_MOMENTUM_START);
                            postInvalidateOnAnimation();
                        } else {
                            event(Protocol.EVENT_SCROLL_END);
                        }
                    }
                    return true;
            }
            return true;
        }

        /** Whether pinches zoom the content. */
        boolean pinches() {
            return !config.noScroll && !config.noPinchZoom;
        }

        /** Zooms by the fingers' spread, once it has changed by more than twice the slop. */
        private void pinch(float span, float x, float y) {
            if (span == 0 || lastSpan == 0 || config.noPinchZoom) return;
            if (!pinching) {
                if (Math.abs(span - pinchFrom) <= 2 * slop) return;
                pinching = true;
                lastSpan = span;
                if (!dragging) {
                    dragging = true;
                    event(Protocol.EVENT_SCROLL_DRAG_START);
                    if (getParent() != null) getParent().requestDisallowInterceptTouchEvent(true);
                }
                return;
            }
            zoomAround(limit(zoom * span / lastSpan, true), x, y);
            lastSpan = span;
        }

        @Override
        public void computeScroll() {
            if (flinger.computeScrollOffset()) {
                moveTo(flinger.getCurrX(), flinger.getCurrY());
                postInvalidateOnAnimation();
            } else if (momentum) {
                // The fling ran to its end: at rest.
                endMomentum();
                event(Protocol.EVENT_SCROLL_END);
            }
        }

        private void endMomentum() {
            if (momentum) {
                momentum = false;
                event(Protocol.EVENT_MOMENTUM_END);
            }
        }

        @Override
        public void configure(Config c) {
            float old = config.zoom;
            boolean first = !config.zooms();
            config = c;
            setVerticalScrollBarEnabled(!c.hideIndicator);
            setHorizontalScrollBarEnabled(!c.hideIndicator);
            if (first || c.zoom != old) {
                if (first) zoom = limit(c.zoom, false);
                else zoomTo(c.zoom, false, 0, 0, true);
            } else {
                zoom = limit(zoom, false);
            }
            place();
            moveTo(getScrollX(), getScrollY());
        }

        @Override
        public void scrollToPoints(float x, float y, boolean animated) {
            host.scrollApplied(1);
            stop();
            final int fromX = getScrollX(), fromY = getScrollY();
            final int toX = Math.min(Math.max(Math.round((x + config.insetLeft) * density), 0), maxX());
            final int toY = Math.min(Math.max(Math.round((y + config.insetTop) * density), 0), maxY());
            if (animated) {
                final long start = SystemClock.uptimeMillis();
                carryX = carryY = 0;
                motion = new Runnable() {
                    @Override
                    public void run() {
                        if (motion != this) return;
                        float t = Math.min((SystemClock.uptimeMillis() - start) / (float) ANIMATION, 1);
                        float k = 1 - (1 - t) * (1 - t) * (1 - t);
                        moveTo(Math.round(fromX + carryX + (toX - fromX) * k), Math.round(fromY + carryY + (toY - fromY) * k));
                        if (t < 1) {
                            postOnAnimation(this);
                            return;
                        }
                        motion = null;
                        event(Protocol.EVENT_SCROLL_END);
                    }
                };
                postOnAnimation(motion);
                return;
            }
            moveTo(toX, toY);
            if (getScrollX() != fromX || getScrollY() != fromY) {
                event(Protocol.EVENT_SCROLL_END);
            }
        }

        @Override
        public void scrollByPoints(float dx, float dy) {
            host.scrollApplied(1);
            carryX += Math.round(dx * density);
            carryY += Math.round(dy * density);
            moveTo(getScrollX() + Math.round(dx * density), getScrollY() + Math.round(dy * density));
        }

        @Override
        public float offsetX() {
            return getScrollX() / density - config.insetLeft;
        }

        @Override
        public float offsetY() {
            return getScrollY() / density - config.insetTop;
        }

        @Override
        public float pulled() {
            return 0;
        }

        @Override
        public void setInheritedBackdrop(Object source, BiConsumer<View, Object> pass) {
            backdrop.set(source, pass);
        }

        @Override
        protected void dispatchDraw(Canvas canvas) {
            backdrop.dispatch(this, () -> {
                boolean horizontal = config.horizontal;
                float total = horizontal
                        ? content.getWidth() * zoom + (config.insetLeft + config.insetRight) * density
                        : content.getHeight() * zoom + (config.insetTop + config.insetBottom) * density;
                float offset = horizontal ? getScrollX() : getScrollY();
                fader.draw(canvas, this, horizontal, config, density, total, offset, () -> super.dispatchDraw(canvas));
            });
        }
    }
}
