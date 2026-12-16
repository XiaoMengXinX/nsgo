package android.graphics;

import java.util.ArrayList;
import java.util.List;

public class Canvas {
    public final List<RenderNode> drawnNodes = new ArrayList<>();
    public boolean hardwareAccelerated = true;
    public float scaleX = 1f, scaleY = 1f;
    private int depth;

    public boolean isHardwareAccelerated() { return hardwareAccelerated; }

    public int save() { return depth++; }

    public void restore() {
        if (depth > 0) depth--;
    }

    public void restoreToCount(int count) { depth = count; }

    public void concat(Matrix matrix) {}

    public void translate(float dx, float dy) {}

    public void scale(float sx, float sy) {
        scaleX *= sx;
        scaleY *= sy;
    }

    public boolean clipPath(Path path) { return true; }

    public boolean clipRect(int left, int top, int right, int bottom) { return true; }

    public void enableZ() {}

    public void disableZ() {}

    public void drawRenderNode(RenderNode renderNode) {
        if (renderNode != null) drawnNodes.add(renderNode);
    }
}
