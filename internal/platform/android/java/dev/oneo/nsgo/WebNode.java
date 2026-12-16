package dev.oneo.nsgo;

import android.annotation.SuppressLint;
import android.content.Context;
import android.graphics.Bitmap;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.ContextThemeWrapper;
import android.view.MotionEvent;
import android.view.ViewGroup;
import android.webkit.JavascriptInterface;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.WebBackForwardList;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.webkit.CookieManager;
import android.webkit.MimeTypeMap;
import android.webkit.URLUtil;
import org.json.JSONException;
import org.json.JSONObject;
import java.io.DataInputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.util.Locale;
import java.util.HashMap;
import java.util.Map;
import java.util.Objects;
import java.util.UUID;
import java.util.function.BiConsumer;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.atomic.AtomicLong;

/**
 * A web view node's android.webkit.WebView, filling the node's view, as NSH's WebBox. Pages post to the app through window.nsgo.postMessage, which the bridge defines as each page starts over the JavaScript interface INTERFACE. The view loads its source again when it or the scripts change.
 *
 * android.webkit adds a JavaScript interface to every frame of every page and tells it no caller, and only androidx's WebViewCompat.addWebMessageListener, which the runtime does without, would. So the bridge, which evaluateJavascript runs in the top frame alone, holds a token Java makes anew for each page, and Java takes only the messages that carry the current page's: a frame, or a page that came after, posting to the interface itself is dropped. A message reports the URL the view showed as it handed the page its token, which for HTML is its base URL, or about:blank without one.
 */
@SuppressLint({"SetJavaScriptEnabled", "AddJavascriptInterface", "ClickableViewAccessibility"})
final class WebNode {
    /** The JavaScript interface the bridge posts to. */
    static final String INTERFACE = "nsgo";
    /** The WebError.Domain for WebResourceError codes (WebViewClient.ERROR_*). */
    static final String ERROR_DOMAIN = "android.webkit.WebViewClient";
    /** The WebError.Domain of a renderer process that is gone, whose code is 1 when it crashed and 0 when the system killed it (RenderProcessGoneDetail.didCrash). */
    static final String GONE_DOMAIN = "android.webkit.RenderProcessGoneDetail";
    /** The JavaScript interface a page hands the bytes of a blob: download to, under the token Java gave it. */
    private static final String BLOBS = "nsgoBlobs";

    /**
     * Notes the name a page gives each link it downloads (the download attribute), by URL, as android.webkit reports a download without it: links the user clicks, and links scripts click or dispatch a click to, which are often never in the document. It runs as each page starts, before the page's own scripts as far as android.webkit allows.
     *
     * It also keeps the Blob behind a blob: link it notes, until saveBlob reads it: android.webkit reports the download only after the click returns, and pages commonly revoke the URL right after clicking it (URL.revokeObjectURL in the same task or a short timeout), after which the URL can no longer be fetched. So it remembers which Blob each object URL the page makes stands for, forgetting it when the page revokes the URL unless a download link already took it.
     */
    private static final String DOWNLOAD_NAMES = "(function () {"
            + " if (window.__nsgoDownloadNames) return;"
            + " var names = new Map(), made = new Map(), kept = new Map();"
            + " Object.defineProperty(window, '__nsgoDownloadNames', {value: names});"
            + " Object.defineProperty(window, '__nsgoDownloadBlobs', {value: kept});"
            + " var create = URL.createObjectURL, revoke = URL.revokeObjectURL;"
            + " URL.createObjectURL = function (o) { var u = create.apply(URL, arguments); if (o instanceof Blob) made.set(u, o); return u; };"
            + " URL.revokeObjectURL = function (u) { made.delete(String(u)); return revoke.apply(URL, arguments); };"
            + " var note = function (a) { if (!a || !a.href || !a.hasAttribute('download')) return;"
            + "  names.set(a.href, a.getAttribute('download')); if (made.has(a.href)) kept.set(a.href, made.get(a.href)); };"
            + " var click = HTMLAnchorElement.prototype.click;"
            + " HTMLAnchorElement.prototype.click = function () { note(this); return click.apply(this, arguments); };"
            + " var dispatch = HTMLAnchorElement.prototype.dispatchEvent;"
            + " HTMLAnchorElement.prototype.dispatchEvent = function (e) { if (e && e.type === 'click') note(this); return dispatch.apply(this, arguments); };"
            + " document.addEventListener('click', function (e) { note(e.target && e.target.closest ? e.target.closest('a[download]') : null); }, true);"
            + "})();";

    /** Receives a web view's events; navigation has only the URL for errors. UI thread. */
    interface Reporter {
        void report(int kind, String text, Navigation navigation);

        /** A page load failure: domain is empty for a refused navigation. */
        void error(String text, Navigation navigation, String domain, int code);

        /** A message the page at url posted from its top frame. */
        void message(String data, String url);

        void download(String data);

        /** Asks the user for the system's permissions, answering whether all were granted; false at once where no activity can ask. */
        void askPermissions(String[] permissions, java.util.function.Consumer<Boolean> answer);
    }

    /** A page and its history, as core.WebNavigation. */
    static final class Navigation {
        final String url, title;
        final boolean loading, canGoBack, canGoForward;

        Navigation(String url, String title, boolean loading, boolean canGoBack, boolean canGoForward) {
            this.url = url;
            this.title = title;
            this.loading = loading;
            this.canGoBack = canGoBack;
            this.canGoForward = canGoForward;
        }
    }

    /** The page the bridge belongs to: the token its messages carry, and the URL the view showed as it got it. */
    private static final class Page {
        final String token, url;

        Page(String token, String url) {
            this.token = token;
            this.url = url;
        }
    }

    /** The WebView, which a new one replaces when its renderer process is gone. UI thread writes; volatile for background shouldInterceptRequest checks. */
    volatile WebView view;
    private final Reporter reporter;
    /** Whether the view loaded its page again after its renderer process was gone, and that page has not finished loading since, as driver.WebRecovery. */
    private boolean recovering;
    /** Whether the renderer process ended and no new load has started in the replacement WebView yet. */
    private boolean terminated;
    /** The last shown URL before renderer termination, so explicit Reload after double termination knows what to load into the fresh WebView. */
    private String lastUrl = "";
    /** Incremented on renderer termination and destroy so queued callbacks from an earlier WebView are ignored. */
    private volatile int generation;
    /** The source load loaded last, the config's or Ref.Load's. */
    private String loadedSrc = "", loadedHTML = "", loadedBaseURL = "";
    /** The current page's bridge; read on the binder thread pages post from. */
    private volatile Page page;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private boolean configured;
    private String src = "", html = "", baseURL = "";
    private String injected = "", injectedBefore = "", userAgent = "";
    private Map<String, String> headers = new HashMap<>();
    private boolean noScroll;
    private boolean incognito;
    private boolean preserveState;
    private final WebMedia media;
    private String downloadDir = "";
    /** The blob: downloads waiting for their page's bytes, by the token the page answers with. UI thread. */
    private final Map<String, BlobAnswer> blobs = new HashMap<>();
    /** Tracks active HTTP downloads so destroy() cancels them promptly. */
    private final WebDownload.Tracker activeDownloads = new WebDownload.Tracker();
    private volatile boolean destroyed;
    private static final AtomicLong DOWNLOAD_SERIAL = new AtomicLong();
    private static final ExecutorService DOWNLOADS = Executors.newFixedThreadPool(3, r -> {
        Thread t = new Thread(r, "nsgo-web-downloads");
        t.setDaemon(true);
        return t;
    });
    /** Whether top-level navigations go only to WebConfig's hosts and schemes. */
    private boolean restricted;
    private String[] hosts = new String[0];
    private String[] schemes = new String[0];

    /** The theme the page's prefers-color-scheme follows from Android 13. */
    private final ContextThemeWrapper themed;

    WebNode(Context context, Reporter reporter) {
        this.reporter = reporter;
        themed = new ContextThemeWrapper(context, android.R.style.Theme_DeviceDefault_NoActionBar);
        media = new WebMedia(p -> view.getContext().checkSelfPermission(p)
                == android.content.pm.PackageManager.PERMISSION_GRANTED, reporter::askPermissions);
        view = makeView();
        view.getSettings().setDomStorageEnabled(true);
    }

    /** Makes a WebView with the node's interfaces, clients and listeners. */
    private WebView makeView() {
        WebView view = new WebView(themed);
        view.addJavascriptInterface(new Bridge(), INTERFACE);
        view.addJavascriptInterface(new Blobs(), BLOBS);
        view.setWebViewClient(new Client());
        view.setWebChromeClient(media);
        view.setDownloadListener(this::download);
        view.setOnTouchListener((v, e) -> {
            if (e.getActionMasked() == MotionEvent.ACTION_DOWN) {
                // The page scrolls itself: keep enclosing scroll views out.
                v.getParent().requestDisallowInterceptTouchEvent(true);
            }
            // Without moves the page cannot scroll; taps still reach it.
            return noScroll && e.getActionMasked() == MotionEvent.ACTION_MOVE;
        });
        return view;
    }

    /**
     * Replaces the WebView whose renderer process is gone, which can show nothing again, with a new one with its settings in its place, reports it as driver.WebProcessGoneEvent does, and loads the page it showed again, unless the page is one that loaded again after the renderer was last gone and has not finished loading since.
     */
    @SuppressWarnings("deprecation")
    private void gone(WebView dead, boolean crashed) {
        String shown = Objects.toString(dead.getUrl(), "");
        if (shown.isEmpty()) {
            shown = lastUrl;
        } else {
            lastUrl = shown;
        }
        String reportUrl = !shown.isEmpty() ? shown : (!loadedSrc.isEmpty() ? loadedSrc : loadedBaseURL);
        WebView fresh = makeView();
        WebSettings was = dead.getSettings(), now = fresh.getSettings();
        now.setCacheMode(was.getCacheMode());
        now.setSaveFormData(was.getSaveFormData());
        now.setDomStorageEnabled(was.getDomStorageEnabled());
        now.setJavaScriptEnabled(was.getJavaScriptEnabled());
        now.setBuiltInZoomControls(was.getBuiltInZoomControls());
        now.setDisplayZoomControls(false);
        now.setAllowFileAccess(was.getAllowFileAccess());
        if (!userAgent.isEmpty()) now.setUserAgentString(userAgent);
        if (Build.VERSION.SDK_INT >= 29 && Build.VERSION.SDK_INT < 33) now.setForceDark(was.getForceDark());
        fresh.setVerticalScrollBarEnabled(!noScroll);
        fresh.setHorizontalScrollBarEnabled(!noScroll);
        terminated = true;
        generation++;
        page = null;
        for (BlobAnswer waiting : new java.util.ArrayList<>(blobs.values())) {
            waiting.answer(null, "", "", "The page's renderer process is gone.");
        }
        blobs.clear();
        media.leave();
        ViewGroup parent = dead.getParent() instanceof ViewGroup ? (ViewGroup) dead.getParent() : null;
        if (parent != null) {
            int index = parent.indexOfChild(dead);
            ViewGroup.LayoutParams params = dead.getLayoutParams();
            parent.removeView(dead);
            parent.addView(fresh, index, params);
        }
        view = fresh;
        dead.setWebViewClient(new WebViewClient());
        dead.setWebChromeClient(null);
        dead.setDownloadListener(null);
        dead.setOnTouchListener(null);
        dead.removeJavascriptInterface(INTERFACE);
        dead.removeJavascriptInterface(BLOBS);
        dead.destroy();
        reporter.error(crashed ? "crashed" : "killed", new Navigation(reportUrl, "", false, false, false), GONE_DOMAIN, crashed ? 1 : 0);
        if (recovering || destroyed) return;
        recovering = true;
        reloadShown(shown);
    }

    /** Loads shown (or the app's own source when shown is empty or belongs to it) into the active WebView. */
    private void reloadShown(String shown) {
        terminated = false;
        String target = shown != null ? shown : "";
        // The app's own source, its HTML above all, loads as the app loaded it; a page it went to loads by its URL.
        boolean own = target.isEmpty() || target.equals(loadedSrc) && loadedHTML.isEmpty()
                || !loadedHTML.isEmpty() && (target.equals(loadedBaseURL) || target.startsWith("data:") || target.equals("about:blank"));
        if (own) {
            loadInternal(loadedSrc, loadedHTML, loadedBaseURL);
        } else {
            lastUrl = target;
            view.loadUrl(target);
        }
    }

    /**
     * Shows pages in the app's appearance: from Android 13 they take it
     * from the view's theme as prefers-color-scheme; before it a forced
     * appearance darkens them, or not, as the system's dark theme would.
     */
    @SuppressWarnings("deprecation")
    void appearance(boolean dark, boolean forced) {
        int theme = dark ? android.R.style.Theme_DeviceDefault_NoActionBar
                : android.R.style.Theme_DeviceDefault_Light_NoActionBar;
        themed.getTheme().applyStyle(theme, true);
        if (Build.VERSION.SDK_INT >= 33) {
            // The page reads the theme again as the configuration changes.
            view.dispatchConfigurationChanged(view.getResources().getConfiguration());
        } else if (Build.VERSION.SDK_INT >= 29) {
            view.getSettings().setForceDark(!forced ? WebSettings.FORCE_DARK_AUTO
                    : dark ? WebSettings.FORCE_DARK_ON : WebSettings.FORCE_DARK_OFF);
        }
    }

    /** The script that defines window.nsgo.postMessage in the page token is for, passing any value as a string. A page that has a bridge already, as when it starts again, keeps the interface under it, so that the new bridge replaces it with the new token. */
    private static String bridge(String token) {
        return "(function (b, t) { var n = b && (b.post ? b : b.interface); if (!n || !n.post) return;"
                + " var bridge = { postMessage: function (data) { n.post(t, String(data)); } };"
                + " Object.defineProperty(bridge, 'interface', { value: n }); window." + INTERFACE + " = bridge; })(window."
                + INTERFACE + ", " + JSONObject.quote(token) + ");";
    }

    /** Called from a page's frames on a binder thread: only the current page's bridge knows its token. */
    private final class Bridge {
        @JavascriptInterface
        public void post(String token, String data) {
            Page current = page;
            int gen = generation;
            if (current == null || !current.token.equals(token)) return;
            ui.post(() -> {
                if (!destroyed && generation == gen && page == current) {
                    reporter.message(data != null ? data : "", current.url);
                }
            });
        }
    }

    /** What a blob: download does with its page's answer: the bytes, base64, or null and an error. */
    private interface BlobAnswer {
        void answer(String base64, String name, String type, String error);
    }

    /** Called from the page on a binder thread with the bytes of a blob: download Java asked it for. */
    private final class Blobs {
        @JavascriptInterface
        public void answer(String token, String base64, String name, String type, String error) {
            ui.post(() -> {
                BlobAnswer answer = blobs.remove(token);
                if (answer != null && !destroyed) answer.answer(base64, name, type, error);
            });
        }
    }

    /** The hosts and schemes of driver.WebConfig.Subresources, or null hosts for a view without the policy. */
    private volatile String[] subresourceHosts, subresourceSchemes;

    private static String[] split(String list) {
        list = list.trim();
        return list.isEmpty() ? new String[0] : list.split(" +");
    }

    /** Whether host matches one of patterns, as driver.AllowsHost says. */
    private static boolean allowsHost(String[] patterns, String host) {
        host = host == null ? "" : host.toLowerCase(Locale.ROOT);
        if (host.endsWith(".")) host = host.substring(0, host.length() - 1);
        for (String p : patterns) {
            p = p.toLowerCase(Locale.ROOT);
            if (p.endsWith(".")) p = p.substring(0, p.length() - 1);
            if (p.equals("*") || p.equals(host) || p.startsWith("*.") && host.endsWith(p.substring(1))) return true;
        }
        return false;
    }

    /** Whether a page may load url as a subresource, as driver.WebSubresources.Allows says. */
    boolean subresourceAllowed(String url) {
        String[] hosts = subresourceHosts, schemes = subresourceSchemes;
        if (hosts == null) return true;
        android.net.Uri uri = android.net.Uri.parse(url);
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ROOT);
        switch (scheme) {
            case "": return false;
            case "http": case "https": case "ws": case "wss": return allowsHost(hosts, uri.getHost());
            default:
                for (String allowed : schemes) if (allowed.equals(scheme)) return true;
                return false;
        }
    }

    /** Whether the page may go to url at the top level, as driver.WebConfig.Navigable says. */
    boolean navigable(String url) {
        if (!restricted) return true;
        android.net.Uri uri = android.net.Uri.parse(url);
        String scheme = uri.getScheme() == null ? "" : uri.getScheme().toLowerCase(Locale.ROOT);
        switch (scheme) {
            case "about": case "data": case "blob":
                for (String allowed : schemes) if (allowed.equals(scheme)) return true;
                return false;
            case "http": case "https": break;
            default: return false;
        }
        String host = uri.getHost() == null ? "" : uri.getHost().toLowerCase(Locale.ROOT);
        if (host.endsWith(".")) host = host.substring(0, host.length() - 1);
        for (String p : hosts) {
            p = p.toLowerCase(Locale.ROOT);
            if (p.equals("*") || p.equals(host) || p.startsWith("*.") && host.endsWith(p.substring(1))) return true;
        }
        return false;
    }

    private final class Client extends WebViewClient {
        /** Refuses, with a 403 and no body, a subresource driver.WebConfig.Subresources does not allow. WebView asks here on a thread of its own for every request but data: and blob: URLs and WebSockets, which it loads whatever the policy says. */
        @Override
        public WebResourceResponse shouldInterceptRequest(WebView web, WebResourceRequest request) {
            if (destroyed || web != view) return null;
            if (request.isForMainFrame() || subresourceAllowed(request.getUrl().toString())) return null;
            return new WebResourceResponse("text/plain", "utf-8", 403, "Forbidden", new HashMap<>(), new java.io.ByteArrayInputStream(new byte[0]));
        }

        @Override
        public boolean shouldOverrideUrlLoading(WebView web, WebResourceRequest request) {
            if (destroyed || web != view) return true;
            // WebView does not ask here about the app's own loads (loadUrl, loadDataWithBaseURL), so every navigation here is the page's, a redirect of the app's included.
            if (!request.isForMainFrame()) return false;
            String url = request.getUrl().toString();
            if (navigable(url)) return false;
            reporter.error("nsgo: the web view may not navigate to " + url + " (the webview capability's hosts or schemes)",
                    new Navigation(url, "", false, false, false), "", 0);
            return true;
        }

        @Override
        public void onPageStarted(WebView web, String url, Bitmap favicon) {
            if (destroyed || web != view) return;
            terminated = false;
            media.leave();
            // android.webkit cannot run a script at document start: only androidx's WebViewCompat.addDocumentStartJavaScript can, which the runtime does without. The bridge, then the app's script before content, run as the page starts instead, so a page's earliest scripts may run before them.
            // This runs after the page at url committed, and evaluateJavascript reaches the page committed last. The view shows url, or for HTML loadDataWithBaseURL loaded, whose commit is a data: URL, the history URL. Showing another URL, it has committed another page since, whose own start comes next, or the app started a load of the URL it shows, which the page here would report until it commits: so then no page gets a bridge.
            String shown = web.getUrl();
            if (shown != null && !shown.isEmpty()) lastUrl = shown;
            boolean current = shown != null && (shown.equals(url) || url.startsWith("data:") && !shown.startsWith("data:"));
            page = current ? new Page(UUID.randomUUID().toString(), shown) : null;
            if (current) web.evaluateJavascript(bridge(page.token), null);
            if (!injectedBefore.isEmpty()) web.evaluateJavascript(injectedBefore, null);
            if (!downloadDir.isEmpty()) web.evaluateJavascript(DOWNLOAD_NAMES, null);
            // A blob: URL lives as long as its document: the page leaving takes the downloads still reading theirs.
            for (BlobAnswer waiting : new java.util.ArrayList<>(blobs.values())) {
                waiting.answer(null, "", "", "The page left before its blob: download was read.");
            }
            blobs.clear();
            state(Protocol.EVENT_LOAD_START, url, true);
        }

        @Override
        public void onPageFinished(WebView web, String url) {
            if (destroyed || web != view || terminated) return;
            recovering = false;
            if (!injected.isEmpty()) web.evaluateJavascript(injected, null);
            state(Protocol.EVENT_LOAD, url, false);
        }

        @Override
        public void onReceivedError(WebView web, WebResourceRequest request, WebResourceError error) {
            if (destroyed || web != view || terminated) return;
            if (request == null || !request.isForMainFrame()) return;
            String url = request.getUrl() != null ? request.getUrl().toString() : "";
            Navigation nav = new Navigation(url, "", false, false, false);
            if (error == null) {
                reporter.error("", nav, "", 0);
                return;
            }
            reporter.error(Objects.toString(error.getDescription(), ""), nav, ERROR_DOMAIN, error.getErrorCode());
        }

        /** Keeps the app alive when the page's renderer process crashed or the system killed it, which returning false would end, and replaces the view, as gone says. */
        @Override
        public boolean onRenderProcessGone(WebView web, RenderProcessGoneDetail detail) {
            // A view this node already replaced, or destroyed, has nothing left to do.
            if (web == view && !destroyed) gone(web, detail != null && detail.didCrash());
            return true;
        }
    }

    /** Starts a page download into the app-owned directory. UI thread, where android.webkit calls DownloadListener. */
    private void download(String url, String userAgent, String contentDisposition, String mimetype,
            long contentLength) {
        if (downloadDir.isEmpty() || destroyed || terminated) return;
        String id = Long.toString(System.currentTimeMillis(), 36) + "-"
                + Long.toString(DOWNLOAD_SERIAL.incrementAndGet(), 36);
        String scheme = WebDownload.schemeOf(url);
        boolean scripts = view.getSettings().getJavaScriptEnabled();
        switch (scheme) {
            case "http": case "https": {
                String name = downloadName(url, contentDisposition, mimetype);
                File path = start(id, url, name);
                if (path == null) return;
                String source = src;
                Map<String, String> appHeaders = new HashMap<>(headers);
                String pageUrl = Objects.toString(view.getUrl(), "");
                DOWNLOADS.execute(() -> fetchDownload(id, url, source, appHeaders, userAgent, pageUrl, path));
                return;
            }
            case "data":
                if (!scripts) {
                    saveData(id, url, "", mimetype);
                    return;
                }
                // The name the page gave the link, which android.webkit leaves out.
                int gen = generation;
                view.evaluateJavascript("(window.__nsgoDownloadNames && window.__nsgoDownloadNames.get("
                        + JSONObject.quote(url) + ")) || ''", name -> {
                    if (generation == gen && !terminated) saveData(id, url, unquote(name), mimetype);
                });
                return;
            case "blob":
                if (!scripts) {
                    fail(id, url, localName("", mimetype), "A blob: download needs the page's JavaScript to read it.");
                    return;
                }
                saveBlob(id, url, mimetype);
                return;
            default:
                fail(id, url, downloadName(url, contentDisposition, mimetype),
                        "The web view does not save " + scheme + ": downloads.");
        }
    }

    /** Makes the download's directory and reports its start, returning where it saves, or null after reporting a failure. */
    private File start(String id, String url, String name) {
        File directory = new File(downloadDir, id);
        if ((!directory.exists() && !directory.mkdirs()) || !directory.isDirectory()) {
            reportDownload(id, url, name, new File(directory, name).getPath(), 2, 0,
                    "Cannot create the download directory.");
            return null;
        }
        File path = new File(directory, name);
        reportDownload(id, url, name, path.getPath(), 0, 0, "");
        return path;
    }

    /** Reports a download that failed before it started saving. */
    private void fail(String id, String url, String name, String message) {
        reportDownload(id, url, name, new File(new File(downloadDir, id), name).getPath(), 2, 0, message);
    }

    /** Saves a data: URL's bytes, decoded here, under the page's name for it or one after its type. */
    private void saveData(String id, String url, String pageName, String mimetype) {
        if (destroyed) return;
        String type = WebDownload.dataType(url);
        String name = localName(pageName, type.isEmpty() ? mimetype : type);
        File path = start(id, url, name);
        if (path == null) return;
        DOWNLOADS.execute(() -> {
            try {
                save(id, url, path, WebDownload.decodeDataURL(url));
            } catch (IOException | IllegalArgumentException | OutOfMemoryError e) {
                failed(id, url, path, 0, WebDownload.errorMessage(e));
            }
        });
    }

    /**
     * Asks the page for a blob: URL's bytes, which only the document that made it can read: it reads the Blob DOWNLOAD_NAMES kept for the link, so a URL the page revoked right after the click still saves, else fetches the URL, and hands the bytes back base64 through the Blobs interface, under a token pages cannot guess. A page that leaves first fails the download.
     */
    private void saveBlob(String id, String url, String mimetype) {
        String token = UUID.randomUUID().toString();
        blobs.put(token, (base64, pageName, type, error) -> {
            String name = localName(pageName, type == null || type.isEmpty() ? mimetype : type);
            if (base64 == null || error != null && !error.isEmpty()) {
                fail(id, url, name, error != null && !error.isEmpty() ? error : "The page did not read the blob.");
                return;
            }
            File path = start(id, url, name);
            if (path == null) return;
            DOWNLOADS.execute(() -> {
                try {
                    save(id, url, path, WebDownload.decodeBase64(base64));
                } catch (IllegalArgumentException | OutOfMemoryError e) {
                    failed(id, url, path, 0, WebDownload.errorMessage(e));
                }
            });
        });
        String script = "(function (url, token) {"
                + " var names = window.__nsgoDownloadNames, name = (names && names.get(url)) || '';"
                + " var answer = function (data, blob, error) { window." + BLOBS + ".answer(token, data, name || (blob && blob.name) || '', (blob && blob.type) || '', error); };"
                + " var kept = window.__nsgoDownloadBlobs, held = kept && kept.get(url);"
                + " if (kept) kept.delete(url);"
                + " (held ? Promise.resolve(held) : fetch(url).then(function (r) { return r.blob(); })).then(function (blob) {"
                + "  var reader = new FileReader();"
                + "  reader.onload = function () { var s = String(reader.result); answer(s.slice(s.indexOf(',') + 1), blob, ''); };"
                + "  reader.onerror = function () { answer(null, blob, String(reader.error)); };"
                + "  reader.readAsDataURL(blob);"
                + " }).catch(function (e) { answer(null, null, String(e)); });"
                + "})(" + JSONObject.quote(url) + ", " + JSONObject.quote(token) + ");";
        view.evaluateJavascript(script, null);
    }

    /** The JSON string evaluateJavascript answers with, as text; "" for anything else. */
    private static String unquote(String json) {
        if (json == null || !json.startsWith("\"")) return "";
        try {
            return new org.json.JSONArray("[" + json + "]").getString(0);
        } catch (JSONException e) {
            return "";
        }
    }

    private static String downloadName(String url, String contentDisposition, String mimetype) {
        return WebDownload.sanitizeName(URLUtil.guessFileName(url, contentDisposition, mimetype));
    }

    /** The name a data: or blob: download saves as: the page's, else "download" with its type's extension. Their URLs hold no name. */
    private static String localName(String pageName, String mimetype) {
        String extension = mimetype == null ? null
                : MimeTypeMap.getSingleton().getExtensionFromMimeType(mimetype.toLowerCase(Locale.ROOT));
        return WebDownload.localName(pageName, extension);
    }

    /** Fetches an http(s) download again, outside the WebView, which hands its downloads to the app. */
    private void fetchDownload(String id, String url, String source, Map<String, String> appHeaders,
            String userAgent, String pageUrl, File path) {
        File partial = new File(path.getParentFile(), "." + path.getName() + ".part");
        try {
            long bytes = WebDownload.fetch(url, source, appHeaders, userAgent, pageUrl,
                    target -> CookieManager.getInstance().getCookie(target), partial, path, activeDownloads);
            if (bytes >= 0) {
                reportDownload(id, url, path.getName(), path.getPath(), 1, bytes, "");
            }
        } catch (IOException | RuntimeException e) {
            failed(id, url, path, 0, WebDownload.errorMessage(e));
        }
    }

    /** Writes bytes a data: or blob: download decoded to path and reports it. Download thread. */
    private void save(String id, String url, File path, byte[] data) {
        File partial = new File(path.getParentFile(), "." + path.getName() + ".part");
        try {
            try (OutputStream output = new FileOutputStream(partial)) {
                output.write(data);
            }
            finish(id, url, partial, path, data.length);
        } catch (IOException e) {
            failed(id, url, path, 0, WebDownload.errorMessage(e));
        } finally {
            partial.delete();
        }
    }

    /** Moves a complete download into place and reports it, unless the view is gone. */
    private void finish(String id, String url, File partial, File path, long bytes) throws IOException {
        if (destroyed) return;
        if (!partial.renameTo(path)) throw new IOException("Cannot finish the download.");
        reportDownload(id, url, path.getName(), path.getPath(), 1, bytes, "");
    }

    private void failed(String id, String url, File path, long bytes, String message) {
        reportDownload(id, url, path.getName(), path.getPath(), 2, bytes, message);
    }

    private void reportDownload(String id, String url, String name, String path, int state, long bytes, String message) {
        if (destroyed) return;
        try {
            JSONObject data = new JSONObject();
            data.put("state", state);
            data.put("id", id);
            data.put("url", url);
            data.put("filename", name);
            data.put("path", path);
            data.put("bytes", bytes);
            data.put("message", message);
            ui.post(() -> {
                if (!destroyed) reporter.download(data.toString());
            });
        } catch (JSONException impossible) {
            throw new AssertionError(impossible);
        }
    }

    /** Reports the page's state as kind and as a navigation state change. */
    private void state(int kind, String url, boolean loading) {
        Navigation nav = new Navigation(url != null ? url : "", Objects.toString(view.getTitle(), ""),
                loading, view.canGoBack(), view.canGoForward());
        reporter.report(kind, "", nav);
        reporter.report(Protocol.EVENT_NAVIGATION_STATE_CHANGE, "", nav);
    }

    /** Applies an ItemWeb's fields, in the order android.go writes them. */
    void configure(DataInputStream in) throws IOException {
        configure(in, false, null, 0, 0);
    }

    /** Applies an ItemWeb's fields and, when opted in and non-incognito, restores a saved navigation checkpoint. */
    void configure(DataInputStream in, boolean readCheckpoint, NativeStateStore store, int surfaceId, int nodeId) throws IOException {
        String src = Protocol.readString(in), html = Protocol.readString(in), baseURL = Protocol.readString(in);
        String injected = Protocol.readString(in), injectedBefore = Protocol.readString(in);
        String userAgent = Protocol.readString(in), userAgentSuffix = Protocol.readString(in);
        int flags = in.readUnsignedByte();
        boolean noScroll = Protocol.flag(flags, 0), noJavaScript = Protocol.flag(flags, 1);
        restricted = Protocol.flag(flags, 2);
        boolean incognito = Protocol.flag(flags, 3);
        boolean pinchZoom = Protocol.flag(flags, 6);
        media.configure((Protocol.flag(flags, 4) ? WebMedia.MICROPHONE : 0)
                | (Protocol.flag(flags, 5) ? WebMedia.CAMERA : 0));
        String hosts = Protocol.readString(in).trim();
        this.hosts = hosts.isEmpty() ? new String[0] : hosts.split(" +");
        String schemes = Protocol.readString(in).trim().toLowerCase(Locale.ROOT);
        this.schemes = schemes.isEmpty() ? new String[0] : schemes.split(" +");
        this.downloadDir = Protocol.readString(in);
        int headerCount = in.readInt();
        Map<String, String> headers = new HashMap<>();
        for (int i = 0; i < headerCount; i++) {
            headers.put(Protocol.readString(in), Protocol.readString(in));
        }
        if (Protocol.flag(flags, 7)) {
            String[] subHosts = split(Protocol.readString(in)), subSchemes = split(Protocol.readString(in).toLowerCase(Locale.ROOT));
            // Read as the native view is first made, as driver.WebConfig.Subresources says.
            if (!configured) {
                subresourceHosts = subHosts;
                subresourceSchemes = subSchemes;
            }
        }
        boolean preserveState = readCheckpoint && Protocol.flag(in.readUnsignedByte(), 0);

        boolean reload = !configured || !src.equals(this.src) || !html.equals(this.html)
                || !baseURL.equals(this.baseURL) || !injected.equals(this.injected)
                || !injectedBefore.equals(this.injectedBefore) || !headers.equals(this.headers);
        boolean first = !configured;
        configured = true;
        this.src = src;
        this.html = html;
        this.baseURL = baseURL;
        this.injected = injected;
        this.injectedBefore = injectedBefore;
        this.headers = headers;
        this.noScroll = noScroll;
        this.incognito = incognito;
        this.preserveState = preserveState;

        view.setVerticalScrollBarEnabled(!noScroll);
        view.setHorizontalScrollBarEnabled(!noScroll);
        WebSettings settings = view.getSettings();
        if (first) {
            settings.setCacheMode(incognito ? WebSettings.LOAD_NO_CACHE : WebSettings.LOAD_DEFAULT);
            // Form data is never persisted when incognito or when state checkpointing is active.
            settings.setSaveFormData(!incognito && !preserveState);
            settings.setDomStorageEnabled(!incognito);
        }
        settings.setJavaScriptEnabled(!noJavaScript);
        // The built-in zoom is the pinch; its on-screen buttons stay hidden.
        settings.setBuiltInZoomControls(pinchZoom);
        settings.setDisplayZoomControls(false);
        // The suffix goes after the system's default, not the string set before, which may already carry it.
        if (!userAgentSuffix.isEmpty()) {
            userAgent = (userAgent.isEmpty() ? WebSettings.getDefaultUserAgent(view.getContext()) : userAgent) + " " + userAgentSuffix;
        }
        if (!userAgent.equals(this.userAgent)) {
            this.userAgent = userAgent;
            settings.setUserAgentString(userAgent.isEmpty() ? null : userAgent); // null: the default
        }
        if (first && store != null) {
            NativeStateStore.WebCheckpoint cp = store.takeWeb(surfaceId, nodeId);
            if (preserveState && !incognito && cp != null && cp.matchesSource(sourceKey(src, html, baseURL))) {
                if (restoreCheckpoint(cp)) {
                    reload = false;
                }
            }
        }
        if (reload) load(src, html, baseURL);
    }

    private static String sourceKey(String src, String html, String baseURL) {
        return src.length() + ":" + src + "|" + html.length() + ":" + html + "|" + baseURL;
    }

    /**
     * Captures a non-sensitive navigation history checkpoint for detach/reattach resync.
     * Returns null when checkpointing is disabled, not opted in, incognito, or empty.
     * Form data is explicitly cleared so sensitive input values are never persisted.
     */
    NativeStateStore.WebCheckpoint checkpoint(boolean storeEnabled) {
        if (!storeEnabled || !preserveState || incognito || destroyed || !configured) return null;
        try {
            view.clearFormData();
        } catch (RuntimeException ignored) {
            // Safe fallback on stripped or stubbed WebView implementations.
        }
        try {
            Bundle state = new Bundle();
            WebBackForwardList list = view.saveState(state);
            if (list == null || list.getSize() <= 0) return null;
            return new NativeStateStore.WebCheckpoint(
                    sourceKey(src, html, baseURL),
                    Objects.toString(view.getUrl(), ""),
                    Objects.toString(view.getTitle(), ""),
                    state);
        } catch (RuntimeException e) {
            return null;
        }
    }

    private boolean restoreCheckpoint(NativeStateStore.WebCheckpoint cp) {
        if (cp == null || !(cp.savedState instanceof Bundle)) return false;
        try {
            WebBackForwardList list = view.restoreState((Bundle) cp.savedState);
            return list != null && list.getSize() > 0;
        } catch (RuntimeException e) {
            return false;
        }
    }

    /** Loads a source, the config's or Ref.Load's, which leaves the config's alone and resets the renderer-recovery guard. */
    private void load(String src, String html, String baseURL) {
        recovering = false;
        terminated = false;
        lastUrl = "";
        loadInternal(src, html, baseURL);
    }

    /** Loads a source into the current WebView without resetting recovering, so auto-reload after termination keeps its loop guard. */
    private void loadInternal(String src, String html, String baseURL) {
        loadedSrc = src;
        loadedHTML = html;
        loadedBaseURL = baseURL;
        terminated = false;
        media.leave();
        // Apps load their own files; pages from elsewhere may not.
        WebSettings settings = view.getSettings();
        if (!html.isEmpty()) {
            settings.setAllowFileAccess(baseURL.startsWith("file:"));
            // The base URL is also the page's in history, so that the view shows the page at it, as other platforms do, rather than about:blank.
            String base = baseURL.isEmpty() ? null : baseURL;
            view.loadDataWithBaseURL(base, html, "text/html", "UTF-8", base);
        } else if (!src.isEmpty()) {
            settings.setAllowFileAccess(src.startsWith("file:"));
            view.loadUrl(src, headers);
        }
    }

    /** Reloads the current page, falling back to reloadShown when a replacement WebView has no URL yet after renderer termination. */
    private void reload() {
        String current = Objects.toString(view.getUrl(), "");
        if (terminated || current.isEmpty()) {
            reloadShown(!current.isEmpty() ? current : lastUrl);
            return;
        }
        view.reload();
    }

    /** Does a core.WebCommand, with value for messages and scripts, and for WebLoad the source's URL, with its HTML and base URL. */
    void command(int command, String value, String loadHTML, String loadBaseURL) {
        switch (command) {
            case Protocol.WEB_RELOAD: reload(); break;
            case Protocol.WEB_GO_BACK: view.goBack(); break;
            case Protocol.WEB_GO_FORWARD: view.goForward(); break;
            case Protocol.WEB_STOP_LOADING: view.stopLoading(); break;
            // Go writes the script dispatching a message as the value.
            case Protocol.WEB_POST_MESSAGE:
            case Protocol.WEB_INJECT_JAVASCRIPT:
                view.evaluateJavascript(value, null);
                break;
            case Protocol.WEB_LOAD:
                load(value, loadHTML, loadBaseURL);
                break;
            default:
        }
    }

    /** Renders the page's viewport, as the WebView draws it into a bitmap of its own size, whether or not the window shows it, and encodes it away from the UI thread. The whole document needs WebView.enableSlowWholeDocumentDraw, which slows every web view in the process and must come before the first is made, so it answers Protocol.NO_WEB_SNAPSHOT. */
    void snapshot(boolean full, BiConsumer<byte[], String> done) {
        if (full) {
            done.accept(null, Protocol.NO_WEB_SNAPSHOT);
            return;
        }
        if (destroyed || view.getWidth() <= 0 || view.getHeight() <= 0) {
            done.accept(null, "android: the web view has no size");
            return;
        }
        SurfaceCapture.drawScrolled(view, done);
    }

    /** Stops the page and frees the WebView. */
    void destroy() {
        destroyed = true;
        terminated = false;
        generation++;
        media.close();
        activeDownloads.cancelAll();
        page = null;
        blobs.clear();
        // Detach clients and interfaces before stopLoading so teardown never emits
        // late error, navigation, or render-process-gone callbacks.
        view.setWebViewClient(new WebViewClient());
        view.setWebChromeClient(null);
        view.setDownloadListener(null);
        view.setOnTouchListener(null);
        view.removeJavascriptInterface(INTERFACE);
        view.removeJavascriptInterface(BLOBS);
        view.stopLoading();
        // A WebView is destroyed out of the view hierarchy.
        if (view.getParent() instanceof ViewGroup) ((ViewGroup) view.getParent()).removeView(view);
        view.destroy();
    }
}
