package android

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// Run the preview handoff from NsgoView on the JVM, up to the point where
// the layer preview installs its Android outline. Ending a cancelled animator
// can write its old target over a newer style.
func TestBackPreviewTakesSettledStyles(t *testing.T) {
	testhost.RequireSource(t)
	source, err := os.ReadFile("java/dev/oneo/nsgo/NsgoView.java")
	if err != nil {
		t.Fatal(err)
	}
	section := func(start, end string) string {
		t.Helper()
		_, rest, ok := strings.Cut(string(source), start)
		body, _, found := strings.Cut(rest, end)
		if !ok || !found {
			t.Fatalf("missing NsgoView section from %q to %q", start, end)
		}
		return body
	}
	layers := section("void previewLayers(Node n, Node below, Node scrim) {", "backOutline =")
	screen := section("void previewBack(Node n) {", "private void placeBack(")
	style := section("void style(Node n,", "runKeyframes(n, keyframes);")
	_, cancel, ok := strings.Cut(style, "if (n.animator != null)")
	if !ok {
		t.Fatal("missing style cancellation")
	}
	runJava(t, "BackTransitionCheck", `package dev.oneo.nsgo;
class BackTransitionCheck {
    static class View {
        ViewGroup parent;
        ViewGroup getParent() { return parent; }
        float x;
        float getTranslationX() { return x; }
        float getAlpha() { return x; }
        int getVisibility() { return 0; }
        void setVisibility(int visibility) {}
    }
    static class ViewGroup extends java.util.ArrayList<Node> {
        int indexOfChild(View v) { return indexOf(v); }
        View getChildAt(int i) { return get(i); }
        Node valueAt(int i) { return get(i); }
    }
    final ViewGroup nodes = new ViewGroup();
    static class Node extends View {
        final View view = this;
        final Object header = new Object();
        float target;
        boolean started = true;
        Node animator = this;
        boolean isStarted() { return started; }
        void cancel() { started = false; }
        void end() { started = false; x = target; }
    }
    final BackProgress backState = new BackProgress();
    Node backScreen, backBelow, backScrim, backMove;
    boolean backLayers;
    float backBase, backBelowBase, backScrimAlpha;
    void previewLayers(Node n, Node below, Node scrim) { `+layers+` }
    void replaceStyle(Node n) { if (n.animator != null)`+cancel+` }
    static final int VISIBLE = 0;
    int backBelowVisibility;
    void previewBack(Node n) { `+screen+`
    private void placeBack(float t) {}
    float backDrag(float progress) { return progress; }
    public static void main(String[] args) {
        BackTransitionCheck view = new BackTransitionCheck();
        view.backState.active = true;
        Node top = new Node(), below = new Node(), scrim = new Node();
        top.x = 50;
        below.target = -22;
        scrim.target = 1;
        view.previewLayers(top, below, scrim);
        if (view.backBase != 0 || view.backBelowBase != -22 || view.backScrimAlpha != 1)
            throw new AssertionError("preview sampled an unfinished transition");

        view = new BackTransitionCheck();
        view.backState.active = true;
        below.x = 0;
        top = new Node();
        view.replaceStyle(top);
        top.x = 8;
        view.previewLayers(top, below, null);
        if (top.started || view.backBase != 8 || view.backBelowBase != 0)
            throw new AssertionError("preview replayed a cancelled or finished transition");
        view = new BackTransitionCheck();
        top = new Node();
        below = new Node();
        top.x = 20;
        below.target = -25;
        view.backState.active = true;
        top.parent = view.nodes;
        view.nodes.add(below);
        view.nodes.add(top);
        view.previewBack(top);
        if (view.backBase != 0 || view.backBelowBase != -25)
            throw new AssertionError("native preview sampled an unfinished transition");
        System.out.println("ok");
    }
}`, "BackProgress.java", "Protocol.java")
}
