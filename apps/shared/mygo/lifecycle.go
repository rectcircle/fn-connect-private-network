package main

import (
	"sync"

	"github.com/egoist/mygo"
)

// windowHost abstracts the desktop window and macOS activation policy so close-
// to-tray, re-activation, and explicit quit can be unit-tested headlessly.
type windowHost interface {
	ShowWindow()
	HideWindow()
	SetActivationPolicy(policy mygo.ActivationPolicy)
	RequestQuit()
}

type mygoWindowHost struct {
	mu  sync.RWMutex
	win *mygo.Window
}

func newMyGoWindowHost(win *mygo.Window) *mygoWindowHost {
	return &mygoWindowHost{win: win}
}

func (h *mygoWindowHost) setWindow(win *mygo.Window) {
	h.mu.Lock()
	h.win = win
	h.mu.Unlock()
}

func (h *mygoWindowHost) ShowWindow() {
	h.mu.RLock()
	win := h.win
	h.mu.RUnlock()
	if win != nil {
		win.Show()
		win.Focus()
	}
	mygo.App.Focus()
}

func (h *mygoWindowHost) HideWindow() {
	h.mu.RLock()
	win := h.win
	h.mu.RUnlock()
	if win != nil {
		win.Hide()
	}
}

// WindowPosition returns the main window's current top-left origin so child
// windows (such as the admin WebView) can open at the main window's location.
func (h *mygoWindowHost) WindowPosition() (x, y int, ok bool) {
	h.mu.RLock()
	win := h.win
	h.mu.RUnlock()
	if win == nil || win.IsDestroyed() {
		return 0, 0, false
	}
	x, y = win.Position()
	return x, y, true
}

func (h *mygoWindowHost) SetActivationPolicy(policy mygo.ActivationPolicy) {
	mygo.App.SetActivationPolicy(policy)
}

func (h *mygoWindowHost) RequestQuit() {
	mygo.App.Quit()
}
