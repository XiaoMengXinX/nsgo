---
title: Testing
description: Test an app the way a user uses it, headless or in a native window.
group: Toolchain
order: 56
---

## A test

`nsgotest` starts the app without a window. A test finds controls by their text, role or test ID and uses them as a person would:

```go
func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestPress(t *testing.T) {
	app := nsgotest.Start(t, Root)
	before := app.Find("id:presses").Text
	app.Press("text:Press me")
	if after := app.Find("id:presses").Text; after == before {
		t.Fatalf("a press left the count at %q", after)
	}
}
```

`TestMain` must call `nsgotest.Main`, which lets the same tests run on real platforms. For setup and teardown around the tests, use `MainFunc`:

```go
func TestMain(m *testing.M) {
	nsgotest.MainFunc(func() int {
		setup()
		defer teardown()
		return m.Run()
	})
}
```

An app started with a function, `nsgo.Run(func(app *core.Scope) {...})`, is tested with `nsgotest.StartApp`. An agent can also [record a test](debugging.md#record-a-test) for you.

## Finding views

| Selector | Finds |
| --- | --- |
| `text:Save` | A view showing that text |
| `id:save` | A view's `TestID` |
| `role:header Inbox` | A role, with a name |
| `label:Delete` | An accessible label |
| `id:list >> text:Milk` | A match inside another |

`app.Find` returns the one match, `app.Exists` checks, and `app.Texts` lists text.

## Steps

- **Press and type**: `Press`, `DoublePress`, `LongPress`, `Type`, `Clear`, `Key("mod+a")`, `DragCaret`.
- **Pointer**: `Hover`, `RightClick`, `Drag`, `DragTo`, `Pan`, `Pinch`, `Scroll`, `ScrollIntoView`.
- **Focus**: `Focus`, then `Key("Return")`.
- **Menus and alerts**: `ChooseMenu`, `ChoosePopup`; `Alerts()` lists alerts and `Answer` picks an action. An unanswered alert gets its cancel action.
- **Windows and tray**: `Surfaces()` lists windows, panels and tray views; `Surface("title:Settings")` acts on one, and `Surface.Window()` reads the window commands it sent. `Trays()` and `Tray("index:0")` inspect live tray icons (`Title`, `Tooltip`, `Icon`, `Template`, `HasView`, `Visible`, `Surface`), and `ClickTray` invokes primary or secondary tray clicks headless and on macOS, Windows and Linux targets. `CloseWindow` and `RequestQuit` test closing.
- **System**: `HotKey("mod+shift+6")` presses a registered global shortcut (`HotKeyTaken` and `HotKeyUnsupported` simulate failures), `OpenLinks`, `ReceiveShare`, `DropFiles`, `DragFilesOut`, and the requests the app made, such as `app.Shares`.
- **Game controllers**: `ConnectGamepad`, `SetGamepadButton` and `SetGamepadAxis`.
- **From the app's side**: `app.Post(fn)` runs code on the app's goroutine.

Each step waits until the app settles and its animations end.

### Fakes

- `nsgotest.NewHTTPTransport` answers HTTP requests in the process, headless and on the web.
- `nsgotest.Storage` starts with saved data; `nsgotest.Environment` sets the platform, appearance, idiom and more; `nsgotest.Locale` and `nsgotest.Idiom` set one thing.
- `nsgotest.VerticalBarEdge` sets the initial vertical bar edge. On a target, `app.SetVerticalBarEdge` changes just that edge without replacing other settings; pass `core.VerticalBarUnspecified` to use the platform's edge.
- `nsgotest.InterfaceOrientation` sets the initial interface orientation. On a target, `app.SetInterfaceOrientation` changes just the orientation without replacing other settings; pass `0` to use the platform's orientation.
- Headless runs use the phone idiom; pass `nsgotest.Idiom(core.IdiomDesktop)` for desktop layouts.

## Time

The app runs on a test clock that starts at 2026-01-01 and moves only when the test moves it. `app.Advance(d)` runs timers as they come due. `app.FastForward(d)` jumps ahead.

- Time the app with `cx.Now()` and `cx.WallTime()`, not `time.Now()`, so tests can move it.
- Wait for work from other goroutines with `app.WaitFor`, `WaitForGone` or `WaitUntil`; their timeouts are real time.
- `nsgotest.WallTime(t0)` sets today's date, for screens that depend on it.
- `nsgotest.ManualFrames()` stops animations so you can inspect them midway with `Advance`.
- `nsgotest.DisplayRate(120)` sets the simulated headless display refresh rate in Hz (60 Hz by default). `app.PreferredFrameRate()` and `Surface.PreferredFrameRate()` return the `core.FrameRateRange` the app last requested for that surface.

## Run the tests

```sh
nsgo test
```

- `-v` (or `-- -v` headless) prints each test's log output (`t.Log`, `t.Logf`, stdout) under its line, for passing and skipped tests as well as failures.
- `-run` picks tests; `-failfast` stops at the first failure.
- `-junit report.xml` writes a report; `-trace` prints each step's updates.
- `-bench REGEXP` runs benchmarks and prints each result line (with `-v`, any `b.Log` output under it); pass `-- -benchmem` for allocations or `-json` to stream `go test -json` to stdout for tools such as `benchstat`.
- `nsgo test . ./cmd/...` takes package patterns; with none, it tests everything below.
- Flags after `--` go to `go test`: `nsgo test ./pkg -- -count=3`.
- `-timeout 20m` before the path sets Go's timeout for each package; `-timeout 0` disables it. If omitted, Go's default applies. A later `-- -timeout=30m` overrides it.
- Fuzz with `nsgo test ./pkg -fuzz FuzzX -fuzztime 3s`.

Touch signals and scopes only from the app's goroutine; use `cx.Post` from workers. Tests catch violations.

## Run on a platform

The same tests run in a real window, with the platform's own input:

```sh
nsgo test -target macos
```

Targets: `macos`, `windows`, `linux`, `web`, `ios`, `ios_simulator`, `tvos_simulator`, `watchos_simulator`, `android`, or `all`.

- Tests outside the app's main package need `_ "github.com/nsgo-dev/nsgo"` in a test file to link the platform host; without it, desktop, web and simulator targets warn and run headless.
- `app.Screenshot("en/library")` saves a PNG under `.nsgo/test/screenshots/<target>/`. `app.Capture()` returns the image. Both also capture windows and panels opened with `ExcludeFromCapture` on target runs, while `Scope.Capture` still refuses excluded surfaces as in shipped apps.
- Test windows do not steal focus from the app you work in. `-activate` lets them, when a test needs it.
- On phones, tests install beside your app and are removed afterwards.
- `-timeout` sets each test's deadline, three minutes by default.
- `-env KEY=VALUE` passes a variable to the tests, even on a phone.
- `nsgotest.Measure()` runs on the real clock, to measure speed; `app.Mark` labels readings and `nsgotest.ProcessMemory()` reads memory.
- Inside a web view, `page.SendInput(core.WebClick(...))` sends real clicks and keys; `Env.CanSendWebInput` says what the platform supports.

Put NSGo's flags before the directory: `nsgo test -target web ./app`.

## Drawings without a window

`View.Drawing` is a read-only snapshot of a canvas's recorded drawing. `View.Ops` has the operations with animated arguments applied. Save either field (or `Drawing.Ops`) before a step to compare it with the latest frame afterward; saved values stay valid after redraws or when the canvas unmounts.

`nsgotest.Render` turns a recorded drawing into an image without a window, to compare pixels:

```go
img, err := nsgotest.Render(app.Find("id:score").Drawing, core.Size{Width: 600, Height: 800}, 2)
```

- `nsgotest.PlatformTextEngine()` uses the system's real text metrics on desktops.
- `GPUReadPixels` reads a GPU view's pixels; the software GPU is exact on one architecture, so allow a small tolerance across machines.
- `nsgotest.NoGPU()` tests the fallback without a GPU.
- `nsgotest.TranslateShader` checks a shader compiles for every backend.

## Widgets and Live Activities

`nsgotest.Widgets(true)` records what the app publishes; `app.Widgets()` reads the timelines. `nsgotest.LiveActivities(true)` records Live Activities; `app.LiveActivities()` reads them. Passing `false` tests the unavailable case.

## Media reports

`app.Play(selector, core.VideoInfo{Duration: time.Second})` reports a video loaded. `app.NowPlaying()` reads what the app published to the system's media controls, and `app.MediaCommand` sends it a command.

## TSX tests

An NSGo TSX app's `*.test.tsx` files run with its Go tests; see [NSGo TSX](https://github.com/nsgo-dev/nsgo-tsx).
