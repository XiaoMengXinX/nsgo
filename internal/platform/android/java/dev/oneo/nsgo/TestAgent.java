package dev.oneo.nsgo;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import android.content.ContextWrapper;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Insets;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Base64;
import android.view.ActionMode;
import android.view.InputDevice;
import android.view.KeyCharacterMap;
import android.view.KeyEvent;
import android.view.Menu;
import android.view.MenuItem;
import android.view.MotionEvent;
import android.view.PixelCopy;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.ViewGroup;
import android.view.ViewTreeObserver;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Iterator;
import java.util.List;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * The test agent of nsgo test -target android and nsgo dev -target android -automation:
 * the test or automation agent in the app's process asks it for input over the pipe
 * (Protocol.TEST), and it acts on the UI thread as a user would: MotionEvents dispatched
 * to the window as a finger's, drags that rest before they lift, KeyEvents as a
 * keyboard's, and what no key types committed through the focused field's input
 * connection. It answers each step with Protocol.TEST_REPLY once done.
 */
final class TestAgent {
    /** The launch intent's extra that names the test: base64 JSON. */
    static final String EXTRA = "nsgo.test";
    /** The launch intent's boolean extra that starts the test agent for nsgo dev -automation. */
    static final String AUTOMATION_EXTRA = "nsgo.automation";

    /** An alert on screen: its dialog, buttons and list items' actions. */
    static final class Alert {
        final AlertDialog dialog;
        final int[] buttons;
        final int[] items;
        /** An action sheet's cancel action shown as the negative button, or -1. */
        final int cancelIndex;
        /** The alert's text field, null without one. */
        final android.widget.EditText field;

        Alert(AlertDialog dialog, int[] buttons, int[] items, int cancelIndex, android.widget.EditText field) {
            this.dialog = dialog;
            this.buttons = buttons;
            this.items = items;
            this.cancelIndex = cancelIndex;
            this.field = field;
        }
    }

    /** The steps that reach the views under a point. */
    private static final List<String> POINTER_STEPS = Arrays.asList("press", "drag", "swipe", "hold-scroll", "scroll", "wheel", "pinch", "motion", "fingers");

    private final NsgoView view;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final HeldKeyAgent heldKeys = new HeldKeyAgent();
    private AlertDialog blurDialog;
    private ViewGroup viewParent;

    TestAgent(NsgoView view) {
        this.view = view;
    }

    /** Sets the test's arguments and environment on the app's process. */
    static void apply(String encoded, ProcessBuilder builder) {
        try {
            JSONObject test = new JSONObject(new String(Base64.decode(encoded, Base64.DEFAULT), StandardCharsets.UTF_8));
            JSONArray args = test.optJSONArray("args");
            for (int i = 0; args != null && i < args.length(); i++) builder.command().add(args.getString(i));
            JSONObject env = test.optJSONObject("env");
            if (env != null) {
                for (Iterator<String> keys = env.keys(); keys.hasNext(); ) {
                    String k = keys.next();
                    builder.environment().put(k, env.getString(k));
                }
            }
        } catch (JSONException | IllegalArgumentException e) {
            android.util.Log.w("nsgo", "unreadable test: " + e);
        }
    }

    /** Takes a step from the pipe's reader and runs it on the UI thread. */
    void handle(DataInputStream in) throws IOException {
        int id = in.readInt();
        String op = Protocol.readString(in);
        ui.post(() -> {
            try {
                JSONObject step = new JSONObject(op);
                if (POINTER_STEPS.contains(step.getString("op"))) whenLaidOut(id, () -> runOrFail(id, step));
                else runOrFail(id, step);
            } catch (Exception e) {
                view.testReply(id, e.toString(), "");
            }
        });
    }

    private void runOrFail(int id, JSONObject step) {
        try {
            run(id, step);
        } catch (Exception e) {
            view.testReply(id, e.toString(), "");
        }
    }

    /**
     * Runs step once the window has laid out the views mounted before it: a batch adds views with no size, which they get in the window's next traversal, and until then a finger or a pointer falls through them. A user only reaches what a traversal has put on screen. Fails the step id when no traversal comes.
     */
    private void whenLaidOut(int id, Runnable step) {
        View root = activity().getWindow().getDecorView();
        if (root.isLaidOut() && !root.isLayoutRequested()) {
            step.run();
            return;
        }
        ViewTreeObserver.OnGlobalLayoutListener[] listener = new ViewTreeObserver.OnGlobalLayoutListener[1];
        Runnable timeout = () -> {
            root.getViewTreeObserver().removeOnGlobalLayoutListener(listener[0]);
            view.testReply(id, "the window laid out no views within 5 seconds (attached=" + root.isAttachedToWindow() + ")", "");
        };
        // One traversal is enough: an animation that lays out every frame would keep a wait for no pending layout going.
        listener[0] = () -> {
            root.getViewTreeObserver().removeOnGlobalLayoutListener(listener[0]);
            ui.removeCallbacks(timeout);
            ui.post(step);
        };
        root.getViewTreeObserver().addOnGlobalLayoutListener(listener[0]);
        ui.postDelayed(timeout, 5000);
    }

    private Activity activity() {
        Context c = view.getContext();
        while (c instanceof ContextWrapper && !(c instanceof Activity)) c = ((ContextWrapper) c).getBaseContext();
        if (!(c instanceof Activity)) throw new IllegalStateException("no activity shows the app");
        return (Activity) c;
    }

    /**
     * Waits until view.hasWindowFocus() equals want, then runs onMatch on the UI thread (after
     * NsgoView.onWindowFocusChanged has run). Runs onTimeout if the state does not arrive in time.
     */
    private void waitForWindowFocus(boolean want, long timeoutMs, Runnable onMatch, Runnable onTimeout) {
        if (view.hasWindowFocus() == want) {
            onMatch.run();
            return;
        }
        final boolean[] done = {false};
        ViewTreeObserver observer = view.getViewTreeObserver();
        ViewTreeObserver.OnWindowFocusChangeListener[] holder = new ViewTreeObserver.OnWindowFocusChangeListener[1];
        Runnable[] timer = new Runnable[1];
        Runnable cleanup = () -> {
            if (holder[0] != null) {
                ViewTreeObserver current = view.getViewTreeObserver();
                if (current.isAlive()) current.removeOnWindowFocusChangeListener(holder[0]);
                holder[0] = null;
            }
            if (timer[0] != null) {
                ui.removeCallbacks(timer[0]);
                timer[0] = null;
            }
        };
        Runnable finish = () -> {
            if (done[0]) return;
            done[0] = true;
            cleanup.run();
            onMatch.run();
        };
        holder[0] = hasFocus -> {
            if (hasFocus == want) ui.post(finish);
        };
        timer[0] = () -> {
            if (done[0]) return;
            done[0] = true;
            cleanup.run();
            if (view.hasWindowFocus() == want) onMatch.run();
            else onTimeout.run();
        };
        if (observer.isAlive()) observer.addOnWindowFocusChangeListener(holder[0]);
        ui.postDelayed(timer[0], timeoutMs);
    }

    /**
     * Takes window focus away from the activity with a focusable dialog window and waits until
     * Android delivers onWindowFocusChanged(false) to NsgoView before replying. If the activity
     * has not yet received its initial window focus after launch, wait for it first so Android
     * transitions from focused to unfocused.
     */
    private void blurWindow(int id) {
        waitForWindowFocus(true, 5000, () -> {
            try {
                if (blurDialog != null) blurDialog.dismiss();
                AlertDialog dialog = new AlertDialog.Builder(activity()).setMessage("blur").create();
                blurDialog = dialog;
                dialog.show();
                waitForWindowFocus(false, 5000,
                        () -> view.whenKeysIdle(() -> view.testReply(id, "", "")),
                        () -> view.testReply(id, "blur dialog did not take window focus (showing="
                                + dialog.isShowing() + ", hasFocus=" + view.hasWindowFocus() + ")", ""));
            } catch (Exception e) {
                view.testReply(id, e.toString(), "");
            }
        }, () -> view.testReply(id, "window never gained focus before blur (attached="
                + view.isAttachedToWindow() + ", hasFocus=" + view.hasWindowFocus() + ")", ""));
    }

    /** Reads native geometry and typography, including views placed outside core's layout roots. */
    private void viewMetrics(View target, JSONObject query, int[] origin, JSONArray out) throws JSONException {
        boolean match = query.has("testID") && query.getString("testID").equals(target.getTag());
        if (query.has("text") && target instanceof android.widget.TextView) {
            match |= query.getString("text").contentEquals(((android.widget.TextView) target).getText());
        }
        if (match) {
            int[] at = new int[2];
            target.getLocationInWindow(at);
            float d = view.density(), alpha = shownAlpha(target);
            android.graphics.Rect visible = new android.graphics.Rect();
            target.getGlobalVisibleRect(visible);
            JSONObject m = new JSONObject().put("direction", target.getLayoutDirection())
                    .put("rootDirection", view.getLayoutDirection()).put("rtlSupported", (view.getContext().getApplicationInfo().flags & android.content.pm.ApplicationInfo.FLAG_SUPPORTS_RTL) != 0)
                    .put("visibleHeight", visible.height() / d).put("x", (at[0] - origin[0]) / d).put("y", (at[1] - origin[1]) / d)
                    .put("width", target.getWidth() / d).put("height", target.getHeight() / d)
                    .put("alpha", alpha).put("visible", target.isShown())
                    .put("paddingBottom", target.getPaddingBottom() / d).put("paddingTop", target.getPaddingTop() / d)
                    .put("important", target.isImportantForAccessibility()).put("virtualViews", virtualViews(target));
            if (target instanceof android.widget.TextView) {
                android.widget.TextView text = (android.widget.TextView) target;
                android.graphics.Typeface font = text.getTypeface();
                m.put("size", text.getTextSize() / target.getResources().getDisplayMetrics().scaledDensity)
                        .put("weight", font.getWeight()).put("italic", font.isItalic());
                if (query.has("family")) {
                    android.graphics.Typeface expected = android.graphics.Typeface.create(
                            android.graphics.Typeface.create(query.getString("family"), android.graphics.Typeface.NORMAL),
                            font.getWeight(), font.isItalic());
                    m.put("familyMatches", font.equals(expected));
                }
            }
            out.put(m);
        }
        if (target instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) target;
            for (int i = 0; i < group.getChildCount(); i++) viewMetrics(group.getChildAt(i), query, origin, out);
        }
    }

    /** How opaque v shows, its parents' alpha included. */
    private static float shownAlpha(View v) {
        float alpha = v.getAlpha();
        for (android.view.ViewParent p = v.getParent(); p instanceof View; p = p.getParent()) alpha *= ((View) p).getAlpha();
        return alpha;
    }

    /** The surface point, by ID, of the top left of each of the views ids that shows, for the views the bars place. */
    private JSONObject placedViews(JSONArray ids) throws JSONException {
        JSONObject places = new JSONObject();
        int[] origin = new int[2], at = new int[2];
        view.getLocationInWindow(origin);
        float d = view.density();
        for (int i = 0; i < ids.length(); i++) {
            View v = view.testView(ids.getInt(i));
            if (v == null || !v.isShown() || shownAlpha(v) <= 0 || !v.getGlobalVisibleRect(new android.graphics.Rect())) continue;
            v.getLocationInWindow(at);
            places.put(Integer.toString(ids.getInt(i)), new JSONObject().put("x", (at[0] - origin[0]) / d).put("y", (at[1] - origin[1]) / d));
        }
        return places;
    }

    /** Counts the virtual views assistive technology reaches inside v, such as a canvas's nodes. */
    private static int virtualViews(View v) {
        android.view.accessibility.AccessibilityNodeProvider provider = v.getAccessibilityNodeProvider();
        if (provider == null) return 0;
        android.view.accessibility.AccessibilityNodeInfo host = provider.createAccessibilityNodeInfo(View.NO_ID);
        return host == null ? 0 : host.getChildCount();
    }

    /** x, y of the surface's points, in the window's pixels. */
    private float[] window(double x, double y) {
        int[] at = new int[2];
        view.getLocationInWindow(at);
        float d = view.density();
        return new float[] {at[0] + (float) x * d, at[1] + (float) y * d};
    }

    private void run(int id, JSONObject op) throws Exception {
        switch (op.getString("op")) {
            case "live-action-intents": {
                Context context = view.getContext();
                android.app.PendingIntent first = LiveUpdates.press(context, activity(), op.getString("owner"),
                        op.getString("first"), op.getString("action"), null);
                android.app.PendingIntent second = LiveUpdates.press(context, activity(), op.getString("otherOwner"),
                        op.getString("second"), op.getString("otherAction"), null);
                if (!first.isBroadcast() || !second.isBroadcast()) throw new IllegalStateException("action is not a broadcast");
                view.testReply(id, "", Boolean.toString(first.equals(second)));
                return;
            }
            case "notification-intents": {
                Context context = view.getContext();
                Activity host = op.optBoolean("launcher") ? null : activity();
                android.app.PendingIntent first = Notifications.pressIntent(context, host, op.getString("first"));
                android.app.PendingIntent second = Notifications.pressIntent(context, host, op.getString("second"));
                view.testReply(id, "", Boolean.toString(first.equals(second)));
                return;
            }
            case "press": {
                float[] p = window(op.getDouble("x"), op.getDouble("y"));
                long hold = Math.max(op.optLong("hold"), 0) + 50;
                long down = SystemClock.uptimeMillis();
                JSONObject mods = op.optJSONObject("modifiers");
                int meta = 0;
                if (mods != null) {
                    if (mods.optBoolean("Control")) meta |= KeyEvent.META_CTRL_ON | KeyEvent.META_CTRL_LEFT_ON;
                    if (mods.optBoolean("Shift")) meta |= KeyEvent.META_SHIFT_ON | KeyEvent.META_SHIFT_LEFT_ON;
                    if (mods.optBoolean("Alt")) meta |= KeyEvent.META_ALT_ON | KeyEvent.META_ALT_LEFT_ON;
                    if (mods.optBoolean("Platform")) meta |= KeyEvent.META_META_ON;
                }
                final int held = meta;
                touch(down, SystemClock.uptimeMillis(), MotionEvent.ACTION_DOWN, p, held);
                ui.postDelayed(() -> {
                    touch(down, SystemClock.uptimeMillis(), MotionEvent.ACTION_UP, p, held);
                    // Wait for what the release posts, such as View.PerformClick, so OnPress reaches Go before the reply.
                    ui.post(() -> view.testReply(id, "", ""));
                }, hold);
                return;
            }
            case "drag":
            case "swipe": {
                JSONArray path = op.getJSONArray("path");
                List<float[]> points = new ArrayList<>();
                for (int i = 0; i < path.length(); i++) {
                    JSONObject p = path.getJSONObject(i);
                    points.add(window(p.getDouble("X"), p.getDouble("Y")));
                }
                float stepPts = (float) Math.max(op.optDouble("step", 10), 1);
                finger(id, points, op.getString("op").equals("drag"), stepPts, Math.max(op.optLong("hold", 100), 100));
                return;
            }
            case "motion": {
                motion(op);
                break;
            }
            case "fingers": {
                fingers(id, op.getJSONArray("frames"));
                return;
            }
            case "scroll-ready": {
                View scroll = scrollAt(view, window(op.getDouble("x"), op.getDouble("y")));
                view.testReply(id, "", Boolean.toString(scroll != null &&
                        (scroll.canScrollHorizontally(1) || scroll.canScrollVertically(1))));
                return;
            }
            case "hold-scroll": {
                float[] p = window(op.getDouble("x"), op.getDouble("y"));
                View scroll = scrollAt(view, p);
                if (scroll == null) throw new IllegalArgumentException("no scroll view under the finger");
                long down = SystemClock.uptimeMillis();
                touch(down, MotionEvent.ACTION_DOWN, p);
                int x = scroll.getScrollX(), y = scroll.getScrollY();
                scroll.postOnAnimation(new Runnable() {
                    int frames, drift;

                    @Override
                    public void run() {
                        drift = Math.max(drift, Math.max(Math.abs(scroll.getScrollX() - x), Math.abs(scroll.getScrollY() - y)));
                        if (++frames < 20) {
                            scroll.postOnAnimation(this);
                            return;
                        }
                        // The finger lifts where it held, and the reply waits for what the release posts, such as a click.
                        touch(down, MotionEvent.ACTION_UP, p);
                        int reply = drift;
                        scroll.post(() -> view.testReply(id, "", Integer.toString(reply)));
                    }
                });
                return;
            }
            case "scroll": {
                float[] from = window(op.getDouble("x"), op.getDouble("y"));
                float d = view.density();
                float dx = Math.round(op.getDouble("dx") * d), dy = Math.round(op.getDouble("dy") * d);
                from[0] = Math.round(from[0]);
                from[1] = Math.round(from[1]);
                List<float[]> points = new ArrayList<>();
                points.add(from);
                // A scroll view that holds the finger itself loses the touch slop, but one that takes it over from a view inside loses the whole move that passes the slop. A first move just past it costs the same on every drag, so ScrollIntoView learns what to add and stops where it should.
                float first = ViewConfiguration.get(view.getContext()).getScaledTouchSlop() + 1, far = Math.max(Math.abs(dx), Math.abs(dy));
                if (far > first) points.add(new float[] {from[0] - Math.round(dx * first / far), from[1] - Math.round(dy * first / far)});
                points.add(new float[] {from[0] - dx, from[1] - dy});
                finger(id, points, true, 10f, 100);
                return;
            }
            case "wheel": {
                wheel(id, op);
                return;
            }
            case "pinch": {
                JSONArray path = op.getJSONArray("scales");
                float[] scales = new float[path.length()];
                for (int i = 0; i < scales.length; i++) scales[i] = (float) path.getDouble(i);
                pinchScales(id, window(op.getDouble("x"), op.getDouble("y")), scales);
                return;
            }
            case "type":
                type(op.getString("text"));
                break;
            case "compose":
                compose(op.getString("text"), false);
                break;
            case "commit":
                compose(op.getString("text"), true);
                break;
            case "key":
                key(op.getJSONArray("parts"));
                view.whenKeysIdle(() -> view.testReply(id, "", ""));
                return;
            case "key-down":
            case "key-up":
                heldKeys.key(activity(), view.inputGate, op.getString("key"), op.getString("op").equals("key-down"));
                view.whenKeysIdle(() -> view.testReply(id, "", ""));
                return;
            case "key-code-down":
            case "key-code-up": {
                // A physical position: the key code the US layout's key there has, or the position's own where it names another position's, and the position's scan code.
                String name = op.getString("key");
                int code = op.optInt("keycode", 0);
                if (code == 0) code = keyCode(name.toLowerCase());
                heldKeys.key(activity(), view.inputGate, code, op.getInt("scan"), name, op.getString("op").equals("key-code-down"));
                view.whenKeysIdle(() -> view.testReply(id, "", ""));
                return;
            }
            case "blur-window":
                blurWindow(id);
                return;
            case "select-range": {
                View focused = activity().getCurrentFocus();
                if (!(focused instanceof InputField)) throw new IllegalStateException("no text field has the keyboard focus");
                InputField field = (InputField) focused;
                EditorInfo info = new EditorInfo();
                InputConnection connection = field.onCreateInputConnection(info);
                if (connection == null || !connection.setSelection(op.getInt("start"), op.getInt("end"))) {
                    throw new IllegalStateException("the focused field refused its native selection");
                }
                view.testReply(id, "", new JSONObject().put("Start", field.getSelectionStart()).put("End", field.getSelectionEnd()).toString());
                return;
            }
            case "edit-menu": {
                // The visible items of the floating edit menu a text field opened (InputField.openEditMenu), by name.
                JSONArray items = new JSONArray();
                ActionMode mode = editMenu(activity().getWindow().getDecorView());
                if (mode != null) {
                    Menu menu = mode.getMenu();
                    for (int i = 0; i < menu.size(); i++) {
                        MenuItem item = menu.getItem(i);
                        String name = editMenuItemName(item.getItemId());
                        if (item.isVisible() && name != null) items.put(name);
                    }
                }
                view.testReply(id, "", items.toString());
                return;
            }
            case "edit-menu-choose": {
                ActionMode mode = editMenu(activity().getWindow().getDecorView());
                if (mode == null) throw new IllegalStateException("no edit menu is open");
                Menu menu = mode.getMenu();
                MenuItem chosen = null;
                for (int i = 0; i < menu.size(); i++) {
                    MenuItem item = menu.getItem(i);
                    if (op.getString("item").equals(editMenuItemName(item.getItemId()))) chosen = item;
                }
                if (chosen == null || !chosen.isVisible()) throw new IllegalStateException("the edit menu does not offer " + op.getString("item"));
                view.inputGate.enterScripted();
                try {
                    menu.performIdentifierAction(chosen.getItemId(), 0);
                } finally {
                    view.inputGate.leaveScripted();
                }
                break;
            }
            case "copy-selection": {
                Selection selected = (Selection) field(view, "selection");
                if (selected == null || selected.isEmpty()) throw new IllegalStateException("no native text selection");
                selected.copy();
                break;
            }
            case "editor-action": {
                View focused = activity().getCurrentFocus();
                EditorInfo info = new EditorInfo();
                InputConnection connection = focused == null ? null : focused.onCreateInputConnection(info);
                if (connection == null) throw new IllegalStateException("no focused input connection");
                view.inputGate.enterScripted();
                try {
                    if (op.optBoolean("hardware")) {
                        // Enter delivered to the field by an IME, after the root's hardware-key stage.
                        long now = SystemClock.uptimeMillis();
                        int meta = op.optBoolean("shift") ? KeyEvent.META_SHIFT_ON | KeyEvent.META_SHIFT_LEFT_ON : 0;
                        focused.dispatchKeyEvent(new KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_ENTER, 0, meta));
                        focused.dispatchKeyEvent(new KeyEvent(now, now, KeyEvent.ACTION_UP, KeyEvent.KEYCODE_ENTER, 0, meta));
                    } else {
                        connection.performEditorAction(info.imeOptions & EditorInfo.IME_MASK_ACTION);
                    }
                } finally {
                    view.inputGate.leaveScripted();
                }
                break;
            }
            case "back":
                view.inputGate.enterScripted();
                try {
                    view.back();
                } finally {
                    view.inputGate.leaveScripted();
                }
                break;
            case "answer": {
                int alert = op.getInt("id");
                view.inputGate.enterScripted();
                try {
                    if (op.has("text")) {
                        Alert a = view.alerts.get(alert);
                        if (a == null || a.field == null) throw new IllegalStateException("alert " + alert + " shows no text field");
                        a.field.setText(op.getString("text"));
                    }
                    answer(alert, op.getInt("index"));
                } finally {
                    view.inputGate.leaveScripted();
                }
                // The dialog calls its listener from its handler: the reply
                // waits for the answer, which then reaches the app first.
                long until = SystemClock.uptimeMillis() + 2000;
                Runnable[] check = new Runnable[1];
                check[0] = () -> {
                    if (view.alerts.get(alert) != null && SystemClock.uptimeMillis() < until) {
                        ui.postDelayed(check[0], 16);
                    } else {
                        view.testReply(id, "", "");
                    }
                };
                ui.post(check[0]);
                return;
            }
            case "pick-images": {
                // Prepares the files at paths as the photo picker's images, off the UI thread as a pick does, and answers with EventPick's data.
                JSONArray paths = op.getJSONArray("paths");
                List<android.net.Uri> uris = new ArrayList<>();
                for (int i = 0; i < paths.length(); i++) uris.add(android.net.Uri.fromFile(new java.io.File(paths.getString(i))));
                Services.Pick pick = new Services.Pick(0, uris.size(), op.optInt("maxDimension"), 0, true);
                Context context = view.getContext().getApplicationContext();
                new Thread(() -> view.testReply(id, "", Services.prepare(context, uris, pick, false)), "nsgo-pick").start();
                return;
            }
            case "select-tab":
                view.inputGate.enterScripted();
                try {
                    view.selectTestTab(op.getInt("id"), op.getInt("index"));
                } finally {
                    view.inputGate.leaveScripted();
                }
                break;
            case "end-web-process":
                view.endTestWebProcess(op.getInt("id"));
                break;
            case "recreate-activity":
                activity().recreate();
                break;
            case "recording-probe": {
                int descriptors = 0;
                String directory = new java.io.File(view.getContext().getFilesDir(), "recordings").getCanonicalPath() + "/";
                java.io.File[] fds = new java.io.File("/proc/self/fd").listFiles();
                if (fds != null) for (java.io.File fd : fds) {
                    try {
                        if (fd.getCanonicalPath().startsWith(directory)) descriptors++;
                    } catch (IOException ignored) {}
                }
                boolean notification = false;
                android.app.NotificationManager notifications = view.getContext().getSystemService(android.app.NotificationManager.class);
                for (android.service.notification.StatusBarNotification n : notifications.getActiveNotifications()) {
                    if ("nsgo.recording".equals(n.getNotification().getChannelId())) notification = true;
                }
                view.testReply(id, "", new JSONObject().put("notification", notification)
                        .put("descriptors", descriptors).put("pssKB", android.os.Debug.getPss())
                        .put("visible", activity().getWindow().getDecorView().getWindowVisibility() == View.VISIBLE).toString());
                return;
            }
            case "system-bars":
                view.testReply(id, "", systemBars());
                return;
            case "view-metrics": {
                JSONArray metrics = new JSONArray();
                int[] origin = new int[2];
                view.getLocationInWindow(origin);
                viewMetrics(view, op, origin, metrics);
                view.testReply(id, "", metrics.toString());
                return;
            }
            case "placed-views":
                view.testReply(id, "", placedViews(op.getJSONArray("ids")).toString());
                return;
            case "tab-badge":
                view.testReply(id, "", tabBadge(op.getInt("index")));
                return;
            case "text-cache-surface": {
                NsgoEngine engine = (NsgoEngine) field(view, "engine");
                if (op.optBoolean("remove")) engine.text.removeSurface(op.getInt("surface"));
                else engine.text.registerSurface(op.getInt("surface"), (float) op.getDouble("density"));
                break;
            }
            case "text-cache-engine-close": {
                // Use a separate engine so shutting it down cannot end the test's process.
                NsgoEngine isolated = new NsgoEngine(view.getContext().getApplicationContext());
                byte[] request = Base64.decode(op.getString("request"), Base64.DEFAULT);
                try {
                    byte[] before = isolated.text.request(request);
                    if (before.length < 10 || before[9] != 0) throw new IllegalStateException("isolated prepare failed");
                    isolated.destroy();
                    isolated.destroy();
                    isolated.text.registerSurface(0, view.density());
                    byte[] after = isolated.text.request(request);
                    if (after.length < 10 || after[9] != 1) throw new IllegalStateException("destroyed engine retained text");
                } finally {
                    isolated.destroy();
                }
                break;
            }
            case "screenshot":
                screenshot(id, 3);
                return;
            case "signature":
                view.testReply(id, "", signature());
                return;
            case "canvas-images":
                view.testReply(id, "", new JSONObject()
                        .put("count", view.canvasImages.size())
                        .put("ready", view.canvasImages.ready(op.getString("key"))).toString());
                return;
            case "detach-view":
                view.detachFromEngine();
                view.testReply(id, "", viewState().toString());
                return;
            case "reattach-view":
                view.attachToEngine((NsgoEngine) field(view, "engine"));
                break;
            case "background-video-playback": {
                boolean enabled = op.getBoolean("enabled");
                if (op.optBoolean("hostOwned")) asHostOwned(() -> view.setBackgroundVideoPlaybackEnabled(enabled));
                else view.setBackgroundVideoPlaybackEnabled(enabled);
                break;
            }
            case "background-audio-playback": {
                view.setBackgroundAudioPlaybackEnabled(op.getBoolean("enabled"));
                break;
            }
            case "media-playback-service":
                view.testReply(id, "", MediaPlaybackService.probe(view.engine()));
                return;
            case "view-visibility":
                view.setVisibility(op.getBoolean("visible") ? View.VISIBLE : View.INVISIBLE);
                break;
            case "remove-view-from-window": {
                if (!view.isAttachedToWindow()) throw new IllegalStateException("view has no window");
                ViewGroup parent = (ViewGroup) view.getParent();
                viewParent = parent;
                asHostOwned(() -> parent.removeView(view));
                if (view.isAttachedToWindow()) throw new IllegalStateException("view still has a window");
                break;
            }
            case "return-view-to-window":
                viewParent.addView(view);
                viewParent = null;
                break;
            case "widget-pin":
                view.testReply(id, "", Boolean.toString(AppWidgets.pin(activity(),op.getString("kind"))));
                return;
            case "widget-probe":
                view.testReply(id, "", AppWidgets.probe(activity(),op.getString("kind")).toString());
                return;
            case "view-state":
                view.testReply(id, "", viewState().toString());
                return;
            default:
                throw new IllegalArgumentException("unknown step " + op);
        }
        view.testReply(id, "", "");
    }

    /** Returns the edit menu a text field under v has open, or null. */
    private static ActionMode editMenu(View v) throws Exception {
        if (v instanceof InputField) {
            ActionMode mode = (ActionMode) field(v, "editMenu");
            if (mode != null) return mode;
        }
        if (v instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) v;
            for (int i = 0; i < group.getChildCount(); i++) {
                ActionMode mode = editMenu(group.getChildAt(i));
                if (mode != null) return mode;
            }
        }
        return null;
    }

    /** Names an edit menu item as tests ask for it. */
    private static String editMenuItemName(int itemId) {
        if (itemId == android.R.id.cut) return "cut";
        if (itemId == android.R.id.copy) return "copy";
        if (itemId == android.R.id.paste) return "paste";
        if (itemId == android.R.id.selectAll) return "selectAll";
        return null;
    }

    /** Reads owner's field name, declared on its class or a superclass, as NsgoView subclasses its node views to draw their decoration. */
    private static Object field(Object owner, String name) throws Exception {
        for (Class<?> c = owner.getClass(); c != null; c = c.getSuperclass()) {
            try {
                java.lang.reflect.Field field = c.getDeclaredField(name);
                field.setAccessible(true);
                return field.get(owner);
            } catch (NoSuchFieldException e) {
                // Look in the superclass.
            }
        }
        throw new NoSuchFieldException(name + " in " + owner.getClass().getName());
    }

    /** Runs action as an embedding host's view would, whose engine the host owns, without changing who stops the test engine. */
    private void asHostOwned(Runnable action) throws Exception {
        java.lang.reflect.Field ownsEngine = NsgoView.class.getDeclaredField("ownsEngine");
        ownsEngine.setAccessible(true);
        boolean owned = ownsEngine.getBoolean(view);
        ownsEngine.setBoolean(view, false);
        try {
            action.run();
        } finally {
            ownsEngine.setBoolean(view, owned);
        }
    }

    /** Reads the real native tree, including while its Go graph is detached. */
    private JSONObject viewState() throws Exception {
        android.util.SparseArray<?> nodes = (android.util.SparseArray<?>) field(view, "nodes");
        JSONArray text = new JSONArray(), inputs = new JSONArray();
        int drawings = 0;
        for (int i = 0; i < nodes.size(); i++) {
            Object node = nodes.valueAt(i);
            Object value = field(node, "text");
            if (value instanceof String) text.put(value);
            Object input = field(node, "field");
            if (input instanceof android.widget.EditText) inputs.put(((android.widget.EditText) input).getText().toString());
            Object canvas = field(node, "canvas");
            if (canvas != null && field(canvas, "ops") != null) drawings++;
        }
        NsgoEngine engine = (NsgoEngine) field(view, "engine");
        return new JSONObject().put("nodes", nodes.size()).put("children", view.getChildCount())
                .put("alive", engine != null && engine.isAlive()).put("text", text).put("inputs", inputs)
                .put("drawings", drawings).put("awake", view.getKeepScreenOn())
                .put("displayHolds", ((java.util.Set<?>) field(view, "displayHolds")).size());
    }

    private void touch(long down, int action, float[] p) {
        touch(down, SystemClock.uptimeMillis(), action, p, 0);
    }

    /** A touch stamped at time, so a velocity read from it does not depend on when a loaded device runs the post that sends it. */
    private void touch(long down, long time, int action, float[] p) {
        touch(down, time, action, p, 0);
    }

    /** A touch stamped at time with the meta state of the modifier keys held. */
    private void touch(long down, long time, int action, float[] p, int meta) {
        view.inputGate.enterScripted();
        try {
            MotionEvent e = MotionEvent.obtain(down, time, action, p[0], p[1], meta);
            e.setSource(InputDevice.SOURCE_TOUCHSCREEN);
            activity().dispatchTouchEvent(e);
            e.recycle();
        } finally {
            view.inputGate.leaveScripted();
        }
    }

    /**
     * A finger along points: it rests hold ms where it lands, moves stepPts points a frame, and rests still before it lifts when rest is set. Drags rest, so they end without a fling; swipes lift while moving, so they fling.
     */
    private void finger(int id, List<float[]> points, boolean rest, float stepPts, long hold) {
        if (points.isEmpty()) {
            view.testReply(id, "an empty drag", "");
            return;
        }
        long down = SystemClock.uptimeMillis();
        List<float[]> moves = new ArrayList<>();
        float step = Math.max(stepPts, 1f) * view.density();
        for (int i = 1; i < points.size(); i++) {
            float[] a = points.get(i - 1), b = points.get(i);
            int n = (int) (Math.max(Math.abs(b[0] - a[0]), Math.abs(b[1] - a[1])) / step) + 1;
            for (int k = 1; k <= n; k++) {
                float f = (float) k / n;
                moves.add(new float[] {a[0] + (b[0] - a[0]) * f, a[1] + (b[1] - a[1]) * f});
            }
        }
        float[] last = points.get(points.size() - 1);
        if (rest) for (int i = 0; i < 6; i++) moves.add(last);
        touch(down, MotionEvent.ACTION_DOWN, points.get(0));
        long at = hold;
        for (float[] p : moves) {
            long time = down + at;
            ui.postDelayed(() -> touch(down, time, MotionEvent.ACTION_MOVE, p), at);
            at += 16;
        }
        long up = down + at;
        ui.postDelayed(() -> {
            touch(down, up, MotionEvent.ACTION_UP, last);
            view.testReply(id, "", "");
        }, at);
    }

    /**
     * Dispatches ACTION_SCROLL generic motion event(s) with a mouse's or a touchpad's source. Android sends a mouse's to the view under the pointer, but a touchpad's to the focused view, as SOURCE_TOUCHPAD is a position, not a place on the screen. Android 14's own touchpad driver sends neither for two fingers: they come as a mouse's touch, classified as a two-finger swipe.
     */
    private void wheel(int id, JSONObject op) throws Exception {
        float[] p = window(op.getDouble("x"), op.getDouble("y"));
        boolean touchpad = op.optBoolean("touchpad");
        int source = touchpad ? InputDevice.SOURCE_TOUCHPAD : InputDevice.SOURCE_MOUSE;
        int meta = metaOf(op.optJSONObject("modifiers"));
        JSONArray steps = op.optJSONArray("steps");
        if (steps == null) {
            dispatchScroll(SystemClock.uptimeMillis(), p, source,
                    (float) op.optDouble("h", 0), (float) op.optDouble("v", 0), meta);
            view.testReply(id, "", "");
            return;
        }
        long base = SystemClock.uptimeMillis();
        long delay = 0;
        for (int i = 0; i < steps.length(); i++) {
            JSONObject s = steps.getJSONObject(i);
            float h = (float) s.optDouble("h", 0);
            float v = (float) s.optDouble("v", 0);
            long stepDelay = delay;
            long eventTime = base + stepDelay;
            boolean last = i == steps.length() - 1;
            ui.postDelayed(() -> {
                dispatchScroll(eventTime, p, source, h, v, meta);
                if (last) view.testReply(id, "", "");
            }, stepDelay);
            delay += Math.max(s.optLong("dt", 16), 1);
        }
    }

    private void dispatchScroll(long time, float[] p, int source, float hscroll, float vscroll, int meta) {
        MotionEvent.PointerProperties[] props = new MotionEvent.PointerProperties[] {new MotionEvent.PointerProperties()};
        props[0].id = 0;
        props[0].toolType = MotionEvent.TOOL_TYPE_MOUSE;
        MotionEvent.PointerCoords[] coords = new MotionEvent.PointerCoords[] {new MotionEvent.PointerCoords()};
        coords[0].x = p[0];
        coords[0].y = p[1];
        coords[0].setAxisValue(MotionEvent.AXIS_HSCROLL, hscroll);
        coords[0].setAxisValue(MotionEvent.AXIS_VSCROLL, vscroll);
        MotionEvent e = MotionEvent.obtain(time, time, MotionEvent.ACTION_SCROLL, 1, props, coords,
                meta, 0, 1f, 1f, 0, 0, source, 0);
        view.inputGate.enterScripted();
        try {
            activity().dispatchGenericMotionEvent(e);
        } finally {
            view.inputGate.leaveScripted();
            e.recycle();
        }
    }

    /** When the touch the "motion" steps send went down, and when their last event was. */
    private long motionDown, motionLast;

    /** Dispatches one event of a finger's or a mouse's touch, or of a mouse's hover, with every pointer down at its place. It happens now, or "after" milliseconds after the last one, however long the steps take. */
    private void motion(JSONObject op) throws JSONException {
        int action = op.getInt("action");
        boolean mouse = op.optBoolean("mouse");
        long now = op.has("after") ? motionLast + op.getLong("after") : SystemClock.uptimeMillis();
        motionLast = now;
        if (action == MotionEvent.ACTION_DOWN) motionDown = now;
        MotionEvent e = pointersEvent(motionDown, now, action | op.optInt("index") << MotionEvent.ACTION_POINTER_INDEX_SHIFT,
                op.getJSONArray("pointers"), op.optInt("buttons"), mouse);
        view.inputGate.enterScripted();
        try {
            if (action == MotionEvent.ACTION_HOVER_ENTER || action == MotionEvent.ACTION_HOVER_MOVE || action == MotionEvent.ACTION_HOVER_EXIT) {
                activity().dispatchGenericMotionEvent(e);
            } else {
                activity().dispatchTouchEvent(e);
            }
        } finally {
            view.inputGate.leaveScripted();
            e.recycle();
        }
    }

    /** An event of the pointers at, each at its ID, X and Y in points. */
    private MotionEvent pointersEvent(long down, long time, int action, JSONArray at, int buttons, boolean mouse) throws JSONException {
        MotionEvent.PointerProperties[] props = new MotionEvent.PointerProperties[at.length()];
        MotionEvent.PointerCoords[] coords = new MotionEvent.PointerCoords[at.length()];
        for (int i = 0; i < at.length(); i++) {
            JSONObject pointer = at.getJSONObject(i);
            props[i] = new MotionEvent.PointerProperties();
            props[i].id = pointer.getInt("ID");
            props[i].toolType = mouse ? MotionEvent.TOOL_TYPE_MOUSE : MotionEvent.TOOL_TYPE_FINGER;
            float[] p = window(pointer.getDouble("X"), pointer.getDouble("Y"));
            coords[i] = new MotionEvent.PointerCoords();
            coords[i].x = p[0];
            coords[i].y = p[1];
            coords[i].pressure = coords[i].size = 1;
        }
        return MotionEvent.obtain(down, time, action, at.length(), props, coords, 0, buttons, 1, 1, 0, 0,
                mouse ? InputDevice.SOURCE_MOUSE : InputDevice.SOURCE_TOUCHSCREEN, 0);
    }

    /**
     * Dispatches a touch of several fingers, a frame every 16 ms: each frame lists the fingers
     * down with their ids, at most one of them landed or lifted since the last, and the fingers
     * of the last frame lift in turn.
     */
    private void fingers(int id, JSONArray frames) throws JSONException {
        long down = SystemClock.uptimeMillis();
        long at = 0;
        List<MotionEvent> events = new ArrayList<>();
        JSONArray before = new JSONArray();
        for (int i = 0; i < frames.length(); i++, at += 16) {
            JSONArray frame = frames.getJSONArray(i);
            int landed = missing(frame, before), lifted = missing(before, frame);
            if (landed >= 0) {
                events.add(pointersEvent(down, down + at, frame.length() == 1 ? MotionEvent.ACTION_DOWN
                        : MotionEvent.ACTION_POINTER_DOWN | landed << MotionEvent.ACTION_POINTER_INDEX_SHIFT, frame, 0, false));
            } else if (lifted >= 0) {
                events.add(pointersEvent(down, down + at,
                        MotionEvent.ACTION_POINTER_UP | lifted << MotionEvent.ACTION_POINTER_INDEX_SHIFT, before, 0, false));
            } else {
                events.add(pointersEvent(down, down + at, MotionEvent.ACTION_MOVE, frame, 0, false));
            }
            before = frame;
        }
        for (; before.length() > 0; at += 16) {
            events.add(pointersEvent(down, down + at, before.length() == 1 ? MotionEvent.ACTION_UP : MotionEvent.ACTION_POINTER_UP, before, 0, false));
            before.remove(0);
        }
        for (MotionEvent e : events) {
            ui.postDelayed(() -> {
                view.inputGate.enterScripted();
                try {
                    activity().dispatchTouchEvent(e);
                } finally {
                    view.inputGate.leaveScripted();
                    e.recycle();
                }
            }, e.getEventTime() - down);
        }
        ui.postDelayed(() -> view.testReply(id, "", ""), at);
    }

    /** The index in fingers of one that others has not, or -1. */
    private static int missing(JSONArray fingers, JSONArray others) throws JSONException {
        for (int i = 0; i < fingers.length(); i++) {
            boolean found = false;
            for (int k = 0; k < others.length(); k++) {
                found |= others.getJSONObject(k).getInt("ID") == fingers.getJSONObject(i).getInt("ID");
            }
            if (!found) return i;
        }
        return -1;
    }

    private static int metaOf(JSONObject mods) {
        int meta = 0;
        if (mods != null) {
            if (mods.optBoolean("Control")) meta |= KeyEvent.META_CTRL_ON | KeyEvent.META_CTRL_LEFT_ON;
            if (mods.optBoolean("Shift")) meta |= KeyEvent.META_SHIFT_ON | KeyEvent.META_SHIFT_LEFT_ON;
            if (mods.optBoolean("Alt")) meta |= KeyEvent.META_ALT_ON | KeyEvent.META_ALT_LEFT_ON;
            if (mods.optBoolean("Platform")) meta |= KeyEvent.META_META_ON;
        }
        return meta;
    }

    /** Two fingers, with their distance relative to where they started. */
    private void pinchScales(int id, float[] center, float[] scales) {
        if (scales.length == 0) {
            view.testReply(id, "", "");
            return;
        }
        MotionEvent.PointerProperties[] fingers = new MotionEvent.PointerProperties[2];
        MotionEvent.PointerCoords[] points = new MotionEvent.PointerCoords[2];
        for (int i = 0; i < fingers.length; i++) {
            fingers[i] = new MotionEvent.PointerProperties();
            fingers[i].id = i;
            fingers[i].toolType = MotionEvent.TOOL_TYPE_FINGER;
            points[i] = new MotionEvent.PointerCoords();
            points[i].y = center[1];
            points[i].pressure = points[i].size = 1;
        }
        float minScale = 1;
        for (float scale : scales) {
            if (!Float.isFinite(scale) || scale <= 0) {
                view.testReply(id, "pinch scales must be positive and finite", "");
                return;
            }
            minScale = Math.min(minScale, scale);
        }
        // Land near the center so hit testing can find a small target.
        // Spread past the recognizer's minimum before applying the scales.
        float landingRadius = 16 * view.density();
        ViewConfiguration config = ViewConfiguration.get(view.getContext());
        int minSpan;
        if (Build.VERSION.SDK_INT >= 29) {
            minSpan = config.getScaledMinimumScalingSpan();
        } else {
            int dimen = view.getResources().getIdentifier("config_minScalingSpan", "dimen", "android");
            minSpan = dimen == 0 ? 0 : view.getResources().getDimensionPixelSize(dimen);
        }
        float baselineRadius = (Math.max(minSpan / 2f, landingRadius) + 2 * config.getScaledTouchSlop()) / minScale;
        long down = SystemClock.uptimeMillis();
        class Gesture {
            void send(int action, int count, float radius) {
                points[0].x = center[0] - radius;
                points[1].x = center[0] + radius;
                MotionEvent e = MotionEvent.obtain(down, SystemClock.uptimeMillis(), action, count,
                        fingers, points, 0, 0, 1, 1, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0);
                view.inputGate.enterScripted();
                try {
                    activity().dispatchTouchEvent(e);
                } finally {
                    view.inputGate.leaveScripted();
                    e.recycle();
                }
            }
        }
        Gesture gesture = new Gesture();
        int second = 1 << MotionEvent.ACTION_POINTER_INDEX_SHIFT;
        gesture.send(MotionEvent.ACTION_DOWN, 1, landingRadius);
        gesture.send(MotionEvent.ACTION_POINTER_DOWN | second, 2, landingRadius);
        ui.postDelayed(() -> gesture.send(MotionEvent.ACTION_MOVE, 2, baselineRadius), 32);
        long delay = 64;
        for (float scale : scales) {
            ui.postDelayed(() -> gesture.send(MotionEvent.ACTION_MOVE, 2, baselineRadius * scale), delay);
            delay += 32;
        }
        ui.postDelayed(() -> {
            float radius = baselineRadius * scales[scales.length - 1];
            gesture.send(MotionEvent.ACTION_POINTER_UP | second, 2, radius);
            gesture.send(MotionEvent.ACTION_UP, 1, radius);
            view.testReply(id, "", "");
        }, delay);
    }

    /** The innermost native scroll view containing a point in the window. */
    private static View scrollAt(View v, float[] p) {
        if (v.getVisibility() != View.VISIBLE) return null;
        int[] at = new int[2];
        v.getLocationInWindow(at);
        if (p[0] < at[0] || p[1] < at[1] || p[0] >= at[0] + v.getWidth() || p[1] >= at[1] + v.getHeight()) return null;
        if (v instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) v;
            for (int i = group.getChildCount() - 1; i >= 0; i--) {
                View scroll = scrollAt(group.getChildAt(i), p);
                if (scroll != null) return scroll;
            }
        }
        return v instanceof Scrolling.Scroller ? v : null;
    }

    /** Types text as a keyboard's keys, or commits what no key types. */
    private void type(String text) {
        Activity a = activity();
        KeyCharacterMap keys = KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD);
        view.inputGate.enterScripted();
        try {
            for (int i = 0; i < text.length(); ) {
                int cp = text.codePointAt(i);
                String s = new String(Character.toChars(cp));
                i += s.length();
                KeyEvent[] events = cp == '\n' ? null : keys.getEvents(s.toCharArray());
                if (cp == '\n') {
                    pressKey(KeyEvent.KEYCODE_ENTER, heldKeys.modifiers());
                } else if (events != null) {
                    for (KeyEvent e : events) a.dispatchKeyEvent(e);
                } else {
                    View f = a.getCurrentFocus();
                    InputConnection ic = f == null ? null : f.onCreateInputConnection(new EditorInfo());
                    if (ic != null) ic.commitText(s, 1);
                }
            }
        } finally {
            view.inputGate.leaveScripted();
        }
    }

    /**
     * Composes text in the focused field through its InputConnection, as an
     * input method does, or commits it; composing nothing ends the
     * composition.
     */
    private void compose(String text, boolean commit) {
        View f = activity().getCurrentFocus();
        InputConnection ic = f == null ? null : f.onCreateInputConnection(new EditorInfo());
        if (ic == null) throw new IllegalStateException("no field has the keyboard");
        view.inputGate.enterScripted();
        try {
            ic.beginBatchEdit();
            if (commit) {
                ic.commitText(text, 1);
            } else if (text.isEmpty()) {
                ic.setComposingText("", 1);
                ic.finishComposingText();
            } else {
                ic.setComposingText(text, 1);
            }
            ic.endBatchEdit();
        } finally {
            view.inputGate.leaveScripted();
        }
    }

    /** Reports the window's actual bar visibility, insets, and swipe behavior. */
    private String systemBars() throws JSONException {
        if (Build.VERSION.SDK_INT < 30) return "";
        WindowInsets insets = view.getRootWindowInsets();
        WindowInsetsController controller = view.getWindowInsetsController();
        if (insets == null || controller == null) return "{}";
        Insets safe = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
        float density = view.density();
        return new JSONObject()
                .put("ready", true)
                .put("status", insets.isVisible(WindowInsets.Type.statusBars()))
                .put("navigation", insets.isVisible(WindowInsets.Type.navigationBars()))
                .put("transient", controller.getSystemBarsBehavior() == WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE)
                .put("safe", new JSONObject().put("Top", safe.top / density).put("Right", safe.right / density)
                        .put("Bottom", safe.bottom / density).put("Left", safe.left / density)).toString();
    }

    private static TabBar findTabBar(View root) {
        if (root instanceof TabBar) return (TabBar) root;
        if (root instanceof ViewGroup) {
            ViewGroup group = (ViewGroup) root;
            for (int i = 0; i < group.getChildCount(); i++) {
                TabBar tab = findTabBar(group.getChildAt(i));
                if (tab != null) return tab;
            }
        }
        return null;
    }

    private String tabBadge(int index) throws JSONException {
        TabBar bar = findTabBar(view);
        if (bar == null || index < 0 || index >= bar.getChildCount()) return "{}";
        LinearLayout item = (LinearLayout) bar.getChildAt(index);
        FrameLayout pill = (FrameLayout) item.getChildAt(0);
        TextView mark = (TextView) pill.getChildAt(1);
        return new JSONObject().put("item", System.identityHashCode(item))
                .put("shown", mark.getVisibility() == View.VISIBLE).put("text", mark.getText().toString())
                .put("description", item.getContentDescription().toString()).toString();
    }

    static int keyCode(String name) {
        switch (name) {
            case "shift": return KeyEvent.KEYCODE_SHIFT_LEFT;
            case "mod": case "ctrl": case "control": return KeyEvent.KEYCODE_CTRL_LEFT;
            case "alt": case "option": return KeyEvent.KEYCODE_ALT_LEFT;
            case "meta": case "super": case "cmd": case "command": return KeyEvent.KEYCODE_META_LEFT;
            case "enter": case "return": return KeyEvent.KEYCODE_ENTER;
            case "backspace": return KeyEvent.KEYCODE_DEL;
            case "delete": return KeyEvent.KEYCODE_FORWARD_DEL;
            case "escape": return KeyEvent.KEYCODE_ESCAPE;
            case "tab": return KeyEvent.KEYCODE_TAB;
            case "space": return KeyEvent.KEYCODE_SPACE;
            case "+": return KeyEvent.KEYCODE_NUMPAD_ADD;
            case "left": return KeyEvent.KEYCODE_DPAD_LEFT;
            case "right": return KeyEvent.KEYCODE_DPAD_RIGHT;
            case "up": return KeyEvent.KEYCODE_DPAD_UP;
            case "down": return KeyEvent.KEYCODE_DPAD_DOWN;
            case "home": return KeyEvent.KEYCODE_MOVE_HOME;
            case "end": return KeyEvent.KEYCODE_MOVE_END;
            default:
                if (name.matches("f([1-9]|1[0-2])")) return KeyEvent.KEYCODE_F1 + Integer.parseInt(name.substring(1)) - 1;
                if (name.length() == 1) {
                    char c = name.charAt(0);
                    if (c >= 'a' && c <= 'z') return KeyEvent.KEYCODE_A + (c - 'a');
                    if (c >= '0' && c <= '9') return KeyEvent.KEYCODE_0 + (c - '0');
                }
                throw new IllegalArgumentException("unknown key " + name);
        }
    }

    /** Presses the parsed modifiers and final key name as a hardware keyboard's. */
    private void key(JSONArray parts) throws JSONException {
        int meta = heldKeys.modifiers();
        for (int i = 0; i < parts.length() - 1; i++) {
            String modifier = parts.getString(i);
            switch (modifier) {
                case "mod": case "ctrl": case "control": meta |= KeyEvent.META_CTRL_ON | KeyEvent.META_CTRL_LEFT_ON; break;
                case "shift": meta |= KeyEvent.META_SHIFT_ON | KeyEvent.META_SHIFT_LEFT_ON; break;
                case "alt": case "option": meta |= KeyEvent.META_ALT_ON | KeyEvent.META_ALT_LEFT_ON; break;
                case "meta": case "super": meta |= KeyEvent.META_META_ON; break;
                default: throw new IllegalArgumentException("unknown modifier " + modifier);
            }
        }
        pressKey(keyCode(parts.getString(parts.length() - 1)), meta);
    }

    private void pressKey(int code, int meta) {
        long now = SystemClock.uptimeMillis();
        Activity a = activity();
        KeyEvent down = new KeyEvent(now, now, KeyEvent.ACTION_DOWN, code, 0, meta, KeyCharacterMap.VIRTUAL_KEYBOARD, 0);
        down.setSource(InputDevice.SOURCE_KEYBOARD);
        KeyEvent up = new KeyEvent(now, now, KeyEvent.ACTION_UP, code, 0, meta, KeyCharacterMap.VIRTUAL_KEYBOARD, 0);
        up.setSource(InputDevice.SOURCE_KEYBOARD);
        // A key with Control is offered to the keymap first, as NsgoView.dispatchKeyEvent offers it before the window's input stage tries it as a shortcut, so a KeyAlways binding takes Control+A before the field selects all. A consumed key is released at once so its consumed state cannot leak into the next test.
        view.inputGate.enterScripted();
        try {
            if ((meta & KeyEvent.META_CTRL_ON) != 0 && view.keyBindingShortcut(down)) {
                view.keyBindingShortcut(up);
                return;
            }
            if ((meta & KeyEvent.META_CTRL_ON) != 0 && a.dispatchKeyShortcutEvent(down)) return;
            if (!a.dispatchKeyEvent(down)) view.searchFocus(down);
            a.dispatchKeyEvent(up);
        } finally {
            view.inputGate.leaveScripted();
        }
    }

    /** Taps the alert's button or list item for the action, or cancels it. */
    private void answer(int id, int index) {
        Alert a = view.alerts.get(id);
        if (a == null) throw new IllegalStateException("no alert " + id + " shows");
        if (index < 0) {
            a.dialog.cancel();
            return;
        }
        // A disabled action, as a required field's while it is empty, takes no press, as a user's would not.
        if (a.buttons != null && index < a.buttons.length) {
            android.widget.Button button = a.dialog.getButton(a.buttons[index]);
            if (!button.isEnabled()) throw new IllegalStateException("the alert's action " + index + " is disabled");
            button.performClick();
            return;
        }
        if (a.cancelIndex >= 0 && index == a.cancelIndex) {
            android.widget.Button button = a.dialog.getButton(android.content.DialogInterface.BUTTON_NEGATIVE);
            if (button != null) {
                if (!button.isEnabled()) throw new IllegalStateException("the alert's action " + index + " is disabled");
                button.performClick();
                return;
            }
        }
        for (int i = 0; i < a.items.length; i++) {
            if (a.items[i] == index) {
                android.widget.ListView list = a.dialog.getListView();
                if (!list.getAdapter().isEnabled(i)) throw new IllegalStateException("the alert's action " + index + " is disabled");
                list.performItemClick(list.getChildAt(i - list.getFirstVisiblePosition()), i, list.getItemIdAtPosition(i));
                return;
            }
        }
        throw new IllegalArgumentException("the alert has no action " + index);
    }

    /** The presented window, including shader and other texture-backed views. */
    private void screenshot(int id, int retries) {
        Window window = activity().getWindow();
        View root = window.getDecorView();
        Bitmap bitmap = Bitmap.createBitmap(Math.max(root.getWidth(), 1), Math.max(root.getHeight(), 1), Bitmap.Config.ARGB_8888);
        try {
            PixelCopy.request(window, bitmap, result -> {
                if (result == PixelCopy.SUCCESS) {
                    ByteArrayOutputStream png = new ByteArrayOutputStream();
                    bitmap.compress(Bitmap.CompressFormat.PNG, 100, png);
                    bitmap.recycle();
                    view.testReply(id, "", Base64.encodeToString(png.toByteArray(), Base64.NO_WRAP));
                } else {
                    bitmap.recycle();
                    if (result == PixelCopy.ERROR_SOURCE_NO_DATA && retries > 0) {
                        root.postOnAnimation(() -> screenshot(id, retries - 1));
                    } else {
                        view.testReply(id, "window screenshot failed: PixelCopy " + result, "");
                    }
                }
            }, ui);
        } catch (IllegalArgumentException e) {
            bitmap.recycle();
            view.testReply(id, "window screenshot failed: " + e.getMessage(), "");
        }
    }

    /**
     * Where every shown view is, how far it scrolled, how opaque it is
     * and which view holds focus: the test compares two of these to see
     * whether anything moved or shifted focus.
     */
    private String signature() {
        Activity a = activity();
        StringBuilder b = new StringBuilder();
        View focused = a.getCurrentFocus();
        b.append("f=").append(focused == null ? 0 : System.identityHashCode(focused)).append(';');
        walk(a.getWindow().getDecorView(), b);
        return Integer.toHexString(b.toString().hashCode());
    }

    private static void walk(View v, StringBuilder b) {
        if (v.getVisibility() != View.VISIBLE) return;
        b.append(v.getLeft()).append(',').append(v.getTop()).append(',')
                .append(v.getTranslationX()).append(',').append(v.getTranslationY()).append(',')
                .append(v.getScrollX()).append(',').append(v.getScrollY()).append(',')
                .append(v.getAlpha()).append(',').append(v.getScaleX()).append(';');
        if (v instanceof ViewGroup) {
            ViewGroup g = (ViewGroup) v;
            for (int i = 0; i < g.getChildCount(); i++) walk(g.getChildAt(i), b);
        }
    }
}
