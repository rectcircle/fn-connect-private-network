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
	linkFNID    *ui.Signal[string]
	links       *ui.Signal[[]client.LinkPreference]
	linkEnabled map[string]*ui.Signal[bool]
	linkBusy    *ui.Signal[bool]
	linkError   *ui.Signal[string]

	// Cloudflare entry & smart selection
	entryView       *ui.Signal[client.EntrySelectionView]
	entryMode       *ui.Signal[string]
	cfStatus        *ui.Signal[client.CloudflareEntryStatus]
	cfBusy          *ui.Signal[bool]
	cfError         *ui.Signal[string]
	cfAddrFamily    *ui.Signal[string]
	cfAddrPrefix    *ui.Signal[string]
	cfAddrSuffix    *ui.Signal[string]
	cfAddrEditor    *ui.Signal[cf.AddressEditor]
	cfOptimizing    *ui.Signal[bool]
	cfHistoryOpen   *ui.Signal[bool]

	// Pending confirmation dialog for Cloudflare edit/apply or measurement preview
	confirmOpen     *ui.Signal[bool]
	confirmTitle    *ui.Signal[string]
	confirmMessage  *ui.Signal[string]
	confirmAction   func()

	// Speedtest
	speedTargets       *ui.Signal[[]string]
	speedPopoverOpen   *ui.Signal[bool]
	speedRunning       *ui.Signal[bool]
	speedStatus        *ui.Signal[client.SpeedTestStatus]
	speedError         *ui.Signal[string]
	speedDetailsOpen   *ui.Signal[bool]
}

func newSettingsController(a *app) *settingsController {
	return &settingsController{
		app:             a,
		activeTab:       ui.NewSignal("general"),
		settingsBusy:    ui.NewSignal(false),
		settingsErr:     ui.NewSignal(""),
		autoStart:       ui.NewSignal(false),
		linkFNID:        ui.NewSignal(""),
		links:           ui.NewSignalFunc(client.DefaultLinkPreferences(), func(_, _ []client.LinkPreference) bool { return false }),
		linkEnabled:     make(map[string]*ui.Signal[bool]),
		linkBusy:        ui.NewSignal(false),
		linkError:       ui.NewSignal(""),
		entryView:       ui.NewSignalFunc(client.EntrySelectionView{}, func(_, _ client.EntrySelectionView) bool { return false }),
		entryMode:       ui.NewSignal("auto"),
		cfStatus:        ui.NewSignalFunc(client.CloudflareEntryStatus{}, func(_, _ client.CloudflareEntryStatus) bool { return false }),
		cfBusy:          ui.NewSignal(false),
		cfError:         ui.NewSignal(""),
		cfAddrFamily:    ui.NewSignal("ipv4"),
		cfAddrPrefix:    ui.NewSignal(""),
		cfAddrSuffix:    ui.NewSignal(""),
		cfAddrEditor:    ui.NewSignalFunc(cf.AddressEditor{}, func(_, _ cf.AddressEditor) bool { return false }),
		cfOptimizing:    ui.NewSignal(false),
		cfHistoryOpen:   ui.NewSignal(false),
		confirmOpen:     ui.NewSignal(false),
		confirmTitle:    ui.NewSignal(""),
		confirmMessage:  ui.NewSignal(""),
		speedTargets:    ui.NewSignalFunc(slices.Clone(allSpeedTestLinks), slices.Equal),
		speedPopoverOpen: ui.NewSignal(false),
		speedRunning:    ui.NewSignal(false),
		speedStatus:     ui.NewSignalFunc(client.SpeedTestStatus{}, func(_, _ client.SpeedTestStatus) bool { return false }),
		speedError:      ui.NewSignal(""),
		speedDetailsOpen: ui.NewSignal(false),
	}
}

func (sc *settingsController) cancelStreams() {
	sc.mu.Lock()
	optCancel := sc.optimizeCancel
	sc.optimizeCancel = nil
	spdCancel := sc.speedCancel
	sc.speedCancel = nil
	sc.mu.Unlock()
	if optCancel != nil {
		optCancel()
	}
	if spdCancel != nil {
		spdCancel()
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
		post := func(fn func()) {
			if c != nil {
				c.Post(fn)
			} else {
				sc.app.postUI(func(*ui.Context) { fn() })
			}
		}
		post(func() {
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
				sc.linkError.Set(describeError(linkErr, sc.app.trPeek))
			}
			if entryErr == nil {
				sc.entryView.Set(entryView)
				if entryView.Mode != "" {
					sc.entryMode.Set(entryView.Mode)
				}
			}
			if cfErr == nil {
				sc.applyCloudflareStatus(cfSt)
			}
		})
	}()
}

func (sc *settingsController) applyCloudflareStatus(st client.CloudflareEntryStatus) {
	sc.cfStatus.Set(st)
	if st.Settings.Source != "" {
		sc.entryMode.Set(st.Settings.Source)
	}
	if st.Settings.IP != "" && sc.cfAddrSuffix.Peek() == "" {
		sc.cfAddrSuffix.Set(st.Settings.IP)
	}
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
			sc.app.showToast(sc.app.trPeek("链路优先级已保存"))
		})
	}()
}

// --- Cloudflare entry & smart selection ---

func (sc *settingsController) selectEntryMode(c *ui.Context, mode string) {
	if sc.cfBusy.Peek() || mode == "" {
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
				sc.cfError.Set(describeError(err, sc.app.trPeek))
				return
			}
			sc.entryView.Set(view)
			sc.entryMode.Set(mode)
			sc.app.showToast(sc.app.trPeek("入口策略已更新"))
		})
	}()
}

func (sc *settingsController) refreshAddressEditor(c *ui.Context) {
	draft := cf.AddressDraft{
		Family: sc.cfAddrFamily.Peek(),
		Prefix: strings.TrimSpace(sc.cfAddrPrefix.Peek()),
		Suffix: strings.TrimSpace(sc.cfAddrSuffix.Peek()),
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
				sc.cfError.Set(describeError(err, sc.app.trPeek))
				return
			}
			sc.cfAddrEditor.Set(editor)
			if editor.Error != "" {
				sc.cfError.Set(editor.Error)
			} else {
				sc.cfError.Set("")
			}
		})
	}()
}

func (sc *settingsController) submitManualCloudflareEntry(c *ui.Context) {
	if sc.cfBusy.Peek() {
		return
	}
	sc.cfBusy.Set(true)
	sc.cfError.Set("")
	fnID := sc.entryView.Peek().FNID
	if fnID == "" {
		fnID = sc.app.diagnostics.Peek().FNID
	}
	draft := cf.AddressDraft{
		Family: sc.cfAddrFamily.Peek(),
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
				sc.cfError.Set(describeError(err, sc.app.trPeek))
			})
			return
		}
		req := client.CloudflareEntryRequest{
			FNID:          fnID,
			Mode:          "manual",
			ManualAddress: true,
			Settings:      preview.Settings,
		}
		sc.post(c, func() {
			sc.cfBusy.Set(false)
			sc.cfAddrEditor.Set(preview.Editor)
			if preview.Editor.Error != "" {
				sc.cfError.Set(preview.Editor.Error)
				return
			}
			if preview.Confirm {
				sc.openConfirm(
					sc.app.trPeek("确认应用 Cloudflare 入口"),
					sc.app.trPeek("更改入口地址可能会短暂重连当前隧道，是否继续？"),
					func() { sc.applyCloudflareEntryRequest(c, req) },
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
				sc.cfError.Set(describeError(err, sc.app.trPeek))
				return
			}
			sc.applyCloudflareStatus(st)
			sc.app.showToast(sc.app.trPeek("Cloudflare 入口已应用"))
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
				sc.cfError.Set(describeError(err, sc.app.trPeek))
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
				sc.openConfirm(title, msg, func() {
					sc.applyCloudflareEntryRequest(c, preview.Request)
				})
				return
			}
			sc.applyCloudflareEntryRequest(c, preview.Request)
		})
	}()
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
				sc.cfError.Set(describeError(err, sc.app.trPeek))
			})
			return
		}
		if preview.Review || len(preview.Messages) > 0 || preview.Title != "" {
			sc.post(c, func() {
				title := preview.Title
				if title == "" {
					title = sc.app.trPeek("确认开始优选")
				}
				msg := strings.Join(preview.Messages, "\n\n")
				sc.openConfirm(title, msg, func() {
					sc.runOptimizeCloudflare(c, smart)
				})
			})
			return
		}
		sc.post(c, func() {
			sc.runOptimizeCloudflare(c, smart)
		})
	}()
}

func (sc *settingsController) runOptimizeCloudflare(c *ui.Context, smart bool) {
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
	sc.cfError.Set("")

	go func() {
		defer func() {
			sc.mu.Lock()
			sc.optimizeCancel = nil
			sc.mu.Unlock()
			cancel()
		}()
		last, err := streamOptimizeCloudflareEntry(optCtx, sc.app.backend, smart, func(st client.CloudflareEntryStatus) {
			sc.post(c, func() {
				sc.applyCloudflareStatus(st)
			})
		})
		sc.post(c, func() {
			sc.cfOptimizing.Set(false)
			if last.Stage != "" || last.Outcome != "" {
				sc.applyCloudflareStatus(last)
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				sc.cfError.Set(describeError(err, sc.app.trPeek))
			} else if errors.Is(err, context.Canceled) {
				sc.app.showToast(sc.app.trPeek("已取消优选"))
			} else {
				sc.app.showToast(sc.app.trPeek("入口优选完成"))
			}
		})
	}()
}

func (sc *settingsController) cancelOptimizeCloudflare() {
	sc.mu.Lock()
	cancel := sc.optimizeCancel
	sc.optimizeCancel = nil
	sc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// --- Speedtest ---

func (sc *settingsController) toggleSpeedTarget(link string) {
	next := toggleSpeedTestTarget(sc.speedTargets.Peek(), link)
	sc.speedTargets.Set(next)
}

func (sc *settingsController) startSpeedTest(c *ui.Context) {
	if sc.speedRunning.Peek() {
		return
	}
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
				}
				msg := strings.Join(preview.Messages, "\n\n")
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
	sc.speedError.Set("")

	go func() {
		defer func() {
			sc.mu.Lock()
			sc.speedCancel = nil
			sc.mu.Unlock()
			cancel()
		}()
		last, err := streamSpeedTest(spdCtx, sc.app.backend, target, func(st client.SpeedTestStatus) {
			sc.recordSpeedStatus(st, time.Now())
			sc.post(c, func() {
				sc.speedStatus.Set(st)
			})
		})
		sc.post(c, func() {
			sc.speedRunning.Set(false)
			if errors.Is(err, context.Canceled) {
				finalSt := last
				if finalSt.Stage == "" && finalSt.Link == "" {
					finalSt = sc.speedStatus.Peek()
				}
				finalSt.Active = false
				finalSt.Stage = "canceled"
				finalSt.Topology.Flow = ""
				sc.recordSpeedStatus(finalSt, time.Now())
				sc.speedStatus.Set(finalSt)
				sc.app.showToast(sc.app.trPeek("已取消测速"))
				return
			}
			if err != nil {
				finalSt := last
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
			if last.Stage != "" || last.Outcome != "" || len(last.Results) > 0 {
				sc.recordSpeedStatus(last, time.Now())
				sc.speedStatus.Set(last)
			}
			sc.app.showToast(sc.app.trPeek("测速完成"))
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
	sc.confirmAction = onConfirm
	sc.confirmTitle.Set(title)
	sc.confirmMessage.Set(message)
	sc.confirmOpen.Set(true)
}

func (sc *settingsController) runConfirm() {
	act := sc.confirmAction
	sc.confirmAction = nil
	sc.confirmOpen.Set(false)
	if act != nil {
		act()
	}
}

func (sc *settingsController) dismissConfirm() {
	sc.confirmAction = nil
	sc.confirmOpen.Set(false)
}

func (sc *settingsController) setUIContext(c *ui.Context) {
	sc.mu.Lock()
	sc.uiCtx = c
	sc.mu.Unlock()
}

func (sc *settingsController) post(c *ui.Context, fn func()) {
	if c == nil {
		sc.mu.Lock()
		c = sc.uiCtx
		sc.mu.Unlock()
	}
	if c != nil {
		c.Post(fn)
		return
	}
	sc.app.postUI(func(*ui.Context) { fn() })
}

// Unused import guard for model.
var _ = model.ErrorVersionIncompatible
