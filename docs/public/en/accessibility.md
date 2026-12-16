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

## Active descendant and controlled elements

When keyboard focus stays on a search field or combobox while arrow keys move through popup suggestions, `ActiveDescendant` (`ActiveDescendantFunc`) identifies the highlighted option and `Controls` (`ControlsFunc`) lists the elements the control owns, in declared order:

```go
listRef, optRef := new(core.Ref), new(core.Ref)
core.Input{
	Role:                 core.RoleCombobox,
	Expanded:             open.Get,
	ActiveDescendantFunc: active.Get,
	Controls:             []*core.Ref{listRef},
}
```

- Targets mounted later resolve automatically without refocusing the control.
- Unmounted, hidden, detached, duplicate, self, cross-surface, cross-confinement, and recycled `core.List` row references are cleared automatically.
- `base.Combobox`, `base.Select`, `base.Command`, `base.SuggestList` (via `core.Suggest`), and `base.TokenInput` wire their popup listbox and highlighted option automatically while keeping keyboard focus in the input.
- Web maps them to `aria-activedescendant` and `aria-controls`; Linux GTK 4 exposes `active-descendant` and `controls` relations; macOS exposes `AXActiveElement` and `AXLinkedUIElements` and announces active-descendant changes; Windows UIA exposes `ControllerFor` and raises active-descendant announcements; iOS, tvOS, and Android announce active-descendant changes without moving focus (UIKit and Android `AccessibilityNodeInfo` have no native `controls` relation API). In `nsgotest`, inspect them with `App.ActiveDescendant` and `App.Controls`.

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
- `View.FocusScope` confines Tab, Shift+Tab, `core.MoveFocus` and `gamepad.EnableFocusNavigation` to that view's subtree while focus is inside it without blocking pointer input outside; modals still take precedence, and `core.MoveFocusWithin` navigates within a specific `Ref`.
- `Style.FocusVisible` draws a focus ring only for keyboard focus.
- `Ref.Focus()` moves focus; `core.FocusedRef(cx)` and `Ref.HoldsFocus()` reflect pending focus changes within the same step so you can inspect or restore focus immediately.
- Phones with a hardware keyboard can focus pressables too.

## The user's settings

`cx.Env()` reports `ScreenReader()`, `ReduceMotion()`, `IncreaseContrast()`, `Captions()`, `MonoAudio()`, `DifferentiateWithoutColor()`, `DimFlashingLights()`, `SwitchControl()`, `FontScale()` and `RTL()`. Each is a signal that updates when the system changes it, and reports `false` on targets without a system API for it:

- `Captions()`: iOS, tvOS, macOS and Android.
- `MonoAudio()`: iOS, tvOS, Android and Windows.
- `DifferentiateWithoutColor()`: iOS, tvOS, macOS and watchOS.
- `DimFlashingLights()`: iOS, tvOS (16.4+) and macOS (13.3+).
- `SwitchControl()`: iOS, tvOS, macOS, watchOS and Android (Switch Access).

Text is drawn at the size the app sets, the same on every device, and follows the user's text size unless `NoFontScaling` is set.

## Canvas accessibility

Custom-drawn `core.Canvas` controls expose semantic children to screen readers and `nsgotest` through `Drawing.Node(core.CanvasNode{...})`. Each node carries an `ID`, `Bounds`, `Role`, `Label`, `Hint`, numeric range (`Value`, `Min`, `Max`, `Step`) and `ValueText`, states (`Selected`, `Disabled`, `Expanded`, tri-state `Checked`, `Busy`), `Live` region, and `Actions`. Handle screen-reader actions on `core.Canvas.OnAccessibilityAction` and move focus programmatically with `Ref.SetAccessibilityFocusNode(id)`.

## Target support

| Target | Assistive technology | Standard views | `CanvasNode` |
| --- | --- | --- | --- |
| macOS | VoiceOver (`NSAccessibility`) | Supported | Supported |
| iOS | VoiceOver (`UIAccessibility`) | Supported | Supported |
| tvOS | VoiceOver (`UIAccessibility` + Focus Engine) | Supported | Supported |
| Android | TalkBack (`AccessibilityNodeInfo` / `AccessibilityNodeProvider`) | Supported | Supported |
| Windows | Narrator / NVDA (UI Automation) | Supported (standard UIA patterns; no custom-action menu) | Partial (`Invoke`, `RangeValue`, `Toggle`, `ExpandCollapse`, `SelectionItem`, live regions, focus; `CanvasActionScroll` / `CanvasActionDismiss` fall back to keyboard or pointer) |
| Linux | Orca (GTK 4 `GtkAccessible` / AT-SPI) | Partial (no GTK grouping or custom-action menu) | Supported |
| Web | VoiceOver / NVDA / JAWS (WAI-ARIA DOM) | Supported (standard keyboard actions; no custom-action menu) | Supported |
| watchOS | VoiceOver (SwiftUI modifiers) | Partial (labels, hints, values, traits, Digital Crown; no live regions or programmatic focus) | Unsupported (no-op; canvas draws normally with view-level label/hint) |
| HarmonyOS | HarmonyOS Screen Reader (ArkUI) | Partial (labels, hints, disabled/invalid, `Announce`; no roles, focus, or actions yet) | Unsupported (no-op; canvas draws normally with view-level label/hint) |
| Mini programs | Host ARIA attributes | Partial (roles, labels, states, `aria-live`; no ranges, focus, or actions) | Unsupported (no-op; canvas draws normally with view-level ARIA) |
| Mini games | None (canvas-only runtime) | Fallback (kept in engine/`nsgotest`; no host accessibility tree) | Unsupported (no-op; inspectable in `nsgotest`) |
| TUI | Terminal emulator screen reader | Fallback (keyboard Tab focus supported; no OS accessibility tree) | Unsupported (empty cell box; inspectable in `nsgotest`) |
