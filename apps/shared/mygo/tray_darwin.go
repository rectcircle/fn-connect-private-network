//go:build darwin

package main

import (
	"encoding/json"
	"os"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

const trayAutosaveID = "cn.rectcircle.fncpn.tray"

var (
	selSharedApplication = objc.RegisterName("sharedApplication")
	selIsMainThread      = objc.RegisterName("isMainThread")
	selWindows           = objc.RegisterName("windows")
	selCount             = objc.RegisterName("count")
	selObjectAtIndex     = objc.RegisterName("objectAtIndex:")
	selRespondsToSel     = objc.RegisterName("respondsToSelector:")
	selStatusItem        = objc.RegisterName("statusItem")
	selAutosaveName      = objc.RegisterName("autosaveName")
	selUTF8String        = objc.RegisterName("UTF8String")
	selMenu              = objc.RegisterName("menu")
	selDelegate          = objc.RegisterName("delegate")
	selMenuNeedsUpdate   = objc.RegisterName("menuNeedsUpdate:")
	selNumberOfItems     = objc.RegisterName("numberOfItems")
	selItemAtIndex       = objc.RegisterName("itemAtIndex:")
	selTitle             = objc.RegisterName("title")
	selState             = objc.RegisterName("state")
	selSetState          = objc.RegisterName("setState:")
)

type darwinMountedMenuItem struct {
	Title string `json:"title"`
	State int64  `json:"state"`
}

type darwinMountedMenuSnapshot struct {
	ItemCount int64                   `json:"itemCount"`
	Items     []darwinMountedMenuItem `json:"items"`
}

func objcStringToGo(nsStr objc.ID) string {
	if nsStr == 0 {
		return ""
	}
	ptr := objc.Send[*byte](nsStr, selUTF8String)
	if ptr == nil {
		return ""
	}
	s := unsafe.Slice(ptr, 4096)
	for i, b := range s {
		if b == 0 {
			return string(s[:i])
		}
	}
	return string(s)
}

func findDarwinStatusItem(autosaveName string) objc.ID {
	nsThread := objc.GetClass("NSThread")
	if nsThread == 0 || !objc.Send[bool](objc.ID(nsThread), selIsMainThread) {
		return 0
	}
	nsAppCls := objc.GetClass("NSApplication")
	if nsAppCls == 0 {
		return 0
	}
	nsApp := objc.Send[objc.ID](objc.ID(nsAppCls), selSharedApplication)
	if nsApp == 0 {
		return 0
	}
	wins := objc.Send[objc.ID](nsApp, selWindows)
	if wins == 0 {
		return 0
	}
	n := objc.Send[uint64](wins, selCount)
	var fallback objc.ID
	for i := uint64(0); i < n; i++ {
		w := objc.Send[objc.ID](wins, selObjectAtIndex, i)
		if w == 0 || !objc.Send[bool](w, selRespondsToSel, selStatusItem) {
			continue
		}
		si := objc.Send[objc.ID](w, selStatusItem)
		if si == 0 {
			continue
		}
		if fallback == 0 {
			fallback = si
		}
		if autosaveName == "" {
			return si
		}
		if objcStringToGo(objc.Send[objc.ID](si, selAutosaveName)) == autosaveName {
			return si
		}
	}
	return fallback
}

// snapshotDarwinMountedMenu passively reads the mounted NSMenu directly via
// ObjC without opening the menu.
func snapshotDarwinMountedMenu(nsMenu objc.ID) darwinMountedMenuSnapshot {
	if nsMenu == 0 {
		return darwinMountedMenuSnapshot{}
	}
	total := objc.Send[int64](nsMenu, selNumberOfItems)
	snap := darwinMountedMenuSnapshot{
		ItemCount: total,
		Items:     make([]darwinMountedMenuItem, 0, total),
	}
	for i := int64(0); i < total; i++ {
		item := objc.Send[objc.ID](nsMenu, selItemAtIndex, i)
		if item == 0 {
			continue
		}
		title := objcStringToGo(objc.Send[objc.ID](item, selTitle))
		if title == "" {
			continue
		}
		snap.Items = append(snap.Items, darwinMountedMenuItem{
			Title: title,
			State: objc.Send[int64](item, selState),
		})
	}
	return snap
}

// syncPlatformTrayMenu eagerly populates the NSStatusItem's mounted NSMenu via
// MyGo's menuNeedsUpdate: delegate and reconciles the checkbox item's
// NSControlStateValue so both passive ObjC reads (without opening the menu)
// and user menu opens always observe the authoritative state.
func syncPlatformTrayMenu(autosaveName, autoStartLabel string, autoStartChecked bool) {
	si := findDarwinStatusItem(autosaveName)
	if si == 0 {
		return
	}
	nsMenu := objc.Send[objc.ID](si, selMenu)
	if nsMenu == 0 {
		return
	}
	delegate := objc.Send[objc.ID](nsMenu, selDelegate)
	if delegate != 0 && objc.Send[bool](delegate, selRespondsToSel, selMenuNeedsUpdate) {
		objc.Send[objc.ID](delegate, selMenuNeedsUpdate, nsMenu)
	}
	if autoStartLabel != "" {
		wantState := int64(0)
		if autoStartChecked {
			wantState = 1
		}
		count := objc.Send[int64](nsMenu, selNumberOfItems)
		for i := int64(0); i < count; i++ {
			item := objc.Send[objc.ID](nsMenu, selItemAtIndex, i)
			if item == 0 {
				continue
			}
			if objcStringToGo(objc.Send[objc.ID](item, selTitle)) == autoStartLabel {
				objc.Send[objc.ID](item, selSetState, wantState)
				break
			}
		}
	}
	if outPath := os.Getenv("FNCPN_TRAY_PROBE_OUT"); outPath != "" {
		if raw, err := json.Marshal(snapshotDarwinMountedMenu(nsMenu)); err == nil {
			_ = os.WriteFile(outPath, raw, 0o600)
		}
	}
}
