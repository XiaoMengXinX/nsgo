package headless_test

import (
	"errors"
	"image/color"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// TestLinksHardwareBackend renders with gpu.NewHardwareRenderer in a test that links nothing else of NSGo's: no app, no nsgotest.
func TestLinksHardwareBackend(t *testing.T) {
	r, err := gpu.NewHardwareRenderer(8, 4, gpu.FormatUndefined)
	if err != nil {
		var e gpu.Error
		linked := !errors.As(err, &e) || e.Cause != nil
		switch {
		case !errors.Is(err, gpu.ErrUnsupported):
			t.Fatalf("NewHardwareRenderer: %v", err)
		case !linked && hasBackend():
			t.Fatalf("NewHardwareRenderer on %s found no backend: %v", runtime.GOOS, err)
		default:
			t.Skipf("no hardware GPU: %v", err)
		}
	}
	defer r.Close()
	dev := r.Device()
	enc := dev.BeginEncoder()
	p := enc.BeginRenderPass(gpu.RenderPassDesc{})
	p.ClearColor(core.RGB(0x336699))
	p.End()
	dev.Submit(enc.Finish())
	img, err := r.Image()
	if err != nil {
		t.Fatalf("Image: %v", err)
	}
	if got := img.RGBAAt(5, 2); got != (color.RGBA{0x33, 0x66, 0x99, 0xff}) {
		t.Errorf("surface pixel = %v, want {51 102 153 255}", got)
	}
}

// hasBackend reports whether the package links a headless backend for this target.
func hasBackend() bool {
	switch runtime.GOOS {
	case "darwin", "ios", "windows", "linux", "android":
		return true
	}
	return false
}
