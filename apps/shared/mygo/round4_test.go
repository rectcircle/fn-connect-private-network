package main

import (
	"context"
	"net/url"
	"strings"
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

func TestRound4cDiagExpandedHeightAndToggleStability(t *testing.T) {
	b := expfbConnectedBackend()
	a, tt, _ := expfbNewMain(t, b)
	defer a.stop()

	waitUntil(t, tt, "connected main loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("已连接 · IPv6 直连")
	})

	// Helper: measure the recessed diagnostics box vertical span in light theme
	// by scanning a vertical column near the right edge of the box (x=mainWindowWidth-36)
	// for the box border/fill (#E2E5EB / #F7F8FA) between the toggle row and footer.
	measureDiagBox := func(toggleBottom, footerBtnTop float32) (topY, botY int) {
		img := tt.Image()
		x := mainWindowWidth - 36
		startY := int(toggleBottom) + 1
		// Stop above the footer top border (footer has 10px top padding + 1px divider above footer buttons).
		endY := int(footerBtnTop) - 12
		topY, botY = -1, -1
		for y := startY; y < endY; y++ {
			r, g, b, _ := img.At(x, y).RGBA()
			r8, g8, b8 := uint8(r>>8), uint8(g>>8), uint8(b>>8)
			// White window background is (255,255,255); diag box fill/border is <= 249.
			if r8 < 252 || g8 < 252 || b8 < 252 {
				if topY < 0 {
					topY = y
				}
				botY = y
			} else if topY >= 0 {
				break
			}
		}
		return topY, botY
	}

	mustFind := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("expected %q in main window", label)
		}
		return r
	}

	heroCollapsed := mustFind("已连接 · IPv6 直连")
	kvCollapsed := mustFind("网络链路")
	actionCollapsed := mustFind("重新检测")
	toggleCollapsed := mustFind("诊断详情")
	footerCollapsed := mustFind("更换 NAS")

	cTop, cBot := measureDiagBox(toggleCollapsed.Y+toggleCollapsed.H, footerCollapsed.Y)
	collapsedH := cBot - cTop + 1
	if collapsedH < 80 || collapsedH > 90 {
		t.Fatalf("collapsed diagnostics box height = %d (top=%d bot=%d), want ~84", collapsedH, cTop, cBot)
	}
	// Collapsed state must leave a clear visual gap above the footer (only expanded state fills to footer).
	if collapsedGap := int(footerCollapsed.Y) - cBot; collapsedGap < 80 {
		t.Fatalf("collapsed diagnostics box gap above footer = %dpx (bot=%d footerY=%.1f), want >= 80px", collapsedGap, cBot, footerCollapsed.Y)
	}

	// Expand diagnostics details.
	if err := tt.Click("诊断详情"); err != nil {
		t.Fatalf("failed to click 诊断详情 to expand: %v", err)
	}
	tt.Frame()
	if !a.diagnosticsExpanded.Peek() {
		t.Fatalf("expected diagnosticsExpanded=true after click")
	}

	heroExpanded := mustFind("已连接 · IPv6 直连")
	kvExpanded := mustFind("网络链路")
	actionExpanded := mustFind("重新检测")
	toggleExpanded := mustFind("诊断详情")
	footerExpanded := mustFind("更换 NAS")

	// Verify zero jitter / compression on all surrounding elements.
	for _, pair := range []struct {
		name string
		a, b ui.Rect
	}{
		{"hero", heroCollapsed, heroExpanded},
		{"kv", kvCollapsed, kvExpanded},
		{"action", actionCollapsed, actionExpanded},
		{"toggle", toggleCollapsed, toggleExpanded},
		{"footer", footerCollapsed, footerExpanded},
	} {
		dy := pair.a.Y - pair.b.Y
		if dy < 0 {
			dy = -dy
		}
		if dy > 1.0 {
			t.Fatalf("%s shifted on expand: Y %.1f -> %.1f", pair.name, pair.a.Y, pair.b.Y)
		}
	}

	eTop, eBot := measureDiagBox(toggleExpanded.Y+toggleExpanded.H, footerExpanded.Y)
	expandedH := eBot - eTop + 1
	t.Logf("diag box height: collapsed=%d (%d..%d), expanded=%d (%d..%d), footerY=%.1f",
		collapsedH, cTop, cBot, expandedH, eTop, eBot, footerExpanded.Y)
	if expandedH <= collapsedH+40 {
		t.Fatalf("expanded diagnostics box height = %d must grow significantly above collapsed %d", expandedH, collapsedH)
	}
	if float32(eBot) >= footerExpanded.Y {
		t.Fatalf("expanded diagnostics box bottom %d overlaps footer Y=%.1f", eBot, footerExpanded.Y)
	}
	// Verify remaining gap to footer top is small (body bottom padding 10 + footer top padding 10 = ~20px).
	if gap := int(footerExpanded.Y) - eBot; gap > 32 {
		t.Fatalf("expanded diagnostics box leaves too much wasted space above footer: gap=%dpx", gap)
	}

	// Verify no outer scrollbar: scrolling over KV list must not move Hero.
	tt.Scroll(ui.Point{X: kvExpanded.X + 10, Y: kvExpanded.Y + 5}, 0, -120)
	tt.Frame()
	heroAfterOuterScroll := mustFind("已连接 · IPv6 直连")
	if heroAfterOuterScroll.Y != heroExpanded.Y {
		t.Fatalf("main window scrolled vertically on outer wheel: hero Y %.1f -> %.1f", heroExpanded.Y, heroAfterOuterScroll.Y)
	}

	// Collapse back and verify height & surrounding elements restore cleanly.
	if err := tt.Click("诊断详情"); err != nil {
		t.Fatalf("failed to click 诊断详情 to collapse: %v", err)
	}
	tt.Frame()
	if a.diagnosticsExpanded.Peek() {
		t.Fatalf("expected diagnosticsExpanded=false after second click")
	}
	rTop, rBot := measureDiagBox(toggleCollapsed.Y+toggleCollapsed.H, footerCollapsed.Y)
	restoredH := rBot - rTop + 1
	if restoredH < 80 || restoredH > 90 {
		t.Fatalf("restored collapsed diagnostics box height = %d, want ~84", restoredH)
	}
	if restoredGap := int(footerCollapsed.Y) - rBot; restoredGap < 80 {
		t.Fatalf("restored collapsed diagnostics box gap above footer = %dpx, want >= 80px", restoredGap)
	}
	// Guardrail: fixed-size main window must not reuse legacy "main" StateKey
	// (which could restore stale 520x500 bounds from window-state.json and crush the collapsed gap).
	if mainWindowStateKey == "main" || mainWindowStateKey != "main-480x620" {
		t.Fatalf("mainWindowStateKey = %q, want dimension-versioned key \"main-480x620\"", mainWindowStateKey)
	}
	assertCleanTester(t, tt)
}

func TestRound4dErrorsRoutedToDiagnosticsNotStatusHero(t *testing.T) {
	b := expfbConnectedBackend()
	a, tt, _ := expfbNewMain(t, b)
	defer a.stop()

	waitUntil(t, tt, "connected main loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("已连接 · IPv6 直连")
	})

	mustFind := func(label string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("expected %q in main window", label)
		}
		return r
	}

	heroBase := mustFind("已连接 · IPv6 直连")
	kvBase := mustFind("网络链路")
	toggleBase := mustFind("诊断详情")
	footerBase := mustFind("更换 NAS")

	// 1. Connection/probe error + DNS error + IPv6 direct error must appear inside
	// the diagnostics box (below toggle), NOT under the status hero or in KV rows.
	a.postUI(func(*ui.Context) {
		a.status.Set(model.ClientStatus{
			State:     model.ClientProbing,
			LastError: &model.Error{Code: model.ErrorUnavailable, Message: "probe handshake timed out"},
			DNS: model.DNSStatus{
				State:     "degraded",
				Suffix:    "nas.internal",
				LastError: &model.Error{Code: model.ErrorInternal, Message: "dns resolver failed"},
			},
		})
		diag := a.diagnostics.Peek()
		diag.Direct = model.DirectDiagnostics{
			Reason:    "",
			LastError: &model.Error{Code: model.ErrorTimeout, Message: "udp6 probe timeout"},
		}
		a.diagnostics.Set(diag)
	})
	tt.Frame()

	heroProbing := mustFind("正在检测")
	kvAfterErr := mustFind("网络链路")
	toggleAfterErr := mustFind("诊断详情")
	footerAfterErr := mustFind("更换 NAS")

	// Status area and KV list must NOT shift vertically when errors appear
	// (no error line inserted under hero; allow <=2px font metric delta between titles).
	absDelta := func(a, b float32) float32 {
		if a > b {
			return a - b
		}
		return b - a
	}
	if absDelta(kvAfterErr.Y, kvBase.Y) > 2.0 || absDelta(toggleAfterErr.Y, toggleBase.Y) > 2.0 || absDelta(footerAfterErr.Y, footerBase.Y) > 1.0 {
		t.Fatalf("main layout shifted when errors appeared: kv %.1f->%.1f toggle %.1f->%.1f footer %.1f->%.1f",
			kvBase.Y, kvAfterErr.Y, toggleBase.Y, toggleAfterErr.Y, footerBase.Y, footerAfterErr.Y)
	}
	if absDelta(heroProbing.Y, heroBase.Y) > 2.0 {
		t.Fatalf("status hero shifted vertically: %.1f -> %.1f", heroBase.Y, heroProbing.Y)
	}

	// Verify all three errors are rendered inside the diagnostics box (Y > toggle bottom).
	summary := formatDiagnosticsSummary(effectiveDiagnostics(a.diagnostics.Peek(), a.status.Peek()), a.daemonError.Peek(), a.trPeek)
	for _, want := range []string{"probe handshake timed out", "dns resolver failed", "IPv6: udp6 probe timeout"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("diagnostics summary %q missing %q", summary, want)
		}
		if !tt.HasText(want) {
			t.Fatalf("expected error %q rendered in main window diagnostics box", want)
		}
	}
	rDiag, ok := tt.Find(summary)
	if !ok {
		t.Fatalf("expected diagnostics summary node in main window (summary=%q)", summary)
	}
	if rDiag.Y <= toggleAfterErr.Y+toggleAfterErr.H {
		t.Fatalf("diagnostics errors rendered above diagnostics box (Y=%.1f, toggleBottom=%.1f)", rDiag.Y, toggleAfterErr.Y+toggleAfterErr.H)
	}

	// Direct KV row must show "尚未检测" rather than leaking direct.LastError.Message.
	if !tt.HasText("尚未检测") {
		t.Fatalf("expected direct KV row to show 尚未检测 rather than raw direct error")
	}

	// 2. Daemon/operation error on main status panel must also route into diagnostics
	// box without pushing down the Hero with a top red banner.
	a.postUI(func(*ui.Context) {
		a.daemonError.Set("rpc call failed: socket closed")
	})
	tt.Frame()
	heroAfterDaemonErr := mustFind("正在检测")
	if heroAfterDaemonErr.Y != heroProbing.Y {
		t.Fatalf("daemonError pushed status hero down on main view: %.1f -> %.1f", heroProbing.Y, heroAfterDaemonErr.Y)
	}
	summaryWithDaemon := formatDiagnosticsSummary(effectiveDiagnostics(a.diagnostics.Peek(), a.status.Peek()), a.daemonError.Peek(), a.trPeek)
	if !strings.Contains(summaryWithDaemon, "rpc call failed: socket closed") || !tt.HasText("rpc call failed: socket closed") {
		t.Fatalf("expected daemonError in diagnostics summary, got %q", summaryWithDaemon)
	}
	rDaemon, ok := tt.Find(summaryWithDaemon)
	if !ok {
		t.Fatalf("expected diagnostics summary node with daemonError")
	}
	if rDaemon.Y <= toggleAfterErr.Y+toggleAfterErr.H {
		t.Fatalf("daemonError rendered above diagnostics box (Y=%.1f, toggleBottom=%.1f)", rDaemon.Y, toggleAfterErr.Y+toggleAfterErr.H)
	}

	// 3. Expanded diagnostics JSON view shows full error payloads inside expanded box.
	if err := tt.Click("诊断详情"); err != nil {
		t.Fatalf("failed to expand diagnostics: %v", err)
	}
	tt.Frame()
	if !tt.HasText("operationError") || !tt.HasText("probe handshake timed out") {
		t.Fatalf("expanded diagnostics JSON must contain operationError and status.lastError")
	}

	assertCleanTester(t, tt)
}

func TestRound4eDiagErrorRendersRedAndNormalNeutral(t *testing.T) {
	// Unit-check diagnosticsHasError across all error sources.
	if diagnosticsHasError(model.ClientDiagnostics{}, "") {
		t.Fatalf("empty diagnostics must not report error")
	}
	if !diagnosticsHasError(model.ClientDiagnostics{}, "rpc failed") {
		t.Fatalf("opErr must report error")
	}
	if !diagnosticsHasError(model.ClientDiagnostics{Status: model.ClientStatus{LastError: &model.Error{Message: "boom"}}}, "") {
		t.Fatalf("status.LastError must report error")
	}
	if !diagnosticsHasError(model.ClientDiagnostics{Status: model.ClientStatus{DNS: model.DNSStatus{LastError: &model.Error{Message: "dns"}}}}, "") {
		t.Fatalf("dns.LastError must report error")
	}
	if !diagnosticsHasError(model.ClientDiagnostics{Direct: model.DirectDiagnostics{LastError: &model.Error{Message: "v6"}}}, "") {
		t.Fatalf("direct.LastError must report error")
	}

	b := expfbConnectedBackend()
	a, tt, _ := expfbNewMain(t, b)
	defer a.stop()

	waitUntil(t, tt, "connected main loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("已连接 · IPv6 直连")
	})

	countRedPixels := func(r ui.Rect) int {
		img := tt.Image()
		x0, y0 := int(r.X), int(r.Y)
		x1, y1 := int(r.X+r.W), int(r.Y+r.H)
		if x0 < 0 {
			x0 = 0
		}
		if y0 < 0 {
			y0 = 0
		}
		if x1 > img.Bounds().Max.X {
			x1 = img.Bounds().Max.X
		}
		if y1 > img.Bounds().Max.Y {
			y1 = img.Bounds().Max.Y
		}
		red := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				cr, cg, cb, _ := img.At(x, y).RGBA()
				r8, g8, b8 := int(cr>>8), int(cg>>8), int(cb>>8)
				// Danger red (#DC2626, RGB 220,38,38) glyph pixels have strong R dominance
				// over both G and B (threshold >= 100 avoids false positives from Windows
				// DirectWrite ClearType subpixel AA fringes on neutral dark text, which
				// produce warm orange-ish edges with R-G ~ 55..75).
				if r8 >= 160 && r8-g8 >= 100 && r8-b8 >= 100 {
					red++
				}
			}
		}
		return red
	}

	// Normal state (no error): diagnostics summary text must be neutral (no red pixels).
	normalSummary := formatDiagnosticsSummary(effectiveDiagnostics(a.diagnostics.Peek(), a.status.Peek()), "", a.trPeek)
	rNormal, ok := tt.Find(normalSummary)
	if !ok {
		t.Fatalf("normal diagnostics summary not found: %q", normalSummary)
	}
	if red := countRedPixels(rNormal); red != 0 {
		t.Fatalf("normal diagnostics summary should have 0 red pixels, got %d", red)
	}

	// Error state: diagnostics summary text must render in danger red.
	a.postUI(func(*ui.Context) {
		a.status.Set(model.ClientStatus{
			State:     model.ClientProbing,
			LastError: &model.Error{Code: model.ErrorUnavailable, Message: "probe handshake timed out"},
		})
	})
	tt.Frame()

	errSummary := formatDiagnosticsSummary(effectiveDiagnostics(a.diagnostics.Peek(), a.status.Peek()), a.daemonError.Peek(), a.trPeek)
	rErr, ok := tt.Find(errSummary)
	if !ok {
		t.Fatalf("error diagnostics summary not found: %q", errSummary)
	}
	if red := countRedPixels(rErr); red == 0 {
		t.Fatalf("error diagnostics summary must render in red (colorNativeDanger), got 0 red pixels in rect %+v", rErr)
	}
	assertCleanTester(t, tt)
}

func TestRound4eSpeedTestDiagramVisibilityByState(t *testing.T) {
	// Pure state matrix check: idle / running / canceled / completed / failed.
	for _, tc := range []struct {
		name    string
		running bool
		st      client.SpeedTestStatus
		want    bool
	}{
		{"idle", false, client.SpeedTestStatus{}, false},
		{"running-flag", true, client.SpeedTestStatus{Stage: "preparing"}, true},
		{"running-active", false, client.SpeedTestStatus{Active: true, Stage: "download"}, true},
		{"canceled", false, client.SpeedTestStatus{Active: false, Stage: "canceled"}, false},
		{"completed", false, client.SpeedTestStatus{Active: false, Stage: "completed"}, false},
		{"failed", false, client.SpeedTestStatus{Active: false, Stage: "failed"}, false},
	} {
		if got := speedTestDiagramVisible(tc.running, tc.st); got != tc.want {
			t.Fatalf("speedTestDiagramVisible(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}

	// UI layout verification: 184px canvas box is absent in canceled/completed states
	// and present only during active speedtest.
	b := newPhase1Backend(model.ClientStatus{State: model.ClientRelay, Path: "cloudflare"})
	b.diagnostics = optionADiagnostics()
	a := newApp(nil, b)
	a.setPlatformOps(&fakePlatformOps{})
	a.settings.activeTab.Set("network")

	tt := ui.NewTester(a.settingsView, settingsWindowWidth, settingsWindowHeight)
	defer a.settings.cancelStreams()

	// 1. Canceled state with results row: diagram hidden, table directly below controls.
	a.settings.speedRunning.Set(false)
	a.settings.speedStatus.Set(client.SpeedTestStatus{
		Active:  false,
		Link:    "ipv6",
		Stage:   "canceled",
		Results: []client.SpeedTestResult{{Link: "ipv6"}},
	})
	tt.Frame()
	btnCanceled, ok1 := tt.Find("开始测速")
	tblCanceled, ok2 := tt.Find("测试结果")
	if !ok1 || !ok2 {
		t.Fatalf("canceled state missing controls/table: btn=%v tbl=%v", ok1, ok2)
	}
	gapCanceled := tblCanceled.Y - (btnCanceled.Y + btnCanceled.H)
	if gapCanceled >= 120 {
		t.Fatalf("canceled state should hide 184px diagram canvas, but gap between button and table is %.1fpx", gapCanceled)
	}

	// 2. Active running state: 184px diagram canvas mounted, pushing table down >= 184px.
	a.settings.speedRunning.Set(true)
	a.settings.speedStatus.Set(client.SpeedTestStatus{
		Active:  true,
		Link:    "ipv6",
		Stage:   "download",
		Results: []client.SpeedTestResult{{Link: "ipv6"}},
	})
	tt.Frame()
	btnActive, ok1 := tt.Find("开始测速")
	tblActive, ok2 := tt.Find("测试结果")
	if !ok1 || !ok2 {
		t.Fatalf("active state missing controls/table: btn=%v tbl=%v", ok1, ok2)
	}
	gapActive := tblActive.Y - (btnActive.Y + btnActive.H)
	if gapActive < 184 {
		t.Fatalf("active state should show 184px diagram canvas, but gap between button and table is only %.1fpx", gapActive)
	}

	// 3. Completed state: diagram unmounted again, table returns directly below controls.
	a.settings.speedRunning.Set(false)
	a.settings.speedStatus.Set(client.SpeedTestStatus{
		Active:  false,
		Link:    "ipv6",
		Stage:   "completed",
		Results: []client.SpeedTestResult{{Link: "ipv6"}},
	})
	tt.Frame()
	btnDone, _ := tt.Find("开始测速")
	tblDone, _ := tt.Find("测试结果")
	gapDone := tblDone.Y - (btnDone.Y + btnDone.H)
	if gapDone >= 120 {
		t.Fatalf("completed state should hide 184px diagram canvas, but gap between button and table is %.1fpx", gapDone)
	}
	assertCleanTester(t, tt)
}

func TestRound4fAdminWindowPositionedAtMainWindow(t *testing.T) {
	// 1. No anchor -> fallback preserves default bounds and StateKey, Position nil.
	optsNil := adminWindowOptionsWithAnchor("FnCPN 管理后台", "", nil, resolveAdminAnchor(nil))
	if optsNil.Position != nil {
		t.Fatalf("expected nil Position without anchor, got %+v", optsNil.Position)
	}
	if optsNil.StateKey != "admin" {
		t.Fatalf("expected fallback StateKey \"admin\", got %q", optsNil.StateKey)
	}
	if optsNil.Width != 1000 || optsNil.Height != 720 || optsNil.MinWidth != 640 || optsNil.MinHeight != 480 {
		t.Fatalf("unexpected default admin bounds: %+v", optsNil)
	}

	// 2. Dynamic anchor follows main window moves on every open, including (0, 0),
	// and clears StateKey so stale saved bounds cannot override the main window origin.
	curX, curY, avail := 320, 180, true
	anchorFn := func() (int, int, bool) { return curX, curY, avail }

	p1 := resolveAdminAnchor(anchorFn)
	opts1 := adminWindowOptionsWithAnchor("FnCPN 管理后台", "", nil, p1)
	if opts1.Position == nil || opts1.Position.X != 320 || opts1.Position.Y != 180 {
		t.Fatalf("expected Position (320,180), got %+v", opts1.Position)
	}
	if opts1.StateKey != "" {
		t.Fatalf("expected empty StateKey when anchored so persisted state does not override Position, got %q", opts1.StateKey)
	}
	if opts1.Width != 1000 || opts1.Height != 720 || opts1.MinWidth != 640 || opts1.MinHeight != 480 {
		t.Fatalf("anchored admin window must keep original size constraints: %+v", opts1)
	}
	if !opts1.Page.Untrusted {
		t.Fatalf("anchored admin window must preserve Untrusted sandbox isolation")
	}

	// Move main window to (0, 0) and reopen -> Position must still be non-nil (0, 0), not centered.
	curX, curY = 0, 0
	p2 := resolveAdminAnchor(anchorFn)
	opts2 := adminWindowOptionsWithAnchor("FnCPN 管理后台", "", nil, p2)
	if opts2.Position == nil || opts2.Position.X != 0 || opts2.Position.Y != 0 {
		t.Fatalf("expected explicit Position (0,0) after moving main window, got %+v", opts2.Position)
	}

	// Move main window to a secondary monitor with negative X -> follows latest coordinates.
	curX, curY = -960, 120
	p3 := resolveAdminAnchor(anchorFn)
	opts3 := adminWindowOptionsWithAnchor("FnCPN 管理后台", "", nil, p3)
	if opts3.Position == nil || opts3.Position.X != -960 || opts3.Position.Y != 120 {
		t.Fatalf("expected Position (-960,120) on secondary monitor, got %+v", opts3.Position)
	}

	// Unavailable main window -> nil anchor fallback.
	avail = false
	if p := resolveAdminAnchor(anchorFn); p != nil {
		t.Fatalf("expected nil anchor when main window unavailable, got %+v", p)
	}

	// Nil mygoWindowHost returns ok=false without panicking.
	host := newMyGoWindowHost(nil)
	if _, _, ok := host.WindowPosition(); ok {
		t.Fatalf("expected WindowPosition ok=false when host has no window")
	}
}

func optionADiagnostics() model.ClientDiagnostics {
	return model.ClientDiagnostics{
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
}

func expfbConnectedBackend() *phase1Backend {
	now := time.Now()
	b := newPhase1Backend(model.ClientStatus{
		State:         model.ClientDirect,
		Path:          "ipv6",
		Interface:     "utun6",
		MTU:           1280,
		LastHandshake: &now,
		DNS:           model.DNSStatus{State: "就绪", Suffix: "home-nas.fncpn"},
	})
	b.diagnostics = optionADiagnostics()
	return b
}

func expfbNewMain(t *testing.T, b *phase1Backend) (*app, *ui.Tester, *fakePlatformOps) {
	t.Helper()
	ops := &fakePlatformOps{}
	a := newApp(nil, b)
	a.setPlatformOps(ops)
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	return a, tt, ops
}

func expfbCopiedTexts(ops *fakePlatformOps) []string {
	ops.mu.Lock()
	defer ops.mu.Unlock()
	return append([]string(nil), ops.copiedTexts...)
}
