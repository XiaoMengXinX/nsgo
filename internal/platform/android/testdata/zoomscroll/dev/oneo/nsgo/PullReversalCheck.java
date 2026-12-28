package dev.oneo.nsgo;

import android.content.Context;
import android.view.MotionEvent;
import android.view.View;
import android.widget.FrameLayout;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/** One drag scrolls to the top, pulls past it, then scrolls back up. */
public final class PullReversalCheck implements Scrolling.Host {
    private final List<Integer> events = new ArrayList<>();
    private final Context context = new Context();
    private final FrameLayout view = new FrameLayout(context);
    private final Scrolling.Driver d;
    private int lastY;

    @Override public void scrollEvent(int kind, float x, float y, float zoom) { events.add(kind); }
    @Override public void scrolled(float x, float y, float zoom) {}
    @Override public boolean dismissKeyboard() { return false; }
    @Override public boolean onInput(float x, float y) { return false; }
    @Override public boolean handlesTap(float x, float y) { return false; }

    // ScrollView measures a drag from the last finger position it received, even at an edge.
    private boolean touch(MotionEvent e) {
        // The second finger, when present in these moves, is the one ScrollView follows.
        int y = (int) e.getY(e.getPointerCount() - 1);
        if (e.getActionMasked() == MotionEvent.ACTION_MOVE) {
            view.scrollTo(0, Math.max(0, view.getScrollY() + lastY - y));
        }
        lastY = y;
        return true;
    }

    private PullReversalCheck(int offset) {
        View content = new View(context);
        content.setSize(300, 2000);
        view.setSize(300, 400);
        view.scrollTo(0, offset);
        d = new Scrolling.Driver(view, false, this, 1, content, new FrameLayout(context), this::touch, v -> {});
        Scrolling.Config config = new Scrolling.Config();
        config.refreshable = true;
        d.configure(config);
    }

    private void reverse(boolean immediately) {
        // ScrollView intercepts at 60 in either direction. The top is at 160.
        d.before(new MotionEvent(MotionEvent.ACTION_DOWN, 100, immediately ? 120 : 40, 0));
        d.intercept(new MotionEvent(MotionEvent.ACTION_MOVE, 100, 60, 16));
        lastY = 60;
        if (!immediately) d.follow(new MotionEvent(MotionEvent.ACTION_MOVE, 100, 120, 32));
        d.follow(new MotionEvent(MotionEvent.ACTION_MOVE, 100, 200, 48));
        if (d.pulled() <= 0) throw new AssertionError("the move past the top did not pull");
        d.follow(new MotionEvent(MotionEvent.ACTION_MOVE, 100, 250, 64));
        d.follow(new MotionEvent(MotionEvent.ACTION_MOVE, 100, 145, 80));
        if (d.offsetY() != 15) throw new AssertionError("the drag reversed to " + d.offsetY() + ", want 15");
        d.follow(new MotionEvent(MotionEvent.ACTION_UP, 100, 145, 96));
        if (!events.equals(Arrays.asList(Protocol.EVENT_SCROLL_DRAG_START, Protocol.EVENT_SCROLL_DRAG_END, Protocol.EVENT_SCROLL_END))) {
            throw new AssertionError("expected one drag without refresh, got " + events);
        }
    }

    private MotionEvent both(int action, int index, int y, int secondY, long time) {
        return new MotionEvent(action, index, new int[]{0, 7}, new float[]{100, 150}, new float[]{y, secondY}, time);
    }

    private MotionEvent second(int action, int y, long time) {
        return new MotionEvent(action, 0, new int[]{7}, new float[]{150}, new float[]{y}, time);
    }

    private void switchAtTop() {
        d.follow(new MotionEvent(MotionEvent.ACTION_DOWN, 100, 40, 0));
        d.follow(both(MotionEvent.ACTION_POINTER_DOWN, 1, 40, 290, 16));
        d.follow(both(MotionEvent.ACTION_POINTER_UP, 0, 40, 290, 32));
        d.follow(second(MotionEvent.ACTION_MOVE, 292, 48));
        d.follow(second(MotionEvent.ACTION_UP, 292, 64));
        if (!events.isEmpty()) throw new AssertionError("switching fingers started a drag or refresh: " + events);
    }

    private void switchDuringPull() {
        d.before(new MotionEvent(MotionEvent.ACTION_DOWN, 100, 40, 0));
        d.intercept(new MotionEvent(MotionEvent.ACTION_MOVE, 100, 60, 16));
        lastY = 60;
        d.follow(new MotionEvent(MotionEvent.ACTION_MOVE, 100, 190, 32));
        float pull = d.pulled();
        // The new finger inherits the first finger's 30 pixels beyond the top.
        d.follow(both(MotionEvent.ACTION_POINTER_DOWN, 1, 190, 340, 48));
        d.follow(both(MotionEvent.ACTION_MOVE, 0, 190, 350, 64));
        if (d.pulled() <= pull) throw new AssertionError("the pull did not follow the second finger");
        d.follow(both(MotionEvent.ACTION_POINTER_UP, 0, 190, 350, 80));
        d.follow(second(MotionEvent.ACTION_MOVE, 340, 96));
        if (d.pulled() != pull) throw new AssertionError("the pull jumped as the first finger lifted");
        d.follow(second(MotionEvent.ACTION_MOVE, 295, 112));
        if (d.offsetY() != 15) throw new AssertionError("the second finger reversed to " + d.offsetY() + ", want 15");
    }

    public static void main(String[] args) {
        new PullReversalCheck(100).reverse(false);
        new PullReversalCheck(100).reverse(true);
        new PullReversalCheck(0).switchAtTop();
        new PullReversalCheck(100).switchDuringPull();
    }
}
