---
title: Text
description: Show text with spans, fonts, selection and documents.
group: Core concepts
order: 23
---

## A text

`core.Text` is one paragraph, laid out by the platform's text engine. It wraps inside its box.

```go
core.Text{Content: "Hello from NSGo", Style: core.Style{
	FontSize:   15,
	LineHeight: 22,
	FontWeight: core.FontWeightSemibold,
}}
```

- `Content` is fixed; `ContentFunc` follows signals.
- `MaxLines` limits lines, and `EllipsizeMode` places the "…".
- `AdjustsFontSizeToFit` shrinks text to fit, down to `MinimumFontScale`.
- Text inherits `FontSize`, `Color`, `LineHeight` and other text fields from the views around it, as in CSS.

## Runs and links

`Spans` builds a text from runs, each with its own style. A span with `OnPress` is a link.

```go
core.Text{Style: core.Style{FontSize: 15}, Spans: []core.Span{
	{Content: "By continuing you agree to the "},
	{Content: "terms", Style: core.Style{TextDecoration: core.TextDecorationUnderline}, OnPress: openTerms},
	{Content: " and the "},
	{Content: "privacy policy", Style: core.Style{TextDecoration: core.TextDecorationUnderline}, OnPress: openPrivacy},
	{Content: "."},
}}
```

- `SpansFunc` rebuilds spans as signals change, updating only what differs.
- A span's `Background` and `CornerRadius` draw a box behind its words.
- `Attachment` puts a view, such as an icon, inside the line:

```go
core.Text{Style: core.Style{FontSize: 17, LineHeight: 24}, Spans: []core.Span{
	{Content: "Search with "},
	{Attachment: core.Icon{SVG: lucide.Search, Style: core.Style{FontSize: 17}}},
	{Content: " NSGo"},
}}
```

## Fonts

`FontFamily` takes a family or a CSS-style list, each family covering characters the earlier ones lack. `core.FontMonospace` is the system's fixed-pitch font. `FontAxes` and `FontFeatures` set variable axes and OpenType features.

Ship fonts under `resources/` and register them at start, or register bytes later:

```go
func main() { nsgo.Run(Root, nsgo.Fonts("fonts/Inter-Regular.ttf", "fonts/Inter-Bold.ttf")) }

cx.RegisterFont(data) // a TrueType or OpenType face
```

`Language` sets a text's language, which picks regional character forms, such as Japanese kanji:

```go
core.Text{Spans: []core.Span{
	{Content: "日本語: "},
	{Content: "直 骨 角", Style: core.Style{Language: "ja"}},
}}
```

Text follows the user's text size unless `NoFontScaling` is set; `MaxFontSizeMultiplier` caps it.

## Selection

`SelectableOn` lets the user select and copy a text. A `View` with `Selectable` selects its texts together, like a web page. `OnTextSelection` reports the selection as text, Markdown and HTML, with `Bounds`, the box of its lines, and `FocusBounds`, the caret where the user's drag ended, both in the view: move them into the surface with the view's `Ref.Bounds` to anchor an `Overlay` beside the selection.

On iOS, iPadOS and macOS, `SelectionActions` adds the app's own items, each a `Name` and a `Label`, to the system's selection menu: after Copy and Select All in the edit menu, and at the end of the secondary-click menu. `OnSelectionAction` receives the chosen item's `Name`; the selection it acts on is the one `OnTextSelection` last reported. `SelectionActionsFunc` changes the items with the app's state, and `nsgotest`'s `App.SelectionAction` chooses one in a test. Other targets show no such menu, so offer the same actions there another way, such as an `Overlay` beside the selection.

A double click or a long press selects a word. On macOS and iOS words come from the system's dictionary, which splits Chinese and Japanese into words; elsewhere they follow Unicode's word boundaries. `cx.WordRange` and `cx.NextWord` give the same words for an app's own text handling, in UTF-16 offsets.

`cx.MeasureText` measures a string in a font.

## Documents

`base/textview` shows Markdown or HTML: headings, lists, tables, code, images, formulas and links.

```go
textview.TextView{
	Markdown: "## NSGo\n\nNative views from **Go**.",
	Styles:   ui.TextViewStyles(cx),
	OnLinkPress: func(e textview.LinkPressEvent) {
		if strings.HasPrefix(e.URL, "#") {
			return
		}
		cx.OpenURL(e.URL, nil)
	},
}
```

- **Formulas and diagrams**: add [NSGo Formula](https://github.com/nsgo-dev/nsgo-formula) or [NSGo Diagram](https://github.com/nsgo-dev/nsgo-diagram) to `Plugins` to draw TeX and Mermaid. Any `textview.Plugin` can draw a code language.
- **Streaming**: `Options.Streaming` shows a document arriving in pieces, such as a chat reply, without flashing half-written Markdown. `FadeIn` fades new characters in.
- **Search**: a `textview.Search` finds and highlights text across views:

```go
search := textview.NewSearch(cx)
textview.ProvideSearch(cx, search)
search.SetQuery("readme")
search.Open()
```

## Rich text editing

`ui/richeditor.View` edits rich text with the theme's look; `base/richeditor` has the unstyled form. On phones, a long press selects and the system's edit menu offers Copy, Cut and Paste.

Set `ClipboardTextSerializer` on a `base/richeditor` plugin to choose the plain text for Copy and Cut. For a source editor that stores each line in a paragraph, return `slice.Content.TextBetween(0, slice.Content.Size, "\n", "")` to preserve line breaks and blank lines.

For a custom text control, `Ref.OpenEditMenu` opens the system's edit menu over a focused `core.Input`, and `Input.OnCaretDrag` receives `core.CaretDrag` offsets from a software keyboard's trackpad gesture (such as iOS's spacebar drag).
