### Added

- Implement Windows OLE value-drag sessions (`desktop.StartDrag`, `DragSession`, `Desktop.OnValueDrop`) using pure-Go COM `IDataObject`, `IEnumFORMATETC`, `IDropSource`, extended `IDropTarget` and `IDragSourceHelper`/`IDropTargetHelper` over `DoDragDrop`, with synchronous in-process session lookup, framed `dev.nsgo.drag-value` cross-process payloads, Escape/cancel vs drop-outside disambiguation, single `OnEnd` delivery when the source view or window closes during drop, and coexistence with `OnFileDrop` (#4756 by @oneo-me).
