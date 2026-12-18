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
	tr       func(string) string
	onClosed func()

	mu  sync.Mutex
	win *mygo.Window
}

func newMyGoAdminWindow(tr func(string) string, onClosed func()) *mygoAdminWindow {
	return &mygoAdminWindow{
		tr:       tr,
		onClosed: onClosed,
	}
}

func adminWindowOptions(title, targetURL string, session *mygo.Session) mygo.WindowOptions {
	return mygo.WindowOptions{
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
}

// Open opens (or reloads with a fresh ephemeral session) the dedicated admin
// WebView window. Using NewEphemeralSession() + Untrusted: true guarantees:
//  1. Session isolation: in-memory website data store (non-persistent on disk,
//     isolated from system browsers and wiped when the window closes).
//  2. Sandbox isolation: no Go/MyGo JS bridge exposed to remote NAS content,
//     and cross-origin navigation is blocked by default.
func (w *mygoAdminWindow) Open(targetURL string) error {
	if _, err := validateAdminURL(targetURL); err != nil {
		return fmt.Errorf("%s", w.tr(err.Error()))
	}

	w.mu.Lock()
	prev := w.win
	w.win = nil
	w.mu.Unlock()
	if prev != nil {
		prev.Close()
	}

	ephemeral := mygo.NewEphemeralSession()
	win := mygo.NewWindow(adminWindowOptions(w.tr("FnCPN 管理后台"), targetURL, ephemeral))
	if icon := loadEmbeddedAppIcon(); len(icon) > 0 {
		_ = win.SetIcon(icon)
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
