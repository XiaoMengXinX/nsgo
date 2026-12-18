package android.view;

import android.graphics.Canvas;
import java.util.ArrayList;
import java.util.List;

public class ViewGroup extends View {
    private final List<View> children = new ArrayList<>();
    public boolean clipChildren = true;

    public ViewGroup(String tag, int left, int top, int width, int height) {
        super(tag, left, top, width, height);
    }

    public void addView(View child) {
        children.add(child);
        child.parent = this;
        onViewAdded(child);
    }

    public void onViewAdded(View child) {}
    public void onViewRemoved(View child) {}
    public void onDescendantInvalidated(View child, View target) {}
    public void setClipChildren(boolean value) { clipChildren = value; }

    public void removeAllViews() {
        for (View child : children) {
            child.parent = null;
            onViewRemoved(child);
        }
        children.clear();
    }

    public int getChildCount() { return children.size(); }

    public View getChildAt(int index) { return children.get(index); }

    public boolean getClipChildren() { return clipChildren; }

    public boolean getClipToPadding() { return true; }

    @Override
    public void draw(Canvas canvas) {
        super.draw(canvas);
        for (View child : children) {
            if (child.getVisibility() == VISIBLE) drawChild(canvas, child, 0);
        }
        onDrawForeground(canvas);
    }

    public boolean drawChild(Canvas canvas, View child, long drawingTime) {
        // Mirrors Android HWUI: only dirty children re-record their RenderNode;
        // clean children emit their cached display list directly.
        canvas.drawRenderNode(child.updateDisplayListIfDirty());
        return false;
    }
}
