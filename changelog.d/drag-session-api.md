### Breaking

- Replace `core.DesktopViewProps.DragValue`, `DragValueMove`, `OnDragValueEnd` and `core.DragValue` with an explicit desktop drag session API `desktop.StartDrag(cx, desktop.DragOptions{...})` (`*desktop.DragSession`, `desktop.DragResult`, `desktop.DragEndReason`), add `core.DesktopViewProps.DropValueActions` and session/in-process fields on `core.ValueDropEvent`, and replace `nsgotest`'s `StartValueDrag`/`DragValueTo`/`DragValueOut` with `ValueDrag`/`ActiveValueDrag` (`DropOutside`/`Cancel`/`Fail`) and `DropValue(selector, valueType, data, actions...)` (#4756 by @oneo-me): start drags from your own gesture with

  ```go
  sess, err := desktop.StartDrag(cx, desktop.DragOptions{
  	Type:    "myapp.tab",
  	Data:    []byte(tab.ID),
  	Value:   tab,
  	Actions: desktop.DragActionMove,
  	OnEnd:   func(res desktop.DragResult) { /* check res.Operation and res.Reason */ },
  })
  ```

### Fixed

- Drive Linux desktop value drags from explicit `GdkDrag` (`gdk_drag_begin`) and surface-level `GtkDropTargetAsync` with synchronous in-process `gdk_drop_get_drag` lookup so same-surface and cross-window drops work on X11 and Wayland without synthesizing `EventMouseUp(Clicks == 0)` or dropping `OnEnd` when a drop deletes the source view, and align macOS `NSDraggingSession` with the same session-owned completion, single action, drag icon/hotspot and synchronous in-process payload contract (#4756 by @oneo-me).
