//go:build windows

package windows

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/nsgo-dev/nsgo/core"
)

// webGetBrowserProcessID is ICoreWebView2::get_BrowserProcessId.
const webGetBrowserProcessID = 37

func terminateProcess(t *testing.T, pid uint32) {
	t.Helper()
	if err := terminatePID(pid); err != nil {
		t.Fatalf("terminate process %d: %v", pid, err)
	}
}

// TestWebProcessGoneReloads kills the page's renderer, then WebView2's browser process: each reaches OnError as core.ErrWebProcessGone, and the view loads its page again, made anew after the browser's exit.
func TestWebProcessGoneReloads(t *testing.T) {
	if !inWebHistoryProcess(t) {
		return
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<p>alive</p>")
	}))
	defer server.Close()
	loads := make(chan string, 8)
	failures := make(chan error, 8)
	var ref core.Ref
	app := func(cx *core.Scope) core.Node {
		return core.WebView{Source: core.WebSrc(server.URL + "/"), Ref: &ref,
			Style: core.Style{Width: core.Pt(200), Height: core.Pt(100)},
			OnLoad: func(n core.WebNavigation) {
				ref.Evaluate("document.body.textContent", func(body string, err error) {
					if err != nil {
						failures <- err
						return
					}
					loads <- body
				})
			},
			OnError: func(err error) { failures <- err },
		}
	}
	title := "NSGo web process test"
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		Run(app, Options{Title: title, Width: 200, Height: 100})
	}()
	hwnd := waitForWindow(t, title, done)
	t.Cleanup(func() {
		postMessageW.Call(hwnd, wmClose, 0, 0)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the window did not close")
		}
	})
	loaded := func(step string) {
		t.Helper()
		select {
		case body := <-loads:
			if body != `"alive"` {
				t.Fatalf("%s: the page reads %s", step, body)
			}
			t.Logf("%s: loaded", step)
		case err := <-failures:
			t.Fatalf("%s: %v", step, err)
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: the page did not load", step)
		}
	}
	gone := func(step string, kind int) {
		t.Helper()
		select {
		case err := <-failures:
			var we *core.WebError
			if !errors.As(err, &we) || !errors.Is(err, core.ErrWebProcessGone) || we.Domain != webProcessFailedDomain || we.Code != kind {
				t.Fatalf("%s: OnError heard %#v, want ErrWebProcessGone of kind %d", step, err, kind)
			}
			t.Logf("%s: %s (url %s)", step, we.Message, we.URL)
		case body := <-loads:
			t.Fatalf("%s: the page loaded (%s) before the process was reported gone", step, body)
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: no ErrWebProcessGone", step)
		}
	}
	loaded("first load")

	var renderers []uint32
	onMain(t, hwnd, func(w *window) {
		for wv := range w.webs {
			renderers = webRendererPIDs(wv.env)
		}
	})
	if len(renderers) == 0 {
		t.Skip("WebView2 lists no renderer process (ICoreWebView2Environment8)")
	}
	for _, pid := range renderers {
		terminateProcess(t, pid)
	}
	gone("renderer killed", webProcessFailedRenderExited)
	loaded("reload after the renderer")

	var browser uint32
	onMain(t, hwnd, func(w *window) {
		for wv := range w.webs {
			wv.web.call(webGetBrowserProcessID, uintptr(unsafe.Pointer(&browser)))
		}
	})
	if browser == 0 {
		t.Fatal("WebView2 reports no browser process")
	}
	terminateProcess(t, browser)
	gone("browser killed", webProcessFailedBrowserExited)
	loaded("load after the browser")
}

type webProcessHostAccess struct{ hosts []string }

func (webProcessHostAccess) Allows(core.AccessRequest) bool { return true }
func (a webProcessHostAccess) WebHosts() []string           { return a.hosts }
func (webProcessHostAccess) WebSchemes() []string           { return nil }

// TestWebProcessTerminationRecoveryAndPolicies exercises a live Windows WebView2
// view across renderer and browser process exits, verifying:
//   - Single renderer kill reports one ErrWebProcessGone, settles a pending
//     Evaluate, and auto-reloads with Incognito storage and
//     InjectedJavaScriptBeforeContent intact.
//   - Restricted host navigation policies remain enforced after recovery, and
//     refused navigation / StopLoading / unmount teardown never emit
//     ErrWebProcessGone.
//   - Double termination engages the loop guard, suppresses stale callbacks
//     while terminated, and recovers cleanly via explicit Ref.Reload, Ref.Load,
//     and SourceFunc changes (including browser-process remake recovery).
func TestWebProcessTerminationRecoveryAndPolicies(t *testing.T) {
	if !inWebHistoryProcess(t) {
		return
	}

	var slowRelease atomic.Pointer[chan struct{}]
	resetSlow := func() chan struct{} {
		ch := make(chan struct{})
		slowRelease.Store(&ch)
		return ch
	}
	releaseSlow := func(ch chan struct{}) {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	initialSlow := resetSlow()
	t.Cleanup(func() { releaseSlow(initialSlow) })

	var docHoldMu sync.Mutex
	var docHold chan struct{}
	var docWaitHit chan struct{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/doc":
			docHoldMu.Lock()
			hold := docHold
			hit := docWaitHit
			docHoldMu.Unlock()
			if hold != nil {
				// Flush headers and opening markup so Chromium commits the
				// navigation and spawns a renderer process while the document
				// remains loading (before the inline script or OnLoad runs).
				fmt.Fprint(w, `<!doctype html><title>Doc</title><body>doc`)
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				if hit != nil {
					select {
					case hit <- struct{}{}:
					default:
					}
				}
				select {
				case <-hold:
				case <-r.Context().Done():
					return
				}
				return
			}
			fmt.Fprint(w, `<!doctype html><title>Doc</title><body>doc<script>
				const n = (parseInt(localStorage.getItem('visits') || '0', 10) || 0) + 1;
				localStorage.setItem('visits', String(n));
				window.nsgo.postMessage('loaded:' + n + ':' + (window.__injected || 'missing'));
			</script></body>`)
		case "/next":
			fmt.Fprint(w, `<!doctype html><title>Next</title><body>next<script>
				window.nsgo.postMessage('next:' + (window.__injected || 'missing'));
			</script></body>`)
		case "/slow":
			ch := *slowRelease.Load()
			select {
			case <-ch:
			case <-r.Context().Done():
				return
			case <-time.After(3 * time.Second):
			}
			fmt.Fprint(w, `<!doctype html><title>Slow</title><body>slow</body>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	parsedURL, err := neturl.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	host := parsedURL.Hostname()

	var (
		root   *core.Scope
		ref    core.Ref
		shown  *core.Signal[bool]
		source *core.Signal[core.WebSource]
	)
	loads := make(chan core.WebNavigation, 16)
	msgs := make(chan string, 16)
	errs := make(chan error, 32)

	storeName := "webprocess-isolated-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	t.Cleanup(func() {
		_ = os.RemoveAll(webStoreFolder(filepath.Join(os.TempDir(), "nsgo", "WebView2"), storeName))
	})

	app := func(cx *core.Scope) core.Node {
		root = cx
		shown = core.NewSignal(cx, true)
		source = core.NewSignal(cx, core.WebSrc(server.URL+"/doc"))
		return core.Show{
			When: shown.Get,
			Then: func(sc *core.Scope) core.Node {
				sc.ProvideAccess(webProcessHostAccess{hosts: []string{host}})
				return core.WebView{
					Ref:                             &ref,
					SourceFunc:                      source.Get,
					DataStore:                       storeName,
					InjectedJavaScriptBeforeContent: "window.__injected = 'ok';",
					Style:                           core.Style{Width: core.Pt(240), Height: core.Pt(140)},
					OnLoad:                          func(nav core.WebNavigation) { loads <- nav },
					OnMessage:                       func(msg string) { msgs <- msg },
					OnError:                         func(err error) { errs <- err },
				}
			},
		}
	}

	title := "NSGo web process recovery test"
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		Run(app, Options{Title: title, Width: 240, Height: 140})
	}()
	hwnd := waitForWindow(t, title, done)
	t.Cleanup(func() {
		postMessageW.Call(hwnd, wmClose, 0, 0)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the window did not close")
		}
	})

	waitMsg := func(want string) {
		t.Helper()
		timeout := time.After(30 * time.Second)
		for {
			select {
			case m := <-msgs:
				if m == want {
					return
				}
				t.Logf("ignoring message %q while waiting for %q", m, want)
			case <-timeout:
				t.Fatalf("timed out waiting for message %q", want)
			}
		}
	}
	waitLoad := func(what string) {
		t.Helper()
		select {
		case <-loads:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: timed out waiting for OnLoad", what)
		}
	}
	waitGone := func(what string, kind int) {
		t.Helper()
		timeout := time.After(30 * time.Second)
		for {
			select {
			case err := <-errs:
				if !errors.Is(err, core.ErrWebProcessGone) {
					t.Logf("%s: OnError also heard %v", what, err)
					continue
				}
				var we *core.WebError
				if !errors.As(err, &we) || we.Domain != webProcessFailedDomain || we.Code != kind {
					t.Fatalf("%s: OnError heard %#v, want ErrWebProcessGone kind %d", what, err, kind)
				}
				return
			case <-timeout:
				t.Fatalf("%s: timed out waiting for ErrWebProcessGone kind %d", what, kind)
			}
		}
	}
	drainErrs := func() []error {
		var out []error
		for {
			select {
			case e := <-errs:
				out = append(out, e)
			default:
				return out
			}
		}
	}
	drainLoads := func() {
		for {
			select {
			case <-loads:
			default:
				return
			}
		}
	}
	drainMsgs := func() {
		for {
			select {
			case <-msgs:
			default:
				return
			}
		}
	}
	killRenderers := func() {
		t.Helper()
		var renderers []uint32
		deadline := time.Now().Add(3 * time.Second)
		for len(renderers) == 0 {
			onMain(t, hwnd, func(w *window) {
				for wv := range w.webs {
					renderers = webRendererPIDs(wv.env)
				}
			})
			if len(renderers) > 0 || time.Now().After(deadline) {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if len(renderers) == 0 {
			t.Skip("WebView2 lists no renderer process (ICoreWebView2Environment8)")
		}
		for _, pid := range renderers {
			terminateProcess(t, pid)
		}
	}
	killBrowser := func() {
		t.Helper()
		var browser uint32
		onMain(t, hwnd, func(w *window) {
			for wv := range w.webs {
				if wv.web != nil {
					wv.web.call(webGetBrowserProcessID, uintptr(unsafe.Pointer(&browser)))
				}
			}
		})
		if browser == 0 {
			t.Fatal("WebView2 reports no browser process")
		}
		terminateProcess(t, browser)
	}
	// tripDoubleRendererTermination kills the renderer while holding the
	// auto-reload on /doc, then kills the renderer (or browser) a second time so
	// the loop guard stops auto-reload and leaves wv.terminated == true.
	tripDoubleTermination := func(label string, killSecondBrowser bool) {
		t.Helper()
		hold := make(chan struct{})
		hit := make(chan struct{}, 1)
		docHoldMu.Lock()
		docHold, docWaitHit = hold, hit
		docHoldMu.Unlock()
		defer func() {
			// Wait briefly for the posted webStop on the UI thread before
			// releasing the held HTTP response.
			if !killSecondBrowser {
				onMain(t, hwnd, func(*window) {})
			}
			docHoldMu.Lock()
			docHold, docWaitHit = nil, nil
			docHoldMu.Unlock()
			close(hold)
		}()
		drainErrs()
		drainLoads()
		drainMsgs()
		killRenderers()
		waitGone(label+" first termination", webProcessFailedRenderExited)
		select {
		case <-hit:
		case <-time.After(30 * time.Second):
			t.Fatalf("%s: auto-reload did not hit /doc", label)
		}
		if killSecondBrowser {
			killBrowser()
			waitGone(label+" second (browser) termination", webProcessFailedBrowserExited)
		} else {
			killRenderers()
			waitGone(label+" second (renderer) termination", webProcessFailedRenderExited)
		}
	}

	// 1. Initial load succeeds with Incognito storage and injected script.
	waitMsg("loaded:1:ok")
	waitLoad("initial load")
	if got := drainErrs(); len(got) != 0 {
		t.Fatalf("initial load reported unexpected errors: %v", got)
	}

	// 2. Single renderer kill settles a pending Evaluate with ErrWebProcessGone
	// and auto-reloads with Incognito localStorage and injected script intact.
	evalDone := make(chan error, 1)
	root.Post(func() {
		ref.Evaluate("new Promise(() => {})", func(_ string, err error) { evalDone <- err })
	})
	time.Sleep(150 * time.Millisecond)
	killRenderers()
	waitGone("first renderer kill", webProcessFailedRenderExited)
	select {
	case err := <-evalDone:
		if !errors.Is(err, core.ErrWebProcessGone) && !errors.Is(err, core.ErrWebPageLeft) {
			t.Fatalf("pending Evaluate ended with %v, want ErrWebProcessGone", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending Evaluate did not settle on renderer termination")
	}
	waitMsg("loaded:2:ok")
	waitLoad("auto-reload after renderer kill")
	for _, e := range drainErrs() {
		if errors.Is(e, core.ErrWebProcessGone) {
			t.Fatalf("extra ErrWebProcessGone after single termination: %v", e)
		}
	}

	// 3. Restricted host policy remains enforced after recovery, and a refused
	// navigation does not report ErrWebProcessGone.
	root.Post(func() {
		ref.InjectJavaScript(`window.location.href = "https://blocked.invalid/escape";`)
	})
	select {
	case err := <-errs:
		var we *core.WebError
		if !errors.As(err, &we) || errors.Is(err, core.ErrWebProcessGone) || !strings.Contains(err.Error(), "blocked.invalid") {
			t.Fatalf("refused navigation error = %#v, want non-process-gone refusal for blocked.invalid", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for refused navigation error")
	}

	// 4. Double renderer termination trips the loop guard, suppresses stale
	// navigationChanged updates while terminated, and recovers on explicit Ref.Reload.
	tripDoubleTermination("before Ref.Reload", false)
	onMain(t, hwnd, func(w *window) {
		for wv := range w.webs {
			if !wv.terminated {
				t.Error("expected wv.terminated=true after double termination")
			}
			wv.navigationChanged()
		}
	})
	time.Sleep(150 * time.Millisecond)
	if got := drainErrs(); len(got) != 0 {
		t.Fatalf("stale callbacks while terminated emitted errors: %v", got)
	}
	root.Post(func() { ref.Reload() })
	waitMsg("loaded:3:ok")
	waitLoad("explicit Ref.Reload recovery after renderer double termination")

	// 5. Double termination ending with browser process exit sets needsRemake;
	// explicit Ref.Load remakes the controller cleanly and loads /next with
	// injected script and restricted host policy intact.
	tripDoubleTermination("before Ref.Load browser remake", true)
	onMain(t, hwnd, func(w *window) {
		for wv := range w.webs {
			if !wv.needsRemake {
				t.Error("expected wv.needsRemake=true after loop-guarded browser exit")
			}
		}
	})
	root.Post(func() { ref.Load(core.WebSrc(server.URL + "/next")) })
	waitMsg("next:ok")
	waitLoad("explicit Ref.Load browser remake recovery")

	// Restricted host policy stays enforced even after a browser-process remake.
	drainErrs()
	root.Post(func() {
		ref.InjectJavaScript(`window.location.href = "https://blocked.invalid/after-remake";`)
	})
	select {
	case err := <-errs:
		var we *core.WebError
		if !errors.As(err, &we) || errors.Is(err, core.ErrWebProcessGone) || !strings.Contains(err.Error(), "blocked.invalid") {
			t.Fatalf("post-remake refused navigation = %#v, want non-process-gone refusal", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for post-remake refused navigation error")
	}

	// 6. After double termination ending in browser exit, SourceFunc change
	// remakes the controller and loads HTML with BaseURL cleanly.
	root.Post(func() { ref.Load(core.WebSrc(server.URL + "/doc")) })
	waitMsg("loaded:4:ok") // isolated DataStore localStorage survives even a browser-process remake
	waitLoad("reload /doc before SourceFunc browser remake test")
	tripDoubleTermination("before SourceFunc browser remake", true)
	root.Post(func() {
		source.Set(core.WebHTML(
			`<!doctype html><title>HTML</title><body>html<script>window.nsgo.postMessage('html:' + (window.__injected || 'missing'));</script></body>`,
			server.URL+"/",
		))
	})
	waitMsg("html:ok")
	waitLoad("SourceFunc HTML browser remake recovery")

	// 7. Normal cancellation (StopLoading) reports no ErrWebProcessGone.
	drainErrs()
	slowCh := resetSlow()
	defer releaseSlow(slowCh)
	root.Post(func() { ref.Load(core.WebSrc(server.URL + "/slow")) })
	time.Sleep(150 * time.Millisecond)
	root.Post(func() { ref.StopLoading() })
	time.Sleep(250 * time.Millisecond)
	for _, e := range drainErrs() {
		if errors.Is(e, core.ErrWebProcessGone) {
			t.Fatalf("StopLoading emitted ErrWebProcessGone: %v", e)
		}
	}

	// 8. Intentional unmount/teardown settles pending Evaluate with
	// ErrWebViewClosed and never emits ErrWebProcessGone.
	drainErrs()
	unmountEval := make(chan error, 1)
	root.Post(func() {
		ref.Evaluate("new Promise(() => {})", func(_ string, err error) { unmountEval <- err })
	})
	time.Sleep(150 * time.Millisecond)
	root.Post(func() { shown.Set(false) })
	select {
	case err := <-unmountEval:
		if !errors.Is(err, core.ErrWebViewClosed) {
			t.Fatalf("unmount Evaluate ended with %v, want ErrWebViewClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending Evaluate did not settle on unmount")
	}
	time.Sleep(200 * time.Millisecond)
	for _, e := range drainErrs() {
		if errors.Is(e, core.ErrWebProcessGone) {
			t.Fatalf("unmount teardown emitted ErrWebProcessGone: %v", e)
		}
	}
}
