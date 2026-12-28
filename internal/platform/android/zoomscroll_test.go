package android

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/testhost"
)

func TestZoomScrollBrakingTouch(t *testing.T) {
	runScrollCheck(t, "ZoomScrollCheck")
}

func TestScrollKeyboardTaps(t *testing.T) {
	runScrollCheck(t, "ScrollKeyboardCheck")
}

func TestScrollFollowsShrinkingViewport(t *testing.T) {
	runScrollCheck(t, "ScrollResizeCheck")
}

func TestNestedScrollBeforePan(t *testing.T) {
	runScrollCheck(t, "NestedScrollCheck")
}

func TestFlingPacingAndScrollBars(t *testing.T) {
	runScrollCheck(t, "FlingPacingCheck")
}

func TestScrollReversesPullPastTop(t *testing.T) {
	runScrollCheck(t, "PullReversalCheck")
}

func TestRefreshSpinnerFollowsTopInset(t *testing.T) {
	runScrollCheck(t, "RefreshSpinnerCheck")
}

// TestNsgoViewScrollPerfAndContentLayoutFastPaths verifies that NsgoView.java
// avoids redundant setLayoutParams allocations on unchanged ITEM_SCROLL_CONTENT
// dimensions and records scroll-driven frame work in perfWork/perfDirty.
func TestNsgoViewScrollPerfAndContentLayoutFastPaths(t *testing.T) {
	testhost.RequireSource(t)
	src, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "NsgoView.java"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)

	scStart := strings.Index(text, "case Protocol.ITEM_SCROLL_CONTENT:")
	if scStart < 0 {
		t.Fatal("NsgoView.java missing ITEM_SCROLL_CONTENT")
	}
	scEnd := strings.Index(text[scStart:], "case Protocol.ITEM_FOCUS:")
	if scEnd < 0 {
		t.Fatal("NsgoView.java missing ITEM_FOCUS after ITEM_SCROLL_CONTENT")
	}
	scBody := text[scStart : scStart+scEnd]
	for _, want := range []string{
		"n.children.getLayoutParams()",
		"lp.width == w && lp.height == h",
	} {
		if !strings.Contains(scBody, want) {
			t.Errorf("ITEM_SCROLL_CONTENT missing %q", want)
		}
	}

	shStart := strings.Index(text, "public void scrolled(float x, float y, float zoom)")
	if shStart < 0 {
		t.Fatal("NsgoView.java missing scrollHost.scrolled")
	}
	shEnd := strings.Index(text[shStart:], "public void zoomChanged(")
	if shEnd < 0 {
		t.Fatal("NsgoView.java missing zoomChanged after scrolled")
	}
	shBody := text[shStart : shStart+shEnd]
	for _, want := range []string{
		"long begin = measuring ? System.nanoTime() : 0;",
		"perfWork += System.nanoTime() - begin;",
		"perfDirty = true;",
	} {
		if !strings.Contains(shBody, want) {
			t.Errorf("scrollHost.scrolled missing %q", want)
		}
	}
}

// TestNsgoViewInnerScrollsUsesMatrixHitTest checks that Gestures.innerScrolls
// in NsgoView.java uses the matrix-aware fromView + touchHit helpers and
// delegates to Scrolling.canScrollUnder rather than a raw coordinate walk.
func TestNsgoViewInnerScrollsUsesMatrixHitTest(t *testing.T) {
	testhost.RequireSource(t)
	src, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "NsgoView.java"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "private boolean innerScrolls(")
	if start < 0 {
		t.Fatal("NsgoView.java missing innerScrolls")
	}
	end := strings.Index(text[start:], "private void panEvent(")
	if end < 0 {
		t.Fatal("NsgoView.java missing panEvent after innerScrolls")
	}
	body := text[start : start+end]
	for _, want := range []string{
		"fromView(NsgoView.this, root, downX, downY)",
		"touchHit(root, p[0], p[1])",
		"hit.scroller",
		"Scrolling.canScrollUnder(",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("innerScrolls missing %q", want)
		}
	}
	for _, forbid := range []string{
		"getLocationInWindow",
		"scrollsUnder",
		".getX()",
		".getY()",
	} {
		if strings.Contains(body, forbid) {
			t.Errorf("innerScrolls must not use raw coordinate walk %q", forbid)
		}
	}
}

func runScrollCheck(t *testing.T, name string) {
	t.Helper()
	javac, java := androidJDK(t)
	classes := t.TempDir()
	// Each android package holds its own stubs.
	var stubs []string
	err := filepath.WalkDir(filepath.Join("testdata", "zoomscroll", "android"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".java" {
			stubs = append(stubs, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-d", classes,
		filepath.Join("java", "dev", "oneo", "nsgo", "Protocol.java"),
		filepath.Join("java", "dev", "oneo", "nsgo", "ScrollPhysics.java"),
		filepath.Join("java", "dev", "oneo", "nsgo", "FadingEdges.java"),
		filepath.Join("java", "dev", "oneo", "nsgo", "Scrolling.java"),
		filepath.Join("testdata", "zoomscroll", "dev", "oneo", "nsgo", name+".java"),
	}, stubs...)
	if out, err := exec.CommandContext(t.Context(), javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), java, "-cp", classes, "dev.oneo.nsgo."+name).CombinedOutput(); err != nil {
		t.Fatalf("java: %v\n%s", err, out)
	}
}
