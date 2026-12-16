package dev.oneo.nsgo;

import android.content.Context;
import android.net.Uri;
import android.os.Handler;
import android.view.ViewGroup;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.IOException;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.List;
import java.util.function.Consumer;

/**
 * Ends the renderer process of WebNode's WebView on the JVM: verifies view replacement,
 * settings/incognito/navigation-policy/subresource-policy preservation, stale-callback
 * and queued-bridge-message suppression, loop-guarded double termination, explicit
 * Reload / Load / configure recovery, and clean destroy teardown.
 */
public final class WebGoneCheck {
    public static void main(String[] args) throws Exception {
        List<byte[]> frames = new ArrayList<>();
        List<Integer> reportKinds = new ArrayList<>();
        List<String> messages = new ArrayList<>();
        WebNode.Reporter reporter = new WebNode.Reporter() {
            @Override
            public void report(int kind, String text, WebNode.Navigation navigation) {
                reportKinds.add(kind);
            }

            @Override
            public void error(String text, WebNode.Navigation nav, String domain, int code) {
                frames.add(WebErrorCheck.encodeEvent(Protocol.EVENT_ERROR, 78, text, code, nav, domain != null ? domain : ""));
            }

            @Override
            public void message(String data, String url) {
                messages.add(url + "|" + data);
            }

            @Override
            public void download(String data) {}

            @Override
            public void askPermissions(String[] permissions, Consumer<Boolean> answer) {
                answer.accept(false);
            }
        };
        Context context = new Context();
        ViewGroup holder = new ViewGroup(context);
        holder.addView(new android.view.View(context), null);
        WebNode node = new WebNode(context, reporter);
        holder.addView(node.view, new ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        configure(node, "https://app.example/", "", "", true, true, true, "app.example", "", "app.example", "");
        // The page went elsewhere, as a link does.
        node.view.currentUrl = "https://app.example/next";
        node.view.client.onPageStarted(node.view, "https://app.example/next", null);
        String oldToken = extractBridgeToken(node.view.lastEvaluatedScript);
        check(!oldToken.isEmpty(), "onPageStarted did not inject bridge token");
        Object oldBridge = node.view.jsInterfaces.get(WebNode.INTERFACE);
        check(oldBridge != null, "WebView missing bridge interface");
        Method postMethod = oldBridge.getClass().getMethod("post", String.class, String.class);
        postMethod.setAccessible(true);

        // Queue a binder-thread bridge message right before the renderer dies;
        // once onRenderProcessGone runs on the UI thread, flushing the queued
        // runnable must drop the stale message.
        Handler.defer = true;
        postMethod.invoke(oldBridge, oldToken, "stale-before-crash");
        check(Handler.queued.size() == 1, "expected queued bridge message");

        WebView dead = node.view;
        WebViewClient deadClient = dead.client;
        check(deadClient.onRenderProcessGone(dead, detail(true)), "onRenderProcessGone returned false, which ends the app");
        Handler.defer = false;
        Handler.flush();
        check(messages.isEmpty(), "queued message from dead renderer leaked after termination: " + messages);

        WebView fresh = node.view;
        check(fresh != dead && dead.destroyed, "the dead WebView was not replaced and destroyed");
        check(holder.indexOfChild(fresh) == 1 && holder.indexOfChild(dead) < 0 && fresh.getLayoutParams() == dead.getLayoutParams(),
                "the new WebView did not take the dead one's place");
        check(!fresh.getSettings().getJavaScriptEnabled(), "the new WebView lost NoJavaScript");
        check(fresh.getSettings().getCacheMode() == WebSettings.LOAD_NO_CACHE
                && !fresh.getSettings().getDomStorageEnabled()
                && !fresh.getSettings().getSaveFormData(),
                "the new WebView lost Incognito storage isolation settings");
        check(fresh.getSettings().getBuiltInZoomControls(), "the new WebView lost PinchZoom");
        check("CustomAgent/2.0".equals(fresh.getSettings().userAgent), "the new WebView lost UserAgent: " + fresh.getSettings().userAgent);
        check("https://app.example/next".equals(fresh.lastLoadedUrl) && fresh.loadUrlCalls == 1,
                "the page it showed did not load again: " + fresh.lastLoadedUrl);

        // Restricted navigation and subresource policies remain enforced on the replacement WebView.
        int errsBeforeRefusal = frames.size();
        check(fresh.client.shouldOverrideUrlLoading(fresh, request("https://blocked.invalid/escape", true)),
                "restricted host policy lost after recovery");
        check(frames.size() == errsBeforeRefusal + 1, "refused navigation after recovery did not report error");
        WebResourceResponse blockedSub = fresh.client.shouldInterceptRequest(fresh, request("https://blocked.invalid/s.js", false));
        check(blockedSub != null && blockedSub.statusCode == 403, "subresource policy lost after recovery");

        // Gone again before that page finished loading: reported, not loaded again (loop guard).
        WebView second = node.view;
        WebViewClient secondClient = second.client;
        check(secondClient.onRenderProcessGone(second, detail(false)), "onRenderProcessGone returned false");
        check(node.view.loadUrlCalls == 0, "a page that had not loaded since loaded again");

        // Late callbacks from replaced WebViews AND from the terminated view before a new load
        // must be suppressed completely.
        int errsBeforeStale = frames.size();
        int reportsBeforeStale = reportKinds.size();
        check(node.view.client.onRenderProcessGone(second, detail(true)), "onRenderProcessGone returned false");
        secondClient.onPageStarted(second, "https://app.example/stale", null);
        secondClient.onPageFinished(second, "https://app.example/stale");
        secondClient.onReceivedError(second, request("https://app.example/stale", true), resourceError(-2, "stale"));
        check(secondClient.shouldOverrideUrlLoading(second, request("https://blocked.invalid/stale", true)),
                "stale WebView navigation should be suppressed");
        node.view.client.onPageFinished(node.view, "https://app.example/stale-finish");
        node.view.client.onReceivedError(node.view, request("https://app.example/stale-err", true), resourceError(-2, "stale"));
        check(frames.size() == errsBeforeStale && reportKinds.size() == reportsBeforeStale && second.destroyed,
                "stale callbacks emitted events while terminated");

        // Explicit WEB_RELOAD after double termination loads lastUrl into the fresh empty WebView
        // (instead of calling no-op fresh.reload() on an empty URL).
        node.command(Protocol.WEB_RELOAD, "", null, null);
        check("https://app.example/next".equals(node.view.lastLoadedUrl) && node.view.loadUrlCalls == 1 && node.view.reloadCalls == 0,
                "WEB_RELOAD after double termination did not reload lastUrl: url=" + node.view.lastLoadedUrl + " loads=" + node.view.loadUrlCalls);
        node.view.client.onPageFinished(node.view, "https://app.example/next");

        // Trip double termination again, then recover via explicit WEB_LOAD (preserving headers).
        WebView beforeLoad1 = node.view;
        check(beforeLoad1.client.onRenderProcessGone(beforeLoad1, detail(true)), "onRenderProcessGone returned false");
        WebView beforeLoad2 = node.view;
        check(beforeLoad2.client.onRenderProcessGone(beforeLoad2, detail(false)), "onRenderProcessGone returned false");
        check(node.view.loadUrlCalls == 0, "second termination unexpectedly auto-reloaded");
        node.command(Protocol.WEB_LOAD, "https://app.example/recovered", "", "");
        check("https://app.example/recovered".equals(node.view.lastLoadedUrl)
                && node.view.lastHeaders != null && "1".equals(node.view.lastHeaders.get("X-Test")),
                "WEB_LOAD recovery lost URL or headers");

        // Because WEB_LOAD reset recovering, a crash even before onPageFinished auto-reloads cleanly.
        WebView afterExplicitLoad = node.view;
        check(afterExplicitLoad.client.onRenderProcessGone(afterExplicitLoad, detail(true)), "onRenderProcessGone returned false");
        check("https://app.example/recovered".equals(node.view.lastLoadedUrl) && node.view.loadUrlCalls == 1,
                "post-WEB_LOAD crash did not auto-reload: " + node.view.lastLoadedUrl);
        node.view.client.onPageFinished(node.view, "https://app.example/recovered");

        // Trip double termination again, then recover via configure() HTML source change
        // (which resets recovering without needing onPageFinished first); a subsequent crash
        // replays the HTML bytes cleanly.
        WebView beforeCfg1 = node.view;
        check(beforeCfg1.client.onRenderProcessGone(beforeCfg1, detail(true)), "onRenderProcessGone returned false");
        WebView beforeCfg2 = node.view;
        check(beforeCfg2.client.onRenderProcessGone(beforeCfg2, detail(false)), "onRenderProcessGone returned false");
        check(node.view.loadUrlCalls == 0, "double termination before configure unexpectedly reloaded");
        configure(node, "", "<p>hi</p>", "", true, true, true, "app.example", "", "app.example", "");
        WebView third = node.view;
        check(third.client.onRenderProcessGone(third, detail(true)), "onRenderProcessGone returned false");
        check("<p>hi</p>".equals(node.view.lastLoadedHTML), "the app's HTML did not load again");

        // Normal cancellation (StopLoading) and intentional destroy() detach clients before
        // stopLoading and never report ErrWebProcessGone.
        int errsBeforeTeardown = frames.size();
        node.command(Protocol.WEB_STOP_LOADING, "", null, null);
        WebView live = node.view;
        WebViewClient liveClient = live.client;
        node.destroy();
        check(live.stopLoadingCalled && live.clientAtStopLoading != liveClient,
                "destroy() did not detach WebViewClient before stopLoading()");
        check(liveClient.onRenderProcessGone(live, detail(true)), "destroyed client returned false");
        liveClient.onReceivedError(live, request("https://app.example/late", true), resourceError(-2, "late"));
        check(frames.size() == errsBeforeTeardown, "teardown emitted unexpected errors");

        DataOutputStream out = new DataOutputStream(System.out);
        out.writeInt(frames.size());
        for (byte[] frame : frames) {
            out.writeInt(frame.length);
            out.write(frame);
        }
        out.flush();
    }

    private static String extractBridgeToken(String script) {
        if (script == null) return "";
        int idx = script.lastIndexOf(", \"");
        int end = script.lastIndexOf("\");");
        if (idx < 0 || end <= idx + 3) return "";
        return script.substring(idx + 3, end);
    }

    private static WebResourceRequest request(String url, boolean mainFrame) {
        return new WebResourceRequest() {
            @Override
            public Uri getUrl() {
                return Uri.parse(url);
            }

            @Override
            public boolean isForMainFrame() {
                return mainFrame;
            }
        };
    }

    private static WebResourceError resourceError(int code, String desc) {
        return new WebResourceError() {
            @Override
            public int getErrorCode() {
                return code;
            }

            @Override
            public CharSequence getDescription() {
                return desc;
            }
        };
    }

    private static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    private static RenderProcessGoneDetail detail(boolean crashed) {
        return new RenderProcessGoneDetail() {
            @Override
            public boolean didCrash() {
                return crashed;
            }

            @Override
            public int rendererPriorityAtExit() {
                return 0;
            }
        };
    }

    private static void configure(WebNode node, String src, String html, String baseURL,
            boolean restricted, boolean incognito, boolean pinchZoom,
            String hosts, String schemes, String subHosts, String subSchemes) throws IOException {
        ByteArrayOutputStream bytes = new ByteArrayOutputStream();
        DataOutputStream d = new DataOutputStream(bytes);
        Protocol.writeString(d, src);
        Protocol.writeString(d, html);
        Protocol.writeString(d, baseURL);
        Protocol.writeString(d, ""); // injected
        Protocol.writeString(d, ""); // injectedBefore
        Protocol.writeString(d, "CustomAgent/2.0"); // userAgent
        Protocol.writeString(d, ""); // userAgentSuffix
        int flags = (1 << 1); // noJavaScript
        if (restricted) flags |= (1 << 2);
        if (incognito) flags |= (1 << 3);
        if (pinchZoom) flags |= (1 << 6);
        boolean hasSub = !subHosts.isEmpty() || !subSchemes.isEmpty();
        if (hasSub) flags |= (1 << 7);
        d.writeByte(flags);
        Protocol.writeString(d, hosts);
        Protocol.writeString(d, schemes);
        Protocol.writeString(d, ""); // downloadDir
        d.writeInt(1); // headerCount
        Protocol.writeString(d, "X-Test");
        Protocol.writeString(d, "1");
        if (hasSub) {
            Protocol.writeString(d, subHosts);
            Protocol.writeString(d, subSchemes);
        }
        node.configure(new DataInputStream(new ByteArrayInputStream(bytes.toByteArray())));
    }
}
