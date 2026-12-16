### Fixed

- Harden `core.WebView` renderer-termination recovery on Linux (WebKitGTK), Windows (WebView2) and Android (`WebView`) with stale-callback suppression, controller/view recreation and explicit `Reload`/`Load`/source-change recovery after loop-guarded double termination, and storage-isolation and navigation-policy preservation (#4597).
