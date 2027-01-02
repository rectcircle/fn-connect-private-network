package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type settingsController struct {
	app *app

	mu             sync.Mutex
	autoStartMu    sync.Mutex
	autoStartSeq   uint64
	uiCtx          *ui.Context
	optimizeCancel context.CancelFunc
	speedCancel    context.CancelFunc
	flushQueued    bool
	flushTimer     *time.Timer
	points         throughputBuffer
	animEchoSent   uint64
	animEchoRecv   uint64
	animPingAt     time.Time
	animPongAt     time.Time
	animLink       string
	animStage      string
	animEpoch      time.Time

	// Navigation & general settings
	activeTab    *ui.Signal[string] // "general" or "network"
	settingsBusy *ui.Signal[bool]
	settingsErr  *ui.Signal[string]
	autoStart    *ui.Signal[bool]

	// Link priority settings
	linkFNID     *ui.Signal[string]
	links        *ui.Signal[[]client.LinkPreference]
	selectedLink *ui.Signal[string]
	linkEnabled  map[string]*ui.Signal[bool]
	linkBusy     *ui.Signal[bool]
	linkError    *ui.Signal[string]

	// Cloudflare entry & smart selection
	entryView           *ui.Signal[client.EntrySelectionView]
	entryMode           *ui.Signal[string]
	cfSnapshot          *ui.Signal[client.EntrySnapshot]
	cfStatus            *ui.Signal[client.CloudflareEntryStatus]
	cfBusy              *ui.Signal[bool]
	cfError             *ui.Signal[string]
	cfAddrFamily        *ui.Signal[string]
	cfAddrPrefix        *ui.Signal[string]
	cfAddrSuffix        *ui.Signal[string]
	cfAddrDirty         *ui.Signal[bool]
	cfAddrEditor        *ui.Signal[cf.AddressEditor]
	cfAddrError         *ui.Signal[string]
	cfOptimizing        *ui.Signal[bool]
	cfCanceling         *ui.Signal[bool]
	cfSuppressBgProg    bool
	cfRendering         bool
	renderedEntryMode   string
	renderedAddrFamily  string
	renderedAddrPrefix  string
	renderedAddrSuffix  string
	cfProgressView      *ui.Signal[cf.MeasurementView]
	cfReport            *ui.Signal[client.EntrySnapshot]
	cfReviewOpen        *ui.Signal[bool]
	cfSelectedCandidate *ui.Signal[string]
	cfHistoryOpen       *ui.Signal[bool]

	// Dedicated failure / info dialogs for Cloudflare entry flow
	cfFailureOpen    *ui.Signal[bool]
	cfFailureTitle   *ui.Signal[string]
	cfFailureSummary *ui.Signal[string]
	cfFailureDetail  *ui.Signal[string]
	cfNoticeOpen     *ui.Signal[bool]
	cfNoticeTitle    *ui.Signal[string]

	// Pending confirmation dialog for Cloudflare edit/apply or measurement preview
	confirmOpen         *ui.Signal[bool]
	confirmTitle        *ui.Signal[string]
	confirmMessage      *ui.Signal[string]
	confirmPrimaryLabel *ui.Signal[string]
	confirmAction       func()
	confirmCancel       func()

	// Speedtest
	speedTargets     *ui.Signal[[]string]
	speedPopoverOpen *ui.Signal[bool]
	speedRunning     *ui.Signal[bool]
	speedCanceling   *ui.Signal[bool]
	speedStatus      *ui.Signal[client.SpeedTestStatus]
	speedView        *ui.Signal[cf.MeasurementView]
	speedError       *ui.Signal[string]
	speedDetailsOpen *ui.Signal[bool]
}

func newSettingsController(a *app) *settingsController {
	return &settingsController{
		app:                 a,
		activeTab:           ui.NewSignal("general"),
		settingsBusy:        ui.NewSignal(false),
		settingsErr:         ui.NewSignal(""),
		autoStart:           ui.NewSignal(false),
		linkFNID:            ui.NewSignal(""),
		links:               ui.NewSignalFunc(client.DefaultLinkPreferences(), func(_, _ []client.LinkPreference) bool { return false }),
		selectedLink:        ui.NewSignal(""),
		linkEnabled:         make(map[string]*ui.Signal[bool]),
		linkBusy:            ui.NewSignal(false),
		linkError:           ui.NewSignal(""),
		entryView:           ui.NewSignalFunc(client.EntrySelectionView{}, func(_, _ client.EntrySelectionView) bool { return false }),
		entryMode:           ui.NewSignal("auto"),
		cfSnapshot:          ui.NewSignalFunc(client.EntrySnapshot{}, func(_, _ client.EntrySnapshot) bool { return false }),
		cfStatus:            ui.NewSignalFunc(client.CloudflareEntryStatus{}, func(_, _ client.CloudflareEntryStatus) bool { return false }),
		cfBusy:              ui.NewSignal(false),
		cfError:             ui.NewSignal(""),
		cfAddrFamily:        ui.NewSignal("4"),
		cfAddrPrefix:        ui.NewSignal(""),
		cfAddrSuffix:        ui.NewSignal(""),
		cfAddrDirty:         ui.NewSignal(false),
		cfAddrEditor:        ui.NewSignalFunc(cf.AddressEditor{}, func(_, _ cf.AddressEditor) bool { return false }),
		cfAddrError:         ui.NewSignal(""),
		cfOptimizing:        ui.NewSignal(false),
		cfCanceling:         ui.NewSignal(false),
		cfProgressView:      ui.NewSignalFunc(cf.MeasurementView{}, func(_, _ cf.MeasurementView) bool { return false }),
		cfReport:            ui.NewSignalFunc(client.EntrySnapshot{}, func(_, _ client.EntrySnapshot) bool { return false }),
		cfReviewOpen:        ui.NewSignal(false),
		cfSelectedCandidate: ui.NewSignal(""),
		cfHistoryOpen:       ui.NewSignal(false),
		cfFailureOpen:       ui.NewSignal(false),
		cfFailureTitle:      ui.NewSignal(""),
		cfFailureSummary:    ui.NewSignal(""),
		cfFailureDetail:     ui.NewSignal(""),
		cfNoticeOpen:        ui.NewSignal(false),
		cfNoticeTitle:       ui.NewSignal(""),
		confirmOpen:         ui.NewSignal(false),
		confirmTitle:        ui.NewSignal(""),
		confirmMessage:      ui.NewSignal(""),
		confirmPrimaryLabel: ui.NewSignal("确认"),
		speedTargets:        ui.NewSignalFunc(slices.Clone(allSpeedTestLinks), slices.Equal),
		speedPopoverOpen:    ui.NewSignal(false),
		speedRunning:        ui.NewSignal(false),
		speedCanceling:      ui.NewSignal(false),
		speedStatus:         ui.NewSignalFunc(client.SpeedTestStatus{}, func(_, _ client.SpeedTestStatus) bool { return false }),
		speedView:           ui.NewSignalFunc(cf.MeasurementView{}, func(_, _ cf.MeasurementView) bool { return false }),
		speedError:          ui.NewSignal(""),
		speedDetailsOpen:    ui.NewSignal(false),
	}
}

func (sc *settingsController) cancelStreams() {
	sc.mu.Lock()
	optCancel := sc.optimizeCancel
	sc.optimizeCancel = nil
	spdCancel := sc.speedCancel
	sc.speedCancel = nil
	flushTimer := sc.flushTimer
	sc.flushTimer = nil
	sc.flushQueued = false
	sc.mu.Unlock()
	if optCancel != nil {
		optCancel()
	}
	if spdCancel != nil {
		spdCancel()
	}
	if flushTimer != nil {
		flushTimer.Stop()
	}
}

func (sc *settingsController) loadAll(c *ui.Context) {
	ctx := sc.app.baseContext()
	sc.mu.Lock()
	startSeq := sc.autoStartSeq
	sc.mu.Unlock()
	go func() {
		autoEnabled := false
		if sc.app.ops != nil {
			sc.autoStartMu.Lock()
			autoEnabled = sc.app.ops.IsAutoStartEnabled()
			sc.autoStartMu.Unlock()
		}

		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()

		linkCfg, linkErr := fetchLinkSettings(callCtx, sc.app.backend)
		entryView, entryErr := fetchEntrySelection(callCtx, sc.app.backend)
		cfSt, cfErr := fetchCloudflareEntry(callCtx, sc.app.backend)

		if ctx.Err() != nil {
			return
		}
		sc.post(c, func() {
			if ctx.Err() != nil {
				return
			}
			sc.mu.Lock()
			sameSeq := sc.autoStartSeq == startSeq
			sc.mu.Unlock()
			if sameSeq {
				sc.autoStart.Set(autoEnabled)
				sc.app.syncTray()
			}
			if linkErr == nil {
				sc.linkFNID.Set(linkCfg.FNID)
				if len(linkCfg.Links) > 0 {
					sc.applyLinks(linkCfg.Links)
				}
				sc.linkError.Set("")
			} else {
				appLogger().Warn("settings refresh failed for link preferences; will retry on next open", "err", linkErr)
				sc.linkError.Set(describeError(linkErr, sc.app.trPeek))
			}
			if entryErr == nil {
				sc.entryView.Set(entryView)
				if entryView.Mode != "" {
					sc.cfRendering = true
					sc.renderedEntryMode = entryView.Mode
					sc.entryMode.Set(entryView.Mode)
					sc.cfRendering = false
				}
			} else {
				appLogger().Warn("settings refresh failed for entry selection; will retry on next open", "err", entryErr)
			}
			if cfErr == nil {
				sc.applyCloudflareSnapshot(cfSt)
			} else {
				appLogger().Warn("settings refresh failed for cloudflare entry; will retry on next open", "err", cfErr)
				if sc.cfSnapshot.Peek().FNID == "" {
					sc.cfError.Set(sc.app.trPeek("读取入口配置失败"))
				}
			}
		})
	}()
}

func (sc *settingsController) applyCloudflareStatus(st client.CloudflareEntryStatus) {
	sc.applyCloudflareSnapshot(client.EntrySnapshot{CloudflareEntryStatus: st})
}

func (sc *settingsController) applyCloudflareSnapshot(snap client.EntrySnapshot) {
	sc.cfRendering = true
	defer func() { sc.cfRendering = false }()

	sc.cfSnapshot.Set(snap)
	sc.cfStatus.Set(snap.CloudflareEntryStatus)

	if snap.Controls.Selection.Mode != "" {
		sc.entryView.Set(snap.Controls.Selection)
		sc.renderedEntryMode = snap.Controls.Selection.Mode
		sc.entryMode.Set(snap.Controls.Selection.Mode)
	} else if snap.Settings.Source != "" && sc.entryView.Peek().Mode == "" {
		sc.renderedEntryMode = snap.Settings.Source
		sc.entryMode.Set(snap.Settings.Source)
	}

	ed := snap.Controls.Editor
	if ed.Family == "" && !ed.Pending && len(ed.Prefixes) == 0 && ed.Suffix == "" {
		fallbackIP := strings.TrimSpace(snap.ActualIP)
		if fallbackIP == "" {
			fallbackIP = strings.TrimSpace(snap.CurrentIP)
		}
		if fallbackIP == "" {
			fallbackIP = strings.TrimSpace(snap.Settings.IP)
		}
		if fallbackIP != "" {
			ed = cf.EditAddress(cf.AddressDraft{
				Family: snap.Settings.IPVersion,
				IP:     fallbackIP,
			})
		}
	}
	editable := snap.Controls.Editable || snap.Controls.Selection.Mode == "manual"
	if !editable {
		if ed.Suffix == "" && ed.IP != "" {
			ed.Suffix = ed.IP
		}
		ed.Error = ""
	}
	if ed.Family != "" || ed.Pending || len(ed.Prefixes) > 0 || ed.Suffix != "" {
		sc.applyAddressEditor(ed)
	} else if snap.Settings.IP != "" && sc.cfAddrSuffix.Peek() == "" {
		sc.renderedAddrSuffix = snap.Settings.IP
		sc.cfAddrSuffix.Set(snap.Settings.IP)
	}

	if snap.Controls.Progress == nil {
		sc.cfSuppressBgProg = false
		if !sc.cfOptimizing.Peek() && !sc.cfReviewOpen.Peek() {
			sc.cfProgressView.Set(cf.MeasurementView{})
		}
	} else if !sc.cfSuppressBgProg && !sc.cfReviewOpen.Peek() {
		sc.cfProgressView.Set(*snap.Controls.Progress)
	}
}

func (sc *settingsController) applyAddressEditor(ed cf.AddressEditor) {
	prevRendering := sc.cfRendering
	sc.cfRendering = true
	defer func() { sc.cfRendering = prevRendering }()

	sc.cfAddrEditor.Set(ed)
	sc.cfAddrDirty.Set(false)
	if ed.Family == "6" {
		sc.renderedAddrFamily = "6"
		sc.cfAddrFamily.Set("6")
	} else if ed.Family == "4" || !ed.Pending {
		sc.renderedAddrFamily = "4"
		sc.cfAddrFamily.Set("4")
	}
	sc.renderedAddrPrefix = ed.Prefix
	sc.cfAddrPrefix.Set(ed.Prefix)
	sc.renderedAddrSuffix = ed.Suffix
	sc.cfAddrSuffix.Set(ed.Suffix)
	if ed.Error != "" {
		sc.cfAddrError.Set(sc.app.trPeek(ed.Error))
	} else {
		sc.cfAddrError.Set("")
	}
}

func (sc *settingsController) isManualAddressEditable() bool {
	snap := sc.cfSnapshot.Peek()
	return snap.Controls.Editable || snap.Controls.Selection.Mode == "manual" || sc.entryMode.Peek() == "manual"
}

func (sc *settingsController) blurManualCloudflareEntry(c *ui.Context) {
	if !sc.isManualAddressEditable() || !sc.cfAddrDirty.Peek() || sc.cfBusy.Peek() || sc.cfOptimizing.Peek() {
		return
	}
	sc.cfAddrDirty.Set(false)
	sc.submitManualCloudflareEntry(c)
}

func (sc *settingsController) loadCloudflareEntry(c *ui.Context) {
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		snap, err := fetchCloudflareEntry(callCtx, sc.app.backend)
		if ctx.Err() != nil {
			return
		}
		sc.post(c, func() {
			if err != nil {
				appLogger().Warn("cloudflare entry refresh failed; will retry on next interaction", "err", err)
				sc.cfError.Set(sc.app.trPeek("读取入口配置失败"))
				return
			}
			sc.cfError.Set("")
			sc.applyCloudflareSnapshot(snap)
		})
	}()
}

func (sc *settingsController) toggleAutoStart(enabled bool) {
	if sc.app.ops == nil {
		sc.autoStart.Set(enabled)
		sc.app.syncTray()
		return
	}
	sc.mu.Lock()
	sc.autoStartSeq++
	seq := sc.autoStartSeq
	sc.mu.Unlock()
	go func() {
		sc.autoStartMu.Lock()
		err := sc.app.ops.SetAutoStart(enabled)
		actual := sc.app.ops.IsAutoStartEnabled()
		sc.autoStartMu.Unlock()
		sc.app.postUI(func(*ui.Context) {
			sc.mu.Lock()
			stale := seq != sc.autoStartSeq
			sc.mu.Unlock()
			if stale {
				return
			}
			if err != nil {
				sc.settingsErr.Set(err.Error())
				sc.autoStart.Set(actual)
				sc.app.syncTray()
				return
			}
			sc.settingsErr.Set("")
			sc.autoStart.Set(actual)
			sc.app.syncTray()
		})
	}()
}

// --- Link priority settings ---

func (sc *settingsController) linkEnabledSig(link string, initial bool) *ui.Signal[bool] {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sig, ok := sc.linkEnabled[link]; ok {
		return sig
	}
	sig := ui.NewSignal(initial)
	sc.linkEnabled[link] = sig
	return sig
}

func (sc *settingsController) applyLinks(links []client.LinkPreference) {
	sc.links.Set(links)
	sc.mu.Lock()
	sigs := make(map[string]*ui.Signal[bool], len(sc.linkEnabled))
	for k, v := range sc.linkEnabled {
		sigs[k] = v
	}
	sc.mu.Unlock()
	for _, l := range links {
		if sig, ok := sigs[l.Link]; ok && sig.Peek() != l.Enabled {
			sig.Set(l.Enabled)
		}
	}
}

func (sc *settingsController) setLinkEnabled(c *ui.Context, link string, enabled bool) {
	next := toggleLinkPreference(sc.links.Peek(), link, enabled)
	sc.saveLinks(c, next)
}

func (sc *settingsController) selectLink(link string) {
	sc.selectedLink.Set(link)
}

func (sc *settingsController) selectedLinkIndex(links []client.LinkPreference) int {
	sel := sc.selectedLink.Get()
	if sel == "" {
		return -1
	}
	for i, l := range links {
		if l.Link == sel {
			return i
		}
	}
	return -1
}

func (sc *settingsController) moveSelectedLink(c *ui.Context, delta int) {
	links := sc.links.Peek()
	sel := sc.selectedLink.Peek()
	if sel == "" {
		return
	}
	idx := -1
	for i, l := range links {
		if l.Link == sel {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	sc.moveLink(c, idx, delta)
}

func (sc *settingsController) moveLink(c *ui.Context, index, delta int) {
	next, ok := moveLinkPreference(sc.links.Peek(), index, delta)
	if !ok {
		return
	}
	sc.saveLinks(c, next)
}

func (sc *settingsController) reorderLinks(c *ui.Context, rows []int, to int) {
	if sc.linkBusy.Peek() {
		return
	}
	cur := sc.links.Peek()
	if len(rows) == 0 || len(cur) < 2 {
		return
	}
	next := ui.MoveItems(cur, rows, to)
	if slices.Equal(cur, next) {
		return
	}
	sc.saveLinks(c, next)
}

func (sc *settingsController) resetLinks(c *ui.Context) {
	sc.saveLinks(c, client.DefaultLinkPreferences())
}

func (sc *settingsController) saveLinks(c *ui.Context, next []client.LinkPreference) {
	if sc.linkBusy.Peek() {
		return
	}
	sc.linkBusy.Set(true)
	sc.linkError.Set("")
	fnID := sc.linkFNID.Peek()
	if fnID == "" {
		fnID = sc.app.diagnostics.Peek().FNID
	}
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		saved, err := saveLinkSettings(callCtx, sc.app.backend, client.LinkSettings{
			FNID:  fnID,
			Links: next,
		})
		if ctx.Err() != nil {
			return
		}
		sc.post(c, func() {
			sc.linkBusy.Set(false)
			if err != nil {
				sc.linkError.Set(describeError(err, sc.app.trPeek))
				return
			}
			sc.linkFNID.Set(saved.FNID)
			if len(saved.Links) > 0 {
				sc.applyLinks(saved.Links)
			} else {
				sc.applyLinks(next)
			}
		})
	}()
}

// --- Cloudflare entry & smart selection ---

func (sc *settingsController) selectEntryMode(c *ui.Context, mode string) {
	if sc.cfRendering || sc.cfBusy.Peek() || mode == "" {
		return
	}
	sc.cfBusy.Set(true)
	sc.cfError.Set("")
	fnID := sc.entryView.Peek().FNID
	if fnID == "" {
		fnID = sc.app.diagnostics.Peek().FNID
	}
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		view, err := setEntrySelectionMode(callCtx, sc.app.backend, fnID, mode)
		if ctx.Err() != nil {
			return
		}
		sc.post(c, func() {
			sc.cfBusy.Set(false)
			if err != nil {
				appLogger().Error("cloudflare entry mode change failed", "mode", mode, "err", err)
				sc.cfError.Set(describeError(err, sc.app.trPeek))
				sc.loadCloudflareEntry(c)
				return
			}
			sc.cfRendering = true
			sc.entryView.Set(view)
			nextMode := mode
			if view.Mode != "" {
				nextMode = view.Mode
			}
			appLogger().Info("cloudflare entry mode changed", "mode", nextMode, "changed", view.Changed)
			sc.renderedEntryMode = nextMode
			sc.entryMode.Set(nextMode)
			snap := sc.cfSnapshot.Peek()
			snap.Controls.Selection = view
			snap.Controls.Editable = view.Editable
			snap.Controls.Smart = view.Smart
			snap.Controls.Action = view.Action
			sc.cfSnapshot.Set(snap)
			sc.cfRendering = false
			if view.Changed {
				sc.loadCloudflareEntry(c)
			}
		})
	}()
}

func (sc *settingsController) editAddress(c *ui.Context, reset, clearSuffix bool) {
	if sc.cfRendering || sc.cfBusy.Peek() {
		return
	}
	family := sc.cfAddrFamily.Peek()
	if family == "ipv6" {
		family = "6"
	} else if family == "ipv4" || family == "" {
		family = "4"
	}
	prefix := strings.TrimSpace(sc.cfAddrPrefix.Peek())
	suffix := strings.TrimSpace(sc.cfAddrSuffix.Peek())
	if reset {
		prefix = ""
		suffix = ""
	} else if clearSuffix {
		suffix = ""
	}
	draft := cf.AddressDraft{
		Family: family,
		Prefix: prefix,
		Suffix: suffix,
	}
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		editor, err := editCloudflareAddress(callCtx, sc.app.backend, draft)
		if ctx.Err() != nil {
			return
		}
		sc.post(c, func() {
			if err != nil {
				sc.cfAddrError.Set(describeError(err, sc.app.trPeek))
				sc.cfError.Set(describeError(err, sc.app.trPeek))
				return
			}
			sc.applyAddressEditor(editor)
			if editor.Error != "" {
				sc.cfError.Set(sc.app.trPeek(editor.Error))
			} else {
				sc.cfError.Set("")
			}
		})
	}()
}

func (sc *settingsController) refreshAddressEditor(c *ui.Context) {
	sc.editAddress(c, false, false)
}

func (sc *settingsController) submitManualCloudflareEntry(c *ui.Context) {
	if sc.cfBusy.Peek() {
		return
	}
	sc.cfBusy.Set(true)
	sc.cfError.Set("")
	sc.cfAddrError.Set("")
	fnID := sc.entryView.Peek().FNID
	if fnID == "" {
		fnID = sc.app.diagnostics.Peek().FNID
	}
	family := sc.cfAddrFamily.Peek()
	if family == "ipv6" {
		family = "6"
	} else if family == "ipv4" || family == "" {
		family = "4"
	}
	draft := cf.AddressDraft{
		Family: family,
		Prefix: strings.TrimSpace(sc.cfAddrPrefix.Peek()),
		Suffix: strings.TrimSpace(sc.cfAddrSuffix.Peek()),
	}
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		preview, err := prepareCloudflareEntry(callCtx, sc.app.backend, fnID, draft)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			sc.post(c, func() {
				sc.cfBusy.Set(false)
				msg := describeError(err, sc.app.trPeek)
				sc.cfAddrError.Set(msg)
				sc.cfError.Set(msg)
			})
			return
		}
		req := client.CloudflareEntryRequest{
			FNID:             fnID,
			Mode:             "manual",
			ManualAddress:    true,
			Settings:         preview.Settings,
			ExpectedSettings: &preview.Previous,
		}
		sc.post(c, func() {
			sc.cfBusy.Set(false)
			sc.applyAddressEditor(preview.Editor)
			if preview.Editor.Error != "" {
				sc.cfError.Set(sc.app.trPeek(preview.Editor.Error))
				return
			}
			if !preview.Changed {
				return
			}
			if preview.Confirm {
				sc.openConfirmWith(
					sc.app.trPeek("应用入口设置？"),
					sc.app.trPeek("当前使用 Cloudflare 时会立即重新连接，正在进行的访问可能中断。"),
					sc.app.trPeek("应用"),
					func() { sc.applyCloudflareEntryRequest(c, req) },
					func() { sc.loadCloudflareEntry(c) },
				)
				return
			}
			sc.applyCloudflareEntryRequest(c, req)
		})
	}()
}

func (sc *settingsController) applyCloudflareEntryRequest(c *ui.Context, req client.CloudflareEntryRequest) {
	if sc.cfBusy.Peek() {
		return
	}
	sc.cfBusy.Set(true)
	sc.cfError.Set("")
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		st, err := saveCloudflareEntry(callCtx, sc.app.backend, req)
		if ctx.Err() != nil {
			return
		}
		sc.post(c, func() {
			sc.cfBusy.Set(false)
			if err != nil {
				appLogger().Error("cloudflare entry save failed", "mode", req.Mode, "manual", req.ManualAddress, "err", err)
				msg := describeError(err, sc.app.trPeek)
				sc.cfAddrError.Set(msg)
				sc.cfError.Set(msg)
				sc.showEntryFailure(msg)
				return
			}
			appLogger().Info("cloudflare entry saved", "mode", req.Mode, "manual", req.ManualAddress, "actual_ip", st.ActualIP)
			sc.applyCloudflareSnapshot(st)
			sc.finishEntryInteraction(c)
		})
	}()
}

func (sc *settingsController) applyCandidateIP(c *ui.Context, ip, testedAt string) {
	if sc.cfBusy.Peek() || ip == "" {
		return
	}
	sc.cfBusy.Set(true)
	sc.cfError.Set("")
	fnID := sc.cfStatus.Peek().FNID
	if fnID == "" {
		fnID = sc.app.diagnostics.Peek().FNID
	}
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		preview, err := prepareEntryApplication(callCtx, sc.app.backend, fnID, ip, testedAt)
		if ctx.Err() != nil {
			return
		}
		sc.post(c, func() {
			sc.cfBusy.Set(false)
			if err != nil {
				msg := describeError(err, sc.app.trPeek)
				sc.cfError.Set(msg)
				sc.showEntryFailure(msg)
				return
			}
			if !preview.Changed {
				title := preview.Title
				if title == "" {
					title = sc.app.trPeek("当前已在使用所选入口")
				}
				sc.cfNoticeTitle.Set(sc.app.trPeek(title))
				sc.cfNoticeOpen.Set(true)
				return
			}
			if preview.Confirm {
				title := preview.Title
				if title == "" {
					title = sc.app.trPeek("确认切换入口 IP")
				}
				msg := preview.Message
				if msg == "" {
					msg = sc.app.trPeek("切换入口可能会短暂中断当前连接，是否继续？")
				}
				sc.openConfirmWith(
					sc.app.trPeek(title),
					sc.app.trPeek(msg),
					sc.app.trPeek("应用所选入口"),
					func() { sc.applyCloudflareEntryRequest(c, preview.Request) },
					func() { sc.finishEntryInteraction(c) },
				)
				return
			}
			sc.applyCloudflareEntryRequest(c, preview.Request)
		})
	}()
}

// optimizeEntryAction handles the single backend-driven Cloudflare action button
// (matching legacy macOS optimizeCloudflareEntry: cancel if running, else preview -> confirm -> stream).
func (sc *settingsController) optimizeEntryAction(c *ui.Context) {
	if sc.cfOptimizing.Peek() {
		sc.cancelOptimizeCloudflare()
		return
	}
	if sc.cfBusy.Peek() || sc.speedRunning.Peek() {
		return
	}
	sc.startOptimizeCloudflare(c, sc.cfSnapshot.Peek().Controls.Smart)
}

func (sc *settingsController) startOptimizeCloudflare(c *ui.Context, smart bool) {
	if sc.cfOptimizing.Peek() {
		return
	}
	sc.cfError.Set("")
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		preview, err := fetchMeasurementPreview(callCtx, sc.app.backend, "entry", "")
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			sc.post(c, func() {
				msg := describeError(err, sc.app.trPeek)
				sc.cfError.Set(msg)
				sc.showEntryFailure(msg)
			})
			return
		}
		method := strings.TrimSpace(preview.Action)
		if method == "" {
			if smart {
				method = methodOptimizeSmartCloudflare
			} else {
				method = methodOptimizeCloudflareEntry
			}
		}
		if preview.Review || len(preview.Messages) > 0 || preview.Title != "" {
			sc.post(c, func() {
				title := preview.Title
				if title == "" {
					title = sc.app.trPeek("确认开始优选")
				}
				parts := make([]string, 0, len(preview.Messages))
				for _, m := range preview.Messages {
					parts = append(parts, sc.app.trPeek(m))
				}
				msg := strings.Join(parts, "\n\n")
				sc.openConfirmWith(
					sc.app.trPeek(title),
					msg,
					sc.app.trPeek("开始测试"),
					func() { sc.runOptimizeEntry(c, method, preview.Review) },
					nil,
				)
			})
			return
		}
		sc.post(c, func() {
			sc.runOptimizeEntry(c, method, preview.Review)
		})
	}()
}

func (sc *settingsController) runOptimizeEntry(c *ui.Context, method string, review bool) {
	if sc.cfOptimizing.Peek() {
		return
	}
	optCtx, cancel := context.WithCancel(sc.app.baseContext())
	sc.mu.Lock()
	if sc.optimizeCancel != nil {
		sc.optimizeCancel()
	}
	sc.optimizeCancel = cancel
	sc.mu.Unlock()

	sc.cfOptimizing.Set(true)
	sc.cfCanceling.Set(false)
	sc.cfSuppressBgProg = false
	sc.cfError.Set("")
	sc.cfReviewOpen.Set(false)
	sc.cfProgressView.Set(cf.MeasurementView{})
	appLogger().Info("cloudflare optimize started", "method", method, "review", review)

	go func() {
		defer func() {
			sc.mu.Lock()
			sc.optimizeCancel = nil
			sc.mu.Unlock()
			cancel()
		}()
		last, err := streamOptimizeEntry(optCtx, sc.app.backend, method, func(snap client.EntrySnapshot) {
			sc.post(c, func() {
				if !sc.cfOptimizing.Peek() {
					return
				}
				prevSnap := sc.cfSnapshot.Peek()
				if snap.Controls.Action == "" && len(snap.Controls.Selection.Titles) == 0 && snap.Controls.Current == nil && len(snap.Controls.History) == 0 {
					snap.Controls = prevSnap.Controls
				}
				if snap.CurrentIP == "" && prevSnap.CurrentIP != "" {
					snap.CurrentIP = prevSnap.CurrentIP
				}
				if snap.ActualIP == "" && prevSnap.ActualIP != "" {
					snap.ActualIP = prevSnap.ActualIP
				}
				if snap.TestedAt == "" && prevSnap.TestedAt != "" {
					snap.TestedAt = prevSnap.TestedAt
				}
				sc.cfStatus.Set(snap.CloudflareEntryStatus)
				sc.cfSnapshot.Set(snap)
				if len(snap.View.Steps) > 0 || len(snap.View.Rows) > 0 || snap.View.Summary != "" {
					sc.cfProgressView.Set(snap.View)
				}
			})
		})
		sc.post(c, func() {
			sc.cfOptimizing.Set(false)
			sc.cfCanceling.Set(false)
			if errors.Is(err, context.Canceled) {
				appLogger().Info("cloudflare optimize canceled", "method", method)
				sc.cfSuppressBgProg = true
				sc.finishEntryInteraction(c)
				return
			}
			if err != nil {
				appLogger().Error("cloudflare optimize failed", "method", method, "err", err)
				msg := describeError(err, sc.app.trPeek)
				sc.cfError.Set(msg)
				sc.showEntryFailure(msg)
				return
			}
			appLogger().Info("cloudflare optimize finished", "method", method, "stage", last.Stage, "outcome", last.Outcome, "review", review)
			if last.Stage != "" || last.Outcome != "" {
				sc.applyCloudflareSnapshot(last)
			}
			if len(last.View.Steps) > 0 || len(last.View.Rows) > 0 || last.View.Summary != "" {
				sc.cfProgressView.Set(last.View)
			}
			if review {
				sc.cfReport.Set(last)
				sc.cfSelectedCandidate.Set(defaultRecommendedCandidate(last.View.Rows))
				sc.cfReviewOpen.Set(true)
				return
			}
			sc.finishEntryInteraction(c)
		})
	}()
}

func (sc *settingsController) cancelOptimizeCloudflare() {
	sc.cfCanceling.Set(true)
	sc.mu.Lock()
	cancel := sc.optimizeCancel
	sc.optimizeCancel = nil
	sc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (sc *settingsController) applySelectedReviewCandidate(c *ui.Context) {
	report := sc.cfReport.Peek()
	ip := sc.cfSelectedCandidate.Peek()
	if report.ApplyBlocked || !isCandidateEligible(report.View.Rows, ip) {
		return
	}
	sc.cfReviewOpen.Set(false)
	sc.applyCandidateIP(c, ip, report.TestedAt)
}

func (sc *settingsController) dismissReview(c *ui.Context) {
	sc.cfReviewOpen.Set(false)
	sc.finishEntryInteraction(c)
}

func (sc *settingsController) finishEntryInteraction(c *ui.Context) {
	sc.cfProgressView.Set(cf.MeasurementView{})
	sc.cfOptimizing.Set(false)
	sc.cfCanceling.Set(false)
	if st := sc.cfStatus.Peek(); st.Message != "" || st.Stage != "" {
		st.Message = ""
		st.Stage = ""
		sc.cfStatus.Set(st)
	}
	sc.loadCloudflareEntry(c)
}

func (sc *settingsController) showEntryFailure(detail string) {
	sc.cfFailureTitle.Set(sc.app.trPeek("入口测试或应用未完成"))
	sc.cfFailureSummary.Set(sc.app.trPeek("本次测试或应用失败，已保留原配置"))
	sc.cfFailureDetail.Set(detail)
	sc.cfFailureOpen.Set(true)
}

func (sc *settingsController) dismissEntryFailure(c *ui.Context) {
	sc.cfFailureOpen.Set(false)
	sc.finishEntryInteraction(c)
}

func (sc *settingsController) dismissEntryNotice(c *ui.Context) {
	sc.cfNoticeOpen.Set(false)
	sc.finishEntryInteraction(c)
}

// --- Speedtest ---

func (sc *settingsController) toggleSpeedTarget(link string) {
	next := toggleSpeedTestTarget(sc.speedTargets.Peek(), link)
	sc.speedTargets.Set(next)
}

func (sc *settingsController) startSpeedTest(c *ui.Context) {
	if sc.speedRunning.Peek() || sc.cfBusy.Peek() || sc.cfOptimizing.Peek() {
		return
	}
	sc.speedPopoverOpen.Set(false)
	target := speedTestTargetParam(sc.speedTargets.Peek())
	sc.speedError.Set("")
	ctx := sc.app.baseContext()
	go func() {
		callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		preview, err := fetchMeasurementPreview(callCtx, sc.app.backend, "link", target)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			appLogger().Error("speedtest preview failed", "target", target, "err", err)
			sc.post(c, func() {
				sc.speedError.Set(describeError(err, sc.app.trPeek))
			})
			return
		}
		runTarget := target
		if strings.TrimSpace(preview.Link) != "" {
			runTarget = preview.Link
		}
		if preview.Review || len(preview.Messages) > 0 || preview.Title != "" {
			sc.post(c, func() {
				title := preview.Title
				if title == "" {
					title = sc.app.trPeek("确认开始测速")
				} else {
					title = sc.app.trPeek(title)
				}
				parts := make([]string, 0, len(preview.Messages))
				for _, m := range preview.Messages {
					parts = append(parts, sc.app.trPeek(m))
				}
				msg := strings.Join(parts, "\n\n")
				sc.openConfirm(title, msg, func() {
					sc.runSpeedTest(c, runTarget)
				})
			})
			return
		}
		sc.post(c, func() {
			sc.runSpeedTest(c, runTarget)
		})
	}()
}

func (sc *settingsController) resetSpeedAnim() {
	sc.points.reset()
	sc.mu.Lock()
	sc.animEchoSent = 0
	sc.animEchoRecv = 0
	sc.animPingAt = time.Time{}
	sc.animPongAt = time.Time{}
	sc.animLink = ""
	sc.animStage = ""
	sc.animEpoch = time.Now()
	sc.mu.Unlock()
}

func (sc *settingsController) recordSpeedStatus(st client.SpeedTestStatus, now time.Time) {
	sc.points.record(st)
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.animEpoch.IsZero() {
		sc.animEpoch = now
	}
	if (sc.animStage != "" && !isSameSpeedTestStageFamily(sc.animStage, st.Stage)) ||
		(sc.animLink != "" && sc.animLink != st.Link) {
		sc.animEchoSent = 0
		sc.animEchoRecv = 0
		sc.animPingAt = time.Time{}
		sc.animPongAt = time.Time{}
	}
	sc.animLink = st.Link
	sc.animStage = st.Stage

	if st.EchoSent != sc.animEchoSent {
		sc.animEchoSent = st.EchoSent
		if sc.animPongAt.IsZero() || now.Sub(sc.animPongAt) >= 600*time.Millisecond {
			sc.animPingAt = now
		}
	}
	if st.EchoReceived != sc.animEchoRecv {
		sc.animEchoRecv = st.EchoReceived
		pongAt := now
		if !sc.animPingAt.IsZero() {
			minPong := sc.animPingAt.Add(250 * time.Millisecond)
			if minPong.After(pongAt) {
				pongAt = minPong
			}
		}
		sc.animPongAt = pongAt
	}
}

func (sc *settingsController) speedAnimSnapshot() speedTestAnimSnapshot {
	sc.mu.Lock()
	snap := speedTestAnimSnapshot{
		status:       sc.speedStatus.Peek(),
		points:       sc.points.snapshot(),
		echoSent:     sc.animEchoSent,
		echoReceived: sc.animEchoRecv,
		pingAt:       sc.animPingAt,
		pongAt:       sc.animPongAt,
		epoch:        sc.animEpoch,
	}
	sc.mu.Unlock()
	return snap
}

func (sc *settingsController) runSpeedTest(c *ui.Context, target string) {
	if sc.speedRunning.Peek() {
		return
	}
	spdCtx, cancel := context.WithCancel(sc.app.baseContext())
	sc.mu.Lock()
	if sc.speedCancel != nil {
		sc.speedCancel()
	}
	sc.speedCancel = cancel
	sc.mu.Unlock()

	sc.resetSpeedAnim()
	sc.speedRunning.Set(true)
	sc.speedView.Set(cf.MeasurementView{})
	sc.speedError.Set("")
	appLogger().Info("speedtest started", "target", target)

	go func() {
		defer func() {
			sc.mu.Lock()
			sc.speedCancel = nil
			sc.mu.Unlock()
			cancel()
		}()
		last, err := streamSpeedTest(spdCtx, sc.app.backend, target, func(snap speedTestSnapshot) {
			sc.recordSpeedStatus(snap.SpeedTestStatus, time.Now())
			sc.post(c, func() {
				if !sc.speedRunning.Peek() {
					return
				}
				sc.speedStatus.Set(snap.SpeedTestStatus)
				sc.speedView.Set(snap.View)
			})
		})
		sc.post(c, func() {
			sc.speedRunning.Set(false)
			if errors.Is(err, context.Canceled) {
				appLogger().Info("speedtest canceled", "target", target)
				finalSt := last.SpeedTestStatus
				if finalSt.Stage == "" && finalSt.Link == "" {
					finalSt = sc.speedStatus.Peek()
				}
				finalSt.Active = false
				finalSt.Stage = "canceled"
				finalSt.Topology.Flow = ""
				sc.recordSpeedStatus(finalSt, time.Now())
				sc.speedStatus.Set(finalSt)
				return
			}
			if err != nil {
				appLogger().Error("speedtest failed", "target", target, "err", err)
				finalSt := last.SpeedTestStatus
				if finalSt.Stage == "" && finalSt.Link == "" {
					finalSt = sc.speedStatus.Peek()
				}
				finalSt.Active = false
				finalSt.Stage = "failed"
				finalSt.Topology.Flow = ""
				sc.recordSpeedStatus(finalSt, time.Now())
				sc.speedStatus.Set(finalSt)
				sc.speedError.Set(describeError(err, sc.app.trPeek))
				return
			}
			appLogger().Info("speedtest finished", "target", target, "stage", last.Stage, "outcome", last.Outcome, "results", len(last.Results))
			if last.Stage != "" || last.Outcome != "" || len(last.Results) > 0 {
				last.Active = false
				sc.recordSpeedStatus(last.SpeedTestStatus, time.Now())
				sc.speedStatus.Set(last.SpeedTestStatus)
				sc.speedView.Set(last.View)
			}
			if failures := formatSpeedTestFailures(last, sc.app.trPeek); failures != "" {
				sc.speedError.Set(failures)
			} else if last.Error != "" {
				sc.speedError.Set(sc.app.trPeek(cf.FailureSummary(last.Error)))
			}
		})
	}()
}

func (sc *settingsController) cancelSpeedTest() {
	sc.mu.Lock()
	cancel := sc.speedCancel
	sc.speedCancel = nil
	sc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// --- Dialog & UI thread helpers ---

func (sc *settingsController) openConfirm(title, message string, onConfirm func()) {
	sc.openConfirmWith(title, message, sc.app.trPeek("确认"), onConfirm, nil)
}

func (sc *settingsController) openConfirmWith(title, message, primaryLabel string, onConfirm, onCancel func()) {
	sc.confirmAction = onConfirm
	sc.confirmCancel = onCancel
	sc.confirmTitle.Set(title)
	sc.confirmMessage.Set(message)
	if primaryLabel == "" {
		primaryLabel = sc.app.trPeek("确认")
	}
	sc.confirmPrimaryLabel.Set(primaryLabel)
	sc.confirmOpen.Set(true)
}

func (sc *settingsController) runConfirm() {
	act := sc.confirmAction
	sc.confirmAction = nil
	sc.confirmCancel = nil
	sc.confirmOpen.Set(false)
	if act != nil {
		act()
	}
}

func (sc *settingsController) dismissConfirm() {
	cancel := sc.confirmCancel
	sc.confirmAction = nil
	sc.confirmCancel = nil
	sc.confirmOpen.Set(false)
	if cancel != nil {
		cancel()
	}
}

func (sc *settingsController) setUIContext(c *ui.Context) {
	sc.mu.Lock()
	sc.uiCtx = c
	sc.mu.Unlock()
}

const occludedAXFlushDelay = 120 * time.Millisecond

func (sc *settingsController) scheduleOccludedFlush(c *ui.Context) {
	if c == nil {
		sc.mu.Lock()
		c = sc.uiCtx
		sc.mu.Unlock()
	}
	sc.mu.Lock()
	alreadyQueued := sc.flushQueued
	sc.flushQueued = true
	if sc.flushTimer != nil {
		sc.flushTimer.Stop()
	}
	ctx := sc.app.baseContext()
	sc.flushTimer = time.AfterFunc(occludedAXFlushDelay, func() {
		if ctx.Err() != nil {
			return
		}
		target := c
		if target == nil {
			sc.mu.Lock()
			target = sc.uiCtx
			sc.mu.Unlock()
		}
		if target != nil {
			target.Post(func() {
				sc.app.flushSettingsWindowIfOccluded()
			})
			return
		}
		sc.app.postUI(func(*ui.Context) {
			sc.app.flushSettingsWindowIfOccluded()
		})
	})
	sc.mu.Unlock()

	if alreadyQueued {
		return
	}
	runFlush := func() {
		sc.mu.Lock()
		sc.flushQueued = false
		sc.mu.Unlock()
		sc.app.flushSettingsWindowIfOccluded()
	}
	if c != nil {
		c.Post(runFlush)
		return
	}
	sc.app.postUI(func(*ui.Context) { runFlush() })
}

func (sc *settingsController) post(c *ui.Context, fn func()) {
	if c == nil {
		sc.mu.Lock()
		c = sc.uiCtx
		sc.mu.Unlock()
	}
	if c != nil {
		c.Post(func() {
			fn()
			sc.scheduleOccludedFlush(c)
		})
		return
	}
	sc.app.postUI(func(ctx *ui.Context) {
		fn()
		sc.scheduleOccludedFlush(ctx)
	})
}

// Unused import guard for model.
var _ = model.ErrorVersionIncompatible
