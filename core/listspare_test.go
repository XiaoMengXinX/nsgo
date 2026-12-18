package core

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

// A list's rows read a slice by index in their bindings, as the tutorials' do: rows that go must not run with an index past the slice's end.
func TestListRowsNeverReadPastTheirItems(t *testing.T) {
	for _, n := range []int{3, 50} {
		for _, keyed := range []bool{false, true} {
			var items *Signal[[]string]
			h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
				all := make([]string, n)
				for i := range all {
					all[i] = "item " + strconv.Itoa(i)
				}
				items = NewSignalFunc(cx, all, nil)
				l := List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
					Row: func(cx *Scope, row ListRow) Node {
						return Text{Style: Style{Height: Pt(30)}, ContentFunc: func() string { return items.Get()[row.Index()] }}
					}}
				if keyed {
					l.Key = func(i int) any { return items.Get()[i] }
				}
				return l
			})
			h.commit()
			h.paced()
			// Shrink twice, so the list's own binding has run again and subscribed after the rows.
			for _, keep := range []int{n - 1, n / 2, 1, 0} {
				items.Set(items.GetUntracked()[:keep])
				h.commit()
			}
			items.Set([]string{"a", "b"})
			h.commit()
			if len(h.errs) != 0 {
				t.Fatalf("%d items, keyed %v: %v", n, keyed, h.errs[0])
			}
		}
	}
}

func TestListSpareCellsWaitUntilTheyShowARow(t *testing.T) {
	var items *Signal[[]string]
	runs := map[string]int{}
	effects := 0
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b", "c"}, nil)
		return List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, row ListRow) Node {
				cx.Effect(func() { items.Get(); effects++ })
				return Text{Style: Style{Height: Pt(30)}, ContentFunc: func() string {
					s := items.Get()[row.Index()]
					runs[s]++
					return s
				}}
			}}
	})
	h.commit()
	items.Set([]string{"a"})
	h.commit()
	before := effects
	// The spare cells of b and c run nothing as the items change.
	items.Set([]string{"x"})
	h.commit()
	if runs["x"] != 1 || effects != before+1 {
		t.Fatalf("runs = %v, effects %d after %d", runs, effects, before)
	}
	// Growing again, a spare cell shows its new row and runs once with its index.
	items.Set([]string{"x", "y", "z"})
	h.commit()
	if runs["y"] != 1 || runs["z"] != 1 {
		t.Fatalf("runs = %v", runs)
	}
}

func TestListReusedCellsRunOnceWithTheirRowAndCount(t *testing.T) {
	var items *Signal[[]string]
	type seen struct {
		item  string
		count int
	}
	var runs []seen
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b", "c"}, nil)
		return List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, row ListRow) Node {
				return Text{Style: Style{Height: Pt(30)}, ContentFunc: func() string {
					s := items.Get()[row.Index()]
					runs = append(runs, seen{s, row.Count()})
					return s
				}}
			}}
	})
	h.commit()
	items.Set([]string{"a"})
	h.commit()
	runs = nil
	// The spare cells come back for rows 1 to 3 of four: each runs once, already knowing the count.
	items.Set([]string{"a", "x", "y", "z"})
	h.commit()
	n := map[string]int{}
	for _, r := range runs {
		if r.item != "a" && r.count != 4 {
			t.Fatalf("%q ran with count %d: %v", r.item, r.count, runs)
		}
		n[r.item]++
	}
	if n["x"] != 1 || n["y"] != 1 || n["z"] != 1 {
		t.Fatalf("runs = %v", runs)
	}
}

func TestListSpareCellsMemosKeepTheirValueForReadersOutside(t *testing.T) {
	var items *Signal[[]string]
	var memos []*Memo[string]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b", "c"}, nil)
		return List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, row ListRow) Node {
				m := NewMemo(cx, func() string { return items.Get()[row.Index()] })
				memos = append(memos, m)
				return Text{Style: Style{Height: Pt(30)}, ContentFunc: m.Get}
			}}
	})
	h.commit()
	var seen []string
	h.root.Effect(func() {
		seen = seen[:0]
		for _, m := range memos {
			seen = append(seen, m.Get())
		}
	})
	items.Set([]string{"x"})
	h.commit()
	if len(h.errs) != 0 {
		t.Fatalf("an outside read of a spare cell's memo: %v", h.errs[0])
	}
	if !slices.Contains(seen, "x") || !slices.Contains(seen, "b") {
		t.Fatalf("seen = %v, want the shown row's new value and a spare cell's last", seen)
	}
	// Shown again, the cell computes its memo and its readers outside follow.
	items.Set([]string{"x", "y"})
	h.commit()
	if !slices.Contains(seen, "y") || len(h.errs) != 0 {
		t.Fatalf("seen = %v, errors %v", seen, h.errs)
	}
}

// A memo in a row that only readers outside the cell read: shown again, the cell computes it for them.
func TestListSpareCellsMemosReadOnlyOutsideFollowTheirNewRow(t *testing.T) {
	var items *Signal[[]string]
	var memos []*Memo[string]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b", "c"}, nil)
		return List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, row ListRow) Node {
				memos = append(memos, NewMemo(cx, func() string { return items.Get()[row.Index()] }))
				return Text{Style: Style{Height: Pt(30)}, Content: "row"}
			}}
	})
	h.commit()
	var seen []string
	h.root.Effect(func() {
		seen = seen[:0]
		for _, m := range memos {
			seen = append(seen, m.Get())
		}
	})
	items.Set([]string{"x"})
	h.commit()
	items.Set([]string{"x", "y", "z"})
	h.commit()
	if len(h.errs) != 0 {
		t.Fatalf("errors %v", h.errs)
	}
	if !slices.Contains(seen, "y") || !slices.Contains(seen, "z") {
		t.Fatalf("seen = %v, want the reused cells' new rows", seen)
	}
}

// Content registered outside its cell, as an item of a group around the list, reads Spare to know the cell went spare and shows a row again.
func TestListSpareCellsTellReadersOutsideThem(t *testing.T) {
	var items *Signal[[]string]
	scopes := map[string]*Scope{}
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b", "c"}, nil)
		return List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, row ListRow) Node {
				scopes[items.GetUntracked()[row.Index()]] = cx
				return Text{Style: Style{Height: Pt(30)}, ContentFunc: func() string { return items.Get()[row.Index()] }}
			}}
	})
	h.commit()
	c := scopes["c"]
	if c == nil || c.Spare() {
		t.Fatal("a cell showing a row is spare")
	}
	var seen []bool
	h.root.Effect(func() { seen = append(seen, c.Spare()) })
	items.Set([]string{"a", "b"})
	h.commit()
	if !c.Spare() || !slices.Equal(seen, []bool{false, true}) {
		t.Fatalf("spare %v, seen %v after its row left", c.Spare(), seen)
	}
	if scopes["a"].Spare() {
		t.Error("a cell still showing its row is spare")
	}
	items.Set([]string{"a", "b", "d"})
	h.commit()
	if c.Spare() || !slices.Equal(seen, []bool{false, true, false}) {
		t.Fatalf("spare %v, seen %v after it shows a row again", c.Spare(), seen)
	}
	if (&Scope{}).Spare() {
		t.Error("a scope outside any list is spare")
	}
}

// An endless animation in a spare cell stops until the cell shows a row again, without its run seeing an end.
func TestListSpareCellsSuspendEndlessAnimations(t *testing.T) {
	var items *Signal[[]string]
	runs := map[string]*AnimationRun{}
	dones := map[string]int{}
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b", "c"}, nil)
		return List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, row ListRow) Node {
				name := items.GetUntracked()[row.Index()]
				turn := NewAnimatedValue(cx, 0)
				runs[name] = cx.StartAnimation(ValueKeyframes(turn, KeyframeTiming{Duration: time.Second, Iterations: Forever}, Stops(0, 360)...),
					func(bool) { dones[name]++ })
				return View{Style: Style{Height: Pt(30)}, StyleFunc: func() Style { return Style{Animated: &AnimatedStyle{Rotate: turn}} }}
			}}
	})
	ops := func(b *driver.MountBatch, kind driver.AnimationOpKind) []uint32 {
		var ids []uint32
		for _, it := range b.Items {
			for _, op := range it.Animation() {
				if op.Kind == kind {
					ids = append(ids, op.ID)
				}
			}
		}
		slices.Sort(ids)
		return ids
	}
	h.commit()
	b, c := runs["b"], runs["c"]
	items.Set([]string{"a"})
	stopped := ops(h.commit(), driver.AnimStop)
	if want := []uint32{b.id, c.id}; !slices.Equal(stopped, want) {
		t.Fatalf("stopped runs %v, want %v", stopped, want)
	}
	// The platform answers the stops; the runs wait on.
	for _, id := range stopped {
		h.tree.Dispatch(driver.Event{Kind: driver.EventAnimation, Count: id})
	}
	h.commit()
	if len(dones) != 0 {
		t.Fatalf("suspended runs ended: %v", dones)
	}
	items.Set([]string{"a", "b"})
	started := ops(h.commit(), driver.AnimStart)
	// The cell shown again runs its animation again; the other stays stopped.
	shown, spare, spareName := b, c, "c"
	if slices.Contains(started, c.id) {
		shown, spare, spareName = c, b, "b"
	}
	if !slices.Equal(started, []uint32{shown.id}) {
		t.Fatalf("started runs %v, want [%d]", started, shown.id)
	}
	// Stopping a suspended run ends it once.
	spare.Stop()
	spare.Stop()
	h.commit()
	if dones[spareName] != 1 || len(dones) != 1 {
		t.Fatalf("dones = %v", dones)
	}
}

// A spare cell reused before the platform answers its runs' stops starts them again under new requests, which those answers do not end.
func TestListSpareCellsResumeBeforeStopsAnswer(t *testing.T) {
	var items *Signal[[]string]
	runs := map[string]*AnimationRun{}
	dones := map[string]int{}
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		items = NewSignalFunc(cx, []string{"a", "b"}, nil)
		return List{Count: func() int { return len(items.Get()) }, Style: Style{FlexGrow: 1},
			Row: func(cx *Scope, row ListRow) Node {
				name := items.GetUntracked()[row.Index()]
				turn := NewAnimatedValue(cx, 0)
				runs[name] = cx.StartAnimation(ValueKeyframes(turn, KeyframeTiming{Duration: time.Second, Iterations: Forever}, Stops(0, 360)...),
					func(bool) { dones[name]++ })
				return View{Style: Style{Height: Pt(30)}, StyleFunc: func() Style { return Style{Animated: &AnimatedStyle{Rotate: turn}} }}
			}}
	})
	stops := func(b *driver.MountBatch) []uint32 {
		var ids []uint32
		for _, it := range b.Items {
			for _, op := range it.Animation() {
				if op.Kind == driver.AnimStop {
					ids = append(ids, op.ID)
				}
			}
		}
		return ids
	}
	h.commit()
	b := runs["b"]
	stopped := b.id
	items.Set([]string{"a"})
	h.commit()
	items.Set([]string{"a", "b"})
	h.commit()
	if b.id == stopped {
		t.Fatal("the resumed run kept the request its stop answers")
	}
	// The platform answers the stop only now.
	h.tree.Dispatch(driver.Event{Kind: driver.EventAnimation, Count: stopped})
	h.commit()
	if len(dones) != 0 {
		t.Fatalf("the stop's answer ended the resumed run: %v", dones)
	}
	b.Stop()
	if got := stops(h.commit()); !slices.Equal(got, []uint32{b.id}) {
		t.Fatalf("stopping the resumed run sent stops %v, want [%d]", got, b.id)
	}
}

func commitAnimations(h *host, anim *driver.Animator) {
	for _, item := range h.commit().Items {
		if item.Kind == driver.ItemAnimation {
			anim.Apply(item.Animation())
		}
	}
}

// An interruption can reach the platform in the very batch that parks the cell.
func TestListSpareCellsInterruptLoop(t *testing.T) {
	for _, tc := range []struct {
		op     string
		before bool
	}{
		{"set", false}, {"stop", false}, {"replace", false}, {"resumed without callback", false},
		{"set", true}, {"stop", true}, {"replace", true},
	} {
		op, name := tc.op, tc.op
		if tc.before {
			name += " before parking"
		}
		t.Run(name, func(t *testing.T) {
			var count *Signal[int]
			var v *AnimatedValue
			var answers []bool
			h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
				count = NewSignal(cx, 1)
				return List{Count: count.Get, Style: Style{FlexGrow: 1}, Row: func(cx *Scope, _ ListRow) Node {
					v = NewAnimatedValue(cx, 0)
					var done func(bool)
					if op != "resumed without callback" {
						done = func(finished bool) { answers = append(answers, finished) }
					}
					cx.StartAnimation(Loop(Timing(v, 1, TimingConfig{Duration: time.Second}), 0), done)
					return View{Style: Style{Height: Pt(30)}}
				}}
			})
			anim := driver.NewAnimator(func(e driver.Event) { h.tree.Dispatch(e) })
			show := func(n int) {
				count.Set(n)
				commitAnimations(h, anim)
			}
			show(1)
			if !tc.before {
				show(0)
			}
			switch op {
			case "set":
				v.Set(0.5)
			case "stop":
				v.Stop()
			case "replace":
				h.root.StartAnimation(Timing(v, 0.5, TimingConfig{Duration: time.Second}), nil)
			default:
				show(1)
				v.Stop()
				show(1)
				show(0)
			}
			if tc.before {
				show(0)
			}
			show(1)
			anim.Step(time.Second)
			anim.Step(2 * time.Second)
			if anim.Running() {
				t.Error("the interrupted loop restarted")
			}
			if op != "resumed without callback" && !slices.Equal(answers, []bool{false}) {
				t.Errorf("done = %v, want [false]", answers)
			}
			if op == "set" || op == "replace" {
				if x, _, _ := anim.Value(v.id); x != 0.5 {
					t.Errorf("value = %g, want 0.5", x)
				}
			}
		})
	}
}

func TestListSpareCellsLoopStart(t *testing.T) {
	for _, keep := range []bool{false, true} {
		var count *Signal[int]
		var v *AnimatedValue
		var run *AnimationRun
		h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
			count = NewSignal(cx, 1)
			return List{Count: count.Get, Style: Style{FlexGrow: 1}, Row: func(cx *Scope, _ ListRow) Node {
				v = NewAnimatedValue(cx, 0.25)
				loop := Loop
				if keep {
					loop = LoopOn
				}
				run = cx.StartAnimation(loop(Timing(v, 1, TimingConfig{Duration: time.Second}), 0), nil)
				return View{Style: Style{Height: Pt(30)}}
			}}
		})
		anim := driver.NewAnimator(func(e driver.Event) { h.tree.Dispatch(e) })
		show := func(n int) {
			count.Set(n)
			commitAnimations(h, anim)
		}
		show(1)
		anim.Step(time.Second)
		anim.Step(1500 * time.Millisecond)
		mid, _, _ := anim.Value(v.id)
		if mid <= 0.25 || mid >= 1 {
			t.Fatalf("loop did not advance: %g", mid)
		}
		show(0)
		show(1)
		want := 0.25
		if keep {
			want = mid
		}
		if x, _, _ := anim.Value(v.id); x != want {
			t.Errorf("keep=%t: resumed at %g, want %g", keep, x, want)
		}
		run.Reset()
		show(1)
		if x, _, _ := anim.Value(v.id); x != 0.25 || anim.Running() {
			t.Errorf("keep=%t: reset to %g, running=%t", keep, x, anim.Running())
		}
	}
}

func TestListSpareCellsNestedLoop(t *testing.T) {
	var outer, inner *Signal[int]
	var loaded *Signal[bool]
	h := newHost(t, Size{Width: 200, Height: 300}, func(cx *Scope) Node {
		loaded = NewSignal(cx, false)
		outer, inner = NewSignal(cx, 1), NewSignal(cx, 1)
		return List{Count: outer.Get, Style: Style{FlexGrow: 1}, Row: func(cx *Scope, _ ListRow) Node {
			return Show{When: loaded.Get, Then: func(cx *Scope) Node {
				return List{Count: inner.Get, Style: Style{Height: Pt(100)}, Row: func(cx *Scope, _ ListRow) Node {
					v := NewAnimatedValue(cx, 0)
					cx.StartAnimation(Loop(Timing(v, 1, TimingConfig{Duration: time.Second}), 0), nil)
					return View{Style: Style{Height: Pt(30)}}
				}}
			}}
		}}
	})
	anim := driver.NewAnimator(func(e driver.Event) { h.tree.Dispatch(e) })
	check := func(want bool) {
		t.Helper()
		commitAnimations(h, anim)
		if anim.Running() != want {
			t.Fatalf("inner loop running = %t, want %t", anim.Running(), want)
		}
	}
	check(false)
	loaded.Set(true)
	check(true)
	inner.Set(0)
	check(false)
	outer.Set(0)
	check(false)
	outer.Set(1)
	check(false)
	inner.Set(1)
	check(true)
}
