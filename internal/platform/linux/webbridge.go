package linux

import (
	"crypto/subtle"
	"encoding/hex"
	"math/rand/v2"
	"net/url"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// webHandler is the name pages post to, as
// window.webkit.messageHandlers.nsgo.
const webHandler = "nsgo"

// webBridgeState binds WebKitGTK script messages to the currently committed
// top-level document navigation. WebKitGTK exposes neither isMainFrame nor
// frame security origin on script-message-received and registers the handler
// across all frames, so each top-level document receives a user script carrying:
//   - a per-view secret token (never injected into subframes),
//   - a per-navigation generation counter and freshly rotated secret token, and
//   - the document's own URL captured at DOCUMENT_START before page scripts run.
//
// Messages arriving during a navigation transition, carrying a stale or future
// generation/token, failing the view-secret check, or disagreeing with the
// committed document's origin are dropped.
type webBridgeState struct {
	randToken func() string

	viewToken string

	gen          uint64
	pendingGen   uint64
	pendingToken string
	inTransition bool
	ownPrepared  bool

	committed    bool
	activeGen    uint64
	activeToken  string
	activeURI    string
	activeOrigin string
	refused      bool
}

func newWebBridgeState(randToken func() string) webBridgeState {
	if randToken == nil {
		randToken = fallbackWebToken
	}
	return webBridgeState{
		randToken: randToken,
		viewToken: randToken(),
	}
}

func fallbackWebToken() string {
	var b [16]byte
	for i := 0; i < len(b); i += 8 {
		v := rand.Uint64()
		for j := range 8 {
			b[i+j] = byte(v >> (8 * j))
		}
	}
	return hex.EncodeToString(b[:])
}

func (b *webBridgeState) nextToken() string {
	if b.randToken == nil {
		b.randToken = fallbackWebToken
	}
	return b.randToken()
}

// prepareHostNavigation allocates a fresh navigation generation and token
// before a host-initiated load (loadWeb, Reload, restore) starts. The caller
// installs updated user scripts immediately afterward. inTransition is set
// when WEBKIT_LOAD_STARTED actually begins a document navigation so a
// same-document fragment load cannot strand the bridge in transition.
func (b *webBridgeState) prepareHostNavigation() bool {
	b.gen++
	b.pendingGen = b.gen
	b.pendingToken = b.nextToken()
	b.ownPrepared = true
	return true
}

// loadStarted handles WEBKIT_LOAD_STARTED. If prepareHostNavigation already
// rotated the token for this load, it keeps that pending token; otherwise it
// rotates for a page-initiated navigation and returns true so the caller
// reinstalls user scripts.
func (b *webBridgeState) loadStarted() bool {
	if b.ownPrepared && b.pendingGen != 0 {
		b.ownPrepared = false
		b.inTransition = true
		return false
	}
	b.gen++
	b.pendingGen = b.gen
	b.pendingToken = b.nextToken()
	b.inTransition = true
	b.ownPrepared = false
	return true
}

// loadRedirected handles WEBKIT_LOAD_REDIRECTED by rotating to a fresh
// generation and token for the redirect target.
func (b *webBridgeState) loadRedirected() bool {
	b.gen++
	b.pendingGen = b.gen
	b.pendingToken = b.nextToken()
	b.inTransition = true
	b.ownPrepared = false
	return true
}

// mainFrameResponse handles an allowed main-frame WEBKIT_POLICY_DECISION_TYPE_RESPONSE.
// Because WebKit waits for the policy decision before committing the response,
// installing scripts here guarantees the pending token reaches the WebProcess
// before the new document's DOCUMENT_START scripts execute.
func (b *webBridgeState) mainFrameResponse() bool {
	if b.pendingGen != 0 {
		return false
	}
	b.gen++
	b.pendingGen = b.gen
	b.pendingToken = b.nextToken()
	b.inTransition = true
	b.ownPrepared = false
	return true
}

// commit binds the active committed document identity to uri and the pending
// navigation generation/token, ending the transition.
func (b *webBridgeState) commit(uri string) {
	if b.pendingGen == 0 {
		b.gen++
		b.pendingGen = b.gen
		b.pendingToken = b.nextToken()
	}
	b.committed = true
	b.activeGen = b.pendingGen
	b.activeToken = b.pendingToken
	b.activeURI = uri
	b.activeOrigin = driver.WebOrigin(uri)
	b.pendingGen = 0
	b.pendingToken = ""
	b.inTransition = false
	b.ownPrepared = false
	b.refused = false
}

// refuseCommit invalidates the active bridge state when a restricted view
// refuses an about: commit, blocking all messages until restore commits a
// valid document.
func (b *webBridgeState) refuseCommit() {
	b.committed = false
	b.activeGen = 0
	b.activeToken = ""
	b.activeURI = ""
	b.activeOrigin = ""
	b.pendingGen = 0
	b.pendingToken = ""
	b.inTransition = false
	b.ownPrepared = false
	b.refused = true
}

// loadFailed clears a pending provisional navigation that failed or was
// cancelled, restoring message delivery for the previously committed page
// unless a newer host-initiated navigation is already prepared.
func (b *webBridgeState) loadFailed() {
	if b.ownPrepared && b.pendingGen != 0 {
		return
	}
	b.pendingGen = 0
	b.pendingToken = ""
	b.inTransition = false
}

// cancelNavigation unconditionally clears a pending navigation that was
// refused by policy before starting or committing.
func (b *webBridgeState) cancelNavigation() {
	b.pendingGen = 0
	b.pendingToken = ""
	b.inTransition = false
	b.ownPrepared = false
}

// processTerminated invalidates the active and pending bridge state when the
// web process terminates or the view tears down, rejecting any late script
// messages from the dead renderer until a new document commits.
func (b *webBridgeState) processTerminated() {
	b.committed = false
	b.activeGen = 0
	b.activeToken = ""
	b.activeURI = ""
	b.activeOrigin = ""
	b.pendingGen = 0
	b.pendingToken = ""
	b.inTransition = false
	b.ownPrepared = false
	b.refused = false
}

// script returns the top-frame DOCUMENT_START user script for the next
// document to commit.
func (b *webBridgeState) script() string {
	gen := b.pendingGen
	tok := b.pendingToken
	if gen == 0 {
		gen = b.activeGen
		tok = b.activeToken
	}
	if gen == 0 || tok == "" {
		// Before any navigation is prepared, emit an unmatchable token so no
		// pre-commit message can ever be accepted.
		tok = "uncommitted"
	}
	return webBridgeScript(b.viewToken, gen, tok)
}

// rebindScript returns a top-frame evaluation script that updates a
// BFCache-restored document's bridge closure to the newly committed generation
// and token while preserving its immutable DOCUMENT_START URL and message
// handler binding.
func (b *webBridgeState) rebindScript() string {
	if !b.committed || b.refused || b.activeGen == 0 || b.activeToken == "" {
		return ""
	}
	return "(function () { var fn = window.__nsgoBridgeRebind; if (typeof fn === \"function\") { fn(" +
		driver.JSString(b.viewToken) + ", " + strconv.FormatUint(b.activeGen, 10) + ", " + driver.JSString(b.activeToken) +
		"); } })();"
}

// webBridgeScript builds the top-frame DOCUMENT_START bridge script. It
// captures window.webkit.messageHandlers.nsgo, window.location.href and String
// before any page script runs, closes over the view and navigation tokens, and
// installs a non-writable, non-configurable rebind hook for BFCache restores.
func webBridgeScript(viewToken string, gen uint64, navToken string) string {
	genStr := strconv.FormatUint(gen, 10)
	return "(function () { " +
		"var h = window.webkit && window.webkit.messageHandlers && window.webkit.messageHandlers." + webHandler + "; " +
		"if (!h || !h.postMessage) return; " +
		"var send = h.postMessage.bind(h), str = String, vt = " + driver.JSString(viewToken) + ", curGen = " + genStr + ", u = \"\"; " +
		"try { u = encodeURIComponent(str(window.location.href || \"\")); } catch (e) {} " +
		"var suffix = \":\" + u + \":\", prefix = vt + \":\" + curGen + \":\" + " + driver.JSString(navToken) + " + suffix; " +
		"var bridge = { postMessage: function (data) { send(prefix + str(data)); } }; " +
		"try { Object.defineProperty(window, \"__nsgoBridgeRebind\", { value: function (secret, nextGen, nextTok) { " +
		"if (secret !== vt || nextGen === curGen) return; curGen = nextGen; prefix = vt + \":\" + nextGen + \":\" + nextTok + suffix; " +
		"}, writable: false, configurable: false, enumerable: false }); } catch (e) {} " +
		"window.nsgo = bridge; })();"
}

// accept validates a raw script-message payload against the currently
// committed document generation, rotating token, view secret, transition state,
// and document origin.
func (b *webBridgeState) accept(raw string) (payload, origin, pageURL string, ok bool) {
	if !b.committed || b.refused || b.inTransition || b.activeGen == 0 || b.activeToken == "" || b.activeOrigin == "" {
		return "", "", "", false
	}
	vt, rest, found := strings.Cut(raw, ":")
	if !found || subtle.ConstantTimeCompare([]byte(vt), []byte(b.viewToken)) != 1 {
		return "", "", "", false
	}
	genStr, rest, found := strings.Cut(rest, ":")
	if !found {
		return "", "", "", false
	}
	msgGen, err := strconv.ParseUint(genStr, 10, 64)
	if err != nil || msgGen != b.activeGen {
		return "", "", "", false
	}
	nt, rest, found := strings.Cut(rest, ":")
	if !found || subtle.ConstantTimeCompare([]byte(nt), []byte(b.activeToken)) != 1 {
		return "", "", "", false
	}
	encURL, body, found := strings.Cut(rest, ":")
	if !found || encURL == "" {
		return "", "", "", false
	}
	docURL, err := url.PathUnescape(encURL)
	if err != nil || docURL == "" {
		return "", "", "", false
	}
	docOrigin := driver.WebOrigin(docURL)
	if docOrigin == "" || docOrigin != b.activeOrigin {
		return "", "", "", false
	}
	return body, b.activeOrigin, b.activeURI, true
}
