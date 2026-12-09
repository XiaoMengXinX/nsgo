package android.widget;

import android.content.Context;

public class HorizontalScrollView extends FrameLayout {
    public HorizontalScrollView(Context context) {
        super(context);
    }

    public void fling(int velocityX) {}

    @Override
    public boolean canScrollHorizontally(int direction) {
        if (direction == 0 || getChildCount() == 0) return false;
        int extent = Math.max(0, getWidth() - getPaddingLeft() - getPaddingRight());
        int range = getChildAt(0).getWidth() - extent;
        if (range <= 0) return false;
        return direction < 0 ? getScrollX() > 0 : getScrollX() < range;
    }
}
