package android.graphics.drawable;

import android.graphics.Canvas;
import android.graphics.Rect;

public class Drawable {
    private final Rect bounds = new Rect();
    public int draws;

    public Rect getBounds() { return bounds; }

    public void setBounds(int left, int top, int right, int bottom) {
        bounds.set(left, top, right, bottom);
    }

    public void draw(Canvas canvas) {
        draws++;
    }
}
