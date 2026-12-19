---
title: Lists and scrolling
description: Native scroll views, and lists that build only the rows on screen.
group: Core concepts
order: 26
---

## A scroll view

`core.Scroll` is the platform's own scroll view: flings, bounces and scroll bars are native. Children stack in a column, or a row with `Horizontal`.

```go
core.Scroll{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
	core.View{Style: core.Style{Padding: core.All(16), Gap: 12}, Children: rows},
}}
```

Put padding on the content, not around the scroll view, so the scroll bar stays at the edge.

- `Behavior` sets paging, snapping, bouncing and when the keyboard hides.
- `OnRefresh` and `Refreshing` add pull to refresh.
- `MinZoomScale` and `MaxZoomScale` allow pinch zoom.
- `OnScroll` reports the offset; `Ref` scrolls from code with `ScrollTo`, `ScrollToEnd` and `ScrollBy`.

```go
page := core.Scroll{
	OnScroll: func(e core.ScrollEvent) { y.Set(e.Offset.Y) },
	Behavior: core.ScrollBehavior{
		Paging:                    true,
		KeyboardDismissMode:       core.KeyboardDismissOnDrag,
		KeyboardShouldPersistTaps: core.KeyboardTapsHandled,
	},
	Children: []core.Node{...},
}
```

## A list

`core.List` shows any number of rows and builds only those near the screen. `Count` says how many, `Row` builds one, and `Key` keeps each row with its item.

```go
core.List{
	Count:         func() int { return len(items.Get()) },
	Key:           func(i int) any { return items.Get()[i].ID },
	EstimatedSize: 56,
	Row: func(cx *core.Scope, r core.ListRow) core.Node {
		return core.View{Style: core.Style{Padding: core.All(12)}, Children: []core.Node{
			core.Text{ContentFunc: func() string { return items.Get()[r.Index()].Title }},
		}}
	},
}
```

Rows are recycled: read `r.Index()` inside functions such as `ContentFunc`, not once while building the row.

- `Header`, `Footer`, `Empty` and `Separator` fill around and between rows.
- `NumColumns` makes a grid; `Horizontal` scrolls across.
- `StickyHeaderIndices` pins rows, such as section headers.
- `OnLoadMore` runs near the end, for loading the next page.
- `Alignment: core.ListAlignEnd` starts at the end and follows new rows, as a chat does.
- `AnimateFollowEnd` animates large follow-end jumps (at least a quarter of the viewport) on non-inverted lists while keeping small increments immediate, retargeting mid-flight growth, cancelling on drag, and falling back to immediate following under reduced motion.
- `Ref.ScrollToIndex` scrolls to a row.
- `RowType` pools spare cells by a comparable row kind (read inside `Row` via `r.Type()`), so lists with mixed row shapes recycle each kind without `Dynamic` rebuilding native views.
- `RetainNearbyRows` keeps previously bound rows active for three extra viewports on each side. This uses more memory but avoids rebinding expensive rows on a short scroll back. Only spare cells count toward `MaxCells`.
- `MaxCells` bounds the spare cells kept for reuse, disposing the oldest ones first to free decoded images and other resources (`0` keeps all).

```go
core.List{Ref: list, Count: count, EstimatedSize: 64, Row: row, OnLoadMore: loadMore,
	StickyHeaderIndices: headers(cx), Footer: core.View{Style: core.Style{Height: core.Pt(24)}}}
```

## Cards in columns

`ui.Masonry` lays cards of different heights out in columns that share the width, as a wall of cards does. As many columns as fit at least `MinColumnWidth` wide, `Gap` apart, share the width; each card goes under the column shortest so far, by the height it measures.

```go
ui.Masonry{
	MinColumnWidth: 260,
	Gap:            12,
	Padding:        core.All(16),
	Count:          func() int { return len(groups.Get()) },
	Key:            func(i int) any { return groups.Get()[i].Owner },
	Item: func(cx *core.Scope, index func() int) core.Node {
		return groupCard(cx, groups.Get()[core.Untracked(cx, index)])
	},
}
```

- It scrolls up and down, and lays the cards out again as its width or a card's height changes.
- `Key` keeps each card as the cards change, moving it to its new place.
- It builds every card: for many rows of one height, use a list.

## Tables

`base/datatable` shows a million rows with a sticky header, fixed columns, sorting, selection, and resizing and moving columns. `base.Table` is a plain table for small data, and `base/plot` draws charts.
