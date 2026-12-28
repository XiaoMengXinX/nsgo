package core

import (
	"fmt"
	"hash/maphash"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	coretext "github.com/nsgo-dev/nsgo/core/internal/text"
	"github.com/nsgo-dev/nsgo/internal/devtools"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/layout"
)

func sameWebConfig(a, b driver.WebConfig) bool {
	return a.Source == b.Source && a.InjectedJavaScript == b.InjectedJavaScript &&
		a.InjectedJavaScriptBeforeContent == b.InjectedJavaScriptBeforeContent &&
		a.UserAgent == b.UserAgent && a.UserAgentSuffix == b.UserAgentSuffix && maps.Equal(a.Headers, b.Headers) && a.Incognito == b.Incognito &&
		a.DataStore == b.DataStore && a.Proxy.Equal(b.Proxy) &&
		a.NoScroll == b.NoScroll && a.NoJavaScript == b.NoJavaScript && a.PinchZoom == b.PinchZoom &&
		a.BackForwardGestures == b.BackForwardGestures && a.Mobile == b.Mobile && a.RunInBackground == b.RunInBackground && a.DownloadDir == b.DownloadDir && a.DownloadStart == b.DownloadStart &&
		a.Restricted == b.Restricted && a.Hosts == b.Hosts && a.Schemes == b.Schemes && a.Media == b.Media && a.Muted == b.Muted &&
		a.Subresources.Equal(b.Subresources) && a.PreserveState == b.PreserveState
}

// maxRounds bounds the commits OnLayout handlers may cause in one batch.
const maxRounds = 8

// Commit resolves styles, prepares text, lays the tree out and returns
// what changed since the last commit, or nil when nothing did. Changes
// that OnLayout handlers make go into the same batch.
func (t *Tree) Commit() *driver.MountBatch { return t.commit(false) }

// CommitShared is Commit for a platform that applies a batch before the
// next commit, as the web does on its one thread: the batch's items are
// the tree's own, until the next commit writes over them, so a commit
// copies nothing. A busy table's commit copied half a megabyte, which
// Go's collector paid for on the page's thread.
func (t *Tree) CommitShared() *driver.MountBatch { return t.commit(true) }

func (t *Tree) commit(shared bool) *driver.MountBatch {
	t.rt.check()
	if !t.changed {
		t.activated = nil
		t.instantBack = false
		return nil
	}
	prevCommitting := t.rt.committing
	t.rt.committing = true
	defer func() {
		t.rt.committing = prevCommitting
		t.instantBack = false
	}()
	prevLayoutStats := t.rt.layoutStyles.activeStats
	t.rt.layoutStyles.activeStats = &t.layoutStats
	defer func() { t.rt.layoutStyles.activeStats = prevLayoutStats }()
	var workBefore driver.WorkCounts
	if driver.TraceCauses {
		workBefore = t.WorkCounts()
	}
	t.startLaps()
	if t.remounting {
		defer func() { t.remounting = false }()
	}
	if devtools.Available && t.follower != nil {
		// The automation's agent keeps batches past the next commit.
		shared = false
	}
	if t.lastShared {
		// The last batch was these items, done with now.
		clear(t.items)
		t.shrinkItems(t.lastItems)
		t.lastShared = false
	}
	t.items = t.items[:0]
	if len(t.attachFitted) > 0 {
		clear(t.attachFitted)
	}
	firstFull := t.commits == 0 && t.full
	if firstFull && cap(t.items) == 0 && len(t.nodes) > 16 {
		t.items = make([]driver.MountItem, 0, len(t.nodes)*3)
	}
	prevNodes := len(t.nodes)
	t.layoutRuns = 0
	t.commits++
	t.commitStart = t.rt.clock.Now()
	t.layoutWas = t.layoutUntil
	t.appDeleted = false
	if devtools.Available && t.devSource == nil {
		if devtools.Enabled && t.devDrawn == nil {
			t.ensureDevDrawn()
		}
		if t.devDrawn != nil {
			t.devDrawn.beginCommit()
		}
	}
	t.resetPace()
	t.beginContainers()
	rounds := 0
	hadDeletes := false
	for round := 0; t.changed && round < maxRounds; round++ {
		rounds++
		if len(t.deleted) > 0 {
			hadDeletes = true
		}
		if t.focusMoved {
			t.updateFocusWithin()
			t.updateFocusVisible()
			t.updateFocusHint()
		}
		if t.pointersMoved {
			t.updatePointerEvents()
		}
		t.updateRelationStyles()
		t.commitRound(round == maxRounds-1)
		if len(t.auxClicks) > 0 {
			t.deliverAuxClicks()
		}
		if t.remounting {
			if n := t.focus; n != nil && (n.input != nil || !n.created) && !n.deleted && n.hidden {
				// Remount dropped ItemFocus for this hidden view, so the new
				// native tree will never focus or report a blur for it.
				t.setState(n, stateFocused, false)
				if n.input != nil {
					if s := n.input.suggest; s != nil && n.owner != nil && !n.owner.Disposed() {
						n.owner.Post(func() {
							if !n.deleted {
								s.focus(false)
							}
						})
					}
				}
				t.blurRemoved(n, false)
				t.focus, t.blurredHidden, t.focusMoved = nil, nil, true
				if t.focusKeys() {
					t.keysChanged = true
				}
				t.changed = true
			}
		}
	}
	t.resolveLayoutMotion()
	t.endTransits()
	clear(t.leaving)
	clear(t.reframed)
	t.leaving, t.reframed, t.resized = t.leaving[:0], t.reframed[:0], false
	// The calls end with the commit they were made for, whether or not it changes anything.
	animated := len(t.layoutCalls) > 0
	for i := range t.layoutCalls {
		c := &t.layoutCalls[i]
		for _, e := range c.ends {
			t.scheduleLayoutEnd(e, c.takes())
		}
	}
	clear(t.layoutCalls)
	t.layoutCalls = t.layoutCalls[:0]
	// Commands and late culling/reclaim may have queued parent overflow updates.
	t.flushOverflow()
	t.emitKeyEdgeScrolls()
	// The user's input let its owner move the focus until what it caused was committed.
	t.activated = nil
	if n := t.blurredHidden; n != nil && (t.focus != n || n.deleted || !n.hidden && t.coveredPage(n) == nil) {
		t.blurredHidden = nil
	}
	// Resign the old editor before the platform hides it or focuses its replacement, and any view on a page another covers.
	// Keep focus state native-reported, and target only the view that stopped showing.
	if !t.remounting {
		if len(t.blurLeaving) > 0 {
			blurs := make([]driver.MountItem, 0, len(t.blurLeaving))
			for _, id := range t.blurLeaving {
				if n := t.nodes[id]; n != nil && !n.deleted && n.created {
					blurs = append(blurs, driver.MountItem{Kind: driver.ItemBlur, ID: id})
				}
			}
			t.items = slices.Insert(t.items, 0, blurs...)
		}
		if n := t.focus; n != nil && t.blurredHidden != n && n.created && !n.deleted && !t.detached(n) {
			page := t.coveredPage(n)
			if page != nil && (page.screen.focus == nil || page.screen.focus.deleted) {
				// The platform gave it the focus late, as from a modal that closed after the push.
				page.screen.focus = n
			}
			if page != nil || n.input != nil && n.hidden {
				t.blurredHidden = n
				t.items = slices.Insert(t.items, 0, driver.MountItem{Kind: driver.ItemBlur, ID: n.id})
			}
		}
		t.settlePageFocus()
	}
	t.blurLeaving = t.blurLeaving[:0]
	t.giveModalFocusBack()
	t.sendFocusStart()
	t.emitOrientation()
	t.lap(phaseCommands)
	t.markShaderInputs()
	if len(t.shaderStarts) > 0 {
		// The platform pictures what a transition starts from before it
		// applies the rest.
		starts := make([]driver.MountItem, 0, len(t.shaderStarts))
		for _, id := range t.shaderStarts {
			if n := t.nodes[id]; n != nil && !n.deleted && n.created {
				starts = append(starts, driver.MountItem{Kind: driver.ItemShaderTransition, ID: id})
			}
		}
		t.shaderStarts = t.shaderStarts[:0]
		t.items = slices.Insert(t.items, 0, starts...)
	}
	t.paceLater()
	t.timeTransitionEnds()
	t.measures.ClearSharedPrepared()
	t.endLaps(phaseMount)
	if t.rt.checkCommits && !t.changed {
		freshFull := firstFull && rounds == 1 && t.layoutRuns == 1 && !hadDeletes &&
			len(t.pips) == 0 && len(t.accessories) == 0 && len(t.headerViews) == 0 && len(t.inputBars) == 0
		needLayout := !freshFull && (t.layoutRuns > 0 || hadDeletes || len(t.nodes) != prevNodes || t.commits == 1)
		t.checkCommit(needLayout)
	}
	var causes *driver.Causes
	if driver.TraceCauses {
		// What ran since the graph last committed is this commit's, sent or not, so a later commit does not claim it. Writes that changed no tree wait for the next tree that changes.
		causes = t.rt.takeCauses()
	}
	if t.streakOpened {
		// What opened shows only now.
		t.streakOpened = false
		t.streak.Hold(t.rt.clock.Now())
	}
	if len(t.items) == 0 && (!devtools.Available || t.devNative == nil || !t.devNative.pending) {
		return nil
	}
	if len(t.items) > 0 {
		t.work.Commits++
		t.work.MountItems += uint64(len(t.items))
	}
	if causes != nil {
		if t.phaseClock.on {
			ph := t.phaseClock.phases
			causes.Phases = &ph
		}
		wk := t.WorkCounts().Since(workBefore)
		causes.Work = &wk
	}
	if devtools.Available && t.syncDevDrawnFn != nil {
		t.syncDevDrawnFn(t.commitStart)
	}
	devOnly := false
	if devtools.Available && t.highlights != nil {
		t.noteChanges(t.items)
		devOnly = t.onlyDevItems(t.items)
	}
	if devtools.Available {
		t.noteGeometryVersion(t.items)
	}
	t.lastItems, t.lastShared = len(t.items), shared
	items := t.items
	if !shared {
		items = append([]driver.MountItem(nil), t.items...)
		clear(t.items)
		t.items = t.items[:0]
		t.shrinkItems(len(items))
	}
	progressOnly := t.rt.commitProgressOnly && !t.rt.sawNonVideoProgress && !animated && !hasNonProgressItem(items)
	var b *driver.MountBatch
	if shared {
		t.sharedBatch = driver.MountBatch{Root: t.view.id, Items: items, Causes: causes, DevOnly: devOnly, ProgressOnly: progressOnly}
		b = &t.sharedBatch
	} else {
		b = &driver.MountBatch{Root: t.view.id, Items: items, Causes: causes, DevOnly: devOnly, ProgressOnly: progressOnly}
	}
	if devtools.Available && devtools.HasCommitListeners() {
		devtools.RecordCommit(t.Graph(), int(t.id), b, t.rt.clock.Now().Sub(t.commitStart))
	}
	if devtools.Available && t.devNative != nil && t.devNative.requested {
		b.GeometryVersion = uint64(t.commits)
		t.devNative.pending = false
	}
	if t.rt.checkCommits {
		validateCommitBatch(b)
	}
	if devtools.Available {
		if f := t.follower; f != nil {
			f.Batch(b)
		}
	}
	return b
}

// timeLayout lays the tree out, adding the time to the commit's causes while traces record them.
func (t *Tree) timeLayout() {
	if !driver.TraceCauses {
		t.layout()
		return
	}
	began := time.Now()
	t.layout()
	t.rt.causes.layout += time.Since(began)
}

func styleSettleTime(s *Style) time.Duration {
	if s == nil {
		return 0
	}
	var trDur time.Duration
	if tr := s.Transition; tr.Duration > 0 {
		trDur = max(tr.Delay, 0) + tr.Duration
	}
	return max(trDur, s.Animation.TotalDuration())
}

// endTransits ends the moves this commit's own changes gave views once its rounds are over: a later round may correct a frame an earlier one sent, and that frame must move as the first did.
func (t *Tree) endTransits() {
	for _, n := range t.transits {
		n.transit = false
	}
	clear(t.transits)
	t.transits = t.transits[:0]
	for _, n := range t.followers {
		n.follow.moved = nil
	}
}

// scheduleLayoutEnd runs e in d.
func (t *Tree) scheduleLayoutEnd(e layoutEnd, d time.Duration) {
	owner := e.owner
	if owner.Disposed() {
		return
	}
	t.layoutEndSeq++
	id := t.layoutEndSeq
	if t.layoutEnds == nil {
		t.layoutEnds = map[uint64]func() bool{}
	}
	t.within(owner, func() {
		var cl *cleanup
		stop := owner.AfterFunc(d, func() {
			delete(t.layoutEnds, id)
			if cl != nil {
				cl.remove()
				cl = nil
			}
			e.fn()
		})
		t.layoutEnds[id] = stop
		cl = owner.addCleanup(func() {
			delete(t.layoutEnds, id)
			stop()
		})
	})
}

// timeTransitionEnds runs each restyled node's OnTransitionEnd once its
// new transition or finite keyframe animation's time is over, in place of
// an earlier wait.
func (t *Tree) timeTransitionEnds() {
	reduce := t.root.Env().reduce.GetUntracked()
	for _, n := range t.ending {
		n.restyled = false
		if n.endStop != nil {
			n.endStop()
			n.nodeExtra.endStop = nil
		}
		if n.deleted {
			continue
		}
		var d time.Duration
		if !reduce {
			d = styleSettleTime(n.style)
		}
		t.within(n.owner, func() {
			n.ownExtra().endStop = n.owner.AfterFunc(d, func() {
				n.nodeExtra.endStop = nil
				if !n.deleted {
					n.h.transitionEnd()
				}
			})
		})
	}
	clear(t.ending)
	t.ending = t.ending[:0]
}

// PendingTransitionEnds reports whether a live view waits for its style transition or a layout animation waits for its OnEnd to run. It is nsgotest's: a step takes frames until it is false.
func (t *Tree) PendingTransitionEnds() bool {
	if len(t.layoutEnds) > 0 {
		return true
	}
	for _, n := range t.nodes {
		if n != nil && !n.deleted && !n.owner.Disposed() && n.endStop != nil {
			return true
		}
	}
	return false
}

// SetCommitProgressOnly marks commits made while on is true as caused solely by
// periodic media playback progress, for internal/engine and nsgotest target
// settling. Turning it off also clears any non-video progress flag seen during
// the pass.
func (t *Tree) SetCommitProgressOnly(on bool) {
	t.rt.commitProgressOnly = on
	if !on {
		t.rt.sawNonVideoProgress = false
	}
}

func hasNonProgressItem(items []driver.MountItem) bool {
	for i := range items {
		switch items[i].Kind {
		case driver.ItemAlert, driver.ItemOpenSurface, driver.ItemAnimation:
			return true
		case driver.ItemWindow:
			if w := items[i].Window(); w != nil && w.Action == driver.WindowDestroy {
				return true
			}
		}
	}
	return false
}

// shrinkItems drops the items' slice for a smaller one once a commit of n
// items left most of it unused: the slice the first commit grew would stay
// this tree's capacity for good, and a long list keep megabytes for the
// handful of items a busy commit sends.
func (t *Tree) shrinkItems(n int) {
	if c := cap(t.items); c >= 512 && c > 4*n {
		t.items = make([]driver.MountItem, 0, max(128, 2*n))
	}
}

// checkCommit commits again, laying every node out anew and comparing
// every node, and panics if that finds what the commit's marks missed.
func (t *Tree) checkCommit(needLayout bool) {
	t.checking = true
	defer func() { t.checking = false }()
	prevLayoutStats := t.rt.layoutStyles.activeStats
	t.rt.layoutStyles.activeStats = nil
	savedWork := t.work
	savedMeasures, savedHits := t.measures.Measures, t.measures.Hits
	savedPrepares, savedPreparedHits, savedLaidShared := t.measures.Prepares, t.measures.PreparedHits, t.measures.LaidShared
	savedTiming, savedTypeset := t.measures.Timing, t.measures.Typeset
	t.measures.Timing = false
	defer func() {
		t.rt.layoutStyles.activeStats = prevLayoutStats
		t.work = savedWork
		t.measures.Measures, t.measures.Hits = savedMeasures, savedHits
		t.measures.Prepares, t.measures.PreparedHits, t.measures.LaidShared = savedPrepares, savedPreparedHits, savedLaidShared
		t.measures.Timing, t.measures.Typeset = savedTiming, savedTypeset
	}()
	if resume := t.rt.suspendWork(); resume != nil {
		defer resume()
	}
	sent := len(t.items)
	if cap(t.checkFrames) < len(t.nodes) {
		t.checkFrames = make([]Bounds, len(t.nodes))
	} else {
		t.checkFrames = t.checkFrames[:len(t.nodes)]
	}
	for _, b := range t.boundaries {
		b.queued = false
	}
	clear(t.boundaries)
	t.boundaries = t.boundaries[:0]
	t.fastTextsOverflow = true
	for i, n := range t.nodes {
		if n != nil {
			t.checkFrames[i] = n.sent.frame
			if !n.deleted {
				if n.lstyle != nil {
					ls := n.layoutStyle()
					if !n.lstyle.Equal(&ls) {
						n.lstyle = nil
						needLayout = true
					}
				} else {
					needLayout = true
				}
				if n.layoutDirty {
					needLayout = true
				}
			}
		}
	}
	if needLayout {
		for _, n := range t.nodes {
			if n != nil && !n.deleted {
				n.layoutDirty = true
				n.invalidateLayout()
			}
		}
	}
	t.full = true
	t.commitRound(true)
	if missed := t.items[sent:]; len(missed) > 0 {
		var b strings.Builder
		for _, it := range missed {
			fmt.Fprintf(&b, " kind %d of view %d", it.Kind, it.ID)
			if it.Kind == driver.ItemFrame {
				var old Bounds
				if int(it.ID) < len(t.checkFrames) {
					old = t.checkFrames[it.ID]
				}
				fmt.Fprintf(&b, " (%v, sent %v)", it.Frame, old)
			}
			b.WriteString(";")
		}
		panic("core: a commit missed changes it should have sent:" + b.String())
	}
	// The full round left nothing marked, so the next commit may take
	// the fast path, which the check then covers too.
	t.clearFastTexts()
}

// flushCommands sends the commands queued since the last commit, giving
// each alert the app's text size as this commit lays text out, so one
// shown in the same commit as Scope.SetFontScale takes the new size.
func (t *Tree) flushCommands() {
	for _, c := range t.commands {
		if a, ok := c.Payload.(*driver.AlertConfig); ok && c.Kind == driver.ItemAlert {
			a.FontScale = t.fontScale
		}
	}
	t.items = append(t.items, t.commands...)
	clear(t.commands)
	t.commands = t.commands[:0]
}

// flushNonScrollCommands flushes commands except scroll moves when placeholder
// reflow is scheduling another commit round, so ItemScrollTo/ItemScrollBy run
// after the reflowed ItemScrollContent instead of being clamped to the
// pre-reflow content size.
func (t *Tree) flushNonScrollCommands() {
	kept := t.commands[:0]
	for _, c := range t.commands {
		if c.Kind == driver.ItemScrollTo || c.Kind == driver.ItemScrollBy {
			kept = append(kept, c)
			continue
		}
		if a, ok := c.Payload.(*driver.AlertConfig); ok && c.Kind == driver.ItemAlert {
			a.FontScale = t.fontScale
		}
		t.items = append(t.items, c)
	}
	clear(t.commands[len(kept):])
	t.commands = kept
}

func (t *Tree) commitRound(last bool) {
	t.changed = false
	t.fullRound, t.full = t.full, false
	if t.fullRound {
		t.backPlaces = nil
	}
	env := t.root.Env()
	if scale := env.fontScale.GetUntracked(); scale != t.fontScale {
		t.fontScale = scale
		t.fullRound = true
	}
	if ratio := env.ratio.GetUntracked(); ratio != t.ratio {
		// Texts round up to the new pixels and frames to them, so every
		// layout is laid out again.
		t.ratio = ratio
		t.fullRound = true
		t.measures.Clear()
		for _, n := range t.nodes {
			if n == nil {
				continue
			}
			if n.text != nil {
				n.text.releaseLaid()
				n.text.setFlag(tfHasStyleHash, false)
				if n.text.attachments > 0 {
					n.text.resent = true
				}
			}
			if n.attach != nil {
				n.layoutDirty = true
			}
			if n.input != nil {
				t.markResolve(n) // it is measured for the display's pixels
			}
		}
		t.relayoutAll()
	}
	rtl, lang, forced := env.rtl.GetUntracked(), t.shownLanguage(), env.forced.GetUntracked() != ""
	if rtl != t.rtl || lang != t.language || forced != t.forced || !t.directionSent {
		if rtl != t.rtl {
			t.setRTL(rtl)
		}
		if lang != t.language {
			t.fullRound = true
		}
		t.language, t.forced, t.directionSent = lang, forced, true
		t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemDirection, RTL: rtl, Language: lang, Forced: forced})
		t.fastTextsOverflow = true
	}
	if !t.fastTextsOverflow && !t.fullRound && !t.remounting && !t.checking &&
		!t.cull.dirty && len(t.cull.scrolled) == 0 && len(t.placeholderAsks) == 0 &&
		len(t.fastTexts) > 0 && len(t.stacks) == 0 && len(t.canvases) == 0 &&
		len(t.deleted) == 0 && len(t.commands) == 0 && len(t.classParents) == 0 && len(t.containerReaders) == 0 &&
		len(t.peerParents) == 0 && len(t.anchoredScrolls) == 0 &&
		len(t.edgePinned) == 0 && len(t.pendingOverflow) == 0 &&
		len(t.scrollAnchors) == 0 && len(t.labels) == 0 && len(t.tooltips) == 0 &&
		len(t.scrollTargets) == 0 && len(t.reveals) == 0 &&
		len(t.view.hosted) == 0 && len(t.frames) == 0 && !t.keysChanged &&
		!t.topBgDirty && !t.hasAttachments && !t.hasGroups && t.updateListsFn == nil &&
		t.nav == nil && len(t.backs) == 0 && !t.historyAgain &&
		(t.rt.address == nil || t.rt.address.pending == nil) &&
		t.syncDevDrawnFn == nil && t.bumpAudit == nil && len(t.reports) == 0 &&
		len(t.ending) == 0 && len(t.matchGone) == 0 && len(t.matchNew) == 0 &&
		t.commitFastTexts() {
		return
	}
	t.clearFastTexts()
	if t.fullRound {
		t.changed = true
		if len(t.tooltips) > 0 {
			t.tooltipsDirty = true
		}
	}
	if len(t.stacks) > 0 {
		w := 0
		for i, s := range t.stacks {
			if !s.deleted {
				t.navigate(s, t.topScreen(s))
				t.releaseUnclaimedLeaving(s)
				t.showTop(s)
				t.markScreens(s)
				if w != i {
					t.stacks[w] = s
				}
				w++
			} else {
				delete(t.navTops, s) // else the map keeps the removed stack and its subtree
			}
		}
		if w < len(t.stacks) {
			clear(t.stacks[w:]) // still in the array, which would keep the stacks removed
			t.stacks = t.stacks[:w]
		}
	}
	if t.pointersMoved {
		t.updatePointerEvents()
	}
	t.updatePeerStyles()
	t.updateClassKids()
	t.updateContainerReaders()
	t.resolve(t.view, textFields{Language: lang}, false)
	for range 4 {
		if !t.materializeIncompatiblePlaceholders() {
			break
		}
		t.updatePeerStyles()
		t.updateClassKids()
		t.updateContainerReaders()
		t.resolve(t.view, textFields{Language: lang}, false)
	}
	if t.updateLabels() {
		t.tooltipsDirty = true
		t.resolve(t.view, textFields{Language: lang}, false)
	}
	t.flushPrepareQueue()
	if len(t.anchoredScrolls) > 0 {
		t.anchorScrolls()
	}
	t.lap(phaseFlush)
	t.timeLayout()
	t.layoutContainers(lang)
	t.lap(phaseLayout)
	// Lists fill their windows from the layout, which may need another.
	for range 4 {
		if t.updateListsFn == nil || !t.updateListsFn() {
			t.lap(phaseLists)
			break
		}
		t.lap(phaseLists)
		t.updatePeerStyles()
		t.updateClassKids()
		t.updateContainerReaders()
		t.resolve(t.view, textFields{Language: lang}, false)
		if t.updateLabels() {
			t.tooltipsDirty = true
			t.resolve(t.view, textFields{Language: lang}, false)
		}
		t.flushPrepareQueue()
		t.lap(phaseFlush)
		t.timeLayout()
		t.layoutContainers(lang)
		t.lap(phaseLayout)
	}
	// Attachments take their texts' new widths: a text whose attachments
	// change size is built and laid out again before it is sent.
	for range 2 {
		if len(t.attachRefit) == 0 || !t.fitAttachments() {
			break
		}
		t.resolve(t.view, textFields{Language: lang}, false)
		t.flushPrepareQueue()
		t.lap(phaseFlush)
		t.timeLayout()
		t.layoutContainers(lang)
		t.lap(phaseLayout)
	}
	if t.updateListsFn != nil && t.updateLabels() {
		t.tooltipsDirty = true
		t.resolve(t.view, textFields{Language: lang}, false)
		t.flushPrepareQueue()
		t.lap(phaseFlush)
	}
	if t.flushListsFn != nil {
		t.flushListsFn()
		t.lap(phaseLists)
	}
	if len(t.edgePinned) > 0 {
		t.keepEdgePins()
	}
	t.updateTooltipDescriptions()
	if len(t.yielding) > 0 {
		t.updateYielding()
	}
	// System headers cover what the stacks' places decide.
	for range 2 {
		if t.nav == nil || !t.nav.sizeHeaders(t) {
			break
		}
		t.timeLayout()
	}
	t.updateScrollTargets()
	t.markHeaderScrolls()
	t.markEdgeScrolls()
	revealed := len(t.reveals)
	t.revealViews()
	if len(t.scrollAnchors) > 0 {
		t.keepAnchors()
	}
	if t.overlayOps != nil {
		if len(t.view.hosted) > 0 {
			t.overlayOps.placeTabStops(t, t.view)
		}
		for _, f := range t.frames {
			t.overlayOps.placeTabStops(t, f)
		}
	}
	t.sendSticky()
	if t.hasAttachments {
		t.fitAttachmentTexts(t.view)
	}
	t.sizeCanvases()
	t.lap(phaseLayout)
	clear(t.laidOut)
	t.laidOut = t.laidOut[:0]
	t.emitPictureInPictures()
	t.emitAccessories()
	if t.nav != nil {
		t.nav.emitHeaderViews(t)
	}
	t.checkPointerLock()
	var pendingNoReveal *node
	if n := t.focusNoReveal; n != nil {
		for _, it := range t.commands {
			if it.Kind == driver.ItemFocus && it.ID == n.id {
				pendingNoReveal = n
				break
			}
		}
	}
	t.makeCommanded()
	if pendingNoReveal != nil && t.focusNoReveal == pendingNoReveal {
		kept := false
		for _, it := range t.commands {
			if it.Kind == driver.ItemFocus && it.ID == pendingNoReveal.id {
				kept = true
				break
			}
		}
		if !kept {
			deferred := false
			for p := pendingNoReveal; p != nil; p = p.parent {
				if h := p.hoist; h != nil && h.anchorSample != nil && !h.anchorSample.ready {
					deferred = true
					break
				}
			}
			if !deferred {
				t.focusNoReveal = nil
			}
		}
	}
	t.lap(phaseCommands)
	t.batchLayoutTexts(t.view)
	t.lap(phaseText)
	t.emitPageMotions()
	t.emit(t.view)
	t.lap(phaseMount)
	t.syncPaced()
	t.lap(phaseCull)
	t.emitMoves()
	t.lap(phaseMount)
	t.cull.reflow = false
	t.syncCulled()
	t.syncRowOrders()
	for _, id := range t.released {
		if n := t.nodes[id]; n != nil {
			t.queueParentOverflow(n)
		}
	}
	t.flushOverflow()
	t.lap(phaseCull)
	// A jump can replace nearby placeholders with differently sized rows.
	// Finish the reveal against their layout in this commit, leaving new
	// requests (including those from layout handlers) for their own round.
	if revealed > 0 && (last || !t.cull.reflow || !t.changed) {
		t.reveals = slices.Delete(t.reveals, 0, revealed)
	}
	t.emitAnimation()
	t.lap(phaseMount)
	if t.typingMoved() {
		t.keysChanged = true
	}
	placesChanged := t.keysChanged
	if t.keysChanged {
		// What shows the keymap's owners shows the back handlers' too.
		t.keysChanged, t.backPlaces = false, nil
		t.items = append(t.items, driver.MountItem{Kind: driver.ItemKeymap, Payload: t.keymap(), HeldKeys: t.heldKeys, HeldMouseButtons: t.heldMouse, Field: t.typingField()})
		t.followHome()
	}
	t.syncKeyPlacesRead(placesChanged)
	t.emitStatusBar()
	if t.topBgDirty || len(t.deleted) > 0 || t.remounting {
		t.topBgDirty = false
		t.emitWindowBackground()
	}
	t.emitPageHead()
	t.emitHistory()
	t.keepShownMenu()
	if last || !t.cull.reflow || !t.changed {
		t.flushCommands()
	} else {
		t.flushNonScrollCommands()
	}
	t.lap(phaseCommands)
	t.emitMatches()
	t.emitReleased()
	t.emitDeletes()
	if len(t.deleted) > 0 {
		t.framesMoved = true
	}
	for _, id := range t.deleted {
		n := t.nodes[id]
		t.nodes[id] = nil
		if n != nil && n.created && n.hoist != nil && n.hoist.modal != nil && !n.hoist.dismissReported && t.modalOps != nil {
			t.modalOps.awaitDismissal(t, id, n)
			continue
		}
		if n != nil {
			n.releaseMemory()
		}
		t.free = append(t.free, id)
	}
	t.deleted = t.deleted[:0]
	t.lap(phaseMount)
	// In-round resolve/setFrame marks set t.changed before emit consumes them;
	// clear it when all round work has drained so the commit loop skips a
	// redundant empty round unless a post-emit callback below dirties the tree.
	if t.changed && !t.checking && t.updateListsFn == nil && !t.full &&
		!t.view.dirty && !t.view.dirtyKids &&
		!t.view.unresolved && !t.view.resolveKids &&
		!t.view.layoutDirty && len(t.boundaries) == 0 &&
		!t.hoistedDirty && !t.followMoved &&
		!t.focusMoved && !t.pointersMoved &&
		!t.keysChanged && !t.historyAgain && !t.topBgDirty &&
		!t.tooltipsDirty && len(t.dirtyTooltips) == 0 &&
		!t.cull.dirty && len(t.cull.scrolled) == 0 && !t.cull.reflow &&
		len(t.commands) == 0 && len(t.deleted) == 0 && len(t.released) == 0 &&
		len(t.moves) == 0 && len(t.pendingOverflow) == 0 &&
		len(t.attachRefit) == 0 && len(t.placeholderAsks) == 0 &&
		len(t.classParents) == 0 && len(t.peerParents) == 0 &&
		len(t.containerReaders) == 0 && len(t.relationRoots) == 0 &&
		len(t.fastTexts) == 0 && len(t.reveals) == 0 && len(t.waiting) == 0 &&
		len(t.listContentChanged) == 0 && len(t.pagesTurned) == 0 &&
		len(t.pips) == 0 && len(t.accessories) == 0 &&
		len(t.headerViews) == 0 && len(t.inputBars) == 0 &&
		len(t.frames) == 0 && len(t.view.hosted) == 0 &&
		t.nav == nil && len(t.stacks) == 0 &&
		(t.rt.address == nil || t.rt.address.pending == nil) {
		t.changed = false
	}
	for _, n := range t.laidOut {
		if !n.deleted && !t.inDiscardedScreen(n) && n.h.layout != nil {
			frame := n.frame
			t.within(n.owner, func() { n.h.layout(frame) })
		}
	}
	if devtools.Available && t.syncDevDrawnFn != nil {
		t.resolveLayoutMotion()
		t.syncDevDrawnFn(t.commitStart)
	}
	if devtools.Available && t.bumpAudit != nil {
		t.bumpAudit()
	}
	t.insetBars()
	t.reportFit()
	t.reportWatches()
	t.reportBoundsWatches()
	t.reportDirectionWatches()
	reports := t.reports
	t.reports = nil
	for _, r := range reports {
		if !r.owner.deleted && !t.inDiscardedScreen(r.owner) {
			t.within(r.owner.owner, r.fn)
		}
	}
	t.lap(phaseComponents)
}

// clearFastTexts resets the fast-text tracking list before a normal commit round.
func (t *Tree) clearFastTexts() {
	for _, n := range t.fastTexts {
		n.flags &^= flagFastText
	}
	clear(t.fastTexts)
	t.fastTexts = t.fastTexts[:0]
	t.fastTextsOverflow = false
}

// commitFastTexts resolves and emits plain text-content-only updates in O(dirty)
// without walking the tree when none of them change layout size.
func (t *Tree) commitFastTexts() bool {
	if t.rt.workObserved {
		return false
	}
	fastChanged := t.fastChanged[:0]
	for _, n := range t.fastTexts {
		if n.deleted || !n.created || n.hasFlag(flagPartsDirty) || n.text == nil || n.passed == nil {
			clear(fastChanged)
			t.fastChanged = fastChanged[:0]
			return false
		}
		tn := n.text
		if tn.attachments > 0 || len(tn.spans) > 0 || tn.lines != nil || tn.fit {
			clear(fastChanged)
			t.fastChanged = fastChanged[:0]
			return false
		}
		ratioChanged := tn.ratio != t.ratio
		if ratioChanged {
			tn.ratio, tn.minWidth = t.ratio, -1
		}
		tn.engine, tn.measures = t.text, &t.measures
		tn.setFlag(tfColorAtDraw, t.textColorAtDraw)
		fontChanged := tn.fonts != t.fonts || tn.fontStale
		var ts driver.TextStyle
		var shadow driver.TextShadow
		styleChanged := false
		if tn.resolved && !fontChanged && !ratioChanged {
			ts = tn.text.Style
			shadow = tn.text.Shadow
			if !n.passed.Color.IsDeferred() && n.passed.Color != ts.Color {
				if ts.Decoration != 0 {
					styleChanged = true
				} else {
					ts.Color = n.passed.Color
					n.color = n.passed.Color
				}
			}
			if !styleChanged && n.passed.WritingDirection == WritingAuto {
				if rtl := rtlText(tn.content); rtl != ts.RTL {
					ts.RTL = rtl
					ts.Align = sidedAlign(n.passed.TextAlign, rtl)
					tn.setFlag(tfHasStyleHash, false)
				}
			}
		} else {
			styleChanged = true
		}
		if styleChanged {
			inherited := *n.passed
			scale := tn.fontMultiplier(t.fontScale)
			pal := n.palette()
			ts = scaleText(inherited.textStyleWithPalette(pal), scale)
			ts.RTL = n.textRTL(inherited, tn.content)
			ts.Align = sidedAlign(ts.Align, ts.RTL)
			shadow = inherited.textShadowWithPalette(pal)
			if !tn.resolved || !ts.Equal(tn.text.Style) {
				tn.setFlag(tfHasStyleHash, false)
			} else if shadow == tn.text.Shadow && !fontChanged {
				styleChanged = false
			}
		}
		if tn.stale || !tn.resolved || fontChanged || styleChanged {
			lines, ellipsize := n.textLimits()
			if ellipsize == 0 {
				ellipsize = EllipsizeTail
			}
			textStr := tn.content
			if n.passed.TextTransform != 0 {
				textStr = n.passed.TextTransform.Apply(textStr)
			}
			at := driver.AttributedText{Text: textStr, Style: ts, MaxLines: lines,
				Ellipsize: ellipsize, Shadow: shadow}
			driver.UprightEmoji(&at)
			tn.stale = false
			changed := !tn.resolved || fontChanged
			if !changed {
				if !styleChanged && len(at.Spans) == 0 && len(tn.text.Spans) == 0 {
					changed = at.Text != tn.text.Text || at.Style.Color != tn.text.Style.Color ||
						at.Style.RTL != tn.text.Style.RTL || at.Style.Align != tn.text.Style.Align ||
						at.MaxLines != tn.text.MaxLines || at.Ellipsize != tn.text.Ellipsize
				} else {
					changed = !at.Equal(&tn.text)
				}
			}
			if changed {
				tn.dropTextLayout()
				if tn.laid != nil && tn.laid.layout != nil && !fontChanged {
					t.measures.PutLaidIfAbsent(tn.hash, tn.laid.box, &tn.text, tn.laid.layout)
				}
				tn.releaseLaid()
				hadPrev := tn.resolved
				oldHash := tn.hash
				tn.releasePrepared()
				tn.text = at
				if !tn.hasCacheFlag(tfHasStyleHash) || fontChanged {
					tn.styleHash = t.measures.StyleHash(tn.text.Style)
					tn.setFlag(tfHasStyleHash, true)
				}
				h := t.measures.HashWithStyle(&tn.text, tn.styleHash)
				same := hadPrev && h == oldHash && !fontChanged
				tn.hash, tn.fonts, tn.fontStale, tn.resolved = h, t.fonts, false, true
				if !hadPrev || fontChanged || styleChanged {
					t.setTextFontDeps(n)
				}
				tn.minWidth = -1
				tn.resent = true
				fastChanged = append(fastChanged, prepPending{n: n, same: same})
			}
		}
	}
	t.fastChanged = fastChanged
	singleFast := len(fastChanged) == 1
	if singleFast {
		fastChanged[0].n.text.setFlag(tfSingleFast, true)
	}
	if !singleFast && t.textPreparer != nil && len(fastChanged) >= prepareMinBatch {
		t.prepQueue = append(t.prepQueue, fastChanged...)
		t.flushPrepareQueue()
	}
	needsLayout := false
	for _, item := range fastChanged {
		if !item.same && !layout.MeasuresAsBefore(item.n) {
			t.markLayout(item.n)
			needsLayout = true
		}
	}
	if needsLayout {
		if singleFast {
			fastChanged[0].n.text.setFlag(tfSingleFast, false)
		}
		clear(t.fastChanged)
		t.fastChanged = t.fastChanged[:0]
		for _, n := range t.fastTexts {
			n.unresolved = false
			n.flags &^= flagFastText
			for p := n.parent; p != nil && p.resolveKids; p = p.parent {
				p.resolveKids = false
			}
		}
		return false
	}
	t.lap(phaseFlush)
	// All fast texts measured as before: emit directly and clear dirty/resolve marks.
	t.batchLayoutFastTexts(t.fastTexts)
	t.lap(phaseText)
	for _, n := range t.fastTexts {
		n.unresolved = false
		n.dirty = false
		n.flags &^= flagFastText
		for p := n.parent; p != nil && p.resolveKids; p = p.parent {
			p.resolveKids = false
		}
		for p := n.nativeParent(); p != nil && p.dirtyKids; p = p.nativeParent() {
			p.dirtyKids = false
		}
		tn := n.text
		if tn.resolved && (tn.pending != nil || tn.resent || tn.box != tn.sentBox) {
			tn.resent = false
			tn.sentBox = tn.box
			t.emitText(n)
		}
	}
	if singleFast {
		fastChanged[0].n.text.setFlag(tfSingleFast, false)
	}
	clear(t.fastChanged)
	t.fastChanged = t.fastChanged[:0]
	t.lap(phaseMount)
	t.emitStatusBar()
	t.emitPageHead()
	if len(t.commands) > 0 {
		t.keepShownMenu()
		t.flushCommands()
	}
	t.lap(phaseCommands)
	clear(t.fastTexts)
	t.fastTexts = t.fastTexts[:0]
	t.fastTextsOverflow = false
	return true
}

// resolve inherits text styles and directions down the tree and prepares
// changed text: in the nodes marked for it, and in every node inside one
// whose inherited fields changed, or everywhere when force is set.
func (t *Tree) resolve(n *node, inherited textFields, force bool) {
	t.resolveNode(n, inherited, nil, force)
}

func (t *Tree) resolveNode(n *node, inherited textFields, inheritedPS *Scope, force bool) {
	if n.screen != nil && n.screen.discarded {
		n.unresolved, n.resolveKids = false, false
		return
	}
	if end := n.owner.BeginWork(); end != nil {
		defer end()
	}
	force = force || t.fullRound
	// A text resolves its attachments itself.
	self := force || n.unresolved || n.resolveKids && n.text != nil
	if !self && !n.resolveKids {
		return
	}
	n.unresolved, n.resolveKids = false, false
	if !self && n.kind != 0 && n.passed != nil {
		pass := *n.passed
		var passPS *Scope
		if pass.paletteColor {
			passPS = t.paletteScope(n.owner)
		}
		for _, c := range n.children {
			if c.unresolved || c.resolveKids {
				t.resolveNode(c, pass, passPS, false)
			}
		}
		return
	}
	// A region resolves anew only as it is made or moves, with what it
	// holds.
	kids := force || self && n.kind == 0
	var pal driver.ColorLookup
	var palPtr *Palette
	if n.kind != 0 {
		var ps *Scope
		var b *textColorBinding
		wantInk := false
		if inherited.Color == 0 || inherited.paletteColor {
			ps = t.paletteScope(n.owner)
			if inherited.Color == 0 || inheritedPS != ps {
				b = t.ensurePaletteBinding(ps)
				inherited.Color = b.color
				inherited.paletteColor = true
				inheritedPS = ps
				wantInk = true
			}
		}
		wantPalette := n.usesPalette(inherited) || (n.canvas != nil && n.canvas.usesPalette())
		if wantPalette {
			if b == nil {
				if ps == nil {
					ps = t.paletteScope(n.owner)
				}
				b = t.ensurePaletteBinding(ps)
			}
			palPtr = b.palette
			pal = palPtr.lookup()
		}
		if wantInk || wantPalette || n.ink != nil {
			t.setPaletteSub(n, b, wantInk, wantPalette)
		}
		inherited = n.style.inheritWithPalette(inherited, pal)
		if n.style.Color != 0 && n.style.Color != CurrentColor {
			inherited.paletteColor = false
			inheritedPS = nil
		}
		if self && (n.passed == nil || inherited != *n.passed) {
			n.passed = t.rt.internTextFields(inherited)
			kids = true
		}
	}
	if !self {
		for _, c := range n.children {
			if kids || c.unresolved || c.resolveKids {
				t.resolveNode(c, inherited, inheritedPS, kids)
			}
		}
		return
	}
	if !t.fullRound || !n.created {
		textOnly := !force && n.created && !n.hasFlag(flagPartsDirty) && n.text != nil && n.text.attachments == 0 && n.nodeExtra == &zeroExtra
		if textOnly {
			t.markContent(n)
		} else {
			t.mark(n)
		}
	}
	if n.kind != 0 {
		// An element made apart meets the trigger around it here.
		if f := n.nativeParent(); f != nil && f.showsExpanded && !n.props.Expandable {
			t.restyleExpanded(n)
		}
		if n.color != inherited.Color {
			n.color = inherited.Color
			n.flags |= flagPartsDirty
		}
		rtl := t.rtl
		if d := inherited.LayoutDirection; d != 0 {
			rtl = d == DirectionRTL
		}
		if rtl != n.rtl {
			n.rtl = rtl
			n.flags |= flagPartsDirty
			// Physical classes (ml-*) follow the node's direction, which
			// its ancestors' styles may set apart from the app's.
			if tailwindEnabled {
				if c := n.cls; c != nil && c.list.env && c.env.rtl != rtl {
					t.setClassesRTL(n, rtl)
					t.restyle(n)
				} else if n.env != nil {
					t.restyle(n)
				}
			} else if n.env != nil {
				t.restyle(n)
			}
			n.lstyle = nil
			t.markLayout(n)
		}
	}
	switch {
	case n.icon != nil:
		// An icon paints in the text color it inherits.
		in := n.icon
		ts := t.scaled(inherited.textStyle())
		in.fontSize = ts.Font.Size
		if in.color.GetUntracked() != ts.Color {
			t.within(n.owner, func() { in.color.Set(ts.Color) })
		}
	case n.native != nil && n.native.symbol != nil:
		// A symbol stands for a character of its text.
		t.inheritSymbol(n, t.scaled(inherited.textStyle()))
	case n.canvas != nil:
		t.resolvePaint(n, &inherited, palPtr)
		if em := n.canvas.em; em != nil {
			// An Em canvas follows its font as text does, in an attachment as far as the text's own scaling goes.
			scale := t.fontScale
			if inherited.attachScale > 0 {
				scale = inherited.attachScale
			}
			if fs := scaleText(inherited.textStyle(), scale).Font.Size; fs != em.fontSize {
				em.fontSize = fs
				if signal := n.canvas.measureFont; signal != nil {
					t.within(n.owner, func() { signal.Set(fs) })
				}
				t.markLayout(n)
			}
		}
	case n.text != nil:
		tn := n.text
		sel := tn.selectable
		if sel == SelectableAuto {
			switch inherited.UserSelect {
			case UserSelectText:
				sel = SelectableOn
			case UserSelectNone:
				sel = SelectableOff
			}
		}
		selColor := inherited.resolveSelectionColor(pal)
		if n.props.SelectionColor != selColor || n.props.Selectable != sel {
			p := n.ownProps()
			p.SelectionColor = selColor
			p.Selectable = sel
			n.flags |= flagPartsDirty
		}
		if noWrap := inherited.WhiteSpace == WhiteSpaceNoWrap; noWrap != tn.noWrap {
			tn.noWrap = noWrap
			tn.dropTextLayout()
			tn.resent = true
			t.markLayout(n)
		}
		if tn.ratio != t.ratio {
			tn.ratio, tn.minWidth = t.ratio, -1
		}
		tn.engine, tn.measures = t.text, &t.measures
		tn.setFlag(tfColorAtDraw, t.textColorAtDraw)
		if inherited.TextAlignVertical != tn.alignV {
			tn.alignV = inherited.TextAlignVertical
			tn.dropTextLayout()
			tn.resent = true
		}
		scale := tn.fontMultiplier(t.fontScale)
		ts := scaleText(inherited.textStyleWithPalette(pal), scale)
		ts.RTL = n.textRTL(inherited, tn.content)
		ts.Align = sidedAlign(ts.Align, ts.RTL)
		sized := tn.attachments > 0 && t.sizeAttachments(n, inherited, scale, kids)
		shadow := inherited.textShadowWithPalette(pal)
		fontChanged := tn.fonts != t.fonts || tn.fontStale
		styleEq := tn.resolved && !fontChanged && ts.Equal(tn.text.Style)
		if tn.stale || sized || !styleEq || shadow != tn.text.Shadow {
			lines, ellipsize := n.textLimits()
			at := driver.AttributedText{Text: inherited.TextTransform.Apply(tn.content), Style: ts, MaxLines: lines,
				Ellipsize: ellipsize, Shadow: shadow}
			if at.Ellipsize == 0 {
				at.Ellipsize = EllipsizeTail
			}
			if len(tn.spans) > 0 {
				var b strings.Builder
				totalBytes := 0
				for k := range tn.spans {
					if tn.spans[k].attach != nil {
						totalBytes += 3
					} else {
						totalBytes += len(tn.spans[k].content)
					}
				}
				b.Grow(totalBytes)
				at.Spans = make([]driver.TextSpan, 0, len(tn.spans))
				for k := range tn.spans {
					sp := &tn.spans[k]
					start := b.Len()
					if w := sp.attach; w != nil {
						b.WriteRune(driver.AttachmentRune)
						tn.spans[k].end = b.Len()
						tn.spans[k].hidden = sp.style.Visibility == VisibilityHidden
						at.Attachments = append(at.Attachments, driver.TextAttachment{Offset: start,
							Size: w.attach.size, Align: w.attach.align, Descent: w.attach.descent})
						var copyItem *driver.ClipboardItem
						if sp.copyItem != nil {
							item := driver.ClipboardItemWithPlain(sp.copyItem, sp.content)
							copyItem = &item
						} else if sp.content != "" {
							if attached := attachmentCopyItem(w); attached != nil {
								item := driver.ClipboardItemWithPlain(attached, sp.content)
								copyItem = &item
							}
						}
						at.Spans = append(at.Spans, driver.TextSpan{Start: start, End: b.Len(), Style: ts, Cursor: sp.style.Cursor, Copy: sp.content, CopyItem: copyItem, TestID: sp.testID})
						continue
					}
					spStyle := &sp.style
					var hoveredStyle Style
					if spStyle.Hover != nil && tn.mouse != nil && k == tn.mouse.hovered-1 {
						hoveredStyle = spStyle.Merge(*spStyle.Hover)
						spStyle = &hoveredStyle
					}
					own := spStyle.inheritWithPalette(inherited, pal)
					text := own.TextTransform.Apply(sp.content)
					left, right := validEdge(spStyle.Padding.Left, false), validEdge(spStyle.Padding.Right, false)
					if ts.RTL {
						left, right = right, left
					}
					if text != "" && left > 0 {
						at.Attachments = append(at.Attachments, driver.TextAttachment{Offset: b.Len(), Size: Size{Width: left}, Spacer: true})
						b.WriteRune(driver.AttachmentRune)
						b.WriteString(driver.PaddingGlue)
					}
					b.WriteString(text)
					if text != "" && right > 0 {
						b.WriteString(driver.PaddingGlue)
						at.Attachments = append(at.Attachments, driver.TextAttachment{Offset: b.Len(), Size: Size{Width: right}, Spacer: true})
						b.WriteRune(driver.AttachmentRune)
					}
					spanStyle := scaleText(own.textStyleWithPalette(pal), scale)
					spanStyle.BaselineShift = spanBaselineShift(*spStyle, ts.Font.Size, spanStyle)
					spanStyle.RTL, spanStyle.LineBreak = ts.RTL, ts.LineBreak
					spanStyle.Align = sidedAlign(spanStyle.Align, ts.RTL)
					tn.spans[k].end = b.Len()
					span := driver.TextSpan{
						Start: start, End: b.Len(), Style: spanStyle, Padded: b.Len()-start > len(text),
						Cursor: spStyle.Cursor, Link: sp.press != nil, TextPress: tn.ownPress,
						ContextMenu: n.h.contextMenu == nil && sp.contextMenu != nil, TestID: sp.testID,
						Background: driver.TextBackground{
							Color: spStyle.resolveBackground(spanStyle.Color, pal), Radius: spStyle.CornerRadius,
							Top: spStyle.BackgroundInsetTop, Bottom: spStyle.BackgroundInsetBottom,
						}}
					if o := spStyle.Opacity.Value(); o < 1 {
						fadeSpan(&span, o)
					}
					if spStyle.Visibility == VisibilityHidden {
						// In place: laid out, skipped as the engine draws, no link.
						span.Hidden, span.Link, span.ContextMenu, span.Background = true, false, false, driver.TextBackground{}
					} else {
						driver.SetSpanMenu(&span, sp.menu)
					}
					tn.spans[k].hidden = span.Hidden
					at.Spans = append(at.Spans, span)
				}
				at.Text = b.String()
			}
			driver.UprightEmoji(&at)
			tn.stale = false
			if !tn.resolved || !at.Equal(&tn.text) || fontChanged {
				tn.dropTextLayout()
				if tn.laid != nil && tn.laid.layout != nil && !fontChanged {
					t.measures.PutLaidIfAbsent(tn.hash, tn.laid.box, &tn.text, tn.laid.layout)
				}
				tn.releaseLaid()
				hadPrev := tn.resolved
				oldHash := tn.hash
				oldHadSpans := len(tn.text.Spans) > 0
				tn.releasePrepared()
				// A text that lays out as before, its colors aside, or
				// that measures as before, lays nothing out: only its own
				// lines change. Attachments are placed by them.
				// Prepared from tn.text, at stays on the stack.
				tn.text = at
				if !styleEq || !tn.hasCacheFlag(tfHasStyleHash) {
					tn.styleHash = t.measures.StyleHash(tn.text.Style)
					tn.setFlag(tfHasStyleHash, true)
				}
				h := t.measures.HashWithStyle(&tn.text, tn.styleHash)
				same := hadPrev && h == oldHash && !fontChanged
				tn.hash, tn.fonts, tn.fontStale, tn.resolved = h, t.fonts, false, true
				if !styleEq || len(at.Spans) > 0 || oldHadSpans {
					t.setTextFontDeps(n)
				}
				tn.minWidth = -1
				tn.resent = true
				if t.textPreparer != nil && tn.attachments == 0 {
					t.prepQueue = append(t.prepQueue, prepPending{n: n, same: same})
				} else if tn.attachments > 0 || !same && !layout.MeasuresAsBefore(n) {
					t.markLayout(n)
				}
			} else if !sameSpanMenusExact(tn.text.Spans, at.Spans) {
				for i := range tn.text.Spans {
					driver.SetSpanMenu(&tn.text.Spans[i], driver.SpanMenu(&at.Spans[i]))
				}
				tn.resent = true
				t.mark(n)
			}
		}
	case n.input != nil:
		in := n.input
		in.config.PlaceholderColor = inherited.resolvePlaceholderColor(pal)
		in.config.SelectionColor = inherited.resolveSelectionColor(pal)
		in.config.CaretColor = n.style.resolveCaretColor(inherited.Color, pal)
		in.config.AccentColor = in.themeCaret
		if in.config.SelectionColor == 0 {
			in.config.SelectionColor = in.themeSelection
			if in.config.CaretColor == 0 {
				in.config.CaretColor = in.themeCaret
			}
		}
		ts := scaleText(inherited.textStyleWithPalette(pal), fontMultiplier(t.fontScale, in.noScale, in.maxScale))
		// Fields break lines as the platform does, and are measured so.
		ts.LineBreak = 0
		ts.RTL = n.textRTL(inherited, in.value)
		ts.Align = sidedAlign(ts.Align, ts.RTL)
		if !ts.Equal(in.config.Style) || in.lineH == 0 {
			in.config.Style = ts
			p := t.text.Prepare(&driver.AttributedText{Text: "Ag", Style: ts})
			in.lineH = p.Measure(Auto).Height
			p.Release()
			t.setInputFontDeps(n)
			t.markLayout(n)
		}
		in.ratio = t.ratio
		t.prepareInput(n)
	}
	if n.text != nil {
		// Its attachments it resolved; the host of its spans' tooltip
		// resolves as a view's children do.
		for _, c := range n.children {
			if c.attach == nil && (kids || c.unresolved || c.resolveKids) {
				t.resolveNode(c, inherited, inheritedPS, kids)
			}
		}
		return
	}
	for _, c := range n.children {
		if kids || c.unresolved || c.resolveKids {
			t.resolveNode(c, inherited, inheritedPS, kids)
		}
	}
}

// sidedAlign turns an alignment to a side into one to the start or the
// end of text that runs right to left when rtl.
func sidedAlign(a TextAlign, rtl bool) TextAlign {
	switch {
	case a == TextAlignLeft && !rtl, a == TextAlignRight && rtl:
		return TextAlignStart
	case a == TextAlignLeft, a == TextAlignRight:
		return TextAlignEnd
	}
	return a
}

// textRTL reports whether text node n, styled inherited, writes content
// right to left.
func (n *node) textRTL(inherited textFields, content string) bool {
	switch inherited.WritingDirection {
	case WritingLTR:
		return false
	case WritingRTL:
		return true
	case WritingAuto:
		if n.text != nil && len(n.text.spans) > 0 {
			var b strings.Builder
			for _, sp := range n.text.spans {
				if sp.attach == nil { // an attachment's content is what it copies as
					b.WriteString(sp.content)
				}
			}
			content = b.String()
		}
		return rtlText(content)
	}
	return n.rtl
}

// attachmentSpace is the space attachments are laid out in on an axis
// their text gives them no size on: they take their content's.
const attachmentSpace = 1 << 20

// fitAttachments lays the attachments of the texts whose content width
// changed out again in it, and reports whether one of them changed size:
// those texts are then resolved again, with their attachments' new sizes,
// for the caller to lay out again before they are sent. A text fitted
// once in a commit that takes another width from them (sized by its
// content, they by its width, a cyclic percentage) keeps them at their
// size, so later layouts at that width do not fit and widen it again.
func (t *Tree) fitAttachments() bool {
	resized := false
	for _, n := range t.attachRefit {
		tn := n.text
		if n.deleted || tn == nil || tn.attachments == 0 || n.hidden {
			continue
		}
		width := tn.box.Size.Width
		as := tn.ensureAttachState()
		if _, fitted := t.attachFitted[n]; fitted {
			as.settledWidth = width
			continue
		}
		if as.attachLaid && (as.attachWidth == width || as.settledWidth == width) {
			continue
		}
		as.attachWidth, as.settledWidth, as.attachLaid = width, -1, true
		if t.attachFitted == nil {
			t.attachFitted = make(map[*node]struct{})
		}
		t.attachFitted[n] = struct{}{}
		changed := false
		for _, sp := range tn.spans {
			w := sp.attach
			if w == nil {
				continue
			}
			t.layoutRoot(w, tn.attachmentSpace(), false)
			t.syncFrames(w)
			l := w.roundedLayout()
			if size := (Size{Width: Points(l.Size.Width), Height: Points(l.Size.Height)}); size != w.attach.size {
				w.attach.size = size
				changed = true
			}
		}
		if changed {
			if tn.fitState != nil {
				tn.fitState.fitStale = true
			}
			tn.stale = true
			t.markResolve(n)
			resized = true
		}
	}
	clear(t.attachRefit)
	t.attachRefit = t.attachRefit[:0]
	return resized
}

// sizeAttachments resolves and lays out the attachments of text n, each a layout root in the text's width (attachmentSpace), with scale the user's text size setting as far as the text takes it, and reports whether a size or where one sits in its line changed.
func (t *Tree) sizeAttachments(n *node, inherited textFields, scale float32, force bool) bool {
	changed := false
	inherited.attachScale = scale
	var inheritedPS *Scope
	if inherited.paletteColor {
		inheritedPS = t.paletteScope(n.owner)
	}
	for _, sp := range n.text.spans {
		w := sp.attach
		if w == nil {
			continue
		}
		t.resolveNode(w, inherited, inheritedPS, force)
		if w.layoutDirty {
			if n.text.fitState != nil {
				n.text.fitState.fitStale = true
			}
			t.layoutRoot(w, n.text.attachmentSpace(), false)
			t.syncFrames(w)
			l := w.roundedLayout()
			if size := (Size{Width: Points(l.Size.Width), Height: Points(l.Size.Height)}); size != w.attach.size {
				w.attach.size = size
				changed = true
			}
		}
		align := w.verticalAlign()
		descent := t.baselineDescent(w, align)
		if align != w.attach.align || descent != w.attach.descent {
			w.attach.align, w.attach.descent = align, descent
			changed = true
		}
	}
	return changed
}

// baselineDescent is how far attachment view w, aligned as align says, reaches below the line's baseline. Text inside an attachment supplies the baseline of its first line, while an Em canvas supplies its declared descent.
func (t *Tree) baselineDescent(w *node, align VerticalAlign) Points {
	if align != 0 && align != VerticalAlignBaseline {
		return 0
	}
	c := w
	if kids := w.flatChildren(); len(kids) == 1 {
		c = kids[0]
	}
	if c.native != nil && c.native.symbol != nil {
		l := c.roundedLayout()
		descent := c.native.symbol.descentAt(Size{Width: Points(l.Size.Width), Height: Points(l.Size.Height)})
		if c != w {
			return max(Points(w.roundedLayout().Size.Height)-Points(l.Location.Y)-Points(l.Size.Height)+descent, 0)
		}
		return descent
	}
	if c.canvas == nil || c.canvas.em == nil {
		if baseline, ok := t.firstTextBaseline(w); ok {
			return max(Points(w.roundedLayout().Size.Height)-baseline, 0)
		}
		return 0
	}
	l := c.roundedLayout()
	h := Points(w.roundedLayout().Size.Height)
	if c != w {
		// Its frame in w's.
		bottom := Points(l.Location.Y) + Points(l.Size.Height)
		return max(h-bottom+c.canvas.em.descentAt(Size{Width: Points(l.Size.Width), Height: Points(l.Size.Height)}), 0)
	}
	return c.canvas.em.descentAt(Size{Width: Points(l.Size.Width), Height: h})
}

// attachmentCopyItem returns the first non-nil clipboard item supplied by a visible canvas in attachment wrapper w's subtree.
func attachmentCopyItem(w *node) *driver.ClipboardItem {
	if w == nil || w.style.Display == DisplayNone || w.style.Visibility == VisibilityHidden {
		return nil
	}
	if w.canvas != nil && w.canvas.copyItem != nil {
		return w.canvas.copyItem
	}
	for _, c := range w.flatChildren() {
		if item := attachmentCopyItem(c); item != nil {
			return item
		}
	}
	return nil
}

// markAttachmentCopyChanged marks an attachment's enclosing text stale when its canvas's clipboard item changes.
func (t *Tree) markAttachmentCopyChanged(n *node) {
	for p := n; p != nil; p = p.parent {
		if p.attach != nil {
			if p.parent != nil && p.parent.text != nil {
				p.parent.text.stale = true
				t.markResolve(p.parent)
			}
			return
		}
	}
}

// firstTextBaseline returns the first laid-out text baseline in n's subtree, measured from n's top. It lets an inline view containing text participate in its surrounding line's baseline alignment.
func (t *Tree) firstTextBaseline(n *node) (Points, bool) {
	if n.style.Display == DisplayNone || n.style.Visibility == VisibilityHidden {
		return 0, false
	}
	if tn := n.text; tn != nil && tn.resolved && tn.text.Text != "" {
		as := tn.ensureAttachState()
		if !as.baselineSet {
			tn.pending = t.layoutText(n)
			t.mark(n)
			y, ok := firstLineBaseline(tn.pending.Layout)
			as.baselineY, as.baselineOK, as.baselineSet = tn.pending.Content.Origin.Y+y, ok, true
		}
		return as.baselineY, as.baselineOK
	}
	for _, child := range n.flatChildren() {
		if child.style.Position == Absolute {
			continue
		}
		if baseline, ok := t.firstTextBaseline(child); ok {
			return child.frame.Origin.Y + baseline, true
		}
	}
	return 0, false
}

func firstLineBaseline(l driver.TextLayout) (Points, bool) {
	if lines, ok := l.(interface{ FirstBaseline() (Points, bool) }); ok {
		return lines.FirstBaseline()
	}
	if lines, ok := l.(LineLayout); ok {
		if rows := lines.TextLines(); len(rows) > 0 {
			line := rows[0]
			leading := line.Bounds.Size.Height - line.Ascender - line.Descender
			return line.Bounds.Origin.Y + line.Ascender + leading/2, true
		}
	}
	return 0, false
}

// verticalAlign is where attachment view w sits in its line: its span's
// VerticalAlign, else that of the one view the attachment made.
func (w *node) verticalAlign() VerticalAlign {
	if a := w.style.VerticalAlign; a != 0 {
		return a
	}
	if kids := w.flatChildren(); len(kids) == 1 {
		return kids[0].style.VerticalAlign
	}
	return 0
}

// placeAttachments puts the views of text n's attachments where layout
// put their placeholders, hiding those its line limit cut off.
func (t *Tree) placeAttachments(n *node, l driver.TextLayout) {
	al, _ := l.(AttachmentLayout)
	i := 0
	for _, sp := range n.text.spans {
		w := sp.attach
		if w == nil {
			continue
		}
		i = nextViewAttachment(n.text.text.Attachments, i)
		var b Bounds
		ok := false
		if al != nil {
			b, ok = al.Attachment(i)
		}
		i++
		if w.attach.cut != !ok {
			w.attach.cut = !ok
			t.framesMoved = true
			t.mark(w)
		}
		if ok {
			b.Origin.X += n.text.shownBox.Origin.X
			b.Origin.Y += n.text.shownBox.Origin.Y
			t.setFrame(w, Bounds{Origin: t.onPixel(b.Origin), Size: w.attach.shownSize()})
		}
	}
}

// sizeCanvases tells canvases their laid-out size, which draws those
// that changed.
func (t *Tree) sizeCanvases() {
	if len(t.canvases) == 0 {
		return
	}
	w := 0
	for i, n := range t.canvases {
		if n.deleted {
			continue
		}
		if w != i {
			t.canvases[w] = n
		}
		w++
		if t.inDiscardedScreen(n) {
			continue
		}
		if n.canvas.size.GetUntracked() != n.frame.Size {
			size := n.frame.Size
			t.within(n.owner, func() { n.canvas.size.Set(size) })
		}
	}
	if w < len(t.canvases) {
		clear(t.canvases[w:])
		t.canvases = t.canvases[:w]
	}
}

// within2 runs fn under n's owner and returns its result.
func (t *Tree) within2(n *node, fn func() bool) (r bool) {
	t.within(n.owner, func() { r = fn() })
	return r
}

// scaled applies the user's text size setting.
func (t *Tree) scaled(ts driver.TextStyle) driver.TextStyle { return scaleText(ts, t.fontScale) }

// scaleText multiplies ts's font size and line height by scale.
func scaleText(ts driver.TextStyle, scale float32) driver.TextStyle {
	if s := Points(scale); s != 1 && s > 0 {
		ts.Font.Size *= s
		ts.LineHeight *= s
	}
	return ts
}

// frameTravel returns the longest edge movement between two frames.
func frameTravel(a, b Bounds) Points {
	return Points(max(
		math.Abs(float64(a.Origin.X-b.Origin.X)),
		math.Abs(float64(a.Origin.Y-b.Origin.Y)),
		math.Abs(float64(a.Size.Width-b.Size.Width)),
		math.Abs(float64(a.Size.Height-b.Size.Height)),
	))
}

// emit sends what changed of view n and the views inside it, visiting
// only those marked, and reports whether n moved, resized or changed how
// it shows, which its parent's overflow area follows.
func (t *Tree) emit(n *node) bool {
	if end := n.owner.BeginWork(); end != nil {
		defer end()
	}
	self := n.dirty || t.fullRound
	if !self && !n.dirtyKids {
		return false
	}
	n.dirty, n.dirtyKids = false, false
	first := !n.created
	moved := false
	if n.childrenDirty && t.rt.confined {
		if c := confines(n); c != n.confines {
			n.confines = c
			n.flags |= flagPartsDirty
			self = true
		}
	}
	if self {
		moved = t.emitParts(n)
	}
	var kids []*node
	if len(n.children) != 0 ||
		n.nodeExtra != &zeroExtra && (len(n.hosted) != 0 || n.input != nil && n.input.barHost != nil) ||
		n.text != nil && n.text.attachments > 0 {
		kids = n.nativeChildrenWith(t.hasStacked)
	}
	if len(n.sent.children) == 0 && len(kids) > 16 {
		t.items = slices.Grow(t.items, len(kids)*3)
	}
	cullQuiet := !t.fullRound && !t.views.off && !t.cull.dirty && len(t.cull.scrolled) == 0
	kidsMoved, held := false, false
	for _, c := range kids {
		if !c.created {
			if cullQuiet && !c.dirty && !c.dirtyKids && c.pace == paceCulled {
				held = true
				continue
			}
			if t.holdView(n, c) {
				held = true
				if c.dirty {
					kidsMoved = true
				}
				continue
			}
		}
		if c.dirty || c.dirtyKids || t.fullRound {
			wasCreated := c.created
			if t.emit(c) {
				kidsMoved = true
			}
			if !wasCreated && c.created {
				n.childrenDirty = true
			}
		}
	}
	if n.childrenDirty {
		if held {
			t.syncChildren(n, madeChildren(kids))
		} else {
			t.syncChildren(n, kids)
		}
		if (t.hasStacked || n.list != nil) && t.reported.TreeOrder {
			t.syncTreeOrder(n)
		}
		n.childrenDirty = false
		n.flags &^= flagChildrenQueued
		kidsMoved = true
	}
	// The root view's overflow is its overlays shown past the window, where
	// they take the pointer (beyondwindow.go).
	if (n != t.view || t.overlayRoom != nil || n.sent.overflow != (Bounds{})) && (self || kidsMoved) {
		var area Bounds
		var transformed bool
		if len(kids) != 0 {
			area, transformed = n.overflowArea(kids)
		}
		if area != n.sent.overflow || transformed != n.sent.transformed {
			n.sent.overflow, n.sent.transformed = area, transformed
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemOverflow, ID: n.id, Frame: area, Transformed: transformed})
			moved = true
		}
	}
	if self && (first || n.frame != n.sent.frame) {
		if !first {
			t.reframed = append(t.reframed, reframed{n, n.sent.frame})
		}
		n.sent.frame = n.frame
		t.items = append(t.items, driver.MountItem{Kind: driver.ItemFrame, ID: n.id, Frame: n.frame})
		t.topBgDirty = true
		if n.h.layout != nil {
			t.laidOut = append(t.laidOut, n)
		}
		moved = true
	}
	return moved
}

// emitParts sends what changed of n's own parts, creating its view the
// first time, and reports whether its view style changed.
func (t *Tree) emitParts(n *node) bool {
	if n.created && !t.fullRound && !n.hasFlag(flagPartsDirty) && n.style.Animated == nil {
		if n.nodeExtra == &zeroExtra {
			if tn := n.text; tn != nil {
				if tn.attachments == 0 && !tn.text.HasHidden() {
					if tn.resolved && (tn.pending != nil || tn.resent || tn.box != tn.sentBox) {
						tn.resent = false
						tn.sentBox = tn.box
						t.emitText(n)
					}
					return false
				}
			} else if n.kind == driver.KindView {
				return false
			}
		} else if n.anim == nil && n.hoist == nil && n.screen == nil && n.fx == nil &&
			(n.viewMenu == nil || !n.viewMenu.dirty) {
			switch n.kind {
			case driver.KindView:
				if n.pip == nil {
					return false
				}
			case driver.KindText:
				if tn := n.text; tn != nil && tn.attachments == 0 && !tn.text.HasHidden() {
					if tn.resolved && (tn.pending != nil || tn.resent || tn.box != tn.sentBox) {
						tn.resent = false
						tn.sentBox = tn.box
						t.emitText(n)
					}
					return false
				}
			case driver.KindImage:
				if n.image != nil {
					return false
				}
			case driver.KindCanvas:
				if cn := n.canvas; cn != nil && !cn.fresh {
					return false
				}
			case driver.KindScroll:
				if sc := n.scroll; sc != nil && t.nav == nil &&
					!(devtools.Available && t.devDrawn != nil && n.bound != nil) &&
					!sc.resend && !sc.flexContent && sc.sent.HeaderInset == 0 &&
					sc.by == (Point{}) && sc.asked == (Point{}) && sc.to == nil &&
					sc.content == sc.sentContent && sc.sentFitted == n.fittedContent(&sc.sent) {
					return false
				}
			}
		}
	}
	n.flags &^= flagPartsDirty
	first := !n.created
	styled := false
	if first {
		t.items = append(t.items, driver.MountItem{Kind: driver.ItemCreate, ID: n.id, View: n.kind})
		if n.match != "" {
			t.matchNew = append(t.matchNew, n)
		}
		n.created, n.pace = true, 0
		t.views.made++
		t.cullMadeOutside(n)
		t.queueParentOverflow(n)
	}
	// What goes into an item is a copy made only when it is sent: the
	// comparison alone would otherwise put both values on the heap for
	// every view of every commit.
	// A new view starts in the default style with no props and no events
	// on every backend, so they are sent only when they differ.
	if first {
		n.sent.viewStyle, n.sent.props, n.sent.events = &defaultViewStyle, &zeroViewProps, 0
		n.flags &^= flagSentVSOwned
	}
	// A check of the commit (checkCommit) takes neither shortcut below, holding what they sent to viewStyle and sentPropsWith.
	if !t.checking && n.isDefaultViewStyle() {
		if n.sent.viewStyle != &defaultViewStyle && *n.sent.viewStyle != defaultViewStyle {
			n.sent.viewStyle = &defaultViewStyle
			n.flags &^= flagSentVSOwned
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemViewStyle, ID: n.id, ViewStyle: &defaultViewStyle})
			styled = true
			t.topBgDirty = true
		}
	} else {
		var vs driver.ViewStyle
		if !t.checking && n.style.CursorImage == nil && (n.nodeExtra == &zeroExtra || n.canvas == nil && n.cursorPixels == nil) {
			n.fillSimpleViewStyleWithCache(&vs, &t.effectsCache)
		} else {
			vs = n.viewStyle()
		}
		if vs != *n.sent.viewStyle {
			var sent *driver.ViewStyle
			switch {
			case vs == defaultViewStyle:
				n.sent.viewStyle = &defaultViewStyle
				n.flags &^= flagSentVSOwned
				sent = &defaultViewStyle
			case n.hasFlag(flagSentVSOwned), n.dyn != nil && !first:
				sent = t.cacheDynamicViewStyle(vs)
				n.sent.viewStyle = sent
				n.flags &^= flagSentVSOwned
			default:
				sent = t.internTreeViewStyle(vs)
				n.sent.viewStyle = sent
			}
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemViewStyle, ID: n.id, ViewStyle: sent})
			styled = true
			t.topBgDirty = true
		}
	}
	simpleProps := !t.checking && len(t.tooltips) == 0 &&
		(n.nodeExtra == &zeroExtra || n.appearance == 0 && n.hoist == nil && n.input == nil && n.native == nil && n.responder == nil && n.tip == nil && n.labels == nil && n.tooltipDescription == "" && !n.yielded &&
			(n.screen == nil || !n.screen.under && !n.screen.leaving)) &&
		n.props.Appearance == 0 &&
		(n.props.Accessible != AccessibleYes || n.props.Label != "") &&
		(n.text == nil || n.props.Label != "" || !n.text.text.HasHidden())
	if simpleProps {
		if n.props != n.sent.props && *n.props != *n.sent.props {
			p := *n.props
			rest := p
			rest.Label = n.sent.props.Label
			labelOnly := !first && rest == *n.sent.props
			var sp *driver.ViewProps
			switch p {
			case zeroViewProps:
				sp = &zeroViewProps
			case defaultTextProps:
				sp = &defaultTextProps
			default:
				cp := p
				sp = &cp
			}
			n.sent.props = sp
			if labelOnly {
				t.items = append(t.items, driver.MountItem{Kind: driver.ItemAccessibilityLabel, ID: n.id, Value: p.Label})
			} else {
				t.items = append(t.items, driver.MountItem{Kind: driver.ItemViewProps, ID: n.id, ViewProps: sp})
			}
		}
	} else if p := n.sentPropsWith(len(t.tooltips) > 0); p != *n.sent.props {
		// A label changing alone goes alone: it is the one that follows
		// app state (a count, a price).
		rest := p
		rest.Label = n.sent.props.Label
		labelOnly := !first && rest == *n.sent.props
		var sp *driver.ViewProps
		switch p {
		case zeroViewProps:
			sp = &zeroViewProps
		case defaultTextProps:
			sp = &defaultTextProps
		default:
			cp := p
			sp = &cp
		}
		n.sent.props = sp
		if labelOnly {
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemAccessibilityLabel, ID: n.id, Value: p.Label})
		} else {
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemViewProps, ID: n.id, ViewProps: sp})
		}
	}
	if n.style.Animated != nil || n.anim != nil {
		t.bindAnimated(n)
	}
	if !n.transformed && n.mayTransform() {
		// Its parent's hit tests look for it anywhere from now on.
		n.transformed, styled = true, true
	}
	ev := n.events()
	if devtools.Available && t.devDrawn != nil && n.scroll != nil && n.bound != nil && n.bound.scroll != (AnimatedXY{}) {
		ev |= 1 << driver.EventScrollEnd
	}
	if ev != n.sent.events {
		n.sent.events = ev
		t.items = append(t.items, driver.MountItem{Kind: driver.ItemEvents, ID: n.id, Events: ev})
	}
	if m := n.viewMenu; m != nil && (m.dirty || first && len(m.entries) > 0) {
		m.dirty = false
		t.items = append(t.items, driver.NewViewMenuItem(n.id, m.entries))
	}
	if m := n.contextMenu; m != nil && (m.dirty || first && len(m.entries) > 0) {
		m.dirty = false
		t.items = append(t.items, driver.NewViewContextMenuItem(n.id, m.entries))
	}
	switch {
	case n.pip != nil:
		if p := n.pip; pictureInPicturePlatform(t.root) && (first || p.config != p.sent) {
			c := p.config
			p.sent = c
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemPictureInPicture, ID: n.id, Payload: &c})
		}
	case n.text != nil:
		tn := n.text
		if tn.resolved && (tn.pending != nil || tn.resent || tn.box != tn.sentBox) {
			tn.resent = false
			tn.sentBox = tn.box
			t.emitText(n)
		}
	case n.input != nil:
		in := n.input
		in.config.Accessory, in.config.AccessoryID = t.accessoryFor(in.accessory), in.accessory
		if first || !in.config.Equal(in.sent) {
			c := in.config
			in.sent = c
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemInput, ID: n.id, Payload: &c})
		}
		if first || in.value != in.shown && !in.composesRebased() {
			in.shown = in.value
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemInputValue, ID: n.id, Value: in.value, Count: in.count, On: in.config.Masked})
		}
		if first && in.deferredSelection != nil {
			sel := *in.deferredSelection
			in.deferredSelection = nil
			t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemSelection, ID: n.id, Selection: sel})
		}
		if first && !t.remounting && in.autoFocus && !n.hidden && takesAskedFocus(n) && t.mayMoveFocus(n.owner) {
			t.focusNoReveal = n
			t.command(driver.ItemFocus, n)
		}
		t.reportContentSize(n)
	case n.image != nil:
		im := n.image
		c := im.config
		c.ResizeMode = n.resizeMode(c.ResizeMode, Cover)
		c.Position = n.style.ObjectPosition
		c.Source = t.pickScale(c.Source)
		c.Placeholder = t.pickScale(c.Placeholder)
		// A placeholder shows while a source loads, which pixels and offscreen drawings never do: they have none, and a placeholder's pixels or offscreen drawing are dropped.
		if c.Source.Pixels != nil || c.Source.Offscreen != nil {
			c.Placeholder = ImageSource{}
		}
		c.Placeholder.Pixels, c.Placeholder.Offscreen, c.Placeholder.Version = nil, nil, 0
		if t.rt.restricted {
			src := c.Source
			t.refuseImage(n, &src, &im.refused, n.h.loadError)
			c.Source = src
			ph := c.Placeholder
			t.refuseImage(n, &ph, &im.refusedPlaceholder, n.h.loadError)
			c.Placeholder = ph
		}
		// A view first mounted copies its pixels even in the background, so the platform has its config.
		if (first || !c.Same(im.sent)) && (first || !t.holdPixels(n, im.frame.stale(c.Source))) {
			im.sent = c
			c.Source.Pixels = im.frame.of(c.Source)
			sent := c
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemImage, ID: n.id, Payload: &sent})
		}
	case n.hoist != nil && n.hoist.modal != nil:
		if first {
			m := n.hoist.modal
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemModal, ID: n.id, Payload: &driver.ModalConfig{Animation: m.Animation, Presentation: m.Presentation,
				NoCloseOnSwipe: m.NoCloseOnSwipe, Orientations: m.IOS.SupportedOrientations,
				NoCloseOnEscape: m.NoCloseOnEscape, NoCloseOnBackdropPress: m.NoCloseOnBackdropPress,
				StatusBarTranslucent: m.Android.StatusBarTranslucent}})
			if !n.hidden {
				t.focusModal(n)
			}
		}
	case n.canvas != nil:
		if cn := n.canvas; cn.fresh && cn.drawing != nil && !t.holdPixels(n, drawingFramesStale(cn.drawing, cn.frames)) {
			cn.fresh = false
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemCanvas, ID: n.id, Drawing: cn.scaled(cn.withFrames(cn.painted()))})
		}
	case n.shader != nil:
		if sn := n.shader; sn.fresh && !t.holdPixels(n, shaderFramesStale(sn.sent, sn.frames)) {
			sn.fresh = false
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemShader, ID: n.id, Payload: sn.withFrames()})
		}
	case n.gpu != nil:
		if gn := n.gpu; gn.fresh {
			gn.fresh = false
			cfg := gn.cfg
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemGPU, ID: n.id, Payload: &cfg})
		}
	case n.web != nil:
		wn := n.web
		c := wn.config
		c.Headers = cloneWebHeaders(c.Headers)
		if t.rt.restricted {
			wc := c
			t.restrictWeb(n, &wc)
			c = wc
		}
		t.narrowWeb(n, &c)
		c.Source = driver.ResolveWebSource(c.Source)
		blocked := t.enforceWebCapabilities(n, &c)
		if first && blocked {
			wn.sent = c
			break
		}
		if first || !sameWebConfig(c, wn.sent) {
			if !first {
				if c.NoJavaScript && !wn.sent.NoJavaScript {
					t.endEvalsDeferred(n, errWebNoJS)
				} else if c.Source != wn.sent.Source || c.InjectedJavaScript != wn.sent.InjectedJavaScript ||
					c.InjectedJavaScriptBeforeContent != wn.sent.InjectedJavaScriptBeforeContent ||
					c.Mobile != wn.sent.Mobile || !maps.Equal(c.Headers, wn.sent.Headers) {
					t.endEvalsDeferred(n, ErrWebPageLeft)
				}
			}
			wn.sent = c
			sent := c
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemWeb, ID: n.id, Payload: &sent})
		}
	case n.native != nil:
		t.emitNative(n)
	case n.video != nil:
		vn := n.video
		c := vn.config
		c.ResizeMode = n.resizeMode(c.ResizeMode, Contain)
		if t.rt.restricted {
			src := c.Source
			t.refuseSource(n, AccessNetwork, &src, &vn.refused, vn.loadError)
			c.Source = src
			if c.Source == "" {
				c.AudioSource = ""
			} else if c.AudioSource != "" {
				audio := c.AudioSource
				t.refuseSource(n, AccessNetwork, &audio, &vn.refusedAudio, vn.loadError)
				c.AudioSource = audio
				if c.AudioSource == "" {
					c.Source = ""
				}
			}
		}
		if first || c != vn.sent {
			if !first && c.Source == vn.sent.Source && c.AudioSource == vn.sent.AudioSource {
				t.emitSeeks(n)
			}
			vn.sent = c
			sent := c
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemVideo, ID: n.id, Payload: &sent})
		}
	case n.scroll != nil:
		sc := n.scroll
		c := sc.config
		c.Edges = sc.scrollEdges()
		if t.nav != nil {
			if inset := t.nav.headerInset(t, n); inset > 0 {
				c.HeaderInset = inset
				c.Behavior.ContentInset.Top += inset
			}
		}
		if sc.flexContent && n.showsAllContent(&c) {
			c.Behavior.NoScroll = true
		}
		if first || sc.resend || !c.Equal(&sc.sent) {
			sc.resend = false
			c.Behavior.SnapToOffsets = slices.Clone(c.Behavior.SnapToOffsets)
			sc.sent = c
			sent := c
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemScrollConfig, ID: n.id, Payload: &sent})
		}
		t.limitAnchor(n, &c)
		t.emitScrollBy(n, true)
		if fitted := n.fittedContent(&c); first || sc.content != sc.sentContent || fitted != sc.sentFitted {
			sc.sentContent, sc.sentFitted = sc.content, fitted
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemScrollContent, ID: n.id, Size: fitted})
		}
		t.emitScrollBy(n, false)
		if first {
			if sc.deferredZoom != nil {
				z := sc.deferredZoom
				anim := sc.deferredZoomAnim
				sc.deferredZoom, sc.deferredZoomAnim = nil, false
				t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemZoomTo, ID: n.id, Payload: z, Animated: anim})
			}
			if sc.deferredScroll {
				anim := sc.deferredScrollAnim
				p := sc.deferredOffset
				sc.deferredScroll, sc.deferredScrollAnim = false, false
				if sc.to == nil {
					sc.Issue(true, anim, p)
					t.commands = append(t.commands, driver.MountItem{Kind: driver.ItemScrollTo, ID: n.id, Point: p, Animated: anim})
				}
			}
		}
		t.emitScrollTo(n)
	}
	if sc := n.screen; sc != nil && (sc.native || sc.searchActive) && t.nav != nil {
		t.nav.emitScreen(t, n)
	}
	t.emitFx(n)
	return styled
}

// layoutText places text in its content box, taking its vertical alignment and fitting into account.
func (t *Tree) layoutText(n *node) *driver.TextContent {
	tn := n.text
	box := tn.box
	if f := tn.alignV.fraction(); f > 0 {
		if h := tn.size(box.Size.Width).Height; h < box.Size.Height {
			box.Origin.Y += f * (box.Size.Height - h)
			box.Size.Height = h
		}
	}
	text := &tn.text
	if fs := tn.fitState; fs != nil && fs.fitted != nil {
		fs.fitted.Release()
		fs.fitted = nil
	}
	if tn.fit {
		if fitted, ok := fitText(t.text, text, box.Size, tn.minScale, nil); ok {
			fs := tn.ensureFitState()
			t.measures.Prepares++
			if t.measures.Timing {
				started := time.Now()
				fs.fitted = t.text.Prepare(&fitted)
				t.measures.RecordTypeset(time.Since(started))
			} else {
				fs.fitted = t.text.Prepare(&fitted)
			}
			prepared := fs.fitted
			text = &fitted
			if tn.noWrap {
				box.Size.Width = max(box.Size.Width, ceil(prepared.Measure(Auto).Width, t.ratio))
			}
			return t.makeTimedTextContent(text, prepared, box)
		}
	}
	if tn.noWrap {
		// Unwrapped lines overflow the box.
		box.Size.Width = max(box.Size.Width, ceil(tn.size(Auto).Width, t.ratio))
	}
	shareable := t.canShareLayout(tn)
	if shareable {
		if shared := t.measures.LaidOut(tn.hash, box.Size, text, t.textColorAtDraw); shared != nil {
			tn.noteLaidHit()
			tn.setLaid(box.Size, shared)
			return &driver.TextContent{
				Text: text.Text, Layout: shared, Content: box, Style: text.Style, Spans: text.Spans, Shadow: text.Shadow,
				MaxLines: text.MaxLines, Ellipsize: text.Ellipsize,
			}
		}
	}
	prepared := tn.ensurePrepared()
	content := t.makeTimedTextContent(text, prepared, box)
	if shareable {
		if sl, ok := content.Layout.(driver.SharedTextLayout); ok {
			singleFast := tn.hasCacheFlag(tfSingleFast)
			if !tn.noteLaidMiss(singleFast) {
				if !singleFast {
					t.measures.PutLaid(tn.hash, box.Size, text, sl)
				}
				tn.setLaid(box.Size, sl)
			}
		}
	}
	return content
}

func (t *Tree) makeTimedTextContent(text *driver.AttributedText, prepared driver.PreparedText, box Bounds) *driver.TextContent {
	if !t.measures.Timing {
		return makeTextContent(text, prepared, box)
	}
	started := time.Now()
	c := makeTextContent(text, prepared, box)
	t.measures.RecordTypeset(time.Since(started))
	return c
}

func makeTextContent(text *driver.AttributedText, prepared driver.PreparedText, box Bounds) *driver.TextContent {
	l := prepared.Layout(box.Size)
	return &driver.TextContent{
		Text: text.Text, Layout: l, Content: box, Style: text.Style, Spans: text.Spans, Shadow: text.Shadow,
		MaxLines: text.MaxLines, Ellipsize: text.Ellipsize,
	}
}

// unpadLines maps the engine's byte ranges to the spans supplied by the app, counting real attachments and hidden text. The layout may reuse its slice.
func (tn *textNode) unpadLines(lines []TextLine) []TextLine {
	if len(tn.text.Attachments) == int(tn.attachments) {
		return lines
	}
	text := tn.text.Text
	var content strings.Builder
	at := 0
	var pads []int
	for _, sp := range tn.text.Spans {
		if !sp.Padded {
			continue
		}
		a, b := sp.ContentRange(text)
		for _, edge := range [][2]int{{sp.Start, a}, {b, sp.End}} {
			if edge[0] < edge[1] {
				pads = append(pads, edge[0])
				content.WriteString(text[at:edge[0]])
				at = edge[1]
			}
		}
	}
	content.WriteString(text[at:])
	source := content.String()
	lines = slices.Clone(lines)
	const pad = len(string(driver.AttachmentRune)) + len(driver.PaddingGlue)
	logical := func(offset int) int {
		n, _ := slices.BinarySearch(pads, offset)
		if n > 0 {
			offset = max(offset, pads[n-1]+pad)
		}
		return min(max(offset-n*pad, 0), len(source))
	}
	for i, l := range lines {
		a, b := logical(l.Start), logical(l.End)
		lines[i].Start, lines[i].End = a, b
		lines[i].Text = source[a:max(a, b)]
	}
	return lines
}

// emitText sends the text's layout and reports its lines after the commit.
func (t *Tree) emitText(n *node) {
	tn := n.text
	text := tn.pending
	if text == nil {
		text = t.layoutText(n)
	}
	tn.pending = nil
	l := text.Layout
	tn.shownBox = text.Content
	tn.layout = l
	if tn.attachments > 0 {
		t.placeAttachments(n, l)
	}
	if tn.lines != nil {
		if ll, ok := l.(LineLayout); ok {
			lines := ll.TextLines()
			for i := range lines {
				a, b := min(max(lines[i].Start, 0), len(text.Text)), min(max(lines[i].End, 0), len(text.Text))
				lines[i].Text = text.Text[a:max(a, b)]
			}
			lines = tn.unpadLines(lines)
			report := tn.lines
			t.after(n, func() { report(lines) })
		}
	}
	t.items = append(t.items, driver.MountItem{Kind: driver.ItemText, ID: n.id, Text: text})
}

// fitText returns text with its fonts, line heights and letter spacing
// scaled down, to no less than least of them, until it fits size within
// its line limit: the largest scale that fits, by bisection, as NSH's
// Paragraph::fit. It reports false when text fits as it is.
func fitText(engine driver.TextEngine, text *driver.AttributedText, size Size, least float32, attachments func(float32) []driver.TextAttachment) (driver.AttributedText, bool) {
	scaled := func(scale float32) driver.AttributedText {
		s := *text
		s.Style = fitStyle(s.Style, scale)
		if attachments != nil {
			s.Attachments = attachments(scale)
		}
		s.Spans = append([]driver.TextSpan(nil), text.Spans...)
		for i := range s.Spans {
			s.Spans[i].Style = fitStyle(s.Spans[i].Style, scale)
		}
		return s
	}
	measure := func(t *driver.AttributedText) Size {
		p := engine.Prepare(t)
		defer p.Release()
		return p.Measure(size.Width)
	}
	fits := func(t driver.AttributedText) bool {
		// Untruncated, the text must be no taller than its truncated self
		// (nothing cut) and than the box.
		limit := size.Height
		if t.MaxLines > 0 {
			limit = min(limit, measure(&t).Height)
		}
		all := t
		all.MaxLines = 0
		full := measure(&all)
		return full.Height <= limit+0.5 && full.Width <= size.Width+0.5
	}
	if fits(*text) {
		return driver.AttributedText{}, false
	}
	lo, hi := least, float32(1)
	if !fits(scaled(lo)) {
		return scaled(lo), true
	}
	for range 7 {
		mid := (lo + hi) / 2
		if fits(scaled(mid)) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return scaled(lo), true
}

// fitStyle scales what fitting shrinks.
func fitStyle(ts driver.TextStyle, scale float32) driver.TextStyle {
	s := Points(scale)
	ts.Font.Size *= s
	ts.LineHeight *= s
	ts.LetterSpacing *= s
	ts.BaselineShift *= s
	return ts
}

func spanBaselineShift(style Style, parent Points, run driver.TextStyle) Points {
	if value, ok := style.BaselineShift.Points(); ok {
		return value
	}
	if pct, ok := style.BaselineShift.Percent(); ok {
		height := run.LineHeight
		if height == 0 {
			height = 1.2 * run.Font.Size
		}
		return height * Points(pct) / 100
	}
	switch style.VerticalAlign {
	case VerticalAlignSub:
		return -Points(int(parent/5) + 1)
	case VerticalAlignSuper:
		return Points(int(parent/3) + 1)
	}
	return 0
}

func (n *node) isDefaultViewStyle() bool {
	if n.confines || !n.style.isDefaultViewStyle() {
		return false
	}
	if n.nodeExtra == &zeroExtra {
		return true
	}
	return n.material == 0 && n.elevation == 0 && n.cursorPixels == nil &&
		(n.hoist == nil || !n.hidden) && (n.attach == nil || !n.attach.cut)
}

const treeVSCacheSize = 128

type vsCache struct {
	seed  maphash.Seed
	slots [treeVSCacheSize]*driver.ViewStyle
}

func (c *vsCache) intern(vs driver.ViewStyle) *driver.ViewStyle {
	if c.seed == (maphash.Seed{}) {
		c.seed = maphash.MakeSeed()
	}
	idx := maphash.Comparable(c.seed, vs) & (treeVSCacheSize - 1)
	if existing := c.slots[idx]; existing != nil && *existing == vs {
		return existing
	}
	cp := vs
	ptr := &cp
	c.slots[idx] = ptr
	return ptr
}

func (t *Tree) internTreeViewStyle(vs driver.ViewStyle) *driver.ViewStyle {
	if vs == defaultViewStyle {
		return &defaultViewStyle
	}
	if vs.CursorImage != nil {
		cp := vs
		return &cp
	}
	if vs.Effects == nil && t.rt != nil {
		return t.rt.internViewStyle(vs)
	}
	return t.vsCache.intern(vs)
}

func (t *Tree) cacheDynamicViewStyle(vs driver.ViewStyle) *driver.ViewStyle {
	if vs.CursorImage != nil {
		cp := vs
		return &cp
	}
	return t.vsCache.intern(vs)
}

// fillSimpleViewStyle populates a zero-initialized vs for nodes without custom
// cursor images, cursor pixel frames, or canvas background overrides.
func (n *node) fillSimpleViewStyle(vs *driver.ViewStyle) {
	n.fillSimpleViewStyleWithCache(vs, nil)
}

func (n *node) fillSimpleViewStyleWithCache(vs *driver.ViewStyle, cache *effectsCache) {
	skipGradients := n.style.Animated != nil && n.style.Animated.Background != nil
	n.style.fillViewStyleWithPaletteReuse(vs, n.frame.Size, n.color, n.rtl, n.palette(), skipGradients, n.sent.viewStyle.Effects, cache, false)
	vs.Clip = vs.Clip || n.confines
	vs.Hidden = vs.Hidden || n.style.Display == DisplayNone
	if n.nodeExtra != &zeroExtra {
		if vs.Material == 0 {
			vs.Material = n.material
		}
		vs.Elevation = n.elevation
		vs.Hidden = vs.Hidden || (n.hoist != nil && n.hidden) || (n.attach != nil && n.attach.cut)
	}
	if vs.Effects != nil && vs.Effects != n.sent.viewStyle.Effects && vs.Effects.Equal(n.sent.viewStyle.Effects) {
		vs.Effects = n.sent.viewStyle.Effects
	}
	if vs.Animation != n.sent.viewStyle.Animation && vs.Animation.Equal(n.sent.viewStyle.Animation) {
		vs.Animation = n.sent.viewStyle.Animation
	}
	if (n.style.Hover != nil || n.style.Active != nil) && n.style.GroupStyle == nil && vs.Effects == nil && vs.Transition == (driver.Transition{}) {
		vs.Interaction = n.interactionLook(*vs, n.sent.viewStyle.Interaction, true)
	}
}

func (n *node) viewStyle() driver.ViewStyle {
	if n.style == &zeroStyle && n.nodeExtra == &zeroExtra && !n.confines {
		return defaultViewStyle
	}
	var cache *effectsCache
	if n.owner != nil {
		if t := n.owner.tree(); t != nil {
			cache = &t.effectsCache
		}
	}
	skipGradients := n.style.Animated != nil && n.style.Animated.Background != nil
	var vs driver.ViewStyle
	n.style.fillViewStyleWithPaletteReuse(&vs, n.frame.Size, n.color, n.rtl, n.palette(), skipGradients, n.sent.viewStyle.Effects, cache, false)
	// A confined owner's frame clips what it shows (Scope.Confine).
	vs.Clip = vs.Clip || n.confines
	vs.Hidden = vs.Hidden || n.style.Display == DisplayNone
	if n.nodeExtra != &zeroExtra {
		if vs.Material == 0 {
			vs.Material = n.material
		}
		vs.Elevation = n.elevation
		if n.canvas != nil && n.canvas.drawing != nil && n.canvas.drawing.HasBackground() {
			// Its drawing fills its shapes with the background.
			vs.Background = 0
			if vs.Effects != nil && len(vs.Effects.Gradients) > 0 {
				e := *vs.Effects
				e.Gradients = nil
				vs.Effects = &e
				if e.Empty() {
					vs.Effects = nil
				}
			}
		}
		vs.Hidden = vs.Hidden || (n.hoist != nil && n.hidden) || (n.attach != nil && n.attach.cut)
	}
	// Effects that draw as before keep the pointer that was sent, so the
	// comparison finds nothing to send.
	if vs.Effects != nil && vs.Effects.Equal(n.sent.viewStyle.Effects) {
		vs.Effects = n.sent.viewStyle.Effects
	}
	// Custom keyframes equal to what was sent keep the same pointer so
	// unrelated style updates do not restart the running animation.
	if vs.Animation != n.sent.viewStyle.Animation && vs.Animation.Equal(n.sent.viewStyle.Animation) {
		vs.Animation = n.sent.viewStyle.Animation
	}
	// Custom cursors copy any Pixels once per version (so the app may reuse
	// its buffer after commit) and keep the sent pointer while unchanged.
	if customCursorEnabled && vs.CursorImage != nil {
		if n.owner != nil {
			if t := n.owner.tree(); t != nil {
				enableService(t, driver.CustomCursorEnabler.EnableCustomCursors)
			}
		}
		if len(vs.CursorImage.Image.Headers) > 0 || len(vs.CursorImage.Image2x.Headers) > 0 {
			ci := *vs.CursorImage
			ci.Image = cloneImageSource(ci.Image)
			ci.Image2x = cloneImageSource(ci.Image2x)
			vs.CursorImage = &ci
		}
		if n.owner != nil && n.owner.rt.restricted {
			if t := n.owner.tree(); t != nil {
				ci := *vs.CursorImage
				ci.Image = t.pickScale(ci.Image)
				ci.Image2x = t.pickScale(ci.Image2x)
				t.refuseImageOwner(n.owner, &ci.Image)
				t.refuseImageOwner(n.owner, &ci.Image2x)
				if ci.Image.Empty() && ci.Image2x.Empty() {
					vs.CursorImage = nil
				} else {
					vs.CursorImage = &ci
				}
			}
		}
	}
	if vs.CursorImage != nil {
		if vs.CursorImage.Image.Pixels != nil || vs.CursorImage.Image2x.Pixels != nil {
			if n.cursorPixels == nil {
				n.ownExtra().cursorPixels = new([2]pixelFrame)
			}
			ci := *vs.CursorImage
			ci.Image.Pixels = n.cursorPixels[0].of(ci.Image)
			ci.Image2x.Pixels = n.cursorPixels[1].of(ci.Image2x)
			vs.CursorImage = &ci
		} else if n.cursorPixels != nil {
			n.nodeExtra.cursorPixels = nil
		}
		if vs.CursorImage.Equal(n.sent.viewStyle.CursorImage) {
			vs.CursorImage = n.sent.viewStyle.CursorImage
		}
	} else if n.cursorPixels != nil {
		n.nodeExtra.cursorPixels = nil
	}
	if (n.style.Hover != nil || n.style.Active != nil) && n.style.GroupStyle == nil && vs.Effects == nil && vs.Transition == (driver.Transition{}) {
		currentIsRest := n.nodeExtra == &zeroExtra || n.canvas == nil || n.canvas.drawing == nil || !n.canvas.drawing.HasBackground()
		vs.Interaction = n.interactionLook(vs, n.sent.viewStyle.Interaction, currentIsRest)
	}
	return vs
}

// matchGone is a deleted view with a MatchID and the layout root it was in.
type matchGone struct{ n, root *node }

// matchRoot is the layout root n is in: the nearest overlay or modal, which
// its platform or the core places apart, or nil for the window's root view.
// A page is not one, as its stack lays pages out where they show.
func matchRoot(n *node) *node {
	for p := n.parent; p != nil; p = p.parent {
		if p.hoist != nil {
			return p
		}
	}
	return nil
}

// emitMatches sends ItemMatch for each view the round creates with the
// MatchID of one it deletes in the same layout root (matchRoot), after
// the inserts, so the backend has both in place, and before the deletes.
// Frames in different roots are not in the same space, so a view in a
// dialog never pairs with one under it. Only the Update of
// a layout animation of a view around the new one moves it; otherwise the views come and go as any.
func (t *Tree) emitMatches() {
	if len(t.layoutCalls) > 0 && len(t.matchGone) > 0 && len(t.matchNew) > 0 {
		type key struct {
			match string
			root  *node
		}
		gone := make(map[key]*node, len(t.matchGone))
		for _, g := range t.matchGone {
			gone[key{g.n.match, g.root}] = g.n
		}
		for _, n := range t.matchNew {
			if c := t.layoutCallAround(n); c == nil || c.a.Update == nil {
				continue
			}
			k := key{n.match, matchRoot(n)}
			if g := gone[k]; g != nil && !n.deleted {
				delete(gone, k)
				t.items = append(t.items, driver.MountItem{Kind: driver.ItemMatch, ID: n.id, Before: g.id})
			}
		}
	}
	clear(t.matchGone)
	t.matchGone = t.matchGone[:0]
	clear(t.matchNew)
	t.matchNew = t.matchNew[:0]
}

// emitReleased deletes the native views of content culled far from a
// scroll viewport; their nodes stay in the tree.
func (t *Tree) emitReleased() {
	for _, id := range t.released {
		t.items = append(t.items, driver.MountItem{Kind: driver.ItemDelete, ID: id})
	}
	clear(t.released)
	t.released = t.released[:0]
}

// emitDeletes deletes the views discarded since the last round. They go
// after the round's inserts, so a view moved out of a deleted one is in
// its new parent first; one taken out of the tree is removed before.
func (t *Tree) emitDeletes() {
	for _, id := range t.deleted {
		n := t.nodes[id]
		if !n.created {
			continue
		}
		for _, c := range n.sent.children {
			if !c.deleted && c.sent.parent == n {
				c.sent.parent, c.sent.removed = nil, true
				t.items = append(t.items, driver.MountItem{Kind: driver.ItemRemove, ID: c.id})
			}
		}
	}
	for _, id := range t.deleted {
		if n := t.nodes[id]; n.created {
			if p := n.sent.parent; p != nil && !p.deleted && n.kind != driver.KindModal {
				t.leaving = append(t.leaving, leavingView{item: len(t.items), n: n, parent: p})
			}
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemDelete, ID: id})
		}
	}
}

// syncTreeOrder tells the platform the tree's order of n's native children when they stack in another (ItemTreeOrder), by a ZIndex or as the cells of a list that show other rows than they were made for, and that they no longer do.
func (t *Tree) syncTreeOrder(n *node) {
	sent := n.sent.children
	order := madeChildren(n.treeChildren())
	ln := n.list
	if ln != nil {
		ln.reordered = false
	}
	if slices.Equal(order, sent) || len(order) != len(sent) {
		if n.sent.treeOrder {
			n.sent.treeOrder = false
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemTreeOrder, ID: n.id})
		}
		return
	}
	if ln != nil && n.sent.treeOrder && slices.EqualFunc(ln.order, order, func(id NodeID, c *node) bool { return id == c.id }) {
		return
	}
	ids := make([]NodeID, len(order))
	for i, c := range order {
		ids[i] = c.id
	}
	if ln != nil {
		ln.order = ids
	}
	n.sent.treeOrder = true
	t.items = append(t.items, driver.MountItem{Kind: driver.ItemTreeOrder, ID: n.id, Payload: ids})
}

// syncChildren inserts, moves and removes p's native children so they
// match want, moving as few as the longest run already in order allows.
// A view that changes parents is never removed: its one insert, after
// every new parent's, lets a backend move it in one step, keeping what a
// removal loses (a web page's scroll offsets).
func (t *Tree) syncChildren(p *node, want []*node) {
	t.topBgDirty = true
	old := p.sent.children
	if len(old) == 0 {
		if len(want) == 0 {
			return
		}
		t.items = slices.Grow(t.items, len(want))
		var nextAnchor NodeID
		for i, c := range slices.Backward(want) {
			if from := c.sent.parent; from != nil && from != p || c.sent.removed {
				m := move{view: c, parent: p}
				if i+1 < len(want) {
					m.before = want[i+1]
				}
				t.moves = append(t.moves, m)
				c.sent.parent, c.sent.removed = p, false
				continue
			}
			c.sent.parent = p
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemInsert, ID: c.id, Parent: p.id, Before: nextAnchor})
			nextAnchor = c.id
		}
		p.sent.children = append(p.sent.children[:0], want...)
		return
	}
	if len(want) == 0 {
		for _, c := range old {
			if !c.deleted && c.sent.parent == p && !t.insertedElsewhere(c, p) {
				c.sent.parent, c.sent.removed = nil, true
				t.items = append(t.items, driver.MountItem{Kind: driver.ItemRemove, ID: c.id})
			}
		}
		clear(old)
		p.sent.children = old[:0]
		return
	}

	// Trim matching prefix and suffix so appends, prepends and localized edits skip map construction and LIS completely.
	start := 0
	for start < len(old) && start < len(want) {
		c := want[start]
		if old[start] != c || c.deleted || c.sent.parent != p {
			break
		}
		start++
	}
	if start == len(old) && start == len(want) {
		return
	}
	oldEnd, wantEnd := len(old), len(want)
	for oldEnd > start && wantEnd > start {
		c := want[wantEnd-1]
		if old[oldEnd-1] != c || c.deleted || c.sent.parent != p {
			break
		}
		oldEnd--
		wantEnd--
	}

	if start == oldEnd {
		t.items = slices.Grow(t.items, wantEnd-start)
		var nextAnchor NodeID
		if wantEnd < len(want) {
			nextAnchor = want[wantEnd].id
		}
		for i := wantEnd - 1; i >= start; i-- {
			c := want[i]
			if from := c.sent.parent; from != nil && from != p || c.sent.removed {
				m := move{view: c, parent: p}
				if i+1 < len(want) {
					m.before = want[i+1]
				}
				t.moves = append(t.moves, m)
				c.sent.parent, c.sent.removed = p, false
				continue
			}
			c.sent.parent = p
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemInsert, ID: c.id, Parent: p.id, Before: nextAnchor})
			nextAnchor = c.id
		}
		p.sent.children = append(p.sent.children[:0], want...)
		return
	}
	if start == wantEnd {
		for _, c := range old[start:oldEnd] {
			if !c.deleted && c.sent.parent == p && !t.insertedElsewhere(c, p) {
				c.sent.parent, c.sent.removed = nil, true
				t.items = append(t.items, driver.MountItem{Kind: driver.ItemRemove, ID: c.id})
			}
		}
		p.sent.children = append(p.sent.children[:0], want...)
		if len(want) < len(old) {
			clear(old[len(want):]) // still in the array, which would keep the views dropped
		}
		return
	}

	midOld := old[start:oldEnd]
	midWant := want[start:wantEnd]
	pos := make(map[*node]int, len(midOld))
	for i, c := range midOld {
		if !c.deleted && c.sent.parent == p {
			pos[c] = i
		}
	}
	keep := make(map[*node]bool, len(midWant))
	for _, c := range midWant {
		keep[c] = true
	}
	for _, c := range midOld {
		if !c.deleted && !keep[c] && c.sent.parent == p && !t.insertedElsewhere(c, p) {
			c.sent.parent, c.sent.removed = nil, true
			t.items = append(t.items, driver.MountItem{Kind: driver.ItemRemove, ID: c.id})
		}
	}
	if cap(t.syncSeq) < len(midWant) {
		t.syncSeq = make([]int, len(midWant))
	} else {
		t.syncSeq = t.syncSeq[:len(midWant)]
	}
	seq := t.syncSeq
	for i, c := range midWant {
		if j, ok := pos[c]; ok {
			seq[i] = j
		} else {
			seq[i] = -1
		}
	}
	stay := t.increasingRun(seq)
	var nextAnchor NodeID
	if wantEnd < len(want) {
		nextAnchor = want[wantEnd].id
	}
	for i := wantEnd - 1; i >= start; i-- {
		c := want[i]
		if stay[i-start] {
			nextAnchor = c.id
			continue
		}
		if from := c.sent.parent; from != nil && from != p || c.sent.removed {
			// Moved out of a view that still holds it, or put back: inserted
			// after the round's other inserts, once its new parent is in
			// place too.
			m := move{view: c, parent: p}
			if i+1 < len(want) {
				m.before = want[i+1]
			}
			t.moves = append(t.moves, m)
			c.sent.parent, c.sent.removed = p, false
			continue
		}
		c.sent.parent = p
		t.items = append(t.items, driver.MountItem{Kind: driver.ItemInsert, ID: c.id, Parent: p.id, Before: nextAnchor})
		nextAnchor = c.id
	}
	p.sent.children = append(p.sent.children[:0], want...)
	if len(want) < len(old) {
		clear(old[len(want):]) // still in the array, which would keep the views dropped
	}
}

// move is the insert of a view inserted before into a parent, put off
// to the end of the round.
type move struct{ view, parent, before *node }

// emitMoves inserts the views that change parents or come back, the
// last of each parent's first, so the sibling each goes before is in
// place.
func (t *Tree) emitMoves() {
	if len(t.moves) > 0 {
		t.topBgDirty = true
	}
	for _, m := range t.moves {
		var before NodeID
		if m.before != nil {
			before = m.before.id
		}
		t.items = append(t.items, driver.MountItem{Kind: driver.ItemInsert, ID: m.view.id, Parent: m.parent.id, Before: before})
	}
	clear(t.moves)
	t.moves = t.moves[:0]
}

// insertedElsewhere reports whether c, no longer p's, is in another view
// this commit sends, whose sync inserts it.
func (t *Tree) insertedElsewhere(c, p *node) bool {
	n := c.nativeParent()
	if n == nil || n == p {
		return false
	}
	for n != nil && !n.deleted {
		if t.deferHidden(n) {
			return false
		}
		switch {
		case n == t.view || n.accessory != nil || n.pip != nil || n.headerView:
			return true
		case n.hoist != nil:
			n = n.hoist.host
		default:
			n = n.parent
		}
	}
	return false
}

func increasingRun(seq []int) []bool {
	var t Tree
	return t.increasingRun(seq)
}

// increasingRun marks a longest strictly increasing subsequence of seq, ignoring negative entries, reusing t's scratch buffers.
func (t *Tree) increasingRun(seq []int) []bool {
	if cap(t.syncStay) < len(seq) {
		t.syncStay = make([]bool, len(seq))
	} else {
		t.syncStay = t.syncStay[:len(seq)]
		clear(t.syncStay)
	}
	if cap(t.syncPrev) < len(seq) {
		t.syncPrev = make([]int, len(seq))
	} else {
		t.syncPrev = t.syncPrev[:len(seq)]
	}
	stay := t.syncStay
	tails := t.syncTails[:0] // index into seq of the smallest tail of each length
	prev := t.syncPrev
	for i, v := range seq {
		if v < 0 {
			continue
		}
		lo, hi := 0, len(tails)
		for lo < hi {
			mid := (lo + hi) / 2
			if seq[tails[mid]] < v {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		if lo > 0 {
			prev[i] = tails[lo-1]
		} else {
			prev[i] = -1
		}
		if lo == len(tails) {
			tails = append(tails, i)
		} else {
			tails[lo] = i
		}
	}
	t.syncTails = tails[:0]
	if len(tails) > 0 {
		for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
			stay[i] = true
		}
	}
	return stay
}

// fadeSpan fades a span's characters to opacity o: its colors' alphas are multiplied by o, and a span whose color is the platform's default, which has no alpha to fade, is hidden in place below half.
func fadeSpan(span *driver.TextSpan, o float32) {
	st := &span.Style
	if st.Color == 0 {
		if o < 0.5 {
			span.Hidden = true
		}
		return
	}
	if st.Decoration != 0 && st.DecorationColor == 0 {
		st.DecorationColor = st.Color
	}
	st.Color = st.Color.Faded(o)
	st.DecorationColor = st.DecorationColor.Faded(o)
	span.Background.Color = span.Background.Color.Faded(o)
}

// prepareMinBatch is the smallest number of new texts that justifies calling
// driver.TextPreparer.PrepareBatch instead of preparing lazily on demand.
const prepareMinBatch = 8

type prepPending struct {
	n    *node
	same bool
}

// flushPrepareQueue prepares newly resolved texts queued during resolveNode.
// When the engine implements driver.TextPreparer and at least prepareMinBatch
// texts are queued, distinct texts are deduplicated and sent in one
// PrepareBatch call (CoreText prepares batches of >= 32 across threads) and
// shared via MeasureCache's per-commit SharedPrepared cache.
func (t *Tree) flushPrepareQueue() {
	if len(t.prepQueue) == 0 {
		return
	}
	queue := t.prepQueue
	t.prepQueue = queue[:0]
	if t.textPreparer == nil || len(queue) < prepareMinBatch {
		for _, item := range queue {
			n := item.n
			if n.deleted || n.text == nil || !n.text.resolved {
				continue
			}
			tn := n.text
			if tn.attachments > 0 || !item.same && !layout.MeasuresAsBefore(n) {
				t.markLayout(n)
			}
		}
		clear(queue)
		return
	}
	type distinctEntry struct {
		hash uint64
		text *driver.AttributedText
	}
	type takeEntry struct {
		n    *node
		same bool
		idx  int
	}
	var distinct []distinctEntry
	var reqs []*driver.AttributedText
	first := make(map[uint64]int, len(queue))
	takes := make([]takeEntry, 0, len(queue))

	for _, item := range queue {
		n := item.n
		if n.deleted || n.text == nil || !n.text.resolved {
			continue
		}
		tn := n.text
		if tn.prepLease != nil {
			if tn.attachments > 0 || !item.same && !layout.MeasuresAsBefore(n) {
				t.markLayout(n)
			}
			continue
		}
		if t.canShareLayout(tn) && tn.box.Size.Width > 0 && t.measures.HasLaid(tn.hash, tn.box.Size, &tn.text, t.textColorAtDraw) {
			if !item.same && !layout.MeasuresAsBefore(n) {
				t.markLayout(n)
			}
			continue
		}
		if lease := t.measures.GetSharedPrepared(tn.hash, &tn.text, t.textColorAtDraw); lease != nil {
			tn.setPrepared(lease)
			if tn.attachments > 0 || !item.same && !layout.MeasuresAsBefore(n) {
				t.markLayout(n)
			}
			continue
		}
		idx := -1
		if existing, ok := first[tn.hash]; ok {
			d := distinct[existing].text
			if t.textColorAtDraw && d.SameButColors(&tn.text) || !t.textColorAtDraw && d.Equal(&tn.text) {
				idx = existing
				t.measures.PreparedHits++
			}
		}
		if idx < 0 {
			idx = len(distinct)
			if _, exists := first[tn.hash]; !exists {
				first[tn.hash] = idx
			}
			distinct = append(distinct, distinctEntry{hash: tn.hash, text: &tn.text})
			reqs = append(reqs, &tn.text)
		}
		takes = append(takes, takeEntry{n: n, same: item.same, idx: idx})
	}
	clear(queue)
	if len(reqs) == 0 {
		return
	}
	var prepared []driver.PreparedText
	if t.measures.Timing {
		started := time.Now()
		prepared = t.textPreparer.PrepareBatch(reqs)
		t.measures.RecordTypeset(time.Since(started))
	} else {
		prepared = t.textPreparer.PrepareBatch(reqs)
	}
	t.measures.Prepares += uint64(len(prepared))
	leases := make([]*coretext.PreparedLease, len(prepared))
	for i, p := range prepared {
		l := t.measures.NewLease(p)
		leases[i] = l
		t.measures.PutSharedPrepared(distinct[i].hash, distinct[i].text, l)
	}
	for _, tk := range takes {
		if tk.idx < len(leases) && leases[tk.idx] != nil {
			tk.n.text.setPrepared(leases[tk.idx].Retain())
		}
		if tk.n.text.attachments > 0 || !tk.same && !layout.MeasuresAsBefore(tk.n) {
			t.markLayout(tk.n)
		}
	}
	for _, l := range leases {
		l.Release()
	}
}
