//go:build android

package android

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestEncodeSavePhotoUsesItemSavePhoto(t *testing.T) {
	for _, tc := range []struct {
		name  string
		photo bool
		want  driver.ItemKind
	}{
		{"file", false, driver.ItemSaveFile},
		{"photo", true, driver.ItemSavePhoto},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var w writer
			encode(&w, &driver.MountBatch{
				Root: 1,
				Items: []driver.MountItem{{
					Kind:  driver.ItemSaveFile,
					Count: 9,
					Save:  &driver.SaveRequest{Photo: tc.photo, Path: "/tmp/a.jpg", Name: "a.jpg", MIME: "image/jpeg"},
				}},
			}, false, nil, nil, nil, nil)
			r := reader{w.buf}
			if root := r.u32(); root != 1 {
				t.Fatalf("root = %d, want 1", root)
			}
			_ = r.byte() // layout animation
			_ = r.byte() // first
			if n := r.u32(); n != 1 {
				t.Fatalf("item count = %d, want 1", n)
			}
			if kind := driver.ItemKind(r.byte()); kind != tc.want {
				t.Fatalf("encoded kind = %v, want %v", kind, tc.want)
			}
			_ = r.u32() // id
			if count := r.u32(); count != 9 {
				t.Fatalf("encoded count = %d, want 9", count)
			}
			if path := r.str(); path != "/tmp/a.jpg" {
				t.Fatalf("encoded path = %q, want /tmp/a.jpg", path)
			}
			if name := r.str(); name != "a.jpg" {
				t.Fatalf("encoded name = %q, want a.jpg", name)
			}
			if mime := r.str(); mime != "image/jpeg" {
				t.Fatalf("encoded mime = %q, want image/jpeg", mime)
			}
			if len(r.buf) != 0 {
				t.Fatalf("trailing payload = %d bytes, want 0", len(r.buf))
			}
		})
	}
}
