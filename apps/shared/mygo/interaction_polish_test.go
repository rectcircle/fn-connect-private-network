package main

import (
	"context"
	"encoding/json"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestSelectionBasedLinkPriorityBar(t *testing.T) {
	backend := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "links loaded", func() bool {
		return len(a.settings.links.Peek()) == 3
	})

	// Select second remote link ("fn-connect") and click bottom "上移" button.
	a.settings.selectLink("fn-connect")
	tt.Frame()

	if err := tt.Click("上移"); err != nil {
		t.Fatalf("click bottom move up: %v", err)
	}
	waitUntil(t, tt, "fn-connect moved to top", func() bool {
		links := a.settings.links.Peek()
		return len(links) == 3 && links[0].Link == "fn-connect" && !a.settings.linkBusy.Peek()
	})
	if got := a.settings.selectedLink.Peek(); got != "fn-connect" {
		t.Fatalf("expected selection preserved on fn-connect, got %q", got)
	}

	// Click bottom "下移" button to move it back.
	if err := tt.Click("下移"); err != nil {
		t.Fatalf("click bottom move down: %v", err)
	}
	waitUntil(t, tt, "fn-connect moved back to index 1", func() bool {
		links := a.settings.links.Peek()
		return len(links) == 3 && links[1].Link == "fn-connect" && !a.settings.linkBusy.Peek()
	})

	assertCleanTester(t, tt)
}

type cfFullFlowBackend struct {
	*phase1Backend
	appliedIP string
}

func (b *cfFullFlowBackend) Call(ctx context.Context, method string, params, result any) error {
	switch method {
	case methodCloudflareEntry:
		b.record(method, params)
		snap := client.EntrySnapshot{
			CloudflareEntryStatus: b.cfStatus,
			Controls: client.EntryControls{
				Smart:  false,
				Action: "一键配置",
				Selection: client.EntrySelectionView{
					FNID:      "home-nas",
					Mode:      "auto",
					Available: true,
					Action:    "一键配置",
					Titles:    []string{"自动", "优先高速", "省流模式", "手动指定", "默认 DNS"},
				},
				History: []client.EntryHistoryRow{
					{
						At:         "2026-12-18T02:00:00Z",
						Outcome:    "已应用",
						Reason:     "手动触发",
						Transition: "自动 -> 104.16.132.229",
					},
				},
			},
		}
		return assignJSON(result, snap)
	case methodMeasurementPreview:
		b.record(method, params)
		return assignJSON(result, client.MeasurementPreview{
			Action:   methodOptimizeCloudflareEntry,
			Title:    "确认开始优选",
			Messages: []string{"测试期间可能会短暂影响连接。"},
			Review:   true,
		})
	case methodPrepareEntryApplication:
		b.record(method, params)
		var req map[string]string
		_ = assignJSON(&req, params)
		b.appliedIP = req["ip"]
		return assignJSON(result, client.EntryApplicationPreview{
			Changed: true,
			Confirm: false,
			Request: client.CloudflareEntryRequest{
				FNID: "home-nas",
				Mode: "manual",
				Settings: model.CloudflareEntry{
					Source: "manual",
					IP:     req["ip"],
				},
			},
		})
	case methodSetCloudflareEntry:
		b.record(method, params)
		return assignJSON(result, client.EntrySnapshot{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:      "home-nas",
				CurrentIP: b.appliedIP,
			},
		})
	default:
		return b.phase1Backend.Call(ctx, method, params, result)
	}
}

func (b *cfFullFlowBackend) Stream(ctx context.Context, method string, params any, handle func(json.RawMessage) (bool, error)) error {
	b.record(method, params)
	if method == methodOptimizeCloudflareEntry {
		dl := 120.5
		ul := 42.0
		msg1, _ := json.Marshal(client.EntrySnapshot{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:  "home-nas",
				Stage: "testing",
			},
			View: cf.MeasurementView{
				Steps: []cf.MeasurementStep{
					{Label: "发现候选", State: "complete"},
					{Label: "测试下载", State: "running"},
				},
				Summary: "正在测试 104.16.132.229",
			},
		})
		if done, err := handle(msg1); done || err != nil {
			return err
		}
		msg2, _ := json.Marshal(client.EntrySnapshot{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:     "home-nas",
				Stage:    "completed",
				TestedAt: "2026-12-19T05:00:00Z",
			},
			View: cf.MeasurementView{
				Steps: []cf.MeasurementStep{
					{Label: "发现候选", State: "complete"},
					{Label: "测试下载", State: "complete"},
				},
				Rows: []cf.MeasurementRow{
					{
						ID:          "104.16.132.229",
						IP:          "104.16.132.229",
						Download:    &dl,
						Upload:      &ul,
						Eligible:    true,
						Recommended: true,
					},
				},
			},
		})
		_, err := handle(msg2)
		return err
	}
	return b.phase1Backend.Stream(ctx, method, params, handle)
}

func TestCloudflareOptimizeFullFlowReviewAndFailure(t *testing.T) {
	base := newPhase1Backend(model.ClientStatus{State: model.ClientRelay, Path: "cloudflare"})
	backend := &cfFullFlowBackend{phase1Backend: base}
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "cf snapshot loaded", func() bool {
		return a.settings.cfSnapshot.Peek().Controls.Action == "一键配置"
	})
	if !tt.HasText("最近入口记录") {
		t.Fatalf("expected recent entry history section to render")
	}

	// Click single backend-driven action button -> confirm -> stream -> review dialog.
	if err := tt.Click("一键配置"); err != nil {
		t.Fatalf("click optimize action: %v", err)
	}
	waitUntil(t, tt, "confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	if err := tt.Click("确认"); err != nil {
		t.Fatalf("click confirm: %v", err)
	}
	waitUntil(t, tt, "review dialog opened", func() bool {
		return a.settings.cfReviewOpen.Peek()
	})
	if got := a.settings.cfSelectedCandidate.Peek(); got != "104.16.132.229" {
		t.Fatalf("expected recommended candidate preselected, got %q", got)
	}

	// Apply selected candidate from review dialog.
	if err := tt.Click("应用所选入口"); err != nil {
		t.Fatalf("click apply selected entry: %v", err)
	}
	waitUntil(t, tt, "candidate applied", func() bool {
		return !a.settings.cfReviewOpen.Peek() && !a.settings.cfBusy.Peek() && backend.appliedIP == "104.16.132.229"
	})

	// Failure dialog path.
	a.settings.showEntryFailure("simulated network failure")
	tt.Frame()
	if !a.settings.cfFailureOpen.Peek() {
		t.Fatalf("expected failure dialog open")
	}
	if err := tt.Click("知道了"); err != nil {
		t.Fatalf("click dismiss failure dialog: %v", err)
	}
	tt.Frame()
	if a.settings.cfFailureOpen.Peek() {
		t.Fatalf("expected failure dialog closed")
	}

	assertCleanTester(t, tt)
}

func TestSpeedTestPopoverDoneAndExclusion(t *testing.T) {
	backend := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, 960)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "settings loaded", func() bool {
		return len(a.settings.links.Peek()) == 3
	})

	// Open target selector popover and close via "完成" button.
	if err := tt.Click("测试链路"); err != nil {
		t.Fatalf("click target selector: %v", err)
	}
	tt.Frame()
	if !a.settings.speedPopoverOpen.Peek() {
		t.Fatalf("expected speedtest target popover open")
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("click popover done: %v", err)
	}
	tt.Frame()
	if a.settings.speedPopoverOpen.Peek() {
		t.Fatalf("expected speedtest target popover closed after clicking 完成")
	}

	// Mutual exclusion: when cfOptimizing is true, startSpeedTest is ignored.
	a.settings.cfOptimizing.Set(true)
	tt.Frame()
	a.settings.startSpeedTest(nil)
	if a.settings.speedRunning.Peek() {
		t.Fatalf("expected speedtest blocked while cfOptimizing is active")
	}
	a.settings.cfOptimizing.Set(false)

	assertCleanTester(t, tt)
}

type cfSlowStreamBackend struct {
	*phase1Backend
	step2Gate chan struct{}
	doneGate  chan struct{}
	reloaded  int
}

func (b *cfSlowStreamBackend) Call(ctx context.Context, method string, params, result any) error {
	switch method {
	case methodCloudflareEntry:
		b.record(method, params)
		b.mu.Lock()
		b.reloaded++
		curIP := b.cfStatus.CurrentIP
		testedAt := b.cfStatus.TestedAt
		b.mu.Unlock()
		return assignJSON(result, client.EntrySnapshot{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:      "home-nas",
				CurrentIP: curIP,
				TestedAt:  testedAt,
				Candidates: []string{
					"104.16.132.229",
					"104.16.133.229",
				},
			},
			Controls: client.EntryControls{
				Action: "一键配置",
				Selection: client.EntrySelectionView{
					FNID:      "home-nas",
					Mode:      "auto",
					Available: true,
					Action:    "一键配置",
				},
			},
		})
	case methodMeasurementPreview:
		b.record(method, params)
		return assignJSON(result, client.MeasurementPreview{
			Action:   methodOptimizeCloudflareEntry,
			Title:    "确认测速",
			Messages: []string{"测速将消耗少量流量"},
			Review:   false,
		})
	default:
		return b.phase1Backend.Call(ctx, method, params, result)
	}
}

func (b *cfSlowStreamBackend) Stream(ctx context.Context, method string, params any, handle func(json.RawMessage) (bool, error)) error {
	b.record(method, params)
	if method != methodOptimizeCloudflareEntry {
		return b.phase1Backend.Stream(ctx, method, params, handle)
	}
	frames := []client.EntrySnapshot{
		{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:      "home-nas",
				Stage:     "testing",
				Candidate: 1,
				Total:     3,
				Mbps:      42.5,
				Message:   "正在测试候选 1/3",
			},
		},
		{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:      "home-nas",
				Stage:     "testing",
				Candidate: 2,
				Total:     3,
				Mbps:      66.1,
				Message:   "正在测试候选 2/3",
			},
		},
		{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:      "home-nas",
				CurrentIP: "104.16.133.229",
				TestedAt:  "2026-12-18T03:00:00Z",
				Stage:     "complete",
				Outcome:   "ok",
			},
		},
	}
	for i, frame := range frames {
		if i == 1 {
			select {
			case <-b.step2Gate:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if i == 2 {
			select {
			case <-b.doneGate:
			case <-ctx.Done():
				return ctx.Err()
			}
			b.mu.Lock()
			b.cfStatus.CurrentIP = "104.16.133.229"
			b.cfStatus.TestedAt = "2026-12-18T03:00:00Z"
			b.mu.Unlock()
		}
		raw, _ := json.Marshal(frame)
		done, err := handle(raw)
		if done || err != nil {
			return err
		}
	}
	return nil
}

func TestCloudflareOptimizeSlowStreamPacingAndReset(t *testing.T) {
	base := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	backend := &cfSlowStreamBackend{
		phase1Backend: base,
		step2Gate:     make(chan struct{}),
		doneGate:      make(chan struct{}),
	}
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "initial cf snapshot loaded", func() bool {
		return a.settings.cfSnapshot.Peek().Controls.Action == "一键配置" && tt.HasText("104.16.132.229")
	})

	// Start paced optimize flow: click -> preview confirm -> stream frame 1.
	if err := tt.Click("一键配置"); err != nil {
		t.Fatalf("click optimize button: %v", err)
	}
	waitUntil(t, tt, "confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	if err := tt.Click("确认"); err != nil {
		t.Fatalf("click confirm: %v", err)
	}
	waitUntil(t, tt, "frame 1 rendered", func() bool {
		return a.settings.cfOptimizing.Peek() && tt.HasText("取消入口测试") && tt.HasText("正在测试候选 1/3")
	})

	// Advance spinner frames while pacing between frame 1 and frame 2.
	tt.Advance(150 * time.Millisecond)
	close(backend.step2Gate)
	waitUntil(t, tt, "frame 2 rendered", func() bool {
		return a.settings.cfOptimizing.Peek() && tt.HasText("正在测试候选 2/3")
	})
	tt.Advance(150 * time.Millisecond)

	// Release final frame and wait for state reset + cloudflare-entry reload.
	close(backend.doneGate)
	waitUntil(t, tt, "stream completed and reloaded", func() bool {
		backend.mu.Lock()
		reloaded := backend.reloaded
		backend.mu.Unlock()
		return !a.settings.cfOptimizing.Peek() && reloaded >= 2 && tt.HasText("104.16.133.229")
	})

	// Advance frames after stream completion to verify no stale running frame lingers.
	tt.Advance(200 * time.Millisecond)
	if a.settings.cfOptimizing.Peek() || a.settings.cfCanceling.Peek() {
		t.Fatalf("expected optimizing/canceling reset to false, got optimizing=%v canceling=%v",
			a.settings.cfOptimizing.Peek(), a.settings.cfCanceling.Peek())
	}
	if tt.HasText("取消入口测试") {
		t.Fatalf("expected running cancel button gone after stream completion")
	}
	if !tt.HasText("一键配置") {
		t.Fatalf("expected idle action button '一键配置' restored after stream completion")
	}
	if tt.HasText("正在测试候选 1/3") || tt.HasText("正在测试候选 2/3") {
		t.Fatalf("expected stale progress text cleared after stream completion")
	}
	if !tt.HasText("104.16.133.229") {
		t.Fatalf("expected updated entry IP 104.16.133.229 rendered in terminal frame")
	}
	assertCleanTester(t, tt)
}

func TestCloudflareOptimizeSlowStreamOccludedRecovery(t *testing.T) {
	base := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	backend := &cfSlowStreamBackend{
		phase1Backend: base,
		step2Gate:     make(chan struct{}),
		doneGate:      make(chan struct{}),
	}
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	flusher := &fakeOccludedSettingsHost{}
	a.setSettingsHost(flusher)
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "initial cf snapshot loaded", func() bool {
		return a.settings.cfSnapshot.Peek().Controls.Action == "一键配置" && tt.HasText("104.16.132.229")
	})

	if err := tt.Click("一键配置"); err != nil {
		t.Fatalf("click optimize button: %v", err)
	}
	waitUntil(t, tt, "confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	if err := tt.Click("确认"); err != nil {
		t.Fatalf("click confirm: %v", err)
	}
	waitUntil(t, tt, "frame 1 rendered", func() bool {
		return a.settings.cfOptimizing.Peek() && tt.HasText("取消入口测试") && tt.HasText("正在测试候选 1/3")
	})

	// Simulate window becoming occluded while slowStream runs to completion.
	flusher.flushes.Store(0)
	tt.SetWindowHidden(true)
	close(backend.step2Gate)
	close(backend.doneGate)

	waitUntil(t, tt, "state reset, reloaded, and occluded flush triggered", func() bool {
		backend.mu.Lock()
		reloaded := backend.reloaded
		backend.mu.Unlock()
		return !a.settings.cfOptimizing.Peek() && reloaded >= 2 &&
			a.settings.cfStatus.Peek().CurrentIP == "104.16.133.229" &&
			flusher.flushes.Load() > 0
	})

	// Once window becomes visible again (SurfaceShown), held frame flushes immediately.
	tt.SetWindowHidden(false)
	tt.Advance(200 * time.Millisecond)

	if tt.HasText("取消入口测试") {
		t.Fatalf("expected running cancel button cleared after window becomes visible")
	}
	if !tt.HasText("一键配置") {
		t.Fatalf("expected idle action button '一键配置' rendered after window becomes visible")
	}
	if tt.HasText("正在测试候选 1/3") || tt.HasText("正在测试候选 2/3") {
		t.Fatalf("expected stale progress text cleared after window becomes visible")
	}
	if !tt.HasText("104.16.133.229") {
		t.Fatalf("expected updated entry IP 104.16.133.229 rendered after window becomes visible")
	}
	assertCleanTester(t, tt)
}

func TestInteractionPolishShots(t *testing.T) {
	dir := os.Getenv("FNCPN_SHOT_DIR")
	if dir == "" {
		t.Skip("FNCPN_SHOT_DIR not set; screenshot harness skipped")
	}

	// 1. Login page (manual re-login with top-left back button + 2FA step).
	b := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	a := newApp(nil, b)
	a.setPlatformOps(&fakePlatformOps{})
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	waitUntil(t, tt, "connected state", func() bool { return a.status.Peek().State == model.ClientDirect })
	a.openLogin(nil, false)
	a.fnID.Set("home-nas")
	a.username.Set("alice")
	tt.Frame()
	saveShot(t, dir, "polish-login-creds-light.png", tt)
	tt.SetDark(true)
	tt.Frame()
	saveShot(t, dir, "polish-login-creds-dark.png", tt)
	tt.SetDark(false)
	a.needTwofa.Set(true)
	tt.Frame()
	saveShot(t, dir, "polish-login-2fa-light.png", tt)

	// 2. Settings Network tab (selected link row + bottom bar + CF + speedtest dropdown).
	a2 := newApp(nil, &cfFullFlowBackend{phase1Backend: newPhase1Backend(model.ClientStatus{State: model.ClientRelay, Path: "cloudflare"})})
	a2.setPlatformOps(&fakePlatformOps{})
	a2.settings.activeTab.Set("network")
	tt2 := ui.NewTester(a2.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a2.settings.cancelStreams()
	waitUntil(t, tt2, "settings loaded", func() bool {
		return len(a2.settings.links.Peek()) == 3 && a2.settings.cfSnapshot.Peek().Controls.Action == "一键配置"
	})
	a2.settings.selectLink("fn-connect")
	tt2.Frame()
	saveShot(t, dir, "polish-settings-network-light.png", tt2)
}

type cfDNSReadOnlyBackend struct {
	*phase1Backend
	mode    string
	pending bool
}

func (b *cfDNSReadOnlyBackend) Call(ctx context.Context, method string, params, result any) error {
	switch method {
	case methodEntrySelection:
		b.record(method, params)
		var req map[string]string
		if params != nil {
			_ = assignJSON(&req, params)
		}
		b.mu.Lock()
		if m := req["mode"]; m != "" {
			b.mode = m
		}
		mode := b.mode
		b.mu.Unlock()
		editable := mode == "manual"
		return assignJSON(result, client.EntrySelectionView{
			FNID:        "home-nas",
			Mode:        mode,
			Available:   true,
			Editable:    editable,
			Smart:       mode == "auto",
			Changed:     req["mode"] != "",
			Description: "使用隧道域名的 DNS 解析结果，不进行入口优选。",
			Titles:      []string{"自动（普通网络）", "优先性能", "节省流量", "手动指定", "DNS 解析"},
		})
	case methodCloudflareEntry:
		b.record(method, params)
		b.mu.Lock()
		mode := b.mode
		pending := b.pending
		b.mu.Unlock()
		editable := mode == "manual"
		ed := cf.EditAddress(cf.AddressDraft{Family: "4", IP: "104.16.132.229"})
		if pending {
			ed = cf.AddressEditor{Pending: true, Placeholder: "当前网络待选择"}
		}
		snap := client.EntrySnapshot{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:     "home-nas",
				ActualIP: "104.16.132.229",
			},
			Controls: client.EntryControls{
				Editable: editable,
				Smart:    mode == "auto",
				Status:   "使用 DNS 解析入口",
				Selection: client.EntrySelectionView{
					FNID:        "home-nas",
					Mode:        mode,
					Available:   true,
					Editable:    editable,
					Smart:       mode == "auto",
					Description: "使用隧道域名的 DNS 解析结果，不进行入口优选。",
					Titles:      []string{"自动（普通网络）", "优先性能", "节省流量", "手动指定", "DNS 解析"},
				},
				FamilyTitles: []string{"IPv4", "IPv6"},
				Editor:       ed,
			},
		}
		return assignJSON(result, snap)
	default:
		return b.phase1Backend.Call(ctx, method, params, result)
	}
}

func TestCloudflareDNSModeShowsReadOnlyRealIP(t *testing.T) {
	base := newPhase1Backend(model.ClientStatus{State: model.ClientRelay, Path: "cloudflare"})
	backend := &cfDNSReadOnlyBackend{phase1Backend: base, mode: "dns", pending: false}
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "DNS mode snapshot loaded with real IP", func() bool {
		return a.settings.entryMode.Peek() == "dns" && a.settings.cfAddrSuffix.Peek() == "16.132.229"
	})
	tt.Frame()

	// All 4 labels and real IP values must be visible in read-only DNS mode.
	for _, want := range []string{"Cloudflare 入口配置", "IP 版本", "网段", "入口 IP", "入口选择", "IPv4", "104.16.0.0/13", "104."} {
		if !tt.HasText(want) {
			t.Fatalf("DNS read-only mode missing expected text %q", want)
		}
	}
	if tt.HasText("应用入口") {
		t.Fatalf("DNS read-only mode must hide manual apply button")
	}
	if tt.HasText("当前网络待选择") {
		t.Fatalf("DNS mode with real ActualIP must not show pending placeholder")
	}

	// Switch to manual mode -> editor becomes editable (no separate "应用入口" button; submits on Enter/blur).
	a.settings.selectEntryMode(nil, "manual")
	waitUntil(t, tt, "manual mode editable", func() bool {
		return a.settings.entryMode.Peek() == "manual" && a.settings.cfSnapshot.Peek().Controls.Editable
	})
	if tt.HasText("应用入口") {
		t.Fatalf("manual mode must not render legacy 应用入口 button")
	}

	// Pending state renders placeholder cleanly when backend has no active IP yet.
	backend.mu.Lock()
	backend.mode = "auto"
	backend.pending = true
	backend.mu.Unlock()
	a.settings.loadCloudflareEntry(nil)
	waitUntil(t, tt, "pending placeholder shown", func() bool {
		return a.settings.cfAddrEditor.Peek().Pending && tt.HasText("当前网络待选择")
	})

	assertCleanTester(t, tt)
}

func TestLinkPriorityAlignmentAndImmutableIndicator(t *testing.T) {
	backend := newPhase1Backend(model.ClientStatus{State: model.ClientRelay, Path: "fn-connect"})
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "links rendered", func() bool {
		return len(a.settings.links.Peek()) == 3 && tt.HasText("不可修改")
	})
	tt.Frame()

	if tt.HasText("按顺序尝试建立连接，可禁用或调整链路优先级") {
		t.Fatalf("unexpected redundant subtitle in Switches & Priority card")
	}
	for _, want := range []string{"局域网 · 始终优先", "不可修改", "上移", "下移", "恢复默认设置"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected link priority text %q", want)
		}
	}

	// Row 0 ("局域网 · 始终优先") and Row 1 ("IPv6 直连") must align horizontally.
	r0, ok0 := tt.Find("局域网 · 始终优先")
	r1, ok1 := tt.Find("IPv6 直连")
	if !ok0 || !ok1 {
		t.Fatalf("expected both row 0 and row 1 text nodes to be found (ok0=%v, ok1=%v)", ok0, ok1)
	}
	diff := r0.X - r1.X
	if diff < 0 {
		diff = -diff
	}
	if diff > 2 {
		t.Fatalf("row 0 (x=%.1f) and row 1 (x=%.1f) are misaligned by %.1fpx", r0.X, r1.X, diff)
	}

	assertCleanTester(t, tt)
}

func TestMainActionStripPrimaryWidthAndNeutralSettings(t *testing.T) {
	now := time.Now()
	b := newPhase1Backend(model.ClientStatus{
		State:         model.ClientDirect,
		Path:          "ipv6",
		Interface:     "utun6",
		MTU:           1280,
		LastHandshake: &now,
		DNS:           model.DNSStatus{State: "就绪", Suffix: "home-nas.fncpn"},
	})
	a := newApp(nil, b)
	a.setPlatformOps(&fakePlatformOps{})

	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer a.stop()

	waitUntil(t, tt, "main panel loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("断开连接") && tt.HasText("设置")
	})
	tt.Frame()

	primaryR, okP := tt.Find("断开连接")
	reloginR, okL := tt.Find("重新登录")
	recheckR, okC := tt.Find("重新检测")
	settingsR, okS := tt.Find("设置")
	if !okP || !okL || !okC || !okS {
		t.Fatalf("expected all 4 primary action strip buttons to be found")
	}

	// Primary button must be wider than secondary buttons, yet reasonably narrow (<150px).
	if primaryR.W <= reloginR.W || primaryR.W < 108 || primaryR.W > 150 {
		t.Fatalf("unexpected primary button width: primary=%.1f relogin=%.1f", primaryR.W, reloginR.W)
	}

	// Settings button must sit directly next to Re-check without a large gap.
	gap := settingsR.X - (recheckR.X + recheckR.W)
	if gap < 0 || gap > 16 {
		t.Fatalf("expected compact gap between 重新检测 and 设置, got %.1fpx (recheck=%+v, settings=%+v)", gap, recheckR, settingsR)
	}

	// Settings button must use the same neutral secondary background as Re-check (no blue accent fill).
	img := tt.Image()
	recheckBg := img.RGBAAt(int(recheckR.X+6), int(recheckR.Y+4))
	settingsBg := img.RGBAAt(int(settingsR.X+6), int(settingsR.Y+4))
	if recheckBg != settingsBg {
		t.Fatalf("expected neutral Settings background %+v to match Re-check %+v", settingsBg, recheckBg)
	}

	assertCleanTester(t, tt)
}

type fakeOccludedSettingsHost struct {
	flushes atomic.Int32
}

func (f *fakeOccludedSettingsHost) Open()               {}
func (f *fakeOccludedSettingsHost) Close()              {}
func (f *fakeOccludedSettingsHost) FlushOccludedFrame() { f.flushes.Add(1) }

type speedSlowStreamBackend struct {
	*phase1Backend
	step2Gate chan struct{}
	doneGate  chan struct{}
}

func (b *speedSlowStreamBackend) Call(ctx context.Context, method string, params any, result any) error {
	if method == methodMeasurementPreview {
		return assignJSON(result, client.MeasurementPreview{
			Action:   client.MethodSpeedTest,
			Link:     "ipv6",
			Title:    "确认开始测速",
			Messages: []string{"测速将占用带宽，是否继续？"},
		})
	}
	return b.phase1Backend.Call(ctx, method, params, result)
}

func (b *speedSlowStreamBackend) Stream(ctx context.Context, method string, params any, onMessage func(json.RawMessage) (bool, error)) error {
	if method != client.MethodSpeedTest {
		return b.phase1Backend.Stream(ctx, method, params, onMessage)
	}
	emit := func(st client.SpeedTestStatus) (bool, error) {
		raw, err := json.Marshal(st)
		if err != nil {
			return true, err
		}
		return onMessage(raw)
	}
	if done, err := emit(client.SpeedTestStatus{
		Active:          true,
		Link:            "ipv6",
		Stage:           "download",
		Mbps:            88.20,
		SampleElapsedMS: 1000,
		Topology:        client.MeasurementTopology{Flow: "download"},
	}); err != nil || done {
		return err
	}
	select {
	case <-b.step2Gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	if done, err := emit(client.SpeedTestStatus{
		Active:          true,
		Link:            "ipv6",
		Stage:           "upload",
		Mbps:            42.10,
		SampleElapsedMS: 2200,
		Topology:        client.MeasurementTopology{Flow: "upload"},
	}); err != nil || done {
		return err
	}
	select {
	case <-b.doneGate:
	case <-ctx.Done():
		return ctx.Err()
	}
	lat, dl, ul := 12.5, 95.40, 42.10
	_, err := emit(client.SpeedTestStatus{
		Active:  false,
		Link:    "ipv6",
		Stage:   "completed",
		Outcome: "completed",
		Results: []client.SpeedTestResult{
			{
				Link:         "ipv6",
				Outcome:      "ok",
				LatencyMS:    &lat,
				DownloadMbps: &dl,
				UploadMbps:   &ul,
			},
		},
	})
	return err
}

func TestSpeedTestSlowStreamOccludedFlushAndRecovery(t *testing.T) {
	base := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	backend := &speedSlowStreamBackend{
		phase1Backend: base,
		step2Gate:     make(chan struct{}),
		doneGate:      make(chan struct{}),
	}
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	flusher := &fakeOccludedSettingsHost{}
	a.setSettingsHost(flusher)
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, 960)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "speedtest controls loaded", func() bool {
		return tt.HasText("开始测速")
	})

	if err := tt.Click("开始测速"); err != nil {
		t.Fatalf("click start speedtest: %v", err)
	}
	waitUntil(t, tt, "speedtest confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	if err := tt.Click("确认"); err != nil {
		t.Fatalf("click confirm: %v", err)
	}
	waitUntil(t, tt, "running download frame rendered", func() bool {
		return a.settings.speedRunning.Peek() && tt.HasText("取消测速") && tt.HasText("88.20 Mbps")
	})

	// Simulate window occluded while slow speedtest stream finishes.
	flusher.flushes.Store(0)
	tt.SetWindowHidden(true)
	close(backend.step2Gate)
	close(backend.doneGate)

	waitUntil(t, tt, "speedtest completed and triggered occluded flush", func() bool {
		st := a.settings.speedStatus.Peek()
		return !a.settings.speedRunning.Peek() && !st.Active && len(st.Results) == 1 && flusher.flushes.Load() > 0
	})

	tt.SetWindowHidden(false)
	tt.Advance(200 * time.Millisecond)

	if tt.HasText("取消测速") {
		t.Fatalf("expected running cancel button '取消测速' cleared after completion")
	}
	for _, want := range []string{"开始测速", "95.4 Mbps", "42.1 Mbps", "12.5 ms"} {
		if !tt.HasText(want) {
			t.Fatalf("expected terminal speedtest text %q after completion", want)
		}
	}
	assertCleanTester(t, tt)
}

func TestLinkPriorityMoveTriggersOccludedFlush(t *testing.T) {
	backend := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	flusher := &fakeOccludedSettingsHost{}
	a.setSettingsHost(flusher)
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "links loaded", func() bool {
		return len(a.settings.links.Peek()) == 3
	})

	a.settings.selectLink("fn-connect")
	tt.Frame()

	// Simulate occluded background window during link move-up IPC (EXP-16 family).
	flusher.flushes.Store(0)
	tt.SetWindowHidden(true)
	if err := tt.Click("上移"); err != nil {
		t.Fatalf("click move up: %v", err)
	}

	waitUntil(t, tt, "link order saved and occluded flush triggered", func() bool {
		links := a.settings.links.Peek()
		return len(links) == 3 && links[0].Link == "fn-connect" && flusher.flushes.Load() > 0
	})

	tt.SetWindowHidden(false)
	tt.Advance(200 * time.Millisecond)

	if links := a.settings.links.Peek(); len(links) != 3 || links[0].Link != "fn-connect" || links[1].Link != "ipv6" {
		t.Fatalf("unexpected link order after move up: %+v", links)
	}
	assertCleanTester(t, tt)
}
