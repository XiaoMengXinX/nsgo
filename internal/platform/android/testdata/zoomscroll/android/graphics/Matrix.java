package android.graphics;

public class Matrix {
    private final float[] m = {
        1, 0, 0,
        0, 1, 0,
        0, 0, 1,
    };

    public void setTranslate(float dx, float dy) {
        m[0] = 1; m[1] = 0; m[2] = dx;
        m[3] = 0; m[4] = 1; m[5] = dy;
        m[6] = 0; m[7] = 0; m[8] = 1;
    }

    public void postTranslate(float dx, float dy) {
        m[2] += dx;
        m[5] += dy;
    }

    public void postScale(float sx, float sy) {
        m[0] *= sx; m[1] *= sx; m[2] *= sx;
        m[3] *= sy; m[4] *= sy; m[5] *= sy;
    }

    public void postRotate(float degrees) {
        double rad = Math.toRadians(degrees);
        float c = (float) Math.cos(rad);
        float s = (float) Math.sin(rad);
        float m0 = c * m[0] - s * m[3];
        float m1 = c * m[1] - s * m[4];
        float m2 = c * m[2] - s * m[5];
        float m3 = s * m[0] + c * m[3];
        float m4 = s * m[1] + c * m[4];
        float m5 = s * m[2] + c * m[5];
        m[0] = m0; m[1] = m1; m[2] = m2;
        m[3] = m3; m[4] = m4; m[5] = m5;
    }

    public boolean invert(Matrix inverse) {
        float det = m[0] * m[4] - m[1] * m[3];
        if (Math.abs(det) < 1e-12f) return false;
        float inv = 1f / det;
        float a = m[4] * inv;
        float b = -m[1] * inv;
        float c = (m[1] * m[5] - m[2] * m[4]) * inv;
        float d = -m[3] * inv;
        float e = m[0] * inv;
        float f = (m[2] * m[3] - m[0] * m[5]) * inv;
        inverse.m[0] = a; inverse.m[1] = b; inverse.m[2] = c;
        inverse.m[3] = d; inverse.m[4] = e; inverse.m[5] = f;
        inverse.m[6] = 0; inverse.m[7] = 0; inverse.m[8] = 1;
        return true;
    }

    public void mapPoints(float[] pts) {
        for (int i = 0; i + 1 < pts.length; i += 2) {
            float x = pts[i], y = pts[i + 1];
            pts[i] = m[0] * x + m[1] * y + m[2];
            pts[i + 1] = m[3] * x + m[4] * y + m[5];
        }
    }
}
