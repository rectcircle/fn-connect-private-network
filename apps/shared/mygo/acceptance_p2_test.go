package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// TestP1LoginErrorI18nAndNoDuplicateDetail guards P1:
// Login authentication errors must map to localized messages (matching legacy
// FnCPNApp.swift loginFailureMessage) instead of raw English with duplicate
// "(...)" detail text.
func TestP1LoginErrorI18nAndNoDuplicateDetail(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	a := newApp(catalog, newFakeDaemon(model.ClientStatus{State: model.ClientUnconfigured}))

	authErr := model.WithOperation(
		&model.Error{
			Code:    model.ErrorAuthRequired,
			Message: "fnOS username or password is invalid",
			Detail:  "fnOS username or password is invalid",
		},
		"native_session.authenticate",
	)

	a.setLocale("zh-Hans")
	if got, _, _ := classifyAuthFactor(authErr, a.trPeek); got != "用户名或密码无效，请重试" {
		t.Fatalf("zh-Hans auth error = %q, want %q", got, "用户名或密码无效，请重试")
	}
	a.setLocale("en")
	if got, _, _ := classifyAuthFactor(authErr, a.trPeek); got != "Invalid username or password. Try again." {
		t.Fatalf("en auth error = %q, want %q", got, "Invalid username or password. Try again.")
	}

	// describeError itself must also deduplicate identical Message and Detail.
	dupErr := &model.Error{
		Code:    model.ErrorProtocol,
		Message: "same message",
		Detail:  "same message",
	}
	if got := describeError(dupErr, a.trPeek); got != "same message" {
		t.Fatalf("describeError duplicate = %q, want %q", got, "same message")
	}

	// End-to-end headless UI check in zh-Hans.
	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientUnconfigured})
	daemon.authHandler = func(client.NativeAuthorization) error {
		return authErr
	}
	uiApp := newApp(catalog, daemon)
	uiApp.setLocale("zh-Hans")
	uiApp.watchRetryDelay = 15 * time.Millisecond
	tt := ui.NewTester(uiApp.view, mainWindowWidth, mainWindowHeight)
	defer func() {
		uiApp.stop()
		tt.Close()
	}()

	waitUntil(t, tt, "login shown", func() bool { return uiApp.showLogin.Peek() })
	uiApp.fnID.Set("home-nas")
	uiApp.username.Set("alice")
	uiApp.password.Set("wrong-pass")
	tt.Frame()
	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click login: %v", err)
	}
	waitUntil(t, tt, "localized login error shown", func() bool {
		return !uiApp.busy.Peek() && tt.HasText("用户名或密码无效，请重试")
	})
	if tt.HasText("fnOS username or password is invalid") {
		t.Fatalf("raw English auth error leaked into zh-Hans UI")
	}
	assertCleanTester(t, tt)
}

type streamOverrideBackend struct {
	*phase1Backend
	onStream func(ctx context.Context, method string, params any, receive func(json.RawMessage) (bool, error)) (bool, error)
}

func (s *streamOverrideBackend) Stream(ctx context.Context, method string, params any, receive func(json.RawMessage) (bool, error)) error {
	if s.onStream != nil {
		if handled, err := s.onStream(ctx, method, params, receive); handled {
			return err
		}
	}
	return s.phase1Backend.Stream(ctx, method, params, receive)
}

// TestP2SpeedTestPerLinkFailuresDisplayed guards P2:
// When a speedtest completes with some links succeeding and others (e.g.
// Cloudflare WSS/WG, Cloudflare HTTP) failing, the UI must surface the
// per-link failure reasons from view.rows instead of silently showing only "—".
func TestP2SpeedTestPerLinkFailuresDisplayed(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}

	lat1, dl1, ul1 := 20.5, 134.8, 51.8
	b := &streamOverrideBackend{
		phase1Backend: newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"}),
		onStream: func(ctx context.Context, method string, params any, receive func(json.RawMessage) (bool, error)) (bool, error) {
			if method != client.MethodSpeedTest {
				return false, nil
			}
			finalSnap := speedTestSnapshot{
				SpeedTestStatus: client.SpeedTestStatus{
					Active:  false,
					Stage:   "completed",
					Outcome: "completed",
					Link:    "cloudflare-http",
					Results: []client.SpeedTestResult{
						{Link: "ipv6", Outcome: "success", LatencyMS: &lat1, DownloadMbps: &dl1, UploadMbps: &ul1},
						{Link: "cloudflare", Outcome: "failed", Error: "dial tcp timeout"},
						{Link: "cloudflare-http", Outcome: "unavailable", Error: "cloudflare entry unreachable"},
					},
				},
				View: cf.MeasurementView{
					Status: "completed",
					Rows: []cf.MeasurementRow{
						{ID: "ipv6", Label: "IPv6 直连", Latency: &lat1, Download: &dl1, Upload: &ul1, State: "complete", Status: "已完成"},
						{ID: "cloudflare", Label: "Cloudflare WSS/WG", State: "failed", Status: "连接超时", Detail: "dial tcp timeout"},
						{ID: "cloudflare-http", Label: "Cloudflare HTTP 裸测试", State: "failed", Status: "无法连接测速目标", Detail: "cloudflare entry unreachable"},
					},
				},
			}
			raw, _ := json.Marshal(finalSnap)
			_, err := receive(raw)
			return true, err
		},
	}

	a := newApp(catalog, b)
	a.setLocale("zh-Hans")
	a.settings.activeTab.Set("network")
	tt := ui.NewTester(a.settingsView, 780, 760)
	defer func() {
		a.stop()
		tt.Close()
	}()

	a.settings.runSpeedTest(nil, "ipv6,cloudflare,cloudflare-http")
	waitUntil(t, tt, "speedtest finished with per-link errors", func() bool {
		return !a.settings.speedRunning.Peek() &&
			strings.Contains(a.settings.speedError.Peek(), "Cloudflare WSS/WG · 连接超时") &&
			strings.Contains(a.settings.speedError.Peek(), "Cloudflare HTTP 裸测试 · 无法连接测速目标")
	})
	tt.Frame()
	if !tt.HasText("Cloudflare WSS/WG · 连接超时") {
		t.Fatalf("expected UI to render Cloudflare WSS/WG failure reason, speedError=%q", a.settings.speedError.Peek())
	}
	assertCleanTester(t, tt)
}

// TestP3EntryOptimizationLiveProgressAndCompletion guards P3:
// During entry optimization, after screening completes and candidate testing
// begins, the UI must render live steps and candidate rows from snap.View
// instead of appearing frozen on the screening summary line.
func TestP3EntryOptimizationLiveProgressAndCompletion(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}

	stepTesting := make(chan struct{})
	stepComplete := make(chan struct{})
	dlVal := 85.4
	latVal := 42.1

	b := &streamOverrideBackend{
		phase1Backend: newPhase1Backend(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"}),
		onStream: func(ctx context.Context, method string, params any, receive func(json.RawMessage) (bool, error)) (bool, error) {
			if method != methodOptimizeSmartCloudflare {
				return false, nil
			}
			frame1 := client.EntrySnapshot{
				CloudflareEntryStatus: client.CloudflareEntryStatus{
					Stage:           "screening",
					ScreenChecked:   100,
					ScreenTotal:     200,
					ScreenAvailable: 12,
				},
				View: cf.MeasurementView{
					Steps: []cf.MeasurementStep{
						{Label: "筛选入口", State: "running"},
						{Label: "测试候选", State: "pending"},
					},
					Scope:   "设备到 Cloudflare 入口",
					Summary: "已检查 100/200，可用 12",
				},
			}
			raw1, _ := json.Marshal(frame1)
			if done, err := receive(raw1); done || err != nil {
				return true, err
			}

			select {
			case <-stepTesting:
			case <-ctx.Done():
				return true, ctx.Err()
			}

			frame2 := client.EntrySnapshot{
				CloudflareEntryStatus: client.CloudflareEntryStatus{
					Stage:           "testing",
					ScreenChecked:   200,
					ScreenTotal:     200,
					ScreenAvailable: 21,
					Total:           7,
					Candidate:       1,
					CurrentIP:       "190.93.245.30",
				},
				View: cf.MeasurementView{
					Steps: []cf.MeasurementStep{
						{Label: "筛选入口", State: "complete"},
						{Label: "测试候选", State: "running"},
					},
					Scope:   "设备到 Cloudflare 入口",
					Summary: "筛选完成：已检查 200 个入口，可用 21 个，进入测试 7 个",
					Rows: []cf.MeasurementRow{
						{
							ID:        "190.93.245.30",
							IP:        "190.93.245.30",
							Family:    "4",
							Location:  "HKG",
							Latency:   &latVal,
							Download:  &dlVal,
							State:     "running",
							Status:    "正在下载",
							ElapsedMS: 3200,
						},
					},
				},
			}
			raw2, _ := json.Marshal(frame2)
			if done, err := receive(raw2); done || err != nil {
				return true, err
			}

			select {
			case <-stepComplete:
			case <-ctx.Done():
				return true, ctx.Err()
			}

			frame3 := client.EntrySnapshot{
				CloudflareEntryStatus: client.CloudflareEntryStatus{
					Stage:   "completed",
					Outcome: "ok",
				},
			}
			raw3, _ := json.Marshal(frame3)
			_, err := receive(raw3)
			return true, err
		},
	}

	a := newApp(catalog, b)
	a.setLocale("zh-Hans")
	a.settings.activeTab.Set("network")
	tt := ui.NewTester(a.settingsView, 780, 820)
	defer func() {
		a.stop()
		tt.Close()
	}()

	a.settings.runOptimizeEntry(nil, methodOptimizeSmartCloudflare, false)
	waitUntil(t, tt, "screening progress visible", func() bool {
		return a.settings.cfOptimizing.Peek() && tt.HasText("已检查 100/200，可用 12") && tt.HasText("筛选入口")
	})

	close(stepTesting)
	waitUntil(t, tt, "testing candidate rows visible", func() bool {
		return a.settings.cfOptimizing.Peek() &&
			tt.HasText("筛选完成：已检查 200 个入口，可用 21 个，进入测试 7 个") &&
			tt.HasText("190.93.245.30") &&
			tt.HasText("正在下载 · 3.2 s")
	})

	close(stepComplete)
	waitUntil(t, tt, "entry optimization completed and cleaned up", func() bool {
		return !a.settings.cfOptimizing.Peek() && !tt.HasText("正在下载 · 3.2 s")
	})
	assertCleanTester(t, tt)
}

// TestP4AccessCodePreservesPasswordAndNoLoginBounce guards P4:
// 1. Password stays populated when ACCESS_CODE_REQUIRED is returned so user can
//    just type the access code and submit.
// 2. After access-code login succeeds, stale/transient AUTH_REQUIRED or
//    UNCONFIGURED status updates must not bounce the user back to the login view.
func TestP4AccessCodePreservesPasswordAndNoLoginBounce(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientUnconfigured})
	daemon.authHandler = func(in client.NativeAuthorization) error {
		if in.AccessCode == "" {
			err := model.NewError(model.ErrorFailedPrecondition, "access code required", false)
			err.RemoteCode = "ACCESS_CODE_REQUIRED"
			return err
		}
		return nil
	}

	a := newApp(catalog, daemon)
	a.setLocale("zh-Hans")
	a.watchRetryDelay = 15 * time.Millisecond
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer func() {
		a.stop()
		tt.Close()
	}()

	waitUntil(t, tt, "login opened", func() bool { return a.showLogin.Peek() })
	a.fnID.Set("home-nas")
	a.username.Set("rectcircle")
	a.password.Set("my-secret-pw")
	tt.Frame()

	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click login 1: %v", err)
	}
	waitUntil(t, tt, "access code requested", func() bool {
		return !a.busy.Peek() && a.needAccessCode.Peek()
	})
	if a.password.Peek() != "my-secret-pw" {
		t.Fatalf("password was cleared on ACCESS_CODE_REQUIRED, got %q", a.password.Peek())
	}

	// Enter only access code and submit.
	a.accessCode.Set("access-999")
	tt.Frame()
	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click login 2: %v", err)
	}
	waitUntil(t, tt, "switched to main view", func() bool {
		return !a.busy.Peek() && !a.showLogin.Peek()
	})

	// Simulate stale AUTH_REQUIRED arriving right after login success -> must NOT bounce back to login.
	a.postUI(func(*ui.Context) {
		a.applyStatus(model.ClientStatus{State: model.ClientAuthRequired})
	})
	tt.Frame()
	tt.Frame()
	if a.showLogin.Peek() {
		t.Fatalf("AUTH_REQUIRED bounced UI back to login view after login success")
	}

	// Simulate stale UNCONFIGURED arriving during post-login grace window (before daemon syncs).
	a.postUI(func(*ui.Context) {
		a.postLoginGrace = true
		a.applyStatus(model.ClientStatus{State: model.ClientUnconfigured})
	})
	tt.Frame()
	tt.Frame()
	if a.showLogin.Peek() {
		t.Fatalf("stale UNCONFIGURED during post-login grace bounced UI back to login view")
	}

	// Once daemon settles to connected and later transitions to AUTH_REQUIRED,
	// UI should remain on main details view (showing 需要登录), matching FnCPNApp.swift.
	daemon.pushStatus(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	waitUntil(t, tt, "connected", func() bool { return a.status.Peek().State == model.ClientDirect })
	daemon.pushStatus(model.ClientStatus{State: model.ClientAuthRequired})
	waitUntil(t, tt, "auth required reflected", func() bool { return a.status.Peek().State == model.ClientAuthRequired && a.loginRequired.Peek() })
	if a.showLogin.Peek() {
		t.Fatalf("AUTH_REQUIRED should not auto-yank user back to login view")
	}
	assertCleanTester(t, tt)
}

// TestP5TwoFactorSetupRequiredDoesNotEnterOTP guards P5:
// TWO_FACTOR_SETUP_REQUIRED means the account has not bound 2FA on fnOS web yet;
// it must NOT enter the OTP input screen (matching legacy FnCPNApp.swift).
func TestP5TwoFactorSetupRequiredDoesNotEnterOTP(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientUnconfigured})
	daemon.authHandler = func(in client.NativeAuthorization) error {
		err := model.NewError(model.ErrorFailedPrecondition, "2fa setup required", false)
		err.RemoteCode = "TWO_FACTOR_SETUP_REQUIRED"
		return err
	}

	a := newApp(catalog, daemon)
	a.setLocale("zh-Hans")
	a.watchRetryDelay = 15 * time.Millisecond
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer func() {
		a.stop()
		tt.Close()
	}()

	waitUntil(t, tt, "login opened", func() bool { return a.showLogin.Peek() })
	a.fnID.Set("home-nas")
	a.username.Set("alice")
	a.password.Set("secret-pass")
	tt.Frame()

	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click login: %v", err)
	}
	waitUntil(t, tt, "2fa setup required message shown", func() bool {
		return !a.busy.Peek() && tt.HasText("该账号要求两步验证，请先在 fnOS 网页端完成绑定")
	})
	if a.needTwofa.Peek() {
		t.Fatalf("TWO_FACTOR_SETUP_REQUIRED must NOT enter OTP step (needTwofa=true)")
	}
	if tt.HasText("信任此设备") {
		t.Fatalf("OTP screen controls must not be rendered on TWO_FACTOR_SETUP_REQUIRED")
	}
	if a.password.Peek() != "secret-pass" {
		t.Fatalf("password should remain preserved on TWO_FACTOR_SETUP_REQUIRED, got %q", a.password.Peek())
	}
	assertCleanTester(t, tt)
}

// TestF4LoginUIAlignsWithLegacyAccessCodeFlow guards F4 (R4):
// 1. Opening login with a prefilled FNID auto-probes detect-access-code.
// 2. Background probe reveals the access-code field silently (no red banner)
//    and moves focus to the access-code input.
// 3. Field order matches legacy FnCPNApp.swift: FN Connect ID -> 访问码 -> 用户名 -> 密码.
// 4. Same FNID is deduplicated via accessCodeProbedFNID; changing FNID resets state.
func TestF4LoginUIAlignsWithLegacyAccessCodeFlow(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientDirect, Path: "ipv6"})
	daemon.diagnostics.FNID = "rectcircle-mi-nuc"
	daemon.diagnostics.Username = "rectcircle"
	daemon.accessCode = true

	a := newApp(catalog, daemon)
	a.setLocale("zh-Hans")
	a.watchRetryDelay = 15 * time.Millisecond
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer func() {
		a.stop()
		tt.Close()
	}()

	waitUntil(t, tt, "main view loaded", func() bool {
		return a.statusLoaded.Peek() && a.diagnostics.Peek().FNID == "rectcircle-mi-nuc"
	})

	// Open login with prefilled FNID -> auto-probes access code silently.
	a.postUI(func(c *ui.Context) { a.openLogin(c, false) })
	waitUntil(t, tt, "auto probe revealed access code silently", func() bool {
		return a.showLogin.Peek() && a.needAccessCode.Peek() && !a.detectingAccessCode.Peek()
	})
	tt.Frame()

	if a.loginMessage.Peek() != "" {
		t.Fatalf("background access-code probe must not show red error banner, got %q", a.loginMessage.Peek())
	}
	if a.loginFocus.Peek() != "accessCode" {
		t.Fatalf("expected auto-focus on accessCode, got %q", a.loginFocus.Peek())
	}
	if got := daemon.callCount(client.MethodDetectAccessCode); got != 1 {
		t.Fatalf("expected 1 detect-access-code call, got %d", got)
	}

	// Verify field order: FN Connect ID -> 访问码 -> 用户名 -> 密码.
	var placeholders []string
	for _, info := range tt.AccessAll() {
		if info.Placeholder != "" {
			placeholders = append(placeholders, info.Placeholder)
		}
	}
	wantOrder := []string{"例如 home-nas", "fnOS 访问码", "fnOS 用户名", "fnOS 密码"}
	if len(placeholders) < len(wantOrder) {
		t.Fatalf("expected login input placeholders %v, got %v", wantOrder, placeholders)
	}
	for i, want := range wantOrder {
		if placeholders[i] != want {
			t.Fatalf("login field order mismatch at %d: got %v, want %v", i, placeholders, wantOrder)
		}
	}

	// Re-probing same FNID is deduplicated.
	a.postUI(func(c *ui.Context) { a.scheduleAccessCodeProbe(c) })
	tt.Frame()
	if got := daemon.callCount(client.MethodDetectAccessCode); got != 1 {
		t.Fatalf("expected deduplicated probe count 1, got %d", got)
	}

	// Switching to a NAS without access code resets needAccessCode and clears accessCode.
	daemon.mu.Lock()
	daemon.accessCode = false
	daemon.mu.Unlock()
	a.accessCode.Set("old-code")
	a.fnID.Set("other-nas")
	a.postUI(func(c *ui.Context) { a.scheduleAccessCodeProbe(c) })
	waitUntil(t, tt, "new FNID probed and access code hidden", func() bool {
		return !a.detectingAccessCode.Peek() && !a.needAccessCode.Peek() && a.accessCode.Peek() == ""
	})
	if got := daemon.callCount(client.MethodDetectAccessCode); got != 2 {
		t.Fatalf("expected 2 detect-access-code calls after FNID change, got %d", got)
	}
	assertCleanTester(t, tt)
}

func TestFnOSWebLoginURL(t *testing.T) {
	fnosURL := func(id string) string { return "https://" + id + ".fnos.net/login" }
	lanURL := func(host string) string { return "http://" + host + ":5666/login" }
	cases := []struct {
		name    string
		rawFNID string
		diag    model.ClientDiagnostics
		want    string
	}{
		{
			name:    "bare fnid",
			rawFNID: "rectcircle-mi-nuc",
			want:    fnosURL("rectcircle-mi-nuc"),
		},
		{
			name:    "url and mixed case fnid",
			rawFNID: "https://" + "RectCircle-Mi-NUC" + ".fnos.net/",
			want:    fnosURL("rectcircle-mi-nuc"),
		},
		{
			name:    "prefers input fnid over diagnostics",
			rawFNID: "new-nas",
			diag:    model.ClientDiagnostics{FNID: "old-nas", NASAddress: "192.168.1.10"},
			want:    fnosURL("new-nas"),
		},
		{
			name:    "fallback to diagnostics fnid",
			rawFNID: "",
			diag:    model.ClientDiagnostics{FNID: "home-nas", NASAddress: "192.168.1.10"},
			want:    fnosURL("home-nas"),
		},
		{
			name:    "fallback to diagnostics ipv4",
			rawFNID: "",
			diag:    model.ClientDiagnostics{NASAddress: "192.168.1.10"},
			want:    lanURL("192.168.1.10"),
		},
		{
			name:    "fallback to diagnostics ipv6",
			rawFNID: "",
			diag:    model.ClientDiagnostics{NASAddress: "fd00::1"},
			want:    lanURL("[fd00::1]"),
		},
		{
			name: "empty",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fnOSWebLoginURL(tc.rawFNID, tc.diag); got != tc.want {
				t.Fatalf("fnOSWebLoginURL(%q, %+v) = %q, want %q", tc.rawFNID, tc.diag, got, tc.want)
			}
		})
	}
}

// TestTwoFactorSetupRequiredGuidanceLink guards the TWO_FACTOR_SETUP_REQUIRED
// actionable guidance link and verifies other error branches keep their semantics.
func TestTwoFactorSetupRequiredGuidanceLink(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	var currentErr error
	errSetup := model.NewError(model.ErrorFailedPrecondition, "2fa setup required", false)
	errSetup.RemoteCode = "TWO_FACTOR_SETUP_REQUIRED"
	currentErr = errSetup

	daemon := newFakeDaemon(model.ClientStatus{State: model.ClientUnconfigured})
	daemon.authHandler = func(in client.NativeAuthorization) error {
		return currentErr
	}
	ops := &fakePlatformOps{}

	a := newApp(catalog, daemon)
	a.setPlatformOps(ops)
	a.setLocale("zh-Hans")
	a.watchRetryDelay = 15 * time.Millisecond
	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer func() {
		a.stop()
		tt.Close()
	}()

	waitUntil(t, tt, "login opened", func() bool { return a.showLogin.Peek() })
	a.fnID.Set("rectcircle-mi-nuc")
	a.username.Set("alice")
	a.password.Set("secret-pass")
	tt.Frame()

	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click login: %v", err)
	}
	wantURL := "https://" + "rectcircle-mi-nuc" + ".fnos.net/login"
	waitUntil(t, tt, "2fa setup guidance link shown", func() bool {
		return !a.busy.Peek() &&
			a.twofaSetupURL.Peek() == wantURL &&
			tt.HasText(wantURL) &&
			tt.HasText("打开 fnOS 登录页")
	})

	if err := tt.Click("打开 fnOS 登录页"); err != nil {
		t.Fatalf("click open fnOS login page: %v", err)
	}
	ops.mu.Lock()
	opened := append([]string(nil), ops.openedURLs...)
	ops.mu.Unlock()
	if len(opened) != 1 || opened[0] != wantURL {
		t.Fatalf("expected OpenURL(%q), got %v", wantURL, opened)
	}

	// Verify English localization renders translated guidance and action button.
	a.setLocale("en")
	tt.Frame()
	if !tt.HasText("Open fnOS sign-in page") {
		t.Fatalf("expected English guidance button label 'Open fnOS sign-in page'")
	}
	a.setLocale("zh-Hans")
	tt.Frame()

	// Other error branch (ErrorAuthRequired) must clear guidance link and keep its own semantics.
	currentErr = model.NewError(model.ErrorAuthRequired, "invalid credentials", false)
	currentErr.(*model.Error).Operation = "native_session.authenticate"
	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click login for auth error: %v", err)
	}
	waitUntil(t, tt, "auth error clears setup link", func() bool {
		return !a.busy.Peek() && tt.HasText("用户名或密码无效，请重试")
	})
	if a.twofaSetupURL.Peek() != "" {
		t.Fatalf("expected twofaSetupURL cleared on non-setup error, got %q", a.twofaSetupURL.Peek())
	}
	if tt.HasText("打开 fnOS 登录页") {
		t.Fatalf("guidance link must not appear on non-TWO_FACTOR_SETUP_REQUIRED error")
	}

	// TWO_FACTOR_REQUIRED must still enter OTP step without guidance link.
	errOTP := model.NewError(model.ErrorFailedPrecondition, "otp required", false)
	errOTP.RemoteCode = "TWO_FACTOR_REQUIRED"
	currentErr = errOTP
	if err := tt.Click("登录并连接"); err != nil {
		t.Fatalf("click login for otp challenge: %v", err)
	}
	waitUntil(t, tt, "otp challenge entered", func() bool {
		return !a.busy.Peek() && a.needTwofa.Peek() && tt.HasText("该账号需要两步验证，请输入 OTP")
	})
	if a.twofaSetupURL.Peek() != "" || tt.HasText("打开 fnOS 登录页") {
		t.Fatalf("TWO_FACTOR_REQUIRED must not render setup guidance link")
	}
	assertCleanTester(t, tt)
}
