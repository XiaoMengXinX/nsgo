//go:build android

package android

import (
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// TestInsertTextBatchEncoding verifies ItemInsertText encodes its kind, node
// ID and UTF-8 replacement string in the wire format NsgoView.apply reads.
func TestInsertTextBatchEncoding(t *testing.T) {
	b := &driver.MountBatch{
		Root: 1,
		Items: []driver.MountItem{
			{Kind: driver.ItemSelection, ID: 7, Selection: driver.TextRange{Start: 6, End: 11}},
			{Kind: driver.ItemInsertText, ID: 7, Value: "Ada 🎉"},
		},
	}
	var w writer
	encode(&w, b, false, nil, nil, nil, nil)
	r := reader{buf: w.buf}
	if root := r.u32(); root != 1 {
		t.Fatalf("root = %d, want 1", root)
	}
	if anim := r.byte(); anim != 0 {
		t.Fatalf("layoutAnim = %d, want 0", anim)
	}
	if first := r.byte(); first != 0 {
		t.Fatalf("first = %d, want 0", first)
	}
	if n := r.u32(); n != 2 {
		t.Fatalf("item count = %d, want 2", n)
	}
	if kind := driver.ItemKind(r.byte()); kind != driver.ItemSelection {
		t.Fatalf("item[0].kind = %v, want ItemSelection", kind)
	}
	if id := r.u32(); id != 7 {
		t.Fatalf("item[0].id = %d, want 7", id)
	}
	if s, e := r.u32(), r.u32(); s != 6 || e != 11 {
		t.Fatalf("item[0].sel = %d..%d, want 6..11", s, e)
	}
	if kind := driver.ItemKind(r.byte()); kind != driver.ItemInsertText {
		t.Fatalf("item[1].kind = %v, want ItemInsertText", kind)
	}
	if id := r.u32(); id != 7 {
		t.Fatalf("item[1].id = %d, want 7", id)
	}
	if text := r.str(); text != "Ada 🎉" {
		t.Fatalf("item[1].text = %q, want %q", text, "Ada 🎉")
	}
	if len(r.buf) != 0 {
		t.Fatalf("trailing bytes = %d, want 0", len(r.buf))
	}
}
