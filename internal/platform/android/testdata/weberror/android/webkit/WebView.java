package android.webkit;

import android.content.Context;
import android.os.Bundle;
import android.view.ViewGroup;
import java.util.HashMap;
import java.util.Map;

public class WebView extends ViewGroup {
    private final WebSettings settings = new WebSettings();
    public WebViewClient client;
    public final Map<String, Object> jsInterfaces = new HashMap<>();
    public String currentUrl = "";
    public String currentTitle = "";
    public int historySize;
    public boolean clearFormDataCalled;
    public boolean failSaveState;
    public boolean failRestoreState;
    public int loadUrlCalls;
    public int reloadCalls;
    public int restoreStateCalls;
    public String lastLoadedUrl = "";
    public String lastLoadedHTML = "";
    public Map<String, String> lastHeaders;
    public String lastEvaluatedScript = "";
    public boolean stopLoadingCalled;
    public WebViewClient clientAtStopLoading;

    public WebView(Context context) {
        super(context);
    }

    public WebSettings getSettings() {
        return settings;
    }

    public void addJavascriptInterface(Object object, String name) {
        jsInterfaces.put(name, object);
    }

    public void removeJavascriptInterface(String name) {
        jsInterfaces.remove(name);
    }

    public void setWebViewClient(WebViewClient client) {
        this.client = client;
    }

    public void setWebChromeClient(WebChromeClient client) {}

    public void setDownloadListener(DownloadListener listener) {}

    public void evaluateJavascript(String script, ValueCallback<String> resultCallback) {
        lastEvaluatedScript = script;
    }

    public String getUrl() {
        return currentUrl;
    }

    public String getTitle() {
        return currentTitle;
    }

    public boolean canGoBack() {
        return historySize > 1;
    }

    public boolean canGoForward() {
        return false;
    }

    public void clearFormData() {
        clearFormDataCalled = true;
    }

    public WebBackForwardList saveState(Bundle outState) {
        if (failSaveState) throw new RuntimeException("simulated saveState failure");
        if (historySize <= 0) return null;
        outState.values.put("url", currentUrl);
        outState.values.put("title", currentTitle);
        outState.values.put("size", historySize);
        return new WebBackForwardList(historySize);
    }

    public WebBackForwardList restoreState(Bundle inState) {
        restoreStateCalls++;
        if (failRestoreState) throw new RuntimeException("simulated restoreState failure");
        if (inState == null || !inState.values.containsKey("size")) return null;
        int sz = (Integer) inState.values.get("size");
        if (sz <= 0) return null;
        currentUrl = String.valueOf(inState.values.get("url"));
        currentTitle = String.valueOf(inState.values.get("title"));
        historySize = sz;
        return new WebBackForwardList(sz);
    }

    public void loadDataWithBaseURL(String baseUrl, String data, String mimeType, String encoding, String historyUrl) {
        loadUrlCalls++;
        lastLoadedHTML = data;
        lastLoadedUrl = baseUrl != null ? baseUrl : "";
        currentUrl = lastLoadedUrl;
        historySize = Math.max(historySize, 1);
    }

    public void loadUrl(String url) {
        loadUrl(url, null);
    }

    public void loadUrl(String url, Map<String, String> additionalHttpHeaders) {
        loadUrlCalls++;
        lastLoadedUrl = url;
        lastHeaders = additionalHttpHeaders != null ? new HashMap<>(additionalHttpHeaders) : null;
        currentUrl = url;
        historySize = Math.max(historySize, 1);
    }

    public void reload() {
        reloadCalls++;
    }

    public void goBack() {}

    public void goForward() {}

    public void stopLoading() {
        stopLoadingCalled = true;
        clientAtStopLoading = client;
    }

    public boolean destroyed;

    public void destroy() {
        destroyed = true;
    }
}
