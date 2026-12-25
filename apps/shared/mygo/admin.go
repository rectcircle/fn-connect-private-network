package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

// adminWindowController abstracts the admin WebView window so URL validation,
// auth-expired fallback, and lifecycle transitions can be tested headlessly.
type adminWindowController interface {
	Open(targetURL string) error
	Close()
	IsOpen() bool
}

// validateAdminURL enforces the local loopback proxy contract shared with
// internal/client/adminproxy.go, apps/shared/wails/app.go, and
// apps/shared/fyne/view.go:
//   - HTTPS + pinned ISRG Root X1 verification stays inside the Go daemon.
//   - The WebView only connects to the authenticated 127.0.0.1 HTTP proxy.
func validateAdminURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		return nil, fmt.Errorf("管理代理地址无效")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("管理代理地址无效")
	}
	if u.Path != "" && u.Path != "/app/fncpn" && !strings.HasPrefix(u.Path, "/app/fncpn/") {
		return nil, fmt.Errorf("管理代理地址无效")
	}
	return u, nil
}

type mygoAdminWindow struct {
	tr        func(string) string
	onClosed  func()
	anchorPos func() (x, y int, ok bool)

	mu  sync.Mutex
	win *mygo.Window
}

func newMyGoAdminWindow(tr func(string) string, onClosed func(), anchorPos ...func() (int, int, bool)) *mygoAdminWindow {
	var posFn func() (int, int, bool)
	if len(anchorPos) > 0 {
		posFn = anchorPos[0]
	}
	return &mygoAdminWindow{
		tr:        tr,
		onClosed:  onClosed,
		anchorPos: posFn,
	}
}

func resolveAdminAnchor(anchorPos func() (int, int, bool)) *mygo.Point {
	if anchorPos == nil {
		return nil
	}
	x, y, ok := anchorPos()
	if !ok {
		return nil
	}
	return &mygo.Point{X: x, Y: y}
}

func adminWindowOptions(title, targetURL string, session *mygo.Session) mygo.WindowOptions {
	return adminWindowOptionsWithAnchor(title, targetURL, session, nil)
}

func adminWindowOptionsWithAnchor(title, targetURL string, session *mygo.Session, anchor *mygo.Point) mygo.WindowOptions {
	opts := mygo.WindowOptions{
		Title:     title,
		Width:     1000,
		Height:    720,
		MinWidth:  640,
		MinHeight: 480,
		StateKey:  "admin",
		URL:       targetURL,
		Page: mygo.PageOptions{
			Session:   session,
			Untrusted: true,
		},
	}
	if anchor != nil {
		// Position explicitly at the main window's current origin and clear
		// StateKey so persisted bounds from a previous session do not override it.
		p := *anchor
		opts.Position = &p
		opts.StateKey = ""
	}
	return opts
}

func adminURLOrigin(u *url.URL) string {
	if u == nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func adminNavigationAllowed(rawURL, expectedOrigin string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.EqualFold(trimmed, "about:blank") {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Scheme, "blob") {
		u, err = url.Parse(u.Opaque)
		if err != nil {
			return false
		}
	}
	return expectedOrigin != "" && adminURLOrigin(u) == expectedOrigin
}

// Open opens (or reloads with a fresh ephemeral session) the dedicated admin
// WebView window. Using NewEphemeralSession() + Untrusted: true guarantees:
//  1. Session isolation: in-memory website data store (non-persistent on disk,
//     isolated from system browsers and wiped when the window closes).
//  2. Sandbox isolation: no Go/MyGo JS bridge exposed to remote NAS content,
//     and cross-origin navigation is blocked by our explicit OnWillNavigate
//     handler.
//
// Registering OnWillNavigate before calling LoadURL is required because
// AdminProxy redirects the bootstrap URL (?fncpn_proxy=...) with HTTP 303 to
// /app/fncpn before any document commits; without OnWillNavigate, MyGo's
// default untrusted navigation guard compares the 303 target against an empty
// uncommitted origin ("") and cancels the navigation, leaving a blank window.
func (w *mygoAdminWindow) Open(targetURL string) error {
	parsed, err := validateAdminURL(targetURL)
	if err != nil {
		return fmt.Errorf("%s", w.tr(err.Error()))
	}
	expectedOrigin := adminURLOrigin(parsed)

	w.mu.Lock()
	prev := w.win
	w.win = nil
	w.mu.Unlock()
	if prev != nil {
		prev.Close()
	}

	anchor := resolveAdminAnchor(w.anchorPos)
	ephemeral := mygo.NewEphemeralSession()
	win := mygo.NewWindow(adminWindowOptionsWithAnchor(w.tr("FnCPN 管理后台"), "", ephemeral, anchor))
	if anchor != nil {
		win.SetPosition(anchor.X, anchor.Y)
	}
	if icon := loadEmbeddedAppIcon(); len(icon) > 0 {
		if err := win.SetIcon(icon); err != nil {
			appLogger().Warn("set window icon failed", "window", "admin", "err", err)
		}
	}
	win.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !adminNavigationAllowed(e.URL, expectedOrigin) {
			appLogger().Warn("admin navigation blocked", "target_url", sanitizeLogURL(e.URL), "expected_origin", expectedOrigin)
			e.PreventDefault()
		}
	})
	if loadErr := win.Page().LoadURL(parsed.String()); loadErr != nil {
		win.Close()
		return loadErr
	}

	w.mu.Lock()
	w.win = win
	w.mu.Unlock()

	win.OnClosed(func() {
		w.mu.Lock()
		if w.win == win {
			w.win = nil
		}
		w.mu.Unlock()
		if w.onClosed != nil {
			w.onClosed()
		}
	})

	mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	win.Show()
	win.Focus()
	mygo.App.Focus()
	return nil
}

func (w *mygoAdminWindow) Close() {
	w.mu.Lock()
	win := w.win
	w.win = nil
	w.mu.Unlock()
	if win != nil {
		win.Close()
	}
}

func (w *mygoAdminWindow) IsOpen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.win != nil
}
