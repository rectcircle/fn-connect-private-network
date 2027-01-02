//go:build darwin

package main

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const nsWindowOcclusionStateVisible = 1 << 1

var (
	selIsVisible      = objc.RegisterName("isVisible")
	selOcclusionState = objc.RegisterName("occlusionState")
	selContentView    = objc.RegisterName("contentView")
	selSubviews       = objc.RegisterName("subviews")
	selIsKindOfClass  = objc.RegisterName("isKindOfClass:")
	selMouseExited    = objc.RegisterName("mouseExited:")
)

// flushOccludedWindowFrame unholds a pending frame on an occluded macOS MyGo
// window without focusing or reordering it.
//
// In MyGo v1.0.0-beta.13, ui.windowHost.holds() returns true when
// !inputDue && !e.inFrame && occluded() (ui/window.go:604-608,671-673;
// internal/darwin/surface.go:683-689). Async c.Post() updates (such as
// slow-stream completion frames or link-reorder IPC replies) do not set
// inputDue, so their frames stay held indefinitely until SurfaceShown or an
// input SurfaceEvent arrives.
//
// Sending mouseExited:nil to MyGoSurfaceView delivers a harmless
// platform.PointerLeave event on the occluded surface (internal/darwin/surface.go:1544-1549),
// which sets inputDue=true and unholds h.held (ui/window.go:628-640) so both
// pixels and the Accessibility tree refresh on the next display tick without
// stealing focus or changing z-order.
func flushOccludedWindowFrame(win *mygo.Window) bool {
	if win == nil || win.IsDestroyed() {
		return false
	}
	nsThread := objc.GetClass("NSThread")
	if nsThread == 0 || !objc.Send[bool](objc.ID(nsThread), selIsMainThread) {
		return false
	}
	nsWin := objc.ID(win.NativeHandle())
	if nsWin == 0 {
		return false
	}
	if !objc.Send[bool](nsWin, selIsVisible) {
		return false
	}
	if objc.Send[uint64](nsWin, selOcclusionState)&nsWindowOcclusionStateVisible != 0 {
		// Window is at least partially visible on screen; normal frames are not held.
		return false
	}
	surfaceView := findDarwinSurfaceView(nsWin)
	if surfaceView == 0 {
		return false
	}
	objc.Send[objc.ID](surfaceView, selMouseExited, objc.ID(0))
	return true
}

func findDarwinSurfaceView(nsWin objc.ID) objc.ID {
	if nsWin == 0 {
		return 0
	}
	contentView := objc.Send[objc.ID](nsWin, selContentView)
	if contentView == 0 {
		return 0
	}
	surfaceCls := objc.GetClass("MyGoSurfaceView")
	if surfaceCls == 0 {
		return 0
	}
	if objc.Send[bool](contentView, selIsKindOfClass, uintptr(surfaceCls)) {
		return contentView
	}
	subviews := objc.Send[objc.ID](contentView, selSubviews)
	if subviews == 0 {
		return 0
	}
	n := objc.Send[uint64](subviews, selCount)
	for i := uint64(0); i < n; i++ {
		v := objc.Send[objc.ID](subviews, selObjectAtIndex, i)
		if v != 0 && objc.Send[bool](v, selIsKindOfClass, uintptr(surfaceCls)) {
			return v
		}
	}
	return 0
}
