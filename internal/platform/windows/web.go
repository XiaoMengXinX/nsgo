//go:build windows

package windows

// Web views, as NSH's native/web.rs: WebView2 composition controllers in
// the window's composition.
//
// Each web view is a WebView2 composition controller ("visual hosting")
// drawing into a portal of the window's composition (compose.go): the
// frame records where the view goes as it draws the tree, the portal is
// clipped, transformed and faded like the view, and what is drawn after it
// goes on a layer above it, so modals, dialogs and later siblings cover
// the page as they would any view. The window gets the input: it finds the
// view under the pointer as for any view, and what falls on the page
// (nothing drawn after it is there) is forwarded as it comes: mouse
// buttons, moves and wheels through SendMouseInput, touch and pen contacts
// through SendPointerInput. The page's cursor comes back through
// CursorChanged. A press on the page gives it the keyboard focus
// (MoveFocus: WebView2 then takes keys and the IME itself, and the focused
// field blurs, as NSH's text_input::blur_all); a press elsewhere, Tab out of the page (MoveFocusRequested)
// and hiding the page give it back to the window. The page is rasterized
// at the window's scale; its bounds are where its view is in window
// pixels, which WebView2 places pop-ups and the IME's candidates from.
//
// WebView2 is asynchronous: the environment (one per thread and profile
// folder, %LOCALAPPDATA%\<app id>\WebView2) and then the controller are
// made on the message loop, and the configuration and commands that come
// before the controller wait for it. Without the runtime a web view draws
// a placeholder, as NSH's does.
//
// The bridge defines window.nsgo.postMessage(data); PostMessage
// dispatches a message event on the page's window. Events follow NSH's:
// EventLoadStart and EventNavigationStateChange when a navigation starts,
// EventLoad and EventNavigationStateChange when it completes, EventError
// with the page's URL when it fails.
//
//   - HTML with a base URL navigates to the base URL and answers that
//     document's request with the HTML (WebResourceRequested): the page's
//     URL and origin are the base URL's, and relative URLs resolve against
//     it. HTML without one loads with NavigateToString.
//   - NoScroll: the wheel goes to the scroll views around the web view,
//     and a style keeps the page's viewport from scrolling while scripts
//     still may.
//   - BackForwardGestures: WebView2's swipe navigation.
//   - Mobile: the DevTools protocol's emulation of a phone (webmobile.go).
//
// The source loads again only when it or the injected scripts change,
// once the document scripts asked for are added.

import (
	"cmp"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/logging"
	"github.com/nsgo-dev/nsgo/internal/platform/menuspeech"
)

var webBridge = driver.WebBridge("function (d) { window.chrome.webview.postMessage(d); }")

// webView is a web view's portal and, once made, its WebView2 objects.
type webView struct {
	// topURL is the URL the top level last started navigating to, whose document request Subresources do not hold.
	topURL string
	w      *window
	v      *view
	portal *portal // nil once closed, or when the window cannot compose

	env        *comObject // ICoreWebView2Environment
	comp       *comObject // ICoreWebView2CompositionController
	controller *comObject // ICoreWebView2Controller
	web        *comObject // ICoreWebView2
	settings   *comObject // ICoreWebView2Settings
	executed   *comHandler
	// spoken answers speakSelection's scripts, and speech is the Start Speaking whose read is pending, 0 for none.
	spoken *comHandler
	speech uint64
	// cookieRequests are the cookie requests running through this view (webcookie.go), by count, each restarting elsewhere if the view closes first, as WebView2 then calls none of their handlers.
	cookieRequests map[uint32]func()

	ready, closed bool
	// failed is set when no web view can be made: a placeholder shows.
	failed bool
	// inPrivate is set when the controller runs in-private (Incognito, or Proxy without a DataStore).
	inPrivate bool
	// proxyErr is non-nil when WebConfig.Proxy is invalid; configure reports OnError instead of connecting directly.
	proxyErr error

	config, applied        driver.WebConfig
	configured, hasApplied bool
	commands               []webCommand // waiting for the controller
	userAgent              string       // WebView2's own
	schemeServing          bool

	// The document scripts: the app's IDs and the one keeping the page
	// from scrolling, the generation of each kind, and how many are still
	// being added, which a navigation waits for.
	scripts               []string
	scrollScript          string
	scriptGen, scrollGen  int
	adding                int
	navigatePending       bool
	ownNavigation         bool // navigate started the app's source, whose NavigationStarting comes next
	ownStarted            uint64
	ownEntries            map[int]*driver.WebSource // CDP entry IDs created by the app
	historySource         *driver.WebSource         // trusted entry selected by a host command
	historyURL            string
	historyKind           int32
	ownSource             driver.WebSource
	starting              string // the URL of the navigation started last, which a failure reports
	started               uint64 // the NavigationId of the navigation started last
	cut                   uint64 // the NavigationId of a navigation the view cut short (StopLoading, or a load that replaced it), whose failure is no error
	aborted               uint64 // the NavigationId of a navigation that ended aborted, whose failure waits for webAbortWait
	lastNavigation        driver.WebNavigation
	loading, navQueued    bool             // full load in progress and queued state snapshot
	source                driver.WebSource // what the pending or last navigation loads: the config's, or Ref.Load's
	html, base            string           // the HTML served at its base URL
	serving               bool
	at                    *placement // where the last frame put it
	bounds                rect       // the controller's, when shown
	shown                 bool
	raster                float32
	cursor                uintptr // the page's HCURSOR
	hovered, focused      bool
	buttons               uint8 // mouse buttons held on the page, by bit
	lastDown              uint32
	lastDownAt            point
	lastButton, downCount int

	// recovery is whether the page loads again after its renderer or browser process exits.
	recovery     driver.WebRecovery
	terminated   bool              // renderer/browser process exited; drop stale callbacks until a new load starts
	needsRemake  bool              // browser process exited and controller must be recreated before reloading/loading
	processGen   uint64            // incremented on process exit, remake and close to drop queued callbacks
	remakeSource *driver.WebSource // source to load after remake when overriding config.Source

	downloads []*webDownload
	dispatch  func(driver.Event) // test override for wv.w.engine.Dispatch
}

type webDownload struct {
	view *webView
	op   *comObject
	item driver.WebDownload
}

var webDownloadSerial atomic.Uint64

// COREWEBVIEW2_WEB_ERROR_STATUS_CONNECTION_ABORTED, Chromium's net::ERR_ABORTED: how WebView2 ends a navigation that was stopped, replaced or turned into a download.
const webErrorConnectionAborted = 9

// webAbortWait is how long an aborted navigation's failure waits for the download or navigation that would explain it; WebView2 raises those within milliseconds.
const webAbortWait = 500 * time.Millisecond

type webCommand struct {
	command driver.WebCommand
	value   string
	data    any
}

// newWeb makes v's portal and starts making its controller for config c, which the controller's creation reads (Incognito, DataStore, Proxy): an environment already made calls back before configure.
func (w *window) newWeb(v *view, c *driver.WebConfig) *webView {
	wv := &webView{w: w, v: v, config: *c}
	w.webs[wv] = true
	folder, args, inPrivate, err := webViewEnvironmentSpec(w.profileFolder(), c)
	if err != nil {
		wv.proxyErr = err
		wv.failed = true
		return wv
	}
	wv.inPrivate = inPrivate
	p, err := w.newPortal()
	if err != nil {
		wv.unavailable()
		return wv
	}
	wv.portal = p
	withWebEnvironment(w, folder, slices.Sorted(maps.Keys(c.SchemeHandlers)), args, wv.environmentReady)
	return wv
}

// storeFolder returns the WebView2 user data folder for dataStore (empty is the default store).
func (w *window) storeFolder(dataStore string) string {
	return webStoreFolder(w.profileFolder(), dataStore)
}

// profileFolder is where w's web views keep their profile.
func (w *window) profileFolder() string {
	base := w.cacheDir
	if base == "" {
		base = filepath.Join(os.TempDir(), "nsgo")
	}
	return filepath.Join(base, "WebView2")
}

// composed reports whether the page is composed: it takes the pointer
// where nothing covers it.
func (wv *webView) composed() bool { return !wv.failed && !wv.closed && wv.portal != nil }

// unavailable shows the placeholder: there is no web view.
func (wv *webView) unavailable() {
	wv.failed = true
	if wv.portal != nil {
		wv.portal.release()
		wv.portal = nil
	}
	wv.w.redrawAll()
}

func (wv *webView) report(e driver.Event) {
	if wv.v.events.Has(e.Kind) {
		e.ID = wv.v.id
		if wv.dispatch != nil {
			wv.dispatch(e)
			return
		}
		wv.w.engine.Dispatch(e)
	}
}

func (wv *webView) environmentReady(env *comObject, err error) {
	if wv.closed {
		return
	}
	if errors.Is(err, errNoWebView2) {
		// Without the runtime the view is the placeholder, as NSH's.
		wv.unavailable()
		return
	}
	if err != nil {
		wv.startFailed(err)
		return
	}
	env3 := env.query(&iidEnvironment3)
	if env3 == nil {
		// The runtime cannot host it in a visual.
		wv.startFailed(errors.New("the WebView2 runtime cannot host a web view in a composition visual"))
		return
	}
	defer env3.release()
	env.addRef()
	wv.env = env
	var h *comHandler
	h = newHandler(&iidCompositionControllerCompleted, func(hr uintptr, result unsafe.Pointer) {
		defer h.release()
		c := (*comObject)(result)
		if wv.closed {
			// The view went away meanwhile.
			if c != nil && !failed(hr) {
				if ctl := c.query(&iidController); ctl != nil {
					ctl.call(controllerClose)
					ctl.release()
				}
			}
			return
		}
		if failed(hr) || c == nil {
			wv.startFailed(hresultError("WebView2 could not make the web view", hr))
			return
		}
		c.addRef()
		wv.controllerReady(c)
	})
	create := func() uintptr {
		if !wv.inPrivate {
			return env3.call(envCreateCompositionController, wv.w.hwnd, h.ptr())
		}
		env10 := env.query(&iidEnvironment10)
		if env10 == nil {
			return eNoInterface
		}
		defer env10.release()
		var options *comObject
		if failed(env10.call(env10CreateControllerOptions, uintptr(unsafe.Pointer(&options)))) || options == nil {
			return eFail
		}
		defer options.release()
		if failed(options.call(controllerOptionsPutIsInPrivateModeEnabled, boolArg(true))) {
			return eFail
		}
		return env10.call(env10CreateCompositionWithOpts, wv.w.hwnd, uintptr(unsafe.Pointer(options)), h.ptr())
	}
	if hr := create(); failed(hr) {
		h.release()
		wv.startFailed(hresultError("WebView2 could not make the web view", hr))
	}
}

// startFailed shows the placeholder for a web view WebView2 could not make, logging why and reporting it to the app as the source's failure, so neither waits for a page that never comes.
func (wv *webView) startFailed(err error) {
	logging.Warnf("nsgo: the web view cannot show its page: %v", err)
	wv.unavailable()
	wv.report(driver.Event{
		Kind:       driver.EventError,
		Text:       err.Error(),
		Data:       &driver.WebFailure{Err: err},
		Navigation: &driver.WebNavigation{URL: wv.config.Source.Src},
	})
}

// controllerReady sets the controller up and applies what waited for it.
func (wv *webView) controllerReady(comp *comObject) {
	wv.comp = comp
	wv.controller = comp.query(&iidController)
	if wv.controller == nil || wv.portal == nil {
		wv.unavailable()
		return
	}
	wv.controller.call(controllerGetCoreWebView2, uintptr(unsafe.Pointer(&wv.web)))
	if wv.web == nil {
		wv.unavailable()
		return
	}
	if failed(comp.call(compPutRootVisualTarget, wv.portal.inner.ptr())) {
		wv.controller.call(controllerClose)
		wv.unavailable()
		return
	}
	if c3 := wv.controller.query(&iidController3); c3 != nil {
		// The window's scale, not the monitor's: the window decides.
		c3.call(controllerPutShouldDetectMonitorScaleChanges, 0)
		c3.release()
	}
	wv.controller.call(controllerPutIsVisible, 0)
	wv.web.call(webGetSettings, uintptr(unsafe.Pointer(&wv.settings)))
	if wv.settings != nil {
		wv.settings.call(settingsPutIsStatusBarEnabled, 0)
		wv.userAgent = wv.settings.getString(settingsGetUserAgent)
	}
	if !wv.listenWindowRequests() {
		wv.controller.call(controllerClose)
		wv.unavailable()
		return
	}
	wv.addScript(webBridge, func(string) bool { return true })
	wv.listen()
	wv.listenDownloads()
	wv.serveSchemes()
	// After serveSchemes, so a refusal is the last response put on a request for a scheme the app serves.
	wv.restrictSubresources()
	wv.listenInput()
	wv.executed = newHandler(&iidExecuteScriptCompleted, nil)
	wv.spoken = newHandler(&iidExecuteScriptCompleted, wv.selectionRead)
	wv.ready = true
	wv.paintBackground()
	wv.shown = false
	wv.place()
	if wv.configured {
		wv.apply()
	}
	commands := wv.commands
	wv.commands = nil
	for _, c := range commands {
		wv.command(c.command, c.value, c.data)
	}
	// The root visual target shows once the composition commits: the
	// next frame does.
	wv.w.redrawAll()
	if !wv.inPrivate {
		wv.w.closeCookieViewWhenUnneeded(wv.config.DataStore)
	}
}

func (wv *webView) listenDownloads() {
	web := wv.web
	web4 := web.query(&iidWeb4)
	if web4 == nil {
		return
	}
	web4.subscribe(webAddDownloadStarting, newHandler(&iidDownloadStarting, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.web == web {
			wv.downloadStarted((*comObject)(args))
		}
	}))
	web4.release()
}

func (wv *webView) downloadStarted(args *comObject) {
	if args == nil {
		return
	}
	if wv.closed || wv.terminated {
		args.call(downloadArgsPutCancel, 1)
		return
	}
	wv.aborted = 0 // the navigation that ended aborted became this download
	if wv.config.DownloadDir == "" {
		args.call(downloadArgsPutCancel, 1)
		return
	}
	var op *comObject
	if failed(args.call(downloadArgsGetOperation, uintptr(unsafe.Pointer(&op)))) || op == nil {
		args.call(downloadArgsPutCancel, 1)
		return
	}
	name := "download"
	if defaultPath := args.getString(downloadArgsGetResultPath); defaultPath != "" {
		name = webDownloadFilename(defaultPath)
	}
	id := strconv.FormatInt(time.Now().UnixMilli(), 36) + "-" +
		strconv.FormatUint(webDownloadSerial.Add(1), 36)
	dir := filepath.Join(wv.config.DownloadDir, id)
	path := filepath.Join(dir, name)
	dl := &webDownload{view: wv, op: op, item: driver.WebDownload{State: driver.WebDownloadStarted,
		ID: id, URL: op.getString(downloadGetURI), Filename: name, Path: path}}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		args.call(downloadArgsPutCancel, 1)
		dl.item.State, dl.item.Message = driver.WebDownloadFailed, err.Error()
		wv.reportDownload(dl)
		op.release()
		return
	}
	if hr := args.call(downloadArgsPutResultPath, uintptr(unsafe.Pointer(wide(path)))); failed(hr) {
		args.call(downloadArgsPutCancel, 1)
		dl.item.State, dl.item.Message = driver.WebDownloadFailed, hresultError("WebView2 could not set the download destination", hr).Error()
		wv.reportDownload(dl)
		op.release()
		return
	}
	if hr := args.call(downloadArgsPutHandled, 1); failed(hr) {
		args.call(downloadArgsPutCancel, 1)
		dl.item.State, dl.item.Message = driver.WebDownloadFailed, hresultError("WebView2 could not handle the download", hr).Error()
		wv.reportDownload(dl)
		op.release()
		return
	}
	wv.downloads = append(wv.downloads, dl)
	wv.reportDownload(dl)
	op.subscribe(downloadAddStateChanged, newHandler(&iidDownloadStateChanged, func(uintptr, unsafe.Pointer) {
		wv.downloadStateChanged(dl)
	}))
}

// reportDownload reports dl as it is now. The engine reads the event after the backend has gone on, so it gets a copy rather than the item later state changes overwrite.
func (wv *webView) reportDownload(dl *webDownload) {
	item := dl.item
	wv.report(driver.Event{Kind: driver.EventDownload, Data: &item})
}

func (wv *webView) downloadStateChanged(dl *webDownload) {
	if wv.closed || dl == nil || dl.op == nil {
		return
	}
	var state int32
	if failed(dl.op.call(downloadGetState, uintptr(unsafe.Pointer(&state)))) {
		return
	}
	switch state {
	case 2: // COREWEBVIEW2_DOWNLOAD_STATE_COMPLETED
		dl.item.State = driver.WebDownloadFinished
		var bytes int64
		if !failed(dl.op.call(downloadGetBytes, uintptr(unsafe.Pointer(&bytes)))) {
			dl.item.Bytes = bytes
		} else if info, err := os.Stat(dl.item.Path); err == nil {
			dl.item.Bytes = info.Size()
		}
	case 1: // COREWEBVIEW2_DOWNLOAD_STATE_INTERRUPTED
		dl.item.State = driver.WebDownloadFailed
		dl.item.Message = "The download was interrupted."
		var reason int32
		if !failed(dl.op.call(downloadGetInterrupt, uintptr(unsafe.Pointer(&reason)))) {
			dl.item.Message += " Reason " + strconv.FormatInt(int64(reason), 10) + "."
		}
	default:
		return
	}
	wv.reportDownload(dl)
	dl.op.release()
	dl.op = nil
	for i, active := range wv.downloads {
		if active == dl {
			wv.downloads = append(wv.downloads[:i], wv.downloads[i+1:]...)
			break
		}
	}
}

func webDownloadFilename(path string) string {
	name := filepath.Base(path)
	if name == "." || name == ".." || name == string(filepath.Separator) || name == "" {
		return "download"
	}
	return name
}

// listen reports the page's navigations and messages.
func (wv *webView) listen() {
	web := wv.web
	web.subscribe(webAddNavigationStarting, newHandler(&iidNavigationStarting, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.web != web {
			return
		}
		a := (*comObject)(args)
		nav := wv.navigation(true)
		nav.URL = a.getString(navigationStartingGetUri)
		wv.topURL = nav.URL
		// A restricted view's page goes only where its config allows; NavigationStarting is the top level's.
		allowed := wv.config.Navigable
		own := wv.ownNavigation
		source := wv.source
		if saved := wv.historySource; !own && saved != nil && (nav.URL == wv.historyURL || saved.HTML != "" && saved.BaseURL == "" && (nav.URL == "about:blank" || strings.HasPrefix(nav.URL, "data:"))) {
			if a3 := a.query(&iidNavigationStartingArgs3); a3 != nil {
				var kind int32
				hr := a3.call(navigationStartingGetKind, uintptr(unsafe.Pointer(&kind)))
				a3.release()
				own = !failed(hr) && kind == wv.historyKind
				if own {
					source = *saved
				}
			}
		}
		wv.historySource = nil
		if own {
			allowed = wv.config.SourceNavigable
		}
		wv.ownNavigation = false
		if !allowed(nav.URL) {
			a.call(navigationStartingPutCancel, 1)
			wv.report(driver.Event{Kind: driver.EventError, Text: driver.RefusedNavigation(nav.URL), Navigation: &nav})
			return
		}
		var id uint64
		a.call(navigationStartingGetNavigationId, uintptr(unsafe.Pointer(&id)))
		wv.terminated = false
		wv.starting, wv.started, wv.aborted = nav.URL, id, 0
		// A selection read before the navigation is of a page going away.
		wv.speech = 0
		wv.loading = true
		if own {
			wv.ownStarted = id
			wv.ownSource = source
		} else {
			wv.ownStarted = 0
		}
		wv.navigated(nav, driver.EventLoadStart, driver.EventNavigationStateChange)
	}))
	web.subscribe(webAddNavigationCompleted, newHandler(&iidNavigationCompleted, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.terminated || wv.web != web {
			return
		}
		a := (*comObject)(args)
		var status int32
		var id uint64
		a.call(navigationGetWebErrorStatus, uintptr(unsafe.Pointer(&status)))
		a.call(navigationGetNavigationId, uintptr(unsafe.Pointer(&id)))
		if id != wv.started {
			return
		}
		if a.getBool(navigationGetIsSuccess) {
			if id == wv.ownStarted {
				source, nav := wv.ownSource, wv.navigation(false)
				wv.readHistory(true, func(history *webHistorySnapshot) {
					if wv.closed || wv.terminated || wv.web != web || wv.started != id {
						return
					}
					if history != nil && history.CurrentIndex >= 0 && history.CurrentIndex < len(history.Entries) {
						if wv.ownEntries == nil {
							wv.ownEntries = make(map[int]*driver.WebSource)
						}
						wv.ownEntries[history.Entries[history.CurrentIndex].ID] = &source
					}
					wv.finishNavigation(nav)
				})
				return
			}
			wv.finishNavigation(wv.navigation(false))
			return
		}
		wv.loading = false
		if why := webError(status); why != "" && id != wv.cut {
			// The view still shows the page before the one that failed, which never committed.
			nav := wv.navigation(false)
			nav.URL = cmp.Or(wv.starting, nav.URL)
			e := driver.Event{Kind: driver.EventError, Text: why,
				Data: &driver.WebFailure{Domain: "COREWEBVIEW2_WEB_ERROR_STATUS", Code: int(status)}, Navigation: &nav}
			if status != webErrorConnectionAborted {
				wv.report(e)
				return
			}
			// WebView2 ends a navigation that turned into a download, or that the page replaced with another, as aborted too, and only then raises DownloadStarting or the next NavigationStarting: the failure waits for them, which drop it.
			wv.aborted = id
			gen := wv.processGen
			time.AfterFunc(webAbortWait, func() {
				wv.w.post(func() {
					if !wv.closed && !wv.terminated && wv.processGen == gen && wv.aborted == id {
						wv.aborted = 0
						wv.report(e)
					}
				})
			})
		}
	}))
	web.subscribe(webAddSourceChanged, newHandler(&iidSourceChanged, func(_ uintptr, args unsafe.Pointer) {
		if !wv.closed && !wv.terminated && wv.web == web && !(*comObject)(args).getBool(sourceChangedGetIsNewDocument) {
			wv.navigationChanged()
		}
	}))
	web.subscribe(webAddProcessFailed, newHandler(&iidProcessFailed, func(_ uintptr, args unsafe.Pointer) {
		if !wv.closed && wv.web == web {
			wv.processFailed((*comObject)(args))
		}
	}))
	changed := func(_ uintptr, _ unsafe.Pointer) {
		if !wv.closed && !wv.terminated && wv.web == web {
			wv.navigationChanged()
		}
	}
	web.subscribe(webAddHistoryChanged, newHandler(&iidHistoryChanged, changed))
	web.subscribe(webAddDocumentTitleChanged, newHandler(&iidDocumentTitleChanged, changed))
	// getUserMedia: what the config's Media grants, without WebView2's
	// own prompt; other permissions keep WebView2's handling.
	web.subscribe(webAddPermissionRequested, newHandler(&iidPermissionRequested, func(_ uintptr, args unsafe.Pointer) {
		a := (*comObject)(args)
		var kind int32
		if wv.closed || wv.web != web || failed(a.call(permissionGetKind, uintptr(unsafe.Pointer(&kind)))) {
			return
		}
		var media driver.WebMedia
		switch kind {
		case permissionMicrophone:
			media = driver.WebMicrophone
		case permissionCamera:
			media = driver.WebCamera
		default:
			return
		}
		state := uintptr(permissionDeny)
		if wv.config.Media.Allows(media) {
			state = permissionAllow
		}
		// WebView2 would keep the answer for the origin in the profile,
		// which every view of the app shares, whatever their Media.
		if a3 := a.query(&iidPermissionArgs3); a3 != nil {
			a3.call(permissionPutSavesInProfile, 0)
			a3.release()
		}
		a.call(permissionPutState, state)
	}))
	web.subscribe(webAddWebMessageReceived, newHandler(&iidWebMessageReceived, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.terminated || wv.web != web || !wv.v.events.Has(driver.EventMessage) {
			return
		}
		// A message that is not a string comes as JSON.
		a := (*comObject)(args)
		var p *uint16
		data := ""
		if failed(a.call(messageTryGetString, uintptr(unsafe.Pointer(&p)))) {
			data = a.getString(messageGetJSON)
		} else {
			data = takeString(p)
		}
		// CoreWebView2's WebMessageReceived is the top document's alone; its frames' come through CoreWebView2Frame, which the host does not follow.
		page := a.getString(messageGetSource)
		// NavigateToString's page may have a data: URL. Chromium refuses a page's own navigations of the top frame to data: URLs (BlockedSchemeNavigationThrottle), so a data: page of HTML without a base URL is that page, which other platforms show at about:blank.
		if src := wv.applied.Source; src.HTML != "" && src.BaseURL == "" && strings.HasPrefix(page, "data:") {
			page = "about:blank"
		}
		wv.report(driver.Event{Kind: driver.EventMessage, Text: data, Origin: driver.WebOrigin(page), URL: page, MainFrame: true})
	}))
}

// listenInput follows the page's cursor and keyboard focus.
func (wv *webView) listenInput() {
	comp, controller := wv.comp, wv.controller
	comp.subscribe(compAddCursorChanged, newHandler(&iidCursorChanged, func(uintptr, unsafe.Pointer) {
		if wv.closed || wv.comp != comp {
			return
		}
		var cursor uintptr
		if !failed(comp.call(compGetCursor, uintptr(unsafe.Pointer(&cursor)))) {
			wv.cursor = cursor
			if wv.hovered && cursor != 0 {
				// The window asks for the cursor only when the mouse moves:
				// show the page's now.
				setCursor.Call(cursor)
			}
		}
	}))
	controller.subscribe(controllerAddGotFocus, newHandler(&iidFocusChanged, func(uintptr, unsafe.Pointer) {
		// The page has the keyboard: the window's fields give it up.
		if !wv.closed && wv.controller == controller {
			wv.w.blurAll()
			wv.setFocused(true)
		}
	}))
	controller.subscribe(controllerAddLostFocus, newHandler(&iidFocusChanged, func(uintptr, unsafe.Pointer) {
		if wv.controller == controller {
			wv.setFocused(false)
		}
	}))
	controller.subscribe(controllerAddMoveFocusRequested, newHandler(&iidMoveFocusRequested, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.controller != controller {
			return
		}
		wv.focusWindow()
		(*comObject)(args).call(moveFocusPutHandled, 1)
	}))
	// WebView2 takes the keys in its own windows, which the window's message loop never sees. Its accelerator event, raised before the page gets a key with Control or Alt held or one that types no character, lets the keymap and the application menu take those as they take the window's own keys, by the page's focus.
	controller.subscribe(controllerAddAcceleratorKeyPressed, newHandler(&iidAcceleratorKeyPressed, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.controller != controller || args == nil {
			return
		}
		a := (*comObject)(args)
		var kind, key uint32
		var lParam int32
		if failed(a.call(acceleratorArgsGetKeyEventKind, uintptr(unsafe.Pointer(&kind)))) ||
			failed(a.call(acceleratorArgsGetVirtualKey, uintptr(unsafe.Pointer(&key)))) ||
			failed(a.call(acceleratorArgsGetLParam, uintptr(unsafe.Pointer(&lParam)))) {
			return
		}
		if wv.acceleratorKey(kind, key, lParam) {
			a.call(acceleratorArgsPutHandled, 1)
		}
	}))
}

// acceleratorKey matches a key coming down in the page (keyEventKindKeyDown or keyEventKindSystemKeyDown) against the shortcuts as the message loop matches the window's, and reports whether one took it. A key none takes goes on to the page and WebView2's own accelerators.
func (wv *webView) acceleratorKey(kind, key uint32, lParam int32) bool {
	if wv.closed || kind != keyEventKindKeyDown && kind != keyEventKindSystemKeyDown {
		return false
	}
	return wv.w.shortcut(uintptr(key), uintptr(uint32(lParam)))
}

// navigation returns the page's state.
func (wv *webView) navigation(loading bool) driver.WebNavigation {
	return driver.WebNavigation{
		URL:          wv.web.getString(webGetSource),
		Title:        wv.web.getString(webGetDocumentTitle),
		Loading:      loading,
		CanGoBack:    wv.web.getBool(webGetCanGoBack),
		CanGoForward: wv.web.getBool(webGetCanGoForward),
	}
}

// finishNavigation reports the load's final snapshot, then picks up any
// changed state that arrived while the app-owned history entry was read.
func (wv *webView) finishNavigation(nav driver.WebNavigation) {
	wv.loading = false
	wv.recovery.Loaded()
	wv.navigated(nav, driver.EventLoad, driver.EventNavigationStateChange)
	wv.navigationChanged()
}

// processFailed answers WebView2's ProcessFailed: when the page's renderer or the browser process exited, it reports driver.WebProcessGoneEvent and reloads the page, or makes the web view anew once the browser process took it with it (webProcessFailure).
func (wv *webView) processFailed(args *comObject) {
	if args == nil {
		return
	}
	var kind int32
	args.call(processFailedGetKind, uintptr(unsafe.Pointer(&kind)))
	reason, exitCode, description := int32(-1), int32(0), ""
	if a2 := args.query(&iidProcessFailedArgs2); a2 != nil {
		a2.call(processFailedGetReason, uintptr(unsafe.Pointer(&reason)))
		a2.call(processFailedGetExitCode, uintptr(unsafe.Pointer(&exitCode)))
		description = a2.getString(processFailedGetDescription)
		a2.release()
	}
	action, why := webProcessFailure(kind, reason, exitCode, description)
	if action == webProcessKeep {
		return
	}
	wv.terminated = true
	wv.processGen++
	wv.loading = false
	wv.cut = wv.started
	wv.aborted = 0
	wv.speech = 0
	wv.ownNavigation = false
	wv.historySource = nil
	if action == webProcessRemake {
		wv.needsRemake = true
	}
	url := wv.lastNavigation.URL
	if action == webProcessReload && wv.web != nil {
		url = cmp.Or(wv.web.getString(webGetSource), url)
	}
	url = cmp.Or(url, wv.starting, wv.source.Src, wv.source.BaseURL)
	wv.report(driver.WebProcessGoneEvent(url, webProcessFailedDomain, int(kind), why))
	if wv.closed {
		return
	}
	web := wv.web
	gen := wv.processGen
	if !wv.recovery.Gone() {
		// Stop any in-flight reload navigation in the browser process so the
		// loop-guarded page does not finish loading in the background.
		if action == webProcessReload && web != nil {
			wv.w.post(func() {
				if !wv.closed && wv.web == web && wv.processGen == gen && wv.terminated {
					web.call(webStop)
				}
			})
		}
		return
	}
	// After the handler returns, as remake releases the web view raising it.
	wv.w.post(func() {
		if wv.closed || wv.web != web || wv.processGen != gen {
			return
		}
		switch action {
		case webProcessReload:
			wv.reload()
		case webProcessRemake:
			src := wv.source
			wv.remake(&src)
		}
	})
}

// reload reloads the current page, remaking the WebView2 controller if its
// browser process exited, or falling back to navigate when no page has
// committed yet.
func (wv *webView) reload() {
	if wv.needsRemake {
		src := wv.source
		wv.remake(&src)
		return
	}
	if wv.web == nil {
		return
	}
	if wv.lastNavigation.URL == "" {
		wv.navigate()
		return
	}
	wv.historyCommand(driver.WebReload)
}

// remake makes the web view anew in a new environment, as the browser process that held its controller exited, and loads overrideSource (or the configured source when nil) again: the page's history went with the process.
func (wv *webView) remake(overrideSource *driver.WebSource) {
	wv.needsRemake = false
	wv.processGen++
	if overrideSource != nil && *overrideSource != (driver.WebSource{}) {
		src := *overrideSource
		wv.remakeSource = &src
	} else {
		wv.remakeSource = nil
	}
	folder, args, inPrivate, err := webViewEnvironmentSpec(wv.w.profileFolder(), &wv.config)
	if err != nil {
		wv.startFailed(err)
		return
	}
	if wv.focused {
		wv.focusWindow()
	}
	for _, dl := range wv.downloads {
		if dl.op != nil {
			dl.op.release()
			dl.op = nil
		}
	}
	wv.downloads = nil
	forgetWebEnvironment(folder, wv.env)
	if wv.controller != nil {
		wv.controller.call(controllerClose)
	}
	releaseAll(&wv.settings, &wv.web, &wv.controller, &wv.comp, &wv.env)
	for _, h := range []**comHandler{&wv.executed, &wv.spoken} {
		if *h != nil {
			(*h).release()
			*h = nil
		}
	}
	wv.ready, wv.hasApplied, wv.applied = false, false, driver.WebConfig{}
	wv.scripts, wv.scrollScript, wv.adding, wv.navigatePending = nil, "", 0, false
	wv.serving, wv.schemeServing, wv.html, wv.base = false, false, "", ""
	wv.ownNavigation, wv.ownEntries, wv.historySource = false, nil, nil
	wv.started, wv.ownStarted, wv.cut, wv.aborted, wv.loading, wv.speech = 0, 0, 0, 0, false, 0
	wv.shown, wv.raster, wv.inPrivate = false, 0, inPrivate
	withWebEnvironment(wv.w, folder, slices.Sorted(maps.Keys(wv.config.SchemeHandlers)), args, wv.environmentReady)
	startWebEnvironments()
	requests := wv.cookieRequests
	wv.cookieRequests = nil
	for _, restart := range requests {
		restart()
	}
}

// navigationChanged coalesces WebView2's property notifications. A full
// load reports its start and finish from the navigation handlers.
func (wv *webView) navigationChanged() {
	if wv.closed || wv.terminated || wv.loading || wv.web == nil || wv.navQueued || !wv.v.events.Has(driver.EventNavigationStateChange) {
		return
	}
	wv.navQueued = true
	gen := wv.processGen
	wv.w.post(func() {
		wv.navQueued = false
		if wv.closed || wv.terminated || wv.processGen != gen || wv.loading || wv.web == nil {
			return
		}
		nav := wv.navigation(false)
		if nav != wv.lastNavigation {
			wv.navigated(nav, driver.EventNavigationStateChange)
		}
	})
}

// navigated reports nav as kinds.
func (wv *webView) navigated(nav driver.WebNavigation, kinds ...driver.EventKind) {
	for _, k := range kinds {
		if k == driver.EventNavigationStateChange {
			wv.lastNavigation = nav
		}
		n := nav
		wv.report(driver.Event{Kind: k, Navigation: &n})
	}
}

// webError is what a failed navigation's COREWEBVIEW2_WEB_ERROR_STATUS
// reports, "" for one that was replaced or cancelled.
func webError(status int32) string {
	switch status {
	case 1:
		return "The certificate's common name does not match the host."
	case 2:
		return "The certificate has expired."
	case 3:
		return "The client certificate contains errors."
	case 4:
		return "The certificate has been revoked."
	case 5:
		return "The certificate is invalid."
	case 6:
		return "The server is unreachable."
	case 7:
		return "The connection timed out."
	case 8:
		return "The server returned an invalid response."
	case 9:
		return "The connection was aborted."
	case 10:
		return "The connection was reset."
	case 11:
		return "The internet connection was lost."
	case 12:
		return "Cannot connect to the server."
	case 13:
		return "The host name could not be resolved."
	case 14:
		return ""
	case 15:
		return "A redirect failed."
	case 17:
		return "Authentication is required."
	case 18:
		return "Proxy authentication is required."
	}
	return "The page could not be loaded."
}

// configure takes c, applying it once the controller exists.
func (wv *webView) configure(c *driver.WebConfig) {
	wv.config, wv.configured = *c, true
	if wv.proxyErr != nil {
		wv.report(driver.Event{
			Kind:       driver.EventError,
			Text:       wv.proxyErr.Error(),
			Data:       &driver.WebFailure{Err: wv.proxyErr},
			Navigation: &driver.WebNavigation{URL: c.Source.Src},
		})
		return
	}
	if wv.needsRemake {
		if !wv.hasApplied || c.Source != wv.applied.Source ||
			c.InjectedJavaScript != wv.applied.InjectedJavaScript ||
			c.InjectedJavaScriptBeforeContent != wv.applied.InjectedJavaScriptBeforeContent ||
			c.Mobile != wv.applied.Mobile || !maps.Equal(c.Headers, wv.applied.Headers) {
			wv.recovery.Loaded()
			wv.remake(nil)
		}
		wv.w.redrawAll()
		return
	}
	if wv.ready {
		wv.serveSchemes()
		wv.paintBackground()
		wv.apply()
	}
	wv.w.redrawAll()
}

// apply sets the configuration, loading the source again when it or the
// injected scripts changed.
func (wv *webView) apply() {
	c, old, first := wv.config, wv.applied, !wv.hasApplied
	wv.applied, wv.hasApplied = c, true
	if s := wv.settings; s != nil {
		s.call(settingsPutIsScriptEnabled, boolArg(!c.NoJavaScript))
		ua := c.UserAgent
		if ua == "" && c.Mobile {
			ua = mobileUserAgent(wv.userAgent)
		}
		if ua == "" {
			ua = wv.userAgent
		}
		ua = driver.WebUserAgent(ua, c.UserAgentSuffix)
		if s2 := s.query(&iidSettings2); s2 != nil {
			s2.call(settingsPutUserAgent, uintptr(unsafe.Pointer(wide(ua))))
			s2.release()
		}
		if s6 := s.query(&iidSettings6); s6 != nil {
			s6.call(settingsPutIsSwipeNavigationEnabled, boolArg(c.BackForwardGestures))
			s6.release()
		}
		if s5 := s.query(&iidSettings5); s5 != nil {
			s5.call(settingsPutIsPinchZoomEnabled, boolArg(c.PinchZoom))
			s5.release()
		}
		// A precision touchpad's pinch reaches a window as Ctrl with the wheel, which WebView2 zooms by unless its zoom control is off.
		s.call(settingsPutIsZoomControlEnabled, boolArg(c.PinchZoom))
	}
	if c.Muted != old.Muted {
		if web8 := wv.web.query(&iidWeb8); web8 != nil {
			web8.call(web8PutIsMuted, boolArg(c.Muted))
			web8.release()
		}
	}
	scripts := first || c.InjectedJavaScript != old.InjectedJavaScript ||
		c.InjectedJavaScriptBeforeContent != old.InjectedJavaScriptBeforeContent || c.Mobile != old.Mobile
	if c.Mobile || !first && old.Mobile {
		wv.emulatePhone(c)
	}
	if scripts {
		for _, id := range wv.scripts {
			wv.web.call(webRemoveScriptOnDocumentCreated, uintptr(unsafe.Pointer(wide(id))))
		}
		wv.scripts = nil
		wv.scriptGen++
		gen := wv.scriptGen
		keep := func(id string) bool {
			if gen != wv.scriptGen {
				return false
			}
			wv.scripts = append(wv.scripts, id)
			return true
		}
		if c.Mobile {
			wv.addScript(driver.WebMobileScript("", false), keep)
		}
		if js := c.InjectedJavaScriptBeforeContent; js != "" {
			wv.addScript(beforeContent(js), keep)
		}
		if js := c.InjectedJavaScript; js != "" {
			wv.addScript(afterContent(js), keep)
		}
	}
	if first && c.NoScroll || !first && c.NoScroll != old.NoScroll {
		wv.setScrolls(!c.NoScroll)
	}
	if scripts || c.Source != old.Source || !maps.Equal(c.Headers, old.Headers) {
		if !first {
			wv.recovery.Loaded()
		}
		if wv.remakeSource != nil {
			wv.source = *wv.remakeSource
			wv.remakeSource = nil
		} else {
			wv.source = c.Source
		}
		wv.navigatePending = true
		wv.navigateIfReady()
	}
}

// addScript adds js to run as each document is created; keep receives its
// ID once it is added and reports whether it stays.
func (wv *webView) addScript(js string, keep func(id string) bool) {
	web := wv.web
	wv.adding++
	var h *comHandler
	h = newHandler(&iidAddScriptCompleted, func(hr uintptr, id unsafe.Pointer) {
		defer h.release()
		if wv.closed || wv.web != web {
			return
		}
		wv.adding--
		if !failed(hr) && id != nil {
			if added := wideString((*uint16)(id)); !keep(added) {
				web.call(webRemoveScriptOnDocumentCreated, uintptr(unsafe.Pointer(wide(added))))
			}
		}
		wv.navigateIfReady()
	})
	if failed(web.call(webAddScriptOnDocumentCreated, uintptr(unsafe.Pointer(wide(js))), h.ptr())) {
		h.release()
		wv.adding--
	}
}

// navigateIfReady loads the source asked for once the document scripts
// are added: a script is only sure to run on navigations after it is.
func (wv *webView) navigateIfReady() {
	if wv.adding == 0 && wv.navigatePending {
		wv.navigatePending = false
		wv.navigate()
	}
}

// beforeContent is InjectedJavaScriptBeforeContent's script: in the main
// frame, before the page's own scripts (document scripts run in every
// frame).
func beforeContent(js string) string { return "if (window === window.top) {\n" + js + "\n}" }

// afterContent is InjectedJavaScript's script: in the main frame, once the
// document is parsed.
func afterContent(js string) string {
	return "if (window === window.top) { (function () { var run = function () {\n" + js + "\n}; " +
		"if (document.readyState === 'loading') { document.addEventListener('DOMContentLoaded', run, { once: true }); } " +
		"else { run(); } })(); }"
}

// scrollStyle is the script that lets the page's viewport scroll, or
// keeps it from scrolling with a style on its root element; scripts still
// scroll it.
func scrollStyle(enabled bool) string {
	on := "false"
	if enabled {
		on = "true"
	}
	return "(function () { var on = " + on + "; var id = 'nsgo-no-scroll'; " +
		"function apply() { var s = document.getElementById(id); " +
		"if (on) { if (s) s.remove(); return; } " +
		"if (!s && document.documentElement) { s = document.createElement('style'); s.id = id; " +
		"s.textContent = 'html { overflow: hidden !important; }'; document.documentElement.appendChild(s); } } " +
		"if (document.documentElement) apply(); else document.addEventListener('readystatechange', apply, { once: true }); })();"
}

// setScrolls lets the page's viewport scroll, or not: the style goes in
// the page now and in every page loaded later.
func (wv *webView) setScrolls(enabled bool) {
	if wv.scrollScript != "" {
		wv.web.call(webRemoveScriptOnDocumentCreated, uintptr(unsafe.Pointer(wide(wv.scrollScript))))
		wv.scrollScript = ""
	}
	wv.scrollGen++
	if !enabled {
		gen := wv.scrollGen
		wv.addScript(scrollStyle(false), func(id string) bool {
			if gen != wv.scrollGen {
				return false
			}
			wv.scrollScript = id
			return true
		})
	}
	wv.execute(scrollStyle(enabled))
}

func (wv *webView) navigate() {
	// The navigation this one replaces may still be loading.
	wv.cut = wv.started
	src := wv.source
	wv.ownNavigation = true
	wv.html, wv.base = "", ""
	var hr uintptr
	switch {
	case src.HTML != "" && src.BaseURL != "":
		wv.html, wv.base = src.HTML, src.BaseURL
		wv.serveHTML()
		hr = wv.web.call(webNavigate, uintptr(unsafe.Pointer(wide(src.BaseURL))))
	case src.HTML != "":
		hr = wv.web.call(webNavigateToString, uintptr(unsafe.Pointer(wide(src.HTML))))
	case src.Src != "":
		hr = wv.navigateURL(webURL(src.Src))
	default:
		hr = wv.web.call(webNavigate, uintptr(unsafe.Pointer(wide("about:blank"))))
	}
	if failed(hr) {
		wv.ownNavigation = false
		url := src.BaseURL
		if src.HTML == "" {
			url = src.Src
		}
		wv.report(driver.Event{Kind: driver.EventError, Text: hresultError("the page could not be loaded", hr).Error(),
			Data:       &driver.WebFailure{Domain: "HRESULT", Code: int(hr)},
			Navigation: &driver.WebNavigation{URL: url}})
	}
}

// navigateURL loads uri, sending the config's headers with this request only (NavigateWithWebResourceRequest), as the other backends do: the page's own requests and later navigations go without them.
func (wv *webView) navigateURL(uri string) uintptr {
	headers := webRequestHeaders(wv.config.Headers)
	if headers == "" {
		return wv.web.call(webNavigate, uintptr(unsafe.Pointer(wide(uri))))
	}
	env2 := wv.env.query(&iidEnvironment2)
	web2 := wv.web.query(&iidWeb2)
	defer env2.release()
	defer web2.release()
	if env2 == nil || web2 == nil {
		// A runtime too old for it loads the URL without the headers.
		return wv.web.call(webNavigate, uintptr(unsafe.Pointer(wide(uri))))
	}
	var request *comObject
	if hr := env2.call(env2CreateWebResourceRequest, uintptr(unsafe.Pointer(wide(uri))), uintptr(unsafe.Pointer(wide("GET"))),
		0, uintptr(unsafe.Pointer(wide(headers))), uintptr(unsafe.Pointer(&request))); failed(hr) {
		return hr
	} else if request == nil {
		return eFail
	}
	defer request.release()
	return web2.call(web2NavigateWithWebResourceRequest, request.ptr())
}

// webRequestHeaders is headers as WebView2's CRLF-separated header lines, in name order, without the fields whose name or value would break a line or a field.
func webRequestHeaders(headers map[string]string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		value := headers[name]
		if name == "" || strings.ContainsAny(name, "\r\n:") || strings.ContainsAny(value, "\r\n") {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(name + ": " + value)
	}
	return b.String()
}

// webURL is s as WebView2 navigates to it: an absolute path as a file
// URL.
func webURL(s string) string {
	if filepath.IsAbs(s) {
		return "file:///" + filepath.ToSlash(s)
	}
	return s
}

// serveHTML answers the request of the document at the base URL with the
// app's HTML.
func (wv *webView) serveHTML() {
	if wv.serving {
		return
	}
	wv.serving = true
	web := wv.web
	web.call(webAddWebResourceRequestedFilter, uintptr(unsafe.Pointer(wide("*"))), webResourceContextDocument)
	web.subscribe(webAddWebResourceRequested, newHandler(&iidWebResourceRequested, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.web != web || wv.html == "" || wv.env == nil {
			return
		}
		a := (*comObject)(args)
		var request *comObject
		if failed(a.call(resourceArgsGetRequest, uintptr(unsafe.Pointer(&request)))) || request == nil {
			return
		}
		uri := request.getString(requestGetUri)
		request.release()
		if !sameDocument(uri, wv.base) {
			return
		}
		wv.respondResource(a, &driver.WebSchemeResponse{Body: []byte(wv.html), Headers: map[string]string{"Content-Type": "text/html; charset=utf-8"}}, "")
	}))
}

// serveSchemes answers requests for the app-owned schemes of this view. WebView2 raises WebResourceRequested for a custom scheme, and navigates to it, only when its environment registered the scheme (startWebEnvironment).
func (wv *webView) serveSchemes() {
	if wv.schemeServing || len(wv.config.SchemeHandlers) == 0 || wv.web == nil {
		return
	}
	wv.schemeServing = true
	web := wv.web
	for name := range wv.config.SchemeHandlers {
		web.call(webAddWebResourceRequestedFilter, uintptr(unsafe.Pointer(wide(name+":*"))), webResourceContextAll)
	}
	web.subscribe(webAddWebResourceRequested, newHandler(&iidWebResourceRequested, func(_ uintptr, args unsafe.Pointer) {
		if wv.closed || wv.web != web || wv.env == nil {
			return
		}
		a := (*comObject)(args)
		var request *comObject
		if failed(a.call(resourceArgsGetRequest, uintptr(unsafe.Pointer(&request)))) || request == nil {
			return
		}
		uri := request.getString(requestGetUri)
		method := request.getString(requestGetMethod)
		request.release()
		u, err := url.Parse(uri)
		if err != nil {
			return
		}
		handler := wv.config.SchemeHandlers[strings.ToLower(u.Scheme)]
		if handler == nil {
			return
		}
		wv.respondResource(a, handler(&driver.WebSchemeRequest{URL: uri, Method: method}), u.Path)
	}))
}

// respondResource answers a resource request with response, a nil one as
// 404, an empty body; its status, headers and body are the page's fetch's.
func (wv *webView) respondResource(args *comObject, response *driver.WebSchemeResponse, path string) {
	var body []byte
	status := int64(404)
	if response != nil {
		status = int64(response.Status)
		if status == 0 {
			status = 200
		}
		body = response.Body
	}
	var data unsafe.Pointer
	if len(body) > 0 {
		data = unsafe.Pointer(&body[0])
	}
	stream, _, _ := shCreateMemStream.Call(uintptr(data), uintptr(len(body)))
	if stream == 0 {
		return
	}
	s := *(**comObject)(unsafe.Pointer(&stream))
	defer s.release()
	text := webReasonPhrase(status)
	headers := map[string]string{}
	if response != nil {
		maps.Copy(headers, response.Headers)
	}
	contentType := response.Header("Content-Type")
	if contentType == "" {
		contentType = webMIME(path, body)
	}
	// The Content-Type the headers name wins, whatever its case.
	for name := range headers {
		if strings.EqualFold(name, "Content-Type") && name != "Content-Type" {
			delete(headers, name)
		}
	}
	headers["Content-Type"] = contentType
	var resource *comObject
	if failed(wv.env.call(envCreateWebResourceResponse, s.ptr(), uintptr(status), uintptr(unsafe.Pointer(wide(text))),
		uintptr(unsafe.Pointer(wide(webRequestHeaders(headers)))), uintptr(unsafe.Pointer(&resource)))) {
		return
	}
	args.call(resourceArgsPutResponse, resource.ptr())
	resource.release()
}

// webReasonPhrase is status's HTTP reason phrase. CreateWebResourceResponse fails on an empty one, which leaves the page's request waiting for good, so a status without a phrase of its own takes its class's.
func webReasonPhrase(status int64) string {
	switch status {
	case 200:
		return "OK"
	case 201:
		return "Created"
	case 202:
		return "Accepted"
	case 204:
		return "No Content"
	case 206:
		return "Partial Content"
	case 301:
		return "Moved Permanently"
	case 302:
		return "Found"
	case 303:
		return "See Other"
	case 304:
		return "Not Modified"
	case 307:
		return "Temporary Redirect"
	case 308:
		return "Permanent Redirect"
	case 400:
		return "Bad Request"
	case 401:
		return "Unauthorized"
	case 403:
		return "Forbidden"
	case 404:
		return "Not Found"
	case 405:
		return "Method Not Allowed"
	case 409:
		return "Conflict"
	case 410:
		return "Gone"
	case 413:
		return "Content Too Large"
	case 415:
		return "Unsupported Media Type"
	case 416:
		return "Range Not Satisfiable"
	case 429:
		return "Too Many Requests"
	case 500:
		return "Internal Server Error"
	case 501:
		return "Not Implemented"
	case 503:
		return "Service Unavailable"
	}
	switch status / 100 {
	case 1:
		return "Informational"
	case 2:
		return "Success"
	case 3:
		return "Redirection"
	case 4:
		return "Client Error"
	}
	return "Server Error"
}

func webMIME(path string, body []byte) string {
	return driver.WebMIME(path, body)
}

// sameDocument reports whether a and b name the same document, fragments
// aside; a URL with no path is its root's.
func sameDocument(a, b string) bool {
	normal := func(url string) string {
		url, _, _ = strings.Cut(url, "#")
		scheme, rest, ok := strings.Cut(url, "://")
		if !ok {
			return url
		}
		host, path := rest, "/"
		if i := strings.IndexByte(rest, '/'); i >= 0 {
			host, path = rest[:i], rest[i:]
		}
		return strings.ToLower(scheme) + "://" + strings.ToLower(host) + path
	}
	return normal(a) == normal(b)
}

// command does c, or keeps it until the controller exists.
func (wv *webView) command(c driver.WebCommand, value string, data any) {
	if wv.failed || wv.closed {
		if req, ok := data.(*webSnapshotRequest); ok && c == driver.WebSnapshotPage {
			wv.answer(driver.CaptureResult(req.count, nil, errors.New("windows: the web view has no page")))
		}
		return
	}
	if !wv.ready {
		wv.commands = append(wv.commands, webCommand{c, value, data})
		return
	}
	if wv.needsRemake {
		switch c {
		case driver.WebReload:
			wv.reload()
		case driver.WebLoad:
			if src, ok := data.(*driver.WebSource); ok && src != nil {
				wv.recovery.Loaded()
				wv.source = *src
				wv.remake(&wv.source)
			}
		case driver.WebSnapshotPage:
			if req, ok := data.(*webSnapshotRequest); ok {
				wv.answer(driver.CaptureResult(req.count, nil, errors.New("windows: the web view has no page")))
			}
		}
		return
	}
	switch c {
	case driver.WebReload:
		wv.reload()
	case driver.WebGoBack, driver.WebGoForward:
		wv.historyCommand(c)
	case driver.WebStopLoading:
		wv.cut = wv.started
		wv.web.call(webStop)
	case driver.WebPostMessage:
		wv.execute(driver.WebMessageScript(value))
	case driver.WebInjectJavaScript:
		wv.execute(value)
	case driver.WebSendInput:
		if in, ok := data.(*driver.WebInput); ok && in != nil {
			wv.sendInput(*in)
		}
	case driver.WebLoad:
		if src, ok := data.(*driver.WebSource); ok && src != nil {
			wv.recovery.Loaded()
			wv.source = *src
			wv.navigatePending = true
			wv.navigateIfReady()
		}
	case driver.WebSnapshotPage:
		if req, ok := data.(*webSnapshotRequest); ok {
			wv.snapshot(req)
		}
	}
}

func (wv *webView) execute(script string) {
	wv.web.call(webExecuteScript, uintptr(unsafe.Pointer(wide(script))), wv.executed.ptr())
}

// speakSelection reads the page's selection for Start Speaking n. ExecuteScript answers with the script's value as JSON, here n and menuspeech.WebSelection's string, rather than through the page's messages; selectionRead speaks it only if n is still the Speech menu's last action and the view has neither closed nor started another navigation.
func (wv *webView) speakSelection(n uint64) {
	if wv.spoken == nil {
		return
	}
	wv.speech = n
	script := "[" + strconv.FormatUint(n, 10) + ", " + menuspeech.WebSelection + "]"
	wv.web.call(webExecuteScript, uintptr(unsafe.Pointer(wide(script))), wv.spoken.ptr())
}

// selectionRead is ICoreWebView2ExecuteScriptCompletedHandler's Invoke for speakSelection's scripts.
func (wv *webView) selectionRead(hr uintptr, result unsafe.Pointer) {
	if wv.closed || wv.terminated || failed(hr) || result == nil {
		return
	}
	n, text, ok := selectionAnswer(wideString((*uint16)(result)))
	if !ok || n == 0 || wv.speech != n || menuSpeech.Load() != n {
		return
	}
	wv.speech = 0
	menuSay(wv.w, text)
}

// selectionAnswer decodes speakSelection's answer, the JSON of [n, text].
func selectionAnswer(answer string) (n uint64, text string, ok bool) {
	var parts []json.RawMessage
	var s *string
	if json.Unmarshal([]byte(answer), &parts) != nil || len(parts) != 2 || json.Unmarshal(parts[0], &n) != nil || json.Unmarshal(parts[1], &s) != nil || s == nil {
		return 0, "", false
	}
	return n, *s, true
}

// restyle follows the view's new style.
func (wv *webView) restyle() {
	wv.paintBackground()
}

// paintBackground puts the view's background behind the page until it
// paints, when the view has an opaque one.
func (wv *webView) paintBackground() {
	bg := wv.v.style.Background
	if wv.controller == nil || bg&0xff != 0xff {
		return
	}
	if c2 := wv.controller.query(&iidController2); c2 != nil {
		// COREWEBVIEW2_COLOR is A, R, G, B bytes, passed by value.
		color := uintptr(0xff) | uintptr(bg>>24&0xff)<<8 | uintptr(bg>>16&0xff)<<16 | uintptr(bg>>8&0xff)<<24
		c2.call(controllerPutDefaultBackgroundColor, color)
		c2.release()
	}
}

// composeAt takes where the last frame put the page, nil when it did not
// draw it.
func (wv *webView) composeAt(at *placement) {
	if wv.closed {
		return
	}
	if at == nil {
		wv.at = nil
	} else {
		pl := *at
		wv.at = &pl
	}
	if wv.portal != nil {
		if at != nil {
			wv.portal.place(*at)
		} else {
			wv.portal.hidden()
		}
	}
	wv.place()
}

// place gives the controller the bounds, visibility and scale of where
// the last frame put the page.
func (wv *webView) place() {
	if wv.controller == nil {
		return
	}
	shown := wv.at != nil
	var b rect
	if shown {
		b = wv.at.bounds()
	}
	if shown != wv.shown || shown && b != wv.bounds {
		before := wv.shown
		wv.shown, wv.bounds = shown, b
		if shown {
			if scale := float32(wv.w.scale); wv.raster != scale {
				if c3 := wv.controller.query(&iidController3); c3 != nil {
					c3.callDouble(controllerPutRasterizationScale, float64(scale))
					c3.release()
				}
				wv.raster = scale
			}
			wv.controller.callRect(controllerPutBounds, b)
			if !before {
				wv.controller.call(controllerPutIsVisible, 1)
			} else {
				// Pop-ups (select menus, tooltips) follow the page.
				wv.controller.call(controllerNotifyParentPositionChanged)
			}
		} else {
			wv.controller.call(controllerPutIsVisible, 0)
		}
	}
	if !shown && wv.focused {
		// A hidden page keeps no keyboard focus.
		wv.focusWindow()
	}
}

// moved tells WebView2 the window moved, which it places pop-ups by.
func (wv *webView) moved() {
	if wv.controller != nil {
		wv.controller.call(controllerNotifyParentPositionChanged)
	}
}

// takeFocus gives the page the keyboard focus.
func (wv *webView) takeFocus() {
	if wv.controller != nil {
		const programmatic = 0
		wv.controller.call(controllerMoveFocus, programmatic)
	}
}

// focusWindow gives the keyboard back to the window.
func (wv *webView) focusWindow() {
	hwnd := wv.w.hwnd
	focus, _, _ := getFocus.Call()
	if child, _, _ := isChild.Call(hwnd, focus); focus != hwnd && (focus == 0 || child != 0) {
		setFocus.Call(hwnd)
	}
	wv.setFocused(false)
}

// setFocused reports changes of the page's focus, including when focusWindow moves it before WebView2 sends LostFocus.
func (wv *webView) setFocused(focused bool) {
	if wv.closed || wv.focused == focused {
		return
	}
	wv.focused = focused
	kind := driver.EventBlur
	if focused {
		kind = driver.EventFocus
	}
	wv.w.report(wv.v, driver.Event{Kind: kind, ID: wv.v.id})
}

// focusedWeb returns the page that has the keyboard focus, nil when none has.
func (w *window) focusedWeb() *webView {
	for wv := range w.webs {
		if wv.focused && !wv.closed && wv.web != nil {
			return wv
		}
	}
	return nil
}

// webEditCommands are the editing roles' commands in a page: Blink's editor commands, which its shortcuts run, and which the menus of Chromium's own windows run. Delete removes the selection alone, as a field's does.
var webEditCommands = map[driver.MenuRole]string{
	driver.MenuUndo: "Undo", driver.MenuRedo: "Redo", driver.MenuCut: "Cut",
	driver.MenuCopy: "Copy", driver.MenuPaste: "Paste", driver.MenuPasteAndMatchStyle: "PasteAndMatchStyle",
	driver.MenuDelete: "Delete", driver.MenuSelectAll: "SelectAll",
}

// webEdit runs role's editing command in the focused page, if one has the focus, reporting whether one has. WebView2 has no call for editing commands, and document.execCommand from a script runs as the page's own, which Chromium lets paste nothing and which deletes a character where nothing is selected, so CDP carries the command on a key event with no key, as Blink runs a key's editing commands: in the focused frame, as a menu's, and unless the page cancels the key.
func (w *window) webEdit(role driver.MenuRole) bool {
	wv := w.focusedWeb()
	command := webEditCommands[role]
	if wv == nil || command == "" {
		return false
	}
	report := func(_ string, err error) {
		if err != nil {
			wv.report(driver.Event{Kind: driver.EventError, Text: err.Error()})
		}
	}
	what := "run the menu's " + command
	wv.devTools("Input.dispatchKeyEvent", `{"type":"rawKeyDown","commands":["`+command+`"]}`, what, report)
	wv.devTools("Input.dispatchKeyEvent", `{"type":"keyUp"}`, what, report)
	return true
}

// close lets the page go, with its visuals.
func (wv *webView) close() {
	if wv.closed {
		return
	}
	if wv.focused {
		wv.focusWindow()
	}
	wv.closed = true
	wv.terminated = false
	wv.needsRemake = false
	wv.processGen++
	wv.loading = false
	wv.aborted = 0
	wv.speech = 0
	wv.remakeSource = nil
	wv.commands = nil
	wv.ownEntries = nil
	wv.historySource = nil
	for _, dl := range wv.downloads {
		if dl.op != nil {
			dl.op.call(downloadCancel)
			dl.op.release()
			dl.op = nil
		}
	}
	wv.downloads = nil
	if wv.controller != nil {
		wv.controller.call(controllerClose)
	}
	releaseAll(&wv.settings, &wv.web, &wv.controller, &wv.comp, &wv.env)
	if wv.executed != nil {
		wv.executed.release()
		wv.executed = nil
	}
	if wv.spoken != nil {
		wv.spoken.release()
		wv.spoken = nil
	}
	if wv.portal != nil {
		wv.portal.release()
		wv.portal = nil
	}
	delete(wv.w.webs, wv)
	wv.w.forget(wv)
	wv.w.redrawAll()
	requests := wv.cookieRequests
	wv.cookieRequests = nil
	for _, restart := range requests {
		restart()
	}
}

// WebView2's web resource contexts.
const (
	webResourceContextDocument = 1
	webResourceContextAll      = 0
)

// mouse forwards a button going down or up, or a move (button < 0), at
// x, y in the view's pixels.
func (wv *webView) mouse(button int, down bool, x, y int32, time uint32) {
	if button < 0 {
		wv.hovered = true
		wv.sendMouse(mouseMove, 0, x, y)
		return
	}
	bit := uint8(1) << button
	if !down {
		kind, data := buttonEvent(button, false, 1)
		wv.buttons &^= bit
		wv.sendMouse(kind, data, x, y)
		return
	}
	// Count clicks as Windows would for a window with CS_DBLCLKS.
	dt, _, _ := getDoubleClickTime.Call()
	cx, _, _ := getSystemMetrics.Call(smCXDoubleClk)
	cy, _, _ := getSystemMetrics.Call(smCYDoubleClk)
	if button == wv.lastButton && time-wv.lastDown <= uint32(dt) &&
		abs32(x-wv.lastDownAt.X) <= int32(cx)/2 && abs32(y-wv.lastDownAt.Y) <= int32(cy)/2 {
		wv.downCount++
	} else {
		wv.downCount = 1
	}
	wv.lastButton, wv.lastDown, wv.lastDownAt = button, time, point{x, y}
	kind, data := buttonEvent(button, true, wv.downCount)
	wv.buttons |= bit
	wv.sendMouse(kind, data, x, y)
	if !wv.focused {
		wv.takeFocus()
	}
}

// leave tells the page the mouse left it.
func (wv *webView) leave() {
	wv.hovered = false
	wv.buttons = 0
	wv.sendMouse(mouseLeave, 0, 0, 0)
}

// wheel forwards a wheel's delta (WM_MOUSEWHEEL's, or WM_MOUSEHWHEEL's
// when horizontal) at x, y in the view's pixels, and reports whether the
// page took it: one that does not scroll leaves it to the scroll views
// around it.
func (wv *webView) wheel(delta int16, horizontal bool, x, y int32) bool {
	if wv.applied.NoScroll {
		return false
	}
	kind := uintptr(mouseWheel)
	if horizontal {
		kind = mouseHorizontalWheel
	}
	wv.sendMouse(kind, uintptr(uint32(int32(delta))), x, y)
	return true
}

func (wv *webView) sendMouse(kind, data uintptr, x, y int32) {
	if wv.comp == nil {
		return
	}
	// MK_LBUTTON, MK_RBUTTON, MK_MBUTTON, MK_XBUTTON1 and MK_XBUTTON2 by
	// button; MK_SHIFT and MK_CONTROL.
	buttonKeys := [5]uintptr{0x1, 0x2, 0x10, 0x20, 0x40}
	var keys uintptr
	for b, k := range buttonKeys {
		if wv.buttons&(1<<b) != 0 {
			keys |= k
		}
	}
	if keyDown(vkShift) {
		keys |= 0x4
	}
	if keyDown(vkControl) {
		keys |= 0x8
	}
	args := append([]uintptr{kind, keys, data}, pointArgs(x, y)...)
	wv.comp.call(compSendMouseInput, args...)
}

// pointer forwards a touch or pen contact through SendPointerInput, with
// the system's data of the pointer moved to x, y in the view's pixels. It
// reports false when the system has no data for it.
func (wv *webView) pointer(message uint32, id uint32, touch bool, x, y int32) bool {
	if wv.comp == nil || wv.env == nil {
		return false
	}
	env3 := wv.env.query(&iidEnvironment3)
	if env3 == nil {
		return false
	}
	defer env3.release()
	var kind uintptr
	switch message {
	case wmPointerDown:
		kind = pointerEventDown
	case wmPointerUpdate:
		kind = pointerEventUpdate
	case wmPointerUp:
		kind = pointerEventUp
	default:
		kind = pointerEventLeave
	}
	var info pointerTouchInfo
	if r, _, _ := getPointerInfo.Call(uintptr(id), uintptr(unsafe.Pointer(&info.pointerInfo))); r == 0 {
		return false
	}
	var p *comObject
	if failed(env3.call(envCreatePointerInfo, uintptr(unsafe.Pointer(&p)))) || p == nil {
		return false
	}
	defer p.release()
	pi := &info.pointerInfo
	client := pi.pixelLocation
	screenToClient.Call(wv.w.hwnd, uintptr(unsafe.Pointer(&client)))
	// From where the contact is in the window to where it is on the page.
	dx, dy := x-client.X, y-client.Y
	var device, display rect
	getPointerDeviceRects.Call(pi.sourceDevice, uintptr(unsafe.Pointer(&device)), uintptr(unsafe.Pointer(&display)))
	// Himetric units per pixel.
	ratio := func(d, s int32) float32 {
		if s == 0 {
			return 1
		}
		return float32(d) / float32(s)
	}
	hx := ratio(device.Right-device.Left, display.Right-display.Left)
	hy := ratio(device.Bottom-device.Top, display.Bottom-display.Top)
	moved := func(q point) []uintptr { return pointArgs(q.X+dx, q.Y+dy) }
	himetric := func(q point) []uintptr {
		return pointArgs(q.X+int32(float32(dx)*hx), q.Y+int32(float32(dy)*hy))
	}
	set := func(method int, args ...uintptr) { p.call(method, args...) }
	set(pointerPutPointerKind, uintptr(pi.pointerType))
	set(pointerPutPointerId, uintptr(pi.pointerID))
	set(pointerPutFrameId, uintptr(pi.frameID))
	set(pointerPutPointerFlags, uintptr(pi.pointerFlags))
	p.callRect(pointerPutPointerDeviceRect, device)
	p.callRect(pointerPutDisplayRect, display)
	set(pointerPutPixelLocation, pointArgs(x, y)...)
	set(pointerPutHimetricLocation, himetric(pi.himetricLocation)...)
	set(pointerPutPixelLocationRaw, moved(pi.pixelLocationRaw)...)
	set(pointerPutHimetricLocationRaw, himetric(pi.himetricLocationRaw)...)
	set(pointerPutTime, uintptr(pi.time))
	set(pointerPutHistoryCount, uintptr(pi.historyCount))
	set(pointerPutInputData, uintptr(pi.inputData))
	set(pointerPutKeyStates, uintptr(pi.keyStates))
	set(pointerPutPerformanceCount, u64Args(pi.performanceCount)...)
	set(pointerPutButtonChangeKind, uintptr(pi.buttonChangeType))
	if touch {
		if r, _, _ := getPointerTouchInfo.Call(uintptr(id), uintptr(unsafe.Pointer(&info))); r != 0 {
			shift := func(r rect) rect { return rect{r.Left + dx, r.Top + dy, r.Right + dx, r.Bottom + dy} }
			set(pointerPutTouchFlags, uintptr(info.touchFlags))
			set(pointerPutTouchMask, uintptr(info.touchMask))
			p.callRect(pointerPutTouchContact, shift(info.contact))
			p.callRect(pointerPutTouchContactRaw, shift(info.contactRaw))
			set(pointerPutTouchOrientation, uintptr(info.orientation))
			set(pointerPutTouchPressure, uintptr(info.pressure))
		}
	} else {
		var pen pointerPenInfo
		if r, _, _ := getPointerPenInfo.Call(uintptr(id), uintptr(unsafe.Pointer(&pen))); r != 0 {
			set(pointerPutPenFlags, uintptr(pen.penFlags))
			set(pointerPutPenMask, uintptr(pen.penMask))
			set(pointerPutPenPressure, uintptr(pen.pressure))
			set(pointerPutPenRotation, uintptr(pen.rotation))
			set(pointerPutPenTiltX, uintptr(pen.tiltX))
			set(pointerPutPenTiltY, uintptr(pen.tiltY))
		}
	}
	if failed(wv.comp.call(compSendPointerInput, kind, p.ptr())) {
		return false
	}
	if message == wmPointerDown && !wv.focused {
		wv.takeFocus()
	}
	return true
}

func abs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// drawWebPlaceholder draws what a web view shows without the WebView2
// runtime, in a box of width by height points.
func (p *painter) drawWebPlaceholder(width, height float32) {
	format := placeholderFormat()
	if format == nil {
		return
	}
	text := utf16.Encode([]rune("WebView is not available on this system"))
	r := rectF{8, 0, 8 + max(width-16, 0), height}
	p.dc.call(rtDrawText, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)), format.ptr(),
		uintptr(unsafe.Pointer(&r)), p.solid(driver.RGB(0x8c8c8c)).ptr(), 0, 0)
}

// placeholderFormat is the placeholder's text format, made once.
func placeholderFormat() *comObject {
	if webPlaceholderFormat == nil {
		f := textFormat(driver.Font{Size: 14, Weight: driver.FontWeightNormal})
		if f == nil {
			return nil
		}
		f.call(formatSetTextAlignment, dwAlignCenter)
		f.call(formatSetParagraphAlignment, dwParagraphCenter)
		f.call(formatSetWordWrapping, dwWrap)
		webPlaceholderFormat = f
	}
	return webPlaceholderFormat
}

var webPlaceholderFormat *comObject
