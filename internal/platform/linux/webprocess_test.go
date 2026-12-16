//go:build linux && !android

package linux

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ebitengine/purego"

	"github.com/nsgo-dev/nsgo/core"
)

// TestWebProcessTerminatedReloadsThePage ends a web view's web process with webkit_web_view_terminate_web_process: OnError hears a *core.WebError wrapping core.ErrWebProcessGone for the page, and the view loads the page again. Ending it again while that load waits on the server reports the error but loads nothing more, so a page that ends its process as it loads is not loaded over and over. WebKit runs in a process of its own test run, as the other web tests do.
func TestWebProcessTerminatedReloadsThePage(t *testing.T) {
	if testing.Short() {
		t.Skip("opens a window")
	}
	if os.Getenv("NSGO_TEST_WEBKIT_PROCESS") != t.Name() {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		cmd.Env = append(os.Environ(), "NSGO_TEST_WEBKIT_PROCESS="+t.Name())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if strings.Contains(string(out), "--- SKIP") {
			t.Skipf("%s", out)
		}
		t.Logf("%s", out)
		return
	}
	if err := openWebKit(); err != nil {
		t.Skip(err)
	}
	var terminate func(uintptr)
	purego.RegisterLibFunc(&terminate, purego.RTLD_DEFAULT, "webkit_web_view_terminate_web_process")
	var requests atomic.Int32
	hold := make(chan struct{})
	var release sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/page" {
			http.NotFound(w, r)
			return
		}
		// The third request, a reload after the process ended again, waits so that the process can end while it loads.
		if requests.Add(1) == 3 {
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "text/html")
		// Every load reaches the server, which counts them, rather than WebKit's cache.
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, "<!doctype html><p>Web process</p>")
	}))
	t.Cleanup(server.Close)
	// Release before server.Close runs (LIFO) so a failed test never deadlocks closing the server.
	t.Cleanup(func() { release.Do(func() { close(hold) }) })
	page := server.URL + "/page"
	loads := make(chan string, 8)
	errs := make(chan error, 8)
	app := func(*core.Scope) core.Node {
		return core.WebView{Source: core.WebSrc(page),
			Style:   core.Style{Width: core.Pt(200), Height: core.Pt(100)},
			OnLoad:  func(nav core.WebNavigation) { loads <- nav.URL },
			OnError: func(err error) { errs <- err }}
	}
	w := startTestWindow(t, app, Options{Title: "Web process", Width: 200, Height: 100})
	waitLoad := func(what string) {
		t.Helper()
		select {
		case url := <-loads:
			if url != page {
				t.Fatalf("%s loaded %q, want %q", what, url, page)
			}
		case err := <-errs:
			t.Fatalf("%s: %v", what, err)
		case <-time.After(15 * time.Second):
			t.Fatalf("%s did not load", what)
		}
	}
	end := func() {
		t.Helper()
		w.onLoop(t, func() {
			for _, v := range w.views {
				if v != nil && v.web != nil && v.web.widget != 0 {
					terminate(v.web.widget)
					return
				}
			}
			t.Error("no WebKitGTK view")
		})
	}
	waitGone := func(what string) {
		t.Helper()
		timeout := time.After(15 * time.Second)
		for {
			select {
			case err := <-errs:
				// A load the process took with it may fail first.
				if !errors.Is(err, core.ErrWebProcessGone) {
					t.Logf("%s: OnError also heard %v", what, err)
					continue
				}
				var we *core.WebError
				if !errors.As(err, &we) || we.Domain != "WebKitWebProcessTerminationReason" || we.Code != 2 {
					t.Fatalf("%s: OnError heard %#v, want a *WebError with WebKitWebProcessTerminationReason 2", what, err)
				}
				t.Logf("%s: %v (%s %d, %s)", what, err, we.Domain, we.Code, we.URL)
				return
			case <-timeout:
				t.Fatalf("%s: OnError heard no ErrWebProcessGone", what)
			}
		}
	}
	waitLoad("the page")
	end()
	waitGone("the first end")
	waitLoad("the page loaded again")
	if n := requests.Load(); n != 2 {
		t.Fatalf("the server had %d requests after one reload, want 2", n)
	}
	// The page ends its process again once loaded: it loads again, and its reload waits on the server.
	end()
	waitGone("the second end")
	deadline := time.Now().Add(15 * time.Second)
	for requests.Load() < 3 {
		if time.Now().After(deadline) {
			t.Fatal("the page did not load again after the second end")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The process ends again before that load finishes: no further reload.
	end()
	waitGone("an end before the reload loaded")
	release.Do(func() { close(hold) })
	time.Sleep(2 * time.Second)
	if n := requests.Load(); n != 3 {
		t.Fatalf("the server had %d requests, want 3: the view reloaded a page that had not loaded since its process last ended", n)
	}
}

type webHostAccess struct{ hosts []string }

func (webHostAccess) Allows(core.AccessRequest) bool { return true }
func (a webHostAccess) WebHosts() []string           { return a.hosts }
func (webHostAccess) WebSchemes() []string           { return nil }

// TestWebProcessTerminationRecoveryAndPolicies exercises a live WebKitGTK view
// across renderer termination and recovery:
//   - Single termination reports one *core.WebError wrapping ErrWebProcessGone,
//     fails pending Evaluate calls, and auto-reloads with Incognito storage and
//     InjectedJavaScriptBeforeContent intact.
//   - Restricted host navigation policies remain enforced after recovery, and
//     refused navigation / StopLoading / unmount teardown never emit
//     ErrWebProcessGone.
//   - Double termination engages the loop guard, suppresses stale callbacks
//     while terminated, and recovers cleanly via explicit Ref.Reload, Ref.Load,
//     and SourceFunc changes (including HTML replay after termination).
func TestWebProcessTerminationRecoveryAndPolicies(t *testing.T) {
	if testing.Short() {
		t.Skip("opens a window")
	}
	if os.Getenv("NSGO_TEST_WEBKIT_PROCESS") != t.Name() {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
		dir := t.TempDir()
		cmd.Env = isolatedWebEnv(t, dir, "NSGO_TEST_WEBKIT_PROCESS="+t.Name())
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if strings.Contains(string(out), "--- SKIP") {
			t.Skipf("%s", out)
		}
		t.Logf("%s", out)
		return
	}
	if err := openWebKit(); err != nil {
		t.Skip(err)
	}
	var terminate func(uintptr)
	purego.RegisterLibFunc(&terminate, purego.RTLD_DEFAULT, "webkit_web_view_terminate_web_process")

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
			}
			io.WriteString(w, `<!doctype html><title>Doc</title><body>doc<script>
				const n = (parseInt(localStorage.getItem('visits') || '0', 10) || 0) + 1;
				localStorage.setItem('visits', String(n));
				window.nsgo.postMessage('loaded:' + n + ':' + (window.__injected || 'missing'));
			</script></body>`)
		case "/next":
			io.WriteString(w, `<!doctype html><title>Next</title><body>next<script>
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
			io.WriteString(w, `<!doctype html><title>Slow</title><body>slow</body>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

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

	app := func(cx *core.Scope) core.Node {
		root = cx
		shown = core.NewSignal(cx, true)
		source = core.NewSignal(cx, core.WebSrc(server.URL+"/doc"))
		return core.Show{
			When: shown.Get,
			Then: func(sc *core.Scope) core.Node {
				sc.ProvideAccess(webHostAccess{hosts: []string{host}})
				return core.WebView{
					Ref:                             &ref,
					SourceFunc:                      source.Get,
					Incognito:                       true,
					InjectedJavaScriptBeforeContent: "window.__injected = 'ok';",
					Style:                           core.Style{Width: core.Pt(240), Height: core.Pt(140)},
					OnLoad:                          func(nav core.WebNavigation) { loads <- nav },
					OnMessage:                       func(msg string) { msgs <- msg },
					OnError:                         func(err error) { errs <- err },
				}
			},
		}
	}
	w := startTestWindow(t, app, Options{Title: "Web process recovery", Width: 240, Height: 140})

	waitMsg := func(want string) {
		t.Helper()
		timeout := time.After(15 * time.Second)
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
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: timed out waiting for OnLoad", what)
		}
	}
	waitGone := func(what string) {
		t.Helper()
		timeout := time.After(15 * time.Second)
		for {
			select {
			case err := <-errs:
				if !errors.Is(err, core.ErrWebProcessGone) {
					t.Logf("%s: OnError also heard %v", what, err)
					continue
				}
				var we *core.WebError
				if !errors.As(err, &we) || we.Domain != "WebKitWebProcessTerminationReason" || we.Code != 2 {
					t.Fatalf("%s: OnError heard %#v, want *WebError WebKitWebProcessTerminationReason 2", what, err)
				}
				return
			case <-timeout:
				t.Fatalf("%s: timed out waiting for ErrWebProcessGone", what)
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
	findWeb := func() (*view, *web) {
		for _, v := range w.views {
			if v != nil && v.web != nil && v.web.widget != 0 {
				return v, v.web
			}
		}
		return nil, nil
	}
	endProcess := func() {
		t.Helper()
		w.onLoop(t, func() {
			_, wv := findWeb()
			if wv == nil {
				t.Error("no WebKitGTK view")
				return
			}
			terminate(wv.widget)
		})
	}
	// tripDoubleTermination terminates once while holding the auto-reload on
	// /doc, then terminates a second time so the loop guard stops auto-reload
	// and leaves wv.terminated == true.
	tripDoubleTermination := func(label string) {
		t.Helper()
		hold := make(chan struct{})
		hit := make(chan struct{}, 1)
		docHoldMu.Lock()
		docHold, docWaitHit = hold, hit
		docHoldMu.Unlock()
		defer func() {
			docHoldMu.Lock()
			docHold, docWaitHit = nil, nil
			docHoldMu.Unlock()
			close(hold)
		}()
		drainErrs()
		drainLoads()
		drainMsgs()
		endProcess()
		waitGone(label + " first termination")
		select {
		case <-hit:
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: auto-reload did not hit /doc", label)
		}
		endProcess()
		waitGone(label + " second termination")
	}

	// 1. Initial load succeeds with Incognito storage and injected script.
	waitMsg("loaded:1:ok")
	waitLoad("initial load")
	if got := drainErrs(); len(got) != 0 {
		t.Fatalf("initial load reported unexpected errors: %v", got)
	}

	// 2. Single termination fails a pending Evaluate with ErrWebProcessGone and
	// auto-reloads preserving Incognito localStorage and InjectedJavaScriptBeforeContent.
	evalDone := make(chan error, 1)
	root.Post(func() {
		ref.Evaluate("new Promise(() => {})", func(_ string, err error) { evalDone <- err })
	})
	time.Sleep(100 * time.Millisecond)
	endProcess()
	waitGone("first termination")
	select {
	case err := <-evalDone:
		if !errors.Is(err, core.ErrWebProcessGone) && !errors.Is(err, core.ErrWebPageLeft) {
			t.Fatalf("pending Evaluate ended with %v, want ErrWebProcessGone", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending Evaluate did not settle on renderer termination")
	}
	waitMsg("loaded:2:ok")
	waitLoad("auto-reload after termination")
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

	// 4. Double termination engages the loop guard, suppresses stale callbacks
	// while terminated, and recovers cleanly on explicit Ref.Reload.
	tripDoubleTermination("before Ref.Reload")
	w.onLoop(t, func() {
		_, wv := findWeb()
		if wv == nil {
			t.Error("missing web view while terminated")
			return
		}
		if !wv.terminated {
			t.Error("expected wv.terminated=true after double termination")
			return
		}
		// Late load-changed / load-failed / navigation-changed callbacks must be suppressed.
		webLoadChangedCallback(wv.widget, webkitLoadCommitted, w.handle)
		webLoadChangedCallback(wv.widget, webkitLoadFinished, w.handle)
		webLoadFailedCallback(wv.widget, webkitLoadStarted, 0, 0, w.handle)
		webNavigationChangedCallback(wv.widget, 0, w.handle)
		if !wv.terminated {
			t.Error("stale callbacks unexpectedly cleared wv.terminated")
		}
	})
	// Flush GTK main loop once.
	w.onLoop(t, func() {})
	time.Sleep(150 * time.Millisecond)
	if got := drainErrs(); len(got) != 0 {
		t.Fatalf("stale callbacks while terminated emitted errors: %v", got)
	}
	select {
	case nav := <-loads:
		t.Fatalf("stale callbacks while terminated emitted OnLoad: %+v", nav)
	default:
	}

	root.Post(func() { ref.Reload() })
	waitMsg("loaded:3:ok")
	waitLoad("explicit Ref.Reload recovery")

	// 5. After double termination, explicit Ref.Load recovers to /next.
	tripDoubleTermination("before Ref.Load")
	root.Post(func() { ref.Load(core.WebSrc(server.URL + "/next")) })
	waitMsg("next:ok")
	waitLoad("explicit Ref.Load recovery")

	// 6. After double termination, SourceFunc change recovers to HTML, and a
	// subsequent termination replays the HTML bytes cleanly.
	root.Post(func() { ref.Load(core.WebSrc(server.URL + "/doc")) })
	waitMsg("loaded:4:ok")
	waitLoad("reload /doc before SourceFunc test")
	tripDoubleTermination("before SourceFunc")
	root.Post(func() {
		source.Set(core.WebHTML(
			`<!doctype html><title>HTML</title><body>html<script>window.nsgo.postMessage('html:' + (window.__injected || 'missing'));</script></body>`,
			server.URL+"/",
		))
	})
	waitMsg("html:ok")
	waitLoad("SourceFunc HTML recovery")

	// Single termination on HTML replays HTML bytes.
	drainErrs()
	endProcess()
	waitGone("HTML termination")
	waitMsg("html:ok")
	waitLoad("HTML post-termination reload")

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
	time.Sleep(100 * time.Millisecond)
	root.Post(func() { shown.Set(false) })
	select {
	case err := <-unmountEval:
		if !errors.Is(err, core.ErrWebViewClosed) {
			t.Fatalf("unmount Evaluate ended with %v, want ErrWebViewClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending Evaluate did not settle on unmount")
	}
	w.onLoop(t, func() {})
	time.Sleep(150 * time.Millisecond)
	for _, e := range drainErrs() {
		if errors.Is(e, core.ErrWebProcessGone) {
			t.Fatalf("unmount teardown emitted ErrWebProcessGone: %v", e)
		}
	}
}
