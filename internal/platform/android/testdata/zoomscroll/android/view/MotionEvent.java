package android.view;

public final class MotionEvent {
    public static final int ACTION_DOWN = 0;
    public static final int ACTION_UP = 1;
    public static final int ACTION_MOVE = 2;
    public static final int ACTION_CANCEL = 3;
    public static final int ACTION_POINTER_DOWN = 5;
    public static final int ACTION_POINTER_UP = 6;

    private int action;
    private final int actionIndex;
    private final int[] ids;
    private final float[] xs, ys;
    private final long eventTime;

    public MotionEvent(int action, float x, float y, long eventTime) {
        this(action, 0, new float[]{x}, new float[]{y}, eventTime);
    }

    /** An event of several fingers; actionIndex is the one a pointer action names. */
    public MotionEvent(int action, int actionIndex, float[] xs, float[] ys, long eventTime) {
        this(action, actionIndex, null, xs, ys, eventTime);
    }

    public MotionEvent(int action, int actionIndex, int[] ids, float[] xs, float[] ys, long eventTime) {
        this.action = action;
        this.actionIndex = actionIndex;
        this.ids = ids;
        this.xs = xs;
        this.ys = ys;
        this.eventTime = eventTime;
    }

    public static MotionEvent obtain(MotionEvent e) {
        return new MotionEvent(e.action, e.actionIndex, e.ids, e.xs, e.ys, e.eventTime);
    }

    public static MotionEvent obtainNoHistory(MotionEvent e) {
        return new MotionEvent(e.action, e.actionIndex, e.ids, e.xs.clone(), e.ys.clone(), e.eventTime);
    }

    public void offsetLocation(float dx, float dy) {
        for (int i = 0; i < xs.length; i++) {
            xs[i] += dx;
            ys[i] += dy;
        }
    }

    public void setAction(int action) {
        this.action = action;
    }

    public void recycle() {}

    public int getActionMasked() {
        return action;
    }

    public int getActionIndex() {
        return actionIndex;
    }

    public float getX() {
        return xs[0];
    }

    public float getY() {
        return ys[0];
    }

    public float getX(int i) {
        return xs[i];
    }

    public float getY(int i) {
        return ys[i];
    }

    public float getRawX() {
        return xs[0];
    }

    public float getRawY() {
        return ys[0];
    }

    public int getPointerId(int i) {
        return ids == null ? i : ids[i];
    }

    public int findPointerIndex(int id) {
        for (int i = 0; i < xs.length; i++) if (getPointerId(i) == id) return i;
        return -1;
    }

    public int getPointerCount() {
        return xs.length;
    }

    public long getDownTime() {
        return 0;
    }

    public long getEventTime() {
        return eventTime;
    }
}
