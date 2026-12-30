package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

type settingsWindowHost interface {
	Open()
	Close()
}

type occludedFrameFlusher interface {
	FlushOccludedFrame()
}

type app struct {
	backend         daemonClient
	lifecycle       daemonLifecycle
	tray            trayController
	host            windowHost
	adminWin        adminWindowController
	settingsHost    settingsWindowHost
	ops             platformOps
	settings        *settingsController
	catalog         map[string]string
	watchRetryDelay time.Duration

	mu              sync.Mutex
	ctx             context.Context
	cancel          context.CancelFunc
	uiCtx           *ui.Context
	started         bool
	quitting        bool
	cleanedUp       bool
	daemonStartedUs bool
	readMu              sync.Mutex
	authFlow            authorizationFlow
	detectGen           uint64
	privilegedNotified   bool
	postLoginGrace       bool
	accessCodeProbedFNID string
	footerFeedbackGen    uint64
	footerFeedbackTimer *time.Timer

	// Main status & diagnostics state.
	lang                *ui.Signal[string]
	status              *ui.Signal[model.ClientStatus]
	diagnostics         *ui.Signal[model.ClientDiagnostics]
	statusLoaded        *ui.Signal[bool]
	daemonReachable     *ui.Signal[bool]
	daemonError         *ui.Signal[string]
	adminNotice         *ui.Signal[string]
	windowVisible       *ui.Signal[bool]
	busy                *ui.Signal[bool]
	lastAction          *ui.Signal[string]
	diagnosticsExpanded *ui.Signal[bool]
	adminAuthDialogOpen *ui.Signal[bool]
	footerFeedback      *ui.Signal[string]

	// Native login & challenge state.
	showLogin           *ui.Signal[bool]
	manualLogin         *ui.Signal[bool]
	loginRequired       *ui.Signal[bool]
	fnID                *ui.Signal[string]
	username            *ui.Signal[string]
	password            *ui.Signal[string]
	accessCode          *ui.Signal[string]
	twofaCode           *ui.Signal[string]
	trustDevice         *ui.Signal[bool]
	needAccessCode      *ui.Signal[bool]
	needTwofa           *ui.Signal[bool]
	loginMessage        *ui.Signal[string]
	twofaSetupURL       *ui.Signal[string]
	detectingAccessCode *ui.Signal[bool]
	loginFocus          *ui.Signal[string]
}

func newApp(catalog map[string]string, backend daemonClient) *app {
	if backend == nil {
		backend = newIPCDaemonClient("")
	}
	if catalog == nil {
		var err error
		catalog, err = loadEmbeddedCatalog()
		if err != nil {
			appLogger().Warn("embedded localization catalog load failed", "err", err)
		}
	}
	a := &app{
		backend:         backend,
		catalog:         catalog,
		watchRetryDelay: 2 * time.Second,
		lang:            ui.NewSignal("zh-Hans"),
		status:          ui.NewSignalFunc(model.ClientStatus{}, clientStatusEqual),
		diagnostics:     ui.NewSignalFunc(model.ClientDiagnostics{}, clientDiagnosticsEqual),
		statusLoaded:    ui.NewSignal(false),
		daemonReachable: ui.NewSignal(true),
		daemonError:     ui.NewSignal(""),
		adminNotice:     ui.NewSignal(""),
		windowVisible:   ui.NewSignal(true),
		busy:                ui.NewSignal(false),
		lastAction:          ui.NewSignal(""),
		diagnosticsExpanded: ui.NewSignal(false),
		adminAuthDialogOpen: ui.NewSignal(false),
		footerFeedback:      ui.NewSignal(""),

		showLogin:           ui.NewSignal(false),
		manualLogin:         ui.NewSignal(false),
		loginRequired:       ui.NewSignal(false),
		fnID:                ui.NewSignal(""),
		username:            ui.NewSignal(""),
		password:            ui.NewSignal(""),
		accessCode:          ui.NewSignal(""),
		twofaCode:           ui.NewSignal(""),
		trustDevice:         ui.NewSignal(false),
		needAccessCode:      ui.NewSignal(false),
		needTwofa:           ui.NewSignal(false),
		loginMessage:        ui.NewSignal(""),
		twofaSetupURL:       ui.NewSignal(""),
		detectingAccessCode: ui.NewSignal(false),
		loginFocus:          ui.NewSignal(""),
	}
	a.settings = newSettingsController(a)
	return a
}

func (a *app) setTray(ctrl trayController) {
	a.mu.Lock()
	a.tray = ctrl
	a.mu.Unlock()
}

func (a *app) setWindowHost(host windowHost) {
	a.mu.Lock()
	a.host = host
	a.mu.Unlock()
}

func (a *app) setDaemonLifecycle(lc daemonLifecycle) {
	a.mu.Lock()
	a.lifecycle = lc
	a.mu.Unlock()
}

func (a *app) setAdminWindow(admin adminWindowController) {
	a.mu.Lock()
	a.adminWin = admin
	a.mu.Unlock()
}

func (a *app) setSettingsHost(h settingsWindowHost) {
	a.mu.Lock()
	a.settingsHost = h
	a.mu.Unlock()
}

func (a *app) flushSettingsWindowIfOccluded() {
	a.mu.Lock()
	h := a.settingsHost
	a.mu.Unlock()
	if f, ok := h.(occludedFrameFlusher); ok {
		f.FlushOccludedFrame()
	}
}

func (a *app) setPlatformOps(ops platformOps) {
	a.mu.Lock()
	a.ops = ops
	a.mu.Unlock()
	if ops != nil && a.settings != nil {
		a.settings.autoStart.Set(ops.IsAutoStartEnabled())
	}
}

func (a *app) setLocale(tag string) {
	a.lang.Set(normalizeLocale(tag))
}

func (a *app) translateFor(lang, zh string) string {
	if lang == "en" && a.catalog != nil {
		if en, ok := a.catalog[zh]; ok && en != "" {
			return en
		}
	}
	return zh
}

// tr translates zh reactively inside UI bindings by subscribing to a.lang.
func (a *app) tr(zh string) string {
	return a.translateFor(a.lang.Get(), zh)
}

// trPeek translates zh without tracking a.lang, safe in background goroutines,
// event handlers, and non-reactive callbacks.
func (a *app) trPeek(zh string) string {
	return a.translateFor(a.lang.Peek(), zh)
}

// trFn returns a reactive string getter for ui.Text / ui.Button labels.
func (a *app) trFn(zh string) func() string {
	return func() string { return a.tr(zh) }
}

func (a *app) start(c *ui.Context) {
	a.mu.Lock()
	a.uiCtx = c
	if a.started {
		a.mu.Unlock()
		return
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.started = true
	ctx := a.ctx
	lc := a.lifecycle
	a.mu.Unlock()

	go func() {
		if lc != nil {
			startedByUs, err := lc.EnsureStarted(ctx)
			if err == nil && startedByUs {
				a.mu.Lock()
				a.daemonStartedUs = true
				a.mu.Unlock()
				appLogger().Info("daemon started by ui")
			} else if err != nil && ctx.Err() == nil {
				appLogger().Error("daemon ensure started failed", "err", err)
				msg := err.Error()
				c.Post(func() {
					if ctx.Err() != nil {
						return
					}
					a.daemonReachable.Set(false)
					a.daemonError.Set(msg)
				})
			}
		}
		if ctx.Err() != nil {
			return
		}
		go a.refreshAsync(ctx, c)
		a.watchLoop(ctx, c)
	}()
}

func (a *app) stop() {
	a.mu.Lock()
	cancel := a.cancel
	a.started = false
	fbTimer := a.footerFeedbackTimer
	a.footerFeedbackTimer = nil
	a.mu.Unlock()
	if fbTimer != nil {
		fbTimer.Stop()
	}
	if cancel != nil {
		cancel()
	}
	if a.authFlow.hasPending() {
		ctx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := a.authFlow.cancel(ctx, a.backend); err != nil {
			appLogger().Warn("cancel pending authorization flow on stop failed", "err", err)
		}
	}
}

func (a *app) isQuitting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.quitting
}

func (a *app) postUI(fn func(c *ui.Context)) {
	a.mu.Lock()
	c := a.uiCtx
	a.mu.Unlock()
	if c != nil {
		c.Post(func() { fn(c) })
		return
	}
	fn(nil)
}

// handleWindowClose implements macOS close-to-tray semantics: closing the main
// window hides it and switches to ActivationPolicyAccessory (when no admin
// WebView window is open), keeping the menu bar tray and watch loop running.
// Returns true when the close was intercepted and prevented.
func (a *app) handleWindowClose() bool {
	if a.isQuitting() {
		return false
	}
	a.mu.Lock()
	host := a.host
	adminWin := a.adminWin
	a.mu.Unlock()
	if host != nil {
		host.HideWindow()
		if adminWin == nil || !adminWin.IsOpen() {
			host.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		}
	}
	a.postUI(func(*ui.Context) {
		a.windowVisible.Set(false)
	})
	return true
}

// handleAdminClosed restores ActivationPolicyAccessory when the admin WebView
// window closes and the main window is currently hidden in the menu bar.
func (a *app) handleAdminClosed() {
	appLogger().Info("admin window closed")
	if a.isQuitting() {
		return
	}
	a.postUI(func(*ui.Context) {
		if !a.windowVisible.Peek() {
			a.mu.Lock()
			host := a.host
			a.mu.Unlock()
			if host != nil {
				host.SetActivationPolicy(mygo.ActivationPolicyAccessory)
			}
		}
	})
}

// showMainWindow restores the Dock icon (ActivationPolicyRegular) and focuses
// the main window.
func (a *app) showMainWindow() {
	a.mu.Lock()
	host := a.host
	a.mu.Unlock()
	if host != nil {
		host.SetActivationPolicy(mygo.ActivationPolicyRegular)
		host.ShowWindow()
	}
	a.postUI(func(*ui.Context) {
		a.windowVisible.Set(true)
	})
}

// openAdmin calls MethodAdminProxy on the local daemon, validates the returned
// loopback proxy URL, and opens the isolated admin WebView window.
func (a *app) openAdmin(c *ui.Context) {
	if a.busy.Peek() {
		return
	}
	a.busy.Set(true)
	a.adminNotice.Set("")
	a.daemonError.Set("")
	a.lastAction.Set(client.MethodAdminProxy)
	appLogger().Info("admin window open requested")
	ctx := a.baseContext()

	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()

		var result struct {
			URL string `json:"url"`
		}
		err := a.backend.Call(callCtx, client.MethodAdminProxy, nil, &result)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			failure := model.AsError(err)
			requireLogin := failure != nil && (failure.Code == model.ErrorAuthRequired ||
				failure.Code == model.ErrorPermissionDenied ||
				client.RequiresAdditionalCredential(err))
			appLogger().Warn("admin proxy request failed", "require_login", requireLogin, "err", err)
			errMsg := describeError(err, a.trPeek)
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				a.busy.Set(false)
				a.showMainWindow()
				if requireLogin {
					a.adminAuthDialogOpen.Set(true)
				} else {
					a.daemonError.Set(errMsg)
				}
			})
			return
		}

		parsed, parseErr := validateAdminURL(result.URL)
		if parseErr != nil {
			appLogger().Warn("admin proxy url invalid", "url", sanitizeLogURL(result.URL), "err", parseErr)
			errMsg := a.trPeek(parseErr.Error())
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				a.busy.Set(false)
				a.showMainWindow()
				a.daemonError.Set(errMsg)
			})
			return
		}

		a.mu.Lock()
		adminWin := a.adminWin
		host := a.host
		a.mu.Unlock()

		c.Post(func() {
			if ctx.Err() != nil {
				return
			}
			a.busy.Set(false)
			if adminWin == nil {
				appLogger().Warn("admin window controller unavailable")
				a.showMainWindow()
				a.daemonError.Set(a.trPeek("管理后台暂不可用"))
				return
			}
			if openErr := adminWin.Open(parsed.String()); openErr != nil {
				appLogger().Error("admin window open failed", "origin", adminURLOrigin(parsed), "err", openErr)
				a.showMainWindow()
				a.daemonError.Set(openErr.Error())
				return
			}
			appLogger().Info("admin window opened", "origin", adminURLOrigin(parsed))
			if host != nil {
				host.SetActivationPolicy(mygo.ActivationPolicyRegular)
			}
		})
	}()
}

func (a *app) triggerAdminFromTray() {
	a.postUI(func(c *ui.Context) {
		a.openAdmin(c)
	})
}

// cleanupOnQuit cancels active subscriptions/auth, closes any open admin
// WebView window, removes the menu bar tray, and stops the user daemon only if
// this UI process started it.
func (a *app) cleanupOnQuit() {
	a.mu.Lock()
	a.quitting = true
	if a.cleanedUp {
		a.mu.Unlock()
		return
	}
	a.cleanedUp = true
	tray := a.tray
	adminWin := a.adminWin
	settingsHost := a.settingsHost
	lc := a.lifecycle
	startedByUs := a.daemonStartedUs
	a.mu.Unlock()

	appLogger().Info("app cleanup on quit", "daemon_started_by_us", startedByUs)
	if a.settings != nil {
		a.settings.cancelStreams()
	}
	a.stop()
	if settingsHost != nil {
		settingsHost.Close()
	}
	if adminWin != nil {
		adminWin.Close()
	}
	if tray != nil {
		tray.Destroy()
	}
	if lc != nil && startedByUs {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := lc.StopIfStarted(ctx, a.backend); err != nil {
			appLogger().Error("stop daemon during quit cleanup failed", "err", err)
		}
	}
}

// cleanupOnSessionEnding handles OS session shutdown / Windows MSI maintenance
// (WM_ENDSESSION via mygo.QuitEvent.SessionEnding). It stops UI loops and tears
// down UI windows/tray synchronously WITHOUT calling shutdown-client-daemon or
// altering the daemon's connection intent, and requests event-loop quit so
// Windows (where mygo's WM_ENDSESSION handler calls Terminating without
// PostQuitMessage) exits GetMessageW cleanly instead of lingering as a
// windowless zombie process during MSI Restart Manager / Wix4CloseApplications.
func (a *app) cleanupOnSessionEnding() {
	a.mu.Lock()
	a.quitting = true
	host := a.host
	if a.cleanedUp {
		a.mu.Unlock()
		if host != nil {
			host.RequestQuit()
		}
		return
	}
	a.cleanedUp = true
	tray := a.tray
	adminWin := a.adminWin
	settingsHost := a.settingsHost
	a.mu.Unlock()

	appLogger().Info("app cleanup on session ending")

	if a.settings != nil {
		a.settings.cancelStreams()
	}
	a.stop()
	if settingsHost != nil {
		settingsHost.Close()
	}
	if adminWin != nil {
		adminWin.Close()
	}
	if tray != nil {
		tray.Destroy()
	}
	if host != nil {
		host.RequestQuit()
	}
}

// quit performs explicit user-initiated quit cleanup and requests app exit.
func (a *app) quit() {
	a.cleanupOnQuit()
	a.mu.Lock()
	host := a.host
	a.mu.Unlock()
	if host != nil {
		host.RequestQuit()
	}
}

func (a *app) currentTrayState(st model.ClientStatus, diag model.ClientDiagnostics, reachable, busy, visible, autoStart bool) trayState {
	title := a.statusTitleFor(st, reachable)
	primary := a.primaryActionLabel(st)
	return trayState{
		Locale:           a.lang.Peek(),
		Variant:          trayVariantForStatus(st, reachable, busy),
		StatusLabel:      title,
		ToolTip:          "FnCPN · " + title,
		PrimaryLabel:     primary,
		PrimaryBusy:      busy || !reachable,
		NeedsLogin:       needsLoginState(st.State),
		AdminEnabled:     reachable && diag.Administrator,
		AutoStartEnabled: autoStart,
		WindowVisible:    visible,
	}
}

func (a *app) syncTray() {
	a.mu.Lock()
	tray := a.tray
	a.mu.Unlock()
	if tray == nil {
		return
	}
	autoStart := false
	if a.settings != nil {
		autoStart = a.settings.autoStart.Peek()
	}
	tray.Apply(a.currentTrayState(
		a.status.Peek(),
		a.diagnostics.Peek(),
		a.daemonReachable.Peek(),
		a.busy.Peek(),
		a.windowVisible.Peek(),
		autoStart,
	))
}

func (a *app) triggerPrimaryFromTray() {
	a.postUI(func(c *ui.Context) {
		st := a.status.Peek()
		if needsLoginState(st.State) {
			a.showMainWindow()
			a.openLogin(c, false)
			return
		}
		a.primaryAction(c)
	})
}

func (a *app) triggerLoginFromTray() {
	a.showMainWindow()
	a.postUI(func(c *ui.Context) {
		a.openLogin(c, false)
	})
}

func (a *app) baseContext() context.Context {
	a.mu.Lock()
	ctx := a.ctx
	a.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (a *app) watchLoop(ctx context.Context, c *ui.Context) {
	var generation uint64
	var lastWatchErr string
	for ctx.Err() == nil {
		var result client.StatusWatchResult
		err := a.backend.Call(ctx, client.MethodWatchStatus, client.StatusWatchRequest{After: generation}, &result)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			if lastWatchErr != "" {
				appLogger().Info("status watch recovered")
				lastWatchErr = ""
			}
			generation = result.Generation
			st := result.Status
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				if st.State != "" {
					a.applyStatus(st)
				} else {
					a.daemonReachable.Set(true)
					a.daemonError.Set("")
				}
			})
			a.readDiagnosticsAsync(ctx, c, st.State == "")
			continue
		}
		generation = 0
		delay := a.watchRetryDelay
		if delay <= 0 {
			delay = 2 * time.Second
		}
		if errText := err.Error(); errText != lastWatchErr {
			lastWatchErr = errText
			appLogger().Warn("status watch failed; will retry", "retry_delay", delay, "err", err)
		}
		errMsg := describeError(err, a.trPeek)
		c.Post(func() {
			if ctx.Err() != nil {
				return
			}
			a.daemonReachable.Set(false)
			a.daemonError.Set(errMsg)
		})
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (a *app) showFooterFeedback(msg string) {
	a.footerFeedback.Set(msg)
	a.mu.Lock()
	a.footerFeedbackGen++
	gen := a.footerFeedbackGen
	if a.footerFeedbackTimer != nil {
		a.footerFeedbackTimer.Stop()
	}
	a.footerFeedbackTimer = time.AfterFunc(1600*time.Millisecond, func() {
		a.postUI(func(*ui.Context) {
			a.mu.Lock()
			same := a.footerFeedbackGen == gen
			if same {
				a.footerFeedbackTimer = nil
			}
			a.mu.Unlock()
			if same {
				a.footerFeedback.Set("")
			}
		})
	})
	a.mu.Unlock()
}

func (a *app) refresh(c *ui.Context) {
	ctx := a.baseContext()
	go a.refreshAsyncWithFeedback(ctx, c, false)
}

func (a *app) refreshManual(c *ui.Context) {
	ctx := a.baseContext()
	go a.refreshAsyncWithFeedback(ctx, c, true)
}

func (a *app) refreshAsync(ctx context.Context, c *ui.Context) {
	a.refreshAsyncWithFeedback(ctx, c, false)
}

func (a *app) refreshAsyncWithFeedback(ctx context.Context, c *ui.Context, showFeedback bool) {
	if !a.readMu.TryLock() {
		return
	}
	defer a.readMu.Unlock()

	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var status model.ClientStatus
	if err := a.backend.Call(callCtx, client.MethodStatus, nil, &status); err != nil {
		if ctx.Err() != nil {
			return
		}
		appLogger().Warn("status refresh failed; will retry on next update", "err", err)
		errMsg := describeError(err, a.trPeek)
		c.Post(func() {
			if ctx.Err() != nil {
				return
			}
			a.daemonReachable.Set(false)
			a.daemonError.Set(errMsg)
		})
		return
	}

	var report model.ClientDiagnostics
	diagErr := a.backend.Call(callCtx, client.MethodDiagnose, nil, &report)
	hasReport := diagErr == nil
	if diagErr != nil && ctx.Err() == nil {
		appLogger().Warn("diagnostics refresh failed; will retry on next update", "err", diagErr)
	}
	if hasReport && report.Status.State != "" {
		status = report.Status
	}

	c.Post(func() {
		if ctx.Err() != nil {
			return
		}
		a.applyStatus(status)
		if hasReport {
			a.applyDiagnostics(report)
		}
		if showFeedback {
			a.showFooterFeedback(a.trPeek("已刷新"))
		}
	})
}

func (a *app) readDiagnosticsAsync(ctx context.Context, c *ui.Context, applyStatusFromDiag bool) {
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var report model.ClientDiagnostics
	if err := a.backend.Call(callCtx, client.MethodDiagnose, nil, &report); err != nil {
		if ctx.Err() == nil {
			appLogger().Warn("background diagnostics refresh failed; will retry on next update", "err", err)
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	c.Post(func() {
		if ctx.Err() != nil {
			return
		}
		a.applyDiagnostics(report)
		if applyStatusFromDiag && report.Status.State != "" {
			a.applyStatus(report.Status)
		}
	})
}

// applyStatus updates UI signals from a daemon status snapshot on the main thread.
func (a *app) applyStatus(st model.ClientStatus) {
	prev := a.status.Peek()
	if prev.State != st.State || prev.Path != st.Path || prev.LocalNetworkWaiting != st.LocalNetworkWaiting {
		appLogger().Info("connection state changed",
			"from_state", string(prev.State),
			"to_state", string(st.State),
			"path", st.Path,
			"local_network_waiting", st.LocalNetworkWaiting,
		)
	}
	a.status.Set(st)
	a.statusLoaded.Set(true)
	a.daemonReachable.Set(true)
	a.daemonError.Set("")

	if needsLoginState(st.State) {
		a.loginRequired.Set(true)
		// Match legacy FnCPNApp.swift (`setup = editingServer || fnID.isEmpty`):
		// only auto-open the login form when unconfigured (no saved NAS), never
		// yank the user back to login on transient/post-login AUTH_REQUIRED.
		if st.State == model.ClientUnconfigured && !a.postLoginGrace && !a.showLogin.Peek() {
			a.prefillLoginFromDiagnostics(false)
			a.showLogin.Set(true)
			a.focusFirstLoginField()
			if strings.TrimSpace(a.fnID.Peek()) != "" {
				a.scheduleAccessCodeProbe(nil)
			}
		}
	} else if st.State != model.ClientAuthorizing {
		a.postLoginGrace = false
		a.loginRequired.Set(false)
		if a.showLogin.Peek() && !a.manualLogin.Peek() {
			a.showLogin.Set(false)
		}
	}
}

func (a *app) prefillLoginFromDiagnostics(clear bool) {
	if clear {
		a.fnID.Set("")
		a.username.Set("")
		return
	}
	diag := a.diagnostics.Peek()
	if a.fnID.Peek() == "" && diag.FNID != "" {
		a.fnID.Set(diag.FNID)
	}
	if a.username.Peek() == "" && diag.Username != "" {
		a.username.Set(diag.Username)
	}
}

func (a *app) runCommand(c *ui.Context, method string) {
	if a.busy.Peek() {
		return
	}
	a.busy.Set(true)
	a.lastAction.Set(method)
	a.daemonError.Set("")
	appLogger().Info("daemon command started", "method", method)
	ctx := a.baseContext()

	go func() {
		var status model.ClientStatus
		err := a.backend.Call(ctx, method, nil, &status)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			appLogger().Error("daemon command failed", "method", method, "err", err)
			errMsg := describeError(err, a.trPeek)
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				a.busy.Set(false)
				a.daemonError.Set(errMsg)
			})
			return
		}
		appLogger().Info("daemon command succeeded", "method", method, "state", string(status.State), "path", status.Path)
		c.Post(func() {
			if ctx.Err() != nil {
				return
			}
			a.busy.Set(false)
			if status.State != "" {
				a.applyStatus(status)
			}
		})
		a.refreshAsync(ctx, c)
	}()
}

func (a *app) primaryAction(c *ui.Context) {
	st := a.status.Peek()
	if st.LocalNetworkWaiting {
		a.runCommand(c, client.MethodContinueRemote)
		return
	}
	if isConnectedState(st.State) {
		a.runCommand(c, client.MethodDisconnect)
		return
	}
	if needsLoginState(st.State) {
		a.openLogin(c, false)
		return
	}
	a.runCommand(c, client.MethodConnect)
}

func (a *app) openLogin(c *ui.Context, clearFields bool) {
	if a.busy.Peek() {
		return
	}
	a.manualLogin.Set(!a.loginRequired.Peek() && !needsLoginState(a.status.Peek().State))
	a.prefillLoginFromDiagnostics(clearFields)
	a.password.Set("")
	a.accessCode.Set("")
	a.twofaCode.Set("")
	a.trustDevice.Set(false)
	a.needAccessCode.Set(false)
	a.needTwofa.Set(false)
	a.accessCodeProbedFNID = ""
	a.loginMessage.Set("")
	a.twofaSetupURL.Set("")

	// Mirror legacy FnCPNApp.swift presentLogin: if the last daemon error for
	// this saved NAS was an ACCESS_CODE_* challenge, reveal the field right away.
	if !clearFields {
		if normalized, err := client.NormalizeFNID(a.fnID.Peek()); err == nil {
			diag := a.diagnostics.Peek()
			st := a.status.Peek()
			if normalized == diag.FNID && st.LastError != nil && strings.HasPrefix(st.LastError.RemoteCode, "ACCESS_CODE_") {
				a.needAccessCode.Set(true)
				a.accessCodeProbedFNID = normalized
			}
		}
	}

	a.showLogin.Set(true)
	a.focusFirstLoginField()

	if a.authFlow.hasPending() {
		ctx := a.baseContext()
		go func() {
			if err := a.authFlow.cancel(ctx, a.backend); err != nil {
				appLogger().Warn("cancel pending authorization flow failed", "err", err)
			}
		}()
	}

	// Automatically probe access-code requirement when opening with a prefilled FNID
	// (aligned with legacy FnCPNApp.swift presentLogin -> scheduleAccessCodeProbe).
	if !clearFields && strings.TrimSpace(a.fnID.Peek()) != "" {
		a.scheduleAccessCodeProbe(c)
	}
}

func (a *app) focusFirstLoginField() {
	switch {
	case strings.TrimSpace(a.fnID.Peek()) == "":
		a.loginFocus.Set("fnID")
	case a.needAccessCode.Peek():
		a.loginFocus.Set("accessCode")
	case strings.TrimSpace(a.username.Peek()) == "":
		a.loginFocus.Set("username")
	default:
		a.loginFocus.Set("password")
	}
}

func (a *app) detectAccessCodeAction(c *ui.Context) {
	a.scheduleAccessCodeProbe(c)
}

// scheduleAccessCodeProbe mirrors apps/macos/FnCPNApp.swift scheduleAccessCodeProbe:
// silently probes detect-access-code for the normalized FN Connect ID, caches
// accessCodeProbedFNID to avoid redundant probes, resets access-code/2FA state
// when the FNID changes or becomes invalid, and reveals the access-code input
// without setting an error banner.
func (a *app) scheduleAccessCodeProbe(c *ui.Context) {
	if a.needTwofa.Peek() || a.busy.Peek() {
		return
	}
	fnID, err := client.NormalizeFNID(a.fnID.Peek())
	if err != nil {
		if a.accessCodeProbedFNID == "" {
			return
		}
		a.resetAccessCodeProbeState()
		return
	}
	if fnID == a.accessCodeProbedFNID {
		return
	}
	if a.accessCodeProbedFNID != "" {
		a.resetAccessCodeProbeState()
	}
	if a.detectingAccessCode.Peek() {
		return
	}

	a.mu.Lock()
	a.detectGen++
	gen := a.detectGen
	a.mu.Unlock()

	a.detectingAccessCode.Set(true)
	ctx := a.baseContext()
	post := func(fn func()) {
		if c != nil {
			c.Post(fn)
			return
		}
		a.postUI(func(*ui.Context) { fn() })
	}

	go func() {
		required, probeErr := detectAccessCode(ctx, a.backend, fnID)
		if ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		stale := gen != a.detectGen
		a.mu.Unlock()
		if stale {
			return
		}
		post(func() {
			if ctx.Err() != nil {
				return
			}
			a.detectingAccessCode.Set(false)
			if a.needTwofa.Peek() || a.busy.Peek() || !a.showLogin.Peek() {
				return
			}
			curFNID, curErr := client.NormalizeFNID(a.fnID.Peek())
			if curErr != nil || curFNID != fnID {
				a.scheduleAccessCodeProbe(c)
				return
			}
			if a.accessCodeProbedFNID == fnID {
				return
			}
			if probeErr != nil {
				return
			}
			a.accessCodeProbedFNID = fnID
			a.needAccessCode.Set(required)
			if required && a.accessCode.Peek() == "" {
				curFocus := a.loginFocus.Peek()
				if curFocus == "" || curFocus == "fnID" || (curFocus == "password" && a.password.Peek() == "") {
					a.loginFocus.Set("accessCode")
				}
			}
		})
	}()
}

func (a *app) resetAccessCodeProbeState() {
	a.accessCodeProbedFNID = ""
	a.accessCode.Set("")
	a.twofaCode.Set("")
	a.needAccessCode.Set(false)
	a.needTwofa.Set(false)
	a.loginMessage.Set("")
	a.twofaSetupURL.Set("")
	if a.authFlow.hasPending() {
		ctx := a.baseContext()
		go func() {
			if err := a.authFlow.cancel(ctx, a.backend); err != nil {
				appLogger().Warn("cancel pending authorization flow failed", "err", err)
			}
		}()
	}
}

func (a *app) submitLogin(c *ui.Context) {
	if a.busy.Peek() {
		return
	}
	input := client.NativeAuthorization{
		FNID:        strings.TrimSpace(a.fnID.Peek()),
		Username:    strings.TrimSpace(a.username.Peek()),
		Password:    a.password.Peek(),
		AccessCode:  a.accessCode.Peek(),
		TwofaCode:   strings.TrimSpace(a.twofaCode.Peek()),
		TrustDevice: a.trustDevice.Peek(),
	}
	if input.FNID == "" {
		a.twofaSetupURL.Set("")
		a.loginMessage.Set(a.trPeek("请输入 FN Connect ID、用户名和密码。"))
		return
	}
	if !a.authFlow.hasPending() && (input.Username == "" || input.Password == "") {
		a.twofaSetupURL.Set("")
		a.loginMessage.Set(a.trPeek("请输入 FN Connect ID、用户名和密码。"))
		return
	}
	if a.needAccessCode.Peek() && input.AccessCode == "" {
		a.twofaSetupURL.Set("")
		a.loginMessage.Set(a.trPeek("请输入 fnOS 访问码"))
		return
	}
	if a.needTwofa.Peek() && input.TwofaCode == "" {
		a.twofaSetupURL.Set("")
		a.loginMessage.Set(a.trPeek("请输入 OTP"))
		return
	}

	// Keep entered password/credentials intact across challenge retries; clear
	// sensitive fields only on login success or explicit challenge transitions
	// (aligned with legacy apps/macos/FnCPNApp.swift submitLogin/operationFinished).
	a.busy.Set(true)
	a.loginMessage.Set("")
	a.twofaSetupURL.Set("")
	a.lastAction.Set(client.MethodAuthorizeNative)
	appLogger().Info("login submitted", "pending_flow", a.authFlow.hasPending(), "trust_device", input.TrustDevice)
	ctx := a.baseContext()

	go func() {
		err := a.authFlow.submit(ctx, a.backend, input)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			msg, needAccess, needOTP := classifyAuthFactor(err, a.trPeek)
			var remoteCode string
			if failure := model.AsError(err); failure != nil {
				remoteCode = failure.RemoteCode
			}
			appLogger().Warn("login failed", "remote_code", remoteCode, "need_access_code", needAccess, "need_twofa", needOTP, "err", err)
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				a.busy.Set(false)
				switch remoteCode {
				case "ACCESS_CODE_REQUIRED", "ACCESS_CODE_INVALID", "ACCESS_CODE_RATE_LIMITED":
					a.needAccessCode.Set(true)
					if normalized, normErr := client.NormalizeFNID(a.fnID.Peek()); normErr == nil {
						a.accessCodeProbedFNID = normalized
					}
					a.loginFocus.Set("accessCode")
				case "TWO_FACTOR_REQUIRED", "TWO_FACTOR_CODE_INVALID":
					a.needAccessCode.Set(false)
					a.accessCode.Set("")
					a.needTwofa.Set(true)
					if remoteCode == "TWO_FACTOR_CODE_INVALID" {
						a.twofaCode.Set("")
					}
					a.loginFocus.Set("twofa")
				case "TWO_FACTOR_SETUP_REQUIRED":
					a.needAccessCode.Set(false)
					a.accessCode.Set("")
					a.needTwofa.Set(false)
					a.twofaCode.Set("")
					a.twofaSetupURL.Set(fnOSWebLoginURL(input.FNID, a.diagnostics.Peek()))
				default:
					a.twofaSetupURL.Set("")
					if needAccess {
						a.needAccessCode.Set(true)
						a.loginFocus.Set("accessCode")
					}
					if needOTP {
						a.needTwofa.Set(true)
						a.loginFocus.Set("twofa")
					}
				}
				a.loginMessage.Set(msg)
			})
			return
		}
		appLogger().Info("login succeeded")
		c.Post(func() {
			if ctx.Err() != nil {
				return
			}
			a.postLoginGrace = true
			a.busy.Set(false)
			a.loginRequired.Set(false)
			a.manualLogin.Set(false)
			a.needAccessCode.Set(false)
			a.needTwofa.Set(false)
			a.password.Set("")
			a.accessCode.Set("")
			a.twofaCode.Set("")
			a.trustDevice.Set(false)
			a.loginMessage.Set("")
			a.twofaSetupURL.Set("")
			a.showLogin.Set(false)
		})
		a.refreshAsync(ctx, c)
	}()
}

func (a *app) cancelLogin(c *ui.Context) {
	if a.busy.Peek() {
		return
	}
	a.needAccessCode.Set(false)
	a.needTwofa.Set(false)
	a.accessCodeProbedFNID = ""
	a.loginMessage.Set("")
	a.twofaSetupURL.Set("")
	a.password.Set("")
	a.accessCode.Set("")
	a.twofaCode.Set("")

	if a.authFlow.hasPending() {
		ctx := a.baseContext()
		go func() {
			if err := a.authFlow.cancel(ctx, a.backend); err != nil {
				appLogger().Warn("cancel pending authorization flow failed", "err", err)
			}
		}()
	}
	if !a.loginRequired.Peek() && !needsLoginState(a.status.Peek().State) {
		a.manualLogin.Set(false)
		a.showLogin.Set(false)
	}
}

func isConnectedState(state model.ClientState) bool {
	switch state {
	case model.ClientLocal, model.ClientDirect, model.ClientRelay, model.ClientReconnecting, model.ClientProbing:
		return true
	default:
		return false
	}
}

func needsLoginState(state model.ClientState) bool {
	return state == model.ClientUnconfigured || state == model.ClientAuthRequired
}

func (a *app) statusTitle(st model.ClientStatus) string {
	return a.statusTitleFor(st, a.daemonReachable.Get())
}

func (a *app) statusTitleFor(st model.ClientStatus, reachable bool) string {
	if !reachable {
		return a.tr("客户端服务不可用")
	}
	switch st.State {
	case "":
		return a.tr("尚未连接")
	case model.ClientUnconfigured:
		return a.tr("尚未设置")
	case model.ClientAuthRequired:
		return a.tr("需要登录")
	case model.ClientAuthorizing:
		return a.tr("正在授权")
	case model.ClientProbing:
		return a.tr("正在检测")
	case model.ClientPaused:
		return a.tr("已断开连接")
	case model.ClientLocal:
		return a.tr("已连接 · 局域网")
	case model.ClientDirect:
		return a.tr("已连接 · IPv6 直连")
	case model.ClientRelay:
		if st.Path == "cloudflare" {
			return a.tr("Cloudflare 隧道")
		}
		return a.tr("已连接 · FN Connect 中继")
	case model.ClientReconnecting:
		return a.tr("正在恢复连接")
	case model.ClientServerUnavailable:
		return a.tr("服务端不可用")
	case model.ClientError:
		return a.tr("连接异常")
	default:
		return string(st.State)
	}
}

func (a *app) primaryActionLabel(st model.ClientStatus) string {
	if st.LocalNetworkWaiting {
		return a.tr("继续远程连接")
	}
	if isConnectedState(st.State) {
		return a.tr("断开连接")
	}
	if needsLoginState(st.State) {
		return a.tr("重新登录")
	}
	return a.tr("连接")
}

func (a *app) pathLabel(path string) string {
	switch path {
	case "ipv6":
		return a.tr("IPv6 直连")
	case "fn-connect":
		return a.tr("FN Connect 中继")
	case "cloudflare":
		return a.tr("Cloudflare 隧道")
	case "local":
		return a.tr("局域网直达")
	case "":
		return "—"
	default:
		return path
	}
}

func formatInterface(st model.ClientStatus) string {
	if st.Interface == "" {
		return "—"
	}
	if st.MTU > 0 {
		return fmt.Sprintf("%s · MTU %d", st.Interface, st.MTU)
	}
	return st.Interface
}

func formatHandshake(st model.ClientStatus) string {
	if st.LastHandshake == nil {
		return "—"
	}
	return st.LastHandshake.Local().Format("15:04:05")
}

func formatDNS(st model.ClientStatus, tr func(string) string) string {
	if st.DNS.State == "" && st.DNS.Suffix == "" {
		return "—"
	}
	if tr == nil {
		tr = func(s string) string { return s }
	}
	stateLabel := st.DNS.State
	switch strings.ToLower(strings.TrimSpace(st.DNS.State)) {
	case "ready":
		stateLabel = tr("就绪")
	case "preparing":
		stateLabel = tr("正在读取")
	case "degraded":
		stateLabel = tr("降级")
	case "inactive":
		stateLabel = tr("未连接")
	}
	if st.DNS.Suffix != "" {
		if stateLabel == "" {
			return st.DNS.Suffix
		}
		return stateLabel + " · " + st.DNS.Suffix
	}
	return stateLabel
}

func clientStatusEqual(a, b model.ClientStatus) bool {
	if a.State != b.State ||
		a.Path != b.Path ||
		a.Interface != b.Interface ||
		a.MTU != b.MTU ||
		a.LocalNetworkWaiting != b.LocalNetworkWaiting ||
		a.LocalNetworkAccess != b.LocalNetworkAccess ||
		a.DNS.State != b.DNS.State ||
		a.DNS.Suffix != b.DNS.Suffix {
		return false
	}
	if !timePtrEqual(a.LastHandshake, b.LastHandshake) {
		return false
	}
	if !modelErrorEqual(a.LastError, b.LastError) || !modelErrorEqual(a.DNS.LastError, b.DNS.LastError) {
		return false
	}
	return true
}

func clientDiagnosticsEqual(a, b model.ClientDiagnostics) bool {
	return a.FNID == b.FNID &&
		a.Username == b.Username &&
		a.Administrator == b.Administrator &&
		a.ClientAddress == b.ClientAddress &&
		a.NASAddress == b.NASAddress &&
		a.PrivilegedAvailable == b.PrivilegedAvailable &&
		a.PrivilegedActive == b.PrivilegedActive &&
		a.PrivilegedDegraded == b.PrivilegedDegraded &&
		len(a.ConnectionDetails) == len(b.ConnectionDetails) &&
		len(a.Errors) == len(b.Errors) &&
		a.Direct.EqualTo(b.Direct) &&
		clientStatusEqual(a.Status, b.Status)
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func modelErrorEqual(a, b *model.Error) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Code == b.Code && a.Message == b.Message && a.Detail == b.Detail && a.RemoteCode == b.RemoteCode
}


func (a *app) applyDiagnostics(report model.ClientDiagnostics) {
	a.diagnostics.Set(report)
	if report.PrivilegedDegraded || (!report.PrivilegedAvailable && !report.PrivilegedActive && isConnectedState(report.Status.State)) {
		a.mu.Lock()
		already := a.privilegedNotified
		ops := a.ops
		if !already {
			a.privilegedNotified = true
		}
		a.mu.Unlock()
		if !already && ops != nil {
			ops.NotifyPrivilegedUnavailable(
				a.trPeek("FnCPN 特权服务不可用"),
				a.trPeek("连接可能需要特权服务，请确认已安装或重新授权。"),
			)
		}
	} else if report.PrivilegedActive {
		a.mu.Lock()
		a.privilegedNotified = false
		a.mu.Unlock()
	}
}

func (a *app) openSettingsWindow() {
	a.mu.Lock()
	h := a.settingsHost
	host := a.host
	a.mu.Unlock()
	if host != nil {
		host.SetActivationPolicy(mygo.ActivationPolicyRegular)
	}
	if h != nil {
		h.Open()
	}
}

func (a *app) changeServer(c *ui.Context) {
	a.openLogin(c, true)
}

func (a *app) backToCredentials(c *ui.Context) {
	if a.busy.Peek() {
		return
	}
	a.needTwofa.Set(false)
	a.twofaCode.Set("")
	a.trustDevice.Set(false)
	a.loginMessage.Set("")
	a.twofaSetupURL.Set("")
	a.loginFocus.Set("password")
	if a.authFlow.hasPending() {
		ctx := a.baseContext()
		go func() {
			if err := a.authFlow.cancel(ctx, a.backend); err != nil {
				appLogger().Warn("cancel pending authorization flow failed", "err", err)
			}
		}()
	}
}

func (a *app) handleExternalAuthURI(rawURI string) {
	fnID, reqID, ok := parseAuthorizationURI(rawURI)
	if !ok {
		appLogger().Warn("external auth deeplink parse failed", "uri", sanitizeLogURL(rawURI))
		return
	}
	appLogger().Info("external auth deeplink received", "req_id", reqID)
	a.showMainWindow()
	a.postUI(func(c *ui.Context) {
		a.fnID.Set(fnID)
		a.openLogin(c, false)
		a.loginMessage.Set(fmt.Sprintf("%s (%s)", a.trPeek("已收到外部授权请求，请登录确认"), reqID))
	})
}

func (a *app) copyDNSSuffix() {
	suffix := strings.TrimSpace(a.status.Peek().DNS.Suffix)
	if suffix == "" {
		return
	}
	a.copyText(suffix)
}

func (a *app) copyDiagnostics() {
	raw := formatDiagnosticsJSON(effectiveDiagnostics(a.diagnostics.Peek(), a.status.Peek()), a.daemonError.Peek())
	if a.copyText(raw) {
		a.showFooterFeedback(a.trPeek("已复制"))
	}
}

func (a *app) copyCommitInfo() {
	commit := strings.TrimSpace(version.Revision)
	if commit == "" {
		commit = version.Current
	}
	a.copyText(commit)
}

func (a *app) copyText(text string) bool {
	a.mu.Lock()
	ops := a.ops
	a.mu.Unlock()
	if ops == nil {
		return false
	}
	if err := ops.CopyText(text); err != nil {
		a.daemonError.Set(err.Error())
		return false
	}
	return true
}

func (a *app) openNASInBrowser() {
	ip := strings.TrimSpace(a.diagnostics.Peek().NASAddress)
	if ip == "" {
		return
	}
	target := "http://" + ip + ":5666"
	if strings.Contains(ip, ":") {
		target = "http://[" + ip + "]:5666"
	}
	a.openExternalURL(target)
}

func (a *app) openTwofaSetupURL() {
	target := strings.TrimSpace(a.twofaSetupURL.Peek())
	if target == "" {
		return
	}
	a.openExternalURL(target)
}

func (a *app) openLogsDir() {
	a.mu.Lock()
	ops := a.ops
	a.mu.Unlock()
	if ops == nil {
		return
	}
	if err := ops.OpenLogsDir(); err != nil {
		a.daemonError.Set(err.Error())
	}
}

func (a *app) openWebsiteURL()  { a.openExternalURL("https://fncpn.rectcircle.cn/") }
func (a *app) openRepoURL()     { a.openExternalURL("https://github.com/rectcircle/fn-connect-private-network") }
func (a *app) openReleasesURL() { a.openExternalURL("https://github.com/rectcircle/fn-connect-private-network/releases") }
func (a *app) openDonateURL()   { a.openExternalURL("https://fncpn.rectcircle.cn/#donate") }

func (a *app) openExternalURL(rawURL string) {
	a.mu.Lock()
	ops := a.ops
	a.mu.Unlock()
	if ops == nil {
		return
	}
	if err := ops.OpenURL(rawURL); err != nil {
		a.daemonError.Set(err.Error())
	}
}

func (a *app) repairPrivilegedService(c *ui.Context) {
	a.mu.Lock()
	ops := a.ops
	a.mu.Unlock()
	if ops == nil {
		return
	}
	ctx := a.baseContext()
	go func() {
		err := ops.RepairPrivilegedService(ctx)
		if ctx.Err() != nil {
			return
		}
		a.postUI(func(uc *ui.Context) {
			if err != nil {
				a.daemonError.Set(err.Error())
				return
			}
			if uc != nil {
				a.refresh(uc)
			}
		})
	}()
}

func (a *app) triggerRetryFromTray() {
	a.postUI(func(c *ui.Context) {
		a.runCommand(c, client.MethodRetry)
	})
}

func (a *app) triggerSettingsFromTray() {
	a.postUI(func(*ui.Context) {
		a.openSettingsWindow()
	})
}

func (a *app) triggerAutoStartFromTray(enabled bool) {
	if a.settings != nil {
		a.settings.toggleAutoStart(enabled)
	}
}

func (a *app) triggerDonateFromTray() {
	a.openDonateURL()
}
