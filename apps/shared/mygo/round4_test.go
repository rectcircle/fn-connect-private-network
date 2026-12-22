package main

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestRound4AdminNavigationAllowed(t *testing.T) {
	initial := (&url.URL{
		Scheme:   "http",
		Host:     "127.0.0.1:45678",
		Path:     "/app/fncpn",
		RawQuery: "fncpn_proxy=secret",
	}).String()
	parsed, err := validateAdminURL(initial)
	if err != nil {
		t.Fatalf("validateAdminURL: %v", err)
	}
	origin := adminURLOrigin(parsed)
	wantOrigin := (&url.URL{Scheme: "http", Host: "127.0.0.1:45678"}).String()
	if origin != wantOrigin {
		t.Fatalf("expected origin %q, got %q", wantOrigin, origin)
	}
	sameOriginRedirect := (&url.URL{Scheme: "http", Host: "127.0.0.1:45678", Path: "/app/fncpn"}).String()
	if !adminNavigationAllowed(sameOriginRedirect, origin) {
		t.Fatalf("same-origin 303 redirect target must be allowed")
	}
	sameOriginAPI := (&url.URL{Scheme: "http", Host: "127.0.0.1:45678", Path: "/api/v1/status"}).String()
	if !adminNavigationAllowed(sameOriginAPI, origin) {
		t.Fatalf("same-origin sub-path must be allowed")
	}
	if !adminNavigationAllowed("about:blank", origin) {
		t.Fatalf("initial about:blank must be allowed")
	}
	diffPort := (&url.URL{Scheme: "http", Host: "127.0.0.1:9999", Path: "/app/fncpn"}).String()
	if adminNavigationAllowed(diffPort, origin) {
		t.Fatalf("different port must be blocked")
	}
	diffHost := (&url.URL{Scheme: "http", Host: "localhost:45678", Path: "/app/fncpn"}).String()
	if adminNavigationAllowed(diffHost, origin) {
		t.Fatalf("different host must be blocked")
	}
	if adminNavigationAllowed("javascript:alert(1)", origin) {
		t.Fatalf("javascript scheme must be blocked")
	}
}

func TestRound4SpeedTestAllLinksIncludesCloudflareHTTP(t *testing.T) {
	got := speedTestTargetParam(allSpeedTestLinks)
	want := "ipv6,fn-connect,cloudflare,cloudflare-http"
	if got != want {
		t.Fatalf("speedTestTargetParam(all) = %q, want %q", got, want)
	}
	if empty := speedTestTargetParam(nil); empty != want {
		t.Fatalf("speedTestTargetParam(nil) = %q, want %q", empty, want)
	}
}

type cfAutoEntryBackend struct {
	*phase1Backend
	t  *testing.T
	ed cf.AddressEditor
}

func (b *cfAutoEntryBackend) Call(ctx context.Context, method string, params any, result any) error {
	switch method {
	case methodEntrySelection:
		return assignJSON(result, client.EntrySelectionView{
			FNID:      "home-nas",
			Mode:      "auto",
			Available: true,
			Editable:  false,
			Smart:     true,
			Action:    "一键配置",
		})
	case methodCloudflareEntry:
		return assignJSON(result, client.EntrySnapshot{
			CloudflareEntryStatus: client.CloudflareEntryStatus{
				FNID:       "home-nas",
				ActualIP:   "108.162.198.9",
				CurrentIP:  "108.162.198.9",
				Candidates: []string{"108.162.198.9"},
			},
			Controls: client.EntryControls{
				Editable: false,
				Smart:    true,
				Action:   "一键配置",
				Selection: client.EntrySelectionView{
					FNID:      "home-nas",
					Mode:      "auto",
					Available: true,
					Editable:  false,
					Smart:     true,
					Action:    "一键配置",
				},
				Editor: b.ed,
			},
		})
	case methodCloudflareAddress:
		b.t.Errorf("auto mode programmatic render must not trigger cloudflare-address edit RPC")
		return assignJSON(result, b.ed)
	default:
		return b.phase1Backend.Call(ctx, method, params, result)
	}
}

func TestRound4AutoModeEntryIPNotClearedByEffect(t *testing.T) {
	base := newPhase1Backend(model.ClientStatus{State: model.ClientRelay, Path: "cloudflare"})
	base.diagnostics = optionADiagnostics()
	ed := cf.EditAddress(cf.AddressDraft{Family: "4", IP: "108.162.198.9"})
	backend := &cfAutoEntryBackend{phase1Backend: base, t: t, ed: ed}

	a := newApp(nil, backend)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	waitUntil(t, tt, "auto mode real IP loaded", func() bool {
		return a.settings.entryMode.Peek() == "auto" && a.settings.cfAddrSuffix.Peek() == ed.Suffix && ed.Suffix != ""
	})
	// Pump several frames to ensure ui.Effect does not wipe cfAddrSuffix.
	for range 4 {
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if got := a.settings.cfAddrSuffix.Peek(); got != ed.Suffix {
		t.Fatalf("auto mode cfAddrSuffix was cleared: got %q, want %q", got, ed.Suffix)
	}
	for _, forbidden := range []string{"应用入口", "候选入口列表", "最近优选", "测速详情", "无异常"} {
		if tt.HasText(forbidden) {
			t.Fatalf("network settings must not render removed text %q", forbidden)
		}
	}
	assertCleanTester(t, tt)
}

func TestRound4FooterFeedbackCopyAndRefresh(t *testing.T) {
	b := expfbConnectedBackend()
	a, tt, ops := expfbNewMain(t, b)
	defer a.stop()

	waitUntil(t, tt, "connected main loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("已连接 · IPv6 直连")
	})

	a.copyDiagnostics()
	tt.Frame()
	if got := a.footerFeedback.Peek(); got != "已复制" {
		t.Fatalf("expected footerFeedback '已复制', got %q", got)
	}
	if !tt.HasText("已复制") {
		t.Fatalf("expected inline '已复制' text in footer")
	}
	if len(expfbCopiedTexts(ops)) == 0 {
		t.Fatalf("expected diagnostics copied to clipboard")
	}

	a.postUI(func(c *ui.Context) { a.refreshManual(c) })
	waitUntil(t, tt, "refresh feedback shown", func() bool {
		return a.footerFeedback.Peek() == "已刷新" && tt.HasText("已刷新")
	})
	assertCleanTester(t, tt)
}

func TestRound4bSpeedTestCanvasNoShortDashPrimitives(t *testing.T) {
	xs2 := []float32{58, 442}
	xs3 := []float32{58, 250, 442}
	for _, tc := range []struct {
		name     string
		xs       []float32
		active   bool
		wantSegs int
	}{
		{"idle-2node", xs2, false, 1},
		{"active-2node", xs2, true, 2},
		{"completed-2node", xs2, false, 1},
		{"idle-3node", xs3, false, 2},
		{"active-3node", xs3, true, 4},
	} {
		segs := speedTestLinkSegments(tc.xs, 68, tc.active)
		if len(segs) != tc.wantSegs {
			t.Fatalf("%s: got %d segments, want %d", tc.name, len(segs), tc.wantSegs)
		}
		for i, seg := range segs {
			if seg.y1 != seg.y2 {
				t.Fatalf("%s seg %d: non-horizontal line (%v->%v)", tc.name, i, seg.y1, seg.y2)
			}
			if seg.x2-seg.x1 <= 10 {
				t.Fatalf("%s seg %d: unexpected short dash primitive width=%.1f", tc.name, i, seg.x2-seg.x1)
			}
		}
	}
}

func TestRound4bSpeedTestTableReusedInPlaceAndAligned(t *testing.T) {
	b := newPhase1Backend(model.ClientStatus{State: model.ClientRelay, Path: "cloudflare"})
	b.diagnostics = optionADiagnostics()
	a := newApp(nil, b)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	f64 := func(v float64) *float64 { return &v }

	// Active phase 1: IPv6 latency done, download/upload still unmeasured; FN Connect unmeasured.
	a.settings.speedRunning.Set(true)
	a.settings.speedStatus.Set(client.SpeedTestStatus{
		Active: true,
		Link:   "ipv6",
		Stage:  "download",
		Results: []client.SpeedTestResult{
			{Link: "ipv6", LatencyMS: f64(21.6)},
			{Link: "fn-connect"},
		},
	})
	tt.Frame()

	for _, want := range []string{"测试结果", "链路", "延迟", "下载", "上传", "IPv6 直连", "21.6 ms", "FN Connect 中继", "—"} {
		if !tt.HasText(want) {
			t.Fatalf("active speedtest table missing %q", want)
		}
	}
	if tt.HasText("IPv6 直连 · 21.6 ms") {
		t.Fatalf("active speedtest must reuse 4-column table instead of summary line")
	}

	// Active phase 2: in-place cell update as download & upload finish on the same row.
	a.settings.speedStatus.Set(client.SpeedTestStatus{
		Active: true,
		Link:   "ipv6",
		Stage:  "upload",
		Results: []client.SpeedTestResult{
			{Link: "ipv6", LatencyMS: f64(21.6), DownloadMbps: f64(138.3), UploadMbps: f64(93.1)},
			{Link: "fn-connect"},
		},
	})
	tt.Frame()
	if !tt.HasText("138.3 Mbps") || !tt.HasText("93.1 Mbps") {
		t.Fatalf("expected in-place cell updates for download/upload during active speedtest")
	}

	// Completed state: same 4-column table with strict column X alignment across header & cells.
	a.settings.speedRunning.Set(false)
	a.settings.speedStatus.Set(client.SpeedTestStatus{
		Active: false,
		Stage:  "completed",
		Results: []client.SpeedTestResult{
			{Link: "ipv6", LatencyMS: f64(22.1), DownloadMbps: f64(126.3)},
			{Link: "fn-connect"},
			{Link: "cloudflare"},
		},
	})
	tt.Frame()

	hdrLink, ok0 := tt.Find("链路")
	hdrLat, ok1 := tt.Find("延迟")
	hdrDown, ok2 := tt.Find("下载")
	hdrUp, ok3 := tt.Find("上传")
	if !ok0 || !ok1 || !ok2 || !ok3 {
		t.Fatalf("missing table headers: ok=%v,%v,%v,%v", ok0, ok1, ok2, ok3)
	}
	cellLat, okLat := tt.Find("22.1 ms")
	cellDown, okDown := tt.Find("126.3 Mbps")
	cellDash, okDash := tt.Find("—")
	if !okLat || !okDown || !okDash {
		t.Fatalf("missing table cells: lat=%v down=%v dash=%v", okLat, okDown, okDash)
	}
	absDiff := func(a, b float32) float32 {
		if a > b {
			return a - b
		}
		return b - a
	}
	if absDiff(cellLat.X, hdrLat.X) > 1.0 {
		t.Fatalf("latency cell X=%.1f misaligned with header X=%.1f", cellLat.X, hdrLat.X)
	}
	if absDiff(cellDown.X, hdrDown.X) > 1.0 {
		t.Fatalf("download cell X=%.1f misaligned with header X=%.1f", cellDown.X, hdrDown.X)
	}
	// First "—" is ipv6 upload column (must align with hdrUp.X) or fn-connect latency (hdrLat.X).
	if absDiff(cellDash.X, hdrUp.X) > 1.0 && absDiff(cellDash.X, hdrLat.X) > 1.0 {
		t.Fatalf("placeholder '—' X=%.1f misaligned with columns (lat=%.1f, down=%.1f, up=%.1f, link=%.1f)", cellDash.X, hdrLat.X, hdrDown.X, hdrUp.X, hdrLink.X)
	}
	assertCleanTester(t, tt)
}
