package android.graphics;

public class Matrix {
    private float sx = 1f, sy = 1f, tx, ty;

    public Matrix() {}

    public Matrix(Matrix src) {
        if (src != null) {
            sx = src.sx;
            sy = src.sy;
            tx = src.tx;
            ty = src.ty;
        }
    }

    public void set(Matrix src) {
        sx = src.sx;
        sy = src.sy;
        tx = src.tx;
        ty = src.ty;
    }

    public void reset() {
        sx = 1f;
        sy = 1f;
        tx = 0;
        ty = 0;
    }

    public void setScale(float sx, float sy) {
        this.sx = sx;
        this.sy = sy;
        this.tx = 0;
        this.ty = 0;
    }

    public boolean preTranslate(float dx, float dy) {
        tx += sx * dx;
        ty += sy * dy;
        return true;
    }

    public boolean preConcat(Matrix other) {
        tx += sx * other.tx;
        ty += sy * other.ty;
        sx *= other.sx;
        sy *= other.sy;
        return true;
    }

    public boolean isIdentity() { return sx == 1f && sy == 1f && tx == 0 && ty == 0; }

    public boolean postTranslate(float dx, float dy) {
        tx += dx;
        ty += dy;
        return true;
    }

    public boolean postConcat(Matrix other) {
        tx = other.sx * tx + other.tx;
        ty = other.sy * ty + other.ty;
        sx = other.sx * sx;
        sy = other.sy * sy;
        return true;
    }

    public boolean invert(Matrix inverse) {
        if (sx == 0f || sy == 0f) return false;
        float isx = 1f / sx, isy = 1f / sy;
        float ntx = -tx * isx, nty = -ty * isy;
        inverse.sx = isx;
        inverse.sy = isy;
        inverse.tx = ntx;
        inverse.ty = nty;
        return true;
    }

    public boolean mapRect(RectF rect) {
        return mapRect(rect, rect);
    }

    public boolean mapRect(RectF dst, RectF src) {
        float x0 = sx * src.left + tx, x1 = sx * src.right + tx;
        float y0 = sy * src.top + ty, y1 = sy * src.bottom + ty;
        dst.set(Math.min(x0, x1), Math.min(y0, y1), Math.max(x0, x1), Math.max(y0, y1));
        return true;
    }

    public void getValues(float[] values) {
        values[0] = sx; values[1] = 0; values[2] = tx;
        values[3] = 0; values[4] = sy; values[5] = ty;
        values[6] = 0; values[7] = 0; values[8] = 1;
    }
}
