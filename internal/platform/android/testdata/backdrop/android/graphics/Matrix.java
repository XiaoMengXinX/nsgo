package android.graphics;

public class Matrix {
    private float tx, ty;

    public Matrix() {}

    public Matrix(Matrix src) {
        if (src != null) {
            tx = src.tx;
            ty = src.ty;
        }
    }

    public void set(Matrix src) {
        tx = src.tx;
        ty = src.ty;
    }

    public void reset() {
        tx = 0;
        ty = 0;
    }

    public boolean preTranslate(float dx, float dy) { return postTranslate(dx, dy); }

    public boolean preConcat(Matrix other) { return postConcat(other); }

    public boolean isIdentity() { return tx == 0 && ty == 0; }

    public boolean postTranslate(float dx, float dy) {
        tx += dx;
        ty += dy;
        return true;
    }

    public boolean postConcat(Matrix other) {
        tx += other.tx;
        ty += other.ty;
        return true;
    }

    public boolean invert(Matrix inverse) {
        inverse.tx = -tx;
        inverse.ty = -ty;
        return true;
    }

    public boolean mapRect(RectF rect) {
        return mapRect(rect, rect);
    }

    public boolean mapRect(RectF dst, RectF src) {
        dst.set(src.left + tx, src.top + ty, src.right + tx, src.bottom + ty);
        return true;
    }
}
