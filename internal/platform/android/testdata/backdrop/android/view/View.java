package android.view;

import android.graphics.Canvas;
import android.graphics.Matrix;
import android.graphics.RecordingCanvas;
import android.graphics.RenderNode;
import android.graphics.drawable.Drawable;

public class View {
    public static final int VISIBLE = 0;
    public static final int INVISIBLE = 4;
    public static final int GONE = 8;

    public final String tag;
    public final RenderNode displayList;
    public boolean dirty = true;
    public int left, top, width, height, scrollX, scrollY;
    public int visibility = VISIBLE;
    public float alpha = 1f;
    public float z;
    public final Matrix matrix = new Matrix();
    public Drawable background;
    public boolean clipToOutline;
    public ViewGroup parent;
    public boolean attached = true, onScreen = true;
    public final ViewTreeObserver tree = new ViewTreeObserver();
    public OnAttachStateChangeListener attachment;

    public interface OnAttachStateChangeListener {
        void onViewAttachedToWindow(View v);
        void onViewDetachedFromWindow(View v);
    }
    public void addOnAttachStateChangeListener(OnAttachStateChangeListener listener) { attachment = listener; }
    public void removeOnAttachStateChangeListener(OnAttachStateChangeListener listener) { if (attachment == listener) attachment = null; }
    public boolean isAttachedToWindow() { return attached; }
    public int getWindowVisibility() { return attached ? VISIBLE : GONE; }
    public boolean getGlobalVisibleRect(android.graphics.Rect rect) { return onScreen; }
    public ViewTreeObserver getViewTreeObserver() { return tree; }
    public float getTranslationZ() { return z; }
    public float getElevation() { return 0; }
    public int getLayerType() { return LAYER_TYPE_NONE; }
    public static final int LAYER_TYPE_NONE = 0;

    public View(String tag, int left, int top, int width, int height) {
        this.tag = tag;
        this.left = left;
        this.top = top;
        this.width = width;
        this.height = height;
        this.displayList = new RenderNode("view-" + tag);
    }

    public void invalidate() { dirty = true; }
    public boolean isDirty() { return dirty; }

    public int getLeft() { return left; }
    public int getTop() { return top; }
    public int getWidth() { return width; }
    public int getHeight() { return height; }
    public int getScrollX() { return scrollX; }
    public int getScrollY() { return scrollY; }
    public int getVisibility() { return visibility; }
    public boolean isShown() {
        for (View v = this; v != null; v = v.parent) {
            if (v.visibility != VISIBLE) return false;
        }
        return true;
    }
    public float getAlpha() { return alpha; }
    public float getZ() { return z; }
    public Matrix getMatrix() { return matrix; }
    public Drawable getBackground() { return background; }
    public boolean getClipToOutline() { return clipToOutline; }
    public ViewGroup getParent() { return parent; }
    public View getRootView() { return parent == null ? this : parent.getRootView(); }
    /** Maps view-local coordinates to the root's, as Android does through positions, scrolls and transforms. */
    public void transformMatrixToGlobal(Matrix m) {
        if (parent != null) {
            parent.transformMatrixToGlobal(m);
            m.preTranslate(-parent.scrollX, -parent.scrollY);
        }
        m.preTranslate(left, top);
        m.preConcat(matrix);
    }
    public long getDrawingTime() { return 0; }
    public android.view.animation.Animation getAnimation() { return null; }
    public int getPaddingLeft() { return 0; }
    public int getPaddingTop() { return 0; }
    public int getPaddingRight() { return 0; }
    public int getPaddingBottom() { return 0; }

    public void draw(Canvas canvas) {
        if (background != null) background.draw(canvas);
    }

    public void onDrawForeground(Canvas canvas) {}

    public RenderNode updateDisplayListIfDirty() {
        if (dirty) {
            RecordingCanvas rc = displayList.beginRecording();
            draw(rc);
            displayList.endRecording();
            dirty = false;
        }
        return displayList;
    }
}
