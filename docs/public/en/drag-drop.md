---
title: Drag and drop
description: Drag values between views, and drag files out of the app.
group: Core concepts
order: 29
---

## Within the app

`base/dragdrop` connects a `Source` and a `Target` inside one `Area`:

```go
import "github.com/nsgo-dev/nsgo/base/dragdrop"

dragdrop.Area{Children: []core.Node{
	dragdrop.Source{
		View: core.View{
			Label: "Film", TestID: "poster",
			Style: core.Style{Width: core.Pt(80), Height: core.Pt(80)},
			Children: []core.Node{core.Text{Content: "Poster"}},
		},
		Data: func() any { return filmID },
		Preview: func(any) core.Node { return core.Text{Content: "Film"} },
	},
	dragdrop.Target{
		View: core.View{
			TestID: "playlist",
			Style: core.Style{Width: core.Pt(160), Height: core.Pt(80)},
			Children: []core.Node{core.Text{Content: "Playlist"}},
		},
		Accept: func(value any) bool { _, ok := value.(string); return ok },
		OnDrop: func(e dragdrop.Event) { addToPlaylist(e.Data.(string)) },
	},
}}
```

- `Data` runs when the drag starts. Return a slice to drag several items; return nil to disable dragging.
- `Preview` follows the pointer; without one, the source's label shows.
- `Accept` decides what a target takes, and `OnDrop` handles it. `OnEnter` and `OnLeave` can highlight the target.
- `Activation: dragdrop.AfterLongPress` waits for a long press, so a swipe still scrolls.
- `OnEnd` reports whether the item was dropped.

Dragging is a shortcut: offer a menu item or button for the same action. Test it with `app.DragTo("id:poster", "id:playlist")` ([testing](testing.md)).

Files dropped from other apps arrive through `OnFileDrop`.

## Files out of the app

On desktops, `Desktop.DragFiles` lets a view drag files to Finder, Explorer, mail or any app that takes files:

```go
core.View{
	Label: "Recording", OnPress: func(core.PressEvent) { open(rec) },
	Desktop: core.DesktopViewProps{
		DragFiles:      func() []string { return []string{rec.Path} },
		OnDragFilesEnd: func(op core.DragOperation) { status.Set(op.String()) },
	},
	Children: []core.Node{thumbnail(rec)},
}
```

- The other app copies the files; `DragFilesMove` lets it move them.
- `OnDragFilesEnd` reports `core.DragCopied`, `DragMoved`, `DragLinked` or `DragCancelled`.
- Phones and the web ignore it.

Test it with `app.DragFilesOut("id:recording", core.DragCopied)`.

## Values across windows

On desktop platforms (Linux over X11/Wayland, macOS, and Windows over OLE), call `desktop.StartDrag` from your own pointer gesture once your drag threshold is crossed, and receive drops on views with `Desktop.OnValueDrop`:

```go
// Source view in window 1: start a drag session from your own gesture
core.View{
	TestID: "tab-1",
	OnMouseDown: func(e core.MouseButtonEvent) {
		if e.Button == core.MouseButtonLeft {
			startPress(tab, e.PagePosition)
		}
	},
	OnMouseMove: func(e core.MouseEvent) {
		if pastThreshold(e.PagePosition) {
			_, err := desktop.StartDrag(cx, desktop.DragOptions{
				Type:    "myapp.tab",
				Data:    []byte(tab.ID),
				Value:   tab,
				Actions: desktop.DragActionMove,
				Image:   tabPreviewImage(tab),
				Hotspot: core.Point{X: 16, Y: 12},
				OnEnd: func(res desktop.DragResult) {
					if res.Reason == desktop.DragEndNoTarget {
						tearOffWindow(tab)
					}
				},
			})
			handleErr(err)
		}
	},
	Children: []core.Node{core.Text{Content: tab.Title}},
}

// Target view in the same window or another window
core.View{
	TestID: "tabbar",
	Desktop: core.DesktopViewProps{
		DropValueTypes:   []string{"myapp.tab"},
		DropValueActions: core.DragActionMove,
		OnValueDragEnter: func(e core.ValueDropEvent) { showSlot(e.Value, e.Position) },
		OnValueDragMove:  func(e core.ValueDropEvent) { showSlot(e.Value, e.Position) },
		OnValueDragLeave: func(core.ValueDropEvent) { clearSlot() },
		OnValueDrop:      func(e core.ValueDropEvent) { moveTabHere(e.Value, e.Data, e.Position) },
	},
}
```

- `desktop.StartDrag` returns a `*desktop.DragSession` with `ID()` and `Cancel()`, and fails with `desktop.ErrDragUnsupported` on unsupported targets (mobile, web, simulated environments, and non-windowed scopes) or `desktop.ErrDragInvalid` when `Type` is empty. Check availability ahead of time with `desktop.CanStartDrag(cx)`.
- `DragOptions.OnEnd` belongs to the session, not the source view: it runs once even when a drop deletes the source view or closes its window. `DragResult` carries both `Operation` (`DragMoved`, `DragCopied`, `DragLinked`, or `DragCancelled`) and `Reason` (`DragEndCompleted`, `DragEndNoTarget`, `DragEndCancelled`, or `DragEndFailed`), distinguishing Escape/cancel from dropping where no target accepted. On Windows OLE, `DoDragDrop` runs a modal message loop on the UI thread (still dispatching window updates); an external target that rejects inside `Drop` with `DROPEFFECT_NONE` reports `DragEndNoTarget`, while Escape, secondary-button abort, capture loss, and `Cancel()` report `DragEndCancelled`.
- For in-process drags (both within the same window and across windows), `ValueDropEvent` carries `SessionID`, `Data` and typed `Value` synchronously on enter, move and drop. Cross-process drags deliver `Data` on drop with `SessionID == 0` and `Value == nil`. On Wayland, an initial enter may report `(0, 0)` coordinates before motion resolves the target slot.
- `Actions` defaults to `DragActionCopy`; pass a single flag such as `DragActionMove` when only one operation applies. `DropValueTypes` filters accepted types (empty accepts any), and `DropValueActions` restricts accepted actions (zero accepts any offered action and selects one).
- Compose with `base/dragdrop` when you want app-drawn in-window reordering and OS-level cross-window transfers: handle local reordering in your gesture and call `desktop.StartDrag` when the pointer leaves the local region or starts a cross-window drag.
- Test headlessly by triggering your app's gesture, then driving `app.ValueDrag()` (`MoveTo`, `MoveToPoint`, `Leave`, `DropOn`, `DropAt`, `DropOutside`, `Cancel`, `Fail`), or simulate a cross-process drop with `app.DropValue`.
