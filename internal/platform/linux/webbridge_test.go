package linux

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func seqTokenSource() func() string {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("tok%04d", n)
	}
}

func jsEncodeURIComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func makeBridgeMsg(viewToken string, gen uint64, navToken, docURL, payload string) string {
	return fmt.Sprintf("%s:%d:%s:%s:%s", viewToken, gen, navToken, jsEncodeURIComponent(docURL), payload)
}

func TestWebBridgeRapidCrossOriginNavigationRejectsStaleMessages(t *testing.T) {
	b := newWebBridgeState(seqTokenSource())

	// Commit origin A.
	b.prepareHostNavigation()
	if b.loadStarted() {
		t.Fatal("host-prepared loadStarted should not rotate a second time")
	}
	genA, tokA := b.pendingGen, b.pendingToken
	urlA := "https://a.example/page"
	b.commit(urlA)

	// Origin A posts normally while active.
	msgA := makeBridgeMsg(b.viewToken, genA, tokA, urlA, "from-a")
	payload, origin, pageURL, ok := b.accept(msgA)
	if !ok || payload != "from-a" || origin != "https://a.example" || pageURL != urlA {
		t.Fatalf("accept(A) = (%q, %q, %q, %v), want (from-a, https://a.example, %q, true)", payload, origin, pageURL, ok, urlA)
	}

	// Page A initiates rapid navigation to origin B (in transition).
	if !b.loadStarted() {
		t.Fatal("page-initiated loadStarted must rotate generation/token")
	}
	genB, tokB := b.pendingGen, b.pendingToken
	if genB <= genA || tokB == tokA {
		t.Fatalf("expected rotated generation/token: A=(%d,%s) B=(%d,%s)", genA, tokA, genB, tokB)
	}

	// In-flight message from A arriving during the transition must be dropped.
	if _, _, _, ok := b.accept(msgA); ok {
		t.Fatal("stale message from A was accepted during navigation transition to B")
	}
	// Premature message stamped with B's pending token before B commits must also be dropped.
	urlB := "https://b.example/target"
	msgB := makeBridgeMsg(b.viewToken, genB, tokB, urlB, "from-b")
	if _, _, _, ok := b.accept(msgB); ok {
		t.Fatal("message from B was accepted before B committed")
	}

	// Origin B commits.
	b.commit(urlB)

	// Late in-flight message from A arriving after B committed must NEVER be delivered or attributed to B.
	if p, o, u, ok := b.accept(msgA); ok {
		t.Fatalf("stale in-flight message from A was accepted after B committed: payload=%q origin=%q url=%q", p, o, u)
	}

	// Active document B succeeds with origin B.
	payload, origin, pageURL, ok = b.accept(msgB)
	if !ok || payload != "from-b" || origin != "https://b.example" || pageURL != urlB {
		t.Fatalf("accept(B) = (%q, %q, %q, %v), want (from-b, https://b.example, %q, true)", payload, origin, pageURL, ok, urlB)
	}

	// Rapidly navigate B -> C; stale messages from both A and B are rejected after C commits.
	b.loadStarted()
	genC, tokC := b.pendingGen, b.pendingToken
	urlC := "https://c.example/final"
	b.commit(urlC)

	if _, _, _, ok := b.accept(msgA); ok {
		t.Fatal("stale message from A accepted after C committed")
	}
	if _, _, _, ok := b.accept(msgB); ok {
		t.Fatal("stale message from B accepted after C committed")
	}
	msgC := makeBridgeMsg(b.viewToken, genC, tokC, urlC, "from-c")
	payload, origin, pageURL, ok = b.accept(msgC)
	if !ok || payload != "from-c" || origin != "https://c.example" || pageURL != urlC {
		t.Fatalf("accept(C) = (%q, %q, %q, %v)", payload, origin, pageURL, ok)
	}
}

func TestWebBridgeRedirectsRotateTokensAndIsolateOrigins(t *testing.T) {
	b := newWebBridgeState(seqTokenSource())

	// Start navigation to origin A -> 302 -> origin B -> 302 -> origin C.
	b.prepareHostNavigation()
	b.loadStarted()
	genHop1, tokHop1 := b.pendingGen, b.pendingToken

	if !b.loadRedirected() {
		t.Fatal("first redirect must rotate generation/token")
	}
	genHop2, tokHop2 := b.pendingGen, b.pendingToken

	if !b.loadRedirected() {
		t.Fatal("second redirect must rotate generation/token")
	}
	genFinal, tokFinal := b.pendingGen, b.pendingToken

	if genHop1 >= genHop2 || genHop2 >= genFinal {
		t.Fatalf("redirect generations not strictly increasing: %d, %d, %d", genHop1, genHop2, genFinal)
	}
	if tokHop1 == tokHop2 || tokHop2 == tokFinal || tokHop1 == tokFinal {
		t.Fatalf("redirect tokens not distinct: %s, %s, %s", tokHop1, tokHop2, tokFinal)
	}

	// Main-frame response arrives for already-prepared redirect target: no extra rotation needed.
	if b.mainFrameResponse() {
		t.Fatal("mainFrameResponse should reuse already-prepared pending token")
	}

	urlFinal := "https://trusted.example/app"
	b.commit(urlFinal)

	// Messages from earlier redirect hops are rejected even if they guess the final URL.
	for _, stale := range []string{
		makeBridgeMsg(b.viewToken, genHop1, tokHop1, "https://bounce1.example/", "hop1"),
		makeBridgeMsg(b.viewToken, genHop1, tokHop1, urlFinal, "hop1-spoof-url"),
		makeBridgeMsg(b.viewToken, genHop2, tokHop2, "https://bounce2.example/", "hop2"),
		makeBridgeMsg(b.viewToken, genFinal, tokFinal, "https://bounce1.example/", "wrong-origin-url"),
	} {
		if p, o, _, ok := b.accept(stale); ok {
			t.Fatalf("stale/mismatched redirect message %q accepted as payload=%q origin=%q", stale, p, o)
		}
	}

	// Final committed document succeeds.
	okMsg := makeBridgeMsg(b.viewToken, genFinal, tokFinal, urlFinal, "final-ok")
	payload, origin, pageURL, ok := b.accept(okMsg)
	if !ok || payload != "final-ok" || origin != "https://trusted.example" || pageURL != urlFinal {
		t.Fatalf("accept(final) = (%q, %q, %q, %v)", payload, origin, pageURL, ok)
	}
}

func TestWebBridgeIframeIsolationAndForgeryRejection(t *testing.T) {
	b := newWebBridgeState(seqTokenSource())
	b.prepareHostNavigation()
	b.loadStarted()
	gen, tok := b.pendingGen, b.pendingToken
	topURL := "https://app.example/index.html"
	b.commit(topURL)

	// Simulate an iframe (cross-origin or same-origin) posting directly to
	// window.webkit.messageHandlers.nsgo without the top-frame closure tokens.
	forged := []string{
		"raw-iframe-message",
		"wrongview:" + fmt.Sprintf("%d:%s:%s:iframe", gen, tok, jsEncodeURIComponent(topURL)),
		b.viewToken + ":" + fmt.Sprintf("%d:wrongnav:%s:iframe", gen, jsEncodeURIComponent(topURL)),
		b.viewToken + ":" + fmt.Sprintf("%d:%s:%s:iframe", gen+1, tok, jsEncodeURIComponent(topURL)),
		b.viewToken + ":" + fmt.Sprintf("%d:%s:%s:iframe", gen, tok, jsEncodeURIComponent("https://ads.example/frame.html")),
		b.viewToken + ":" + fmt.Sprintf("%d:%s::missing-url", gen, tok),
		b.viewToken + ":" + fmt.Sprintf("%d:%s:%%zz:bad-escape", gen, tok),
		b.viewToken + ":notanumber:" + tok + ":" + jsEncodeURIComponent(topURL) + ":bad-gen",
	}
	for _, raw := range forged {
		if p, o, _, ok := b.accept(raw); ok {
			t.Fatalf("forged/iframe message %q unexpectedly accepted: payload=%q origin=%q", raw, p, o)
		}
	}

	// Legitimate top-frame message carrying colons and nsgo-evaluate marker passes intact.
	evalPayload := `nsgo-evaluate:0123456789abcdef0123456789abcdef:{"json":"\"ok:1\""}`
	valid := makeBridgeMsg(b.viewToken, gen, tok, topURL, evalPayload)
	payload, origin, pageURL, ok := b.accept(valid)
	if !ok || payload != evalPayload || origin != "https://app.example" || pageURL != topURL {
		t.Fatalf("accept(valid) = (%q, %q, %q, %v)", payload, origin, pageURL, ok)
	}
}

func TestWebBridgeFailedNavigationPreservesActiveDocument(t *testing.T) {
	b := newWebBridgeState(seqTokenSource())

	// Commit page A.
	b.prepareHostNavigation()
	b.loadStarted()
	genA, tokA := b.pendingGen, b.pendingToken
	urlA := "https://a.example/"
	b.commit(urlA)
	msgA := makeBridgeMsg(b.viewToken, genA, tokA, urlA, "alive")

	// Start a navigation to B that fails before committing.
	b.loadStarted()
	if _, _, _, ok := b.accept(msgA); ok {
		t.Fatal("message must be rejected while provisional load is in transition")
	}
	b.loadFailed()

	// Page A is still shown and can post again.
	payload, origin, _, ok := b.accept(msgA)
	if !ok || payload != "alive" || origin != "https://a.example" {
		t.Fatalf("accept(A) after failed provisional load = (%q, %q, %v)", payload, origin, ok)
	}

	// If a new host load C is prepared while B fails with CANCELLED, loadFailed must NOT wipe C's pending token.
	b.prepareHostNavigation()
	genC, tokC := b.pendingGen, b.pendingToken
	b.loadFailed()
	if b.pendingGen != genC || b.pendingToken != tokC {
		t.Fatalf("loadFailed clobbered host-prepared navigation: got (%d,%s), want (%d,%s)", b.pendingGen, b.pendingToken, genC, tokC)
	}
	b.loadStarted()
	b.commit("https://c.example/")
	msgC := makeBridgeMsg(b.viewToken, genC, tokC, "https://c.example/", "c-ok")
	if payload, origin, _, ok := b.accept(msgC); !ok || payload != "c-ok" || origin != "https://c.example" {
		t.Fatalf("accept(C) = (%q, %q, %v)", payload, origin, ok)
	}
}

func TestWebBridgeRefusedCommitAndPolicyCancellation(t *testing.T) {
	b := newWebBridgeState(seqTokenSource())

	// Commit page A.
	b.prepareHostNavigation()
	b.loadStarted()
	genA, tokA := b.pendingGen, b.pendingToken
	b.commit("https://a.example/")
	msgA := makeBridgeMsg(b.viewToken, genA, tokA, "https://a.example/", "a")

	// Refused about: commit invalidates active bridge until restore commits.
	b.loadStarted()
	b.refuseCommit()
	if _, _, _, ok := b.accept(msgA); ok {
		t.Fatal("message accepted after refused about: commit")
	}
	if s := b.rebindScript(); s != "" {
		t.Fatalf("rebindScript() = %q during refused commit, want empty", s)
	}

	// Restore brings back A under a fresh generation/token.
	b.prepareHostNavigation()
	b.loadStarted()
	genRestored, tokRestored := b.pendingGen, b.pendingToken
	b.commit("https://a.example/")

	// Old token from before refusal stays rejected; new rebound token works.
	if _, _, _, ok := b.accept(msgA); ok {
		t.Fatal("pre-refusal token accepted after restore")
	}
	msgRestored := makeBridgeMsg(b.viewToken, genRestored, tokRestored, "https://a.example/", "restored")
	if payload, origin, _, ok := b.accept(msgRestored); !ok || payload != "restored" || origin != "https://a.example" {
		t.Fatalf("accept(restored) = (%q, %q, %v)", payload, origin, ok)
	}

	// Policy refusal before load-started cancels pending host preparation cleanly.
	b.prepareHostNavigation()
	b.cancelNavigation()
	if b.inTransition || b.ownPrepared || b.pendingGen != 0 {
		t.Fatalf("cancelNavigation left dirty state: inTransition=%v ownPrepared=%v pendingGen=%d", b.inTransition, b.ownPrepared, b.pendingGen)
	}
	if _, _, _, ok := b.accept(msgRestored); !ok {
		t.Fatal("active page should keep posting after policy refusal of a new navigation")
	}
}

func TestWebBridgeScriptsAndSchemes(t *testing.T) {
	b := newWebBridgeState(seqTokenSource())

	// Before any navigation is prepared, script uses an unmatchable token and nothing is accepted.
	if s := b.script(); !strings.Contains(s, "__nsgoBridgeRebind") || !strings.Contains(s, "window.nsgo = bridge") {
		t.Fatalf("unexpected initial bridge script: %s", s)
	}
	if _, _, _, ok := b.accept(makeBridgeMsg(b.viewToken, 0, "uncommitted", "about:blank", "x")); ok {
		t.Fatal("message accepted before any commit")
	}

	// Custom scheme, file:, and opaque origins attribute accurately via driver.WebOrigin.
	cases := []struct {
		uri    string
		docURL string
		origin string
	}{
		{"nsgotest://main/index.html", "nsgotest://main/index.html", "nsgotest://main"},
		{"file:///tmp/demo.html", "file:///tmp/demo.html", "file://"},
		{"about:blank", "about:blank", "null"},
		{"https://App.Example:443/path", "https://app.example/path", "https://app.example"},
	}
	for _, tc := range cases {
		b.prepareHostNavigation()
		b.loadStarted()
		gen, tok := b.pendingGen, b.pendingToken
		b.commit(tc.uri)
		if s := b.script(); !strings.Contains(s, tok) {
			t.Fatalf("bridge script missing active token %q", tok)
		}
		if r := b.rebindScript(); !strings.Contains(r, tok) || !strings.Contains(r, "__nsgoBridgeRebind") {
			t.Fatalf("rebind script missing token or hook: %s", r)
		}
		msg := makeBridgeMsg(b.viewToken, gen, tok, tc.docURL, "hello")
		payload, origin, pageURL, ok := b.accept(msg)
		if !ok || payload != "hello" || origin != tc.origin || pageURL != tc.uri {
			t.Fatalf("uri=%q: accept = (%q, %q, %q, %v), want (hello, %q, %q, true)", tc.uri, payload, origin, pageURL, ok, tc.origin, tc.uri)
		}
		if origin != driver.WebOrigin(tc.uri) {
			t.Fatalf("origin %q != driver.WebOrigin(%q)=%q", origin, tc.uri, driver.WebOrigin(tc.uri))
		}
	}
}

func TestWebBridgeProcessTerminatedRejectsStaleMessages(t *testing.T) {
	b := newWebBridgeState(seqTokenSource())

	b.prepareHostNavigation()
	b.loadStarted()
	gen1, tok1 := b.pendingGen, b.pendingToken
	url1 := "https://doc.example/page"
	b.commit(url1)

	msg1 := makeBridgeMsg(b.viewToken, gen1, tok1, url1, "before-crash")
	if payload, _, _, ok := b.accept(msg1); !ok || payload != "before-crash" {
		t.Fatalf("accept before termination = (%q, %v), want (before-crash, true)", payload, ok)
	}

	// Renderer terminates: active and pending tokens are invalidated immediately.
	b.processTerminated()
	if _, _, _, ok := b.accept(msg1); ok {
		t.Fatal("stale message accepted after processTerminated")
	}

	// Recovery navigation commits with a fresh generation/token.
	b.prepareHostNavigation()
	b.loadStarted()
	gen2, tok2 := b.pendingGen, b.pendingToken
	if gen2 <= gen1 || tok2 == tok1 {
		t.Fatalf("post-termination navigation did not rotate generation/token: (%d,%s) -> (%d,%s)", gen1, tok1, gen2, tok2)
	}
	b.commit(url1)

	if _, _, _, ok := b.accept(msg1); ok {
		t.Fatal("stale pre-crash message accepted after recovery commit")
	}
	msg2 := makeBridgeMsg(b.viewToken, gen2, tok2, url1, "after-recovery")
	if payload, origin, pageURL, ok := b.accept(msg2); !ok || payload != "after-recovery" || origin != "https://doc.example" || pageURL != url1 {
		t.Fatalf("accept after recovery = (%q, %q, %q, %v), want (after-recovery, https://doc.example, %q, true)", payload, origin, pageURL, ok, url1)
	}
}
