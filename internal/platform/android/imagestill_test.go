package android

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestImageStillCapabilityBitAndJavaSync(t *testing.T) {
	if capImageStill == 0 || capImageStill&(capImageStill-1) != 0 {
		t.Fatalf("capImageStill %d is not a single bit", capImageStill)
	}
	if capImageStill&(capCompressedETC2|capCompressedASTC|capWideColor|capScrollTarget) != 0 {
		t.Fatalf("capImageStill %d collides with sixth capability bits", capImageStill)
	}
	protoSrc, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "Protocol.java"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`CAP_IMAGE_STILL\s*=\s*(\d+)`)
	m := re.FindSubmatch(protoSrc)
	if m == nil || string(m[1]) != strconv.Itoa(capImageStill) {
		t.Fatalf("Protocol.java CAP_IMAGE_STILL = %q, want %d", m, capImageStill)
	}
	viewSrc, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "NsgoView.java"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(viewSrc), "Protocol.CAP_IMAGE_STILL") {
		t.Fatal("NsgoView.java does not advertise Protocol.CAP_IMAGE_STILL")
	}
	imgSrc, err := os.ReadFile(filepath.Join("java", "dev", "oneo", "nsgo", "ImageNode.java"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(imgSrc), "if (!still && animatable(data.head(21)))") {
		t.Fatal("ImageNode.java does not gate animated ImageDecoder decoding on !still")
	}
}

func TestWriteImageFlagsGated(t *testing.T) {
	flagsFor := func(sendImageStill bool, cfg driver.ImageConfig) byte {
		var w writer
		writeImageFlags(&w, &cfg, sendImageStill)
		if len(w.buf) != 1 {
			t.Fatalf("writeImageFlags wrote %d bytes, want 1", len(w.buf))
		}
		return w.buf[0]
	}
	// Legacy runtime (capImageStill unset): bit 1 is never set so in.readBoolean() does not misread Still as nearest.
	if got := flagsFor(false, driver.ImageConfig{Still: true}); got != 0 {
		t.Fatalf("legacy flags for Still=true Smooth = %d, want 0", got)
	}
	if got := flagsFor(false, driver.ImageConfig{Still: true, Sampling: driver.ImageSamplingNearest}); got != 1 {
		t.Fatalf("legacy flags for Still=true Nearest = %d, want 1", got)
	}
	// Modern runtime (capImageStill set): bit 0 is nearest, bit 1 is still.
	if got := flagsFor(true, driver.ImageConfig{Still: false}); got != 0 {
		t.Fatalf("modern flags for Still=false Smooth = %d, want 0", got)
	}
	if got := flagsFor(true, driver.ImageConfig{Still: true}); got != 2 {
		t.Fatalf("modern flags for Still=true Smooth = %d, want 2", got)
	}
	if got := flagsFor(true, driver.ImageConfig{Still: true, Sampling: driver.ImageSamplingNearest}); got != 3 {
		t.Fatalf("modern flags for Still=true Nearest = %d, want 3", got)
	}
}
