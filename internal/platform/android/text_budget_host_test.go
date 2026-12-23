//go:build android || nsgoandroidhost

package android

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/internal/driver"
	"github.com/nsgo-dev/nsgo/internal/engine"
)

// fakeJavaTextRuntime simulates the Java engine's TextCache over the Go<->Java
// pipe, supporting configurable per-request delay, dropped replies, and both
// single-op and TEXT_BATCH requests.
type fakeJavaTextRuntime struct {
	mu          sync.Mutex
	prepared    map[uint32]string // preparedID -> text string
	layouts     map[uint32]string // layoutID -> text string
	delay       time.Duration
	dropReplies bool
	dropOnce    int // drop next N replies then reply normally
	pipeWrites  int
	batchWrites int
	singleOps   int
	closed      bool
}

func newFakeJavaTextRuntime() *fakeJavaTextRuntime {
	return &fakeJavaTextRuntime{
		prepared: map[uint32]string{},
		layouts:  map[uint32]string{},
	}
}

func (f *fakeJavaTextRuntime) setMode(delay time.Duration, drop bool, dropOnce int) {
	f.mu.Lock()
	f.delay = delay
	f.dropReplies = drop
	f.dropOnce = dropOnce
	f.mu.Unlock()
}

func (f *fakeJavaTextRuntime) counts() (pipeWrites, batchWrites, singleOps int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pipeWrites, f.batchWrites, f.singleOps
}

func (f *fakeJavaTextRuntime) resetCounts() {
	f.mu.Lock()
	f.pipeWrites = 0
	f.batchWrites = 0
	f.singleOps = 0
	f.mu.Unlock()
}

// handleFrame parses a single Go->Java wire frame [kind:1][len:4][payload]
// written to surface.out and delivers any msgTextReply back into s.receiveText.
func (f *fakeJavaTextRuntime) handleFrame(s *surface, frame []byte) error {
	if len(frame) < 5 {
		return nil
	}
	kind := frame[0]
	payload := append([]byte(nil), frame[5:]...)
	switch kind {
	case msgRelease:
		if len(payload) >= 4 {
			id := binary.BigEndian.Uint32(payload[0:4])
			f.mu.Lock()
			delete(f.prepared, id)
			delete(f.layouts, id)
			f.mu.Unlock()
		}
		return nil
	case msgTextRequest:
		f.mu.Lock()
		if f.closed {
			f.mu.Unlock()
			return io.ErrClosedPipe
		}
		f.pipeWrites++
		delay := f.delay
		drop := f.dropReplies
		if !drop && f.dropOnce > 0 {
			f.dropOnce--
			drop = true
		}
		f.mu.Unlock()

		// Process asynchronously like Java's reader thread so simulated delays
		// do not block the writer mutex while timers expire.
		go func() {
			if delay > 0 {
				time.Sleep(delay)
			}
			if drop {
				return
			}
			replyPayload := f.processTextRequest(payload)
			s.receiveText(&reader{buf: replyPayload})
		}()
		return nil
	default:
		return nil
	}
}

func (f *fakeJavaTextRuntime) processTextRequest(payload []byte) []byte {
	r := reader{payload}
	reqID := r.u64()
	kind := r.byte()
	var out writer
	out.u64(reqID)
	out.byte(kind)
	if kind == textBatch {
		f.mu.Lock()
		f.batchWrites++
		f.mu.Unlock()
		count := int(r.u32())
		out.byte(0) // outer ok
		out.u32(uint32(count))
		for range count {
			opKind := r.byte()
			opLen := int(r.u32())
			opBody := r.buf[:opLen]
			r.buf = r.buf[opLen:]
			subBytes, subErr := f.execOp(opKind, opBody)
			out.byte(opKind)
			if subErr != "" {
				out.byte(1)
				var eb writer
				eb.str(subErr)
				out.u32(uint32(len(eb.buf)))
				out.buf = append(out.buf, eb.buf...)
			} else {
				out.byte(0)
				out.u32(uint32(len(subBytes)))
				out.buf = append(out.buf, subBytes...)
			}
		}
		return out.buf
	}
	f.mu.Lock()
	f.singleOps++
	f.mu.Unlock()
	res, errStr := f.execOp(kind, r.buf)
	if errStr != "" {
		out.byte(1)
		out.str(errStr)
		return out.buf
	}
	out.byte(0)
	out.buf = append(out.buf, res...)
	return out.buf
}

// execOp computes deterministic native metrics: width = len(text)*10 (distinct
// from ApproxTextEngine's 0.56*16 = 8.96 per char) and height = 24.
func (f *fakeJavaTextRuntime) execOp(kind byte, body []byte) ([]byte, string) {
	r := reader{body}
	switch kind {
	case textPrepare:
		id := r.u32()
		text := r.str()
		f.mu.Lock()
		f.prepared[id] = text
		f.mu.Unlock()
		return nil, ""
	case textMeasure:
		id := r.u32()
		maxW := r.points()
		f.mu.Lock()
		text, ok := f.prepared[id]
		f.mu.Unlock()
		if !ok {
			return nil, fmt.Sprintf("IOException: unknown prepared text %d", id)
		}
		w := driver.Points(len(text) * 10)
		h := driver.Points(24)
		if !maxW.IsAuto() && w > maxW && maxW > 0 {
			lines := float32(math.Ceil(float64(w / maxW)))
			w = maxW
			h = driver.Points(24 * lines)
		}
		var out writer
		out.points(w)
		out.points(h)
		return out.buf, ""
	case textLayoutOp:
		prepID := r.u32()
		layID := r.u32()
		_ = r.points()
		f.mu.Lock()
		text, ok := f.prepared[prepID]
		if ok {
			f.layouts[layID] = text
		}
		f.mu.Unlock()
		if !ok {
			return nil, fmt.Sprintf("IOException: unknown prepared text %d", prepID)
		}
		var out writer
		out.u32(0) // 0 attachments
		return out.buf, ""
	case textLines:
		layID := r.u32()
		f.mu.Lock()
		text, ok := f.layouts[layID]
		f.mu.Unlock()
		if !ok {
			return nil, fmt.Sprintf("IOException: unknown text layout %d", layID)
		}
		var out writer
		out.u32(1)
		out.u32(0)
		out.u32(uint32(len(text)))
		out.points(0)
		out.points(0)
		out.points(driver.Points(len(text) * 10))
		out.points(24)
		out.points(18)
		out.points(6)
		out.points(14)
		out.points(10)
		return out.buf, ""
	default:
		return nil, fmt.Sprintf("IOException: unknown text operation %d", kind)
	}
}

func newTestAndroidSurface(rt *fakeJavaTextRuntime, batchCap bool) *surface {
	var s *surface
	s = &surface{
		out: folderTestPipe{write: func(p []byte) (int, error) {
			if err := rt.handleFrame(s, p); err != nil {
				return 0, err
			}
			return len(p), nil
		}},
		started:       make(chan struct{}),
		env:           driver.Environment{OS: driver.OSAndroid, PixelRatio: 2},
		main:          treeView{images: map[driver.NodeID]*imageView{}},
		overlays:      map[uint32]*overlay{},
		pendingScenes: map[uint32]*overlay{},
		fence:         newSurfaceFence(),
		textCache:     newTextCache(defaultTextCacheMaxEntries),
	}
	s.textBatchCap.Store(batchCap)
	s.textRPC = newTextRPC(func(payload []byte, deadline time.Time) error {
		return s.sendRawBefore(msgTextRequest, deadline, payload)
	})
	s.textRPC.setRecovery(s.recoverText)
	return s
}

type mountedTextState struct {
	text   string
	native bool
	width  driver.Points
	height driver.Points
}

func TestAndroidTextCommitBudgetSlowAndDroppedRepliesFullRecovery(t *testing.T) {
	for _, batchEnabled := range []bool{true, false} {
		mode := "batched"
		if !batchEnabled {
			mode = "legacy"
		}
		t.Run(mode, func(t *testing.T) {
			rt := newFakeJavaTextRuntime()
			// Inject slow/dropped replies during the initial 12-node commit.
			rt.setMode(60*time.Millisecond, true, 0)

			s := newTestAndroidSurface(rt, batchEnabled)
			s.textRPC.setBudgets(25*time.Millisecond, 60*time.Millisecond, 20*time.Millisecond, 80*time.Millisecond)
			defer s.textRPC.close()

			var mountedMu sync.Mutex
			mountedTexts := map[driver.NodeID]mountedTextState{}
			mountedCh := make(chan struct{}, 32)
			var commitCount atomic.Int32

			var rootScope *core.Scope
			var updateSignal *core.Signal[string]
			const nodeCount = 12
			app := func(cx *core.Scope) core.Node {
				if rootScope == nil {
					rootScope = cx
					updateSignal = core.NewSignal(cx, "Row-00-Init")
				}
				children := make([]core.Node, nodeCount)
				for i := range nodeCount {
					idx := i
					if idx == 0 {
						children[idx] = core.Text{
							ContentFunc: func() string { return updateSignal.Get() },
							Style:       core.Style{FontSize: 16},
						}
					} else {
						children[idx] = core.Text{Content: fmt.Sprintf("Label-%02d-Item", idx), Style: core.Style{FontSize: 16}}
					}
				}
				return core.View{
					Style:    core.Style{Width: core.Pt(400), Height: core.Pt(600), AlignItems: core.AlignStart},
					Children: children,
				}
			}

			initStart := time.Now()
			eng := engine.Start(s, app, engine.Options{
				Size:        driver.Size{Width: 400, Height: 600},
				Environment: driver.Environment{OS: driver.OSAndroid, PixelRatio: 2},
				Observe: func(_ uint32, b *driver.MountBatch) {
					commitCount.Add(1)
					mountedMu.Lock()
					for _, it := range b.Items {
						switch it.Kind {
						case driver.ItemText:
							l, _ := it.Text.Layout.(*textLayout)
							st := mountedTexts[it.ID]
							st.text = it.Text.Text
							st.native = l != nil && l.native
							st.width = it.Text.Content.Size.Width
							st.height = it.Text.Content.Size.Height
							mountedTexts[it.ID] = st
						case driver.ItemDelete:
							delete(mountedTexts, it.ID)
						}
					}
					mountedMu.Unlock()
					select {
					case mountedCh <- struct{}{}:
					default:
					}
				},
			})
			s.envMu.Lock()
			s.engine = eng
			s.envMu.Unlock()
			close(s.started)
			defer eng.Close()

			// Wait for initial commit under stalled/dropped Java replies.
			select {
			case <-mountedCh:
			case <-time.After(2 * time.Second):
				t.Fatal("initial commit timed out")
			}
			initialCommitDur := time.Since(initStart)

			// Verify initial commit was capped by the 60ms per-commit budget (never 12 x 25ms+ or 12 x 1s).
			if initialCommitDur > 250*time.Millisecond {
				t.Fatalf("initial stalled commit took %v, exceeded per-commit budget cap", initialCommitDur)
			}
			stBefore := s.textRPC.stats()
			if stBefore.Timeouts == 0 || stBefore.BudgetExceeded == 0 {
				t.Fatalf("expected both timeouts and budget-exceeded short-circuits during stall, got %+v", stBefore)
			}

			// Verify some texts fell back to non-native during the stall.
			mountedMu.Lock()
			if len(mountedTexts) != nodeCount {
				mountedMu.Unlock()
				t.Fatalf("mounted text count = %d, want %d", len(mountedTexts), nodeCount)
			}
			fallbackCount := 0
			for _, m := range mountedTexts {
				if !m.native {
					fallbackCount++
				}
			}
			mountedMu.Unlock()
			if fallbackCount == 0 {
				t.Fatal("expected provisional fallback layouts during dropped Java replies")
			}

			// Phase 2: Java recovers! Automatic recovery must re-measure & mount ALL 12 texts natively.
			rt.setMode(0, false, 0)

			deadline := time.Now().Add(2 * time.Second)
			allNativeAccurate := func() bool {
				mountedMu.Lock()
				defer mountedMu.Unlock()
				if len(mountedTexts) != nodeCount {
					return false
				}
				for _, m := range mountedTexts {
					wantW := driver.Points(len(m.text) * 10)
					if !m.native || m.width != wantW || m.height != 24 {
						return false
					}
				}
				return true
			}
			for !allNativeAccurate() {
				if time.Now().After(deadline) {
					mountedMu.Lock()
					t.Fatalf("layout did not fully recover with native metrics; state=%+v rpcStats=%+v", mountedTexts, s.textRPC.stats())
					mountedMu.Unlock()
				}
				select {
				case <-mountedCh:
				case <-time.After(20 * time.Millisecond):
				}
			}

			// The recovery ends once the engine has committed it.
			for s.textRPC.stats().RecoveriesCompleted < 1 {
				if time.Now().After(deadline) {
					t.Fatalf("expected completed recovery in stats, got %+v", s.textRPC.stats())
				}
				time.Sleep(time.Millisecond)
			}

			// Phase 3: Input-to-display latency + cache reuse + TEXT_BATCH round-trip reduction.
			rt.resetCounts()
			updateStart := time.Now()
			rootScope.Post(func() {
				updateSignal.Set("Row-00-Updated!")
			})
			for {
				mountedMu.Lock()
				found := false
				for _, m := range mountedTexts {
					if m.text == "Row-00-Updated!" && m.native && m.width == driver.Points(len("Row-00-Updated!")*10) {
						found = true
						break
					}
				}
				mountedMu.Unlock()
				if found {
					break
				}
				if time.Now().After(updateStart.Add(2 * time.Second)) {
					t.Fatal("updated text did not mount")
				}
				select {
				case <-mountedCh:
				case <-time.After(10 * time.Millisecond):
				}
			}
			inputToDisplay := time.Since(updateStart)
			if inputToDisplay > 100*time.Millisecond {
				t.Fatalf("input-to-display latency = %v, want <= 100ms after recovery", inputToDisplay)
			}

			pipeWrites, batchWrites, _ := rt.counts()
			if batchEnabled {
				if batchWrites == 0 {
					t.Fatalf("expected TEXT_BATCH pipe writes when FEAT_TEXT_BATCH is active (pipeWrites=%d)", pipeWrites)
				}
				// Updating 1 text node takes at most 2 round-trips (batched Prepare+Measure + Layout) instead of 3+!
				if pipeWrites > 3 {
					t.Fatalf("batched single-text update used %d pipe writes, want <= 3", pipeWrites)
				}
			} else {
				if batchWrites != 0 {
					t.Fatalf("legacy mode must not send TEXT_BATCH, got %d", batchWrites)
				}
			}

			// Re-setting the original string should hit the Go-side textCache!
			cacheBefore := s.textCache.stats()
			rt.resetCounts()
			rootScope.Post(func() {
				updateSignal.Set("Row-00-Init")
			})
			eng.Sync()
			cacheAfter := s.textCache.stats()
			if cacheAfter.PrepareHits <= cacheBefore.PrepareHits {
				t.Fatalf("expected textCache prepare hit on returning text: before=%+v after=%+v", cacheBefore, cacheAfter)
			}
		})
	}
}

// An app with several times the text one commit has time for shows all of it, and a late text later on blanks no other.
func TestAndroidTextRecoveryFinishesBeyondTheBudget(t *testing.T) {
	for _, batched := range []bool{true, false} {
		t.Run(fmt.Sprintf("batched=%v", batched), func(t *testing.T) {
			rt := newFakeJavaTextRuntime()
			rt.setMode(time.Millisecond, false, 0)
			s := newTestAndroidSurface(rt, batched)
			s.textRPC.setBudgets(50*time.Millisecond, 50*time.Millisecond, time.Millisecond, 5*time.Millisecond)
			defer s.textRPC.close()

			const count = 600
			var mu sync.Mutex
			native := map[string]bool{}
			blanked := map[string]bool{}
			var scope *core.Scope
			var changing *core.Signal[string]
			eng := engine.Start(s, func(cx *core.Scope) core.Node {
				scope, changing = cx, core.NewSignal(cx, "changing")
				children := []core.Node{core.Text{ContentFunc: changing.Get}}
				for i := range count {
					children = append(children, core.Text{Content: fmt.Sprintf("text %d", i)})
				}
				return core.View{Style: core.Style{Width: core.Pt(400), AlignItems: core.AlignStart}, Children: children}
			}, engine.Options{
				Size:        driver.Size{Width: 400, Height: 600},
				Environment: driver.Environment{OS: driver.OSAndroid, PixelRatio: 2},
				Observe: func(_ uint32, b *driver.MountBatch) {
					mu.Lock()
					defer mu.Unlock()
					for _, it := range b.Items {
						if it.Kind == driver.ItemText {
							l, _ := it.Text.Layout.(*textLayout)
							native[it.Text.Text] = l != nil && l.native
							blanked[it.Text.Text] = blanked[it.Text.Text] || !native[it.Text.Text]
						}
					}
				},
			})
			defer eng.Close()
			s.envMu.Lock()
			s.engine = eng
			s.envMu.Unlock()
			shown := func(want ...string) bool {
				mu.Lock()
				defer mu.Unlock()
				for _, text := range want {
					if !native[text] {
						return false
					}
				}
				return true
			}
			wait := func(what string, texts ...string) {
				t.Helper()
				for deadline := time.Now().Add(20 * time.Second); !shown(texts...); time.Sleep(5 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("%s never showed", what)
					}
				}
			}
			all := make([]string, count)
			for i := range all {
				all[i] = fmt.Sprintf("text %d", i)
			}
			wait("the page", append(all, "changing")...)

			mu.Lock()
			clear(blanked)
			mu.Unlock()
			rt.setMode(0, false, 1)
			scope.Post(func() { changing.Set("changed") })
			wait("the late text", "changed")
			mu.Lock()
			defer mu.Unlock()
			for _, text := range all {
				if blanked[text] {
					t.Fatalf("%q went blank for another text", text)
				}
			}
		})
	}
}

func TestAndroidTextPageBatches(t *testing.T) {
	rt := newFakeJavaTextRuntime()
	s := newTestAndroidSurface(rt, true)
	defer s.textRPC.close()
	measures := make([]driver.TextMeasureRequest, 33)
	layouts := make([]driver.TextLayoutRequest, len(measures))
	for i := range measures {
		p := s.prepare(0, &driver.AttributedText{Text: fmt.Sprint(i), Style: driver.TextStyle{Font: driver.Font{Size: 16}}})
		defer p.Release()
		measures[i] = driver.TextMeasureRequest{Prepared: p, MaxWidth: driver.Auto}
		layouts[i] = driver.TextLayoutRequest{Prepared: p, Size: driver.Size{Width: 100, Height: 24}}
	}
	sizes, done := s.MeasureBatch(measures)
	if done != len(measures) {
		t.Fatalf("measured %d of %d texts", done, len(measures))
	}
	for i, size := range sizes {
		if size.Width != driver.Points(len(fmt.Sprint(i))*10) || size.Height != 24 {
			t.Fatalf("text %d measured %v", i, size)
		}
	}
	if _, done = s.MeasureBatch(measures); done != len(measures) {
		t.Fatal("cached measurements incomplete")
	}
	if w, batches, _ := rt.counts(); w != 2 || batches != 2 {
		t.Fatalf("got %d writes, %d batches, want two batches including a cached repeat", w, batches)
	}
	for i, layout := range s.LayoutBatch(layouts) {
		if layout == nil || !layout.(*textLayout).native {
			t.Fatalf("missing native layout %d", i)
		}
		layout.Release()
	}
	if _, batches, _ := rt.counts(); batches != 4 {
		t.Fatalf("got %d batches after layout, want four", batches)
	}
}

func TestAndroidTextStaleCacheEntryRecoversAndPermanentEOFShortCircuits(t *testing.T) {
	rt := newFakeJavaTextRuntime()
	s := newTestAndroidSurface(rt, true)
	defer s.textRPC.close()

	a := driver.AttributedText{Text: "RecreatedSurface", Style: driver.TextStyle{Font: driver.Font{Size: 16}}}
	p1 := s.prepare(0, &a)
	sz1 := p1.Measure(driver.Auto)
	if sz1.Width != driver.Points(len(a.Text)*10) || sz1.Height != 24 {
		t.Fatalf("initial Measure(Auto) = %+v, want (160, 24)", sz1)
	}
	// Finite width >= Auto.Width + 0.02 must hit unwrapped-fit reuse with 0 pipe writes!
	rt.resetCounts()
	szFit := p1.Measure(300)
	if szFit != sz1 {
		t.Fatalf("unwrapped-fit Measure(300) = %+v, want %+v", szFit, sz1)
	}
	if w, _, _ := rt.counts(); w != 0 {
		t.Fatalf("unwrapped-fit Measure(300) sent %d pipe writes, want 0", w)
	}
	p1.Release()

	// Simulate Java dropping the prepared ID behind Go's back (e.g. surface recreated).
	rt.mu.Lock()
	clear(rt.prepared)
	rt.mu.Unlock()

	p2 := s.prepare(0, &a)
	// Narrow width misses Measure cache -> hits Java -> gets "unknown prepared text" -> transparently re-prepares!
	szNarrow := p2.Measure(80)
	if szNarrow.Width != 80 || szNarrow.Height != 48 {
		t.Fatalf("re-prepared Measure(80) = %+v, want (80, 48)", szNarrow)
	}
	lay := p2.Layout(szNarrow).(*textLayout)
	if !lay.native {
		t.Fatal("layout after transparent re-prepare was not native")
	}
	lay.Release()
	p2.Release()

	// Permanent pipe EOF must short-circuit immediately without waiting for timeout.
	rt.mu.Lock()
	rt.closed = true
	rt.mu.Unlock()
	start := time.Now()
	pDead := s.prepare(0, &driver.AttributedText{Text: "AfterEOF", Style: driver.TextStyle{Font: driver.Font{Size: 16}}})
	_ = pDead.Measure(driver.Auto)
	_ = pDead.Layout(driver.Size{Width: 100, Height: 24})
	pDead.Release()
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Fatalf("calls after permanent EOF took %v, expected immediate short-circuit", elapsed)
	}
	if !s.textRPC.isClosed() {
		t.Fatal("textRPC was not marked closed after permanent pipe EOF")
	}
}
