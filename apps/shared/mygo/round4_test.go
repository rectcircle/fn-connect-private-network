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
