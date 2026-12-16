# Accessibility capability matrix, semantic-tree contract and screen-reader verification

NSGo bridges semantic accessibility properties for both standard views (`core.View`, `core.Text`, `core.Input`, etc.) and custom-drawn `core.Canvas` controls (`core.CanvasNode`) to each target's assistive technology. This document defines the machine-checked accessibility capability matrix, the shared `CanvasNode` semantic-tree contract, and the release-gate manual verification checklist for real screen readers.

For low-level prop resolution (`LabelFor`, `LabelledBy`, tooltips, focus modality, and confinement), see [interaction](interaction.md#accessibility). For the overall 12-target driver matrix, see [platform capabilities](platform-capabilities.md).

## Machine-checked capability matrix

The single source of truth is [`accessibility-capabilities.yaml`](../../accessibility-capabilities.yaml) at the repository root, verified automatically in CI by `internal/moduletest/a11y_capabilities_test.go` (`TestAccessibilityCapabilitiesMatrix`):

- Every one of NSGo's 12 canonical targets (`macos`, `ios`, `tvos`, `watchos`, `android`, `windows`, `linux`, `web`, `tui`, `miniprogram`, `minigame`, `harmonyos`) must be declared.
- Every `driver.CanvasAction` constant (`internal/driver/accessibility.go`), every exported `driver.CanvasNode` field (`internal/driver/canvas.go`), and the accessibility `driver.ItemKind` constants (`ItemAnnounce`, `ItemAccessibilityLabel`, `ItemAccessibilityFocus`) must match the contract list 1:1.
- Every `partial` entry must explain its boundary in `notes`; every `fallback` or `unsupported` entry must declare deterministic `fallback` or `degraded_behavior`.
- Every path listed in `verification.automated_tests` must exist on disk.
- Marking `real_screen_reader.status: verified` requires a non-empty `verified_on` hardware/OS record, preventing unverified automated bridge tests from being misreported as manual screen-reader sign-off.

### Standard views

| Target | Assistive technology | Roles, labels & hints | Values & states | Focus & traversal | Actions | Live regions & announcements |
| --- | --- | --- | --- | --- | --- | --- |
| `macos` | VoiceOver (`NSAccessibility`) | `supported` | `supported` | `supported` | `supported` | `supported` |
| `ios` | VoiceOver (`UIAccessibility`) | `supported` | `supported` | `supported` | `supported` | `supported` |
| `tvos` | VoiceOver (`UIAccessibility` + Focus Engine) | `supported` | `supported` | `supported` | `supported` | `supported` |
| `watchos` | VoiceOver (SwiftUI modifiers) | `partial` | `partial` | `partial` | `partial` | `unsupported` |
| `android` | TalkBack (`AccessibilityNodeInfo`) | `supported` | `supported` | `supported` | `supported` | `supported` |
| `windows` | Narrator / NVDA (UI Automation) | `supported` | `supported` | `supported` | `partial` | `supported` |
| `linux` | Orca (GTK 4 `GtkAccessible` / AT-SPI) | `partial` | `supported` | `supported` | `partial` | `supported` |
| `web` | VoiceOver / NVDA / JAWS (WAI-ARIA DOM) | `supported` | `supported` | `supported` | `partial` | `supported` |
| `tui` | Terminal emulator screen-reader output | `fallback` | `fallback` | `supported` | `fallback` | `fallback` |
| `miniprogram` | Host mini-program ARIA markup | `partial` | `partial` | `unsupported` | `unsupported` | `partial` |
| `minigame` | None (canvas-only runtime) | `fallback` | `fallback` | `fallback` | `fallback` | `fallback` |
| `harmonyos` | HarmonyOS Screen Reader (ArkUI attributes) | `partial` | `partial` | `unsupported` | `unsupported` | `partial` |

Key standard-view platform boundaries (recorded in full in `accessibility-capabilities.yaml`):

- **Custom action menus**: macOS (`NSAccessibilityCustomAction`), iOS/tvOS (`UIAccessibilityCustomAction`), and Android (`AccessibilityAction` with stable IDs) expose custom actions. Windows UIA, Linux GTK 4, and Web WAI-ARIA have no arbitrary custom-action menu API and map standard patterns/keyboard actions cleanly.
- **Row and item set positions**: Web, Linux, macOS (`AXIndex`/`AXRowCount` only), and Windows (`PositionInSet`/`SizeOfSet` only) expose partial or full position metadata; remaining backends are tracked in [roadmap](../roadmap.md#keyboard-popups-and-screen-readers).
- **Active descendant and controlled elements**: `core.View` and `core.Input` resolve `ActiveDescendant` / `ActiveDescendantFunc` and `Controls` / `ControlsFunc` refs dynamically across late mounts, unmounts, and `core.List` row recycling (`core/labels.go`), wired automatically on `base.Combobox`, `base.Select`, `base.Command`, `base.SuggestList` (via `core.Suggest`), and `base.TokenInput`, and inspectable in `nsgotest` (`App.ActiveDescendant`, `App.Controls`). Web maps them to `aria-activedescendant` and `aria-controls`; Linux GTK 4 sets `GTK_ACCESSIBLE_RELATION_ACTIVE_DESCENDANT` and `GTK_ACCESSIBLE_RELATION_CONTROLS` (AT-SPI `CONTROLLER_FOR`); macOS exposes `AXActiveElement` and `AXLinkedUIElements` and posts `NSAccessibilityAnnouncementRequestedNotification` on active-descendant changes without moving keyboard focus; Windows UIA exposes `UIA_ControllerForPropertyId` and raises `UiaRaiseNotificationEvent` (`NotificationProcessing_MostRecent`) from the active option's provider without moving keyboard focus; iOS/tvOS (`UIAccessibility`) and Android (`AccessibilityNodeInfo`, capability-negotiated via `CAP_ACTIVE_DESCENDANT` and awaiting the next `classes.dex` rebuild) have no native controls/active-descendant relation APIs, so they announce active-descendant changes via VoiceOver/TalkBack without moving focus while treating `Controls` as a safe no-op.
- **watchOS**: Exposes SwiftUI element traits, labels, hints, spoken values/states, disabled/hidden/modal flags, and Digital Crown increment/decrement on adjustable views (`internal/platform/watchos/access.go`, `crown.go`), while `ItemAnnounce`, `ItemAccessibilityFocus`, `LiveRegion`, and custom `AccessibilityActions` are safe no-ops.

### `CanvasNode` accessibility

| Target | Overall | Focus traversal | Name / value / role / state | Actions | Live regions | Geometry updates | Real screen-reader verification |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `macos` | `supported` | `supported` | `supported` | `supported` | `supported` | `supported` | `pending` — VoiceOver (macOS) |
| `ios` | `supported` | `supported` | `supported` | `supported` | `supported` | `supported` | `pending` — VoiceOver (iOS) |
| `tvos` | `supported` | `supported` | `supported` | `supported` | `supported` | `supported` | `pending` — VoiceOver (tvOS) |
| `android` | `supported` | `supported` | `supported` | `supported` | `supported` | `supported` | `pending` — TalkBack (Android) |
| `windows` | `partial` | `supported` | `supported` | `partial` | `supported` | `supported` | `pending` — Narrator / NVDA (Windows) |
| `linux` | `supported` | `supported` | `supported` | `supported` | `supported` | `supported` | `pending` — Orca (Linux) |
| `web` | `supported` | `supported` | `supported` | `supported` | `supported` | `supported` | `pending` — VoiceOver / NVDA (Web) |
| `watchos` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `not_applicable` |
| `tui` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `not_applicable` |
| `miniprogram` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `not_applicable` |
| `minigame` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `not_applicable` |
| `harmonyos` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `unsupported` | `not_applicable` |

Notes on `windows` `CanvasNode` actions (`partial`): `internal/platform/windows/uia.go` exposes `Invoke` (with center-press fallback), `RangeValue` (increment/decrement with numeric `Value`), `Toggle`, `ExpandCollapse`, and `SelectionItem` natively on canvas child providers, along with `LiveSetting`/`LiveRegionChanged`, `BoundingRectangle`, and `focusCanvasNode`. Dedicated UIA patterns for `CanvasActionScroll` and `CanvasActionDismiss` are not yet exposed on canvas child providers; those actions degrade safely to keyboard shortcuts or pointer interaction.

### Unsupported targets and degraded behavior

Targets that cannot expose virtual `CanvasNode` children MUST never panic, hang, or corrupt sibling accessibility trees:

| Target | Why `CanvasNode` is unsupported | Deterministic degraded behavior |
| --- | --- | --- |
| `watchos` | `internal/platform/watchos/watchos.go` renders `KindCanvas` via Core Graphics and does not expose SwiftUI sub-elements for `Drawing.Nodes`. | Canvas draws normally and keeps view-level `Canvas.Label`/`Hint` props; `Drawing.Nodes` and `Ref.SetAccessibilityFocusNode` act as safe no-ops. |
| `tui` | Terminal character grids cannot rasterize `KindCanvas` or expose a native OS accessibility tree. | `KindCanvas` mounts as an empty cell box; `Drawing.Nodes` and `Ref.SetAccessibilityFocusNode` act as safe no-ops while remaining inspectable in headless `nsgotest`. |
| `miniprogram` | Mini-program host `<canvas>` nodes do not expose virtual child accessibility nodes from logic-layer WebAssembly. | Canvas renders via `canvas2d` and keeps view-level ARIA attributes; `Drawing.Nodes` and `Ref.SetAccessibilityFocusNode` act as safe no-ops without host errors. |
| `minigame` | Canvas-only mini-game hosts expose no native node-level accessibility tree to the host OS. | Drawings paint directly onto the game screen canvas; `Drawing.Nodes` and `Ref.SetAccessibilityFocusNode` act as safe no-ops while remaining inspectable in `nsgotest`. |
| `harmonyos` | ArkUI `CanvasRenderingContext2D` host does not yet expose virtual child accessibility nodes for `Drawing.Nodes`. | Canvas renders via ArkUI 2D context and keeps view-level `accessibilityText`/`accessibilityDescription`; `Drawing.Nodes` and `Ref.SetAccessibilityFocusNode` are dropped cleanly as no-ops. |

## Shared `CanvasNode` semantic-tree contract

Every backend that supports `CanvasNode` (`macos`, `ios`, `tvos`, `android`, `windows`, `linux`, `web`) and headless `nsgotest` must uphold one shared semantic-tree contract, exercised deterministically by `nsgotest/a11y_contract_test.go` and `core/canvas_node_accessibility_test.go`:

1. **Identity, in-place reconciliation, and programmatic focus (`TestCanvasNodeContractFocusTraversalAndConfinement`, `TestMatchCanvasNodesAndFocusResolution`)**:
   - A node's stable identifier is `NodeID()` (`ID`, falling back to `TestID`).
   - Backends reconcile native accessibility elements/widgets in place via `driver.MatchCanvasNodes` (matching named nodes by unique `NodeID` and unnamed nodes by index, preserving GTK4 role immutability on Linux) and track focus across reorders and removals via `driver.ResolveCanvasFocusIndex`, so assistive-technology focus survives redraws, value/state updates, bounds moves, and node reorders without dropping focus or leaking elements.
   - `Ref.SetAccessibilityFocusNode(id)` moves assistive-technology focus to the matching node and preserves it across redraws, value/state updates, and node reordering as long as a node with that `NodeID` stays present.
   - Empty `id` is a no-op that never clears existing focus; removing the focused node or unmounting the canvas clears focus cleanly; focusing an unknown `id` never focuses an unrelated node.
   - `SetAccessibilityFocusNode` obeys `Scope.Confine`: an unactivated confined subtree cannot steal accessibility focus, while user input inside the confined subtree permits focus movement.
2. **Spoken name, hint, role, value, and state updates (`TestCanvasNodeContractNameValueRoleStateUpdates`)**:
   - Reactive changes to `Label`, `Hint`, `Role`, numeric range (`Min`, `Max`, `Value`, `Step`, with `RangeStep()` defaulting to `(Max-Min)/10`), `ValueText`, `Selected`, `Disabled`, `Expanded` (`Unset`/`False`/`True`), `Checked` (`Unset`/`False`/`True`/`Mixed`), `Busy`, and `Live` (`None`/`Polite`/`Assertive`) update the semantic element in place without stale attributes.
3. **Actions, press fallback, and disabled enforcement (`TestCanvasNodeContractActionsAndPressFallback`)**:
   - When `Actions == 0` and `!Disabled`, `EffectiveActions()` infers role/state defaults (`RoleAdjustable`/`RoleSpinButton` → increment & decrement; interactive controls / `Expanded` / `Checked` → activate; `RoleDialog`/`RoleAlertDialog` → dismiss).
   - Non-zero `Actions` explicitly overrides inferred defaults.
   - `Canvas.OnAccessibilityAction` receives ordered `CanvasActionEvent{NodeID, Action, Value, HasValue}` for enabled nodes offering that action; unsupported actions, unknown node IDs, and `Disabled: true` nodes (`EffectiveActions() == 0`) are rejected.
   - When `Canvas.OnAccessibilityAction` is unset, `ActionActivate` falls back to pressing at the node's center in canvas coordinates.
4. **Live-region announcements (`TestCanvasNodeContractLiveRegionAnnouncements`)**:
   - `driver.CanvasLiveChanges(prev, next)` defines the exact diff contract: initial mount emits no change announcement; subsequent frames announce only nodes with `Live != LiveRegionNone` whose `LiveText()` (`Label`, `ValueText`, or numeric `Value` fallback) changed since the prior frame, matching by `NodeID` across reorders (or by index when unnamed).
   - Unchanged live nodes, `LiveRegionNone` nodes, and newly added/removed nodes emit no spurious announcements.
5. **Geometry updates and hit-testing (`TestCanvasNodeContractGeometryUpdatesAndHitTesting`)**:
   - Updating `CanvasNode.Bounds` updates the exposed bounding box immediately (macOS `accessibilityFrame`, converted through the flipped canvas when VoiceOver asks, `setAccessibilityFrameInContainerSpace:`, `boundsInScreen`, UIA `BoundingRectangle`, GTK child allocation, DOM `left`/`top`/`width`/`height`) and routes center-point activation fallback to the updated center.
6. **Dynamic lifecycle and teardown (`TestCanvasNodeContractDynamicLifecycleAndTeardown`)**:
   - Adding, removing, and reordering nodes cleans up stale native child providers/elements with no leaked references or stale event handlers.
   - Unmounting and remounting a `Canvas` clears focus and isolates handlers across reused node IDs; closing the app runs `Scope.Cleanup` deterministically.

Run the automated contract and matrix suites locally:

```sh
go tool nsgo test ./internal/driver ./nsgotest -run 'TestCanvasNode|TestMatchCanvasNodes|TestCanvasLive' -- -race -count=1
go tool nsgo test ./internal/moduletest -run 'Test.*Capabilities' -- -count=1
```

On macOS, run the native `NSAccessibilityElement` and `NSWindow` accessibility-tree tests as well:

```sh
go tool nsgo test ./internal/platform/macos -run 'TestCanvasNode' -- -count=1
```

## Release-gate real screen-reader verification checklist

Automated semantic-tree and bridge tests verify serialization, event dispatch, and provider state, but **do not guarantee real assistive-technology usability** (spoken phrasing, gesture ergonomics, focus ring alignment, or announcement timing). Before marking any target's `real_screen_reader.status` as `verified` in `accessibility-capabilities.yaml`, run this checklist manually on a real OS session / device and record the OS version, screen reader version, and date in `verified_on`.

### Test fixture requirements

Mount a `core.Canvas` containing at least six `CanvasNode` controls (matching the scenario in `nsgotest/canvas_node_test.go` and `nsgotest/a11y_contract_test.go`). `examples/a11ycanvas` is this fixture: run it with `go tool nsgo dev -target <target> examples/a11ycanvas` and its buttons drive every step below.

1. **Adjustable slider** (`ID: "volume"`, `RoleAdjustable`, `Label: "Master volume"`, `Hint`, `Min: 0`, `Max: 100`, `Step: 10`, `ValueText: "50%"`) handled by `OnAccessibilityAction`.
2. **Tri-state checkbox** (`ID: "mute"`, `RoleCheckbox`, `Label: "Audio channels"`, cycling `CheckedMixed` → `CheckedTrue` → `CheckedFalse`).
3. **Expandable disclosure button** (`ID: "menu"`, `RoleButton`, `Label: "Graphics"`, toggling `ExpandedFalse` ↔ `ExpandedTrue`).
4. **Disabled button** (`ID: "locked"`, `RoleButton`, `Label: "Continue"`, `Disabled: true`).
5. **Polite & assertive live-region nodes** (`ID: "score"`, `RoleStatus`, `LiveRegionPolite`; `ID: "alert"`, `RoleAlert`, `LiveRegionAssertive`) updated dynamically by a control or timer, plus a **busy node** (`ID: "sync"`, `RoleStatus`, `Busy` toggled by a control).
6. **Scroll/dismiss node + dynamic geometry node** (`ID: "feed"`, `Actions: CanvasActionScroll | CanvasActionDismiss`, plus a button that moves a sibling node's `Bounds` and toggles adding/removing a node and calls `Ref.SetAccessibilityFocusNode("volume")`).

### Universal pass criteria (every supported target)

Check all six criteria on each target below:

- [ ] **Focus traversal & hit-testing**: Navigating sequentially visits every canvas node in drawing order with the screen reader's highlight aligned to each node's visual `Bounds`; moving a node's `Bounds` moves the highlight to the new rect.
- [ ] **Spoken name, role, hint, value & states**: Screen reader speaks the node's `Label`, role, `Hint` (after a pause, or inline right after the node on TalkBack), `ValueText` / numeric value, tri-state checked (`mixed`/`checked`/`unchecked`), `expanded`/`collapsed`, `disabled`/`dimmed`, and `busy` state without duplicating text.
- [ ] **Programmatic focus**: Triggering `Ref.SetAccessibilityFocusNode("volume")` moves screen-reader focus directly to `"Master volume"`, and focus stays on `"Master volume"` while its value changes; removing the focused node does not trap focus or crash.
- [ ] **Actions & disabled rejection**: Invoking increment/decrement updates `"Master volume"` and speaks the new value; activating `"Audio channels"` and `"Graphics"` transitions and speaks their new states; `"Continue"` (`Disabled: true`) refuses activation; center-press fallback works on a canvas without `OnAccessibilityAction`.
- [ ] **Live-region announcements**: Updating `"score"` announces `"Score, <new>"` politely without interrupting current speech; updating `"alert"` interrupts promptly; unchanged redraws produce zero duplicate speech.
- [ ] **Dynamic add/remove & cleanup**: Adding a new node makes it immediately reachable; removing a node removes it from traversal; closing the canvas screen leaves no ghost elements.

### Platform-specific verification steps

#### 1. macOS — VoiceOver (AppKit `NSAccessibility`)

- Enable VoiceOver (`Cmd+F5`) on a desktop macOS session (macOS 14+).
- Move to the canvas with `VO+Right` / `VO+Left`, then enter it with `VO+Shift+Down` to reach its nodes; `VO+Shift+Up` stops interacting.
- Adjust `"Master volume"` by interacting with the slider (`VO+Shift+Down`) and pressing `VO+Right` / `VO+Left`, and verify `accessibilityPerformIncrement` / `accessibilityPerformDecrement`. `VO+Up` / `VO+Down` move to the item above or below; they do not adjust.
- Activate `"Audio channels"` and `"Graphics"` with `VO+Space`.
- Open VoiceOver Actions menu (`VO+Cmd+Space`) on `"feed"` to verify the `scroll` custom action, and press `Escape` (`AXCancel`) to verify `dismiss`.
- Verify live-region updates post announcements without stealing focus from `"Master volume"`.

#### 2. iOS & tvOS — VoiceOver (UIKit `UIAccessibility`)

- Enable VoiceOver on a physical iPhone/iPad (or Apple TV with Siri Remote).
- Swipe right/left across the canvas (or touch-explore directly on iOS) to verify each `UIAccessibilityElement` bounding box aligns with drawn controls.
- On `"Master volume"`, swipe up/down (adjustable trait) to verify `accessibilityIncrement` / `accessibilityDecrement` and spoken `"60%"` / `"50%"`.
- Double-tap `"Audio channels"` and `"Graphics"` to verify state transitions and spoken updates.
- Perform a three-finger scroll gesture on `"feed"` (`accessibilityScroll:`) and two-finger Z-scrub (`accessibilityPerformEscape`) for `dismiss`.
- Trigger `Ref.SetAccessibilityFocusNode("volume")` and verify VoiceOver cursor jumps to `"Master volume"`.

#### 3. Android — TalkBack (`AccessibilityNodeProvider`)

- Enable TalkBack on a physical Android device or API 35 emulator (prebuilt `classes.dex` includes `CanvasNode` accessibility since 0.6.0).
- Swipe right/left and explore-by-touch over the canvas to verify virtual child bounds (`boundsInScreen`) and hover routing (`dispatchHoverEvent`).
- On `"Master volume"`, swipe up/down, or pick the "adjust slider" reading control and swipe up/down, to adjust and hear the updated value. Both send `ACTION_SCROLL_FORWARD` / `ACTION_SCROLL_BACKWARD`, not `ACTION_SET_PROGRESS`; the volume keys change the device volume, not the slider.
- TalkBack speaks a node's `Hint` inline, right after its label, role and state (`"50%. Master volume. Slider. Swipe up or down to change volume"`), not after a pause.
- Double-tap `"Audio channels"` and `"Graphics"` (`ACTION_CLICK`) and verify localized role/state descriptions (`Accessibility.describe`).
- Perform dismiss action (`ACTION_DISMISS`) on `"feed"` via TalkBack's actions menu and verify `CanvasActionEvent{Action: "dismiss"}`.
- Trigger live-region updates on `"score"` and `"alert"` and verify each update is spoken exactly once: `"score"` queued after current speech, `"alert"` interrupting it.

Optional automation aid: TalkBack ignores `adb shell input` swipes and key events, and `input tap` reaches the app without TalkBack, so they cannot drive it. A virtual USB HID keyboard can: `tail -f cmds | adb -s <serial> shell hid -` reads JSON commands written to `cmds`: a `register` with a keyboard report descriptor creates the device, and each `report` presses or releases keys, and TalkBack's keyboard shortcuts (TalkBack settings → Keyboard shortcuts, the enhanced keymap with the action key, Meta, as modifier) then move (`Meta+Right` / `Meta+Left`), activate (`Meta+Space`), open the actions menu (`Meta+Ctrl+A`), cycle reading controls (`Meta+Shift+Right`) and adjust (`Meta+Shift+Up` / `Meta+Shift+Down`). With Developer settings → "Enable diagnostic mode" (verbose logging) on, every utterance is logged as `action=SPEAK text="..."` with its `queueMode`; read it from a continuous `adb logcat -v time` stream, as `logcat -d` loses lines to pruning, and avoid `uiautomator dump` while it runs, which restarts TalkBack. This records what TalkBack says; it does not replace listening on a device for the release gate.

#### 4. Windows — Narrator & NVDA (UI Automation)

- Enable Narrator (`Win+Ctrl+Enter`) and repeat with NVDA on a signed-in Windows 11 session.
- Navigate canvas children with Scan Mode (`Up`/`Down` arrows in Narrator; `Down` / object navigation in NVDA) and confirm focus rectangle aligns with UIA `BoundingRectangle`.
- Verify `RangeValue` adjustment on `"Master volume"` (Narrator/NVDA slider gestures or `Inspect.exe` / Accessibility Insights `RangeValue.SetValue`), `Toggle` on `"Audio channels"`, `ExpandCollapse` on `"Graphics"`, and `Invoke` on button nodes.
- Verify `IsEnabled=false` on `"Continue"` prevents activation.
- Trigger `Ref.SetAccessibilityFocusNode("volume")` and confirm UIA focus moves to `"Master volume"`.
- Trigger `"score"` and `"alert"` updates and confirm `LiveRegionChanged` announcements are spoken.
- Note documented UIA boundary: confirm `CanvasActionScroll` and `CanvasActionDismiss` degrade cleanly via keyboard shortcuts without UIA errors.

#### 5. Linux — Orca (GTK 4 / AT-SPI)

- Enable Orca (`Super+Alt+S`) on a GNOME/Wayland or X11 Linux session with AT-SPI active (`GTK_A11Y=atspi`).
- Tab through interactive canvas parts and inspect the AT-SPI tree (e.g., Accerciser) to verify roles, labels, descriptions, states, and `GtkAccessibleRange` values.
- With `"Master volume"` focused, press `ArrowUp`/`ArrowRight` and `ArrowDown`/`ArrowLeft` (and test AT-SPI `Value.setCurrentValue`) to verify increment/decrement dispatch and spoken feedback.
- Press `Return`/`Space` on `"Audio channels"` and `"Graphics"`, `PageUp`/`PageDown` on `"feed"` (`scroll`), and `Escape` (`dismiss`).
- Trigger live-region updates and confirm `gtk_accessible_announce` speaks polite and assertive changes.

#### 6. Web — VoiceOver (Safari) & NVDA (Chrome / Firefox)

- Open the built web app in Safari with VoiceOver (macOS) and in Chrome/Firefox with NVDA (Windows).
- Tab through canvas child elements (`tabindex="0"`) and verify screen-reader virtual cursor / browse mode announces ARIA roles, `aria-label`, `aria-description`, `aria-valuenow`/`valuetext`, `aria-checked="mixed"`, `aria-expanded`, `aria-disabled`, and `aria-busy`.
- Focus `"Master volume"` and use `ArrowUp`/`ArrowRight` and `ArrowDown`/`ArrowLeft` to verify increment/decrement and updated `aria-valuenow`/`aria-valuetext`.
- Press `Enter`/`Space` on `"Audio channels"` and `"Graphics"`, `PageUp`/`PageDown` on `"feed"`, and `Escape` for `dismiss`.
- Trigger `Ref.SetAccessibilityFocusNode("volume")` and confirm `document.activeElement` moves to the `"volume"` `<div>` inside `<canvas>` and is announced.
- Update `"score"` (`aria-live="polite"`) and `"alert"` (`aria-live="assertive"`) and confirm screen-reader announcements without focus loss.
