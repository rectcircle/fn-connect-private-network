//go:build darwin

package main

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestDarwinTrayMenuCheckboxSync(t *testing.T) {
	ctrl := &mygoTrayController{
		tr: func(s string) string { return s },
	}
	check := func(st trayState, wantChecked bool, wantPrimary string) {
		t.Helper()
		menu := ctrl.buildMenu(st)
		item := menu.ItemByID("autostart")
		if item == nil {
			t.Fatal("missing autostart item")
		}
		if item.Type != mygo.MenuItemCheckbox {
			t.Fatalf("autostart item type = %q, want %q", item.Type, mygo.MenuItemCheckbox)
		}
		if item.IsChecked() != wantChecked {
			t.Fatalf("autostart IsChecked() = %v, want %v", item.IsChecked(), wantChecked)
		}
		primary := menu.ItemByID("primary")
		if primary == nil || primary.Label != wantPrimary {
			t.Fatalf("primary item = %+v, want label %q", primary, wantPrimary)
		}
	}

	check(trayState{PrimaryLabel: "断开连接", AutoStartEnabled: false}, false, "断开连接")
	check(trayState{PrimaryLabel: "断开连接", AutoStartEnabled: true}, true, "断开连接")
	check(trayState{PrimaryLabel: "断开连接", AutoStartEnabled: false}, false, "断开连接")
	check(trayState{PrimaryLabel: "连接", AutoStartEnabled: false}, false, "连接")
}

// TestDarwinGUIAutoStartTrayAXProbe verifies E2E-P1-07 against the real macOS
// NSStatusItem NSMenu using the native Accessibility (AXUIElement) API and an
// isolated in-process fake IPC daemon. Enable with FNCPN_GUI_AX_PROBE=1 in an
// Aqua GUI session that has Accessibility permission.
func TestDarwinGUIAutoStartTrayAXProbe(t *testing.T) {
	if os.Getenv("FNCPN_GUI_AX_PROBE") != "1" {
		t.Skip("set FNCPN_GUI_AX_PROBE=1 in an Aqua GUI session to run the native macOS AX tray probe")
	}

	plistPath, err := macOSAutoStartPlistPath()
	if err != nil {
		t.Fatalf("resolve autostart plist path: %v", err)
	}
	// Preserve any pre-existing user plist so we never pollute host state.
	origPlist, origErr := os.ReadFile(plistPath)
	_ = os.Remove(plistPath)
	t.Cleanup(func() {
		if origErr == nil {
			_ = os.WriteFile(plistPath, origPlist, 0o600)
		} else {
			_ = os.Remove(plistPath)
		}
	})

	tmpDir := t.TempDir()
	// macOS Unix domain socket paths are capped at 104 bytes; use /tmp for the socket.
	sockDir, err := os.MkdirTemp("/tmp", "fncpn-ax-*")
	if err != nil {
		t.Fatalf("create socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "p.sock")

	// Start minimal isolated IPC daemon serving status/diagnose/watch/settings.
	var mu sync.Mutex
	curState := model.ClientDirect
	curPath := "ipv6"
	var watchChans []chan model.ClientStatus

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer ln.Close()

	writeFrame := func(c net.Conn, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(b)))
		if _, err := c.Write(hdr[:]); err != nil {
			return err
		}
		_, err = c.Write(b)
		return err
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				for {
					var hdr [4]byte
					if _, err := io.ReadFull(c, hdr[:]); err != nil {
						return
					}
					n := binary.BigEndian.Uint32(hdr[:])
					buf := make([]byte, n)
					if _, err := io.ReadFull(c, buf); err != nil {
						return
					}
					var req struct {
						ID     string `json:"id"`
						Method string `json:"method"`
					}
					if err := json.Unmarshal(buf, &req); err != nil {
						return
					}
					mu.Lock()
					st := model.ClientStatus{State: curState, Path: curPath}
					mu.Unlock()
					switch req.Method {
					case client.MethodStatus:
						_ = writeFrame(c, map[string]any{"id": req.ID, "ok": true, "result": st})
					case client.MethodDiagnose:
						diag := model.ClientDiagnostics{
							Status:        st,
							FNID:          "probe-nas",
							Username:      "alice",
							Administrator: true,
						}
						_ = writeFrame(c, map[string]any{"id": req.ID, "ok": true, "result": diag})
					case client.MethodWatchStatus:
						ch := make(chan model.ClientStatus, 4)
						mu.Lock()
						watchChans = append(watchChans, ch)
						mu.Unlock()
						_ = writeFrame(c, map[string]any{"id": req.ID, "ok": true, "stream": true, "result": st})
						for next := range ch {
							if err := writeFrame(c, map[string]any{"id": req.ID, "ok": true, "stream": true, "result": next}); err != nil {
								return
							}
						}
						return
					case client.MethodLinkSettings:
						_ = writeFrame(c, map[string]any{"id": req.ID, "ok": true, "result": client.LinkSettings{FNID: "probe-nas", Links: client.DefaultLinkPreferences()}})
					case "entry-selection":
						_ = writeFrame(c, map[string]any{"id": req.ID, "ok": true, "result": client.EntrySelectionView{Mode: "auto"}})
					case "cloudflare-entry":
						_ = writeFrame(c, map[string]any{"id": req.ID, "ok": true, "result": client.CloudflareEntryStatus{}})
					default:
						_ = writeFrame(c, map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
					}
				}
			}(conn)
		}
	}()

	pushStatus := func(st model.ClientStatus) {
		mu.Lock()
		curState = st.State
		curPath = st.Path
		chs := append([]chan model.ClientStatus(nil), watchChans...)
		mu.Unlock()
		for _, ch := range chs {
			select {
			case ch <- st:
			default:
			}
		}
	}

	// Build real GUI binary and native Swift AX probe.
	appBin := filepath.Join(tmpDir, "fncpn-probe")
	buildCmd := exec.Command("go", "build", "-o", appBin, ".")
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build app binary: %v\n%s", err, string(out))
	}

	probeSrc := filepath.Join(tmpDir, "ax_probe.swift")
	probeBin := filepath.Join(tmpDir, "ax_probe")
	const swiftCode = `import Cocoa
import ApplicationServices

let pid = pid_t(CommandLine.arguments[1])!
let cmd = CommandLine.arguments[2]
let app = AXUIElementCreateApplication(pid)

func attr(_ el: AXUIElement, _ name: String) -> AnyObject? {
    var val: AnyObject?
    return AXUIElementCopyAttributeValue(el, name as CFString, &val) == .success ? val : nil
}
func children(_ el: AXUIElement) -> [AXUIElement] {
    return (attr(el, kAXChildrenAttribute) as? [AXUIElement]) ?? []
}
func walk(_ el: AXUIElement, fn: (AXUIElement) -> Void) {
    fn(el)
    for c in children(el) { walk(c, fn: fn) }
}

if cmd == "open-settings" {
    for w in (attr(app, kAXWindowsAttribute) as? [AXUIElement]) ?? [] {
        walk(w) { el in
            if (attr(el, kAXRoleAttribute) as? String) == "AXButton" && (attr(el, kAXTitleAttribute) as? String) == "设置" {
                _ = AXUIElementPerformAction(el, kAXPressAction as CFString)
            }
        }
    }
} else if cmd == "toggle-switch" {
    for w in (attr(app, kAXWindowsAttribute) as? [AXUIElement]) ?? [] {
        if ((attr(w, kAXTitleAttribute) as? String) ?? "").contains("设置") {
            var done = false
            walk(w) { el in
                if done { return }
                let role = (attr(el, kAXRoleAttribute) as? String) ?? ""
                let sub = (attr(el, kAXSubroleAttribute) as? String) ?? ""
                if role == "AXCheckBox" || sub == "AXSwitch" {
                    _ = AXUIElementPerformAction(el, kAXPressAction as CFString)
                    usleep(150_000)
                    print("SWITCH_VAL=\(attr(el, kAXValueAttribute) ?? "nil" as AnyObject)")
                    done = true
                }
            }
        }
    }
} else if cmd == "dump-tray" {
    if let bar = attr(app, "AXExtrasMenuBar") {
        for item in children(bar as! AXUIElement) {
            DispatchQueue.global().async { _ = AXUIElementPerformAction(item, kAXPressAction as CFString) }
            usleep(350_000)
            for m in children(item) {
                for mi in children(m) {
                    let title = (attr(mi, kAXTitleAttribute) as? String) ?? ""
                    let mark = (attr(mi, "AXMenuItemMarkChar") as? String) ?? ""
                    if !title.isEmpty { print("ITEM|\(title)|\(mark)") }
                }
                _ = AXUIElementPerformAction(m, kAXCancelAction as CFString)
            }
            usleep(250_000)
        }
    }
}
`
	if err := os.WriteFile(probeSrc, []byte(swiftCode), 0o600); err != nil {
		t.Fatalf("write swift probe: %v", err)
	}
	if out, err := exec.Command("swiftc", "-O", probeSrc, "-o", probeBin).CombinedOutput(); err != nil {
		t.Fatalf("compile swift probe: %v\n%s", err, string(out))
	}

	mountedSnapPath := filepath.Join(tmpDir, "mounted_menu.json")
	appCmd := exec.Command(appBin)
	appCmd.Env = append(os.Environ(),
		"FNCPN_CLIENT_SOCKET="+sockPath,
		"FNCPN_LANG=zh-Hans",
		"FNCPN_TRAY_PROBE_OUT="+mountedSnapPath,
	)
	if err := appCmd.Start(); err != nil {
		t.Fatalf("start app binary: %v", err)
	}
	t.Cleanup(func() {
		_ = appCmd.Process.Kill()
		_, _ = appCmd.Process.Wait()
	})
	pidStr := strconv.Itoa(appCmd.Process.Pid)
	runProbe := func(cmd string) string {
		t.Helper()
		out, err := exec.Command(probeBin, pidStr, cmd).CombinedOutput()
		if err != nil {
			t.Fatalf("probe %s failed: %v\n%s", cmd, err, string(out))
		}
		return string(out)
	}
	assertPassiveObjC := func(stage, title string, wantState int64) {
		t.Helper()
		raw, err := os.ReadFile(mountedSnapPath)
		if err != nil {
			t.Fatalf("[%s] read passive ObjC mounted menu snapshot: %v", stage, err)
		}
		var snap darwinMountedMenuSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatalf("[%s] parse passive ObjC mounted menu snapshot: %v", stage, err)
		}
		if snap.ItemCount == 0 {
			t.Fatalf("[%s] passive ObjC mounted NSMenu has 0 items (not eagerly populated)", stage)
		}
		for _, it := range snap.Items {
			if it.Title == title {
				if it.State != wantState {
					t.Fatalf("[%s] passive ObjC NSMenuItem %q state = %d, want %d (snap=%+v)", stage, title, it.State, wantState, snap)
				}
				return
			}
		}
		t.Fatalf("[%s] passive ObjC NSMenu missing item %q (snap=%+v)", stage, title, snap)
	}
	assertTrayItem := func(out, title, wantMark string) {
		t.Helper()
		wantLine := "ITEM|" + title + "|" + wantMark
		if !strings.Contains(out, wantLine) {
			t.Fatalf("expected tray item %q in:\n%s", wantLine, out)
		}
	}

	time.Sleep(1500 * time.Millisecond)
	// Channel 1 (passive ObjC without opening menu) + Channel 2 (AX open-menu).
	assertPassiveObjC("initial", "开机自启", 0)
	assertTrayItem(runProbe("dump-tray"), "开机自启", "")

	runProbe("open-settings")
	time.Sleep(1000 * time.Millisecond)

	// Toggle ON -> plist exists, both passive ObjC state=1 and AX mark="✓".
	runProbe("toggle-switch")
	time.Sleep(700 * time.Millisecond)
	if _, err := os.Stat(plistPath); err != nil {
		t.Fatalf("expected autostart plist created: %v", err)
	}
	assertPassiveObjC("toggle-on", "开机自启", 1)
	assertTrayItem(runProbe("dump-tray"), "开机自启", "✓")

	// Toggle OFF -> plist removed, both passive ObjC state=0 and AX mark="".
	runProbe("toggle-switch")
	time.Sleep(700 * time.Millisecond)
	if _, err := os.Stat(plistPath); !os.IsNotExist(err) {
		t.Fatalf("expected autostart plist removed, err=%v", err)
	}
	assertPassiveObjC("toggle-off", "开机自启", 0)
	assertTrayItem(runProbe("dump-tray"), "开机自启", "")

	// Trigger tray rebuild via status transition -> both passive ObjC and AX show "连接" + autostart OFF.
	pushStatus(model.ClientStatus{State: model.ClientPaused})
	time.Sleep(800 * time.Millisecond)
	assertPassiveObjC("paused-rebuild-primary", "连接", 0)
	assertPassiveObjC("paused-rebuild-autostart", "开机自启", 0)
	rebuilt := runProbe("dump-tray")
	assertTrayItem(rebuilt, "连接", "")
	assertTrayItem(rebuilt, "开机自启", "")
}
