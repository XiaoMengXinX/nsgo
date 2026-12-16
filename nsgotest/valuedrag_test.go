package nsgotest_test

import (
	"bytes"
	"image"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCrossWindowDragSessionLifecycleAndOrdering(t *testing.T) {
	type tabObj struct{ ID string }
	var log []string
	var enterSeen []core.ValueDropEvent
	var moveSeen []core.ValueDropEvent
	var dropped core.ValueDropEvent
	var ended []desktop.DragResult
	var mouseUps []core.MouseButtonEvent
	var showSource *core.Signal[bool]
	var deleteSourceOnDrop bool
	var activeSess *desktop.DragSession

	icon := image.NewRGBA(image.Rect(0, 0, 12, 12))

	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		desktop.OpenWindow(cx, desktop.WindowOptions{Title: "Secondary", Width: 300, Height: 200}, func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Width: core.Pt(300), Height: core.Pt(200), Padding: core.All(10)},
				Children: []core.Node{
					core.View{
						TestID: "tabbar",
						Style:  core.Style{Width: core.Pt(200), Height: core.Pt(40)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: core.DragActionMove,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								log = append(log, "enter:"+e.Type)
								enterSeen = append(enterSeen, e)
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								log = append(log, "move:"+e.Type)
								moveSeen = append(moveSeen, e)
							},
							OnValueDragLeave: func(e core.ValueDropEvent) {
								log = append(log, "leave:"+e.Type)
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								log = append(log, "drop:"+e.Type)
								dropped = e
								if deleteSourceOnDrop {
									showSource.Set(false)
								}
							},
						},
					},
					core.View{
						TestID: "wrong-type",
						Style:  core.Style{Width: core.Pt(200), Height: core.Pt(40)},
						Desktop: core.DesktopViewProps{
							DropValueTypes: []string{"term.pane"},
							OnValueDrop: func(core.ValueDropEvent) {
								t.Error("incompatible target should not receive drop")
							},
						},
					},
					core.View{
						TestID: "copy-only",
						Style:  core.Style{Width: core.Pt(200), Height: core.Pt(40)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: core.DragActionCopy,
							OnValueDrop: func(core.ValueDropEvent) {
								t.Error("copy-only target should not accept move-only drag")
							},
						},
					},
				},
			}
		})
		cx.SetMainView(func(cx *core.Scope) core.Node {
			showSource = core.NewSignal(cx, true)
			var down bool
			return core.View{
				Style: core.Style{Width: core.Pt(300), Height: core.Pt(200)},
				Children: []core.Node{
					core.Show{When: showSource.Get, Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID: "tab-source",
							Style:  core.Style{Width: core.Pt(100), Height: core.Pt(40)},
							OnMouseDown: func(e core.MouseButtonEvent) {
								if e.Button == core.MouseButtonLeft {
									down = true
								}
							},
							OnMouseMove: func(core.MouseEvent) {
								if !down {
									return
								}
								down = false
								s, err := desktop.StartDrag(cx, desktop.DragOptions{
									Type:    "term.tab",
									Data:    []byte("tab-7"),
									Value:   tabObj{ID: "tab-7"},
									Actions: desktop.DragActionMove,
									Image:   core.ImageSource{Pixels: icon},
									Hotspot: core.Point{X: 6, Y: 6},
									OnEnd: func(res desktop.DragResult) {
										ended = append(ended, res)
										activeSess = nil
									},
								})
								if err != nil {
									t.Errorf("StartDrag failed: %v", err)
									return
								}
								activeSess = s
							},
							OnMouseUp: func(e core.MouseButtonEvent) {
								down = false
								mouseUps = append(mouseUps, e)
							},
							Children: []core.Node{core.Text{TestID: "tab-label", Content: "Tab 7"}},
						}
					}},
					core.View{
						TestID: "same-window-slot",
						Style:  core.Style{Width: core.Pt(200), Height: core.Pt(40)},
						Desktop: core.DesktopViewProps{
							DropValueTypes:   []string{"term.tab"},
							DropValueActions: core.DragActionMove,
							OnValueDragEnter: func(e core.ValueDropEvent) {
								log = append(log, "same-enter:"+e.Type)
								enterSeen = append(enterSeen, e)
							},
							OnValueDragMove: func(e core.ValueDropEvent) {
								log = append(log, "same-move:"+e.Type)
								moveSeen = append(moveSeen, e)
							},
							OnValueDragLeave: func(e core.ValueDropEvent) {
								log = append(log, "same-leave:"+e.Type)
							},
							OnValueDrop: func(e core.ValueDropEvent) {
								log = append(log, "same-drop:"+e.Type)
								dropped = e
								if deleteSourceOnDrop {
									showSource.Set(false)
								}
							},
						},
					},
				},
			}
		})
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}), nsgotest.Size(300, 200))

	win2 := app.Surface("title:Secondary")

	startGesture := func() *nsgotest.ValueDrag {
		t.Helper()
		app.MouseDown("id:tab-source", core.MouseButtonLeft)
		app.HoverAt("id:tab-source", core.Point{X: 30, Y: 20})
		return app.ValueDrag()
	}

	// 1. Cross-window drag with focus loss mid-drag and source deletion during drop:
	// no synthetic EventMouseUp(Clicks==0), synchronous in-process Value/Data on enter+move+drop,
	// and OnEnd fires once with DragMoved/DragEndCompleted.
	deleteSourceOnDrop = true
	drag := startGesture()
	if drag.Type() != "term.tab" || !bytes.Equal(drag.Data(), []byte("tab-7")) || drag.Actions() != desktop.DragActionMove || drag.Hotspot() != (core.Point{X: 6, Y: 6}) {
		t.Fatalf("unexpected drag metadata: type=%q data=%q actions=%v hotspot=%v", drag.Type(), drag.Data(), drag.Actions(), drag.Hotspot())
	}
	// Window losing focus mid-drag (as on Wayland DnD grab) must NOT emit synthetic MouseUp.
	app.BlurWindow()
	if len(mouseUps) != 0 {
		t.Fatalf("unexpected MouseUp on drag handoff/blur: %+v", mouseUps)
	}

	drag.MoveToPoint(win2, "id:tabbar", core.Point{X: 25, Y: 15})
	drag.MoveToPoint(win2, "id:tabbar", core.Point{X: 80, Y: 15})
	drag.MoveTo(win2, "id:wrong-type") // incompatible type leaves tabbar
	drag.MoveTo(win2, "id:copy-only")  // incompatible action does not enter
	res := drag.DropAt(win2, "id:tabbar", core.Point{X: 120, Y: 20})

	if res != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("DropAt result = %+v, want moved/completed", res)
	}
	wantLog := []string{"enter:term.tab", "move:term.tab", "leave:term.tab", "enter:term.tab", "drop:term.tab", "leave:term.tab"}
	if !slices.Equal(log, wantLog) {
		t.Fatalf("log = %v, want %v", log, wantLog)
	}
	if len(enterSeen) == 0 || enterSeen[0].SessionID != drag.SessionID() || !bytes.Equal(enterSeen[0].Data, []byte("tab-7")) || enterSeen[0].Value != (tabObj{ID: "tab-7"}) || enterSeen[0].Operation != core.DragMoved {
		t.Fatalf("enterSeen[0] = %+v", enterSeen)
	}
	if len(moveSeen) == 0 || moveSeen[0].SessionID != drag.SessionID() || !bytes.Equal(moveSeen[0].Data, []byte("tab-7")) || moveSeen[0].Value != (tabObj{ID: "tab-7"}) {
		t.Fatalf("moveSeen[0] = %+v", moveSeen)
	}
	if dropped.SessionID != drag.SessionID() || dropped.Type != "term.tab" || !bytes.Equal(dropped.Data, []byte("tab-7")) || dropped.Value != (tabObj{ID: "tab-7"}) {
		t.Fatalf("dropped = %+v", dropped)
	}
	if dropped.Position != (core.Point{X: 120, Y: 20}) || dropped.PagePosition != (core.Point{X: 130, Y: 30}) {
		t.Fatalf("dropped coords: local=%v page=%v", dropped.Position, dropped.PagePosition)
	}
	if app.Exists("id:tab-source") {
		t.Fatal("expected tab-source removed during drop")
	}
	if len(mouseUps) != 0 {
		t.Fatalf("synthetic MouseUp leaked: %+v", mouseUps)
	}

	// 2. Same-surface drop (target == nil) deleting source view during drop.
	app.Post(func() { showSource.Set(true) })
	app.Settle()
	log, enterSeen, moveSeen = nil, nil, nil
	dragSame := startGesture()
	dragSame.MoveTo(nil, "id:same-window-slot")
	resSame := dragSame.DropOn(nil, "id:same-window-slot")
	if resSame != (desktop.DragResult{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted}) {
		t.Fatalf("same-surface DropOn = %+v", resSame)
	}
	if !slices.Equal(log, []string{"same-enter:term.tab", "same-drop:term.tab", "same-leave:term.tab"}) {
		t.Fatalf("same-surface log = %v", log)
	}

	// 3. Distinct end reasons: Escape/user Cancel vs DropOutside (NO_TARGET) vs programmatic session.Cancel().
	app.Post(func() { showSource.Set(true) })
	app.Settle()
	deleteSourceOnDrop = false

	log = nil
	dragCancel := startGesture()
	dragCancel.MoveTo(win2, "id:tabbar")
	resCancel := dragCancel.Cancel()
	if resCancel != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled}) {
		t.Fatalf("Cancel result = %+v", resCancel)
	}
	if !slices.Equal(log, []string{"enter:term.tab", "leave:term.tab"}) {
		t.Fatalf("cancel log = %v", log)
	}

	dragOutside := startGesture()
	resOutside := dragOutside.DropOn(win2, "id:wrong-type")
	if resOutside != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) {
		t.Fatalf("wrong-type drop result = %+v, want DragEndNoTarget", resOutside)
	}

	dragAppCancel := startGesture()
	dragAppCancel.MoveTo(win2, "id:tabbar")
	app.Post(func() { activeSess.Cancel() })
	app.Settle()
	if app.ActiveValueDrag() != nil {
		t.Fatal("session.Cancel() left ActiveValueDrag non-nil")
	}

	wantEnded := []desktop.DragResult{
		{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted},
		{Operation: desktop.DragMoved, Reason: desktop.DragEndCompleted},
		{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled},
		{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget},
		{Operation: desktop.DragCancelled, Reason: desktop.DragEndCancelled},
	}
	if !slices.Equal(ended, wantEnded) {
		t.Fatalf("ended = %+v, want %+v", ended, wantEnded)
	}
}

func TestValueDropAncestorFallbackDisabledModalAndCrossProcess(t *testing.T) {
	var parentDrops []core.ValueDropEvent
	var openModal *core.Signal[bool]
	var disabledTarget *core.Signal[bool]
	var startDrag func()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		openModal = core.NewSignal(cx, false)
		disabledTarget = core.NewSignal(cx, false)
		startDrag = func() {
			_, err := desktop.StartDrag(cx, desktop.DragOptions{
				Type: "app.item",
				Data: []byte("x"),
			})
			if err != nil {
				t.Errorf("StartDrag: %v", err)
			}
		}
		return core.View{
			Style: core.Style{Width: core.Pt(300), Height: core.Pt(200)},
			Children: []core.Node{
				core.View{
					TestID:   "parent-target",
					Disabled: disabledTarget.Get,
					Style:    core.Style{Width: core.Pt(200), Height: core.Pt(80)},
					Desktop: core.DesktopViewProps{
						DropValueTypes: []string{"app.item"},
						OnValueDrop:    func(e core.ValueDropEvent) { parentDrops = append(parentDrops, e) },
					},
					Children: []core.Node{
						core.View{
							TestID: "inner-other-type",
							Style:  core.Style{Width: core.Pt(100), Height: core.Pt(40)},
							Desktop: core.DesktopViewProps{
								DropValueTypes: []string{"app.other"},
								OnValueDrop:    func(core.ValueDropEvent) { t.Error("inner other type took drop") },
							},
						},
					},
				},
				core.Show{When: openModal.Get, Then: func(*core.Scope) core.Node {
					return core.Modal{
						Children: []core.Node{core.View{TestID: "modal-body", Style: core.Style{Width: core.Pt(100), Height: core.Pt(50)}}},
					}
				}},
			},
		}
	})

	// Inner target with non-matching type bubbles to parent target accepting app.item (default Copy action).
	app.Post(startDrag)
	app.Settle()
	if res := app.ValueDrag().DropOn(nil, "id:inner-other-type"); res != (desktop.DragResult{Operation: desktop.DragCopied, Reason: desktop.DragEndCompleted}) || len(parentDrops) != 1 {
		t.Fatalf("ancestor fallback: res=%+v drops=%d", res, len(parentDrops))
	}

	// Disabled target rejects drops with DragEndNoTarget.
	disabledTarget.Set(true)
	app.Settle()
	app.Post(startDrag)
	app.Settle()
	if res := app.ValueDrag().DropOn(nil, "id:inner-other-type"); res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) || len(parentDrops) != 1 {
		t.Fatalf("disabled target: res=%+v drops=%d", res, len(parentDrops))
	}

	// Direct cross-process DropValue helper delivers SessionID == 0 and nil Value.
	disabledTarget.Set(false)
	app.Settle()
	app.DropValue("id:inner-other-type", "app.item", []byte("direct"))
	if len(parentDrops) != 2 || parentDrops[1].SessionID != 0 || parentDrops[1].Value != nil || !bytes.Equal(parentDrops[1].Data, []byte("direct")) {
		t.Fatalf("DropValue = %+v", parentDrops)
	}

	// Open modal blocks targets outside the modal.
	openModal.Set(true)
	app.Settle()
	app.Post(startDrag)
	app.Settle()
	if res := app.ValueDrag().DropOn(nil, "id:parent-target"); res != (desktop.DragResult{Operation: desktop.DragCancelled, Reason: desktop.DragEndNoTarget}) || len(parentDrops) != 2 {
		t.Fatalf("modal-blocked drop: res=%+v drops=%d", res, len(parentDrops))
	}
}
