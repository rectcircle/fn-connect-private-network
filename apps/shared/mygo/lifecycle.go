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

func (h *mygoWindowHost) SetActivationPolicy(policy mygo.ActivationPolicy) {
	mygo.App.SetActivationPolicy(policy)
}

func (h *mygoWindowHost) RequestQuit() {
	mygo.App.Quit()
}
