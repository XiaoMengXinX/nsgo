package android.graphics;

import java.util.ArrayList;
import java.util.List;

public class RenderNode {
    private static int nextId;
    public final int id = ++nextId;
    public final String name;
    public final List<RenderNode> children = new ArrayList<>();
    public int left, top, right, bottom;
    public float scaleX = 1f, scaleY = 1f;
    public RenderEffect renderEffect;
    public boolean discarded;
    private RecordingCanvas recording;

    public RenderNode(String name) {
        this.name = name + "#" + id;
    }

    public boolean setPosition(int left, int top, int right, int bottom) {
        this.left = left;
        this.top = top;
        this.right = right;
        this.bottom = bottom;
        return true;
    }

    public boolean setClipToBounds(boolean clipToBounds) { return true; }

    public boolean setAlpha(float alpha) { return true; }

    public boolean setRenderEffect(RenderEffect effect) {
        this.renderEffect = effect;
        return true;
    }

    public RecordingCanvas beginRecording() {
        discarded = false;
        recording = new RecordingCanvas();
        return recording;
    }

    public void endRecording() {
        children.clear();
        if (recording != null) {
            children.addAll(recording.drawnNodes);
            scaleX = recording.scaleX;
            scaleY = recording.scaleY;
            recording = null;
        }
    }

    public void discardDisplayList() {
        children.clear();
        discarded = true;
    }
}
