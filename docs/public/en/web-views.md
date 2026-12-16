---
title: Web views, video and camera
description: Show web pages, play video and preview the camera inside the app.
group: Core concepts
order: 25
---

## Web views

`core.WebView` shows a web page or HTML.

```go
core.WebView{Source: core.WebSource{Src: "https://nsgo.dev"}, Style: core.Style{FlexGrow: 1}}
```

- Attach a `core.Ref` to call `Load`, `Reload`, `GoBack`, `GoForward`, `Evaluate` and `EvaluateContext` (settling once with `core.ErrWebPageLeft`, `core.ErrWebViewClosed`, `core.ErrWebEvaluateTimeout`, `ctx.Err()` or `errors.ErrUnsupported` if the page leaves, closes, times out or is unavailable).
- `OnNavigationStateChange` reports the URL, title and history.
- `UserAgent` replaces the user agent; `UserAgentSuffix` appends to it.
- `InjectedJavaScriptBeforeContent` runs a script before the page's own.
- When the engine's process showing the page ends, crashed or ended by the system to reclaim memory (as iOS does while the app is in the background), `OnError` receives a `*core.WebError` wrapping `core.ErrWebProcessGone`, pending `Evaluate`s end with it (and late replies from the old renderer are ignored), and the view loads the page again unless the process ended again before that page loaded; `Ref.Reload`, `Ref.Load`, and changing `Source` / `SourceFunc` recover through the same `Ref` with storage isolation (`Incognito`, `DataStore`) and navigation policies intact. macOS and iOS (`WKWebView`) and Linux (`WebKitGTK`) reload in place, Windows (`WebView2`) reloads on renderer exit and recreates the controller on browser-process exit, and Android (`WebView`) replaces the dead native view with a fresh one bound to the same `Ref`; test an app's handling with `nsgotest`'s `App.EndWebProcess` (or `Surface.EndWebProcess`).

tvOS and mini programs have no web view: `cx.Env().HasWebView()` is false there, and the view reports an error through `OnError`. Show something else on those targets.

Check `cx.Env().HasIsolatedWebDataStore()` and `cx.Env().WebViewCapabilities()` (`IsolatedDataStore`, `FilterNavigation`, `RestrictSubresources`, `HandleSchemes`, `Proxy`) before relying on per-profile storage isolation or desktop WebView restrictions:

- **Fail-closed named profiles**: On macOS 14+, iOS 17+, Windows and Linux, `HasIsolatedWebDataStore()` is true and each `DataStore` isolates cookies, `localStorage`, IndexedDB and caches. On Android, HarmonyOS, the web and earlier Apple OS versions, `HasIsolatedWebDataStore()` is false; setting a non-empty `DataStore` (without `Incognito`) or calling named-store cookie/data APIs fails closed with `core.ErrWebDataStoreUnsupported` (wrapping `errors.ErrUnsupported`) instead of silently sharing the app's default store.
- **Desktop vs browser boundaries**: On the web target (`<iframe>`), `WebViewCapabilities()` is all false. Guarded `srcdoc` HTML (including `Subresources` via CSP and `Access` navigation guards) and unrestricted external URLs work normally, while browser same-origin policy keeps native iframe history and prevents enforcing custom `ServeScheme` handlers, `Subresources` on external URLs, `Proxy`, named `DataStore`, or restricted `Access` host/scheme allowlists on external cross-origin URLs; requesting any of those fails closed with `core.ErrWebRestrictionUnsupported` or `core.ErrWebDataStoreUnsupported` (wrapping `errors.ErrUnsupported`).

### Permissions and limits

- **Camera and microphone**: set `Media` to `core.WebCamera`, `core.WebMicrophone` or both, and declare the permissions in `nsgo.yaml` ([permissions](permissions.md)).
- **What a page may load**: `Subresources` restricts scripts, images and requests, such as `&core.WebSubresources{Schemes: []string{"data"}}` for HTML you did not write. On targets where `WebViewCapabilities().RestrictSubresources` is false, external URL sources (and HTML on HarmonyOS) fail closed with `core.ErrWebRestrictionUnsupported`.
- **Popups**: `OnOpenWindow` receives new-window requests; open the URL yourself or ignore it.
- **Downloads**: `OnDownload` saves files into the app's data folder; without it, downloads are cancelled.
- **Profiles**: `DataStore` keeps cookies, `localStorage` and IndexedDB in a named persistent store apart from other profiles and the default store when `cx.Env().HasIsolatedWebDataStore()` is true (`Incognito` keeps data in memory and takes precedence). On unsupported targets, a non-empty `DataStore` without `Incognito` fails closed with `core.ErrWebDataStoreUnsupported`.
- **Proxy**: `Proxy` (`core.WebProxy{URL: "socks5://127.0.0.1:1080", Bypass: ...}`) routes traffic through an HTTP, HTTPS or SOCKS5 proxy on macOS 14+, iOS 17+, Windows and Linux; paired with `DataStore`, it applies to views sharing that store, and without one it uses an ephemeral store so default views stay direct.
- **Sound**: `Muted` silences the page.
- **Phone layout**: `Mobile` shows a page as a phone would, on desktops.
- **State preservation on Android**: `PreserveState` opts into checkpointing and restoring non-sensitive navigation history across native view detach and reattach (ignored when `Incognito` is true; form data is never persisted, and failed restores fall back to loading `Source`).

## Video

`core.Video` plays a file or URL in the platform's player.

```go
core.Video{Source: "https://video.example/clip.mp4", Controls: true}
```

- `Paused`, `Rate` and `Muted` control playback; their `Func` forms follow signals. `OnPlay` and `OnPause` report the built-in controls, so keep your state in sync.
- `OnLoad` gives `VideoInfo`, such as whether the rate can change.
- `OnFirstFrame` fires once per source after `OnLoad` when the first video frame is ready to display (and again after a source change), so a clip mounted at opacity 0 can reveal without flashing the background; audio-only sources do not fire it.
- `Headers` sends HTTP headers, such as `Referer`, on Android and Apple platforms and Linux.
- `AudioSource` plays sound from a separate file on Apple platforms.
- `PreserveState` opts into checkpointing and restoring playback position, rate and play state across Android surface detach and reattach (ignored if `Source` changes while detached).
- Transparent video works with HEVC alpha on Apple platforms, VP9 alpha WebM on Linux and supporting browsers. Where alpha cannot be kept, `OnError` gets a `*core.MediaError` with `core.MediaErrorAlphaUnsupported`.

On Linux, video needs GStreamer's plug-ins, including `playbin3`, `scaletempo` for rate changes and `souphttpsrc` for HTTP. Without `playbin3`, `OnError` gets a `*core.MediaError` with `core.MediaErrorNoPlayer` rather than the app aborting. If a Linux video stalls before loading with no preroll progress for 30 seconds, `OnError` receives a `*core.MediaError` rather than waiting indefinitely.

## Camera preview

`core.CameraPreview` shows the live camera inside your layout, on macOS.

```go
core.CameraPreview{
    Mirrored: true,
    Style:    core.Style{Width: core.Pt(160), Height: core.Pt(160), CornerRadius: 80},
    OnError:  func(err error) { log.Print(err) },
}
```

- `Device` picks one of `cx.Env().Cameras()`; empty means the default camera.
- It asks for camera permission the first time, which needs `NSCameraUsageDescription` in `apple.info`. A refusal reaches `OnError` with `core.CodeDenied`.
- `cx.Env().CanPreviewCamera()` says whether the platform supports it.

## Camera frame streaming

Package `camera` (`Experimental`) lists cameras (`camera.Devices`) and streams raw real-time video frames (`camera.Frames`) in `FormatNV12`, `FormatI420`, `FormatBGRA` or `FormatRGBA` on macOS, iOS, Windows, Linux, Android and the web, reporting `camera.ErrUnsupported` on other targets.

```go
stop := camera.Frames(cx, camera.Options{
    Facing: camera.FacingFront,
    Width:  1280,
    Height: 720,
    FPS:    30,
    Format: camera.FormatNV12,
}, func(f camera.Frame) {
    // Runs on a capture goroutine; use cx.Post before touching signals.
    _ = f.PlaneBytes(0)
}, func(err error) {
    if err != nil {
        log.Print(err)
    }
})
defer stop()
```

- `Device.ID` matches `core.CameraDevice.ID` on platforms with `cx.Env().Cameras()`, so preview and raw frame streaming address the same cameras.
- Apple builds need `NSCameraUsageDescription` in `apple.info`, and Android builds need `android.permission.CAMERA` in `android.permissions`; without permission, `Devices` and `Frames` answer `camera.ErrDenied`.
- Disposing `cx` automatically stops an active stream. Headless tests drive the flow through `nsgotest` (`SetCameraDevices`, `SetCameraDenied`, `EmitCameraFrame`, `InterruptCamera`).
