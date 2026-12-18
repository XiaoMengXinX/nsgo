package android.graphics;

public class RectF {
    public float left, top, right, bottom;

    public RectF() {}

    public RectF(float left, float top, float right, float bottom) {
        set(left, top, right, bottom);
    }

    public RectF(RectF r) {
        set(r);
    }

    public void set(float left, float top, float right, float bottom) {
        this.left = left;
        this.top = top;
        this.right = right;
        this.bottom = bottom;
    }

    public void set(RectF r) {
        set(r.left, r.top, r.right, r.bottom);
    }

    public void offset(float dx, float dy) {
        left += dx;
        top += dy;
        right += dx;
        bottom += dy;
    }

    public boolean intersect(float left, float top, float right, float bottom) {
        float l = Math.max(this.left, left);
        float t = Math.max(this.top, top);
        float r = Math.min(this.right, right);
        float b = Math.min(this.bottom, bottom);
        if (l < r && t < b) {
            set(l, t, r, b);
            return true;
        }
        return false;
    }

    public void union(float left, float top, float right, float bottom) {
        this.left = Math.min(this.left, left);
        this.top = Math.min(this.top, top);
        this.right = Math.max(this.right, right);
        this.bottom = Math.max(this.bottom, bottom);
    }

    public boolean contains(RectF r) {
        return left < right && top < bottom && left <= r.left && top <= r.top && right >= r.right && bottom >= r.bottom;
    }

    public static boolean intersects(RectF a, RectF b) {
        return a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
    }

    public final float width() { return right - left; }

    public final float height() { return bottom - top; }
}
