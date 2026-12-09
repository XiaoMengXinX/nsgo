---
title: Scroll
description: The platform's scroll view, with paging, snapping, zoom and refresh.
group: Components
order: 49
---

`core.Scroll` is the platform's own scroll view. It fills its container and its content scrolls.

```go preview=scroll/basic height=240
core.Scroll{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
	core.View{Style: core.Style{Padding: core.All(16), Gap: 12}, Children: rows},
}}
```

Put padding on the content, so the scroll bar stays at the edge.

## Behavior

`Behavior` sets paging, snapping, bouncing and when the keyboard hides:

```go preview=scroll/paging height=240
core.Scroll{
	Behavior: core.ScrollBehavior{
		Paging:                    true,
		KeyboardDismissMode:       core.KeyboardDismissOnDrag,
		KeyboardShouldPersistTaps: core.KeyboardTapsHandled,
	},
	Children: pages,
}
```

- `Horizontal` scrolls across.
- `MinZoomScale` and `MaxZoomScale` allow pinch zoom.
- `HideIndicator` hides the scroll bar; `Bar` draws your own.

## Pull to refresh

Set `OnRefresh`, and `Refreshing` while the work runs:

```go
refreshing := core.NewSignal(cx, false)
core.Scroll{
	Refreshing: refreshing.Get,
	OnRefresh:  func() { refreshing.Set(true); reload(cx) },
	Children:   content,
}
```

## Scrolling from code

`Ref` scrolls with `ScrollTo` and `ScrollToEnd`. `ScrollBy` moves the offset by a delta and keeps a drag or glide going, for making up a row above that measured taller than its estimate. A view inside scrolls itself into view with `Reveal`:

```go
row.Reveal(core.RevealOptions{Vertical: core.ScrollAlignCenter, Animated: true})
```

`OnScroll` reports the offset; `OffsetValues` follows it each frame, for a header that collapses as you scroll.

`AnchorContent` keeps the reader's place when content is added above, as when older chat messages load.

To let scrolls that start over a floating sibling view (such as an overlay bar with buttons) scroll a `core.Scroll` or `core.List` behind it while keeping presses on the overlay working, set `ScrollTarget` on the `core.View` to return the scroll view's `*core.Ref`. Supported on macOS, Windows, Linux and Android, and for vertical touch drags on iOS. Read the current target from a signal if the overlay serves multiple lists.

## Edges

Each platform keeps its own edge effect: a rubber band on macOS and iOS, a stretch on Android, a stop on Windows and Linux.
