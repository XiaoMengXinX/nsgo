package android

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// ViewTreeObserver allows duplicate registrations. Run NsgoView's queue
// operations against a list of listeners so the next frame cannot mask a
// listener left behind by deletion or teardown.
func TestHiddenPaintListenerLifetime(t *testing.T) {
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
	queue := section("private final LinkedHashSet<Node> unpainted", "private final Animator animator =")
	paint := section("private void applyAnimated() {", "});")
	_, branch, ok := strings.Cut(paint, "if (n.view.isShown())")
	if !ok {
		t.Fatal("missing animated view visibility check")
	}
	remove := section("moving.remove(n);", "if (n.stickyBound)")
	clear := section("moving.clear();", "stickyBoundNodes.clear();")
	runJava(t, "PaintListenerCheck", `package dev.oneo.nsgo;
import java.util.*;

class PaintListenerCheck {
    static class Node {
        final Node view = this;
        final int id;
        boolean shown;
        Node(int id) { this.id = id; }
        boolean isShown() { return shown; }
    }
    static class ViewTreeObserver {
        interface OnPreDrawListener { boolean onPreDraw(); }
        final List<OnPreDrawListener> listeners = new ArrayList<>();
        void addOnPreDrawListener(OnPreDrawListener l) { listeners.add(l); }
        void removeOnPreDrawListener(OnPreDrawListener l) { listeners.remove(l); }
    }
    final ViewTreeObserver observer = new ViewTreeObserver();
    ViewTreeObserver getViewTreeObserver() { return observer; }
    boolean isAttachedToWindow() { return true; }
    final Map<Integer, Node> nodes = new HashMap<>();
    int paints;
    void paint(Node n) { paints++; }

    private final LinkedHashSet<Node> unpainted`+queue+`
    void update(Node n) { nodes.put(n.id, n); if (n.view.isShown())`+branch+` }
    void delete(Node n) { nodes.remove(n.id); `+remove+` }
    void destroy() { nodes.clear(); `+clear+` }

    void expect(int count) {
        if (observer.listeners.size() != count)
            throw new AssertionError("got " + observer.listeners.size() + " listeners, want " + count);
    }
    public static void main(String[] args) {
        PaintListenerCheck view = new PaintListenerCheck();
        Node a = new Node(1), b = new Node(2);
        view.update(a);
        view.update(b);
        view.delete(a);
        view.expect(1);
        view.delete(b);
        view.expect(0);
        view.update(a);
        view.destroy();
        view.expect(0);
        view.update(b);
        view.expect(1);
        b.shown = true;
        view.observer.listeners.get(0).onPreDraw();
        view.expect(0);
        if (view.paints != 1) throw new AssertionError("expected one deferred paint");
        System.out.println("ok");
    }
}`)
}
