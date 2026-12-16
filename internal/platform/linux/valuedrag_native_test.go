//go:build linux && !android

package linux

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/internal/driver"
)

// TestCrossWindowAndSameSurfaceValueDragNativeX11 runs real GTK4 explicit
// GdkDrag sessions under X11 (e.g. xvfb-run -a):
//  1. Same-surface drop where the drop deletes the source view, verifying
//     synchronous in-process enter/move/drop payload, no synthetic
//     EventMouseUp(Clicks == 0), and exactly-once OnEnd(DragMoved, DragEndCompleted).
//  2. Two-window cross-window drop from window 1 into window 2, deleting the
//     source view on drop, verifying enter/move/drop/leave + OnEnd.
//  3. Cross-window release on an incompatible target, verifying
//     OnEnd(DragCancelled, DragEndNoTarget).
//  4. Programmatic DragSession.Cancel mid-drag, verifying
//     OnEnd(DragCancelled, DragEndCancelled), distinct from DragEndNoTarget.
func TestCrossWindowAndSameSurfaceValueDragNativeX11(t *testing.T) {
	if testing.Short() {
		t.Skip("opens two native windows")
	}
	libX, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skip("requires libX11 for native cross-window positioning")
	}
	defer purego.Dlclose(libX)
	xtst, err := purego.Dlopen("libXtst.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skip("requires XTest for native cross-window pointer drags")
	}
	defer purego.Dlclose(xtst)

	var xMoveWindow func(uintptr, uintptr, int32, int32) int32
	var xRaiseWindow func(uintptr, uintptr) int32
	var xSync func(uintptr, int32) int32
	var xtestMotion func(uintptr, int32, int32, int32, uintptr) int32
	var xtestButton func(uintptr, uint32, int32, uintptr) int32
	purego.RegisterLibFunc(&xMoveWindow, libX, "XMoveWindow")
	purego.RegisterLibFunc(&xRaiseWindow, libX, "XRaiseWindow")
	purego.RegisterLibFunc(&xSync, libX, "XSync")
	purego.RegisterLibFunc(&xtestMotion, xtst, "XTestFakeMotionEvent")
	purego.RegisterLibFunc(&xtestButton, xtst, "XTestFakeButtonEvent")

	type tabValue struct{ ID string }
	iconPix := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			iconPix.SetRGBA(x, y, color.RGBA{R: 0x33, G: 0x66, B: 0xcc, A: 0xff})
		}
	}

	var mu sync.Mutex
	var events []string
	var enterData [][]byte
	var enterValues []any
	var dropped []core.ValueDropEvent
	var ended []desktop.DragResult
	var syntheticMouseUps int
	var activeSess *desktop.DragSession
	var win1Scope *core.Scope
	var showSrc *core.Signal[bool]
	var deleteOnDrop bool
	var pressDownAt core.Point
	var pressed bool
	var dragStarted bool

	app := core.AppRoot(func(cx *core.Scope) {
		cx.SetShutdownMode(core.ShutdownOnExplicit)
		cx.OpenWindow(core.WindowOptions{Title: "nsgo-valuedrag-win1", Width: 240, Height: 220}, func(cx *core.Scope) core.Node {
			win1Scope = cx
			showSrc = core.NewSignal(cx, true)
			cx.SetTitle("nsgo-valuedrag-win1|ready")
			return core.View{
				Style: core.Style{Width: driver.Pt(240), Height: driver.Pt(220), Padding: core.All(10), Gap: 12, Background: driver.RGB(0xffffff)},
				Children: []core.Node{
					core.Show{When: showSrc.Get, Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "drag-source",
							Style:  core.Style{Width: driver.Pt(200), Height: driver.Pt(70), Background: driver.RGB(0x3366cc)},
							OnMouseDown: func(e core.MouseButtonEvent) {
								if e.Button == core.MouseButtonLeft {
									mu.Lock()
									pressed = true
									dragStarted = false
									pressDownAt = e.PagePosition
									mu.Unlock()
								}
							},
							OnMouseMove: func(e core.MouseEvent) {
								mu.Lock()
								shouldStart := pressed && !dragStarted &&
									(absF(float64(e.PagePosition.X-pressDownAt.X)) >= 6 || absF(float64(e.PagePosition.Y-pressDownAt.Y)) >= 6)
								if shouldStart {
									dragStarted = true
									pressed = false
								}
								mu.Unlock()
								if !shouldStart {
									return
								}
								sess, err := desktop.StartDrag(cx, desktop.DragOptions{
									Type:    "term.tab",
									Data:    []byte("tab-99"),
									Value:   tabValue{ID: "tab-99"},
									Actions: desktop.DragActionMove,
									Image:   core.ImageSource{Pixels: iconPix},
									Hotspot: core.Point{X: 8, Y: 8},
									OnEnd: func(res desktop.DragResult) {
										mu.Lock()
										ended = append(ended, res)
										activeSess = nil
										mu.Unlock()
									},
								})
								if err != nil {
									t.Errorf("desktop.StartDrag failed: %v", err)
									return
								}
								mu.Lock()
								activeSess = sess
								mu.Unlock()
							},
							OnMouseUp: func(e core.MouseButtonEvent) {
								mu.Lock()
								pressed = false
								if e.Clicks == 0 {
									syntheticMouseUps++
								}
								mu.Unlock()
							},
						}
					}},
					core.View{
						TestID: "same-surface-target",
						Style:  core.Style{Width: driver.Pt(200), Height: driver.Pt(70), Background: driver.RGB(0x44aa88)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: core.DragActionMove,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-enter:"+e.Type)
								enterData = append(enterData, bytes.Clone(e.Data))
								enterValues = append(enterValues, e.Value)
								mu.Unlock()
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-move:"+e.Type)
								mu.Unlock()
							},
							OnValueDragLeave: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-leave:"+e.Type)
								mu.Unlock()
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-drop:"+e.Type)
								dropped = append(dropped, e)
								del := deleteOnDrop
								mu.Unlock()
								if del {
									showSrc.Set(false)
								}
							},
						},
					},
				},
			}
		})
		cx.OpenWindow(core.WindowOptions{Title: "nsgo-valuedrag-win2", Width: 240, Height: 220}, func(cx *core.Scope) core.Node {
			cx.SetTitle("nsgo-valuedrag-win2|ready")
			return core.View{
				Style: core.Style{Width: driver.Pt(240), Height: driver.Pt(220), Padding: core.All(10), Gap: 10, Background: driver.RGB(0xf0f0f0)},
				Children: []core.Node{
					core.View{
						TestID: "accept-target",
						Style:  core.Style{Width: driver.Pt(220), Height: driver.Pt(80), Background: driver.RGB(0x228844)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: core.DragActionMove,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "enter:"+e.Type)
								enterData = append(enterData, bytes.Clone(e.Data))
								enterValues = append(enterValues, e.Value)
								mu.Unlock()
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "move:"+e.Type)
								mu.Unlock()
							},
							OnValueDragLeave: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "leave:"+e.Type)
								mu.Unlock()
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "drop:"+e.Type)
								dropped = append(dropped, e)
								del := deleteOnDrop
								mu.Unlock()
								if del {
									showSrc.Set(false)
								}
							},
						},
					},
					core.View{
						TestID: "reject-target",
						Style:  core.Style{Width: driver.Pt(220), Height: driver.Pt(80), Background: driver.RGB(0x884422)},
						Desktop: core.DesktopViewProps{
							DropValueTypes: []string{"term.pane"},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "wrong-drop:"+e.Type)
								mu.Unlock()
							},
						},
					},
				},
			}
		})
	})

	own := startTestWindow(t, app, Options{Title: "nsgo-valuedrag-own", Width: 240, Height: 220, Hidden: true})
	defer own.onLoop(t, own.close)

	var w1, win2 *window
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		own.onLoop(t, func() {
			windowHandles.Range(func(_, value any) bool {
				candidate := value.(*window)
				if candidate != nil && candidate.opener == own && !candidate.closing.Load() {
					if titlePtr := gtkWindowGetTitle(candidate.win); titlePtr != 0 {
						switch goString(titlePtr) {
						case "nsgo-valuedrag-win1|ready":
							w1 = candidate
						case "nsgo-valuedrag-win2|ready":
							win2 = candidate
						}
					}
				}
				return true
			})
		})
		if w1 != nil && win2 != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if w1 == nil || win2 == nil {
		t.Fatalf("windows did not open: w1=%v win2=%v", w1 != nil, win2 != nil)
	}

	mapDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(mapDeadline) {
		mapped := false
		own.onLoop(t, func() {
			mapped = gtkWidgetGetMapped(w1.win) != 0 && gtkWidgetGetMapped(win2.win) != 0
		})
		if mapped {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	var display, xid1, xid2 uintptr
	var scale float64
	w1.onLoop(t, func() {
		display, xid1, _ = w1.x11Window()
		_, xid2, _ = win2.x11Window()
		if display == 0 || xid1 == 0 || xid2 == 0 {
			return
		}
		gtkWindowSetDecorated(w1.win, 0)
		gtkWindowSetDecorated(win2.win, 0)
		w1.setFrame(driver.WindowFrame{Move: true, X: 40, Y: 80})
		win2.setFrame(driver.WindowFrame{Move: true, X: 340, Y: 80})
		scale = float64(max(gtkWidgetGetScaleFactor(w1.win), 1))
	})
	if display == 0 || xid1 == 0 || xid2 == 0 {
		t.Skip("cross-window XTest drag requires an X11 display")
	}

	var p1, p2 driver.Point
	var srcCenter, sameCenter, acceptCenter, rejectCenter driver.Point
	posDeadline := time.Now().Add(5 * time.Second)
	for {
		ready := false
		w1.onLoop(t, func() {
			if gtkWidgetGetMapped(w1.win) == 0 || gtkWidgetGetMapped(win2.win) == 0 {
				return
			}
			var ok1, ok2 bool
			p1, ok1 = w1.framePosition()
			p2, ok2 = win2.framePosition()
			if !ok1 || !ok2 {
				return
			}
			if p2.X-p1.X < 250 {
				xMoveWindow(display, xid1, int32(40*scale), int32(80*scale))
				xMoveWindow(display, xid2, int32(340*scale), int32(80*scale))
				xRaiseWindow(display, xid1)
				xRaiseWindow(display, xid2)
				xSync(display, 0)
				return
			}
			xRaiseWindow(display, xid1)
			xRaiseWindow(display, xid2)
			xSync(display, 0)
			var srcV, sameV, accV, rejV *view
			for _, v := range w1.views {
				if v != nil {
					switch v.props.TestID {
					case "drag-source":
						srcV = v
					case "same-surface-target":
						sameV = v
					}
				}
			}
			for _, v := range win2.views {
				if v != nil {
					switch v.props.TestID {
					case "accept-target":
						accV = v
					case "reject-target":
						rejV = v
					}
				}
			}
			if srcV == nil || sameV == nil || accV == nil || rejV == nil {
				return
			}
			sb1, okA := w1.surfaceBounds(srcV)
			sbSame, okS := w1.surfaceBounds(sameV)
			sb2, okB := win2.surfaceBounds(accV)
			sb3, okC := win2.surfaceBounds(rejV)
			if !okA || !okS || !okB || !okC || sb1.Size.Width <= 0 || sbSame.Size.Width <= 0 || sb2.Size.Width <= 0 || sb3.Size.Width <= 0 {
				return
			}
			srcCenter = driver.Point{X: p1.X + sb1.Origin.X + sb1.Size.Width/2, Y: p1.Y + sb1.Origin.Y + sb1.Size.Height/2}
			sameCenter = driver.Point{X: p1.X + sbSame.Origin.X + sbSame.Size.Width/2, Y: p1.Y + sbSame.Origin.Y + sbSame.Size.Height/2}
			acceptCenter = driver.Point{X: p2.X + sb2.Origin.X + sb2.Size.Width/2, Y: p2.Y + sb2.Origin.Y + sb2.Size.Height/2}
			rejectCenter = driver.Point{X: p2.X + sb3.Origin.X + sb3.Size.Width/2, Y: p2.Y + sb3.Origin.Y + sb3.Size.Height/2}
			ready = true
		})
		if ready {
			break
		}
		if time.Now().After(posDeadline) {
			t.Fatalf("windows did not position side-by-side: p1=%v p2=%v", p1, p2)
		}
		time.Sleep(25 * time.Millisecond)
	}

	movePointer := func(p driver.Point) {
		w1.onLoop(t, func() {
			xtestMotion(display, -1, int32(float64(p.X)*scale), int32(float64(p.Y)*scale), 0)
			x11Flush(display)
		})
		time.Sleep(25 * time.Millisecond)
	}
	pressButton := func(down bool) {
		v := int32(0)
		if down {
			v = 1
		}
		w1.onLoop(t, func() {
			xtestButton(display, 1, v, 0)
			x11Flush(display)
		})
		time.Sleep(30 * time.Millisecond)
	}
	dragSteps := func(from, to driver.Point, steps int) {
		for i := 1; i <= steps; i++ {
			frac := driver.Points(i) / driver.Points(steps)
			movePointer(driver.Point{
				X: from.X + (to.X-from.X)*frac,
				Y: from.Y + (to.Y-from.Y)*frac,
			})
		}
	}

	time.Sleep(100 * time.Millisecond)

	beginDrag := func() driver.Point {
		t.Helper()
		for range 3 {
			movePointer(srcCenter)
			pressButton(true)
			startPt := driver.Point{X: srcCenter.X + 20, Y: srcCenter.Y}
			dragSteps(srcCenter, startPt, 4)
			active := false
			dl := time.Now().Add(time.Second)
			for time.Now().Before(dl) {
				w1.onLoop(t, func() { active = hasActiveValueDrag() })
				if active {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if active {
				return startPt
			}
			pressButton(false)
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("explicit gdk_drag_begin session did not start from drag-source")
		return srcCenter
	}

	waitEvent := func(want string) {
		t.Helper()
		dl := time.Now().Add(2 * time.Second)
		for time.Now().Before(dl) {
			mu.Lock()
			ok := slices.Contains(events, want)
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	waitEnd := func(wantCount int) {
		t.Helper()
		dl := time.Now().Add(5 * time.Second)
		for time.Now().Before(dl) {
			mu.Lock()
			n := len(ended)
			mu.Unlock()
			if n >= wantCount {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		mu.Lock()
		t.Fatalf("timed out waiting for %d OnEnd calls; got ended=%+v events=%v", wantCount, ended, events)
		mu.Unlock()
	}

	restoreSource := func() {
		win1Scope.Post(func() { showSrc.Set(true) })
		dl := time.Now().Add(2 * time.Second)
		for time.Now().Before(dl) {
			found := false
			w1.onLoop(t, func() {
				for _, v := range w1.views {
					if v != nil && v.props.TestID == "drag-source" {
						found = true
						break
					}
				}
			})
			if found {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("drag-source did not remount")
	}

	// 1. Same-surface drop that deletes the source view during OnValueDrop.
	mu.Lock()
	deleteOnDrop = true
	mu.Unlock()
	start1 := beginDrag()
	dragSteps(start1, driver.Point{X: sameCenter.X - 15, Y: sameCenter.Y}, 8)
	dragSteps(driver.Point{X: sameCenter.X - 15, Y: sameCenter.Y}, driver.Point{X: sameCenter.X + 15, Y: sameCenter.Y}, 4)
	waitEvent("same-move:term.tab")
	pressButton(false)
	waitEnd(1)

	mu.Lock()
	ev1 := slices.Clone(events)
	ed1 := slices.Clone(enterData)
	evVal1 := slices.Clone(enterValues)
	drop1 := slices.Clone(dropped)
	end1 := slices.Clone(ended)
	synth1 := syntheticMouseUps
	events, enterData, enterValues, dropped = nil, nil, nil, nil
	mu.Unlock()

	if synth1 != 0 {
		t.Fatalf("same-surface drag synthesized %d EventMouseUp(Clicks==0), want 0", synth1)
	}
	if !slices.Contains(ev1, "same-enter:term.tab") || !slices.Contains(ev1, "same-move:term.tab") ||
		!slices.Contains(ev1, "same-drop:term.tab") || !slices.Contains(ev1, "same-leave:term.tab") {
		t.Fatalf("same-surface events = %v, ended = %+v, want enter, move, drop, leave", ev1, end1)
	}
	if len(ed1) == 0 || !bytes.Equal(ed1[0], []byte("tab-99")) || len(evVal1) == 0 || evVal1[0] != (tabValue{ID: "tab-99"}) {
		t.Fatalf("same-surface enter did not receive synchronous in-process payload: data=%q values=%+v", ed1, evVal1)
	}
	if len(drop1) != 1 || drop1[0].SessionID == 0 || drop1[0].Operation != core.DragMoved || !bytes.Equal(drop1[0].Data, []byte("tab-99")) || drop1[0].Value != (tabValue{ID: "tab-99"}) {
		t.Fatalf("same-surface drop = %+v", drop1)
	}
	if len(end1) != 1 || end1[0] != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("same-surface ended = %+v, want [moved/completed]", end1)
	}

	// 2. Cross-window drop from window 1 -> window 2, deleting source view during drop.
	restoreSource()
	start2 := beginDrag()
	dragSteps(start2, driver.Point{X: acceptCenter.X - 20, Y: acceptCenter.Y}, 12)
	dragSteps(driver.Point{X: acceptCenter.X - 20, Y: acceptCenter.Y}, driver.Point{X: acceptCenter.X + 20, Y: acceptCenter.Y}, 4)
	waitEvent("move:term.tab")
	pressButton(false)
	waitEnd(2)

	mu.Lock()
	ev2 := slices.Clone(events)
	ed2 := slices.Clone(enterData)
	evVal2 := slices.Clone(enterValues)
	drop2 := slices.Clone(dropped)
	end2 := slices.Clone(ended)
	synth2 := syntheticMouseUps
	events, enterData, enterValues, dropped = nil, nil, nil, nil
	deleteOnDrop = false
	mu.Unlock()

	if synth2 != 0 {
		t.Fatalf("cross-window drag synthesized %d EventMouseUp(Clicks==0), want 0", synth2)
	}
	if !slices.Contains(ev2, "enter:term.tab") || !slices.Contains(ev2, "move:term.tab") ||
		!slices.Contains(ev2, "drop:term.tab") || !slices.Contains(ev2, "leave:term.tab") {
		t.Fatalf("cross-window events = %v, want enter, move, drop, leave", ev2)
	}
	if len(ed2) == 0 || !bytes.Equal(ed2[0], []byte("tab-99")) || len(evVal2) == 0 || evVal2[0] != (tabValue{ID: "tab-99"}) {
		t.Fatalf("cross-window enter missing in-process payload: data=%q values=%+v", ed2, evVal2)
	}
	if len(drop2) != 1 || drop2[0].SessionID == 0 || drop2[0].Operation != core.DragMoved || !bytes.Equal(drop2[0].Data, []byte("tab-99")) {
		t.Fatalf("cross-window drop = %+v", drop2)
	}
	if len(end2) != 2 || end2[1] != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("cross-window ended = %+v", end2)
	}

	// 3. Drop on incompatible target reports DragEndNoTarget.
	restoreSource()
	start3 := beginDrag()
	dragSteps(start3, acceptCenter, 12)
	waitEvent("enter:term.tab")
	dragSteps(acceptCenter, rejectCenter, 6)
	waitEvent("leave:term.tab")
	pressButton(false)
	waitEnd(3)

	mu.Lock()
	ev3 := slices.Clone(events)
	drop3 := slices.Clone(dropped)
	end3 := slices.Clone(ended)
	events, enterData, enterValues, dropped = nil, nil, nil, nil
	mu.Unlock()

	if !slices.Contains(ev3, "enter:term.tab") || !slices.Contains(ev3, "leave:term.tab") || len(drop3) != 0 {
		t.Fatalf("no-target drag events=%v drop=%+v", ev3, drop3)
	}
	if len(end3) != 3 || end3[2] != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) {
		t.Fatalf("no-target ended = %+v, want DragEndNoTarget", end3)
	}

	// 4. Explicit session.Cancel() reports DragEndCancelled (distinct from DragEndNoTarget).
	start4 := beginDrag()
	dragSteps(start4, acceptCenter, 12)
	waitEvent("enter:term.tab")
	win1Scope.Post(func() {
		mu.Lock()
		s := activeSess
		mu.Unlock()
		if s != nil {
			s.Cancel()
		}
	})
	waitEnd(4)
	pressButton(false)

	mu.Lock()
	end4 := slices.Clone(ended)
	synth4 := syntheticMouseUps
	mu.Unlock()
	if synth4 != 0 {
		t.Fatalf("total synthetic EventMouseUp(Clicks==0) = %d, want 0", synth4)
	}
	if len(end4) != 4 || end4[3] != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled}) {
		t.Fatalf("cancelled ended = %+v, want DragEndCancelled", end4)
	}
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// TestCrossWindowAndSameSurfaceValueDragNativeWayland runs real GTK4 explicit
// GdkDrag sessions under Wayland (e.g. headless Sway with SWAYSOCK set and
// GDK_BACKEND=wayland), verifying:
//  1. Same-surface drop deleting the source view during OnValueDrop.
//  2. Cross-window drop from window 1 -> window 2 deleting the source view.
//  3. Drop on an incompatible target -> DragEndNoTarget.
//  4. Programmatic DragSession.Cancel -> DragEndCancelled.
//  5. Zero synthetic EventMouseUp(Clicks == 0) across all four drags.
func TestCrossWindowAndSameSurfaceValueDragNativeWayland(t *testing.T) {
	if testing.Short() {
		t.Skip("opens two native Wayland windows")
	}
	swaySock := os.Getenv("SWAYSOCK")
	if swaySock == "" || os.Getenv("GDK_BACKEND") != "wayland" {
		t.Skip("requires GDK_BACKEND=wayland and SWAYSOCK (e.g. headless sway)")
	}
	swaymsg, err := exec.LookPath("swaymsg")
	if err != nil {
		t.Skip("requires swaymsg")
	}

	runSway := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(swaymsg, append([]string{"-s", swaySock}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("swaymsg %v failed: %v: %s", args, err, out)
		}
		return out
	}

	type swayRect struct {
		X      int `json:"x"`
		Y      int `json:"y"`
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	type swayNode struct {
		Name          string     `json:"name"`
		Rect          swayRect   `json:"rect"`
		DecoRect      swayRect   `json:"deco_rect"`
		WindowRect    swayRect   `json:"window_rect"`
		Nodes         []swayNode `json:"nodes"`
		FloatingNodes []swayNode `json:"floating_nodes"`
	}
	findWindowRect := func(title string) (swayRect, bool) {
		out := runSway("-t", "get_tree")
		var root swayNode
		if err := json.Unmarshal(out, &root); err != nil {
			return swayRect{}, false
		}
		var walk func(n swayNode) (swayRect, bool)
		walk = func(n swayNode) (swayRect, bool) {
			if n.Name == title && n.Rect.Width > 0 && n.Rect.Height > 0 {
				return n.Rect, true
			}
			for _, c := range n.Nodes {
				if r, ok := walk(c); ok {
					return r, true
				}
			}
			for _, c := range n.FloatingNodes {
				if r, ok := walk(c); ok {
					return r, true
				}
			}
			return swayRect{}, false
		}
		return walk(root)
	}

	type tabValue struct{ ID string }
	iconPix := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			iconPix.SetRGBA(x, y, color.RGBA{R: 0x33, G: 0x66, B: 0xcc, A: 0xff})
		}
	}

	var mu sync.Mutex
	var events []string
	var enterData [][]byte
	var enterValues []any
	var dropped []core.ValueDropEvent
	var ended []desktop.DragResult
	var syntheticMouseUps int
	var activeSess *desktop.DragSession
	var win1Scope *core.Scope
	var showSrc *core.Signal[bool]
	var deleteOnDrop bool
	var pressDownAt core.Point
	var pressed bool
	var dragStarted bool

	app := core.AppRoot(func(cx *core.Scope) {
		cx.SetShutdownMode(core.ShutdownOnExplicit)
		cx.OpenWindow(core.WindowOptions{Title: "nsgo-wl-drag-win1", Width: 240, Height: 220}, func(cx *core.Scope) core.Node {
			win1Scope = cx
			showSrc = core.NewSignal(cx, true)
			cx.SetTitle("nsgo-wl-drag-win1|ready")
			return core.View{
				Style: core.Style{Width: driver.Pt(240), Height: driver.Pt(220), Padding: core.All(10), Gap: 12, Background: driver.RGB(0xffffff)},
				Children: []core.Node{
					core.Show{When: showSrc.Get, Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "drag-source",
							Style:  core.Style{Width: driver.Pt(200), Height: driver.Pt(70), Background: driver.RGB(0x3366cc)},
							OnMouseDown: func(e core.MouseButtonEvent) {
								if e.Button == core.MouseButtonLeft {
									mu.Lock()
									pressed = true
									dragStarted = false
									pressDownAt = e.PagePosition
									mu.Unlock()
								}
							},
							OnMouseMove: func(e core.MouseEvent) {
								mu.Lock()
								shouldStart := pressed && !dragStarted &&
									(absF(float64(e.PagePosition.X-pressDownAt.X)) >= 6 || absF(float64(e.PagePosition.Y-pressDownAt.Y)) >= 6)
								if shouldStart {
									dragStarted = true
									pressed = false
								}
								mu.Unlock()
								if !shouldStart {
									return
								}
								sess, err := desktop.StartDrag(cx, desktop.DragOptions{
									Type:    "term.tab",
									Data:    []byte("tab-wl"),
									Value:   tabValue{ID: "tab-wl"},
									Actions: desktop.DragActionMove,
									Image:   core.ImageSource{Pixels: iconPix},
									Hotspot: core.Point{X: 8, Y: 8},
									OnEnd: func(res desktop.DragResult) {
										mu.Lock()
										ended = append(ended, res)
										activeSess = nil
										mu.Unlock()
									},
								})
								if err != nil {
									t.Errorf("desktop.StartDrag failed: %v", err)
									return
								}
								mu.Lock()
								activeSess = sess
								mu.Unlock()
							},
							OnMouseUp: func(e core.MouseButtonEvent) {
								mu.Lock()
								pressed = false
								if e.Clicks == 0 {
									syntheticMouseUps++
								}
								mu.Unlock()
							},
						}
					}},
					core.View{
						TestID: "same-surface-target",
						Style:  core.Style{Width: driver.Pt(200), Height: driver.Pt(70), Background: driver.RGB(0x44aa88)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: core.DragActionMove,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-enter:"+e.Type)
								enterData = append(enterData, bytes.Clone(e.Data))
								enterValues = append(enterValues, e.Value)
								mu.Unlock()
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-move:"+e.Type)
								mu.Unlock()
							},
							OnValueDragLeave: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-leave:"+e.Type)
								mu.Unlock()
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "same-drop:"+e.Type)
								dropped = append(dropped, e)
								del := deleteOnDrop
								mu.Unlock()
								if del {
									showSrc.Set(false)
								}
							},
						},
					},
				},
			}
		})
		cx.OpenWindow(core.WindowOptions{Title: "nsgo-wl-drag-win2", Width: 240, Height: 220}, func(cx *core.Scope) core.Node {
			cx.SetTitle("nsgo-wl-drag-win2|ready")
			return core.View{
				Style: core.Style{Width: driver.Pt(240), Height: driver.Pt(220), Padding: core.All(10), Gap: 10, Background: driver.RGB(0xf0f0f0)},
				Children: []core.Node{
					core.View{
						TestID: "accept-target",
						Style:  core.Style{Width: driver.Pt(220), Height: driver.Pt(80), Background: driver.RGB(0x228844)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: core.DragActionMove,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "enter:"+e.Type)
								enterData = append(enterData, bytes.Clone(e.Data))
								enterValues = append(enterValues, e.Value)
								mu.Unlock()
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "move:"+e.Type)
								mu.Unlock()
							},
							OnValueDragLeave: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "leave:"+e.Type)
								mu.Unlock()
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "drop:"+e.Type)
								dropped = append(dropped, e)
								del := deleteOnDrop
								mu.Unlock()
								if del {
									showSrc.Set(false)
								}
							},
						},
					},
					core.View{
						TestID: "reject-target",
						Style:  core.Style{Width: driver.Pt(220), Height: driver.Pt(80), Background: driver.RGB(0x884422)},
						Desktop: core.DesktopViewProps{
							DropValueTypes: []string{"term.pane"},
							OnValueDrop: func(e core.ValueDropEvent) {
								mu.Lock()
								events = append(events, "wrong-drop:"+e.Type)
								mu.Unlock()
							},
						},
					},
				},
			}
		})
	})

	own := startTestWindow(t, app, Options{Title: "nsgo-wl-drag-own", Width: 240, Height: 220, Hidden: true})
	defer own.onLoop(t, own.close)

	var w1, win2 *window
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		own.onLoop(t, func() {
			windowHandles.Range(func(_, value any) bool {
				candidate := value.(*window)
				if candidate != nil && candidate.opener == own && !candidate.closing.Load() {
					if titlePtr := gtkWindowGetTitle(candidate.win); titlePtr != 0 {
						switch goString(titlePtr) {
						case "nsgo-wl-drag-win1|ready":
							w1 = candidate
						case "nsgo-wl-drag-win2|ready":
							win2 = candidate
						}
					}
				}
				return true
			})
		})
		if w1 != nil && win2 != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if w1 == nil || win2 == nil {
		t.Fatalf("Wayland windows did not open: w1=%v win2=%v", w1 != nil, win2 != nil)
	}

	w1.onLoop(t, func() {
		gtkWindowSetDecorated(w1.win, 0)
		gtkWindowSetDecorated(win2.win, 0)
	})

	var srcCenter, sameCenter, acceptCenter, rejectCenter driver.Point
	posDeadline := time.Now().Add(5 * time.Second)
	for {
		r1, ok1 := findWindowRect("nsgo-wl-drag-win1|ready")
		r2, ok2 := findWindowRect("nsgo-wl-drag-win2|ready")
		ready := false
		if ok1 && ok2 {
			w1.onLoop(t, func() {
				var srcV, sameV, accV, rejV *view
				for _, v := range w1.views {
					if v != nil {
						switch v.props.TestID {
						case "drag-source":
							srcV = v
						case "same-surface-target":
							sameV = v
						}
					}
				}
				for _, v := range win2.views {
					if v != nil {
						switch v.props.TestID {
						case "accept-target":
							accV = v
						case "reject-target":
							rejV = v
						}
					}
				}
				if srcV == nil || sameV == nil || accV == nil || rejV == nil {
					return
				}
				sb1, okA := w1.surfaceBounds(srcV)
				sbSame, okS := w1.surfaceBounds(sameV)
				sb2, okB := win2.surfaceBounds(accV)
				sb3, okC := win2.surfaceBounds(rejV)
				if !okA || !okS || !okB || !okC || sb1.Size.Width <= 0 || sbSame.Size.Width <= 0 || sb2.Size.Width <= 0 || sb3.Size.Width <= 0 {
					return
				}
				srcCenter = driver.Point{X: driver.Points(r1.X) + sb1.Origin.X + sb1.Size.Width/2, Y: driver.Points(r1.Y) + sb1.Origin.Y + sb1.Size.Height/2}
				sameCenter = driver.Point{X: driver.Points(r1.X) + sbSame.Origin.X + sbSame.Size.Width/2, Y: driver.Points(r1.Y) + sbSame.Origin.Y + sbSame.Size.Height/2}
				acceptCenter = driver.Point{X: driver.Points(r2.X) + sb2.Origin.X + sb2.Size.Width/2, Y: driver.Points(r2.Y) + sb2.Origin.Y + sb2.Size.Height/2}
				rejectCenter = driver.Point{X: driver.Points(r2.X) + sb3.Origin.X + sb3.Size.Width/2, Y: driver.Points(r2.Y) + sb3.Origin.Y + sb3.Size.Height/2}
				ready = true
			})
		}
		if ready {
			break
		}
		if time.Now().After(posDeadline) {
			t.Fatalf("Wayland windows did not lay out: ok1=%v r1=%+v ok2=%v r2=%+v", ok1, r1, ok2, r2)
		}
		time.Sleep(30 * time.Millisecond)
	}

	var xMove func(p driver.Point)
	var xPress func(down bool)
	if xDispName := os.Getenv("DISPLAY"); xDispName != "" {
		if libX, err := purego.Dlopen("libX11.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL); err == nil {
			if xtst, err := purego.Dlopen("libXtst.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL); err == nil {
				var xOpenDisplay func(*byte) uintptr
				var xCloseDisplay func(uintptr) int32
				var xFlush func(uintptr) int32
				var xtestMotion func(uintptr, int32, int32, int32, uintptr) int32
				var xtestButton func(uintptr, uint32, int32, uintptr) int32
				purego.RegisterLibFunc(&xOpenDisplay, libX, "XOpenDisplay")
				purego.RegisterLibFunc(&xCloseDisplay, libX, "XCloseDisplay")
				purego.RegisterLibFunc(&xFlush, libX, "XFlush")
				purego.RegisterLibFunc(&xtestMotion, xtst, "XTestFakeMotionEvent")
				purego.RegisterLibFunc(&xtestButton, xtst, "XTestFakeButtonEvent")
				if xd := xOpenDisplay(cstr(xDispName)); xd != 0 {
					defer func() {
						xCloseDisplay(xd)
						purego.Dlclose(xtst)
						purego.Dlclose(libX)
					}()
					xMove = func(p driver.Point) {
						xtestMotion(xd, -1, int32(p.X), int32(p.Y), 0)
						xFlush(xd)
						time.Sleep(25 * time.Millisecond)
					}
					xPress = func(down bool) {
						v := int32(0)
						if down {
							v = 1
						}
						xtestButton(xd, 1, v, 0)
						xFlush(xd)
						time.Sleep(35 * time.Millisecond)
					}
				} else {
					purego.Dlclose(xtst)
					purego.Dlclose(libX)
				}
			} else {
				purego.Dlclose(libX)
			}
		}
	}

	movePointer := func(p driver.Point) {
		if xMove != nil {
			xMove(p)
			return
		}
		runSway("seat", "*", "cursor", "set", fmt.Sprintf("%d", int(p.X)), fmt.Sprintf("%d", int(p.Y)))
		time.Sleep(25 * time.Millisecond)
	}
	pressButton := func(down bool) {
		if xPress != nil {
			xPress(down)
			return
		}
		if down {
			runSway("seat", "*", "cursor", "press", "button1")
		} else {
			runSway("seat", "*", "cursor", "release", "button1")
		}
		time.Sleep(35 * time.Millisecond)
	}
	dragSteps := func(from, to driver.Point, steps int) {
		for i := 1; i <= steps; i++ {
			frac := driver.Points(i) / driver.Points(steps)
			movePointer(driver.Point{
				X: from.X + (to.X-from.X)*frac,
				Y: from.Y + (to.Y-from.Y)*frac,
			})
		}
	}

	beginDrag := func() driver.Point {
		t.Helper()
		for range 3 {
			movePointer(srcCenter)
			pressButton(true)
			startPt := driver.Point{X: srcCenter.X + 20, Y: srcCenter.Y}
			dragSteps(srcCenter, startPt, 4)
			active := false
			dl := time.Now().Add(time.Second)
			for time.Now().Before(dl) {
				w1.onLoop(t, func() { active = hasActiveValueDrag() })
				if active {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if active {
				return startPt
			}
			pressButton(false)
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("explicit Wayland gdk_drag_begin session did not start from drag-source")
		return srcCenter
	}

	waitEvent := func(want string) {
		t.Helper()
		dl := time.Now().Add(2 * time.Second)
		for time.Now().Before(dl) {
			mu.Lock()
			ok := slices.Contains(events, want)
			mu.Unlock()
			if ok {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	waitEnd := func(wantCount int) {
		t.Helper()
		dl := time.Now().Add(5 * time.Second)
		for time.Now().Before(dl) {
			mu.Lock()
			n := len(ended)
			mu.Unlock()
			if n >= wantCount {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		mu.Lock()
		t.Fatalf("Wayland timed out waiting for %d OnEnd calls; got ended=%+v events=%v", wantCount, ended, events)
		mu.Unlock()
	}

	restoreSource := func() {
		win1Scope.Post(func() { showSrc.Set(true) })
		dl := time.Now().Add(2 * time.Second)
		for time.Now().Before(dl) {
			found := false
			w1.onLoop(t, func() {
				for _, v := range w1.views {
					if v != nil && v.props.TestID == "drag-source" {
						found = true
						break
					}
				}
			})
			if found {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("Wayland drag-source did not remount")
	}

	// 1. Same-surface drop deleting source view during drop.
	mu.Lock()
	deleteOnDrop = true
	mu.Unlock()
	start1 := beginDrag()
	dragSteps(start1, driver.Point{X: sameCenter.X - 15, Y: sameCenter.Y}, 8)
	dragSteps(driver.Point{X: sameCenter.X - 15, Y: sameCenter.Y}, driver.Point{X: sameCenter.X + 15, Y: sameCenter.Y}, 4)
	waitEvent("same-move:term.tab")
	pressButton(false)
	waitEnd(1)

	mu.Lock()
	ev1 := slices.Clone(events)
	ed1 := slices.Clone(enterData)
	evVal1 := slices.Clone(enterValues)
	drop1 := slices.Clone(dropped)
	end1 := slices.Clone(ended)
	synth1 := syntheticMouseUps
	events, enterData, enterValues, dropped = nil, nil, nil, nil
	mu.Unlock()

	if synth1 != 0 {
		t.Fatalf("Wayland same-surface drag synthesized %d EventMouseUp(Clicks==0), want 0", synth1)
	}
	if !slices.Contains(ev1, "same-enter:term.tab") || !slices.Contains(ev1, "same-move:term.tab") ||
		!slices.Contains(ev1, "same-drop:term.tab") || !slices.Contains(ev1, "same-leave:term.tab") {
		t.Fatalf("Wayland same-surface events = %v, ended = %+v", ev1, end1)
	}
	if len(ed1) == 0 || !bytes.Equal(ed1[0], []byte("tab-wl")) || len(evVal1) == 0 || evVal1[0] != (tabValue{ID: "tab-wl"}) {
		t.Fatalf("Wayland same-surface enter missing payload: data=%q values=%+v", ed1, evVal1)
	}
	if len(drop1) != 1 || drop1[0].SessionID == 0 || drop1[0].Operation != core.DragMoved || !bytes.Equal(drop1[0].Data, []byte("tab-wl")) {
		t.Fatalf("Wayland same-surface drop = %+v", drop1)
	}
	if len(end1) != 1 || end1[0] != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("Wayland same-surface ended = %+v", end1)
	}

	// 2. Cross-window drop deleting source view during drop.
	restoreSource()
	start2 := beginDrag()
	dragSteps(start2, driver.Point{X: acceptCenter.X - 20, Y: acceptCenter.Y}, 12)
	dragSteps(driver.Point{X: acceptCenter.X - 20, Y: acceptCenter.Y}, driver.Point{X: acceptCenter.X + 20, Y: acceptCenter.Y}, 4)
	waitEvent("move:term.tab")
	pressButton(false)
	waitEnd(2)

	mu.Lock()
	ev2 := slices.Clone(events)
	ed2 := slices.Clone(enterData)
	evVal2 := slices.Clone(enterValues)
	drop2 := slices.Clone(dropped)
	end2 := slices.Clone(ended)
	synth2 := syntheticMouseUps
	events, enterData, enterValues, dropped = nil, nil, nil, nil
	deleteOnDrop = false
	mu.Unlock()

	if synth2 != 0 {
		t.Fatalf("Wayland cross-window drag synthesized %d EventMouseUp(Clicks==0), want 0", synth2)
	}
	if !slices.Contains(ev2, "enter:term.tab") || !slices.Contains(ev2, "move:term.tab") ||
		!slices.Contains(ev2, "drop:term.tab") || !slices.Contains(ev2, "leave:term.tab") {
		t.Fatalf("Wayland cross-window events = %v, ended = %+v", ev2, end2)
	}
	if len(ed2) == 0 || !bytes.Equal(ed2[0], []byte("tab-wl")) || len(evVal2) == 0 || evVal2[0] != (tabValue{ID: "tab-wl"}) {
		t.Fatalf("Wayland cross-window enter missing payload: data=%q values=%+v", ed2, evVal2)
	}
	if len(drop2) != 1 || drop2[0].SessionID == 0 || drop2[0].Operation != core.DragMoved || !bytes.Equal(drop2[0].Data, []byte("tab-wl")) {
		t.Fatalf("Wayland cross-window drop = %+v", drop2)
	}
	if len(end2) != 2 || end2[1] != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("Wayland cross-window ended = %+v", end2)
	}

	// 3. Drop on incompatible target -> DragEndNoTarget.
	restoreSource()
	start3 := beginDrag()
	dragSteps(start3, acceptCenter, 12)
	waitEvent("enter:term.tab")
	dragSteps(acceptCenter, rejectCenter, 6)
	waitEvent("leave:term.tab")
	pressButton(false)
	waitEnd(3)

	mu.Lock()
	ev3 := slices.Clone(events)
	drop3 := slices.Clone(dropped)
	end3 := slices.Clone(ended)
	events, enterData, enterValues, dropped = nil, nil, nil, nil
	mu.Unlock()

	if !slices.Contains(ev3, "enter:term.tab") || !slices.Contains(ev3, "leave:term.tab") || len(drop3) != 0 {
		t.Fatalf("Wayland no-target events=%v drop=%+v", ev3, drop3)
	}
	if len(end3) != 3 || end3[2] != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) {
		t.Fatalf("Wayland no-target ended = %+v, want DragEndNoTarget", end3)
	}

	// 4. Explicit session.Cancel() -> DragEndCancelled.
	start4 := beginDrag()
	dragSteps(start4, acceptCenter, 12)
	waitEvent("enter:term.tab")
	win1Scope.Post(func() {
		mu.Lock()
		s := activeSess
		mu.Unlock()
		if s != nil {
			s.Cancel()
		}
	})
	waitEnd(4)
	pressButton(false)

	mu.Lock()
	end4 := slices.Clone(ended)
	synth4 := syntheticMouseUps
	mu.Unlock()
	if synth4 != 0 {
		t.Fatalf("Wayland total synthetic EventMouseUp(Clicks==0) = %d, want 0", synth4)
	}
	if len(end4) != 4 || end4[3] != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled}) {
		t.Fatalf("Wayland cancelled ended = %+v, want DragEndCancelled", end4)
	}
}
