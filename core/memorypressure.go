package core

import (
	"runtime/debug"
	"slices"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

type memoryPressureHandler struct {
	owner *Scope
	fn    func(MemoryPressure)
}

// freeOSMemory is a test hook around runtime/debug.FreeOSMemory.
var freeOSMemory = debug.FreeOSMemory

// OnMemoryPressure calls fn on the engine goroutine when the system reports
// memory pressure, until the current owner is disposed. After every registered
// handler returns, NSGo drops its own rebuildable caches (such as the canvas
// image cache and idle decoded sounds) and runs runtime/debug.FreeOSMemory.
func (cx *Scope) OnMemoryPressure(fn func(MemoryPressure)) {
	if fn == nil {
		return
	}
	owner := cx.current()
	if owner.Disposed() {
		return
	}
	rt := cx.rt
	h := &memoryPressureHandler{owner: owner, fn: fn}
	rt.memoryPressures = append(rt.memoryPressures, h)
	owner.addCleanup(func() {
		rt.memoryPressures = slices.DeleteFunc(rt.memoryPressures, func(o *memoryPressureHandler) bool { return o == h })
	})
}

func (rt *runtime) memoryPressure(t *Tree, level MemoryPressure) {
	for _, h := range slices.Clone(rt.memoryPressures) {
		if h.owner.Disposed() {
			continue
		}
		t.within(h.owner, func() { h.fn(level) })
	}
	rt.trimMemory(level)
}

func (rt *runtime) trimMemory(level MemoryPressure) {
	rt.classCache.Clear()
	rt.resolvedClasses.Clear()
	rt.templates.Clear()
	rt.styles.clear()
	rt.layoutStyles.clear()
	rt.viewStyles.Clear()
	rt.textFieldCache.Clear()
	rt.iconDrawings.Clear()
	rt.textIconDrawings.Clear()
	rt.audio.trimMemory()
	item := driver.MountItem{Kind: driver.ItemTrimMemory, Count: uint32(level)}
	if rt.tree != nil {
		rt.tree.commands = append(rt.tree.commands, item)
		rt.tree.changed = true
	}
	for _, s := range rt.surfaces {
		if s != nil && s != rt.tree && !s.closed {
			s.commands = append(s.commands, item)
			s.changed = true
		}
	}
	freeOSMemory()
}
