package main

import (
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestDescribeErrorAuthRequiredLocalized(t *testing.T) {
	catalog, err := loadLocalizationCatalog(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	trZH := func(k string) string { return k }
	trEN := func(k string) string {
		if en, ok := catalog[k]; ok && en != "" {
			return en
		}
		return k
	}

	expiredErr := &model.Error{
		Code:      model.ErrorAuthRequired,
		Message:   "fnOS session expired; sign in again",
		Operation: "native_session.recover",
	}
	if got := describeError(expiredErr, trZH); got != "登录已失效，请重新登录。" {
		t.Fatalf("describeError(expired, zh) = %q, want %q", got, "登录已失效，请重新登录。")
	}
	if got := describeError(expiredErr, trEN); got != "Your session expired. Sign in again." {
		t.Fatalf("describeError(expired, en) = %q, want %q", got, "Your session expired. Sign in again.")
	}

	// Preserve existing login-required and invalid-credentials mappings.
	loginFirst := model.NewError(model.ErrorAuthRequired, "请先登录 NAS", false)
	if got := describeError(loginFirst, trZH); got != "请先登录 NAS" {
		t.Fatalf("describeError(loginFirst, zh) = %q, want %q", got, "请先登录 NAS")
	}

	badCreds := &model.Error{
		Code:      model.ErrorAuthRequired,
		Message:   "invalid credentials",
		Operation: "native_session.authenticate",
	}
	if got := describeError(badCreds, trZH); got != "用户名或密码无效，请重试" {
		t.Fatalf("describeError(badCreds, zh) = %q, want %q", got, "用户名或密码无效，请重试")
	}
}

func TestFormatDNSLocalizedStates(t *testing.T) {
	catalog, err := loadLocalizationCatalog(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	trZH := func(k string) string { return k }
	trEN := func(k string) string {
		if en, ok := catalog[k]; ok && en != "" {
			return en
		}
		return k
	}

	cases := []struct {
		name   string
		dns    model.DNSStatus
		wantZH string
		wantEN string
	}{
		{
			name:   "empty",
			dns:    model.DNSStatus{},
			wantZH: "—",
			wantEN: "—",
		},
		{
			name:   "inactive",
			dns:    model.DNSStatus{State: "inactive"},
			wantZH: "未连接",
			wantEN: "Not connected",
		},
		{
			name:   "ready with suffix",
			dns:    model.DNSStatus{State: "ready", Suffix: "nas.fncpn"},
			wantZH: "就绪 · nas.fncpn",
			wantEN: "Ready · nas.fncpn",
		},
		{
			name:   "preparing",
			dns:    model.DNSStatus{State: "preparing"},
			wantZH: "正在读取",
			wantEN: "Loading",
		},
		{
			name:   "degraded",
			dns:    model.DNSStatus{State: "degraded"},
			wantZH: "降级",
			wantEN: "Degraded",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := model.ClientStatus{DNS: tc.dns}
			if got := formatDNS(st, trZH); got != tc.wantZH {
				t.Errorf("formatDNS(%+v, zh) = %q, want %q", tc.dns, got, tc.wantZH)
			}
			if got := formatDNS(st, trEN); got != tc.wantEN {
				t.Errorf("formatDNS(%+v, en) = %q, want %q", tc.dns, got, tc.wantEN)
			}
		})
	}
}

func TestAuthRequiredSingleReloginButtonAndLocalizedDiagnostics(t *testing.T) {
	catalog, err := loadLocalizationCatalog(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	b := newPhase1Backend(model.ClientStatus{
		State: model.ClientAuthRequired,
		DNS:   model.DNSStatus{State: "inactive"},
		LastError: &model.Error{
			Code:      model.ErrorAuthRequired,
			Message:   "fnOS session expired; sign in again",
			Operation: "native_session.recover",
		},
	})
	b.diagnostics = model.ClientDiagnostics{
		FNID:                "rectcircle-mi-nuc",
		Username:            "rectcircle",
		Administrator:       true,
		ClientAddress:       "10.253.203.2/32",
		NASAddress:          "192.168.71.2",
		PrivilegedAvailable: true,
	}

	a := newApp(catalog, b)
	a.setPlatformOps(&fakePlatformOps{})
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer a.stop()

	waitUntil(t, tt, "auth required status loaded", func() bool {
		return a.statusLoaded.Peek() && tt.HasText("需要登录")
	})
	tt.Frame()

	// Exactly one "重新登录" button in action bar (no duplicate).
	reloginCount := 0
	for _, txt := range tt.Texts() {
		if txt == "重新登录" {
			reloginCount++
		}
	}
	if reloginCount != 1 {
		t.Fatalf("expected exactly 1 重新登录 text on AUTH_REQUIRED screen, got %d; texts=%q", reloginCount, tt.Texts())
	}

	// Diagnostics box must show localized Chinese message, not raw English.
	if !tt.HasText("登录已失效，请重新登录。") {
		t.Errorf("expected localized expired session message in diagnostics box; texts=%q", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "fnOS session expired") {
			t.Errorf("raw English session expired error leaked into UI: %q", txt)
		}
		if txt == "inactive" {
			t.Errorf("raw English DNS state 'inactive' leaked into UI")
		}
	}
	if !tt.HasText("未连接") {
		t.Errorf("expected localized DNS state 未连接")
	}

	// Transitioning to PAUSED restores the secondary "重新登录" button beside "连接".
	b.pushStatus(model.ClientStatus{State: model.ClientPaused})
	waitUntil(t, tt, "paused state restores secondary relogin button", func() bool {
		return tt.HasText("连接") && tt.HasText("重新登录")
	})

	assertCleanTester(t, tt)
}

func TestPrivilegedServiceNeedsRepairTruthTable(t *testing.T) {
	cases := []struct {
		name string
		diag model.ClientDiagnostics
		want bool
	}{
		{
			name: "active does not need repair",
			diag: model.ClientDiagnostics{PrivilegedActive: true, PrivilegedAvailable: true},
			want: false,
		},
		{
			name: "active overrides degraded",
			diag: model.ClientDiagnostics{PrivilegedActive: true, PrivilegedDegraded: true},
			want: false,
		},
		{
			name: "available but inactive (idle/disconnected) does not need repair",
			diag: model.ClientDiagnostics{PrivilegedAvailable: true},
			want: false,
		},
		{
			name: "degraded needs repair",
			diag: model.ClientDiagnostics{PrivilegedAvailable: true, PrivilegedDegraded: true},
			want: true,
		},
		{
			name: "unavailable needs repair",
			diag: model.ClientDiagnostics{PrivilegedAvailable: false},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := privilegedServiceNeedsRepair(tc.diag); got != tc.want {
				t.Errorf("privilegedServiceNeedsRepair(%+v) = %v, want %v", tc.diag, got, tc.want)
			}
		})
	}
}

func TestNativeKVRowTrailingButtonNoOverlap(t *testing.T) {
	valSig := ui.NewSignal("不可用")
	showBtn := ui.NewSignal(true)

	view := func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 20), s.Gap(6)).Children(func() {
			uiNativeKVRow(
				func() string { return "特权服务" },
				func() string { return valSig.Get() },
				false,
				func() {
					ui.Show(func() bool { return showBtn.Get() }, func() {
						ui.Button("修复服务").Style(styleNativeInlineBtn)
					})
				},
			)
		})
	}

	tt := ui.NewTester(view, mainWindowWidth, 120)
	tt.Frame()

	for _, valueText := range []string{"不可用", "降级运行", "可用", "Service unavailable"} {
		valSig.Set(valueText)
		tt.Frame()

		valRect, okVal := tt.Find(valueText)
		btnRect, okBtn := tt.Find("修复服务")
		if !okVal {
			t.Fatalf("value text %q not found", valueText)
		}
		if !okBtn {
			t.Fatalf("trailing button 修复服务 not found for value %q", valueText)
		}
		if rectsOverlap(valRect, btnRect) {
			t.Errorf("value %q (%+v) overlaps trailing button 修复服务 (%+v)", valueText, valRect, btnRect)
		}
		if btnRect.X < valRect.X+valRect.W {
			t.Errorf("trailing button X (%.2f) starts before value right edge (%.2f) for %q", btnRect.X, valRect.X+valRect.W, valueText)
		}
		if btnRect.X+btnRect.W > mainWindowWidth {
			t.Errorf("trailing button overflows window width %d: %+v", mainWindowWidth, btnRect)
		}
	}

	assertCleanTester(t, tt)
}
