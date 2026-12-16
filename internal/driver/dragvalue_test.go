package driver

import (
	"bytes"
	"testing"
)

func TestDragValueHelpers(t *testing.T) {
	if got := EffectiveDragActions(0); got != DragActionCopy {
		t.Fatalf("EffectiveDragActions(0) = %v, want Copy", got)
	}
	if got := EffectiveDragActions(DragActionMove); got != DragActionMove {
		t.Fatalf("EffectiveDragActions(Move) = %v, want Move", got)
	}

	// NegotiateDragAction picks Move only when offered and permitted.
	if got := NegotiateDragAction(DragActionCopy, 0); got != DragActionCopy {
		t.Fatalf("Copy/any = %v, want Copy", got)
	}
	if got := NegotiateDragAction(DragActionMove, 0); got != DragActionMove {
		t.Fatalf("Move/any = %v, want Move", got)
	}
	if got := NegotiateDragAction(DragActionCopy|DragActionMove, DragActionCopy); got != DragActionCopy {
		t.Fatalf("Copy|Move/Copy = %v, want Copy", got)
	}
	if got := NegotiateDragAction(DragActionMove, DragActionCopy); got != 0 {
		t.Fatalf("Move/Copy = %v, want 0", got)
	}
	if got := NegotiateDragAction(DragActionLink, 0); got != DragActionLink {
		t.Fatalf("Link/any = %v, want Link", got)
	}
	if got := DragActionOperation(DragActionMove); got != DragOperationMove {
		t.Fatalf("DragActionOperation(Move) = %d", got)
	}
	if got := DragActionOperation(0); got != DragOperationNone {
		t.Fatalf("DragActionOperation(0) = %d", got)
	}

	types := []string{"myapp.tab", "myapp.pane"}
	target := &ViewProps{AcceptsValueDrop: true, DropValueTypes: &types, DropValueActions: DragActionMove}
	if !AcceptsValueDrop(target, "myapp.tab") || !AcceptsValueDrop(target, "myapp.pane") {
		t.Fatal("target should accept listed types")
	}
	if AcceptsValueDrop(target, "other") || AcceptsValueDrop(target, "") {
		t.Fatal("target should reject unlisted or empty types")
	}
	if act, ok := MatchesValueDrop(target, "myapp.tab", DragActionMove); !ok || act != DragActionMove {
		t.Fatalf("MatchesValueDrop Move = (%v, %v)", act, ok)
	}
	if _, ok := MatchesValueDrop(target, "myapp.tab", DragActionCopy); ok {
		t.Fatal("MatchesValueDrop should reject Copy when target only accepts Move")
	}
	target.Disabled = true
	if AcceptsValueDrop(target, "myapp.tab") {
		t.Fatal("disabled target should not accept value drops")
	}
	if act, ok := MatchesValueDrop(target, "myapp.tab", DragActionMove); !ok || act != DragActionMove {
		t.Fatalf("disabled target should still match for blocking ancestor: (%v, %v)", act, ok)
	}

	anyTarget := &ViewProps{AcceptsValueDrop: true}
	if !AcceptsValueDrop(anyTarget, "anything") || AcceptsValueDrop(anyTarget, "") {
		t.Fatal("empty DropValueTypes should accept any non-empty type")
	}
}

func TestDragValueMIMEEncoding(t *testing.T) {
	if got := EncodeDragValueMIME(""); got != "" {
		t.Fatalf("EncodeDragValueMIME empty = %q, want empty", got)
	}
	for _, want := range []string{"myapp.tab", "application/x-custom+json", "pane/split:1", "标签"} {
		mime := EncodeDragValueMIME(want)
		got, ok := DecodeDragValueMIME(mime)
		if !ok || got != want {
			t.Fatalf("roundtrip %q -> %q -> (%q, %v)", want, mime, got, ok)
		}
	}
	for _, bad := range []string{"", "text/plain", "text/uri-list", DragValueMIMEPrefix, DragValueMIMEPrefix + "zz"} {
		if _, ok := DecodeDragValueMIME(bad); ok {
			t.Fatalf("DecodeDragValueMIME(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestDragValuePayloadEncoding(t *testing.T) {
	if got := EncodeDragValuePayload(DragValue{}); got != nil {
		t.Fatalf("EncodeDragValuePayload empty = %v, want nil", got)
	}
	for _, tc := range []DragValue{
		{Type: "myapp.tab"},
		{Type: "myapp.tab", Data: []byte("tab-42")},
		{Type: "pane/split", Data: []byte{0, 1, 2, 255}},
	} {
		raw := EncodeDragValuePayload(tc)
		got, ok := DecodeDragValuePayload(raw)
		if !ok || got.Type != tc.Type || !bytes.Equal(got.Data, tc.Data) {
			t.Fatalf("roundtrip %+v -> (%+v, %v)", tc, got, ok)
		}
	}
	for _, bad := range [][]byte{
		nil,
		{0, 0},
		{0, 0, 0, 0},
		{0, 0, 0, 5, 'a', 'b'},
	} {
		if _, ok := DecodeDragValuePayload(bad); ok {
			t.Fatalf("DecodeDragValuePayload(%v) unexpectedly succeeded", bad)
		}
	}
}

func TestValueDragEventsProtocol(t *testing.T) {
	if !(Event{Kind: EventValueDragMove}).Mergeable() {
		t.Fatal("EventValueDragMove should be mergeable")
	}
	for _, k := range []EventKind{EventValueDragEnter, EventValueDragLeave, EventValueDrop, EventDragSessionEnd} {
		if (Event{Kind: k}).Mergeable() {
			t.Fatalf("%v should not be mergeable", k)
		}
	}
	for k, want := range map[EventKind]string{
		EventValueDragEnter: "EventValueDragEnter",
		EventValueDragMove:  "EventValueDragMove",
		EventValueDragLeave: "EventValueDragLeave",
		EventValueDrop:      "EventValueDrop",
		EventDragSessionEnd: "EventDragSessionEnd",
	} {
		if got := k.String(); got != want {
			t.Fatalf("%d.String() = %q, want %q", k, got, want)
		}
	}
	if err := ValidateItem(MountItem{Kind: ItemStartDrag, Payload: &DragSessionConfig{SessionID: 1, Type: "app.tab"}}); err != nil {
		t.Fatalf("ValidateItem(ItemStartDrag): %v", err)
	}
	if err := ValidateItem(MountItem{Kind: ItemCancelDrag, Payload: &DragSessionConfig{SessionID: 1}}); err != nil {
		t.Fatalf("ValidateItem(ItemCancelDrag): %v", err)
	}
	if err := ValidateItem(MountItem{Kind: ItemStartDrag}); err == nil {
		t.Fatal("ValidateItem(ItemStartDrag) with nil payload should fail")
	}
}
