package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	clientcore "github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Reply preserves structured daemon failures, including access-code and OTP challenges.
type Reply struct {
	Result map[string]any `json:"result,omitempty"`
	Error  *model.Error   `json:"error,omitempty"`
}
type App struct {
	settingsWindow     bool
	ctx                context.Context
	speedCancel        context.CancelFunc
	cancel             context.CancelFunc
	client             ipc.Client
	mu                 sync.Mutex
	started            bool
	pendingURL         string
	domReady           bool
	privilegedNotified bool
	startupError       string
	smokeResult        string
	quitting           bool
	startupContext     context.Context
	startupCancel      context.CancelFunc
	startupDone        chan struct{}
}

var desktopApp *App

func NewApp() *App {
	return &App{client: ipc.Client{SocketPath: uiSocketPath()}}
}
func (a *App) startup(ctx context.Context) {
	a.ctx, a.cancel = context.WithCancel(ctx)
	a.startupContext, a.startupCancel = context.WithCancel(a.ctx)
	a.startupDone = make(chan struct{})
	desktopApp = a
	if a.settingsWindow {
		close(a.startupDone)
		return
	}
	nativeInit()
	// Package smoke tests never start services or request privileges.
	if a.smokeResult != "" {
		close(a.startupDone)
		return
	}
	go func() {
		if err := a.startDaemon(); err != nil && a.startupContext.Err() == nil {
			a.mu.Lock()
			a.startupError = err.Error()
			a.mu.Unlock()
			runtime.EventsEmit(a.ctx, "daemon-error", err.Error())
		}
		close(a.startupDone)
		a.watch()
	}()
}
func (a *App) ready(context.Context) {
	if a.smokeResult != "" || a.settingsWindow {
		return
	}
	for _, arg := range platformArguments() {
		a.handleURL(arg)
	}
}

// Ready is called only after vanilla JS has registered its event listeners.
// DOM-ready alone is too early for initial Linux URL scheme activation.
func (a *App) Ready() {
	if a.smokeResult != "" {
		a.finishSmoke()
		return
	}
	a.mu.Lock()
	a.domReady = true
	pending := a.pendingURL
	a.pendingURL = ""
	a.mu.Unlock()
	if pending != "" {
		a.handleURL(pending)
	}
}

func (a *App) shutdown(context.Context) {
	a.cancel()
	a.mu.Lock()
	started := a.started
	a.mu.Unlock()
	if started {
		a.stopPlatformDaemon()
	}

	if !a.settingsWindow {
		nativeDispose()
	}
}
func (a *App) startDaemon() error {
	if uiPlatform() == "linux" {
		return a.startPlatformDaemon()
	}
	conn, err := net.DialTimeout("unix", a.client.SocketPath, time.Second)
	if err == nil {
		conn.Close()
		return nil
	}
	return a.startPlatformDaemon()
}

var allowedMethods = map[string]bool{"cloudflare-entry": true, "cloudflare-entry-report": true, "cloudflare-entry-candidates": true, "entry-selection": true, "cloudflare-address": true, "prepare-cloudflare-entry": true, "prepare-entry-application": true, "set-cloudflare-entry": true, "measurement-preview": true, "link-settings": true, "set-link-settings": true, "build-info": true, "diagnose": true, "status": true, "connect": true, "disconnect": true, "retry": true, "continue-remote": true, "authorization-begin": true, "authorization-cancel": true, "authorize-native": true, "detect-access-code": true}

func (a *App) Call(method string, params map[string]any) Reply {
	a.mu.Lock()
	quitting := a.quitting
	a.mu.Unlock()
	if quitting {
		return Reply{Error: model.NewError(model.ErrorFailedPrecondition, "client is exiting", false)}
	}
	if a.smokeResult != "" {
		return Reply{Error: model.NewError(model.ErrorUnavailable, "UI smoke test runs without client services", false)}
	}
	if !allowedMethods[method] {
		return Reply{Error: model.NewError(model.ErrorInvalidArgument, "unsupported UI operation", false)}
	}
	client := a.client
	client.Timeout = clientcore.LocalOperationTimeout(method)

	var result map[string]any
	if err := client.Call(a.ctx, method, params, &result); err != nil {
		return Reply{Error: model.PublicError(err)}
	}
	if method == "diagnose" {
		if available, ok := result["privilegedAvailable"].(bool); ok && !available {
			a.mu.Lock()
			notify := !a.privilegedNotified
			a.privilegedNotified = true
			a.mu.Unlock()
			if notify {
				nativeNotifyRoot()
			}
		}
	}
	return Reply{Result: result}
}
func (a *App) watch() {
	var generation uint64
	for a.ctx.Err() == nil {
		var result struct {
			Generation uint64 `json:"generation"`
		}
		client := a.client
		client.Timeout = 310 * time.Second
		err := client.Call(a.ctx, "watch-client-status", map[string]any{"after": generation}, &result)
		if err == nil {
			generation = result.Generation
			runtime.EventsEmit(a.ctx, "status-changed")
		}
		if err != nil {
			generation = 0
			select {
			case <-a.ctx.Done():
				return
			case <-time.After(2 * time.Second):
				runtime.EventsEmit(a.ctx, "status-changed")
			}
		}
	}
}
func (a *App) Info() map[string]any {
	a.mu.Lock()
	startupError := a.startupError
	a.mu.Unlock()
	return map[string]any{"startupError": startupError, "version": version.Current, "commit": version.Revision, "autoStart": nativeAutoStart(), "language": nativeLanguage(), "symbols": nativeSymbols(), "platform": uiPlatform(), "settingsWindow": a.settingsWindow}
}
func (a *App) SetAutoStart(enabled bool) string { return nativeSetAutoStart(enabled) }
func (a *App) UpdateTray(state, title, action string, needsLogin, busy bool) {
	nativeTray(state, title, action, needsLogin, busy)
}
func (a *App) OpenSettings() Reply {
	if uiPlatform() == "linux" && !a.settingsWindow {
		executable, err := os.Executable()
		if err != nil {
			return Reply{Error: model.PublicError(err)}
		}
		command := exec.CommandContext(a.ctx, executable, "--settings")
		if err = command.Start(); err != nil {
			return Reply{Error: model.PublicError(err)}
		}
		go func() { _ = command.Wait() }()
		return Reply{Result: map[string]any{}}
	}
	runtime.EventsEmit(a.ctx, "open-settings")
	runtime.WindowShow(a.ctx)
	return Reply{Result: map[string]any{}}
}
func (a *App) StreamSpeedTest(link string) Reply {
	return a.streamSettings("speedtest", map[string]string{"link": link}, "speedtest")
}
func (a *App) StreamEntry(method string) Reply {
	if method != "optimize-cloudflare-entry" && method != "optimize-smart-cloudflare" {
		return Reply{Error: model.NewError(model.ErrorInvalidArgument, "unsupported entry operation", false)}
	}
	return a.streamSettings(method, nil, "entry-progress")
}
func (a *App) streamSettings(method string, params any, event string) Reply {
	a.mu.Lock()
	if a.speedCancel != nil {
		a.mu.Unlock()
		return Reply{Error: model.NewError(model.ErrorConflict, "speed test already running", false)}
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.speedCancel = cancel
	a.mu.Unlock()
	defer func() { cancel(); a.mu.Lock(); a.speedCancel = nil; a.mu.Unlock() }()
	rpc := a.client
	rpc.Timeout = 10 * time.Minute
	err := rpc.Stream(ctx, method, params, func(payload json.RawMessage) (bool, error) {
		var status map[string]any
		if err := json.Unmarshal(payload, &status); err != nil {
			return false, err
		}
		runtime.EventsEmit(a.ctx, event, status)
		if method == "speedtest" {
			active, _ := status["active"].(bool)
			return !active, nil
		}
		return status["stage"] == "completed", nil
	})
	if err != nil {
		return Reply{Error: model.PublicError(err)}
	}
	return Reply{Result: map[string]any{}}
}
func (a *App) CancelSpeedTest() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.speedCancel != nil {
		a.speedCancel()
	}
}

func (a *App) OpenAdmin() Reply {
	var result map[string]any
	if err := a.client.Call(a.ctx, "admin-proxy", nil, &result); err != nil {
		return Reply{Error: model.PublicError(err)}
	}
	address, _ := result["url"].(string)
	if err := validateAdminURL(address); err != nil {
		return Reply{Error: model.NewError(model.ErrorProtocol, err.Error(), false)}
	}
	nativeAdmin(address)
	return Reply{Result: map[string]any{}}
}
func validateAdminURL(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		return fmt.Errorf("管理代理地址无效")
	}
	port, e := strconv.Atoi(u.Port())
	if e != nil || port < 1 || port > 65535 {
		return fmt.Errorf("管理代理端口无效")
	}
	return nil
}
func (a *App) OpenNAS(address string) error {
	ip := net.ParseIP(address)
	if ip == nil {
		return fmt.Errorf("NAS IP 无效")
	}
	host := ip.String()
	if ip.To4() == nil {
		host = "[" + host + "]"
	}
	runtime.BrowserOpenURL(a.ctx, "http://"+host)
	return nil
}
func (a *App) OpenLogs() error { return uiOpenLogs() }

func isSupportedFNOSLoginURL(address string) bool {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "/login" {
		return false
	}
	if parsed.Scheme == "https" && parsed.Port() == "" {
		host := strings.ToLower(parsed.Hostname())
		if !strings.HasSuffix(host, ".fnos.net") {
			return false
		}
		_, err := clientcore.NormalizeFNID(strings.TrimSuffix(host, ".fnos.net"))
		return err == nil
	}
	if parsed.Scheme == "http" && parsed.Port() == "5666" {
		return net.ParseIP(parsed.Hostname()) != nil
	}
	return false
}

func (a *App) OpenExternal(address string) error {
	switch address {
	case "https://github.com/rectcircle/fn-connect-private-network", "https://github.com/rectcircle/fn-connect-private-network/releases", "https://fncpn.rectcircle.cn/", "https://fncpn.rectcircle.cn/#donate":
		return uiOpenExternal(address)
	default:
		if isSupportedFNOSLoginURL(address) {
			return uiOpenExternal(address)
		}
		return fmt.Errorf("unsupported external link")
	}
}

func (a *App) Copy(text string) error { return runtime.ClipboardSetText(a.ctx, text) }
func (a *App) Quit() {
	go a.quitWith(a.preparePlatformQuit, func() { runtime.Quit(a.ctx) }, func(err error) {
		a.showMainWindow()
		runtime.EventsEmit(a.ctx, "daemon-error", err.Error())
	})
}

func (a *App) quitWith(stop func(context.Context) error, closeUI func(), report func(error)) {
	a.mu.Lock()
	if a.quitting {
		a.mu.Unlock()
		return
	}
	a.quitting = true
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := stop(ctx); err != nil {
		a.mu.Lock()
		a.quitting = false
		a.mu.Unlock()
		report(err)
		return
	}
	closeUI()
}

func (a *App) showMainWindow() {
	runtime.WindowUnminimise(a.ctx)
	runtime.WindowShow(a.ctx)
	nativePresentMain()
}
func (a *App) handleURL(address string) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "fncpn" || u.Host != "authorize" {
		return
	}
	id := strings.Trim(u.Path, "/")
	request := u.Query().Get("request")
	if id == "" || request == "" {
		return
	}
	a.mu.Lock()
	ready := a.domReady
	if !ready {
		a.pendingURL = address
	}
	a.mu.Unlock()
	if ready {
		a.showMainWindow()
		runtime.EventsEmit(a.ctx, "authorize", map[string]string{"fnId": id, "requestId": request})
	}
}
func nativeAction(action string) {
	a := desktopApp
	if a == nil {
		return
	}
	switch action {
	case "show":
		a.showMainWindow()
	case "quit":
		a.Quit()
	case "settings":
		a.OpenSettings()
	case "homepage":
		runtime.BrowserOpenURL(a.ctx, "https://fncpn.rectcircle.cn/#donate")
	default:
		runtime.EventsEmit(a.ctx, "tray-action", action)
	}
}
