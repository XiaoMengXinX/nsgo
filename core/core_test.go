package core

import (
	"context"
	"errors"
	"fmt"
	"math"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"weak"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

func testRoot(opts RootOptions) *Scope {
	opts.CheckCommits = true
	return NewRoot(opts)
}

// host runs a tree headless: posts queue until drain, text is approximate.
type host struct {
	t     *testing.T
	root  *Scope
	tree  *Tree
	mu    sync.Mutex
	posts []func()
	clock *ManualClock
	errs  []error
	// frameWanted is set while the graph waits for a display frame.
	frameWanted bool
}

func newHost(t *testing.T, size Size, app func(cx *Scope) Node) *host {
	h := &host{t: t, clock: NewManualClock(time.Unix(0, 0))}
	h.root = testRoot(RootOptions{
		Post:         h.post,
		Clock:        h.clock,
		Report:       func(err error) { h.errs = append(h.errs, err) },
		RequestFrame: func() { h.frameWanted = true },
	})
	h.tree = NewTree(h.root, ApproxTextEngine{})
	h.tree.Resize(size, Geometry{})
	if app != nil {
		h.tree.Mount(app)
	}
	return h
}

// post queues fn until drain, from any goroutine.
func (h *host) post(fn func()) {
	h.mu.Lock()
	h.posts = append(h.posts, fn)
	h.mu.Unlock()
}

func (h *host) drain() {
	for {
		h.mu.Lock()
		posts := h.posts
		h.posts = nil
		h.mu.Unlock()
		if len(posts) == 0 {
			return
		}
		for _, fn := range posts {
			fn()
		}
	}
}

// frame runs the display frame the graph waits for, as a host's frame
// clock does when the display reaches it.
func (h *host) frame() {
	if h.frameWanted {
		h.frameWanted = false
		h.root.RunFrame()
	}
}

// advanceFrame moves the clock one frame and runs the frame it makes due.
func (h *host) advanceFrame() {
	h.clock.Advance(driver.FrameInterval)
	h.frame()
	h.drain()
}

func (h *host) waitPost() {
	for {
		h.mu.Lock()
		n := len(h.posts)
		h.mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// paced runs the display frames paced lists wait for, committing each.
func (h *host) paced() {
	for h.tree.Pacing() {
		h.frame()
		h.commit()
	}
}

func (h *host) commit() *driver.MountBatch {
	h.t.Helper()
	b := h.tree.Commit()
	if b == nil {
		return &driver.MountBatch{}
	}
	return b
}

func (h *host) find(testID string) *node {
	for _, n := range h.tree.nodes {
		if n != nil && !n.deleted && n.props.TestID == testID {
			return n
		}
	}
	h.t.Fatalf("no node %q", testID)
	return nil
}

func kinds(b *driver.MountBatch) map[driver.ItemKind]int {
	out := map[driver.ItemKind]int{}
	for _, it := range b.Items {
		out[it.Kind]++
	}
	return out
}

func TestSignalsMemosAndEffects(t *testing.T) {
	cx := testRoot(RootOptions{})
	count := NewSignal(cx, 1)
	doubled := NewMemo(cx, func() int { return count.Get() * 2 })
	parity := NewMemo(cx, func() bool { return doubled.Get()%4 == 0 })
	var seen []int
	var parities []bool
	stop := cx.Effect(func() { seen = append(seen, doubled.Get()) })
	cx.Effect(func() { parities = append(parities, parity.Get()) })
	count.Set(2)
	count.Set(2)
	cx.Batch(func() {
		count.Set(3)
		count.Set(4)
	})
	stop()
	count.Set(5)
	if want := []int{2, 4, 8}; !slices.Equal(seen, want) {
		t.Errorf("effect runs = %v, want %v", seen, want)
	}
	// 2 → false, 4 → true, 8 → true (unchanged: not run), 10 → false
	if want := []bool{false, true, false}; !slices.Equal(parities, want) {
		t.Errorf("parity runs = %v, want %v", parities, want)
	}
}

func TestSignalFuncNotifiesSlices(t *testing.T) {
	cx := testRoot(RootOptions{})
	list := NewSignalFunc(cx, []int{1}, nil)
	runs := 0
	cx.Effect(func() { list.Get(); runs++ })
	list.Update(func(s []int) []int { return append(s, 2) })
	if runs != 2 {
		t.Fatalf("runs = %d, want 2", runs)
	}
}

// TestReadersUnlinkInAnyOrder has readers of the same sources leave in
// orders other than they came, each move of a reader into a freed slot
// keeping its place in the others' lists.
func TestReadersUnlinkInAnyOrder(t *testing.T) {
	cx := testRoot(RootOptions{})
	a, b, gate := NewSignal(cx, 0), NewSignal(cx, 0), NewSignal(cx, true)
	runs := make([]int, 6)
	for i := range runs {
		cx.Effect(func() {
			runs[i]++
			// Odd readers read the sources the other way round, and the
			// first two stop reading a once the gate closes.
			if i%2 == 1 {
				b.Get()
			}
			if i >= 2 || gate.Get() {
				a.Get()
			}
			if i%2 == 0 {
				b.Get()
			}
		})
	}
	gate.Set(false)
	a.Set(1)
	b.Set(1)
	if want := []int{3, 3, 3, 3, 3, 3}; !slices.Equal(runs, want) {
		t.Fatalf("runs after the gate = %v, want %v", runs, want)
	}
	a.Set(2)
	if want := []int{3, 3, 4, 4, 4, 4}; !slices.Equal(runs, want) {
		t.Errorf("runs = %v, want %v: readers that left a ran", runs, want)
	}
}

func TestOwnersDisposeAndCleanUp(t *testing.T) {
	cx := testRoot(RootOptions{})
	on := NewSignal(cx, true)
	n := NewSignal(cx, 0)
	var log []string
	cx.Effect(func() {
		if !on.Get() {
			return
		}
		cx.Effect(func() { log = append(log, "inner "+strconv.Itoa(n.Get())) })
		cx.Cleanup(func() { log = append(log, "cleanup") })
	})
	n.Set(1)
	on.Set(false)
	n.Set(2) // the inner effect is gone
	want := []string{"inner 0", "inner 1", "cleanup"}
	if !slices.Equal(log, want) {
		t.Fatalf("log = %q, want %q", log, want)
	}
}

func TestDisposalWhenCleanupDisposesSiblings(t *testing.T) {
	for _, mode := range []string{"dispose", "rerun"} {
		for _, tc := range []struct {
			name    string
			dispose [][]int // dispose[i] lists the siblings child i disposes in its cleanup.
			want    []int
		}{
			{"adjacent", [][]int{2: {1}}, []int{2, 1, 0}},
			{"nonadjacent", [][]int{3: {1}}, []int{3, 1, 2, 0}},
			{"both", [][]int{4: {3, 1}}, []int{4, 3, 1, 2, 0}},
			{"cascade", [][]int{2: {3}, 3: {1}, 4: {3, 1}}, []int{4, 3, 1, 2, 0}},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				root := testRoot(RootOptions{})
				t.Cleanup(root.Dispose)
				value := NewSignal(root, 0)
				children := make([]*Scope, len(tc.dispose))
				runs := make([]int, len(children))
				var order []int
				create := func(parent *Scope) {
					for i := range children {
						child := parent.Child()
						children[i] = child
						child.Run(func() {
							child.Effect(func() { value.Get(); runs[i]++ })
							child.Cleanup(func() {
								order = append(order, i)
								for _, j := range tc.dispose[i] {
									children[j].Dispose()
								}
							})
						})
					}
				}

				if mode == "dispose" {
					parent := root.Child()
					create(parent)
					parent.Dispose()
				} else {
					on := NewSignal(root, true)
					root.Effect(func() {
						if on.Get() {
							create(root)
						} else if !slices.Equal(order, tc.want) {
							t.Errorf("cleanups before rerun = %v, want %v", order, tc.want)
						}
					})
					on.Set(false)
				}
				value.Set(1)
				if !slices.Equal(order, tc.want) {
					t.Errorf("cleanup order = %v, want %v", order, tc.want)
				}
				for i, child := range children {
					if !child.Disposed() || runs[i] != 1 {
						t.Errorf("child %d: disposed = %v, effect runs = %d, want true, 1", i, child.Disposed(), runs[i])
					}
				}
			})
		}
	}
}

func TestDisposalReentrancy(t *testing.T) {
	t.Run("self", func(t *testing.T) {
		root := testRoot(RootOptions{})
		t.Cleanup(root.Dispose)
		child := root.Child()
		var order []string
		child.Run(func() {
			child.Cleanup(func() { order = append(order, "1") })
			child.Cleanup(func() {
				order = append(order, "2-start")
				child.Dispose()
				order = append(order, "2-end")
			})
		})
		child.Dispose()
		want := []string{"2-start", "2-end", "1"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %q, want %q", order, want)
		}
		if !child.Disposed() || child.parent != nil {
			t.Fatalf("disposed = %v, parent = %v, want true, nil", child.Disposed(), child.parent)
		}
	})

	t.Run("mutual", func(t *testing.T) {
		root := testRoot(RootOptions{})
		t.Cleanup(root.Dispose)
		value := NewSignal(root, 0)
		parent := root.Child()
		children := []*Scope{parent.Child(), parent.Child(), parent.Child()}
		runs := make([]int, len(children))
		var order []string
		for i, child := range children {
			child.Run(func() {
				child.Effect(func() { value.Get(); runs[i]++ })
			})
		}
		children[0].Run(func() {
			children[0].Cleanup(func() { order = append(order, "0") })
		})
		children[1].Run(func() {
			children[1].Cleanup(func() {
				order = append(order, "1")
				children[2].Dispose()
			})
		})
		children[2].Run(func() {
			children[2].Cleanup(func() { order = append(order, "2a") })
			children[2].Cleanup(func() {
				order = append(order, "2b-start")
				children[1].Dispose()
				order = append(order, "2b-end")
			})
		})
		parent.Dispose()
		value.Set(1)
		want := []string{"2b-start", "1", "2b-end", "2a", "0"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %q, want %q", order, want)
		}
		for i, child := range children {
			if !child.Disposed() || child.parent != nil || runs[i] != 1 {
				t.Errorf("child %d: disposed = %v, parent = %v, runs = %d, want true, nil, 1", i, child.Disposed(), child.parent, runs[i])
			}
		}
	})

	t.Run("parent", func(t *testing.T) {
		root := testRoot(RootOptions{})
		t.Cleanup(root.Dispose)
		parent := root.Child()
		var order []string
		parent.Run(func() {
			parent.Cleanup(func() { order = append(order, "parent") })
		})
		a, b := parent.Child(), parent.Child()
		a.Run(func() { a.Cleanup(func() { order = append(order, "0") }) })
		b.Run(func() {
			b.Cleanup(func() {
				order = append(order, "1-start")
				parent.Dispose()
				order = append(order, "1-end")
			})
		})
		parent.Dispose()
		want := []string{"1-start", "1-end", "0", "parent"}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %q, want %q", order, want)
		}
		if !parent.Disposed() || parent.parent != nil {
			t.Fatalf("parent: disposed = %v, parent = %v, want true, nil", parent.Disposed(), parent.parent)
		}
	})

	t.Run("adopt_during_dispose", func(t *testing.T) {
		root := testRoot(RootOptions{})
		t.Cleanup(root.Dispose)
		parent := root.Child()
		var spawned []*Scope
		effectRuns := 0
		spawn := func() {
			c := parent.Child()
			spawned = append(spawned, c)
			parent.Run(func() {
				parent.Effect(func() { effectRuns++ })
			})
		}
		parent.Run(func() { parent.Cleanup(spawn) })
		child := parent.Child()
		child.Run(func() { child.Cleanup(spawn) })
		parent.Dispose()
		if len(spawned) != 2 || effectRuns != 0 {
			t.Fatalf("spawned = %d, effectRuns = %d, want 2, 0", len(spawned), effectRuns)
		}
		for i, s := range spawned {
			if !s.Disposed() {
				t.Errorf("spawned[%d] not disposed", i)
			}
		}
	})

	t.Run("stop_during_rerun", func(t *testing.T) {
		var reported []error
		root := testRoot(RootOptions{Report: func(err error) { reported = append(reported, err) }})
		t.Cleanup(root.Dispose)
		on := NewSignal(root, 0)
		runs := 0
		var stop func()
		stop = root.Effect(func() {
			on.Get()
			runs++
			child := root.Child()
			child.Run(func() {
				child.Cleanup(func() { stop() })
			})
		})
		on.Set(1)
		on.Set(2)
		if runs != 1 || len(reported) != 0 {
			t.Fatalf("runs = %d, reported = %v, want 1, none", runs, reported)
		}
	})
}

func TestRegistrationsDuringFinalDisposal(t *testing.T) {
	for _, mode := range []string{"direct", "cascade", "inside-live-run", "effect-stop"} {
		t.Run(mode, func(t *testing.T) {
			var reported []error
			root := testRoot(RootOptions{Report: func(err error) { reported = append(reported, err) }})
			t.Cleanup(root.Dispose)
			parent, live, caller := root.Child(), root.Child(), root.Child()
			owner := parent.Child()
			value := NewSignal(root, 0)
			early := owner.Child()
			var late *Scope
			var seen []int
			var releases, runs int
			var afterStopped bool
			read := func() int { runs++; return value.Get() }
			registerLate := func(cx *Scope) {
				cx.Cleanup(nil)
				cx.Cleanup(func() { releases++ })
				late = cx.Child()
				cx.Effect(func() { read() })
				cx.RenderEffect(func() { read() })
				NewMemo(cx, read)
				afterStopped = !cx.AfterFunc(time.Hour, func() { runs++ })()
				live.Run(func() {
					cx.Effect(func() { seen = append(seen, value.Get()) })
				})
			}

			switch mode {
			case "direct":
				owner.Cleanup(func() { registerLate(owner) })
				owner.Dispose()
			case "cascade":
				owner.Cleanup(func() { registerLate(owner) })
				parent.Dispose()
			case "inside-live-run":
				owner.Cleanup(func() { registerLate(owner) })
				caller.Run(func() { owner.Dispose() })
			case "effect-stop":
				stop := owner.Effect(func() {
					owner.Cleanup(func() { registerLate(owner) })
				})
				stop()
				early.Dispose()
			}
			// Nil cleanup on an already-disposed scope is also a no-op.
			if mode != "effect-stop" {
				owner.Cleanup(nil)
			}
			if late == nil || !late.Disposed() || releases != 1 {
				t.Fatalf("immediately after disposal: late disposed = %v, releases = %d, want true and 1", late != nil && late.Disposed(), releases)
			}
			value.Set(1)
			owner.Dispose()
			value.Set(2)
			if !early.Disposed() || !late.Disposed() {
				t.Fatal("disposal left a child alive or skipped the cleanup")
			}
			if !afterStopped {
				t.Error("AfterFunc during final disposal armed a live timer")
			}
			if releases != 1 || runs != 0 || len(reported) != 0 {
				t.Errorf("releases = %d, computation runs = %d, reported = %v, want 1, 0, none", releases, runs, reported)
			}
			if !slices.Equal(seen, []int{0, 1, 2}) {
				t.Errorf("effect under the live owner saw %v, want [0 1 2]", seen)
			}
		})
	}
}

func TestRerunAcceptsNewChildrenAndCleanups(t *testing.T) {
	root := testRoot(RootOptions{})
	t.Cleanup(root.Dispose)
	value := NewSignal(root, 0)
	var first, current, lateChild *Scope
	var released []int
	lateReleases := 0
	stop := root.Effect(func() {
		n := value.Get()
		first, current = current, root.Child()
		root.Cleanup(func() {
			released = append(released, n)
			if n == 0 {
				root.Cleanup(func() { lateReleases++ })
				lateChild = root.Child()
			}
		})
	})
	value.Set(1)
	if !first.Disposed() || current.Disposed() || !slices.Equal(released, []int{0}) {
		t.Fatalf("rerun did not replace the first child and cleanup: releases %v", released)
	}
	if lateReleases != 1 || lateChild == nil || !lateChild.Disposed() {
		t.Fatalf("rerun cleanup late registration: releases = %d, lateChild disposed = %v, want 1 and true", lateReleases, lateChild != nil && lateChild.Disposed())
	}
	stop()
	if !current.Disposed() || !slices.Equal(released, []int{0, 1}) {
		t.Fatalf("stop did not dispose the replacement: releases %v", released)
	}
}

func TestRecursiveCleanupRegistrationIsBounded(t *testing.T) {
	var reported error
	root := testRoot(RootOptions{Report: func(err error) { reported = err }})
	finished := false
	root.Cleanup(func() { finished = true })
	calls := 0
	var again func()
	again = func() {
		calls++
		if calls < maxImmediateCleanupDepth+2 {
			root.Cleanup(again)
		}
	}
	root.Cleanup(again)
	root.Dispose()
	if reported == nil || !strings.Contains(reported.Error(), "recursive cleanup") || !finished {
		t.Fatalf("recursive registration: reported %v, remaining cleanup ran = %t", reported, finished)
	}
}

func TestDisposalBatchesCleanupWrites(t *testing.T) {
	theme := NewKey("theme during dispose", "none")
	root := testRoot(RootOptions{})
	theme.Provide(root, "dark")
	page := root.Child()
	flag := NewSignal(page, true)
	var seen []string
	page.Effect(func() {
		flag.Get()
		seen = append(seen, theme.Use(page))
	})
	card := page.Child()
	card.Cleanup(func() { flag.Set(false) })

	root.Dispose()
	if want := []string{"dark"}; !slices.Equal(seen, want) {
		t.Fatalf("effect ran during disposal: seen = %q, want %q", seen, want)
	}
}

// An effect outside the disposed subtree runs once for all the cleanups' writes, after the subtree is gone, with its context values.
func TestDisposalFlushesOutsideEffectsAfterCleanup(t *testing.T) {
	theme := NewKey("theme after dispose", "none")
	root := testRoot(RootOptions{})
	page := root.Child()
	theme.Provide(page, "dark")
	n := NewSignal(page, 0)
	section := page.Child()
	var seen []string
	page.Effect(func() {
		seen = append(seen, fmt.Sprint(n.Get(), " ", theme.Use(page), " ", section.Disposed()))
	})
	for i := range 2 {
		card := section.Child()
		card.Cleanup(func() { n.Set(n.GetUntracked() + 1 + i) })
	}

	section.Dispose()
	if want := []string{"0 dark false", "3 dark true"}; !slices.Equal(seen, want) {
		t.Fatalf("outside effect saw %q, want %q", seen, want)
	}
	root.Dispose()
}

func TestScopeDisposedFromWorker(t *testing.T) {
	for _, mode := range []string{"direct", "parent"} {
		t.Run(mode, func(t *testing.T) {
			root := testRoot(RootOptions{})
			t.Cleanup(root.Dispose)
			child := root.Child()
			if child.Disposed() {
				t.Fatal("new child is disposed")
			}
			states := make(chan bool, 2)
			done := make(chan struct{})
			go func() {
				states <- child.Disposed()
				<-done
				states <- child.Disposed()
			}()
			// The first read is unordered with disposal; -race checks it.
			if mode == "direct" {
				child.Dispose()
			} else {
				root.Dispose()
			}
			close(done)
			<-states
			if !<-states {
				t.Fatal("worker did not see the child disposed")
			}
		})
	}
}

// A Show whose condition a cleanup flips while the app is torn down does not build a branch in the tree being disposed.
func TestDisposalBuildsNoBranch(t *testing.T) {
	user := NewKey("user during dispose", "")
	var built []string
	h := newHost(t, Size{Width: 100, Height: 100}, nil)
	user.Provide(h.root, "ada")
	h.tree.Mount(func(cx *Scope) Node {
		signedOut := NewSignal(cx, false)
		return View{Children: []Node{
			Show{When: signedOut.Get, Then: func(cx *Scope) Node {
				built = append(built, "user "+user.Use(cx))
				return Text{Content: "signed out"}
			}},
			Dynamic(func(cx *Scope) Node {
				cx.Cleanup(func() { signedOut.Set(true) })
				return View{}
			}),
		}}
	})
	h.commit()

	h.root.Dispose()
	if len(built) != 0 || len(h.errs) != 0 {
		t.Fatalf("teardown built %q, errors %v", built, h.errs)
	}
}

// A memo read outside a batch disposes what it built before it runs again; a cleanup's write there runs its readers only after the memo has run, never the memo inside its own run.
func TestMemoRerunBatchesCleanupWrites(t *testing.T) {
	root := testRoot(RootOptions{})
	src := NewSignal(root, 0)
	n := NewSignal(root, 0)
	runs := 0
	m := NewMemo(root, func() int {
		runs++
		v := src.Get()
		root.Cleanup(func() { n.Set(n.GetUntracked() + 1) })
		return v
	})
	var seen []int
	root.Effect(func() {
		n.Get()
		seen = append(seen, m.GetUntracked())
	})

	src.Set(1)
	if got := m.Get(); got != 1 {
		t.Fatalf("memo = %d, want 1", got)
	}
	if runs != 2 || !slices.Equal(seen, []int{0, 1}) {
		t.Fatalf("memo ran %d times, effect saw %v; want 2 runs and [0 1]", runs, seen)
	}
	root.Dispose()
}

func TestEffectRerunsOnOwnWrite(t *testing.T) {
	cx := testRoot(RootOptions{})
	n := NewSignal(cx, 0)
	cx.Effect(func() {
		if v := n.Get(); v < 3 {
			n.Set(v + 1)
		}
	})
	if n.GetUntracked() != 3 {
		t.Fatalf("n = %d, want 3", n.GetUntracked())
	}
}

var themeKey = NewKey("theme", "light")

func TestContextAndPost(t *testing.T) {
	var seen []string
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		themeKey.Provide(cx, "dark")
		return Func(func(cx *Scope) Node {
			seen = append(seen, themeKey.Use(cx))
			label := NewSignal(cx, "loading")
			go cx.Post(func() { label.Set("done") })
			return Text{ContentFunc: label.Get, TestID: "label"}
		})
	})
	if !slices.Equal(seen, []string{"dark"}) {
		t.Fatalf("context = %q", seen)
	}
	h.commit()
	h.waitPost()
	h.drain()
	if got := h.find("label").text.content; got != "done" {
		t.Fatalf("label = %q", got)
	}
	if themeKey.Use(h.root) != "light" {
		t.Fatal("a key provided below leaked to the root")
	}
}

func TestContextLookupOnBundleScope(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, nil)
	t.Cleanup(h.root.Dispose)
	sessionKey := NewKey("session", NewSignal(h.root, "no session"))
	themeKey := NewKey("theme", "light")
	bundle := h.root.Child()
	session := NewSignal(bundle, "mod-a")
	sessionKey.Provide(bundle, session)

	who := func(cx *Scope) string {
		var session *Signal[string]
		cx.Run(func() { session = sessionKey.Use(cx) })
		return session.Get()
	}
	describe := func(cx *Scope) string {
		bundleSession := who(cx)
		return themeKey.Use(cx) + " / " + sessionKey.Use(cx).Get() + " / " + bundleSession
	}
	if got := describe(bundle); got != "light / mod-a / mod-a" {
		t.Fatalf("outside render = %q, want light / mod-a / mod-a", got)
	}
	if got := who(bundle.Child()); got != "mod-a" {
		t.Fatalf("bundle descendant session = %q, want mod-a", got)
	}
	if got := who(h.root); got != "no session" {
		t.Fatalf("root session = %q, want no session", got)
	}

	label := func(id string) Text {
		return Text{TestID: id, ContentFunc: func() string { return describe(bundle) }}
	}
	h.tree.Mount(func(cx *Scope) Node {
		themeKey.Provide(cx, "dark")
		return View{Children: []Node{
			label("no-host-session"),
			Func(func(cx *Scope) Node {
				sessionKey.Provide(cx, NewSignal(cx, "host"))
				return label("host-session")
			}),
		}}
	})
	checkLabels := func(wantBundle string) {
		t.Helper()
		h.commit()
		if got, want := h.find("no-host-session").text.content, "dark / no session / "+wantBundle; got != want {
			t.Errorf("host render without its own session = %q, want %q", got, want)
		}
		if got, want := h.find("host-session").text.content, "dark / host / "+wantBundle; got != want {
			t.Errorf("host render with its own session = %q, want %q", got, want)
		}
	}
	checkLabels("mod-a")
	session.Set("mod-a refreshed")
	checkLabels("mod-a refreshed")
}

func TestAfterFuncRunsOnClock(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		n := NewSignal(cx, 0)
		cx.AfterFunc(time.Second, func() { n.Set(1) })
		return Text{ContentFunc: func() string { return strconv.Itoa(n.Get()) }, TestID: "n"}
	})
	h.clock.Advance(999 * time.Millisecond)
	h.drain()
	if h.find("n").text.content != "0" {
		t.Fatal("fired early")
	}
	h.clock.Advance(time.Millisecond)
	h.drain()
	if h.find("n").text.content != "1" {
		t.Fatal("did not fire")
	}
}

func TestAfterFuncRemovesFinishedTimers(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	owner := h.root
	called := 0
	owner.AfterFunc(time.Second, func() { called++ })
	if got := len(owner.timers); got != 1 {
		t.Fatalf("pending timers after arm = %d, want 1", got)
	}
	h.clock.Advance(time.Second)
	h.drain()
	if called != 1 {
		t.Fatalf("called %d times, want 1", called)
	}
	if got := len(owner.timers); got != 0 {
		t.Fatalf("pending timers after fire = %d, want 0", got)
	}

	stop := owner.AfterFunc(time.Hour, func() { called++ })
	if !stop() || stop() {
		t.Fatal("stop return values changed")
	}
	if got := len(owner.timers); got != 0 {
		t.Fatalf("pending timers after stop = %d, want 0", got)
	}

	child := owner.Child()
	child.AfterFunc(time.Hour, func() { called++ })
	child.Dispose()
	if got := len(child.timers); got != 0 {
		t.Fatalf("pending timers after dispose = %d, want 0", got)
	}
}

// A cleanup taken off its owner never runs and leaves nothing on it, however many are registered and removed under a long-lived owner (#2339), and the rest still run last registered first.
func TestRemovedCleanupsLeaveTheOwner(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	owner := h.root.Child()
	var ran []int
	keep := func(i int) { owner.addCleanup(func() { ran = append(ran, i) }) }
	keep(1)
	for i := range 1000 {
		a := owner.addCleanup(func() { t.Errorf("removed cleanup %d ran", i) })
		b := owner.addCleanup(func() { t.Errorf("removed cleanup %d ran", i) })
		a.remove()
		if i%2 == 0 {
			keep(100 + i)
		}
		b.remove()
		b.remove()
	}
	keep(2)
	if got := len(owner.cleanups); got > 1100 {
		t.Fatalf("owner holds %d cleanups for 502 live ones", got)
	}
	// One cleanup removes another that has not run yet, as closing a resource does with what it holds.
	var later *cleanup
	owner.addCleanup(func() { later.remove() })
	later = owner.addCleanup(func() { t.Error("cleanup removed during disposal ran") })
	owner.addCleanup(func() { later.remove() })
	owner.Dispose()
	if len(ran) != 502 || ran[0] != 2 || ran[len(ran)-1] != 1 || ran[1] != 100+998 {
		t.Fatalf("ran %d cleanups, first %v, last %d", len(ran), ran[:2], ran[len(ran)-1])
	}
	if owner.cleanups != nil || owner.removed != 0 {
		t.Fatalf("disposed owner keeps %d cleanups, %d removed", len(owner.cleanups), owner.removed)
	}
}

// The hook other packages use registers on the running owner, as Scope.Cleanup does, so a cleanup registered from an effect goes when the effect runs again.
func TestScopeCleanupHookFollowsTheRunningOwner(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	cx := h.root.Child()
	n := NewSignal(cx, 0)
	runs := 0
	cx.Effect(func() {
		n.Get()
		driver.ScopeCleanup(cx, func() { runs++ })
	})
	h.drain()
	n.Set(1)
	h.drain()
	if runs != 1 {
		t.Fatalf("cleanup ran %d times after the effect ran again, want 1", runs)
	}
	if len(cx.cleanups) != 0 {
		t.Fatalf("the scope holds %d cleanups the effect registered", len(cx.cleanups))
	}
	cx.Dispose()
	if runs != 2 {
		t.Fatalf("cleanup ran %d times after disposal, want 2", runs)
	}
	disposed := 0
	remove := driver.ScopeCleanup(cx, func() { disposed++ })
	remove()
	if disposed != 1 {
		t.Fatalf("a cleanup on a disposed scope ran %d times, want 1 at once", disposed)
	}
}

func TestManualClockClearsStoppedTimerTail(t *testing.T) {
	c := NewManualClock(time.Unix(0, 0))
	stop := c.AfterFunc(time.Hour, func() {})
	stop()
	c.Advance(0)
	backing := c.timers[:cap(c.timers)]
	if len(c.timers) != 0 || (len(backing) > 0 && backing[0] != nil) {
		t.Fatalf("stopped timer remains in clock backing array: len=%d cap=%d", len(c.timers), cap(c.timers))
	}
}

func timerCount(o *Scope) int {
	o.timerMu.Lock()
	defer o.timerMu.Unlock()
	return len(o.timers)
}

func TestAfterFuncStopReturns(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	called := 0
	stop := h.root.AfterFunc(time.Second, func() { called++ })
	h.clock.Advance(time.Second)
	h.drain()
	if stop() || stop() {
		t.Fatal("stop after the call ran reported stopping it")
	}

	// The clock has fired and the call waits in the post queue: stopping now still keeps fn from running.
	stop = h.root.AfterFunc(time.Second, func() { called++ })
	h.clock.Advance(time.Second)
	if !stop() {
		t.Fatal("stop before the posted call ran reported nothing stopped")
	}
	if stop() {
		t.Fatal("a second stop reported stopping the timer")
	}
	h.drain()
	if called != 1 {
		t.Fatalf("called %d times, want 1", called)
	}
	if got := timerCount(h.root); got != 0 {
		t.Fatalf("pending timers = %d, want 0", got)
	}
}

func TestAfterFuncReleasesFinishedTimers(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	fired := func() weak.Pointer[[1 << 16]byte] {
		buf := new([1 << 16]byte)
		h.root.AfterFunc(time.Millisecond, func() { buf[0]++ })
		return weak.Make(buf)
	}()
	stopped := func() weak.Pointer[[1 << 16]byte] {
		buf := new([1 << 16]byte)
		h.root.AfterFunc(time.Hour, func() { buf[0]++ })()
		return weak.Make(buf)
	}()
	h.clock.Advance(time.Millisecond)
	h.drain()
	// Re-arm a timer under one owner as a repeating tick does, letting it fire or stopping it each time.
	for i := range 1000 {
		stop := h.root.AfterFunc(time.Millisecond, func() {})
		if i%2 == 0 {
			stop()
		}
		h.clock.Advance(time.Millisecond)
		h.drain()
		if got := timerCount(h.root); got != 0 {
			t.Fatalf("pending timers after %d re-arms = %d, want 0", i+1, got)
		}
	}
	goruntime.GC()
	if fired.Value() != nil {
		t.Error("a fired timer's callback is still reachable")
	}
	if stopped.Value() != nil {
		t.Error("a stopped timer's callback is still reachable")
	}
}

func TestAfterFuncStopsWithItsOwner(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	called := 0
	child := h.root.Child()
	child.AfterFunc(time.Hour, func() { called++ })
	child.AfterFunc(time.Second, func() { called++ })
	// A cleanup that arms a timer as the owner goes does not leave it running.
	child.Cleanup(func() { child.AfterFunc(time.Second, func() { called++ }) })
	h.clock.Advance(time.Second)
	child.Dispose()
	if got := timerCount(child); got != 0 {
		t.Fatalf("pending timers after dispose = %d, want 0", got)
	}
	h.clock.Advance(time.Hour)
	h.drain()
	if called != 0 {
		t.Fatalf("a disposed owner's timers called fn %d times", called)
	}

	// Arming a timer on a disposed owner stops it before it starts, as a cleanup registered there runs at once.
	stop := child.AfterFunc(time.Second, func() { called++ })
	if stop() {
		t.Fatal("stop of a timer armed on a disposed owner reported stopping it")
	}
	h.clock.Advance(time.Second)
	h.drain()
	if called != 0 || timerCount(child) != 0 {
		t.Fatalf("timer armed on a disposed owner: called %d, pending %d", called, timerCount(child))
	}
}

func TestAfterFuncStopsWhenItsComputationRunsAgain(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	n := NewSignal(h.root, 0)
	var calls []int
	var owner *Scope
	h.root.Effect(func() {
		v := n.Get()
		owner = h.root.current()
		h.root.AfterFunc(time.Second, func() { calls = append(calls, v) })
	})
	if got := timerCount(owner); got != 1 {
		t.Fatalf("pending timers = %d, want 1", got)
	}
	// The clock fires the first run's timer, then the effect runs again before the posted call does: the call belongs to the run that is gone.
	h.clock.Advance(time.Second)
	n.Set(1)
	h.drain()
	if len(calls) != 0 {
		t.Fatalf("calls = %v, want none: the previous run's timer ran after the computation ran again", calls)
	}
	h.clock.Advance(time.Second)
	h.drain()
	if !slices.Equal(calls, []int{1}) {
		t.Fatalf("calls = %v, want [1]", calls)
	}
	if got := timerCount(owner); got != 0 {
		t.Fatalf("pending timers after fire = %d, want 0", got)
	}
}

func TestDynamicHandlerContextAndAfterFuncWithRun(t *testing.T) {
	var showPage *Signal[bool]
	var directCtx, ranCtx, pageCtx context.Context
	directFired, ranFired, unmountedFired := 0, 0, 0

	h := newHost(t, Size{Width: 100, Height: 100}, func(root *Scope) Node {
		showPage = NewSignal(root, true)
		return Show{
			When: showPage.Get,
			Then: func(cx *Scope) Node {
				pageCtx = cx.Context()
				loading := NewSignal(cx, false)
				return Dynamic(func(*Scope) Node {
					_ = loading.Get()
					return View{
						TestID: "load",
						Style:  Style{Width: Pt(100), Height: Pt(30)},
						OnPress: func(PressEvent) {
							directCtx = cx.Context()
							cx.Run(func() { ranCtx = cx.Context() })
							cx.AfterFunc(100*time.Millisecond, func() { directFired++ })
							cx.Run(func() {
								cx.AfterFunc(100*time.Millisecond, func() { ranFired++ })
								cx.AfterFunc(time.Second, func() { unmountedFired++ })
							})
							loading.Set(true)
						},
					}
				})
			},
		}
	})
	h.commit()

	btn := h.find("load")
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: btn.id})
	h.commit()

	if directCtx.Err() == nil {
		t.Fatal("cx.Context() called directly in a Dynamic handler survived the Dynamic rerun, want cancelled")
	}
	if ranCtx.Err() != nil {
		t.Fatalf("cx.Context() via cx.Run was cancelled by the Dynamic rerun: %v", ranCtx.Err())
	}
	if pageCtx.Err() != nil {
		t.Fatalf("cx.Context() captured outside Dynamic was cancelled by the Dynamic rerun: %v", pageCtx.Err())
	}

	h.clock.Advance(100 * time.Millisecond)
	h.drain()
	if directFired != 0 {
		t.Fatalf("direct AfterFunc fired %d times after Dynamic rerun, want 0", directFired)
	}
	if ranFired != 1 {
		t.Fatalf("AfterFunc via cx.Run fired %d times after Dynamic rerun, want 1", ranFired)
	}

	// Unmounting the page cancels the context and stops remaining timers owned by cx.
	showPage.Set(false)
	h.commit()
	if ranCtx.Err() == nil {
		t.Fatal("cx.Context() via cx.Run was not cancelled when the page unmounted")
	}
	if pageCtx.Err() == nil {
		t.Fatal("cx.Context() captured outside Dynamic was not cancelled when the page unmounted")
	}
	h.clock.Advance(time.Second)
	h.drain()
	if unmountedFired != 0 {
		t.Fatalf("AfterFunc via cx.Run fired %d times after page unmount, want 0", unmountedFired)
	}
}

func TestEffectContextCancelsOnRerun(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node { return View{} })
	n := NewSignal(h.root, 0)
	var ctxs []context.Context
	h.root.Effect(func() {
		_ = n.Get()
		ctxs = append(ctxs, h.root.Context())
	})
	if len(ctxs) != 1 || ctxs[0].Err() != nil {
		t.Fatalf("initial effect context: len=%d err=%v", len(ctxs), ctxs[0].Err())
	}
	n.Set(1)
	if len(ctxs) != 2 {
		t.Fatalf("effect ran %d times, want 2", len(ctxs))
	}
	if ctxs[0].Err() == nil {
		t.Fatal("previous effect run's context was not cancelled on rerun")
	}
	if ctxs[1].Err() != nil {
		t.Fatalf("current effect run's context was cancelled: %v", ctxs[1].Err())
	}
}

func TestTransitionEndFollowsTheNewTransition(t *testing.T) {
	var ending *Signal[bool]
	ended := 0
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		ending = NewSignal(cx, false)
		return Overlay{TestID: "o", OnTransitionEnd: func() { ended++ },
			ClassFunc: func() string {
				if ending.Get() {
					return "opacity-0 transition-opacity duration-200 delay-100"
				}
				return ""
			}}
	})
	h.commit()
	h.clock.Advance(time.Second)
	h.drain()
	if ended != 0 {
		t.Fatal("ended with no change")
	}
	ending.Set(true)
	h.commit()
	if got := h.find("o").style.Opacity.Value(); got != 0 {
		t.Fatalf("ending class not applied: opacity %v", got)
	}
	h.clock.Advance(299 * time.Millisecond)
	h.drain()
	if ended != 0 {
		t.Fatal("ended before the delay and duration")
	}
	h.clock.Advance(time.Millisecond)
	h.drain()
	if ended != 1 {
		t.Fatalf("ended %d times", ended)
	}
	// Back with no transition: at once after the commit.
	ending.Set(false)
	h.commit()
	h.clock.Advance(0)
	h.drain()
	if ended != 2 {
		t.Fatalf("ended %d times without a duration", ended)
	}
}

func frames(b *driver.MountBatch) map[NodeID]Bounds {
	out := map[NodeID]Bounds{}
	for _, it := range b.Items {
		if it.Kind == driver.ItemFrame {
			out[it.ID] = it.Frame
		}
	}
	return out
}

func TestColumnStretchesAndPads(t *testing.T) {
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		return View{Style: Style{Padding: All(10), Gap: 5, FlexGrow: 1}, TestID: "root", Children: []Node{
			Text{Content: "hello", Style: Style{FontSize: 10}, TestID: "text"},
			Input{Style: Style{Height: Pt(40)}, TestID: "input"},
		}}
	})
	h.commit()
	cases := map[string]Bounds{
		"root":  {Size: Size{Width: 200, Height: 300}},
		"text":  {Origin: Point{X: 10, Y: 10}, Size: Size{Width: 180, Height: 12}},
		"input": {Origin: Point{X: 10, Y: 27}, Size: Size{Width: 180, Height: 40}},
	}
	for id, want := range cases {
		if got := h.find(id).frame; got != want {
			t.Errorf("%s = %v, want %v", id, got, want)
		}
	}
}

func TestRowGrowsShrinksAndCenters(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 50}, func(cx *Scope) Node {
		return View{Style: Style{Direction: Row, Height: Pt(50), AlignItems: AlignCenter}, Children: []Node{
			View{Style: Style{Width: Pt(30), Height: Pt(20)}, TestID: "fixed"},
			View{Style: Style{FlexGrow: 1, Height: Pt(10)}, TestID: "grow"},
			View{Style: Style{Width: Pt(90), FlexShrink: Shrink(1), Height: Pt(10), MinWidth: Pt(40)}, TestID: "shrink"},
		}}
	})
	h.commit()
	cases := map[string]Bounds{
		"fixed":  {Origin: Point{X: 0, Y: 15}, Size: Size{Width: 30, Height: 20}},
		"grow":   {Origin: Point{X: 30, Y: 20}, Size: Size{Width: 0, Height: 10}},
		"shrink": {Origin: Point{X: 30, Y: 20}, Size: Size{Width: 70, Height: 10}},
	}
	for id, want := range cases {
		if got := h.find(id).frame; got != want {
			t.Errorf("%s = %v, want %v", id, got, want)
		}
	}
}

func TestWrapAbsoluteAndPercent(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		return View{Style: Style{Direction: Row, Wrap: Wrap, Gap: 10, Height: Pct(100)}, Children: []Node{
			View{Style: Style{Width: Pct(50), Height: Pt(10)}, TestID: "a"},
			View{Style: Style{Width: Pct(50), Height: Pt(10)}, TestID: "b"},
			View{Style: Style{Position: Absolute, Right: Pt(5), Bottom: Pt(5), Width: Pt(20), Height: Pt(20)}, TestID: "abs"},
		}}
	})
	h.commit()
	cases := map[string]Bounds{
		"a":   {Origin: Point{X: 0, Y: 0}, Size: Size{Width: 50, Height: 10}},
		"b":   {Origin: Point{X: 0, Y: 20}, Size: Size{Width: 50, Height: 10}},
		"abs": {Origin: Point{X: 75, Y: 75}, Size: Size{Width: 20, Height: 20}},
	}
	for id, want := range cases {
		if got := h.find(id).frame; got != want {
			t.Errorf("%s = %v, want %v", id, got, want)
		}
	}
}

func TestTextInheritsAndWraps(t *testing.T) {
	h := newHost(t, Size{Width: 30, Height: 100}, func(cx *Scope) Node {
		return View{Style: Style{FontSize: 10, Color: RGB(0xff0000)}, Children: []Node{
			Text{Content: "aaaa bbbb", TestID: "text"},
		}}
	})
	h.commit()
	n := h.find("text")
	if n.text.text.Style.Font.Size != 10 || n.text.text.Style.Color != RGB(0xff0000) {
		t.Errorf("style = %+v, want inherited size and color", n.text.text.Style)
	}
	if got, want := n.frame.Size, (Size{Width: 30, Height: 24}); got != want {
		t.Errorf("size = %v, want %v (stretched, two lines)", got, want)
	}
}

func TestCommitSendsOnlyChanges(t *testing.T) {
	var count *Signal[int]
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		count = NewSignal(cx, 0)
		return View{Children: []Node{
			Text{ContentFunc: func() string { return strconv.Itoa(count.Get()) }, TestID: "n"},
			View{OnPress: func(PressEvent) { count.Update(func(n int) int { return n + 1 }) }, Style: Style{Height: Pt(30)}, TestID: "button"},
		}}
	})
	first := h.commit()
	if k := kinds(first); k[driver.ItemCreate] != 4 || k[driver.ItemInsert] != 3 {
		t.Fatalf("first batch kinds = %v", k)
	}
	if h.tree.Commit() != nil {
		t.Fatal("an unchanged tree commits again")
	}
	button := h.find("button")
	if got := h.tree.HitTest(Point{X: 50, Y: 40}); got != button.id {
		t.Fatalf("hit test = %d, want %d", got, button.id)
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: button.id})
	b := h.commit()
	if k := kinds(b); k[driver.ItemText] != 1 || len(b.Items) != 1 {
		t.Errorf("batch after press = %v, want one text item", k)
	}
}

func TestShowAndEachMountAndUnmount(t *testing.T) {
	var open *Signal[bool]
	var items *Signal[[]string]
	h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
		open = NewSignal(cx, true)
		items = NewSignalFunc(cx, []string{"a", "b", "c"}, nil)
		return View{TestID: "list", Children: []Node{
			Show{When: open.Get, Then: func(cx *Scope) Node { return Text{Content: "open", TestID: "open"} }},
			Each(items.Get, func(s string) string { return s }, func(cx *Scope, item func() string, index func() int) Node {
				return Text{ContentFunc: func() string { return fmt.Sprint(index(), item()) }, TestID: "row-" + item()}
			}),
		}}
	})
	h.commit()
	list := h.find("list")
	order := func() (out []string) {
		for _, c := range list.sent.children {
			out = append(out, c.text.content)
		}
		return out
	}
	if got := order(); !slices.Equal(got, []string{"open", "0a", "1b", "2c"}) {
		t.Fatalf("children = %q", got)
	}

	open.Set(false)
	b := h.commit()
	if k := kinds(b); k[driver.ItemDelete] != 1 {
		t.Errorf("closing kinds = %v, want one delete", k)
	}

	c := h.find("row-c")
	items.Set([]string{"c", "a", "d"})
	b = h.commit()
	k := kinds(b)
	if k[driver.ItemDelete] != 1 || k[driver.ItemCreate] != 1 {
		t.Errorf("reorder kinds = %v, want b deleted and d created", k)
	}
	if h.find("row-c") != c {
		t.Error("row c was rebuilt instead of kept")
	}
	if got := order(); !slices.Equal(got, []string{"0c", "1a", "2d"}) {
		t.Errorf("children = %q", got)
	}
	// c moved before a: one insert for c, one for the new d.
	if k[driver.ItemInsert] != 2 {
		t.Errorf("inserts = %d, want 2", k[driver.ItemInsert])
	}
}

// TestEachKeepsRowsOfEqualItems reads plain items again unchanged, which
// leaves their rows as they are; items that may point elsewhere update
// their rows every time.
func TestEachKeepsRowsOfEqualItems(t *testing.T) {
	type pos struct{ x, y int }
	var ints *Signal[[]pos]
	var ptrs *Signal[[]*pos]
	intRuns, ptrRuns := 0, 0
	h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
		ints = NewSignalFunc(cx, []pos{{1, 2}, {3, 4}}, nil)
		ptrs = NewSignalFunc(cx, []*pos{{5, 6}}, nil)
		return View{Children: []Node{
			Each(ints.Get, func(p pos) int { return p.x }, func(cx *Scope, item func() pos, _ func() int) Node {
				return Dynamic(func(cx *Scope) Node { intRuns++; return Text{Content: fmt.Sprint(item())} })
			}),
			Each(ptrs.Get, func(p *pos) int { return p.x }, func(cx *Scope, item func() *pos, _ func() int) Node {
				return Dynamic(func(cx *Scope) Node { ptrRuns++; return Text{Content: fmt.Sprint(*item())} })
			}),
		}}
	})
	h.commit()
	ints.Set([]pos{{1, 2}, {3, 4}})
	ptrs.Set(ptrs.GetUntracked())
	h.commit()
	if intRuns != 2 || ptrRuns != 2 {
		t.Errorf("rows built %d and %d times, want plain items' 2 and a pointer's 2", intRuns, ptrRuns)
	}
	ints.Set([]pos{{1, 2}, {3, 5}})
	h.commit()
	if intRuns != 3 {
		t.Errorf("rows built %d times, want 3 once an item changed", intRuns)
	}
}

// A view dropped from a list of views is freed: a list cut back to fewer views keeps none of the others in its array
// past its end, where each would stay in memory with the whole subtree it was in.
func TestViewsDroppedFromListsAreFreed(t *testing.T) {
	freed := func(t *testing.T, h *host, views ...weak.Pointer[node]) {
		t.Helper()
		goruntime.GC()
		for _, v := range views {
			if n := v.Value(); n != nil {
				t.Errorf("%s stays in memory", n.props.TestID)
			}
		}
		goruntime.KeepAlive(h.tree)
	}
	views := func(prefix string, n int, opts View) Group {
		g := Group{}
		for i := range n {
			v := opts
			v.TestID = fmt.Sprint(prefix, i)
			g = append(g, v)
		}
		return g
	}
	box := func(id string) Span {
		return Span{Attachment: View{TestID: id, Style: Style{Width: Pt(10), Height: Pt(6)}}}
	}

	t.Run("rows an Each drops", func(t *testing.T) {
		var items *Signal[[]int]
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			items = NewSignalFunc(cx, []int{0, 1, 2, 3}, nil)
			return View{Children: []Node{Each(items.Get, func(i int) int { return i },
				func(cx *Scope, item func() int, _ func() int) Node { return View{TestID: fmt.Sprint("row", item())} })}}
		})
		h.commit()
		dropped := []weak.Pointer[node]{weak.Make(h.find("row2")), weak.Make(h.find("row3"))}
		items.Set([]int{0, 1})
		h.commit()
		freed(t, h, dropped...)
	})

	t.Run("views a Dynamic builds again, fewer", func(t *testing.T) {
		var n *Signal[int]
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			n = NewSignal(cx, 4)
			return View{Children: []Node{Dynamic(func(*Scope) Node { return views("view", n.Get(), View{}) })}}
		})
		h.commit()
		dropped := []weak.Pointer[node]{weak.Make(h.find("view2")), weak.Make(h.find("view3"))}
		n.Set(2)
		h.commit()
		freed(t, h, dropped...)
	})

	t.Run("attachments an element's text is set again without", func(t *testing.T) {
		var el *Element
		h := newHost(t, Size{Width: 200, Height: 100}, func(cx *Scope) Node {
			el = NewElement(cx, Text{Spans: []Span{{Content: "ab "}, box("box0"), box("box1")}})
			return View{Children: []Node{el}}
		})
		h.commit()
		dropped := []weak.Pointer[node]{weak.Make(h.find("box0")), weak.Make(h.find("box1"))}
		el.Set(Text{Spans: []Span{{Content: "ab"}}})
		h.commit()
		freed(t, h, dropped...)
	})

	t.Run("attachments a text's spans drop", func(t *testing.T) {
		var boxes *Signal[int]
		h := newHost(t, Size{Width: 200, Height: 100}, func(cx *Scope) Node {
			boxes = NewSignal(cx, 2)
			return View{Children: []Node{Text{SpansFunc: func() []Span {
				spans := []Span{{Content: "ab "}}
				for i := range boxes.Get() {
					spans = append(spans, box(fmt.Sprint("box", i)))
				}
				return spans
			}}}}
		})
		h.commit()
		dropped := []weak.Pointer[node]{weak.Make(h.find("box0")), weak.Make(h.find("box1"))}
		boxes.Set(0)
		h.commit()
		freed(t, h, dropped...)
	})

	t.Run("views that heard their last layout", func(t *testing.T) {
		var shown *Signal[bool]
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			shown = NewSignal(cx, true)
			return View{Children: []Node{Show{When: shown.Get,
				Then: func(*Scope) Node { return views("heard", 2, View{OnLayout: func(Bounds) {}}) },
				Else: func(*Scope) Node { return views("plain", 2, View{}) }}}}
		})
		h.commit()
		dropped := []weak.Pointer[node]{weak.Make(h.find("heard0")), weak.Make(h.find("heard1"))}
		shown.Set(false)
		h.commit()
		freed(t, h, dropped...)
	})

	t.Run("lists the tree updates", func(t *testing.T) {
		var shown *Signal[bool]
		list := func(id string) List {
			return List{TestID: id, Count: func() int { return 3 }, Style: Style{Height: Pt(90)},
				Row: func(*Scope, ListRow) Node { return View{Style: Style{Height: Pt(30)}} }}
		}
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			shown = NewSignal(cx, true)
			return View{Children: []Node{list("kept"), Show{When: shown.Get, Then: func(*Scope) Node { return list("list") }}}}
		})
		h.commit()
		dropped := []weak.Pointer[node]{weak.Make(h.find("list"))}
		shown.Set(false)
		h.commit()
		freed(t, h, dropped...)
	})
}

func TestCatchShowsFallbackAndResets(t *testing.T) {
	var fail *Signal[bool]
	var reset func()
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		fail = NewSignal(cx, false)
		return Catch{
			Try: func(cx *Scope) Node {
				return Dynamic(func(cx *Scope) Node {
					if fail.Get() {
						panic(errors.New("boom"))
					}
					return Text{Content: "fine", TestID: "fine"}
				})
			},
			Fallback: func(cx *Scope, err error, r func()) Node {
				reset = r
				return Text{Content: err.Error()[:len("panic: boom")], TestID: "fallback"}
			},
		}
	})
	h.commit()
	fail.Set(true)
	h.commit()
	if got := h.find("fallback").text.content; got != "panic: boom" {
		t.Fatalf("fallback = %q", got)
	}
	fail.Set(false)
	reset()
	h.commit()
	h.find("fine")
	if len(h.errs) != 0 {
		t.Fatalf("reported %v", h.errs)
	}
}

func TestInputEditIsNotMountedBack(t *testing.T) {
	var name *Signal[string]
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		name = NewSignal(cx, "")
		upper := func(s string) {
			if len(s) <= 3 {
				name.Set(s)
			}
		}
		return Input{Value: name.Get, OnChange: upper, TestID: "input"}
	})
	h.commit()
	in := h.find("input")

	h.tree.Dispatch(driver.Event{Kind: driver.EventChangeText, ID: in.id, Text: "Go", Count: 1})
	if name.Get() != "Go" {
		t.Fatalf("signal = %q", name.Get())
	}
	if b := h.tree.Commit(); b != nil {
		t.Fatalf("edit mounted back: %+v", b.Items)
	}

	// The app refuses a fourth character: the field goes back.
	h.tree.Dispatch(driver.Event{Kind: driver.EventChangeText, ID: in.id, Text: "Gooo", Count: 2})
	b := h.commit()
	if len(b.Items) != 1 || b.Items[0].Kind != driver.ItemInputValue || b.Items[0].Value != "Go" || b.Items[0].Count != 2 {
		t.Fatalf("items = %+v, want the value Go after edit 2", b.Items)
	}
}

func TestScrollContentSize(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		return Scroll{Style: Style{FlexGrow: 1}, TestID: "scroll", Children: []Node{
			View{Style: Style{Height: Pt(80)}},
			View{Style: Style{Height: Pt(80)}},
		}}
	})
	h.commit()
	s := h.find("scroll")
	if got, want := s.scroll.content, (Size{Width: 100, Height: 160}); got != want {
		t.Fatalf("content = %v, want %v", got, want)
	}
}

func TestScrollNoShrinkKeepsItsRequestedSize(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		return View{Style: Style{Height: Pt(100)}, Children: []Node{
			Scroll{TestID: "strip", NoShrink: true, Style: Style{Height: Pt(60)}, Children: []Node{
				Text{Content: "Lines Words Notes Parts"},
			}},
			View{TestID: "sibling", Style: Style{Height: Pt(80), FlexShrink: Shrink(1)}},
		}}
	})
	h.commit()
	if got := h.find("strip").frame.Size.Height; got != 60 {
		t.Fatalf("strip height = %v, want 60", got)
	}
	if got := h.find("sibling").frame.Size.Height; got != 40 {
		t.Fatalf("sibling height = %v, want 40", got)
	}
}

func TestIncreasingRun(t *testing.T) {
	got := increasingRun([]int{2, 0, -1, 1, 3})
	want := []bool{false, true, false, true, true}
	if !slices.Equal(got, want) {
		t.Fatalf("run = %v, want %v", got, want)
	}
}

func TestStateStyles(t *testing.T) {
	var disabled *Signal[bool]
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		disabled = NewSignal(cx, false)
		return View{
			Style: Style{Background: RGB(0x0000ff),
				Hover:    &Style{Background: RGB(0x00ff00)},
				Active:   &Style{Background: RGB(0xff0000)},
				Disabled: &Style{Opacity: Alpha(0.5)}},
			OnPress:  func(PressEvent) {},
			Disabled: disabled.Get,
			TestID:   "button",
		}
	})
	h.commit()
	n := h.find("button")
	if m := n.events(); !m.Has(driver.EventPressDown) || !m.Has(driver.EventMouseEnter) {
		t.Fatalf("mask = %b, want press down and hover reported", m)
	}
	bg := func() Color { return n.style.Background }
	h.tree.Dispatch(driver.Event{Kind: driver.EventMouseEnter, ID: n.id})
	if bg() != RGB(0x00ff00) {
		t.Errorf("hovered = %x", bg())
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPressDown, ID: n.id})
	if bg() != RGB(0xff0000) {
		t.Errorf("pressed = %x, want active over hover", bg())
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPressUp, ID: n.id})
	h.tree.Dispatch(driver.Event{Kind: driver.EventMouseLeave, ID: n.id})
	if bg() != RGB(0x0000ff) {
		t.Errorf("released = %x", bg())
	}
	disabled.Set(true)
	h.tree.Dispatch(driver.Event{Kind: driver.EventPressDown, ID: n.id})
	if bg() != RGB(0x0000ff) || n.style.Opacity.Value() != 0.5 {
		t.Errorf("disabled: background %x, opacity %v", bg(), n.style.Opacity.Value())
	}
	b := h.commit()
	if k := kinds(b); k[driver.ItemViewStyle] != 1 {
		t.Errorf("kinds = %v, want one view style", k)
	}
}

// TestActiveStyleInsideAButton keeps a press on a button's face the
// button's: a view inside it whose Active style alone follows presses
// would take them on the platforms that press the innermost such view.
func TestActiveStyleInsideAButton(t *testing.T) {
	face := View{Style: Style{Active: &Style{Opacity: Alpha(0.5)}}, TestID: "face"}
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		return View{Children: []Node{
			View{OnPress: func(PressEvent) {}, Children: []Node{face}},
			View{Children: []Node{View{Style: face.Style, TestID: "alone"}}},
		}}
	})
	h.commit()
	if m := h.find("face").events(); m.Has(driver.EventPressDown) || m.Has(driver.EventPressUp) {
		t.Errorf("the face inside the button follows presses: %b", m)
	}
	if m := h.find("alone").events(); m.Has(driver.EventPressDown) || m.Has(driver.EventPressUp) {
		t.Errorf("an Active style made a plain view outside the button take presses: %b", m)
	}
}

func TestEnvironment(t *testing.T) {
	var widths []Points
	var darks []bool
	var contrasts []bool
	var materials []WindowMaterial
	var states []Lifecycle
	var minimized []bool
	var login []bool
	var pointers []Pointer
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		cx.Effect(func() { states = append(states, cx.Env().Lifecycle()) })
		cx.Effect(func() { widths = append(widths, cx.Env().Window().Width) })
		cx.Effect(func() { darks = append(darks, cx.Env().Dark()) })
		cx.Effect(func() { contrasts = append(contrasts, cx.Env().IncreaseContrast()) })
		cx.Effect(func() { materials = append(materials, cx.Env().WindowMaterial()) })
		cx.Effect(func() { minimized = append(minimized, cx.Env().Minimized()) })
		cx.Effect(func() { login = append(login, cx.Env().LaunchedAtLogin()) })
		cx.Effect(func() { pointers = append(pointers, cx.Env().Pointer()) })
		return Text{Content: "Aa", Style: Style{FontSize: 10}, TestID: "text"}
	})
	h.commit()
	h.tree.Resize(Size{Width: 200, Height: 100}, Geometry{})
	h.tree.SetEnvironment(Environment{Dark: true, IncreaseContrast: true, FontScale: 2, WindowMaterial: WindowMaterialSidebar})
	h.tree.SetEnvironment(Environment{Dark: true, IncreaseContrast: true, FontScale: 2, WindowMaterial: WindowMaterialSidebar}) // unchanged: no runs
	h.commit()
	if !slices.Equal(widths, []Points{100, 200}) || !slices.Equal(darks, []bool{false, true}) || !slices.Equal(contrasts, []bool{false, true}) ||
		!slices.Equal(materials, []WindowMaterial{WindowMaterialNone, WindowMaterialSidebar}) {
		t.Fatalf("widths %v, darks %v, contrasts %v, materials %v", widths, darks, contrasts, materials)
	}
	if got := h.find("text").text.text.Style.Font.Size; got != 20 {
		t.Fatalf("font size = %v, want scaled to 20", got)
	}
	h.tree.SetEnvironment(Environment{Dark: true, FontScale: 2, WindowMaterial: WindowMaterialSidebar})
	h.commit()
	if !slices.Equal(contrasts, []bool{false, true, false}) {
		t.Fatalf("contrasts after reset %v", contrasts)
	}
	h.tree.SetEnvironment(Environment{Dark: true, FontScale: 2, WindowMaterial: WindowMaterialSidebar, Lifecycle: LifecycleBackground, Minimized: true})
	h.commit()
	if !slices.Equal(states, []Lifecycle{LifecycleActive, LifecycleBackground}) {
		t.Fatalf("lifecycle %v", states)
	}
	if !slices.Equal(minimized, []bool{false, true}) {
		t.Fatalf("minimized %v", minimized)
	}
	h.tree.SetEnvironment(Environment{LaunchedAtLogin: true})
	h.commit()
	if !slices.Equal(login, []bool{false, true}) {
		t.Fatalf("launched at login %v", login)
	}
	h.tree.SetEnvironment(Environment{Idiom: IdiomDesktop})
	h.tree.SetEnvironment(Environment{Idiom: IdiomMac}) // still PointerFine: no runs
	h.commit()
	h.tree.SetEnvironment(Environment{Idiom: IdiomTV})
	h.commit()
	h.tree.SetEnvironment(Environment{Idiom: IdiomDesktop, Pointer: PointerCoarse})
	h.commit()
	if !slices.Equal(pointers, []Pointer{PointerCoarse, PointerFine, PointerNone, PointerCoarse}) {
		t.Fatalf("pointers %v", pointers)
	}
}

func TestDeviceIdentityFollowsEnvironment(t *testing.T) {
	var names, models []string
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		cx.Effect(func() {
			names = append(names, cx.Env().DeviceName())
			models = append(models, cx.Env().DeviceModel())
		})
		return Text{Content: "Aa"}
	})
	h.commit()
	h.tree.SetEnvironment(Environment{DeviceName: "Ada's Mac", DeviceModel: "Mac15,7"})
	h.commit()
	if !slices.Equal(names, []string{"", "Ada's Mac"}) || !slices.Equal(models, []string{"", "Mac15,7"}) {
		t.Fatalf("names %v, models %v", names, models)
	}
}

func TestPlaceFlipsAndClamps(t *testing.T) {
	area := Bounds{Size: Size{Width: 100, Height: 100}}
	anchor := Bounds{Origin: Point{X: 40, Y: 80}, Size: Size{Width: 20, Height: 10}}
	p, side, room := place(anchor, Size{Width: 30, Height: 30}, area, PlaceBottom, 0, 4, 0, false)
	if side != PlaceTop || p != (Point{X: 35, Y: 46}) {
		t.Errorf("no room below: %v %v, want flipped above at {35 46}", p, side)
	}
	if room != (Size{Width: 100, Height: 76}) {
		t.Errorf("room above %v, want 100×76", room)
	}
	p, _, _ = place(Bounds{Origin: Point{X: 90, Y: 10}, Size: Size{Width: 10, Height: 10}}, Size{Width: 30, Height: 10}, area, PlaceBottom, AlignStart, 0, 0, false)
	if p.X != 70 {
		t.Errorf("x = %v, want clamped to 70", p.X)
	}
	// AlignOffset moves it along the side, toward the end, the start in a
	// layout that runs right to left.
	start := Bounds{Origin: Point{X: 10, Y: 10}, Size: Size{Width: 10, Height: 10}}
	if p, _, _ = place(start, Size{Width: 30, Height: 10}, area, PlaceBottom, AlignStart, 0, 5, false); p.X != 15 {
		t.Errorf("x = %v with AlignOffset 5, want 15", p.X)
	}
	if p, _, _ = place(start, Size{Width: 30, Height: 10}, area, PlaceRight, AlignStart, 0, 5, false); p.Y != 15 {
		t.Errorf("y = %v with AlignOffset 5 on the right, want 15", p.Y)
	}
	if p, _, _ = place(Bounds{Origin: Point{X: 60, Y: 10}, Size: Size{Width: 10, Height: 10}}, Size{Width: 30, Height: 10}, area, PlaceBottom, AlignStart, 0, 5, true); p.X != 35 {
		t.Errorf("x = %v with AlignOffset 5 right to left, want 35", p.X)
	}
}

func TestOverlayModalAndStack(t *testing.T) {
	var anchor Ref
	var log []string
	var routes *Signal[[]string]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		routes = NewSignalFunc(cx, []string{"home", "detail"}, nil)
		return View{Style: Style{FlexGrow: 1}, Children: []Node{
			View{Ref: &anchor, Style: Style{Height: Pt(40), Margin: Edges{Top: 20}}, TestID: "anchor"},
			Overlay{Anchor: &anchor, Offset: 5, Style: Style{Width: Pt(50), Height: Pt(30)}, TestID: "popover",
				OnCancel:       func() { log = append(log, "cancel") },
				OnPressOutside: func(Point) { log = append(log, "outside") }},
			Stack{Style: Style{FlexGrow: 1}, Children: []Node{
				Each(routes.Get, func(r string) string { return r }, func(cx *Scope, r func() string, _ func() int) Node {
					return Screen{Title: r(), TestID: "screen-" + r(),
						OnDismiss: func() {
							log = append(log, "dismiss "+r())
							routes.Update(func(rs []string) []string { return rs[:len(rs)-1] })
						}}
				}),
			}},
		}}
	})
	h.commit()
	pop := h.find("popover")
	if got, want := pop.frame, (Bounds{Origin: Point{X: 75, Y: 65}, Size: Size{Width: 50, Height: 30}}); got != want {
		t.Errorf("popover = %v, want centered below the anchor", got)
	}
	if pop.nativeParent() != h.tree.view {
		t.Error("the overlay is not hoisted to the root view")
	}
	if !h.find("screen-home").screen.hidden || h.find("screen-detail").screen.hidden {
		t.Error("the stack does not show only its top screen")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPressOutside, ID: pop.id, Point: Point{X: 100, Y: 40}})
	h.tree.Dispatch(driver.Event{Kind: driver.EventPressOutside, ID: pop.id, Point: Point{X: 5, Y: 200}})
	h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
	h.commit()
	if want := []string{"outside", "cancel"}; !slices.Equal(log, want) {
		t.Fatalf("log = %q, want a press on the anchor ignored and back sent to the overlay", log)
	}
	log = nil
	// Without the overlay's cancel, back pops the stack.
	pop.h.cancel = nil
	h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
	h.commit()
	if want := []string{"dismiss detail"}; !slices.Equal(log, want) {
		t.Fatalf("log = %q", log)
	}
	if h.find("screen-home").screen.hidden {
		t.Error("home is not shown after popping")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
	if len(log) != 1 {
		t.Error("the last screen popped")
	}
}

func TestModalIsALayerOfItsOwn(t *testing.T) {
	var closed string
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		return View{Style: Style{Padding: All(20)}, Children: []Node{
			Modal{TestID: "modal", Style: Style{Padding: All(10)}, OnRequestClose: func(r string) { closed = r },
				Children: []Node{Text{Content: "hi", TestID: "text"}}},
		}}
	})
	h.commit()
	m := h.find("modal")
	if m.frame != (Bounds{Size: Size{Width: 200, Height: 300}}) || m.nativeParent() != h.tree.view {
		t.Errorf("modal = %v, want the root's size, hosted by it", m.frame)
	}
	if got := h.find("text").frame.Origin; got != (Point{X: 10, Y: 10}) {
		t.Errorf("text at %v, want inside the modal's padding", got)
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
	if closed != "cancel" {
		t.Errorf("close reason = %q", closed)
	}
}

func TestImageSizesFromItsSource(t *testing.T) {
	h := newHost(t, Size{Width: 300, Height: 300}, func(cx *Scope) Node {
		return View{Style: Style{AlignItems: AlignStart}, Children: []Node{
			Image{Source: ImageSource{URI: "asset:/logo.png", Size: Size{Width: 40, Height: 20}, Scales: ScalesOf(1, 2, 3)}, TestID: "natural"},
			Image{Source: ImageSource{URI: "asset:/single.png", Size: Size{Width: 40, Height: 20}}, TestID: "single"},
			Image{Source: ImageSource{URI: "https://x/y.png", Size: Size{Width: 40, Height: 20}}, Style: Style{Width: Pt(100)}, TestID: "wide"},
			Image{Source: Src("https://x/z.png"), TestID: "unknown"},
		}}
	})
	h.tree.SetEnvironment(Environment{PixelRatio: 2})
	b := h.commit()
	sizes := map[string]Size{"natural": {Width: 40, Height: 20}, "wide": {Width: 100, Height: 50}, "unknown": {}}
	for id, want := range sizes {
		if got := h.find(id).frame.Size; got != want {
			t.Errorf("%s = %v, want %v", id, got, want)
		}
	}
	for _, it := range b.Items {
		if it.Kind == driver.ItemImage && it.ID == h.find("natural").id && it.Image().Source.URI != "asset:/logo@2x.png" {
			t.Errorf("source = %q, want the @2x variant", it.Image().Source.URI)
		}
		if it.Kind == driver.ItemImage && it.ID == h.find("single").id && it.Image().Source.URI != "asset:/single.png" {
			t.Errorf("source = %q, want the plain file", it.Image().Source.URI)
		}
	}
}

func TestImageScalesPick(t *testing.T) {
	for _, c := range []struct {
		set   ImageScales
		ratio float32
		want  float32
	}{
		{0, 2, 0},
		{ScalesOf(1, 2, 3), 1, 1},
		{ScalesOf(1, 2, 3), 1.5, 2},
		{ScalesOf(1, 2, 3), 2.5, 3},
		{ScalesOf(1, 2, 3), 4, 3},
		{ScalesOf(1, 3), 2, 3},
		{ScalesOf(2.5, -1), 2, 0},
	} {
		if got := c.set.Pick(c.ratio); got != c.want {
			t.Errorf("%08b at %v = %v, want %v", c.set, c.ratio, got, c.want)
		}
	}
}

func TestListMountsAWindowAndReusesCells(t *testing.T) {
	var count *Signal[int]
	ends := 0
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		count = NewSignal(cx, 10000)
		return List{Count: count.Get, Style: Style{FlexGrow: 1}, TestID: "list",
			OnLoadMore: func() { ends++ },
			Row: func(cx *Scope, row ListRow) Node {
				return Text{ContentFunc: func() string { return "row " + strconv.Itoa(row.Index()) },
					Style: Style{Height: Pt(30)}}
			}}
	})
	h.commit()
	list := h.find("list")
	ln := list.list
	mounted := func() (n int, first, last int) {
		first = -1
		for i := range ln.byIndex {
			n++
			if first < 0 || i < first {
				first = i
			}
			last = max(last, i)
		}
		return
	}
	n, first, last := mounted()
	if first != 0 || n > 40 || n < 10 {
		t.Fatalf("mounted %d rows %d..%d, want a window from 0", n, first, last)
	}
	// Real sizes replaced the estimate.
	if got := ln.st.rows.sum(10); got != 300 {
		t.Errorf("first ten rows = %v points, want 300 measured", got)
	}
	measured := 0
	for _, k := range ln.st.sizes {
		if !isNaN(k) {
			measured++
		}
	}
	if got, want := list.scroll.content.Height, Points(30*measured+50*(10000-measured)); measured < 10 || got != want {
		t.Errorf("content = %v with %d rows measured, want measured rows plus estimates (%v)", got, measured, want)
	}
	cells := len(h.tree.nodes)
	h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: list.id, Point: Point{Y: 3000}})
	h.commit()
	_, first, last = mounted()
	// Row 65 or so sits at 3000; the window starts a viewport above it.
	if first > 66 || last < 70 {
		t.Errorf("after scrolling to 3000, rows %d..%d are mounted", first, last)
	}
	// The window now holds ~30 measured rows instead of ~20 estimated
	// ones: 10 more cells of 2 nodes. Rebuilding would add ~60.
	if grew := len(h.tree.nodes) - cells; grew > 24 {
		t.Errorf("scrolling created %d nodes, want cells reused", grew)
	}
	row := ln.byIndex[first+1]
	if row == nil || row.node.children[0].text.content != "row "+strconv.Itoa(first+1) {
		t.Errorf("a reused cell shows the wrong row")
	}
	count.Set(20)
	h.commit()
	// The viewport binds at once, its overscan on the next frames.
	if n, _, _ := mounted(); n < 10 {
		t.Errorf("after shrinking to 20 rows: %d mounted, want the viewport's 10", n)
	}
	h.paced()
	if n, _, last := mounted(); last != 19 || n != 20 {
		t.Errorf("after shrinking to 20 rows: %d mounted, last %d", n, last)
	}
	if ends != 1 {
		t.Errorf("OnLoadMore ran %d times, want once", ends)
	}
}

func TestFenwick(t *testing.T) {
	f := newFenwick([]Points{10, 20, 30, 40})
	if f.sum(3) != 60 || f.find(0) != 0 || f.find(29) != 1 || f.find(30) != 2 || f.find(1000) != 4 {
		t.Fatalf("sum %v, find %d %d %d %d", f.sum(3), f.find(0), f.find(29), f.find(30), f.find(1000))
	}
	f.set(1, 5)
	if f.sum(2) != 15 || f.find(14) != 1 {
		t.Fatal("set did not update the sums")
	}
}

func TestAnimateStepsOnTheClock(t *testing.T) {
	var x *Signal[float64]
	var steps []float64
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		x = NewSignal(cx, 0.0)
		cx.Animate(100*time.Millisecond, Linear, func(p float64) { x.Set(p); steps = append(steps, p) })
		return View{StyleFunc: func() Style {
			return Style{Transform: Transform{TranslateX: Points(x.Get() * 100)}, Transition: Transition{}}
		}, TestID: "box"}
	})
	for range 10 {
		h.advanceFrame()
	}
	if last := steps[len(steps)-1]; last != 1 || len(steps) < 6 {
		t.Fatalf("steps = %v, want frames ending at 1", steps)
	}
	b := h.commit()
	for _, it := range b.Items {
		if it.Kind == driver.ItemViewStyle && it.ID == h.find("box").id && it.ViewStyle.Transform.TranslateX != 100 {
			t.Errorf("transform = %+v", it.ViewStyle.Transform)
		}
	}
	if got := EaseInOut.At(0.5); math.Abs(got-0.5) > 1e-6 {
		t.Errorf("ease-in-out at half = %v", got)
	}
}

func TestSpansStyleRangesAndLink(t *testing.T) {
	var name *Signal[string]
	pressed := 0
	h := newHost(t, Size{Width: 300, Height: 100}, func(cx *Scope) Node {
		name = NewSignal(cx, "Ada")
		return Text{Style: Style{FontSize: 10}, TestID: "text", Spans: []Span{
			{Content: "Hi "},
			{ContentFunc: name.Get, Style: Style{FontWeight: FontWeightBold}},
			{Content: ", see ", Style: Style{}},
			{Content: "docs", Style: Style{Color: RGB(0x0969da)}, OnPress: func(PressEvent) { pressed++ }},
		}}
	})
	h.commit()
	n := h.find("text")
	at := n.text.text
	if at.Text != "Hi Ada, see docs" || len(at.Spans) != 4 {
		t.Fatalf("text = %q with %d spans", at.Text, len(at.Spans))
	}
	if sp := at.Spans[1]; sp.Start != 3 || sp.End != 6 || sp.Style.Font.Weight != FontWeightBold || sp.Style.Font.Size != 10 {
		t.Errorf("bold span = %+v", sp)
	}
	if !at.Spans[3].Link || !n.events().Has(driver.EventPress) {
		t.Error("the link span is not reported pressable")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: 1})
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: 13})
	if pressed != 1 {
		t.Errorf("pressed = %d, want only the press on the link", pressed)
	}
	name.Set("Grace")
	h.commit()
	if n.text.text.Text != "Hi Grace, see docs" || n.text.text.Spans[3].Start != 14 {
		t.Errorf("after the change: %q %+v", n.text.text.Text, n.text.text.Spans[3])
	}
}

// SpansFunc's spans take their presses as Spans' do, the latest ones as the spans change.
func TestSpansFuncLinks(t *testing.T) {
	var split *Signal[bool]
	var pressed []string
	h := newHost(t, Size{Width: 300, Height: 100}, func(cx *Scope) Node {
		split = NewSignal(cx, false)
		return Text{TestID: "text", SpansFunc: func() []Span {
			link := func(name string) func(PressEvent) { return func(PressEvent) { pressed = append(pressed, name) } }
			if split.Get() {
				return []Span{{Content: "see "}, {Content: "do", OnPress: link("do")}, {Content: "cs", Style: Style{Color: RGB(0xff0000)}, OnPress: link("cs")}}
			}
			return []Span{{Content: "see "}, {Content: "docs", OnPress: link("docs")}}
		}}
	})
	h.commit()
	n := h.find("text")
	if !n.text.text.Spans[1].Link || !n.events().Has(driver.EventPress) {
		t.Fatal("the link span is not reported pressable")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: 1})
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: 5})
	split.Set(true)
	h.commit()
	if sp := n.text.text.Spans; len(sp) != 3 || !sp[2].Link {
		t.Fatalf("split spans %+v", sp)
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: 7})
	if strings.Join(pressed, " ") != "docs cs" {
		t.Errorf("pressed %q, want docs then cs", pressed)
	}
}

func TestTextPressOutsideItsLinks(t *testing.T) {
	var link, text int
	h := newHost(t, Size{Width: 300, Height: 100}, func(cx *Scope) Node {
		return Text{TestID: "text", OnPress: func(PressEvent) { text++ }, Spans: []Span{
			{Content: "Read "},
			{Content: "docs", OnPress: func(PressEvent) { link++ }},
		}}
	})
	h.commit()
	n := h.find("text")
	if !n.text.text.Spans[1].Link {
		t.Fatal("text press lost the span link")
	}
	if !driver.PressesAt(n.text.text.Spans, 1) {
		t.Fatal("plain text beside a link did not accept its own press")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: 1})
	h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: 6})
	if link != 1 || text != 1 {
		t.Errorf("link pressed %d times and text %d, want once each", link, text)
	}
}

func TestTextPressAfterEmojiSplit(t *testing.T) {
	var got string
	h := newHost(t, Size{Width: 300, Height: 100}, func(cx *Scope) Node {
		return Text{TestID: "text", OnPress: func(PressEvent) { got = "text" }, SpansFunc: func() []Span {
			return []Span{
				{Content: "A😀B", Style: Style{FontStyle: FontStyleItalic}},
				{Content: "docs", OnPress: func(PressEvent) { got = "link" }},
				{Content: "hidden", Style: Style{Visibility: VisibilityHidden}, OnPress: func(PressEvent) { got = "hidden" }},
			}
		}}
	})
	h.commit()
	n := h.find("text")
	for _, tc := range []struct {
		index int
		want  string
	}{{1, "text"}, {len("A😀B"), "link"}, {len("A😀Bdocs"), "text"}} {
		got = ""
		h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: n.id, Index: tc.index})
		if got != tc.want {
			t.Errorf("press at byte %d reached %q, want %q", tc.index, got, tc.want)
		}
	}
}

func TestTextSpanLongPress(t *testing.T) {
	var link, text int
	h := newHost(t, Size{Width: 300, Height: 100}, func(cx *Scope) Node {
		return Text{TestID: "text", OnLongPress: func(PressEvent) { text++ }, Spans: []Span{
			{Content: "Read "},
			{Content: "docs", OnLongPress: func(PressEvent) { link++ }},
		}}
	})
	h.commit()
	n := h.find("text")
	if !n.events().Has(driver.EventLongPress) {
		t.Fatal("text with span OnLongPress did not request EventLongPress")
	}
	h.tree.Dispatch(driver.Event{Kind: driver.EventLongPress, ID: n.id, Index: 6})  // inside "docs"
	h.tree.Dispatch(driver.Event{Kind: driver.EventLongPress, ID: n.id, Index: 1})  // inside "Read "
	h.tree.Dispatch(driver.Event{Kind: driver.EventLongPress, ID: n.id, Index: -1}) // miss / touchless
	if link != 1 || text != 2 {
		t.Errorf("span long pressed %d times and text %d, want 1 and 2", link, text)
	}

	// SpansFunc adding OnLongPress later updates ItemEvents.
	var enable *Signal[bool]
	var dynamic int
	h2 := newHost(t, Size{Width: 300, Height: 100}, func(cx *Scope) Node {
		enable = NewSignal(cx, false)
		return Text{TestID: "dyn", SpansFunc: func() []Span {
			sp := Span{Content: "hold"}
			if enable.Get() {
				sp.OnLongPress = func(PressEvent) { dynamic++ }
			}
			return []Span{{Content: "say "}, sp}
		}}
	})
	h2.commit()
	n2 := h2.find("dyn")
	if n2.events().Has(driver.EventLongPress) {
		t.Fatal("text requested EventLongPress before any span handled it")
	}
	enable.Set(true)
	b := h2.commit()
	var sent bool
	for _, it := range b.Items {
		if it.Kind == driver.ItemEvents && it.ID == n2.id && it.Events.Has(driver.EventLongPress) {
			sent = true
		}
	}
	if !sent {
		t.Fatal("SpansFunc enabling OnLongPress did not emit ItemEvents with EventLongPress")
	}
	h2.tree.Dispatch(driver.Event{Kind: driver.EventLongPress, ID: n2.id, Index: 5})
	if dynamic != 1 {
		t.Errorf("dynamic span long pressed %d times, want 1", dynamic)
	}
}

func TestCanvasDrawsAtItsSizeAndOnChange(t *testing.T) {
	var level *Signal[float32]
	draws := 0
	h := newHost(t, Size{Width: 200, Height: 100}, func(cx *Scope) Node {
		level = NewSignal(cx, float32(0.5))
		return Canvas{Style: Style{Height: Pt(40)}, TestID: "meter", Draw: func(d *Drawing, size Size) {
			draws++
			d.SetFillColor(RGB(0x1f883d)).FillRect(0, 0, float32(size.Width)*level.Get(), float32(size.Height))
		}}
	})
	drawing := func(b *driver.MountBatch) *Drawing {
		for _, it := range b.Items {
			if it.Kind == driver.ItemCanvas {
				return it.Drawing
			}
		}
		return nil
	}
	d := drawing(h.commit())
	if d == nil || draws != 1 {
		t.Fatalf("first commit drew %d times, drawing %v", draws, d)
	}
	rect := func(d *Drawing) DrawOp {
		for _, op := range d.Ops {
			if op.Kind == DrawRect {
				return op
			}
		}
		return DrawOp{}
	}
	if r := rect(d); r.W != 100 || r.H != 40 {
		t.Fatalf("rect = %+v, want half of 200 by 40", r)
	}
	level.Set(1)
	if d := drawing(h.commit()); d == nil || rect(d).W != 200 {
		t.Fatal("a change did not redraw")
	}
}

func TestAnEmptyFirstDrawingSendsNothing(t *testing.T) {
	var on *Signal[bool]
	h := newHost(t, Size{Width: 200, Height: 100}, func(cx *Scope) Node {
		on = NewSignal(cx, false)
		return Canvas{Style: Style{Height: Pt(40)}, Draw: func(d *Drawing, size Size) {
			if on.Get() {
				d.FillRect(0, 0, 10, 10)
			}
		}}
	})
	count := func(b *driver.MountBatch) (n int) {
		for _, it := range b.Items {
			if it.Kind == driver.ItemCanvas {
				n++
			}
		}
		return n
	}
	if n := count(h.commit()); n != 0 {
		t.Fatalf("an empty first drawing sent %d canvas items", n)
	}
	on.Set(true)
	if n := count(h.commit()); n != 1 {
		t.Fatalf("the first real drawing sent %d canvas items", n)
	}
	on.Set(false)
	if n := count(h.commit()); n != 1 {
		t.Fatal("an empty drawing after one that drew should clear the canvas")
	}
}

func TestDrawingsPaintWithTheirViewsStyle(t *testing.T) {
	var fill *Signal[Paint]
	draws := 0
	h := newHost(t, Size{Width: 200, Height: 100}, func(cx *Scope) Node {
		fill = NewSignal(cx, PaintColor(RGB(0x0000ff)))
		return View{
			StyleFunc: func() Style {
				return Style{Color: RGB(0xff0000), Fill: fill.Get(), StrokeWidth: 3, StrokeDash: []Points{4}}
			},
			Children: []Node{Canvas{Style: Style{Height: Pt(40)}, Draw: func(d *Drawing, size Size) {
				draws++
				d.FillFromView(PaintNone).StrokeFromView(PaintCurrentColor).LineWidthFromView().LineDashFromView()
				d.FillRect(0, 0, 10, 10)
			}}},
		}
	})
	sent := func(b *driver.MountBatch) *Drawing {
		for _, it := range b.Items {
			if it.Kind == driver.ItemCanvas {
				return it.Drawing
			}
		}
		return nil
	}
	d := sent(h.commit())
	if d == nil {
		t.Fatal("no drawing sent")
	}
	if fill, stroke := d.Ops[0].Color, d.Ops[1].Color; fill != RGB(0x0000ff) || stroke != RGB(0xff0000) {
		t.Fatalf("fill %08x, stroke %08x: want the view's blue and its text color", fill, stroke)
	}
	if w, dash := d.Ops[2].W, d.OpDash(&d.Ops[3]); w != 3 || dash == nil || len(*dash) != 2 || (*dash)[1] != 4 {
		t.Fatalf("width %v, dash %v: want 3 and 4 4", w, dash)
	}
	fill.Set(Paint{})
	d = sent(h.commit())
	if d == nil || draws != 1 {
		t.Fatalf("a paint change sent %v after %d draws: want the drawing again, not drawn again", d, draws)
	}
	if d.Ops[0].Color != 0 {
		t.Fatalf("an unset fill painted %08x, want the initial none", d.Ops[0].Color)
	}
}

func TestCanvasFillsShapesWithItsBackground(t *testing.T) {
	var bg *Signal[Color]
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		bg = NewSignal(cx, RGB(0x00ff00))
		return Canvas{
			Style:     Style{Height: Pt(40), Gradients: []Gradient{{Angle: 180, Stops: []ColorStop{{Color: RGB(0xff0000)}, {Color: RGB(0x0000ff)}}}}},
			StyleFunc: func() Style { return Style{Background: bg.Get()} },
			Draw: func(d *Drawing, size Size) {
				d.BeginPath().Rect(0, 0, 10, 10)
				d.FillBackgroundFromView(Bounds{Origin: Point{X: 10, Y: 20}, Size: Size{Width: 40, Height: 20}})
			},
		}
	})
	b := h.commit()
	var d *Drawing
	for _, it := range b.Items {
		if it.Kind == driver.ItemCanvas {
			d = it.Drawing
		}
	}
	if d == nil {
		t.Fatal("no drawing sent")
	}
	for _, vs := range viewStyles(b) {
		if vs.Background != 0 || !vs.Effects.Empty() {
			t.Fatalf("the view draws its background %08x %v, want it only inside the drawing's shapes", vs.Background, vs.Effects)
		}
	}
	var fills []string
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case driver.DrawFillGradient:
			g := d.OpGradient(op)
			fills = append(fills, fmt.Sprintf("gradient %v,%v-%v,%v", g.X1, g.Y1, g.X2, g.Y2))
		case driver.DrawFill:
			fills = append(fills, "fill")
		case driver.DrawFillColor:
			fills = append(fills, fmt.Sprintf("%08x", uint32(op.Color)))
		}
	}
	want := "00000000 00ff00ff fill ff0000ff gradient 30,20-30,40 fill"
	if got := strings.Join(fills, " "); got != want {
		t.Fatalf("fills %q, want the color then the gradient over the area: %q", got, want)
	}
	bg.Set(0)
	b = h.commit()
	for _, it := range b.Items {
		if it.Kind == driver.ItemCanvas {
			d = it.Drawing
		}
	}
	for _, op := range d.Ops {
		if op.Kind == driver.DrawFillColor && op.Color == RGB(0x00ff00) {
			t.Fatal("a cleared background still fills")
		}
	}
}

func TestKeyBindingsFollowOwners(t *testing.T) {
	var log []string
	var open *Signal[bool]
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		open = NewSignal(cx, true)
		cx.OnKey("Cmd+S", func() { log = append(log, "save") })
		return Show{When: open.Get, Then: func(cx *Scope) Node {
			cx.OnKey("shift+mod+s", func() { log = append(log, "save as") })
			return View{}
		}}
	})
	b := h.commit()
	var keys []driver.KeyBinding
	for _, it := range b.Items {
		if it.Kind == driver.ItemKeymap {
			keys = it.Keys()
		}
	}
	if !slices.Equal(withoutIDs(keys), []driver.KeyBinding{{Key: "meta+s", InText: true}, {Key: "mod+shift+s", InText: true}}) || keys[0].ID == 0 || keys[1].ID == 0 || keys[0].ID == keys[1].ID {
		t.Fatalf("keymap = %+v", keys)
	}
	h.pressKey("mod+shift+s", 0)
	open.Set(false)
	h.commit()
	h.pressKey("mod+shift+s", 0)
	h.pressKey("meta+s", 0)
	if want := []string{"save as", "save"}; !slices.Equal(log, want) {
		t.Fatalf("log = %q, want %q", log, want)
	}
}

// A confined owner's key bindings and back handlers fire only while the focus is on a view it owns, what it shows in a host's tree; else a press goes on to the host's, and the keymap leaves them out.
func TestConfinedKeysAndBacksFollowTheFocus(t *testing.T) {
	var log []string
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		cx.OnKey("mod+s", func() { log = append(log, "host save") })
		cx.OnBackPress(func() bool { log = append(log, "host back"); return true })
		inner := cx.Child()
		var shown Node
		inner.Run(func() {
			inner.Confine()
			inner.OnKeyWith("mod+s", KeyOptions{When: KeyAlways}, func() { log = append(log, "plugin save") })
			inner.OnKeyWith("a", KeyOptions{When: KeyAlways}, func() { log = append(log, "plugin a") })
			inner.OnBackPress(func() bool { log = append(log, "plugin back"); return true })
			shown = NewElement(inner, Input{TestID: "plugin-field"})
		})
		return View{Children: []Node{Input{TestID: "host-field"}, shown}}
	})
	keymap := func() []driver.KeyBinding {
		for _, it := range h.commit().Items {
			if it.Kind == driver.ItemKeymap {
				return it.Keys()
			}
		}
		return nil
	}
	press := func(want ...string) {
		t.Helper()
		log = nil
		h.pressKey("mod+s", 0)
		h.pressKey("a", 0)
		h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
		if !slices.Equal(log, want) {
			t.Errorf("log = %q, want %q", log, want)
		}
	}
	focus := func(id string) {
		h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find(id).id})
	}
	hostOnly := []driver.KeyBinding{{Key: "mod+s", InText: true}}
	if got := withoutIDs(keymap()); !slices.Equal(got, hostOnly) {
		t.Errorf("with no focus, keymap = %+v", got)
	}
	press("host save", "host back")
	focus("host-field")
	if got := withoutIDs(keymap()); !slices.Equal(got, hostOnly) {
		t.Errorf("focused outside, keymap = %+v", got)
	}
	press("host save", "host back")
	focus("plugin-field")
	if got, want := withoutIDs(keymap()), []driver.KeyBinding{{Key: "mod+s", InText: true}, {Key: "mod+s", InText: true}, {Key: "a", InText: true}}; !slices.Equal(got, want) {
		t.Errorf("focused inside, keymap = %+v, want %+v", got, want)
	}
	press("plugin save", "plugin a", "plugin back")
	focus("host-field")
	if got := withoutIDs(keymap()); !slices.Equal(got, hostOnly) {
		t.Errorf("focused outside again, keymap = %+v", got)
	}
	press("host save", "host back")
}

// A confined owner's views take the focus on their own, by a Ref's Focus or SetAccessibilityFocus, AutoFocus or DismissKeyboard, only while it is already in them or until the commit after the user's input landed on one of them; an owner not confined always may.
func TestConfinedFocusFollowsTheUser(t *testing.T) {
	for _, confined := range []bool{true, false} {
		var field, other Ref
		var open *Signal[bool]
		var plugin, hostScope *Scope
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			hostScope = cx
			shown := Dynamic(func(cx *Scope) Node {
				plugin = cx
				if confined {
					cx.Confine()
				}
				open = NewSignal(cx, false)
				return View{Children: []Node{
					Input{TestID: "plugin-field", Ref: &field},
					Input{TestID: "plugin-other", Ref: &other},
					View{TestID: "plugin-button", OnPress: func(PressEvent) { open.Set(true) }, Style: Style{Height: Pt(20)}},
					View{TestID: "plugin-touch", OnTouch: func(TouchEvent) {}, Style: Style{Height: Pt(20)}},
					Show{When: open.Get, Then: func(*Scope) Node { return Input{TestID: "plugin-dialog", AutoFocus: true} }},
				}}
			})
			return View{Children: []Node{Input{TestID: "host-field"}, View{TestID: "host-button", OnPress: func(PressEvent) {}}, shown}}
		})
		h.commit()
		// focusedIn is the view b's focus requests focus, reported back as a platform does; 0 for none. The screen reader's focus moves the keyboard's on the web and desktops.
		focusedIn := func(b *driver.MountBatch) NodeID {
			var id NodeID
			if b == nil {
				return 0
			}
			for _, it := range b.Items {
				switch it.Kind {
				case driver.ItemFocus, driver.ItemAccessibilityFocus:
					id = it.ID
					h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: it.ID})
				case driver.ItemDismissKeyboard:
					id = h.tree.view.id
				}
			}
			return id
		}
		focused := func() NodeID { return focusedIn(h.commit()) }
		focus := func(id string) {
			h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find(id).id})
			h.commit()
		}
		name := map[bool]string{true: "confined", false: "not confined"}[confined]
		want := func(what string, got NodeID, allowed bool, id NodeID) {
			t.Helper()
			if allowed && got != id || !allowed && got != 0 {
				t.Errorf("%s, %s: focused %d, want %d", name, what, got, map[bool]NodeID{true: id}[allowed])
			}
		}

		focus("host-field")
		field.Focus()
		want("Focus while the host has the focus", focused(), !confined, h.find("plugin-field").id)
		focus("host-field")
		plugin.DismissKeyboard()
		want("DismissKeyboard while the host has the focus", focused(), !confined, h.tree.view.id)
		focus("host-field")
		field.SetAccessibilityFocus()
		want("SetAccessibilityFocus while the host has the focus", focused(), !confined, h.find("plugin-field").id)
		focus("host-field")
		// The user's press on the host's view lets the host's views move the focus, not the confined owner's.
		h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: h.find("host-button").id})
		field.Focus()
		want("Focus after a press on the host", focused(), !confined, h.find("plugin-field").id)

		// A press on its button shows a field with AutoFocus, which takes the focus, as macOS and Android press without focusing.
		focus("host-field")
		h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: h.find("plugin-button").id})
		want("AutoFocus after a press on it", focused(), true, h.find("plugin-dialog").id)
		// The press lasted until its commit.
		focus("host-field")
		field.Focus()
		want("Focus a commit after its press", focused(), !confined, h.find("plugin-field").id)

		// A finger lifting off its view is the user's input too, as an editor's tap focuses on its release.
		focus("host-field")
		at := h.tree.surfaceBounds(h.find("plugin-touch")).Origin
		at.X, at.Y = at.X+1, at.Y+1
		h.tree.Dispatch(finger(GestureBegan, at, 0))
		h.commit()
		h.tree.Dispatch(finger(GestureEnded, at, 50))
		field.Focus()
		want("Focus at a touch on it", focused(), true, h.find("plugin-field").id)

		// With the focus in it, it moves the focus as it likes.
		focus("plugin-field")
		other.Focus()
		want("Focus while it has the focus", focused(), true, h.find("plugin-other").id)

		// A context menu it showed on a press closing as the host's replaces it is not the user's input; the user closing it is.
		h.tree.SetEnvironment(Environment{OS: OSMacOS, Idiom: IdiomDesktop})
		focus("host-field")
		menuOnPress := func() *driver.MountItem {
			h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: h.find("plugin-button").id})
			plugin.PopupMenu([]MenuItem{{Label: "A"}}, Point{}, func() { field.Focus() })
			return command(h.commit(), driver.ItemPopupMenu)
		}
		menuOnPress()
		hostScope.PopupMenu([]MenuItem{{Label: "B"}}, Point{}, nil)
		want("Focus as a menu replaces the one it showed", focused(), !confined, h.find("plugin-field").id)
		focus("host-field")
		menu := menuOnPress()
		h.tree.Dispatch(driver.Event{Kind: driver.EventMenuClosed, Count: menu.Count})
		want("Focus as the user closes the menu it showed", focused(), true, h.find("plugin-field").id)
	}
}

// A confined owner's views draw and take presses only within its frame, the view around them it does not own, which clips them; its overlays and fixed views are hosted, sized and placed there. An owner not confined reaches past it, as any view does.
func TestConfinedViewsStayInTheirFrame(t *testing.T) {
	for _, confined := range []bool{true, false} {
		name := map[bool]string{true: "confined", false: "not confined"}[confined]
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			shown := Dynamic(func(cx *Scope) Node {
				if confined {
					cx.Confine()
				}
				return Group{
					// Drawn over the host's button above its frame.
					View{TestID: "plugin-cover", OnPress: func(PressEvent) {},
						Style: Style{Position: Absolute, Top: Pt(-40), Left: Pt(0), Width: Pt(100), Height: Pt(100)}},
					Overlay{TestID: "plugin-overlay", PointerEvents: PointerEventsNone, Style: Style{Width: Pct(100), Height: Pct(100)}},
					View{TestID: "plugin-fixed", Style: Style{Position: Fixed, Bottom: Pt(0), Width: Pt(10), Height: Pt(10)}},
				}
			})
			return View{Children: []Node{
				View{TestID: "host-button", OnPress: func(PressEvent) {}, Style: Style{Height: Pt(40)}},
				View{TestID: "frame", Style: Style{Height: Pt(60)}, Children: []Node{shown}},
			}}
		})
		b := h.commit()
		frame, overlay, fixed := h.find("frame"), h.find("plugin-overlay"), h.find("plugin-fixed")
		clipped, area := false, false
		parents := map[NodeID]NodeID{}
		for _, it := range b.Items {
			switch {
			case it.Kind == driver.ItemViewStyle && it.ID == frame.id:
				clipped = it.ViewStyle.Clip
			case it.Kind == driver.ItemOverflow && it.ID == frame.id:
				area = it.Frame.Size.Width > 0
			case it.Kind == driver.ItemInsert:
				parents[it.ID] = it.Parent
			}
		}
		if clipped != confined || area == confined {
			t.Errorf("%s: the frame clips %v with an overflow area %v", name, clipped, area)
		}
		want, wantSize, wantY := h.tree.view, Size{Width: 100, Height: 200}, Points(190)
		if confined {
			want, wantSize, wantY = frame, Size{Width: 100, Height: 60}, 50
		}
		if parents[overlay.id] != want.id || overlay.hoist.host != want || overlay.frame.Size != wantSize {
			t.Errorf("%s: the overlay is in %d at %+v, want in %d at %+v", name, parents[overlay.id], overlay.frame.Size, want.id, wantSize)
		}
		if parents[fixed.id] != want.id || fixed.frame.Origin.Y != wantY {
			t.Errorf("%s: the fixed view is in %d at y %v, want in %d at %v", name, parents[fixed.id], fixed.frame.Origin.Y, want.id, wantY)
		}
		// A press over the host's button reaches the button, not the view drawn over it from the frame.
		got, wantHit := h.tree.HitTest(Point{X: 50, Y: 20}), h.find("plugin-cover").id
		if confined {
			wantHit = h.find("host-button").id
		}
		if got != wantHit {
			t.Errorf("%s: a press over the host's button hit %d, want %d", name, got, wantHit)
		}
		if got := h.tree.HitTest(Point{X: 50, Y: 70}); got != h.find("plugin-cover").id {
			t.Errorf("%s: a press in the frame hit %d", name, got)
		}
	}
}

// What a frame cannot clip, a confined owner's modal, alert, context menu and dictionary panel, it shows only while the focus is in its views or as the user's input on them is handled; a modal so shown stays and hears back wherever the focus is, and back takes it away whether or not its owner removes it. An owner not confined shows them whenever it likes, and keeps its modal while it likes.
func TestConfinedPresentationsWaitForTheUser(t *testing.T) {
	for _, confined := range []bool{true, false} {
		name := map[bool]string{true: "confined", false: "not confined"}[confined]
		var open *Signal[bool]
		var plugin *Scope
		var closes []string
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			shown := Dynamic(func(cx *Scope) Node {
				plugin = cx
				if confined {
					cx.Confine()
				}
				open = NewSignal(cx, false)
				return View{Children: []Node{
					View{TestID: "plugin-button", OnPress: func(PressEvent) { open.Set(true) }, Style: Style{Height: Pt(20)}},
					Show{When: open.Get, Then: func(*Scope) Node {
						return Modal{TestID: "plugin-modal", OnRequestClose: func(reason string) { closes = append(closes, reason) }}
					}},
				}}
			})
			return View{Children: []Node{Input{TestID: "host-field"}, View{TestID: "frame", Children: []Node{shown}}}}
		})
		h.tree.SetEnvironment(Environment{OS: OSMacOS, Idiom: IdiomDesktop, CanLookUp: true})
		h.commit()
		h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find("host-field").id})
		modalShown := func() bool {
			for _, n := range h.tree.nodes {
				if n != nil && !n.deleted && n.props.TestID == "plugin-modal" {
					return true
				}
			}
			return false
		}
		alerted, closed := -2, false
		open.Set(true)
		plugin.ShowAlert(AlertConfig{Title: "A"}, func(i int) { alerted = i })
		plugin.PopupMenu([]MenuItem{{Label: "A"}}, Point{}, func() { closed = true })
		lookedUp := plugin.LookUp("word", nil, Bounds{})
		b := h.commit()
		if modalShown() == confined || (command(b, driver.ItemAlert) != nil) == confined || (command(b, driver.ItemPopupMenu) != nil) == confined {
			t.Errorf("%s, on its own: modal %v, alert %v, menu %v", name, modalShown(), command(b, driver.ItemAlert) != nil, command(b, driver.ItemPopupMenu) != nil)
		}
		if lookedUp == confined || (command(b, driver.ItemLookUp) != nil) == confined {
			t.Errorf("%s, on its own: LookUp answered %v and sent %v", name, lookedUp, command(b, driver.ItemLookUp) != nil)
		}
		if confined && (alerted != -1 || !closed) {
			t.Errorf("%s, on its own: the alert answered %d and the menu closed %v, want -1 and true", name, alerted, closed)
		}

		open.Set(false)
		h.commit()
		h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: h.find("plugin-button").id})
		plugin.ShowAlert(AlertConfig{Title: "A"}, nil)
		plugin.PopupMenu([]MenuItem{{Label: "A"}}, Point{}, nil)
		lookedUp = plugin.LookUp("word", nil, Bounds{})
		b = h.commit()
		if !modalShown() || command(b, driver.ItemAlert) == nil || command(b, driver.ItemPopupMenu) == nil || !lookedUp || command(b, driver.ItemLookUp) == nil {
			t.Errorf("%s, on a press: modal %v, alert %v, menu %v, look up %v", name, modalShown(), command(b, driver.ItemAlert) != nil, command(b, driver.ItemPopupMenu) != nil, command(b, driver.ItemLookUp) != nil)
		}
		// Shown, it stays, and back asks it to close with the focus outside its owner; a confined owner's goes even though its owner keeps it.
		modal := h.find("plugin-modal").id
		h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find("host-field").id})
		h.commit()
		h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
		deleted := slices.ContainsFunc(h.commit().Items, func(it driver.MountItem) bool { return it.Kind == driver.ItemDelete && it.ID == modal })
		if modalShown() == confined || deleted != confined || !slices.Equal(closes, []string{"cancel"}) {
			t.Errorf("%s: after a back the modal is shown %v, its view deleted %v, and asked to close %q", name, modalShown(), deleted, closes)
		}
	}
}

// A confined owner's overlay hears back only while the focus is within that owner; else back goes on to the host.
func TestConfinedOverlaysHearBackWithTheFocus(t *testing.T) {
	for _, confined := range []bool{true, false} {
		name := map[bool]string{true: "confined", false: "not confined"}[confined]
		var log []string
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			cx.OnBackPress(func() bool { log = append(log, "host"); return true })
			shown := Dynamic(func(cx *Scope) Node {
				if confined {
					cx.Confine()
				}
				return View{Children: []Node{
					Input{TestID: "plugin-field"},
					Overlay{OnCancel: func() { log = append(log, "plugin overlay") }, Children: []Node{Input{TestID: "plugin-overlay-field"}}},
				}}
			})
			return View{Children: []Node{Input{TestID: "host-field"}, View{Children: []Node{shown}}}}
		})
		h.commit()
		for _, c := range []struct {
			focus string
			want  string
		}{{"host-field", map[bool]string{true: "host", false: "plugin overlay"}[confined]}, {"plugin-field", "plugin overlay"}, {"plugin-overlay-field", "plugin overlay"}} {
			log = nil
			h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find(c.focus).id})
			h.commit()
			h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
			if !slices.Equal(log, []string{c.want}) {
				t.Errorf("%s, focus on %s: back went to %q, want %q", name, c.focus, log, c.want)
			}
		}
	}
}

// Back pops a confined owner's stack only while the focus is within that owner, as its back handlers fire; else the host's own stack around it pops.
func TestConfinedStacksPopWithTheFocus(t *testing.T) {
	for _, confined := range []bool{true, false} {
		for _, c := range []struct{ focus, want string }{{"host-field", map[bool]string{true: "host", false: "plugin"}[confined]}, {"plugin-field", "plugin"}} {
			name := map[bool]string{true: "confined", false: "not confined"}[confined]
			var popped []string
			screen := func(who string, top Node) Node {
				return Screen{OnDismiss: func() { popped = append(popped, who) }, Children: []Node{top}}
			}
			h := newHost(t, Size{Width: 100, Height: 400}, func(cx *Scope) Node {
				shown := Dynamic(func(cx *Scope) Node {
					if confined {
						cx.Confine()
					}
					return Stack{Style: Style{FlexGrow: 1}, Children: []Node{
						Screen{Children: []Node{View{}}},
						screen("plugin", Input{TestID: "plugin-field"}),
					}}
				})
				return Stack{Style: Style{FlexGrow: 1}, Children: []Node{
					Screen{Children: []Node{View{}}},
					screen("host", View{Style: Style{FlexGrow: 1}, Children: []Node{Input{TestID: "host-field"}, shown}}),
				}}
			})
			h.commit()
			h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find(c.focus).id})
			h.commit()
			h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
			if !slices.Equal(popped, []string{c.want}) {
				t.Errorf("%s, focus on %s: back popped %q, want %q", name, c.focus, popped, c.want)
			}
		}
	}
}

// A confined owner has the screen reader speak only while the focus is in its views or as the user's input on them is handled.
func TestConfinedAnnouncementsWaitForTheUser(t *testing.T) {
	for _, confined := range []bool{true, false} {
		name := map[bool]string{true: "confined", false: "not confined"}[confined]
		var plugin *Scope
		h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
			shown := Dynamic(func(cx *Scope) Node {
				plugin = cx
				if confined {
					cx.Confine()
				}
				return View{Children: []Node{Input{TestID: "plugin-field"}, View{TestID: "plugin-button", OnPress: func(PressEvent) {}, Style: Style{Height: Pt(20)}}}}
			})
			return View{Children: []Node{Input{TestID: "host-field"}, shown}}
		})
		h.commit()
		said := func(what string, allowed bool) {
			t.Helper()
			plugin.Announce("hello")
			if got := command(h.commit(), driver.ItemAnnounce) != nil; got != allowed {
				t.Errorf("%s, %s: announced %v, want %v", name, what, got, allowed)
			}
		}
		h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find("host-field").id})
		h.commit()
		said("with the focus outside", !confined)
		h.tree.Dispatch(driver.Event{Kind: driver.EventPress, ID: h.find("plugin-button").id})
		said("on a press on its view", true)
		said("a commit after the press", !confined)
		h.tree.Dispatch(driver.Event{Kind: driver.EventFocus, ID: h.find("plugin-field").id})
		h.commit()
		said("with the focus in its view", true)
	}
}

func TestChangesInsideRegionsRelayout(t *testing.T) {
	var label *Signal[string]
	var open *Signal[bool]
	h := newHost(t, Size{Width: 300, Height: 300}, func(cx *Scope) Node {
		label = NewSignal(cx, "a")
		open = NewSignal(cx, false)
		return View{Style: Style{AlignItems: AlignStart}, Children: []Node{
			Each(func() []int { return []int{1} }, func(i int) int { return i }, func(cx *Scope, _ func() int, _ func() int) Node {
				return View{TestID: "row", Children: []Node{Text{ContentFunc: label.Get, Style: Style{FontSize: 10}}}}
			}),
			Show{When: open.Get, Then: func(cx *Scope) Node {
				return Modal{TestID: "modal", Children: []Node{Text{Content: "hi"}}}
			}},
		}}
	})
	h.commit()
	label.Set("a much longer label")
	h.commit()
	if got := h.find("row").frame.Size.Width; got < 100 {
		t.Errorf("row width = %v after its text grew", got)
	}
	open.Set(true)
	h.commit()
	if got := h.find("modal").frame.Size; got != (Size{Width: 300, Height: 300}) {
		t.Errorf("modal opened at %v, want the root's size", got)
	}
}

func TestSelectionProps(t *testing.T) {
	var color *Signal[Color]
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		color = NewSignal(cx, RGB(0x00ff00))
		return View{Selectable: true, StyleFunc: func() Style { return Style{SelectionColor: color.Get()} },
			TestID: "area", Children: []Node{
				Text{Content: "in", TestID: "in"},
				Text{Content: "out", Selectable: SelectableOff, TestID: "out"},
			}}
	})
	b := h.commit()
	props := map[NodeID]driver.ViewProps{}
	for _, it := range b.Items {
		if it.Kind == driver.ItemViewProps {
			props[it.ID] = *it.ViewProps
		}
	}
	if !props[h.find("area").id].SelectionArea {
		t.Error("the area view is not sent as an area")
	}
	if p := props[h.find("in").id]; p.SelectionColor != RGB(0x00ff00) || p.Selectable != SelectableAuto {
		t.Errorf("text props = %+v, want the inherited selection color", p)
	}
	if p := props[h.find("out").id]; p.Selectable != SelectableOff {
		t.Errorf("text props = %+v, want selectable off", p)
	}
	color.Set(RGB(0x0000ff))
	b = h.commit()
	if k := kinds(b); k[driver.ItemViewProps] != 2 || k[driver.ItemText] != 0 {
		t.Errorf("a new selection color sends %v, want the texts' props only", k)
	}
}

func TestHiddenSubtreeHidesItsViewsOverlaysAndModals(t *testing.T) {
	var shown *Signal[bool]
	var cancels int
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		shown = NewSignal(cx, true)
		return View{Children: []Node{
			View{StyleFunc: func() Style {
				if shown.Get() {
					return Style{}
				}
				return Style{Display: DisplayNone}
			}, TestID: "parent", Children: []Node{
				View{Style: Style{Width: Pt(40), Height: Pt(20)}, TestID: "child", Children: []Node{
					Text{Content: "hi", TestID: "text"},
				}},
				Overlay{Style: Style{Width: Pt(50), Height: Pt(30), Top: Pt(10)}, TestID: "overlay",
					OnCancel: func() { cancels++ }, Children: []Node{
						View{Style: Style{Width: Pt(10), Height: Pt(10)}, TestID: "in-overlay"},
					}},
				Modal{TestID: "modal", Children: []Node{
					View{Style: Style{Width: Pt(10), Height: Pt(10)}, TestID: "in-modal"},
				}},
			}},
		}}
	})
	h.commit()
	if h.find("overlay").frame.Size != (Size{Width: 50, Height: 30}) || h.find("modal").frame.Size != (Size{Width: 200, Height: 300}) {
		t.Fatal("the overlay and modal are not laid out while shown")
	}
	shown.Set(false)
	b := h.commit()
	for _, id := range []string{"parent", "child", "text", "overlay", "in-overlay", "modal", "in-modal"} {
		if f := h.find(id).frame; f != (Bounds{}) {
			t.Errorf("%s frame = %v, want empty", id, f)
		}
	}
	if box := h.find("text").text.box; box != (Bounds{}) {
		t.Errorf("text box = %v, want empty", box)
	}
	hidden := map[NodeID]bool{}
	for _, it := range b.Items {
		if it.Kind == driver.ItemViewStyle {
			hidden[it.ID] = it.ViewStyle.Hidden
		}
	}
	for _, id := range []string{"overlay", "modal"} {
		if !hidden[h.find(id).id] {
			t.Errorf("%s is not sent hidden", id)
		}
	}
	// Back passes the hidden modal and overlay by.
	h.tree.Dispatch(driver.Event{Kind: driver.EventBack})
	if cancels != 0 || !slices.ContainsFunc(h.commit().Items, func(it driver.MountItem) bool { return it.Kind == driver.ItemBackUnhandled }) {
		t.Error("back went to a hidden modal or overlay")
	}
	shown.Set(true)
	h.commit()
	if h.find("overlay").frame.Size != (Size{Width: 50, Height: 30}) || h.find("in-modal").frame.Size != (Size{Width: 10, Height: 10}) {
		t.Error("the overlay and modal do not come back")
	}
}

func TestListLoadsMoreAtEitherEnd(t *testing.T) {
	var count *Signal[int]
	ends, starts := 0, 0
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		count = NewSignal(cx, 5)
		return List{Count: count.Get, Style: Style{FlexGrow: 1}, TestID: "list",
			OnLoadMore:        func() { ends++ },
			OnLoadMoreAtStart: func() { starts++ },
			Row: func(cx *Scope, row ListRow) Node {
				return View{Style: Style{Height: Pt(30)}}
			}}
	})
	h.commit()
	if ends != 1 || starts != 0 {
		t.Fatalf("a short first page: %d loads at the end and %d at the start, want one at the end only", ends, starts)
	}
	list := h.find("list")
	scroll := func(y Points) {
		h.tree.Dispatch(driver.Event{Kind: driver.EventScroll, ID: list.id, Point: Point{Y: y}})
		h.commit()
	}
	count.Set(200)
	h.commit()
	scroll(3000)
	if ends != 1 {
		t.Errorf("loaded %d times at the end, want once per count", ends)
	}
	scroll(200)
	scroll(150)
	if starts != 1 {
		t.Errorf("loaded %d times at the start, want once per approach", starts)
	}
	count.Set(220)
	h.commit()
	if starts != 2 {
		t.Errorf("a count change near the start loaded %d times, want again", starts)
	}
	scroll(1500)
	scroll(0)
	if starts != 3 {
		t.Errorf("a second approach loaded %d times in all, want 3", starts)
	}
	scroll(1e6)
	if ends != 2 {
		t.Errorf("reaching the end of 220 rows loaded %d times in all, want 2", ends)
	}
}

// TestNewViewsSendOnlyWhatDiffers sends a new view's style, props and
// events only when they differ from a new native view's, as NSH does:
// they were a sixth of the items opening the gallery's DataTable.
func TestNewViewsSendOnlyWhatDiffers(t *testing.T) {
	h := newHost(t, Size{Width: 100, Height: 100}, func(cx *Scope) Node {
		return View{Children: []Node{
			View{},
			View{Style: Style{Background: RGB(0xff0000)}, TestID: "styled"},
			View{OnPress: func(PressEvent) {}},
		}}
	})
	b := h.commit()
	if k := kinds(b); k[driver.ItemCreate] < 4 || k[driver.ItemViewStyle] != 1 || k[driver.ItemViewProps] != 1 || k[driver.ItemEvents] != 1 {
		t.Fatalf("kinds = %v, want one style, props and events", k)
	}
}

// TestAfterEachRowFollowsRows builds what AfterEachRow adds after each row from the row, moves and disposes it with the row, chains a second AfterEachRow after the first, and leaves the Each it copied and other nodes as they were.
func TestAfterEachRowFollowsRows(t *testing.T) {
	var items *Signal[[]string]
	if n, ok := AfterEachRow(View{}, func(*Scope, Node) Node { return nil }); ok || n == nil {
		t.Errorf("AfterEachRow took a view as an Each")
	}
	h := newHost(t, Size{Width: 100, Height: 200}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b"}, nil)
		plain := Each(items.Get, func(s string) string { return s }, func(cx *Scope, item func() string, _ func() int) Node {
			return View{TestID: item()}
		})
		after := func(suffix string) func(cx *Scope, row Node) Node {
			return func(cx *Scope, row Node) Node { return View{TestID: row.(View).TestID + suffix} }
		}
		once, _ := AfterEachRow(plain, after("-1"))
		twice, _ := AfterEachRow(once, after("-2"))
		return View{Children: []Node{
			View{TestID: "plain", Children: []Node{plain}},
			View{TestID: "once", Children: []Node{once}},
			View{TestID: "twice", Children: []Node{twice}},
		}}
	})
	ids := func(id string) string {
		var out []string
		for _, n := range h.find(id).flatChildren() {
			out = append(out, n.props.TestID)
		}
		return strings.Join(out, " ")
	}
	check := func(step, id, want string) {
		t.Helper()
		if got := ids(id); got != want {
			t.Errorf("%s: %s holds %q, want %q", step, id, got, want)
		}
	}
	h.commit()
	check("start", "plain", "a b")
	check("start", "once", "a a-1 b b-1")
	check("start", "twice", "a a-1 a-2 b b-1 b-2")
	items.Set([]string{"c", "b"})
	h.commit()
	check("replace and move", "once", "c c-1 b b-1")
	check("replace and move", "twice", "c c-1 c-2 b b-1 b-2")
}

// TestWrapRegionWrapsWhatRegionsBuild builds wrap's node in place of each branch, fallback and row the regions build, under its scope so it goes as they change, chains a second WrapRegion around the first, gives AfterEachRow the row as built, and leaves other nodes as they were.
func TestWrapRegionWrapsWhatRegionsBuild(t *testing.T) {
	wrap := func(suffix string) func(*Scope, Node) Node {
		return func(_ *Scope, built Node) Node {
			if built == nil {
				return nil
			}
			id := built
			for {
				g, ok := id.(Group)
				if !ok {
					break
				}
				id = g[0]
			}
			return Group{built, View{TestID: id.(View).TestID + suffix}}
		}
	}
	for _, n := range []Node{View{}, Group{View{}}} {
		if got, ok := WrapRegion(n, wrap("+")); ok || got == nil {
			t.Errorf("WrapRegion took %T as a region", n)
		}
	}
	var on *Signal[bool]
	var items *Signal[[]string]
	h := newHost(t, Size{Width: 100, Height: 400}, func(cx *Scope) Node {
		on = NewSignal(cx, false)
		items = NewSignalFunc(cx, []string{"a", "b"}, nil)
		view := func(id string) func(*Scope) Node { return func(*Scope) Node { return View{TestID: id} } }
		region := func(id string, n Node) Node {
			wrapped, ok := WrapRegion(n, wrap("+"))
			if !ok {
				t.Fatalf("WrapRegion did not take %s", id)
			}
			return View{TestID: id, Children: []Node{wrapped}}
		}
		rows := Each(items.Get, func(s string) string { return s }, func(_ *Scope, item func() string, _ func() int) Node {
			return View{TestID: item()}
		})
		rows, _ = AfterEachRow(rows, func(_ *Scope, row Node) Node { return View{TestID: row.(View).TestID + "-after"} })
		twice, _ := WrapRegion(Show{When: on.Get, Then: view("then")}, wrap("+"))
		twice, _ = WrapRegion(twice, wrap("*"))
		return View{Children: []Node{
			region("show", Show{When: on.Get, Then: view("then"), Else: view("else")}),
			region("dynamic", Dynamic(func(*Scope) Node {
				if on.Get() {
					return View{TestID: "dyn"}
				}
				return nil
			})),
			region("try", Catch{Try: view("try"), Fallback: func(*Scope, error, func()) Node { return View{TestID: "unused"} }}),
			region("fallback", Catch{Try: func(*Scope) Node { panic("broken") }, Fallback: func(*Scope, error, func()) Node { return View{TestID: "fb"} }}),
			region("presence", Presence{When: on.Get, Then: view("then"), Else: view("else")}),
			region("presence-of", PresenceOf[bool]{Key: on.Get, Content: func(_ *Scope, on bool) Node {
				if on {
					return View{TestID: "on"}
				}
				return View{TestID: "off"}
			}}),
			region("suspense", Suspense{Content: view("content"), Fallback: view("waiting")}),
			region("each", rows),
			View{TestID: "twice", Children: []Node{twice}},
		}}
	})
	ids := func(id string) string {
		var out []string
		for _, n := range h.find(id).flatChildren() {
			out = append(out, n.props.TestID)
		}
		return strings.Join(out, " ")
	}
	check := func(step string, want map[string]string) {
		t.Helper()
		h.commit()
		for id, w := range want {
			if got := ids(id); got != w {
				t.Errorf("%s: %s holds %q, want %q", step, id, got, w)
			}
		}
	}
	check("off", map[string]string{"show": "else else+", "dynamic": "", "try": "try try+", "fallback": "fb fb+", "presence": "else else+",
		"presence-of": "off off+", "suspense": "content content+", "each": "a a+ a-after b b+ b-after", "twice": ""})
	on.Set(true)
	items.Set([]string{"c", "a"})
	check("on", map[string]string{"show": "then then+", "dynamic": "dyn dyn+", "presence": "then then+", "presence-of": "on on+",
		"each": "c c+ c-after a a+ a-after", "twice": "then then+ then*"})
}

func TestClearTextSelectionEmitsMountItem(t *testing.T) {
	var scope *Scope
	h := newHost(t, Size{Width: 300, Height: 200}, func(cx *Scope) Node {
		scope = cx
		return Text{Content: "hello", Selectable: SelectableOn}
	})
	h.commit()
	scope.ClearTextSelection()
	b := h.commit()
	if b == nil {
		t.Fatal("ClearTextSelection produced no mount batch")
	}
	found := false
	for _, it := range b.Items {
		if it.Kind == driver.ItemClearTextSelection {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("batch items = %+v, want ItemClearTextSelection", b.Items)
	}
}
