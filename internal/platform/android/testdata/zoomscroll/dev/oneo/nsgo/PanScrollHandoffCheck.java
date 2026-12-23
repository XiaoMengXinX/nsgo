package dev.oneo.nsgo;

import android.content.Context;
import android.view.MotionEvent;
import android.view.View;
import android.widget.FrameLayout;

/** Exercises VScroll handoff helpers on Scrolling.Driver without full Android framework. */
public final class PanScrollHandoffCheck {
    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private static final class SilentHost implements Scrolling.Host {
        int refreshes;
        @Override public void scrollEvent(int kind, float x, float y, float zoom) {
            if (kind == Protocol.EVENT_REFRESH) refreshes++;
        }
        @Override public void scrolled(float x, float y, float zoom) {}
        @Override public boolean dismissKeyboard() { return false; }
        @Override public boolean onInput(float rawX, float rawY) { return false; }
        @Override public boolean handlesTap(float rawX, float rawY) { return false; }
    }

    private static Scrolling.Config config(boolean noScroll, boolean refreshable) {
        Scrolling.Config cfg = new Scrolling.Config();
        cfg.noScroll = noScroll;
        cfg.refreshable = refreshable;
        cfg.minZoom = cfg.zoom = 1f;
        cfg.maxZoom = 1f;
        return cfg;
    }

    private static void pullDown(Scrolling.VScroll vScroll) {
        vScroll.onTouchEvent(new MotionEvent(MotionEvent.ACTION_DOWN, 50, 20, 100));
        vScroll.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 50, 220, 120));
        vScroll.onTouchEvent(new MotionEvent(MotionEvent.ACTION_UP, 50, 220, 140));
    }

    public static void main(String[] args) {
        Context ctx = new Context();
        SilentHost host = new SilentHost();
        FrameLayout frame = new FrameLayout(ctx);
        FrameLayout content = new FrameLayout(ctx);
        content.setSize(300, 1200);
        Scrolling.VScroll vScroll = new Scrolling.VScroll(ctx, host, 1f, content, frame);
        vScroll.setSize(300, 400);
        vScroll.addView(content);
        frame.addView(vScroll);
        vScroll.configure(config(false, true));

        // Scrollable state checks used by Gestures.canHandoffScroll.
        check(vScroll.d.range() == 800, "unexpected range " + vScroll.d.range());
        check(!vScroll.d.config.noScroll, "noScroll should start false");

        // suppressPull prevents pull-to-refresh while PanScrollHandoff owns downward drags at top.
        vScroll.d.suppressPull = true;
        pullDown(vScroll);
        check(vScroll.pulled() == 0f, "suppressPull must keep pulled at 0, got " + vScroll.pulled());
        check(host.refreshes == 0, "suppressPull must not emit EVENT_REFRESH");

        // Clearing suppressPull restores normal pull-to-refresh at scrollY == 0.
        vScroll.d.suppressPull = false;
        pullDown(vScroll);
        check(host.refreshes == 1, "clearing suppressPull must restore EVENT_REFRESH, got " + host.refreshes);

        // setSuppressOverScroll survives mid-drag configure() and restores normal mode afterwards.
        check(vScroll.getOverScrollMode() == View.OVER_SCROLL_IF_CONTENT_SCROLLS,
                "expected OVER_SCROLL_IF_CONTENT_SCROLLS by default");
        vScroll.d.setSuppressOverScroll(true);
        check(vScroll.getOverScrollMode() == View.OVER_SCROLL_NEVER,
                "setSuppressOverScroll(true) must set OVER_SCROLL_NEVER");
        vScroll.configure(config(false, true));
        check(vScroll.getOverScrollMode() == View.OVER_SCROLL_NEVER,
                "configure() must preserve OVER_SCROLL_NEVER while suppressOverScroll is set");
        vScroll.d.setSuppressOverScroll(false);
        check(vScroll.getOverScrollMode() == View.OVER_SCROLL_IF_CONTENT_SCROLLS,
                "setSuppressOverScroll(false) must restore OVER_SCROLL_IF_CONTENT_SCROLLS");

        // Non-overflowing content reports range() == 0 so handoff skips it.
        content.setSize(300, 300);
        check(vScroll.d.range() == 0, "non-overflowing VScroll range should be 0");

        // claimingDisallow is true only when VScroll itself disallows intercept, not when a nested child does.
        content.setSize(300, 1200);
        final boolean[] sawClaiming = new boolean[1];
        final int[] disallowCalls = new int[1];
        FrameLayout outerPan = new FrameLayout(ctx) {
            @Override
            public void requestDisallowInterceptTouchEvent(boolean disallow) {
                if (disallow) {
                    disallowCalls[0]++;
                    sawClaiming[0] = vScroll.claimingDisallow;
                }
                super.requestDisallowInterceptTouchEvent(disallow);
            }
        };
        outerPan.addView(frame);
        // Without a pull to refresh, which starts ScrollView's touch as it takes one over.
        vScroll.configure(config(false, false));

        vScroll.disallowOnTouch = true;
        sawClaiming[0] = false;
        vScroll.onInterceptTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 50, 100, 300));
        check(disallowCalls[0] == 1 && sawClaiming[0], "VScroll.onInterceptTouchEvent must mark claimingDisallow while disallowing parent");
        check(!vScroll.claimingDisallow, "claimingDisallow must clear after onInterceptTouchEvent");

        sawClaiming[0] = false;
        vScroll.onTouchEvent(new MotionEvent(MotionEvent.ACTION_MOVE, 50, 120, 320));
        check(disallowCalls[0] == 2 && sawClaiming[0], "VScroll.onTouchEvent must mark claimingDisallow while disallowing parent");
        check(!vScroll.claimingDisallow, "claimingDisallow must clear after onTouchEvent");
        vScroll.disallowOnTouch = false;

        sawClaiming[0] = true;
        content.getParent().requestDisallowInterceptTouchEvent(true);
        check(disallowCalls[0] == 3 && !sawClaiming[0], "nested child disallow through VScroll must keep claimingDisallow false");
        check(!vScroll.claimingDisallow, "claimingDisallow must remain false after child disallow");
    }
}
