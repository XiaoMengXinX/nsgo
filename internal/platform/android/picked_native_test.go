//go:build android && nsgotest

package android

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/testhost"
)

// pickLargeImages picks JPEGs whose files together are far over the Java heap's limit, one alone too, and checks they arrive whole, or scaled where the pick asks.
func pickLargeImages(t *testing.T) {
	const w, h = 1200, 800
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	surface, err := testhost.Current().Open(func(*core.Scope) core.Node { return core.View{} }, testhost.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := surface.(*testSurface)
	s.Sync()
	var paths []string
	sizes := []int64{140 << 20, 60 << 20, 60 << 20}
	for i, size := range sizes {
		path := filepath.Join(t.TempDir(), string(rune('a'+i))+".jpg")
		if err := os.WriteFile(path, encoded.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, size); err != nil { // the zeros after the image are no part of it
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	for _, tc := range []struct {
		name         string
		maxDimension int
		w, h         int
	}{{"scaled", 600, 600, 400}, {"kept", 0, w, h}} {
		data, err := s.ask(map[string]any{"op": "pick-images", "paths": paths, "maxDimension": tc.maxDimension})
		if err != nil {
			t.Fatal(err)
		}
		files := readPicked(data, os.Getenv("NSGO_CACHE_DIR"), len(paths))
		if len(files) != len(paths) {
			t.Fatalf("%s: %d images arrived, want %d", tc.name, len(files), len(paths))
		}
		for i, f := range files {
			if f.Size.Width != core.Points(tc.w) || f.Size.Height != core.Points(tc.h) {
				t.Errorf("%s: image %d is %v, want %dx%d", tc.name, i, f.Size, tc.w, tc.h)
			}
			if tc.maxDimension == 0 && (int64(len(f.Data)) != sizes[i] || !bytes.HasPrefix(f.Data, encoded.Bytes())) {
				t.Errorf("%s: image %d has %d bytes, want the file's %d", tc.name, i, len(f.Data), sizes[i])
			}
			if img, err := jpeg.DecodeConfig(bytes.NewReader(f.Data)); err != nil || img.Width != tc.w || img.Height != tc.h {
				t.Errorf("%s: image %d decodes as %dx%d (%v)", tc.name, i, img.Width, img.Height, err)
			}
		}
	}
}
