---
title: 拖放
description: 在视图之间拖动值，以及把文件拖出应用。
group: 核心概念
order: 29
---

## 应用内拖放

`base/dragdrop` 在同一个 `Area` 中连接 `Source` 和 `Target`：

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

- `Data` 在开始拖动时运行。返回切片可以一起拖动多个条目；返回 nil 则禁止拖动。
- `Preview` 跟随指针；没有时显示来源的标签。
- `Accept` 决定目标接受什么，`OnDrop` 处理放下。`OnEnter` 和 `OnLeave` 可以高亮目标。
- `Activation: dragdrop.AfterLongPress` 等待长按，这样滑动仍然能滚动。
- `OnEnd` 报告是否放下了。

拖动只是捷径：请为同一操作提供菜单项或按钮。用 `app.DragTo("id:poster", "id:playlist")` 测试（[测试](testing.md)）。

从其他应用拖入的文件通过 `OnFileDrop` 到达。

## 把文件拖出应用

在桌面上，`Desktop.DragFiles` 让视图把文件拖到访达、资源管理器、邮件或任何接受文件的应用：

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

- 对方应用复制文件；`DragFilesMove` 允许它移动文件。
- `OnDragFilesEnd` 报告 `core.DragCopied`、`DragMoved`、`DragLinked` 或 `DragCancelled`。
- 手机和 Web 忽略它。

用 `app.DragFilesOut("id:recording", core.DragCopied)` 测试。

## 跨窗口拖动值

在桌面平台上（Linux X11/Wayland、macOS 以及 Windows OLE），应用在自己的指针手势越过阈值后调用 `desktop.StartDrag` 启动原生拖放会话，目标视图通过 `Desktop.OnValueDrop` 接收：

```go
// 窗口 1 中的源视图：在自己的手势中启动拖放会话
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

// 同一窗口或另一窗口中的目标视图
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

- `desktop.StartDrag` 返回带有 `ID()` 和 `Cancel()` 的 `*desktop.DragSession`；在不支持的目标（移动端、Web、模拟环境和非窗口作用域）上返回 `desktop.ErrDragUnsupported`，`Type` 为空时返回 `desktop.ErrDragInvalid`。可用 `desktop.CanStartDrag(cx)` 提前检查。
- `DragOptions.OnEnd` 归会话所有而非源视图：即使放下时删除源视图或关闭源窗口，它仍会恰好触发一次。`DragResult` 同时包含 `Operation` 与 `Reason`（`DragEndCompleted`、`DragEndNoTarget`、`DragEndCancelled`、`DragEndFailed`），可区分 Escape 取消与拖到无目标区域松手。在 Windows OLE 上，`DoDragDrop` 在 UI 线程上运行模态消息循环（仍会分发窗口更新）；外部目标在 `Drop` 中返回 `DROPEFFECT_NONE` 拒绝时报告 `DragEndNoTarget`，而 Escape、右键取消、失去捕获和 `Cancel()` 报告 `DragEndCancelled`。
- 进程内拖动（同窗口或跨窗口）在进入、移动和放下时都会同步带上 `SessionID`、`Data` 和 `Value`；跨进程拖动仅在放下时携带 `Data`（`SessionID == 0` 且 `Value == nil`）。
- `Actions` 默认为 `DragActionCopy`；仅支持单一操作时直接传入对应标志（如 `DragActionMove`）。`DropValueTypes` 过滤类型，`DropValueActions` 限制可接受的操作。
- 在无头测试中触发应用手势后，通过 `app.ValueDrag()`（`MoveTo`、`MoveToPoint`、`Leave`、`DropOn`、`DropAt`、`DropOutside`、`Cancel`、`Fail`）或 `app.DropValue` 进行测试。
