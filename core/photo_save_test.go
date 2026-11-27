package core

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func TestSavePhotoLibraryResults(t *testing.T) {
	for _, tc := range []struct {
		os   OS
		dest string
	}{
		{OSIOS, "A1B2C3D4-E5F6/L0/001"},
		{OSAndroid, "content://media/external/images/media/42"},
	} {
		t.Run(string(tc.os), func(t *testing.T) {
			var cx *Scope
			h := newHost(t, Size{Width: 100, Height: 100}, func(c *Scope) Node { cx = c; return View{} })
			h.commit()
			h.tree.SetEnvironment(Environment{OS: tc.os})
			for _, message := range []string{"", "photo library access denied"} {
				answered := false
				cx.SavePhoto(PhotoSaveOptions{Name: "photo.gif", Data: []byte("GIF89a")}, func(saved bool, path string, err error) {
					answered = true
					wantSaved := message == ""
					wantPath := ""
					if wantSaved {
						wantPath = tc.dest
					}
					if saved != wantSaved || path != wantPath || (err != nil) != !wantSaved {
						t.Errorf("saved=%v path=%q error=%v for %q", saved, path, err, message)
					}
				})
				it := command(h.commit(), driver.ItemSaveFile)
				if it == nil || !it.Save.Photo || it.Save.MIME != "image/gif" {
					t.Fatalf("photo request = %+v", it)
				}
				if answered {
					t.Fatal("save completed before the photo library answered")
				}
				ev := driver.Event{Kind: driver.EventFiles, Count: it.Count, Finished: message == "", Text: message}
				if message == "" {
					ev.Data = tc.dest
				}
				h.tree.Dispatch(ev)
				if !answered {
					t.Fatal("photo library result was not delivered")
				}
			}
		})
	}
}

func TestSavePhotoRejectsUnsupportedTargetsAndInputs(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  Environment
		opts PhotoSaveOptions
	}{
		{"macos", Environment{OS: OSMacOS}, PhotoSaveOptions{Name: "a.jpg", Data: []byte{1}}},
		{"windows", Environment{OS: OSWindows}, PhotoSaveOptions{Name: "a.jpg", Data: []byte{1}}},
		{"linux", Environment{OS: OSLinux}, PhotoSaveOptions{Name: "a.jpg", Data: []byte{1}}},
		{"web", Environment{OS: OSWeb}, PhotoSaveOptions{Name: "a.jpg", Data: []byte{1}}},
		{"simulated ios on web", Environment{OS: OSIOS, Simulated: true}, PhotoSaveOptions{Name: "a.jpg", Data: []byte{1}}},
		{"watchos", Environment{OS: OSIOS, Idiom: IdiomWatch}, PhotoSaveOptions{Name: "a.jpg", Data: []byte{1}}},
		{"tvos", Environment{OS: OSIOS, Idiom: IdiomTV}, PhotoSaveOptions{Name: "a.jpg", Data: []byte{1}}},
		{"empty data", Environment{OS: OSIOS}, PhotoSaveOptions{Name: "a.jpg"}},
		{"non-image mime", Environment{OS: OSAndroid}, PhotoSaveOptions{Name: "doc.pdf", Data: []byte("%PDF")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cx *Scope
			h := newHost(t, Size{Width: 100, Height: 100}, func(c *Scope) Node { cx = c; return View{} })
			h.commit()
			h.tree.SetEnvironment(tc.env)
			called := false
			cx.SavePhoto(tc.opts, func(saved bool, path string, err error) {
				called = true
				if saved || path != "" || err == nil {
					t.Errorf("got saved=%v path=%q err=%v, want failure with error", saved, path, err)
				}
			})
			if !called {
				t.Fatal("callback was not called")
			}
			if it := command(h.commit(), driver.ItemSaveFile); it != nil {
				t.Fatalf("unexpected ItemSaveFile emitted: %+v", it)
			}
		})
	}
}

func TestSavePhotoNormalizesMIMEAndPathName(t *testing.T) {
	file := filepath.Join(t.TempDir(), "shot.webp")
	if err := os.WriteFile(file, []byte("RIFF"), 0o600); err != nil {
		t.Fatal(err)
	}
	var cx *Scope
	h := newHost(t, Size{Width: 100, Height: 100}, func(c *Scope) Node { cx = c; return View{} })
	h.commit()
	h.tree.SetEnvironment(Environment{OS: OSAndroid})

	cx.SavePhoto(PhotoSaveOptions{Name: "..", Path: file}, nil)
	it := command(h.commit(), driver.ItemSaveFile)
	if it == nil || it.Save.Name != "shot.webp" || it.Save.MIME != "image/webp" {
		t.Fatalf("path save request = %+v, want Name=shot.webp MIME=image/webp", it)
	}

	cx.SavePhoto(PhotoSaveOptions{Name: "pic.png", MIME: " IMAGE/PNG; charset=binary ", Data: []byte{1}}, nil)
	it = command(h.commit(), driver.ItemSaveFile)
	if it == nil || it.Save.MIME != "image/png" {
		t.Fatalf("normalized MIME request = %+v, want MIME=image/png", it)
	}
}
