package main

import (
	"context"
	"image"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func imageRegionDistinctColors(img *image.RGBA, x0, y0, x1, y1 int) int {
	if img == nil {
		return 0
	}
	b := img.Bounds()
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	seen := make(map[uint32]struct{})
	for y := y0; y < y1; y += 2 {
		for x := x0; x < x1; x += 2 {
			c := img.RGBAAt(x, y)
			key := uint32(c.R)<<24 | uint32(c.G)<<16 | uint32(c.B)<<8 | uint32(c.A)
			seen[key] = struct{}{}
		}
	}
	return len(seen)
}

func TestOptionAMainWindowStatesLightAndDark(t *testing.T) {
	now := time.Now()
	b := newPhase1Backend(model.ClientStatus{
		State: model.ClientPaused,
	})
	b.diagnostics = model.ClientDiagnostics{
		FNID:             "home-nas",
		Username:         "alice",
		Administrator:    true,
		ClientAddress:    "10.253.203.3/32",
		NASAddress:       "192.168.71.2",
		PrivilegedActive: true,
		Direct: model.DirectDiagnostics{
			Reason:         "connected",
			Endpoint:       "[240e:38c::1]:54789",
			CandidateCount: 2,
			AttemptCount:   1,
		},
	}
	ops := &fakePlatformOps{}
	a := newApp(nil, b)
	a.setPlatformOps(ops)

	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer a.stop()

	// 1. Disconnected (未连接 / ClientPaused) in Light & Dark
	waitUntil(t, tt, "paused state loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("已断开连接") && tt.HasText("连接") && tt.HasText("设置")
	})
	tt.SetDark(false)
	tt.Frame()
	lightPaused := tt.Image()
	tt.SetDark(true)
	tt.Frame()
	darkPaused := tt.Image()
	if lightPaused.RGBAAt(4, 4) == darkPaused.RGBAAt(4, 4) {
		t.Fatalf("expected Light and Dark background pixels to differ, both got %v", lightPaused.RGBAAt(4, 4))
	}

	// 2. Connecting (连接中 / ClientProbing) in Light & Dark
	b.pushStatus(model.ClientStatus{State: model.ClientProbing})
	waitUntil(t, tt, "probing state rendered", func() bool {
		return tt.HasText("正在检测")
	})
	tt.SetDark(false)
	tt.Frame()
	if n := imageRegionDistinctColors(tt.Image(), 0, 0, mainWindowWidth, mainWindowHeight); n < 3 {
		t.Fatalf("expected non-blank probing Light render, got %d distinct colors", n)
	}
	tt.SetDark(true)
	tt.Frame()
	if n := imageRegionDistinctColors(tt.Image(), 0, 0, mainWindowWidth, mainWindowHeight); n < 3 {
		t.Fatalf("expected non-blank probing Dark render, got %d distinct colors", n)
	}

	// 3. Connected (已连接 / ClientDirect) in Light & Dark
	b.pushStatus(model.ClientStatus{
		State:         model.ClientDirect,
		Path:          "ipv6",
		Interface:     "utun6",
		MTU:           1280,
		LastHandshake: &now,
		DNS:           model.DNSStatus{State: "就绪", Suffix: "home-nas.fncpn"},
	})
	waitUntil(t, tt, "connected Option A main window rendered", func() bool {
		_, hasCopyDiag := tt.Find("复制诊断")
		_, hasOpenLogs := tt.Find("打开日志")
		_, hasRefresh := tt.Find("刷新")
		return tt.HasText("已连接 · IPv6 直连") &&
			tt.HasText("10.253.203.3/32") &&
			tt.HasText("192.168.71.2") &&
			tt.HasText("断开连接") &&
			tt.HasText("重新登录") &&
			tt.HasText("重新检测") &&
			tt.HasText("设置") &&
			tt.HasText("更换 NAS") &&
			tt.HasText("管理后台") &&
			hasCopyDiag &&
			hasOpenLogs &&
			hasRefresh &&
			tt.HasText("退出")
	})
	for _, label := range []string{"网络链路", "隧道地址", "网络接口", "最近握手", "DNS", "特权服务", "直连检测", "NAS IP", "诊断详情"} {
		if !tt.HasText(label) {
			t.Errorf("expected Option A label %q in main window", label)
		}
	}
	// Diagnostics summary shown by default, single disclosure toggle switches Summary <-> full JSON.
	if !tt.HasText("UDP [240e:38c::1]:54789") {
		t.Errorf("expected concise diagnostics summary line in Option A diagnostics box")
	}
	if _, hasOldBtn := tt.Find("详细信息"); hasOldBtn {
		t.Errorf("expected single disclosure toggle for diagnostics, not separate 详细信息 button")
	}
	if err := tt.Click("诊断详情"); err != nil {
		t.Fatalf("click expand diagnostics: %v", err)
	}
	tt.Frame()
	if !tt.HasText(`"clientAddress"`) {
		t.Errorf("expected full JSON diagnostics after expanding")
	}
	if err := tt.Click("诊断详情"); err != nil {
		t.Fatalf("click collapse diagnostics: %v", err)
	}
	tt.Frame()
	if !tt.HasText("UDP [240e:38c::1]:54789") {
		t.Errorf("expected concise diagnostics summary after collapsing")
	}

	tt.SetDark(false)
	tt.Frame()
	lightConn := tt.Image()
	tt.SetDark(true)
	tt.Frame()
	darkConn := tt.Image()
	if lightConn.RGBAAt(4, 4) == darkConn.RGBAAt(4, 4) {
		t.Fatalf("expected connected Light and Dark backgrounds to differ")
	}
	assertCleanTester(t, tt)
}

func TestThroughputBufferDedupFilterResetAndSlidingWindow(t *testing.T) {
	var buf throughputBuffer

	// Non-throughput stages should not record points.
	pts := buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "latency", Sequence: 1, SampleElapsedMS: 500, Mbps: 99})
	if len(pts) != 0 {
		t.Fatalf("latency stage must not record throughput points, got %d", len(pts))
	}

	// Sequence deduplication during download.
	pts = buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "download", Sequence: 2, SampleElapsedMS: 1000, TargetSampleMS: 4000, Mbps: 50})
	if len(pts) != 1 || pts[0].Mbps != 50 {
		t.Fatalf("expected 1 point, got %+v", pts)
	}
	pts = buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "download", Sequence: 2, SampleElapsedMS: 2000, TargetSampleMS: 4000, Mbps: 80})
	if len(pts) != 1 {
		t.Fatalf("duplicate sequence must be ignored, got %+v", pts)
	}

	// Sliding window trimming (window=4000ms) keeps 1 anchor point <= cutoff for left-boundary interpolation.
	buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "download", Sequence: 3, SampleElapsedMS: 3000, TargetSampleMS: 4000, Mbps: 70})
	buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "download", Sequence: 4, SampleElapsedMS: 5000, TargetSampleMS: 4000, Mbps: 90})
	pts = buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "download", Sequence: 5, SampleElapsedMS: 6000, TargetSampleMS: 4000, Mbps: 100})
	// cutoff = 6000 - 4000 = 2000. Points: (1000,50), (3000,70), (5000,90), (6000,100)
	// pts[1].ElapsedMS (3000) > 2000, so (1000,50) is retained as left anchor.
	origin, window, winPts := windowThroughputPoints(pts, 4000)
	if origin != 2000 || window != 4000 {
		t.Fatalf("unexpected window origin=%.0f window=%.0f", origin, window)
	}
	if len(winPts) != 4 {
		t.Fatalf("expected 4 windowed points, got %+v", winPts)
	}
	// Linear interpolation at t=2000 between (1000,50) and (3000,70) => 60.0 Mbps.
	if math.Abs(winPts[0].ElapsedMS-2000) > 0.01 || math.Abs(winPts[0].Mbps-60) > 0.01 {
		t.Fatalf("expected interpolated left boundary (2000, 60), got %+v", winPts[0])
	}

	// Stage family transition download -> upload-warmup resets buffer.
	pts = buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "upload-warmup", Sequence: 6, SampleElapsedMS: 100, Mbps: 10})
	if len(pts) != 0 {
		t.Fatalf("download -> upload-warmup should reset buffer and ignore warmup, got %+v", pts)
	}

	// Within upload* family: upload -> upload-confirming -> upload-complete keeps buffer continuous.
	buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "upload", Sequence: 7, SampleElapsedMS: 1000, Mbps: 40})
	buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "upload", Sequence: 8, SampleElapsedMS: 2000, Mbps: 45})
	pts = buf.record(client.SpeedTestStatus{Link: "ipv6", Stage: "upload-confirming", Sequence: 9, SampleElapsedMS: 2500, Mbps: 0})
	if len(pts) != 2 {
		t.Fatalf("upload -> upload-confirming must keep existing 2 upload points, got %+v", pts)
	}

	// Switching link resets buffer even within same stage.
	pts = buf.record(client.SpeedTestStatus{Link: "fn-connect", Stage: "upload", Sequence: 10, SampleElapsedMS: 500, Mbps: 20})
	if len(pts) != 1 || pts[0].Mbps != 20 {
		t.Fatalf("link change must reset buffer, got %+v", pts)
	}
}

func TestSpeedTest18StagesLocalizationAndMetrics(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	catalog, err := loadLocalizationCatalog(repoRoot)
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	a := newApp(catalog, newPhase1Backend(model.ClientStatus{}))

	stages := []string{
		"idle", "preparing", "checking", "failed", "queued", "connecting",
		"verifying", "latency", "download", "upload", "upload-warmup",
		"upload-waiting", "upload-confirming", "upload-complete",
		"restoring", "completed", "canceled", "canceling",
	}
	for _, st := range stages {
		a.setLocale("zh-Hans")
		zh := speedTestStageLabel(st, a.trPeek)
		if zh == "" || zh == st {
			t.Errorf("stage %q missing zh label, got %q", st, zh)
		}
		a.setLocale("en")
		en := speedTestStageLabel(st, a.trPeek)
		if en == "" || en == zh {
			t.Errorf("stage %q missing en translation (zh=%q, en=%q)", st, zh, en)
		}
	}

	// Metric visibility by stage.
	if got := speedTestStageMetric(client.SpeedTestStatus{Stage: "latency", RTTMS: 18.45, Mbps: 99}); got != "18.4 ms" && got != "18.5 ms" {
		t.Errorf("latency metric = %q, want 18.x ms", got)
	}
	if got := speedTestStageMetric(client.SpeedTestStatus{Stage: "download", Mbps: 125.67, RTTMS: 10}); got != "125.67 Mbps" {
		t.Errorf("download metric = %q, want 125.67 Mbps", got)
	}
	if got := speedTestStageMetric(client.SpeedTestStatus{Stage: "upload-complete", Mbps: 48.2}); got != "48.20 Mbps" {
		t.Errorf("upload-complete metric = %q, want 48.20 Mbps", got)
	}
	for _, hidden := range []string{"idle", "preparing", "upload-warmup", "upload-waiting", "upload-confirming", "completed"} {
		if got := speedTestStageMetric(client.SpeedTestStatus{Stage: hidden, Mbps: 50, RTTMS: 12}); got != "" {
			t.Errorf("stage %q should hide metric, got %q", hidden, got)
		}
	}
}

type previewErrorBackend struct {
	*phase1Backend
	previewErr error
	lastKind   string
	lastLink   string
}

func (b *previewErrorBackend) Call(ctx context.Context, method string, params, result any) error {
	if method == methodMeasurementPreview {
		var req client.MeasurementPreviewRequest
		_ = assignJSON(&req, params)
		b.p1Mu.Lock()
		b.lastKind = req.Kind
		b.lastLink = req.Link
		err := b.previewErr
		b.p1Mu.Unlock()
		if err != nil {
			b.record(method, params)
			return err
		}
	}
	return b.phase1Backend.Call(ctx, method, params, result)
}

func TestMeasurementPreviewKindAndErrorSurface(t *testing.T) {
	b := &previewErrorBackend{
		phase1Backend: newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"}),
		previewErr:    model.NewError(model.ErrorInvalidArgument, "DNS 模式不进行入口优选", false),
	}
	a := newApp(nil, b)
	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()
	waitUntil(t, tt, "settings loaded", func() bool {
		return b.callCount(client.MethodLinkSettings) > 0
	})

	// Entry optimize must send kind="entry" and surface preview error without starting stream.
	a.settings.startOptimizeCloudflare(nil, true)
	waitUntil(t, tt, "cf preview error surfaced", func() bool {
		return strings.Contains(a.settings.cfError.Peek(), "DNS 模式不进行入口优选")
	})
	b.p1Mu.Lock()
	gotKind := b.lastKind
	b.p1Mu.Unlock()
	if gotKind != "entry" {
		t.Fatalf("startOptimizeCloudflare sent kind=%q, want %q", gotKind, "entry")
	}
	if b.callCount(methodOptimizeSmartCloudflare) != 0 {
		t.Fatalf("optimize stream must not start when measurement-preview fails")
	}

	// Link speedtest must send kind="link" and surface preview error without starting stream.
	b.p1Mu.Lock()
	b.previewErr = model.NewError(model.ErrorAuthRequired, "请先登录 NAS", false)
	b.p1Mu.Unlock()
	a.settings.startSpeedTest(nil)
	waitUntil(t, tt, "speedtest preview error surfaced", func() bool {
		return strings.Contains(a.settings.speedError.Peek(), "请先登录 NAS")
	})
	b.p1Mu.Lock()
	gotKind = b.lastKind
	b.p1Mu.Unlock()
	if gotKind != "link" {
		t.Fatalf("startSpeedTest sent kind=%q, want %q", gotKind, "link")
	}
	if b.callCount(client.MethodSpeedTest) != 0 {
		t.Fatalf("speedtest stream must not start when measurement-preview fails")
	}
}

func TestSpeedTestCanvasHeadlessPaintAndReducedMotion(t *testing.T) {
	b := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	a := newApp(nil, b)
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "network tab rendered", func() bool {
		return tt.HasText("链路测速")
	})

	// Feed latency status with echoSent/echoReceived pulse + 2-node topology.
	now := time.Now()
	latSt := client.SpeedTestStatus{
		Active:       true,
		Link:         "ipv6",
		Stage:        "latency",
		Sequence:     1,
		RTTMS:        16.2,
		EchoSent:     1,
		EchoReceived: 1,
		Topology:     client.SpeedTestTopology(client.SpeedTestStatus{Active: true, Link: "ipv6", Stage: "latency"}),
	}
	a.settings.recordSpeedStatus(latSt, now)
	a.settings.speedStatus.Set(latSt)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	if n := imageRegionDistinctColors(tt.Image(), 200, 0, settingsWindowWidth, settingsWindowHeight); n < 4 {
		t.Fatalf("expected rendered speedtest canvas in latency stage, got %d distinct colors", n)
	}

	// Feed 3-node fn-connect download status with sliding-window throughput samples.
	for i := 1; i <= 5; i++ {
		dlSt := client.SpeedTestStatus{
			Active:          true,
			Link:            "fn-connect",
			Stage:           "download",
			Sequence:        uint64(i + 1),
			Mbps:            float64(30 + i*12),
			SampleElapsedMS: int64(i * 1000),
			TargetSampleMS:  8000,
			Topology:        client.SpeedTestTopology(client.SpeedTestStatus{Active: true, Link: "fn-connect", Stage: "download"}),
		}
		a.settings.recordSpeedStatus(dlSt, now.Add(time.Duration(i)*200*time.Millisecond))
		a.settings.speedStatus.Set(dlSt)
	}
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	lightImg := tt.Image()

	// Verify Dark mode paint works cleanly too.
	tt.SetDark(true)
	tt.Frame()
	darkImg := tt.Image()
	if lightImg.RGBAAt(250, 20) == darkImg.RGBAAt(250, 20) {
		t.Fatalf("expected Light and Dark settings renders to differ")
	}

	// Verify Reduced Motion degrades cleanly without error.
	tt.SetReduceMotion(true)
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	if n := imageRegionDistinctColors(tt.Image(), 200, 0, settingsWindowWidth, settingsWindowHeight); n < 4 {
		t.Fatalf("expected non-blank static render under Reduced Motion, got %d distinct colors", n)
	}

	assertCleanTester(t, tt)
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func TestOptionAFooterToolbarNoOverflowChineseAndEnglish(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	catalog, err := loadLocalizationCatalog(repoRoot)
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}

	cases := []struct {
		name          string
		locale        string
		width         int
		height        int
		primaryLabels []string
		labels        []string
	}{
		{
			name:          "zh-480x620-fixed",
			locale:        "zh-Hans",
			width:         mainWindowWidth,
			height:        mainWindowHeight,
			primaryLabels: []string{"断开连接", "重新登录", "重新检测", "设置"},
			labels:        []string{"更换 NAS", "管理后台", "复制诊断", "打开日志", "刷新", "退出"},
		},
		{
			name:          "en-480x620-fixed",
			locale:        "en",
			width:         mainWindowWidth,
			height:        mainWindowHeight,
			primaryLabels: []string{"Disconnect", "Sign in again", "Check again", "Settings"},
			labels:        []string{"Change NAS", "Administration", "Copy diagnostics", "Open logs", "Refresh", "Quit"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			b := newPhase1Backend(model.ClientStatus{
				State:         model.ClientDirect,
				Path:          "ipv6",
				Interface:     "utun6",
				MTU:           1280,
				LastHandshake: &now,
				DNS:           model.DNSStatus{State: "就绪", Suffix: "home-nas.fncpn"},
			})
			b.diagnostics = model.ClientDiagnostics{
				FNID:             "home-nas",
				Username:         "alice",
				Administrator:    true,
				ClientAddress:    "10.253.203.3/32",
				NASAddress:       "192.168.71.2",
				PrivilegedActive: true,
			}
			a := newApp(catalog, b)
			a.setPlatformOps(&fakePlatformOps{})
			a.setLocale(tc.locale)

			tt := ui.NewTester(a.view, float32(tc.width), float32(tc.height))
			defer a.stop()

			waitUntil(t, tt, "footer buttons rendered", func() bool {
				if !a.statusLoaded.Peek() {
					return false
				}
				for _, lbl := range tc.labels {
					if _, ok := tt.Find(lbl); !ok {
						return false
					}
				}
				return true
			})
			tt.Frame()

			// Verify primary action strip fits in a single compact row at mainWindowWidth (480px) without overflow or overlap.
			pRects := make([]ui.Rect, 0, len(tc.primaryLabels))
			for _, lbl := range tc.primaryLabels {
				r, ok := tt.Find(lbl)
				if !ok {
					t.Fatalf("%s: primary action button %q not found", tc.name, lbl)
				}
				if r.W <= 0 || r.H <= 0 {
					t.Fatalf("%s: primary action button %q has non-positive size: %+v", tc.name, lbl, r)
				}
				if r.X < 0 || r.X+r.W > float32(tc.width) {
					t.Errorf("%s: primary action button %q overflows width %d: rect=%+v (right=%.2f)", tc.name, lbl, tc.width, r, r.X+r.W)
				}
				if len(pRects) > 0 && math.Abs(float64(r.Y-pRects[0].Y)) > 2 {
					t.Errorf("%s: primary action button %q wrapped to another row: y=%.2f vs first y=%.2f", tc.name, lbl, r.Y, pRects[0].Y)
				}
				pRects = append(pRects, r)
			}
			for i := 0; i < len(pRects); i++ {
				for j := i + 1; j < len(pRects); j++ {
					if rectsOverlap(pRects[i], pRects[j]) {
						t.Errorf("%s: primary buttons %q (%+v) and %q (%+v) overlap", tc.name, tc.primaryLabels[i], pRects[i], tc.primaryLabels[j], pRects[j])
					}
				}
			}

			rects := make([]ui.Rect, 0, len(tc.labels))
			for _, lbl := range tc.labels {
				r, ok := tt.Find(lbl)
				if !ok {
					t.Fatalf("%s: footer button %q not found", tc.name, lbl)
				}
				if r.W <= 0 || r.H <= 0 {
					t.Fatalf("%s: footer button %q has non-positive size: %+v", tc.name, lbl, r)
				}
				if r.X < 0 || r.X+r.W > float32(tc.width) {
					t.Errorf("%s: footer button %q overflows width %d: rect=%+v (right=%.2f)", tc.name, lbl, tc.width, r, r.X+r.W)
				}
				if r.Y < 0 || r.Y+r.H > float32(tc.height) {
					t.Errorf("%s: footer button %q overflows height %d: rect=%+v (bottom=%.2f)", tc.name, lbl, tc.height, r, r.Y+r.H)
				}
				rects = append(rects, r)
			}

			for i := 0; i < len(rects); i++ {
				for j := i + 1; j < len(rects); j++ {
					if rectsOverlap(rects[i], rects[j]) {
						t.Errorf("%s: footer buttons %q (%+v) and %q (%+v) overlap", tc.name, tc.labels[i], rects[i], tc.labels[j], rects[j])
					}
				}
			}

			assertCleanTester(t, tt)
		})
	}
}

func TestSpeedTestCancelShowsCanceledStage(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	catalog, err := loadLocalizationCatalog(repoRoot)
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}

	b := newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	b.streamBlock = make(chan struct{})
	a := newApp(catalog, b)
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "settings loaded", func() bool {
		return b.callCount(client.MethodLinkSettings) > 0 && tt.HasText("链路测速")
	})

	a.settings.startSpeedTest(nil)
	waitUntil(t, tt, "confirm dialog opened", func() bool {
		return a.settings.confirmOpen.Peek()
	})
	a.settings.runConfirm()
	waitUntil(t, tt, "speedtest streaming download", func() bool {
		return a.settings.speedRunning.Peek() && a.settings.speedStatus.Peek().Stage == "download"
	})

	// Cancel mid-stream: must transition to stage="canceled", Active=false, Flow=""
	// and clear stale stage/metric copy (aligned with apps/macos/FnCPNApp.swift:2681).
	a.settings.cancelSpeedTest()
	waitUntil(t, tt, "speedtest transitioned to canceled stage", func() bool {
		st := a.settings.speedStatus.Peek()
		return !a.settings.speedRunning.Peek() && !st.Active && st.Stage == "canceled"
	})
	tt.Frame()

	st := a.settings.speedStatus.Peek()
	if st.Topology.Flow != "" {
		t.Errorf("expected empty topology flow after cancel, got %q", st.Topology.Flow)
	}
	if !tt.HasText("测速已取消") {
		t.Errorf("expected canceled stage label 测速已取消 in zh-Hans")
	}
	if tt.HasText("正在测试下载") {
		t.Errorf("stale download stage label must not remain after cancel")
	}
	if got := speedTestStageMetric(st); got != "" {
		t.Errorf("expected empty metric for canceled stage, got %q", got)
	}

	// Switch to English and verify canceled stage translation renders.
	a.setLocale("en")
	tt.Frame()
	wantEn := a.trPeek("测速已取消")
	if wantEn == "" || wantEn == "测速已取消" {
		t.Fatalf("expected non-empty English translation for 测速已取消, got %q", wantEn)
	}
	if !tt.HasText(wantEn) {
		t.Errorf("expected English canceled stage label %q after locale switch", wantEn)
	}

	assertCleanTester(t, tt)
}
