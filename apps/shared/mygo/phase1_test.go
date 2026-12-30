package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type fakePlatformOps struct {
	mu                sync.Mutex
	autoStart         bool
	setAutoStartCalls int
	setAutoStartErr   error
	openedURLs        []string
	openedLogs        int
	copiedTexts       []string
	notifiedCnt       int
	notifiedTitle     string
	notifiedBody      string
	repairCalled      int
}

func (f *fakePlatformOps) IsAutoStartEnabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.autoStart
}
func (f *fakePlatformOps) SetAutoStart(enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setAutoStartCalls++
	if f.setAutoStartErr != nil {
		return f.setAutoStartErr
	}
	f.autoStart = enabled
	return nil
}
func (f *fakePlatformOps) autoStartCallCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.setAutoStartCalls
}
func (f *fakePlatformOps) setAutoStartError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setAutoStartErr = err
}
func (f *fakePlatformOps) OpenURL(rawURL string) error {
	f.mu.Lock()
	f.openedURLs = append(f.openedURLs, rawURL)
	f.mu.Unlock()
	return nil
}
func (f *fakePlatformOps) OpenLogsDir() error {
	f.mu.Lock()
	f.openedLogs++
	f.mu.Unlock()
	return nil
}
func (f *fakePlatformOps) CopyText(text string) error {
	f.mu.Lock()
	f.copiedTexts = append(f.copiedTexts, text)
	f.mu.Unlock()
	return nil
}
func (f *fakePlatformOps) NotifyPrivilegedUnavailable(title, body string) {
	f.mu.Lock()
	f.notifiedCnt++
	f.notifiedTitle = title
	f.notifiedBody = body
	f.mu.Unlock()
}
func (f *fakePlatformOps) RepairPrivilegedService(context.Context) error {
	f.mu.Lock()
	f.repairCalled++
	f.mu.Unlock()
	return nil
}
func (f *fakePlatformOps) CanRepairPrivilegedService() bool { return true }

type fakeSettingsHost struct {
	mu     sync.Mutex
	opened int
	closed int
}

func (h *fakeSettingsHost) Open()  { h.mu.Lock(); h.opened++; h.mu.Unlock() }
func (h *fakeSettingsHost) Close() { h.mu.Lock(); h.closed++; h.mu.Unlock() }

type phase1Backend struct {
	*fakeDaemon
	p1Mu            sync.Mutex
	linkSettings    client.LinkSettings
	entryView       client.EntrySelectionView
	cfStatus        client.CloudflareEntryStatus
	addrEditor      cf.AddressEditor
	previewConfirm  bool
	measureReview   bool
	streamBlock     chan struct{}
	streamCanceled  bool
}

func newPhase1Backend(initial model.ClientStatus) *phase1Backend {
	return &phase1Backend{
		fakeDaemon: newFakeDaemon(initial),
		linkSettings: client.LinkSettings{
			FNID:  "home-nas",
			Links: client.DefaultLinkPreferences(),
		},
		entryView: client.EntrySelectionView{
			FNID: "home-nas",
			Mode: "auto",
		},
		cfStatus: client.CloudflareEntryStatus{
			FNID:       "home-nas",
			CurrentIP:  "104.16.132.229",
			TestedAt:   "2026-12-18T02:00:00Z",
			Candidates: []string{"104.16.132.229", "104.16.133.229"},
		},
		addrEditor: cf.AddressEditor{
			AddressDraft: cf.AddressDraft{Family: "ipv4", IP: "104.16.132.229"},
		},
	}
}

func (b *phase1Backend) Call(ctx context.Context, method string, params, result any) error {
	switch method {
	case client.MethodLinkSettings:
		b.record(method, params)
		b.p1Mu.Lock()
		out := b.linkSettings
		b.p1Mu.Unlock()
		return assignJSON(result, out)
	case client.MethodSetLinkSettings:
		b.record(method, params)
		var req client.LinkSettings
		_ = assignJSON(&req, params)
		b.p1Mu.Lock()
		b.linkSettings = req
		b.p1Mu.Unlock()
		return assignJSON(result, req)
	case methodEntrySelection:
		b.record(method, params)
		b.p1Mu.Lock()
		if m, ok := params.(map[string]string); ok && m["mode"] != "" {
			b.entryView.Mode = m["mode"]
		}
		out := b.entryView
		b.p1Mu.Unlock()
		return assignJSON(result, out)
	case methodCloudflareEntry:
		b.record(method, params)
		b.p1Mu.Lock()
		out := b.cfStatus
		b.p1Mu.Unlock()
		return assignJSON(result, out)
	case methodCloudflareAddress:
		b.record(method, params)
		b.p1Mu.Lock()
		out := b.addrEditor
		b.p1Mu.Unlock()
		return assignJSON(result, out)
	case methodPrepareCloudflareEntry:
		b.record(method, params)
		b.p1Mu.Lock()
		confirm := b.previewConfirm
		editor := b.addrEditor
		b.p1Mu.Unlock()
		return assignJSON(result, client.EntryEditPreview{
			Editor:   editor,
			Settings: model.CloudflareEntry{IPVersion: "4", IP: "104.16.132.229", Source: "manual"},
			Changed:  true,
			Confirm:  confirm,
		})
	case methodSetCloudflareEntry:
		b.record(method, params)
		b.p1Mu.Lock()
		b.cfStatus.CurrentIP = "104.16.133.229"
		out := b.cfStatus
		b.p1Mu.Unlock()
		return assignJSON(result, out)
	case methodPrepareEntryApplication:
		b.record(method, params)
		b.p1Mu.Lock()
		confirm := b.previewConfirm
		b.p1Mu.Unlock()
		return assignJSON(result, client.EntryApplicationPreview{
			Changed: true,
			Confirm: confirm,
			Title:   "确认切换入口 IP",
			Message: "切换入口将重连",
			Request: client.CloudflareEntryRequest{
				FNID:     "home-nas",
				Settings: model.CloudflareEntry{IPVersion: "4", IP: "104.16.133.229", Source: "manual"},
			},
		})
	case methodMeasurementPreview:
		b.record(method, params)
		var req client.MeasurementPreviewRequest
		_ = assignJSON(&req, params)
		if req.Kind != "entry" && req.Kind != "link" {
			return errors.New("未知的测速项目")
		}
		b.p1Mu.Lock()
		review := b.measureReview
		b.p1Mu.Unlock()
		return assignJSON(result, client.MeasurementPreview{
			Title:    "确认测速",
			Messages: []string{"测速将消耗少量流量"},
			Link:     req.Link,
			Review:   review,
		})
	default:
		return b.fakeDaemon.Call(ctx, method, params, result)
	}
}

func (b *phase1Backend) Stream(ctx context.Context, method string, params any, handle func(json.RawMessage) (bool, error)) error {
	b.record(method, params)
	b.p1Mu.Lock()
	block := b.streamBlock
	b.p1Mu.Unlock()

	switch method {
	case methodOptimizeCloudflareEntry, methodOptimizeSmartCloudflare:
		msg1, _ := json.Marshal(client.CloudflareEntryStatus{
			FNID: "home-nas", Stage: "testing", Candidate: 1, Total: 2, Mbps: 42.5, Message: "testing 1/2",
		})
		if done, err := handle(msg1); done || err != nil {
			return err
		}
		if block != nil {
			select {
			case <-ctx.Done():
				b.p1Mu.Lock()
				b.streamCanceled = true
				b.p1Mu.Unlock()
				return ctx.Err()
			case <-block:
			}
		}
		doneStatus := client.CloudflareEntryStatus{
			FNID: "home-nas", Stage: "complete", Outcome: "ok", CurrentIP: "104.16.133.229",
			Candidates: []string{"104.16.133.229", "104.16.132.229"},
		}
		b.p1Mu.Lock()
		b.cfStatus = doneStatus
		b.p1Mu.Unlock()
		msg2, _ := json.Marshal(doneStatus)
		_, err := handle(msg2)
		return err
	case client.MethodSpeedTest:
		lat := 18.4
		dl := 125.6
		ul := 48.2
		msg1, _ := json.Marshal(client.SpeedTestStatus{
			FNID: "home-nas", Stage: "download", Link: "ipv6", Active: true, Mbps: 88.2, RTTMS: 18.4, Progress: 0.5, SampleElapsedMS: 500,
		})
		if done, err := handle(msg1); done || err != nil {
			return err
		}
		if block != nil {
			select {
			case <-ctx.Done():
				b.p1Mu.Lock()
				b.streamCanceled = true
				b.p1Mu.Unlock()
				return ctx.Err()
			case <-block:
			}
		}
		msg2, _ := json.Marshal(client.SpeedTestStatus{
			FNID: "home-nas", Stage: "complete", Outcome: "ok", Link: "ipv6", Active: false, Progress: 1.0,
			Results: []client.SpeedTestResult{
				{Link: "ipv6", Outcome: "ok", LatencyMS: &lat, DownloadMbps: &dl, UploadMbps: &ul},
			},
		})
		_, err := handle(msg2)
		return err
	default:
		return ctx.Err()
	}
}

func (b *phase1Backend) record(method string, params any) {
	b.fakeDaemon.mu.Lock()
	b.fakeDaemon.calls = append(b.fakeDaemon.calls, recordedCall{method: method, params: params})
	b.fakeDaemon.mu.Unlock()
}

func TestPhase1DeepLinkAndLaunchArgs(t *testing.T) {
	fnID, reqID, ok := parseAuthorizationURI("fncpn://authorize/home-nas?request=req_123-abc")
	if !ok || fnID != "home-nas" || reqID != "req_123-abc" {
		t.Fatalf("parseAuthorizationURI failed: %q %q %v", fnID, reqID, ok)
	}
	if _, _, ok := parseAuthorizationURI("fncpn://authorize/home-nas?request=bad#frag"); ok {
		t.Fatalf("expected fragment URI to be rejected")
	}
	bg, uris := parseLaunchArgs([]string{"--background", "fncpn://authorize/my-nas?request=abc_1"})
	if !bg || len(uris) != 1 {
		t.Fatalf("parseLaunchArgs = (%v, %v)", bg, uris)
	}
}

func TestPhase1SessionEndingDoesNotStopDaemon(t *testing.T) {
	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	lc := &fakeDaemonLifecycle{startedByUs: true}
	tray := &fakeTray{}
	sh := &fakeSettingsHost{}
	host := &fakeWindowHost{}
	a := newApp(nil, daemon)
	a.setDaemonLifecycle(lc)
	a.setWindowHost(host)
	a.setTray(tray)
	a.setSettingsHost(sh)
	a.daemonStartedUs = true

	a.cleanupOnSessionEnding()
	if lc.stopCalls != 0 {
		t.Fatalf("cleanupOnSessionEnding must NOT stop daemon, got %d stop calls", lc.stopCalls)
	}
	if !tray.destroyed {
		t.Fatalf("expected tray destroyed on session ending")
	}
	if sh.closed == 0 {
		t.Fatalf("expected settings window closed on session ending")
	}
	if host.quits != 1 {
		t.Fatalf("cleanupOnSessionEnding must request loop quit so Windows WM_ENDSESSION exits GetMessageW, got %d quit requests", host.quits)
	}
	if prevented := a.handleWindowClose(); prevented {
		t.Fatalf("expected window close not to be prevented after session ending")
	}

	// Second call (e.g. duplicate WM_ENDSESSION) must remain idempotent on
	// teardown without stopping daemon, while still permitting loop quit.
	a.cleanupOnSessionEnding()
	if lc.stopCalls != 0 {
		t.Fatalf("repeated cleanupOnSessionEnding must NOT stop daemon, got %d stop calls", lc.stopCalls)
	}
	if host.quits != 2 {
		t.Fatalf("expected repeated cleanupOnSessionEnding to request quit again, got %d", host.quits)
	}
}

func TestDescribeErrorLocalizesDNSLeaseInactive(t *testing.T) {
	err := model.NewError(model.ErrorFailedPrecondition, "DNS lease is no longer active", true)
	trZH := func(s string) string { return s }
	trEN := func(s string) string {
		if s == "DNS 降级" {
			return "DNS degraded"
		}
		return s
	}
	if got := describeError(err, trZH); got != "DNS 降级" {
		t.Fatalf("describeError(dns lease inactive, zh) = %q, want %q", got, "DNS 降级")
	}
	if got := describeError(err, trEN); got != "DNS degraded" {
		t.Fatalf("describeError(dns lease inactive, en) = %q, want %q", got, "DNS degraded")
	}
}

func TestPhase1MainWindowFeaturesAndGating(t *testing.T) {
	b := newPhase1Backend(model.ClientStatus{
		State:     model.ClientDirect,
		Path:      "ipv6",
		Interface: "utun8",
		MTU:       1380,
		DNS:       model.DNSStatus{State: "active", Suffix: "nas.internal"},
		LastError: &model.Error{
			Code:          model.ErrorVersionIncompatible,
			ClientVersion: "1.1.0",
			ServerVersion: "1.2.0",
			UpgradeTarget: "client",
		},
	})
	b.diagnostics = model.ClientDiagnostics{
		FNID:                "home-nas",
		Username:            "alice",
		Administrator:       false,
		ClientAddress:       "100.64.0.2",
		NASAddress:          "100.64.0.1",
		PrivilegedDegraded:  true,
		Direct:              model.DirectDiagnostics{Reason: "direct", Endpoint: "[2001:db8::1]:51820"},
	}
	ops := &fakePlatformOps{}
	tray := &fakeTray{}
	sh := &fakeSettingsHost{}
	a := newApp(nil, b)
	a.setPlatformOps(ops)
	a.setTray(tray)
	a.setSettingsHost(sh)

	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer a.stop()

	waitUntil(t, tt, "main loaded with version banner", func() bool {
		_, hasOpenNAS := tt.Find("打开 NAS")
		return a.statusLoaded.Peek() && tt.HasText("下载新版") && hasOpenNAS
	})

	// Non-admin must NOT see 管理后台 button or tray AdminEnabled.
	if tt.HasText("管理后台") {
		t.Fatalf("non-admin should not see 管理后台 button")
	}
	if st, ok := tray.latest(); !ok || st.AdminEnabled {
		t.Fatalf("non-admin tray should have AdminEnabled=false, got %+v", st)
	}
	// One-shot privileged degradation notification should fire once.
	ops.mu.Lock()
	notified := ops.notifiedCnt
	notifiedTitle := ops.notifiedTitle
	notifiedBody := ops.notifiedBody
	ops.mu.Unlock()
	if notified != 1 {
		t.Fatalf("expected 1 privileged unavailable notification, got %d", notified)
	}
	if notifiedTitle != "FnCPN 特权服务不可用" || notifiedBody != "连接可能需要特权服务，请确认已安装或重新授权。" {
		t.Fatalf("unexpected privileged unavailable notification: title=%q body=%q", notifiedTitle, notifiedBody)
	}

	// Copy DNS suffix, open NAS in browser, open logs dir, open settings.
	if err := tt.Click("复制"); err != nil {
		t.Fatalf("click copy DNS: %v", err)
	}
	a.copyDiagnostics()
	a.copyCommitInfo()
	tt.Frame()
	for _, forbidden := range []string{"已复制 DNS 后缀", "已复制诊断信息", "已复制版本信息"} {
		if tt.HasText(forbidden) {
			t.Fatalf("expected silent copy without in-window toast, found %q", forbidden)
		}
	}
	if err := tt.Click("打开 NAS"); err != nil {
		t.Fatalf("click open NAS: %v", err)
	}
	if err := tt.Click("打开日志"); err != nil {
		t.Fatalf("click open logs: %v", err)
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click settings: %v", err)
	}
	ops.mu.Lock()
	if len(ops.copiedTexts) == 0 || ops.copiedTexts[0] != "nas.internal" {
		t.Fatalf("expected DNS suffix copied, got %v", ops.copiedTexts)
	}
	if len(ops.openedURLs) == 0 || !strings.Contains(ops.openedURLs[0], "100.64.0.1:5666") {
		t.Fatalf("expected NAS URL opened, got %v", ops.openedURLs)
	}
	if ops.openedLogs != 1 {
		t.Fatalf("expected OpenLogsDir called once, got %d", ops.openedLogs)
	}
	ops.mu.Unlock()
	sh.mu.Lock()
	if sh.opened != 1 {
		t.Fatalf("expected settings window opened once, got %d", sh.opened)
	}
	sh.mu.Unlock()

	assertCleanTester(t, tt)
}

func TestPhase1SettingsIPCStreamingAndCancel(t *testing.T) {
	b := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	ops := &fakePlatformOps{autoStart: false}
	a := newApp(nil, b)
	a.setPlatformOps(ops)

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "settings loaded", func() bool {
		return b.callCount(client.MethodLinkSettings) > 0 &&
			b.callCount(methodEntrySelection) > 0 &&
			b.callCount(methodCloudflareEntry) > 0
	})

	// Switch to network tab & test link priority move + reset.
	a.settings.activeTab.Set("network")
	tt.Frame()
	waitUntil(t, tt, "network tab rendered", func() bool {
		return tt.HasText("链路优先级") && tt.HasText("Cloudflare 入口配置") && tt.HasText("链路测速")
	})

	a.settings.moveLink(nil, 1, -1)
	waitUntil(t, tt, "set-link-settings called", func() bool {
		return b.callCount(client.MethodSetLinkSettings) > 0 && !a.settings.linkBusy.Peek()
	})

	// Entry selection mode + manual address editor + prepare + set + apply candidate.
	a.settings.selectEntryMode(nil, "manual")
	waitUntil(t, tt, "entry-selection updated", func() bool {
		return !a.settings.cfBusy.Peek() && a.settings.entryMode.Peek() == "manual"
	})
	a.settings.refreshAddressEditor(nil)
	waitUntil(t, tt, "cloudflare-address called", func() bool {
		return b.callCount(methodCloudflareAddress) > 0
	})
	a.settings.submitManualCloudflareEntry(nil)
	waitUntil(t, tt, "prepare & set cloudflare entry called", func() bool {
		return b.callCount(methodPrepareCloudflareEntry) > 0 && b.callCount(methodSetCloudflareEntry) > 0 && !a.settings.cfBusy.Peek()
	})
	a.settings.applyCandidateIP(nil, "104.16.133.229", "2026-12-18T02:00:00Z")
	waitUntil(t, tt, "prepare-entry-application called", func() bool {
		return b.callCount(methodPrepareEntryApplication) > 0 && !a.settings.cfBusy.Peek()
	})

	// Smart optimize streaming happy path (measurement-preview confirmation -> stream).
	a.settings.startOptimizeCloudflare(nil, true)
	waitUntil(t, tt, "smart optimize confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek() && tt.HasText("确认测速")
	})
	a.settings.runConfirm()
	waitUntil(t, tt, "smart optimize completed", func() bool {
		return b.callCount(methodMeasurementPreview) > 0 &&
			b.callCount(methodOptimizeSmartCloudflare) > 0 &&
			!a.settings.cfOptimizing.Peek() &&
			a.settings.cfStatus.Peek().Outcome == "ok"
	})

	// Speedtest streaming + mid-stream cancellation path.
	b.p1Mu.Lock()
	b.streamBlock = make(chan struct{})
	b.streamCanceled = false
	b.p1Mu.Unlock()
	a.settings.startSpeedTest(nil)
	waitUntil(t, tt, "speedtest confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	a.settings.runConfirm()
	waitUntil(t, tt, "speedtest streaming active", func() bool {
		return a.settings.speedRunning.Peek() && a.settings.speedStatus.Peek().Stage == "download"
	})
	a.settings.cancelSpeedTest()
	waitUntil(t, tt, "speedtest canceled cleanly", func() bool {
		b.p1Mu.Lock()
		canceled := b.streamCanceled
		b.p1Mu.Unlock()
		return canceled && !a.settings.speedRunning.Peek()
	})

	// Speedtest streaming completion + 4-col results rendering.
	b.p1Mu.Lock()
	b.streamBlock = nil
	b.p1Mu.Unlock()
	a.settings.startSpeedTest(nil)
	waitUntil(t, tt, "speedtest confirm dialog opened (second run)", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	a.settings.runConfirm()
	waitUntil(t, tt, "speedtest completed with results", func() bool {
		return !a.settings.speedRunning.Peek() && len(a.settings.speedStatus.Peek().Results) == 1 && tt.HasText("125.6 Mbps")
	})

	// Standard optimize streaming path too.
	a.settings.startOptimizeCloudflare(nil, false)
	waitUntil(t, tt, "standard optimize confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	a.settings.runConfirm()
	waitUntil(t, tt, "standard optimize completed", func() bool {
		return b.callCount(methodOptimizeCloudflareEntry) > 0 && !a.settings.cfOptimizing.Peek()
	})
	for _, forbidden := range []string{
		"链路优先级已保存",
		"入口策略已更新",
		"Cloudflare 入口已应用",
		"已取消优选",
		"入口优选完成",
		"已取消测速",
	} {
		if tt.HasText(forbidden) {
			t.Fatalf("expected no in-window toast banner text %q after settings operations", forbidden)
		}
	}

	// Verify English locale renders cleanly on settings view.
	a.setLocale("en")
	tt.Frame()
	waitUntil(t, tt, "settings English rendered", func() bool {
		return tt.HasText("Link Priority") && tt.HasText("Restore Defaults") && tt.HasText("Speed Test")
	})

	// Small sleep check to ensure no race on cleanup.
	time.Sleep(10 * time.Millisecond)
	assertCleanTester(t, tt)
}

func TestPhase1AutoStartTrayBidirectionalSync(t *testing.T) {
	b := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	ops := &fakePlatformOps{autoStart: false}
	tray := &fakeTray{}
	a := newApp(nil, b)
	a.setPlatformOps(ops)
	a.setTray(tray)

	ttMain := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer a.stop()
	waitUntil(t, ttMain, "main loaded", func() bool { return a.statusLoaded.Peek() })

	ttSettings := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()
	waitUntil(t, ttSettings, "settings loaded", func() bool {
		return b.callCount(client.MethodLinkSettings) > 0
	})

	menuChecked := func(st trayState) bool {
		ctrl := &mygoTrayController{tr: a.trPeek}
		item := ctrl.buildMenu(st).ItemByID("autostart")
		if item == nil {
			t.Fatal("expected autostart item in tray menu")
		}
		return item.Checked
	}

	clickAutoStartSwitch := func() {
		t.Helper()
		r, ok := ttSettings.Find("开机自动启动")
		if !ok {
			t.Fatal("expected auto-start label in settings general tab")
		}
		clickY := r.Center().Y
		if rSub, ok := ttSettings.Find("登录系统后自动在后台启动 FnCPN"); ok {
			clickY = (r.Y + rSub.Y + rSub.H) / 2
		}
		// The switch sits at the right end of the same KV row as "开机自动启动".
		ttSettings.ClickAt(ui.Point{X: settingsWindowWidth - 48, Y: clickY})
		ttSettings.Frame()
		ttMain.Frame()
	}

	// 1. Settings -> Tray: click switch ON
	clickAutoStartSwitch()
	waitUntil(t, ttMain, "autostart ON synced to ops and tray", func() bool {
		st, ok := tray.latest()
		return ok && ops.IsAutoStartEnabled() && a.settings.autoStart.Peek() && st.AutoStartEnabled && menuChecked(st)
	})
	if got := ops.autoStartCallCount(); got != 1 {
		t.Fatalf("expected 1 SetAutoStart call after switch ON, got %d", got)
	}

	// 2. Settings -> Tray: click switch OFF
	clickAutoStartSwitch()
	waitUntil(t, ttMain, "autostart OFF synced to ops and tray", func() bool {
		st, ok := tray.latest()
		return ok && !ops.IsAutoStartEnabled() && !a.settings.autoStart.Peek() && !st.AutoStartEnabled && !menuChecked(st)
	})
	if got := ops.autoStartCallCount(); got != 2 {
		t.Fatalf("expected 2 SetAutoStart calls after switch OFF, got %d", got)
	}

	// 2b. Tray rebuild after connection status change keeps autostart OFF
	a.postUI(func(*ui.Context) {
		a.status.Set(model.ClientStatus{State: model.ClientPaused})
	})
	ttMain.Frame()
	waitUntil(t, ttMain, "tray rebuilt after status change with autostart OFF", func() bool {
		st, ok := tray.latest()
		return ok && st.PrimaryLabel == a.trPeek("连接") && !st.AutoStartEnabled && !menuChecked(st)
	})

	// 3. Tray -> Settings: turn ON from tray (must not trigger duplicate SetAutoStart via Settings view)
	a.triggerAutoStartFromTray(true)
	waitUntil(t, ttMain, "tray ON synced to ops, settings, and tray", func() bool {
		st, ok := tray.latest()
		return ok && ops.IsAutoStartEnabled() && a.settings.autoStart.Peek() && st.AutoStartEnabled && menuChecked(st)
	})
	ttSettings.Frame()
	if got := ops.autoStartCallCount(); got != 3 {
		t.Fatalf("expected 3 SetAutoStart calls after tray ON (no feedback loop), got %d", got)
	}

	// 4. Tray -> Settings: turn OFF from tray
	a.triggerAutoStartFromTray(false)
	waitUntil(t, ttMain, "tray OFF synced to ops, settings, and tray", func() bool {
		st, ok := tray.latest()
		return ok && !ops.IsAutoStartEnabled() && !a.settings.autoStart.Peek() && !st.AutoStartEnabled && !menuChecked(st)
	})
	ttSettings.Frame()
	if got := ops.autoStartCallCount(); got != 4 {
		t.Fatalf("expected 4 SetAutoStart calls after tray OFF (no feedback loop), got %d", got)
	}

	// 5. Error rollback: SetAutoStart error reverts switch and tray to actual ops state
	ops.setAutoStartError(errors.New("permission denied"))
	clickAutoStartSwitch()
	waitUntil(t, ttMain, "autostart error rolled back switch and tray", func() bool {
		st, ok := tray.latest()
		return ok && !ops.IsAutoStartEnabled() && !a.settings.autoStart.Peek() && !st.AutoStartEnabled && !menuChecked(st) && a.settings.settingsErr.Peek() != ""
	})
	ops.setAutoStartError(nil)
}

func TestWindowResizePolicies(t *testing.T) {
	mainOpts := mainWindowOptions(false, "main", nil)
	if !mainOpts.DisableResize || !mainOpts.DisableMaximize || !mainOpts.DisableFullScreen {
		t.Fatalf("main window must disable resize/maximize/fullscreen, got %+v", mainOpts)
	}
	if mainOpts.Width != mainWindowWidth || mainOpts.Height != mainWindowHeight ||
		mainOpts.MinWidth != mainWindowWidth || mainOpts.MaxWidth != mainWindowWidth ||
		mainOpts.MinHeight != mainWindowHeight || mainOpts.MaxHeight != mainWindowHeight {
		t.Fatalf("main window must lock fixed %dx%d size, got %+v", mainWindowWidth, mainWindowHeight, mainOpts)
	}

	settingsOpts := settingsWindowOptions("设置 · FnCPN", "settings", nil)
	if settingsOpts.DisableResize {
		t.Fatalf("settings window must remain resizable, got %+v", settingsOpts)
	}
	if settingsOpts.Width != settingsWindowWidth || settingsOpts.Height != settingsWindowHeight ||
		settingsOpts.MinWidth != settingsWindowMinWidth || settingsOpts.MinHeight != settingsWindowMinHeight {
		t.Fatalf("unexpected settings window bounds: %+v", settingsOpts)
	}

	adminOpts := adminWindowOptions("FnCPN 管理后台", "", nil)
	if adminOpts.DisableResize {
		t.Fatalf("admin window must remain resizable, got %+v", adminOpts)
	}
	if adminOpts.Width != 1000 || adminOpts.Height != 720 || adminOpts.MinWidth != 640 || adminOpts.MinHeight != 480 {
		t.Fatalf("unexpected admin window bounds: %+v", adminOpts)
	}
}

func TestLinkPriorityReorderAndSwitch(t *testing.T) {
	b := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	a := newApp(nil, b)
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "network settings loaded with locked LAN row", func() bool {
		return b.callCount(client.MethodLinkSettings) > 0 &&
			tt.HasText("局域网 · 始终优先") &&
			tt.HasText("IPv6 直连")
	})

	// Drag-and-drop reorder: move index 2 (cloudflare) to index 0 (before ipv6).
	a.settings.reorderLinks(nil, []int{2}, 0)
	waitUntil(t, tt, "reordered link saved", func() bool {
		links := a.settings.links.Peek()
		return !a.settings.linkBusy.Peek() && len(links) == 3 && links[0].Link == "cloudflare" && b.callCount(client.MethodSetLinkSettings) >= 1
	})

	// Toggle switch off for cloudflare.
	a.settings.setLinkEnabled(nil, "cloudflare", false)
	waitUntil(t, tt, "switch disable saved", func() bool {
		links := a.settings.links.Peek()
		return !a.settings.linkBusy.Peek() && len(links) == 3 && links[0].Link == "cloudflare" && !links[0].Enabled && b.callCount(client.MethodSetLinkSettings) >= 2
	})
	tt.Frame()
	if !tt.HasText("Cloudflare WSS/WG · 已禁用") {
		t.Fatalf("expected disabled suffix on toggled link row")
	}

	// Restore default order & enabled state.
	a.settings.resetLinks(nil)
	waitUntil(t, tt, "reset links saved", func() bool {
		links := a.settings.links.Peek()
		return !a.settings.linkBusy.Peek() && len(links) == 3 && links[0].Link == "ipv6" && links[0].Enabled && links[2].Enabled
	})

	assertCleanTester(t, tt)
}
