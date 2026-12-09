package android

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestZoomScrollBrakingTouch(t *testing.T) {
	runScrollCheck(t, "ZoomScrollCheck")
}

func TestScrollKeyboardTaps(t *testing.T) {
	runScrollCheck(t, "ScrollKeyboardCheck")
}

func TestNestedScrollBeforePan(t *testing.T) {
	runScrollCheck(t, "NestedScrollCheck")
}

// TestNsgoViewInnerScrollsUsesMatrixHitTest checks that Gestures.innerScrolls
// in NsgoView.java uses the matrix-aware fromView + touchHit helpers and
// delegates to Scrolling.canScrollUnder rather than a raw coordinate walk.
func TestNsgoViewInnerScrollsUsesMatrixHitTest(t *testing.T) {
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
	// Stubs sit in nested packages too, such as android.content.res.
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
