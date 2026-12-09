package android.widget;

import android.content.Context;

public class ScrollView extends FrameLayout {
    public ScrollView(Context context) {
        super(context);
    }

    public void fling(int velocityY) {}

    @Override
    public boolean canScrollVertically(int direction) {
        if (direction == 0 || getChildCount() == 0) return false;
        int extent = Math.max(0, getHeight() - getPaddingTop() - getPaddingBottom());
        int range = getChildAt(0).getHeight() - extent;
        if (range <= 0) return false;
        return direction < 0 ? getScrollY() > 0 : getScrollY() < range;
    }
}
