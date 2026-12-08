---
title: Accessibility
description: Labels, roles, values, actions and focus for screen readers and keyboards.
group: Core concepts
order: 32
---

`ui`'s components are accessible already. This page is for views you build yourself.

## What a screen reader reads

- `Label`: what it says. A text without a label reads its content.
- `Role`: what it is, such as `core.RoleButton`, `RoleHeader`, `RoleCheckbox` or `RoleAdjustable`.
- `Hint`: what activating it does.
- `LabelFunc` and `HintFunc` follow signals, such as a language change.

```go
core.View{
	Role:  core.RoleButton,
	Label: "Add to cart",
	Hint:  "Adds the item and opens the cart",
	OnPress: add,
	Children: []core.Node{core.Icon{SVG: lucide.ShoppingCart}},
}
```

`Accessible` reads a group as one element, so a card's name and price come together:

```go
core.View{Accessible: true, Label: "Apples, $1.20 a kilo", Children: []core.Node{
	core.Text{Content: "Apples"},
	core.Text{Content: "$1.20 a kilo"},
}}
```

- `AccessibilityElementsHidden` hides decoration, such as a chevron.
- `AccessibilityValue` gives a value, such as a slider's number.
- `Checked`, `Selected`, `Expanded`, `Busy` and `Invalid` report a control's state.

## Visible labels

`LabelFor` ties a text to a control: pressing the text focuses the control, and the text names it.

```go
field := new(core.Ref)
return core.View{Children: []core.Node{
	core.Text{Content: "Email", LabelFor: field},
	base.Input{Ref: field},
}}
```

`LabelledBy` names a control from several elements.

## Actions

`AccessibilityActions` lists what a screen reader can do on an element, such as increment and decrement; `OnAccessibilityAction` handles them.

```go
core.View{
	Role: core.RoleAdjustable,
	Label: "Quantity",
	AccessibilityValue: func() core.AccessibilityValue {
		return core.AccessibilityValue{Max: 10, Now: float32(n.Get()), Text: fmt.Sprintf("%d items", n.Get())}
	},
	AccessibilityActions: []core.AccessibilityAction{{Name: core.ActionIncrement}, {Name: core.ActionDecrement}},
	OnAccessibilityAction: func(name string) {
		if name == core.ActionIncrement {
			n.Update(func(v int) int { return v + 1 })
		} else {
			n.Update(func(v int) int { return v - 1 })
		}
	},
	Children: quantityControls,
}
```

## Live changes

`LiveRegion` announces a view's text when it changes. `core.LiveRegionPolite` waits; `LiveRegionAssertive` interrupts. `cx.Announce` says one message.

```go
core.Text{ContentFunc: func() string { return fmt.Sprintf("%d items in the basket", count.Get()) },
	LiveRegion: core.LiveRegionPolite}
```

## Focus and the keyboard

On desktops, the web and Apple TV, views that take presses are Tab stops. Return and Space press the focused view, and arrow keys move through tabs, radio groups and menus.

- `NoFocus` removes a stop; `Focusable` adds one.
- `Style.FocusVisible` draws a focus ring only for keyboard focus.
- `Ref.Focus()` moves focus; `core.FocusedRef(cx)` remembers where it was, to restore it later.
- Phones with a hardware keyboard can focus pressables too.

## The user's settings

`cx.Env()` reports `ScreenReader()`, `ReduceMotion()`, `IncreaseContrast()`, `FontScale()` and `RTL()`. Text follows the user's text size unless `NoFontScaling` is set.

On iPhone, NSGo maps its 13-point body size to the system's 17-point body size. Pass `nsgo.UseAuthoredFontSizes()` to `nsgo.Run` to use the app's own font sizes as the baseline for Dynamic Type.
